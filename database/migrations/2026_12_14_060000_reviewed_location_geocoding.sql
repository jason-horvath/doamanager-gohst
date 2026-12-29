CREATE TABLE locations.geocoding_jobs(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),list_id bigint NOT NULL,
 state text NOT NULL DEFAULT 'draft' CHECK(state IN('draft','queued','running','review','paused','cancelled')),
 provider text NOT NULL DEFAULT 'geocodio',version text NOT NULL DEFAULT '2.2',mode text NOT NULL CHECK(mode IN('missing','selected')),country text NOT NULL CHECK(country IN('US','CA')),
 source_snapshot_id bigint NOT NULL,basis text NOT NULL,scope_proof text NOT NULL,payload jsonb NOT NULL,
 total integer NOT NULL,eligible integer NOT NULL,query_count integer NOT NULL,
 message text NOT NULL DEFAULT '',config_fingerprint text NOT NULL DEFAULT '',run_as bigint REFERENCES users(id),auth_version bigint,
 lease_token text,lease_until timestamptz,retry_after timestamptz,revision bigint NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),created_by bigint NOT NULL REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id)
);
CREATE INDEX location_geocoding_campaign ON locations.geocoding_jobs(campaign_id,list_id,id DESC);
CREATE INDEX location_geocoding_claim ON locations.geocoding_jobs(state,id) WHERE state IN('queued','running');
CREATE TABLE locations.geocoding_queries(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,job_id bigint NOT NULL REFERENCES locations.geocoding_jobs(id),query_key text NOT NULL,payload jsonb NOT NULL,
 state text NOT NULL DEFAULT 'waiting' CHECK(state IN('waiting','inflight','matched','no_match','failed','uncertain','skipped')),
 message text NOT NULL DEFAULT '',attempts integer NOT NULL DEFAULT 0,geocode_id bigint REFERENCES locations.geocodes(id),revision bigint NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),created_by bigint REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id),UNIQUE(job_id,query_key)
);
CREATE INDEX location_geocoding_query_work ON locations.geocoding_queries(job_id,state,id);
CREATE TABLE locations.geocoding_items(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,job_id bigint NOT NULL REFERENCES locations.geocoding_jobs(id),point_id bigint NOT NULL,query_id bigint REFERENCES locations.geocoding_queries(id),
 payload jsonb NOT NULL,point_proof text NOT NULL,source_revision bigint NOT NULL,
 state text NOT NULL DEFAULT 'pending' CHECK(state IN('pending','applied','skipped')),message text NOT NULL DEFAULT '',chosen integer,geocode_id bigint REFERENCES locations.geocodes(id),reason text NOT NULL DEFAULT '',revision bigint NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),created_by bigint REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id),UNIQUE(job_id,point_id)
);
CREATE INDEX location_geocoding_item_page ON locations.geocoding_items(job_id,id);
CREATE INDEX location_geocoding_item_query ON locations.geocoding_items(query_id,id);
CREATE TABLE locations.geocoding_attempts(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,job_id bigint NOT NULL REFERENCES locations.geocoding_jobs(id),query_id bigint NOT NULL REFERENCES locations.geocoding_queries(id),attempt integer NOT NULL,dispatch_token text NOT NULL,
 requested_by bigint NOT NULL REFERENCES users(id),created_at timestamptz NOT NULL DEFAULT clock_timestamp(),UNIQUE(query_id,attempt)
);
CREATE INDEX location_geocoding_daily_usage ON locations.geocoding_attempts(created_at);
CREATE TRIGGER location_geocoding_dispatch_guard BEFORE UPDATE OR DELETE ON locations.geocoding_attempts FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
ALTER TABLE locations.geocodes ADD COLUMN job_id bigint REFERENCES locations.geocoding_jobs(id),ADD COLUMN query_id bigint REFERENCES locations.geocoding_queries(id),ADD COLUMN attempt_id bigint UNIQUE REFERENCES locations.geocoding_attempts(id);
ALTER TABLE locations.points ADD COLUMN geocode_id bigint REFERENCES locations.geocodes(id);
INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove,key_columns)VALUES
 ('locations.geocoding_jobs','record','none',true,false,ARRAY['id']),('locations.geocoding_queries','record','none',true,false,ARRAY['id']),('locations.geocoding_items','record','none',true,false,ARRAY['id']);
DO $$DECLARE t text;BEGIN FOREACH t IN ARRAY ARRAY['geocoding_jobs','geocoding_queries','geocoding_items']LOOP
 EXECUTE format('CREATE TRIGGER zy_location_revision BEFORE UPDATE ON locations.%I FOR EACH ROW EXECUTE FUNCTION locations.revision()',t);
 EXECUTE format('CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON locations.%I FOR EACH ROW EXECUTE FUNCTION record_audit.stamp()',t);
 EXECUTE format('CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON locations.%I FOR EACH ROW EXECUTE FUNCTION record_audit.capture()',t);
END LOOP;END$$;

CREATE OR REPLACE VIEW locations.coverage_points AS
 SELECT s.snapshot_id,s.source_id id,(s.data->>'locationListId')::bigint list_id,coalesce(s.data->>'locationName','')name,coalesce(s.data->>'locationNumber','')number,coalesce(s.data->>'address','')address,coalesce(s.data->>'city','')city,coalesce(st.code,s.data->>'state','')state,coalesce(nullif(s.data->>'state','')::bigint,0)state_id,coalesce(s.data->>'zip','')postal,coalesce(s.data->>'country','')country,
 coalesce(nullif(s.data->>'locationTypeId','')::integer,0)kind,coalesce(nullif(s.data->>'marketId','')::bigint,0)market_id,
 CASE WHEN proximity.point(s.data->>'latitude',s.data->>'longitude') IS NOT NULL THEN(s.data->>'latitude')::double precision END latitude,CASE WHEN proximity.point(s.data->>'latitude',s.data->>'longitude') IS NOT NULL THEN(s.data->>'longitude')::double precision END longitude,
 proximity.point(s.data->>'latitude',s.data->>'longitude')geog,s.data->>'rowStatus' IS DISTINCT FROM '1' is_deleted,0::bigint revision,NULL::timestamptz created_at,NULL::bigint created_by,NULL::timestamptz updated_at,NULL::bigint updated_by,
 s.snapshot_id source_snapshot_id,s.data source_data,locations.identity_key(s.data)identity_key,'source'::text coordinate_origin,NULL::bigint geocode_id
 FROM rfp_coverage.source s LEFT JOIN crm.states st ON st.id=nullif(s.data->>'state','')::bigint WHERE s.source_table='location' AND NOT EXISTS(SELECT 1 FROM locations.points p WHERE p.id=s.source_id)
 UNION ALL SELECT coalesce((SELECT snapshot_id FROM rfp_coverage.import),0),id,list_id,name,number,address,city,state,state_id,postal,country,kind,market_id,latitude,longitude,geog,is_deleted,revision,created_at,created_by,updated_at,updated_by,source_snapshot_id,source_data,identity_key,coordinate_origin,geocode_id FROM locations.points;
