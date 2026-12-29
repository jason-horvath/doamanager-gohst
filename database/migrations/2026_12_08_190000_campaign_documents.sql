CREATE SCHEMA documents;
CREATE TABLE documents.snapshots(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,digest text NOT NULL UNIQUE,captured_at timestamptz NOT NULL,imported_at timestamptz NOT NULL DEFAULT clock_timestamp(),metadata jsonb NOT NULL,counts jsonb NOT NULL);
CREATE TABLE documents.source(snapshot_id bigint NOT NULL REFERENCES documents.snapshots(id),source_table text NOT NULL CHECK(source_table IN('document','documentlookup','lu_documenttype','proposal_vendor_document')),source_id bigint NOT NULL,data jsonb NOT NULL,PRIMARY KEY(snapshot_id,source_table,source_id));
CREATE TABLE documents.import(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),snapshot_id bigint NOT NULL REFERENCES documents.snapshots(id));
CREATE SEQUENCE documents.native_id START 1000000000000;
CREATE TABLE documents.records(id bigint PRIMARY KEY DEFAULT nextval('documents.native_id'),legacy_id bigint UNIQUE,data jsonb NOT NULL CHECK(jsonb_typeof(data)='object'),is_deleted boolean NOT NULL DEFAULT false,revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),current_file bigint,created_by bigint REFERENCES users(id),created_at timestamptz,updated_by bigint REFERENCES users(id),updated_at timestamptz);
CREATE TABLE documents.links(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,document_id bigint REFERENCES documents.records(id),source_table text,legacy_id bigint,owner_type integer NOT NULL,owner_id bigint NOT NULL,vendor_id bigint NOT NULL DEFAULT 0,is_deleted boolean NOT NULL DEFAULT false,data jsonb NOT NULL DEFAULT '{}',UNIQUE(source_table,legacy_id));
-- owner_type 1 company, 2 campaign, 3 inventory, 4/5 mail queues; 6 vendor supporting document.
CREATE INDEX document_links_owner ON documents.links(owner_type,owner_id,document_id,vendor_id);
CREATE INDEX document_links_document ON documents.links(document_id,owner_type,owner_id);
CREATE TABLE documents.files(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,document_id bigint NOT NULL REFERENCES documents.records(id),revision bigint NOT NULL,storage_key text NOT NULL,name text NOT NULL,mime text NOT NULL,size bigint NOT NULL,digest text NOT NULL DEFAULT '',created_by bigint REFERENCES users(id),created_at timestamptz,UNIQUE(document_id,revision));
ALTER TABLE documents.records ADD FOREIGN KEY(current_file) REFERENCES documents.files(id);
CREATE TABLE documents.events(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,document_id bigint NOT NULL REFERENCES documents.records(id),campaign_id bigint NOT NULL,revision bigint NOT NULL,actor_id bigint NOT NULL REFERENCES users(id),action text NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),before_state jsonb NOT NULL,after_state jsonb NOT NULL,UNIQUE(document_id,revision));
CREATE INDEX document_events_record ON documents.events(document_id,id DESC);
CREATE TABLE documents.commands(request_key text PRIMARY KEY,actor_id bigint NOT NULL REFERENCES users(id),campaign_id bigint NOT NULL,payload jsonb NOT NULL,document_id bigint NOT NULL REFERENCES documents.records(id));
CREATE TRIGGER immutable_document_source BEFORE UPDATE OR DELETE ON documents.source FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TRIGGER immutable_document_files BEFORE UPDATE OR DELETE ON documents.files FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TRIGGER immutable_document_events BEFORE UPDATE OR DELETE ON documents.events FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TRIGGER immutable_document_commands BEFORE UPDATE OR DELETE ON documents.commands FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE FUNCTION documents.seed(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
DECLARE previous bigint;
BEGIN
 PERFORM pg_advisory_xact_lock(617230440);
 SELECT snapshot_id INTO previous FROM documents.import;
 IF previous IS NOT NULL THEN
  IF EXISTS((SELECT source_table,source_id,data FROM documents.source WHERE snapshot_id=previous EXCEPT SELECT source_table,source_id,data FROM documents.source WHERE snapshot_id=target_snapshot) UNION ALL(SELECT source_table,source_id,data FROM documents.source WHERE snapshot_id=target_snapshot EXCEPT SELECT source_table,source_id,data FROM documents.source WHERE snapshot_id=previous)) THEN RAISE EXCEPTION 'Document source drift requires reviewed merge; original and native records preserved'; END IF;
 ELSE
  INSERT INTO documents.records(id,legacy_id,data,is_deleted) SELECT source_id,source_id,data,coalesce(data->>'rowStatus','0')<>'1' FROM documents.source WHERE snapshot_id=target_snapshot AND source_table='document';
  INSERT INTO documents.files(document_id,revision,storage_key,name,mime,size) SELECT id,1,coalesce(data->>'document',''),coalesce(data->>'originalFileName',''),coalesce(data->>'type',''),coalesce((data->>'size')::bigint,0) FROM documents.records;
  UPDATE documents.records r SET current_file=f.id FROM documents.files f WHERE f.document_id=r.id;
  INSERT INTO documents.links(document_id,source_table,legacy_id,owner_type,owner_id,is_deleted,data)
  SELECT d.id,s.source_table,s.source_id,(s.data->>'documentForTable')::integer,(s.data->>'documentForId')::bigint,coalesce(s.data->>'rowStatus','0')<>'1',s.data
  FROM documents.source s LEFT JOIN documents.records d ON d.legacy_id=(s.data->>'documentId')::bigint WHERE s.snapshot_id=target_snapshot AND s.source_table='documentlookup';
  INSERT INTO documents.links(document_id,source_table,legacy_id,owner_type,owner_id,vendor_id,data)
  SELECT d.id,s.source_table,s.source_id,6,(s.data->>'proposalId')::bigint,(s.data->>'vendorId')::bigint,s.data
  FROM documents.source s LEFT JOIN documents.records d ON d.legacy_id=CASE WHEN s.data->>'documentId' ~ '^[1-9][0-9]{0,17}$' THEN (s.data->>'documentId')::bigint END WHERE s.snapshot_id=target_snapshot AND s.source_table='proposal_vendor_document';
 END IF;
 INSERT INTO documents.import VALUES(true,target_snapshot) ON CONFLICT(singleton) DO UPDATE SET snapshot_id=excluded.snapshot_id;
END $$;
INSERT INTO activity.event_types(code,label,category,configurable) VALUES
 ('campaign_document_created','Campaign document attached','sales',true),('campaign_document_updated','Campaign document updated','sales',true),('campaign_document_removed','Campaign document removed','sales',true),('campaign_document_restored','Campaign document restored','sales',true),('vendor_document_uploaded','Vendor supporting document uploaded','sales',true)
 ON CONFLICT(code) DO NOTHING;
