CREATE SCHEMA image_history;
CREATE TABLE image_history.snapshots(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,digest text NOT NULL UNIQUE,captured_at timestamptz NOT NULL,imported_at timestamptz NOT NULL DEFAULT clock_timestamp(),metadata jsonb NOT NULL,counts jsonb NOT NULL);
CREATE TABLE image_history.source(snapshot_id bigint NOT NULL REFERENCES image_history.snapshots(id),source_table text NOT NULL,source_id bigint NOT NULL,data jsonb NOT NULL,PRIMARY KEY(snapshot_id,source_table,source_id));
CREATE INDEX image_history_unit ON image_history.source(snapshot_id,((data->>'billboardId')::bigint),source_table,source_id);
CREATE TABLE image_history.import(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),snapshot_id bigint NOT NULL REFERENCES image_history.snapshots(id));
CREATE TRIGGER image_history_immutable BEFORE UPDATE OR DELETE ON image_history.source FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE FUNCTION image_history.seed(target_snapshot bigint) RETURNS void LANGUAGE sql AS $$ INSERT INTO image_history.import VALUES(true,target_snapshot) ON CONFLICT(singleton) DO UPDATE SET snapshot_id=excluded.snapshot_id $$;
