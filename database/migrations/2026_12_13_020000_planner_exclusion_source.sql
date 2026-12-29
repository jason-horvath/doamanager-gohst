CREATE TABLE planner.source_snapshots(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,digest text NOT NULL UNIQUE,captured_at timestamptz NOT NULL,imported_at timestamptz NOT NULL DEFAULT clock_timestamp(),metadata jsonb NOT NULL,record_count bigint NOT NULL);
CREATE TABLE planner.excluded_lists(snapshot_id bigint NOT NULL REFERENCES planner.source_snapshots(id),id bigint NOT NULL,campaign_id bigint NOT NULL,list_id bigint NOT NULL,data jsonb NOT NULL,PRIMARY KEY(snapshot_id,id));
CREATE INDEX planner_excluded_campaign ON planner.excluded_lists(snapshot_id,campaign_id,list_id);
CREATE TABLE planner.source_import(id boolean PRIMARY KEY CHECK(id),snapshot_id bigint NOT NULL REFERENCES planner.source_snapshots(id));
CREATE TRIGGER immutable_planner_source BEFORE UPDATE OR DELETE ON planner.source_snapshots FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TRIGGER immutable_planner_excluded BEFORE UPDATE OR DELETE ON planner.excluded_lists FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove,key_columns)VALUES('planner.source_import','record','none',false,false,ARRAY['id']);
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON planner.source_import FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON planner.source_import FOR EACH ROW EXECUTE FUNCTION record_audit.capture();
