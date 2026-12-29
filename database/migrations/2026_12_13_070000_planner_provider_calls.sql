CREATE TABLE planner.provider_calls(
 run_id bigint PRIMARY KEY REFERENCES planner.runs(id),request_hash text NOT NULL,prompt_version text NOT NULL,
 state text NOT NULL CHECK(state IN('started','ready','failed')),result jsonb NOT NULL DEFAULT '{}',
 started_at timestamptz NOT NULL DEFAULT clock_timestamp(),completed_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),updated_at timestamptz,
 created_by bigint REFERENCES users(id),updated_by bigint REFERENCES users(id),campaign_id bigint NOT NULL
);
CREATE FUNCTION planner.protect_provider_call()RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 IF TG_OP='DELETE' OR NEW.run_id IS DISTINCT FROM OLD.run_id OR NEW.request_hash IS DISTINCT FROM OLD.request_hash OR NEW.prompt_version IS DISTINCT FROM OLD.prompt_version OR NEW.campaign_id IS DISTINCT FROM OLD.campaign_id OR OLD.state<>'started' THEN RAISE EXCEPTION 'Provider call evidence is immutable after completion';END IF;RETURN NEW;END $$;
CREATE TRIGGER protect_provider_call BEFORE UPDATE OR DELETE ON planner.provider_calls FOR EACH ROW EXECUTE FUNCTION planner.protect_provider_call();
INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove,key_columns)VALUES('planner.provider_calls','evidence','none',true,false,ARRAY['run_id']);
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON planner.provider_calls FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON planner.provider_calls FOR EACH ROW EXECUTE FUNCTION record_audit.capture();
