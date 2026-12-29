-- Vendor tasks are independent of RFP submissions and immutable issued artifacts.
CREATE SCHEMA confirmation;
CREATE TABLE confirmation.requests(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),company_id bigint NOT NULL REFERENCES crm.companies(id),kind text NOT NULL CHECK(kind IN('hold','reconfirm')),
 action text NOT NULL CHECK(action IN('request','reset')),reason text NOT NULL,message text NOT NULL DEFAULT '',response_due timestamp NOT NULL,hold_until date,
 actor_id bigint NOT NULL REFERENCES users(id),actor_label text NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 CHECK(kind<>'hold' OR hold_until IS NOT NULL));
CREATE INDEX confirmation_request_scope ON confirmation.requests(campaign_id,company_id,id DESC);
CREATE TABLE confirmation.targets(
 campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),kind text NOT NULL CHECK(kind IN('hold','reconfirm')),target_id bigint NOT NULL,company_id bigint NOT NULL REFERENCES crm.companies(id),unit_id bigint NOT NULL,
 generation integer NOT NULL CHECK(generation>0),request_id bigint NOT NULL REFERENCES confirmation.requests(id),revision bigint NOT NULL DEFAULT 1,
 state text NOT NULL CHECK(state IN('pending','accepted','declined','backup','withdrawn')),response jsonb NOT NULL DEFAULT '{}',
 answered_by bigint REFERENCES users(id),answered_contact bigint REFERENCES crm.contacts(id),answered_at timestamptz,
 created_at timestamptz,created_by bigint REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id),
 PRIMARY KEY(campaign_id,kind,target_id));
CREATE INDEX confirmation_vendor_state ON confirmation.targets(campaign_id,company_id,kind,state,target_id);
CREATE INDEX confirmation_respondent ON confirmation.targets(campaign_id,company_id,answered_contact,target_id)WHERE answered_contact IS NOT NULL;
CREATE TABLE confirmation.items(
 request_id bigint NOT NULL REFERENCES confirmation.requests(id),target_id bigint NOT NULL,generation integer NOT NULL,question jsonb NOT NULL,PRIMARY KEY(request_id,target_id));
CREATE TABLE confirmation.responses(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,request_id bigint NOT NULL REFERENCES confirmation.requests(id),target_id bigint NOT NULL,generation integer NOT NULL,
 actor_id bigint NOT NULL REFERENCES users(id),actor_label text NOT NULL,contact_id bigint NOT NULL REFERENCES crm.contacts(id),spec_document_id bigint REFERENCES documents.records(id),spec_file_id bigint,answer jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),FOREIGN KEY(spec_document_id,spec_file_id)REFERENCES documents.files(document_id,id));
CREATE INDEX confirmation_response_history ON confirmation.responses(request_id,target_id,id DESC);
CREATE TABLE confirmation.events(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),company_id bigint NOT NULL REFERENCES crm.companies(id),kind text NOT NULL,target_id bigint NOT NULL,action text NOT NULL,actor_id bigint NOT NULL REFERENCES users(id),actor_label text NOT NULL,reason text NOT NULL,before_state jsonb NOT NULL,after_state jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp());
CREATE INDEX confirmation_event_scope ON confirmation.events(campaign_id,company_id,id DESC);
CREATE TABLE confirmation.receipts(actor_id bigint NOT NULL REFERENCES users(id),request_key text NOT NULL,digest text NOT NULL,result jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),PRIMARY KEY(actor_id,request_key));
CREATE TABLE confirmation.outbox(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,request_id bigint NOT NULL REFERENCES confirmation.requests(id),contact_id bigint NOT NULL REFERENCES crm.contacts(id),email text NOT NULL,name text NOT NULL,subject text NOT NULL,payload jsonb NOT NULL,
 state text NOT NULL DEFAULT 'prepared'CHECK(state IN('prepared','cancelled')),cancel_reason text NOT NULL DEFAULT '',revision bigint NOT NULL DEFAULT 1,
 created_at timestamptz,created_by bigint REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id),UNIQUE(request_id,contact_id));
