-- Notes are a small independently reconciled source stream. Importing them
-- never replaces the active multi-million-row campaign/RFP snapshot.
CREATE TABLE campaign.note_snapshots (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 digest text NOT NULL UNIQUE CHECK(length(digest)=64),captured_at timestamptz NOT NULL,
 imported_at timestamptz NOT NULL DEFAULT clock_timestamp(),metadata jsonb NOT NULL,counts jsonb NOT NULL
);
CREATE TABLE campaign.note_source (
 snapshot_id bigint NOT NULL REFERENCES campaign.note_snapshots(id),
 source_table text NOT NULL CHECK(source_table IN('note','notelookup')),
 source_id bigint NOT NULL,data jsonb NOT NULL CHECK(jsonb_typeof(data)='object'),
 PRIMARY KEY(snapshot_id,source_table,source_id)
);
CREATE TABLE campaign.note_import (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),snapshot_id bigint NOT NULL REFERENCES campaign.note_snapshots(id)
);
CREATE TABLE campaign.notes (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,legacy_id bigint UNIQUE,
 body text NOT NULL,source_author_id bigint,source_company_id bigint,source_datetime text,
 source_row_status integer,is_deleted boolean NOT NULL DEFAULT false,deleted_at timestamptz,
 created_by bigint REFERENCES users(id),created_at timestamptz,request_key text UNIQUE,
 revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),updated_by bigint REFERENCES users(id),updated_at timestamptz
);
CREATE TABLE campaign.note_links (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,note_id bigint NOT NULL REFERENCES campaign.notes(id),
 campaign_id bigint NOT NULL,legacy_lookup_id bigint UNIQUE,source_row_status integer,
 is_deleted boolean NOT NULL DEFAULT false
);
CREATE INDEX campaign_note_links_campaign ON campaign.note_links(campaign_id,note_id);
CREATE INDEX campaign_note_links_note ON campaign.note_links(note_id);
CREATE TABLE campaign.note_audit (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,note_id bigint NOT NULL REFERENCES campaign.notes(id),
 campaign_id bigint NOT NULL,revision bigint NOT NULL,action text NOT NULL CHECK(action IN('created','updated','deleted','restored')),
 actor_id bigint NOT NULL REFERENCES users(id),created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 before_state jsonb NOT NULL,after_state jsonb NOT NULL,UNIQUE(note_id,revision)
);
CREATE INDEX campaign_note_audit_record ON campaign.note_audit(campaign_id,note_id,id DESC);
INSERT INTO activity.event_types(code,label,category,configurable) VALUES
 ('campaign_note_created','Campaign note added','sales',true),
 ('campaign_note_updated','Campaign note updated','sales',true),
 ('campaign_note_deleted','Campaign note deleted','sales',true),
 ('campaign_note_restored','Campaign note restored','sales',true);

CREATE FUNCTION campaign.seed_notes(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
DECLARE previous bigint;
BEGIN
 PERFORM pg_advisory_xact_lock(617230419);
 SELECT snapshot_id INTO previous FROM campaign.note_import;
 IF previous IS NOT NULL THEN
  IF previous=target_snapshot THEN RETURN; END IF;
  IF EXISTS(
   (SELECT source_table,source_id,data FROM campaign.note_source WHERE snapshot_id=previous
    EXCEPT SELECT source_table,source_id,data FROM campaign.note_source WHERE snapshot_id=target_snapshot)
   UNION ALL
   (SELECT source_table,source_id,data FROM campaign.note_source WHERE snapshot_id=target_snapshot
    EXCEPT SELECT source_table,source_id,data FROM campaign.note_source WHERE snapshot_id=previous)
  ) THEN RAISE EXCEPTION 'Note source drift requires a reviewed merge; canonical notes were not overwritten'; END IF;
 ELSE
  INSERT INTO campaign.notes(legacy_id,body,source_author_id,source_company_id,source_datetime,source_row_status,is_deleted)
  SELECT source_id,coalesce(data->>'note',''),(data->>'userId')::bigint,(data->>'userCompanyId')::bigint,
   data->>'datetime',(data->>'rowStatus')::integer,coalesce((data->>'rowStatus')::integer,0)<>1
  FROM campaign.note_source WHERE snapshot_id=target_snapshot AND source_table='note' ORDER BY source_id;
  INSERT INTO campaign.note_links(note_id,campaign_id,legacy_lookup_id,source_row_status,is_deleted)
  SELECT n.id,(r.data->>'noteForId')::bigint,r.source_id,(r.data->>'rowStatus')::integer,coalesce((r.data->>'rowStatus')::integer,0)<>1
  FROM campaign.note_source r JOIN campaign.notes n ON n.legacy_id=(r.data->>'noteId')::bigint
  WHERE r.snapshot_id=target_snapshot AND r.source_table='notelookup' AND (r.data->>'noteForTable')::integer=2;
 END IF;
 INSERT INTO campaign.note_import(singleton,snapshot_id) VALUES(true,target_snapshot)
 ON CONFLICT(singleton) DO UPDATE SET snapshot_id=excluded.snapshot_id;
END $$;
