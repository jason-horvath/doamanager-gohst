CREATE SCHEMA flights;
CREATE TABLE flights.snapshots (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,digest text UNIQUE NOT NULL,
 captured_at timestamptz NOT NULL,imported_at timestamptz NOT NULL DEFAULT clock_timestamp(),metadata jsonb NOT NULL,counts jsonb NOT NULL
);
CREATE TABLE flights.source (
 snapshot_id bigint NOT NULL REFERENCES flights.snapshots(id),source_table text NOT NULL,source_id bigint NOT NULL,data jsonb NOT NULL,
 PRIMARY KEY(snapshot_id,source_table,source_id)
);
CREATE TABLE flights.import (singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),snapshot_id bigint NOT NULL REFERENCES flights.snapshots(id));
CREATE SEQUENCE flights.native_id START 1000000000000;
-- Complete source payloads retain nulls, decimals, historical states and obscure
-- downstream fields. Commands patch an allowlist; they never rebuild these rows.
CREATE TABLE flights.records (
 kind text NOT NULL,id bigint NOT NULL DEFAULT nextval('flights.native_id'),legacy_id bigint,
 campaign_id bigint NOT NULL,flight_id bigint NOT NULL DEFAULT 0,creative_id bigint NOT NULL DEFAULT 0,
 data jsonb NOT NULL,is_deleted boolean NOT NULL DEFAULT false,deleted_at timestamptz,
 revision bigint NOT NULL DEFAULT 1,updated_at timestamptz,updated_by bigint REFERENCES users(id),request_key text,
 PRIMARY KEY(kind,id),UNIQUE(kind,legacy_id),UNIQUE(kind,request_key)
);
CREATE INDEX flights_parent ON flights.records(campaign_id,flight_id,kind,is_deleted,id);
CREATE INDEX flights_creative ON flights.records(creative_id,kind,is_deleted,id);
CREATE INDEX flights_board ON flights.records(((data->>'billboardId')::bigint),campaign_id) WHERE kind='assignment';
CREATE TABLE flights.audit (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL,kind text NOT NULL,record_id bigint NOT NULL,
 revision bigint NOT NULL,action text NOT NULL,actor_id bigint NOT NULL REFERENCES users(id),created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 before_state jsonb NOT NULL,after_state jsonb NOT NULL,UNIQUE(kind,record_id,revision)
);
CREATE INDEX flight_audit_parent ON flights.audit(campaign_id,id DESC);
CREATE TABLE flights.integration_intents (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,audit_id bigint NOT NULL REFERENCES flights.audit(id),campaign_id bigint NOT NULL,
 kind text NOT NULL DEFAULT 'campaign_flights_changed',state text NOT NULL DEFAULT 'held' CHECK(state='held'),created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE flights.assets (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL,storage_key text NOT NULL,name text NOT NULL,mime text NOT NULL,
 size bigint NOT NULL,digest text NOT NULL,created_by bigint NOT NULL REFERENCES users(id),created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE FUNCTION flights.seed(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
DECLARE previous bigint;
BEGIN
 PERFORM pg_advisory_xact_lock(617230420);
 SELECT snapshot_id INTO previous FROM flights.import;
 IF previous IS NOT NULL THEN
  IF EXISTS((SELECT source_table,source_id,data FROM flights.source WHERE snapshot_id=previous EXCEPT SELECT source_table,source_id,data FROM flights.source WHERE snapshot_id=target_snapshot)
   UNION ALL (SELECT source_table,source_id,data FROM flights.source WHERE snapshot_id=target_snapshot EXCEPT SELECT source_table,source_id,data FROM flights.source WHERE snapshot_id=previous))
  THEN RAISE EXCEPTION 'Flight source drift requires reviewed merge; canonical edits were not overwritten'; END IF;
 ELSE
  INSERT INTO flights.records(kind,id,legacy_id,campaign_id,flight_id,creative_id,data,is_deleted)
  SELECT CASE r.source_table WHEN 'flight_date' THEN 'flight' WHEN 'creative' THEN 'creative' WHEN 'content_group' THEN 'group' WHEN 'billboard_pop' THEN 'assignment' WHEN 'creative_dimensions' THEN 'variant' WHEN 'dynamic_content' THEN 'dynamic' END,
   r.source_id,r.source_id,coalesce((CASE WHEN r.source_table='flight_date' THEN r.data->>'proposalId' WHEN r.source_table IN('creative','content_group') THEN f.data->>'proposalId' WHEN r.source_table='dynamic_content' THEN df.data->>'proposalId' ELSE r.data->>'proposalId' END)::bigint,0),
   coalesce((CASE WHEN r.source_table='flight_date' THEN r.source_id::text WHEN r.source_table='dynamic_content' THEN c.data->>'flightDateId' WHEN r.source_table='creative_dimensions' THEN c.data->>'flightDateId' ELSE r.data->>'flightDateId' END)::bigint,0),
   coalesce((CASE WHEN r.source_table='creative' THEN r.source_id::text ELSE r.data->>'creativeId' END)::bigint,0),r.data,
   CASE WHEN r.data ? 'rowStatus' THEN coalesce(r.data->>'rowStatus','0')<>'1' ELSE false END
  FROM flights.source r
  LEFT JOIN flights.source f ON f.snapshot_id=r.snapshot_id AND f.source_table='flight_date' AND f.source_id=(r.data->>'flightDateId')::bigint
  LEFT JOIN flights.source c ON c.snapshot_id=r.snapshot_id AND c.source_table='creative' AND c.source_id=(r.data->>'creativeId')::bigint
  LEFT JOIN flights.source df ON df.snapshot_id=r.snapshot_id AND df.source_table='flight_date' AND df.source_id=(c.data->>'flightDateId')::bigint
  WHERE r.snapshot_id=target_snapshot AND r.source_table IN('flight_date','creative','content_group','billboard_pop','creative_dimensions','dynamic_content');
  INSERT INTO flights.records(kind,id,legacy_id,campaign_id,data)
  SELECT 'conflict',source_id,source_id,coalesce((data->>'proposal1Id')::bigint,0),data FROM flights.source WHERE snapshot_id=target_snapshot AND source_table='conflicting_ads';
 END IF;
 INSERT INTO flights.import VALUES(true,target_snapshot) ON CONFLICT(singleton) DO UPDATE SET snapshot_id=excluded.snapshot_id;
END $$;
-- All existing workspace and RFP consumers use this shared projection so edited
-- dates and newly created flights appear consistently without mutating evidence.
CREATE VIEW readmodel.effective_campaign_flights AS
 SELECT s.snapshot_id,r.id,r.campaign_id,coalesce(r.data->>'startDate','') start_raw,coalesce(r.data->>'endDate','') end_raw,
 legacy.source_date(r.data->>'startDate') start_date,legacy.source_date(r.data->>'endDate') end_date,
 nullif(r.data->>'periods','')::numeric periods,coalesce((r.data->>'isBillable')::int,0) is_billable,
 CASE WHEN r.is_deleted THEN 0 ELSE 1 END row_status
 FROM flights.records r CROSS JOIN legacy.current_snapshot s WHERE r.kind='flight'
 UNION ALL SELECT f.* FROM readmodel.campaign_flights f WHERE NOT EXISTS(SELECT 1 FROM flights.import);