CREATE INDEX confirmation_prepared_notifications ON confirmation.outbox(request_id,id)WHERE state='prepared';
CREATE TABLE confirmation.addresses(
 id bigint PRIMARY KEY DEFAULT nextval('campaign.native_id'),company_id bigint NOT NULL REFERENCES crm.companies(id),data jsonb NOT NULL,
 is_deleted boolean NOT NULL DEFAULT false,revision bigint NOT NULL DEFAULT 1,created_at timestamptz,created_by bigint REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id),deleted_at timestamptz,deleted_by bigint REFERENCES users(id));
CREATE INDEX confirmation_shipping_owner ON confirmation.addresses(company_id,id)WHERE NOT is_deleted;
DO $$DECLARE t text;BEGIN FOREACH t IN ARRAY ARRAY['requests','items','responses','events','receipts']LOOP
 EXECUTE format('CREATE TRIGGER confirmation_immutable BEFORE UPDATE OR DELETE ON confirmation.%I FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation()',t);
END LOOP;END$$;
INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove,key_columns)VALUES
('confirmation.targets','record','none',true,false,ARRAY['campaign_id','kind','target_id']),('confirmation.outbox','record','none',true,false,ARRAY['id']),('confirmation.addresses','record','is_deleted',true,false,ARRAY['id']);
DO $$DECLARE t text;BEGIN FOREACH t IN ARRAY ARRAY['targets','outbox','addresses']LOOP
 EXECUTE format('CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON confirmation.%I FOR EACH ROW EXECUTE FUNCTION record_audit.stamp()',t);
 EXECUTE format('CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON confirmation.%I FOR EACH ROW EXECUTE FUNCTION record_audit.capture()',t);
END LOOP;END$$;
-- A single campaign-scoped query prepares all rows; no per-placement SQL loop.
CREATE FUNCTION confirmation.candidates(c bigint,k text,v bigint,ids bigint[] DEFAULT NULL)
RETURNS TABLE(target_id bigint,company_id bigint,unit_id bigint,question jsonb) LANGUAGE sql STABLE AS $$
WITH campaign AS MATERIALIZED(SELECT p.id,p.snapshot_id,p.start_raw,p.end_raw,e.data FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id JOIN campaign.effective e ON e.snapshot_id=p.snapshot_id AND e.source_id=p.id WHERE p.id=c),
assignments AS MATERIALIZED(SELECT a.id,a.flight_id,a.data,a.is_deleted,f.data flight_data,f.is_deleted flight_deleted FROM flights.records a LEFT JOIN flights.records f ON f.campaign_id=c AND f.kind='flight' AND f.id=a.flight_id WHERE a.campaign_id=c AND a.kind='assignment'),
windows AS MATERIALIZED(SELECT nullif(data->>'billboardId','')::bigint unit_id,jsonb_agg(DISTINCT jsonb_build_object('start',coalesce(nullif(data->>'startDate',''),flight_data->>'startDate',''),'end',coalesce(nullif(data->>'endDate',''),flight_data->>'endDate','')))dates FROM assignments WHERE NOT is_deleted AND NOT coalesce(flight_deleted,true)GROUP BY 1),
base AS MATERIALIZED(
 SELECT a.id,coalesce(nullif(a.data->>'companyId','')::bigint,0) expected_vendor,nullif(a.data->>'billboardId','')::bigint unit_id,a.data d,
 coalesce(nullif(a.data->>'startDate',''),a.flight_data->>'startDate','')s,coalesce(nullif(a.data->>'endDate',''),a.flight_data->>'endDate','')e,
 NOT a.is_deleted AND NOT coalesce(a.flight_deleted,true) parents,
 a.data->>'vendorPeriodCost' cost,a.data->>'vendorSpots' spots,
 CASE coalesce(a.data->>'onHold','0') WHEN '1' THEN 'accepted'WHEN '2'THEN 'declined'WHEN '3'THEN 'backup'ELSE 'unrequested'END state,
 coalesce(a.data->>'holdReason','') reason,coalesce(a.data->>'primaryHoldExpiresAt','') backup,coalesce(a.data->>'reconfirmationRequestedAt','') requested,
 jsonb_build_array(a.data-ARRAY['onHold','holdReason','primaryHoldExpiresAt','holdProductionDetails'],a.flight_data) basis
 FROM assignments a WHERE k='hold' AND(ids IS NULL OR a.id=ANY(ids))
 UNION ALL
 SELECT m.id,0,m.unit_id,coalesce(n.data,r.data,'{}'),p.start_raw,p.end_raw,m.status=1 AND m.row_status=1,m.vendor_quote::text,coalesce(n.data->>'spots',r.data->>'spots','1'),
 CASE WHEN coalesce(n.data->>'reconfirmedAt',r.data->>'reconfirmedAt','')NOT IN('','0','0000-00-00 00:00:00')THEN 'accepted'WHEN coalesce(n.data->>'reconfirmationRequestedAt',r.data->>'reconfirmationRequestedAt','')NOT IN('','0','0000-00-00 00:00:00')THEN 'pending'ELSE 'unrequested'END,'','',coalesce(n.data->>'reconfirmationRequestedAt',r.data->>'reconfirmationRequestedAt',''),
 jsonb_build_array(coalesce(n.data,r.data,'{}')-ARRAY['reconfirmedAt','reconfirmationRequestedAt'],w.dates)
 FROM campaign p JOIN readmodel.effective_campaign_media m ON m.snapshot_id=p.snapshot_id AND m.campaign_id=p.id LEFT JOIN campaign_media.entries n ON n.id=m.id LEFT JOIN legacy.records r ON r.snapshot_id=m.snapshot_id AND r.source_table='proposal_billboard' AND r.source_id=m.id LEFT JOIN windows w ON w.unit_id=m.unit_id
 WHERE k='reconfirm' AND m.row_status=1 AND m.status=1 AND(ids IS NULL OR m.id=ANY(ids))
)
SELECT x.id,coalesce(b.company_id,0),x.unit_id,jsonb_build_object(
 'target_id',x.id,'unit_id',x.unit_id,'company_id',coalesce(b.company_id,0),'kind',k,'number',coalesce(nullif(b.unit_number,''),'Board #'||x.unit_id),'vendor',coalesce(co.name,'Unresolved vendor'),'market',coalesce(b.market,''),'format',coalesce(b.media_type,''),'digital',coalesce(ir.is_digital,false),
 'start',coalesce(x.s,''),'end',coalesce(x.e,''),'windows',CASE WHEN k='hold'THEN jsonb_build_array(jsonb_build_object('start',x.s,'end',x.e))ELSE coalesce(w.dates,jsonb_build_array(jsonb_build_object('start',x.s,'end',x.e)))END,
 'vendor_cost',coalesce(x.cost,''),'quoted_cost',coalesce(quote.four_week_rate::text,''),'spots',coalesce(x.spots,''),
 'pixel_width',coalesce(nullif(bd.data->>'adWidth','')::bigint,0),'pixel_height',coalesce(nullif(bd.data->>'adHeight','')::bigint,0),'bleed_width',coalesce(nullif(bd.data->>'bleedWidth','')::bigint,0),'bleed_height',coalesce(nullif(bd.data->>'bleedHeight','')::bigint,0),'ship_to_id',coalesce(nullif(bd.data->>'shipToLocationId','')::bigint,0),'official_spec_id',coalesce(nullif(bd.data->>'customSpecsheetId','')::bigint,0),
 'available',coalesce(x.parents AND b.row_status=1 AND b.status=1 AND co.business_status=1 AND NOT co.is_deleted AND co.type_id=3 AND ir.unit_id IS NOT NULL AND(x.expected_vendor=0 OR x.expected_vendor=co.id),false),'source_state',CASE WHEN k='reconfirm'AND coalesce(quote.reconfirmed,false)THEN CASE WHEN quote.available=2 THEN 'declined'ELSE 'accepted'END ELSE x.state END,'source_reason',x.reason,'source_backup',x.backup,'source_requested',greatest(x.requested,coalesce(quote.requested,'')),
 'basis',encode(sha256(convert_to(jsonb_build_array(x.basis,bd.data,p.start_raw,p.end_raw,w.dates,quote.id)::text,'UTF8')),'hex'))
 FROM base x CROSS JOIN campaign p LEFT JOIN readmodel.inventory b ON b.snapshot_id=p.snapshot_id AND b.id=x.unit_id LEFT JOIN inventory.effective bd ON bd.snapshot_id=p.snapshot_id AND bd.source_table='billboard' AND bd.source_id=x.unit_id LEFT JOIN crm.companies co ON co.id=b.company_id LEFT JOIN readmodel.rfp_inventory_rules ir ON ir.snapshot_id=p.snapshot_id AND ir.unit_id=x.unit_id LEFT JOIN windows w ON w.unit_id=x.unit_id
 LEFT JOIN LATERAL(SELECT a.id,a.available,a.four_week_rate,coalesce(raw.data->>'isReconfirmed','0')='1' reconfirmed,raw.data->>'reconfirmationRequestedAt' requested FROM readmodel.rfp_availability a LEFT JOIN legacy.records raw ON raw.snapshot_id=a.snapshot_id AND raw.source_table='availability' AND raw.source_id=a.id WHERE a.snapshot_id=p.snapshot_id AND a.campaign_id=c AND a.unit_id=x.unit_id AND a.row_status=1 ORDER BY a.id DESC LIMIT 1)quote ON true
 WHERE(v=0 OR b.company_id=v)
$$;
CREATE FUNCTION confirmation.safe_date(value text)RETURNS date LANGUAGE plpgsql IMMUTABLE AS $$BEGIN RETURN value::date;EXCEPTION WHEN OTHERS THEN RETURN NULL;END$$;
CREATE VIEW confirmation.shipping AS
 SELECT r.source_id id,coalesce(nullif(r.data->>'companyId','')::bigint,0)company_id,jsonb_build_object('name',coalesce(r.data->>'locationName',''),'address',coalesce(r.data->>'address',''),'city',coalesce(r.data->>'city',''),'state',coalesce(st.code,r.data->>'state',''),'zip',coalesce(r.data->>'zip',''))data
 FROM grid_source.source r JOIN grid_source.import i ON i.snapshot_id=r.snapshot_id LEFT JOIN crm.states st ON st.id=nullif(r.data->>'state','')::bigint
 WHERE r.source_table='location'AND r.data->>'rowStatus'='1'AND(coalesce(r.data->>'locationTypeId','')='3'OR EXISTS(SELECT 1 FROM inventory.effective b JOIN legacy.current_snapshot s ON s.snapshot_id=b.snapshot_id WHERE b.source_table='billboard'AND b.data->>'shipToLocationId'=r.source_id::text AND b.data->>'companyId'=r.data->>'companyId'))
 UNION ALL SELECT id,company_id,data FROM confirmation.addresses WHERE NOT is_deleted;
-- Fresh reconfirmation changes availability, never the original quoted prices.
CREATE FUNCTION confirmation.availability(c bigint)RETURNS TABLE(unit_id bigint,available integer,request_id bigint,requested_at text,reconfirmed boolean)LANGUAGE sql STABLE AS $$
 WITH targets AS MATERIALIZED(SELECT t.*,r.response_due,r.created_at requested_at,i.question FROM confirmation.targets t JOIN confirmation.requests r ON r.id=t.request_id JOIN confirmation.items i ON i.request_id=t.request_id AND i.target_id=t.target_id WHERE t.campaign_id=c AND t.kind='reconfirm'AND t.state<>'withdrawn'),
 fresh AS MATERIALIZED(SELECT f.* FROM(SELECT array_agg(target_id)ids FROM targets HAVING count(*)>0)scope CROSS JOIN LATERAL confirmation.candidates(c,'reconfirm',0,scope.ids)f)
 SELECT DISTINCT ON(t.unit_id)t.unit_id,CASE WHEN f.company_id IS DISTINCT FROM t.company_id OR NOT coalesce((f.question->>'available')::boolean,false)OR t.question->>'basis'IS DISTINCT FROM f.question->>'basis'OR t.state='pending'OR confirmation.safe_date(t.question->>'end')<(clock_timestamp()AT TIME ZONE 'America/New_York')::date THEN 0 WHEN t.state='accepted'THEN 1 WHEN t.state='declined'THEN 2 ELSE 0 END,t.request_id,t.requested_at::text,t.state IN('accepted','declined')AND t.question->>'basis'=f.question->>'basis'
 FROM targets t LEFT JOIN fresh f ON f.target_id=t.target_id ORDER BY t.unit_id,t.request_id DESC,t.target_id DESC
$$;
