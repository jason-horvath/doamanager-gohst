CREATE SCHEMA planner;
CREATE TABLE planner.runs(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL,actor_id bigint NOT NULL REFERENCES users(id),auth_version bigint NOT NULL,
 request_key text NOT NULL,request_hash text NOT NULL,criteria jsonb NOT NULL,payload jsonb NOT NULL,fingerprint text NOT NULL,
 state text NOT NULL DEFAULT 'queued' CHECK(state IN('queued','running','ready','failed','cancelled')),
 progress integer NOT NULL DEFAULT 0 CHECK(progress BETWEEN 0 AND 100),lease_token text,lease_until timestamptz,attempts integer NOT NULL DEFAULT 0,
 error text NOT NULL DEFAULT '',summary jsonb NOT NULL DEFAULT '{}',finished_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),updated_at timestamptz,created_by bigint REFERENCES users(id),updated_by bigint REFERENCES users(id),
 is_deleted boolean NOT NULL DEFAULT false,deleted_at timestamptz,deleted_by bigint REFERENCES users(id),
 UNIQUE(actor_id,campaign_id,request_key)
);
CREATE INDEX planner_queue ON planner.runs(state,id) WHERE NOT is_deleted;
CREATE INDEX planner_history ON planner.runs(campaign_id,id DESC);
CREATE TABLE planner.cards(run_id bigint NOT NULL REFERENCES planner.runs(id),board_id bigint NOT NULL,market_id bigint NOT NULL,vendor_id bigint NOT NULL,rank integer NOT NULL,score double precision,eligible boolean NOT NULL,recommended boolean NOT NULL,current boolean NOT NULL,data jsonb NOT NULL,PRIMARY KEY(run_id,board_id));
CREATE INDEX planner_cards_rank ON planner.cards(run_id,rank,board_id);
CREATE INDEX planner_cards_market ON planner.cards(run_id,market_id,rank,board_id);
CREATE INDEX planner_cards_recommended ON planner.cards(run_id,recommended,rank,board_id);
CREATE TABLE planner.commands(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL,run_id bigint NOT NULL REFERENCES planner.runs(id),actor_id bigint NOT NULL REFERENCES users(id),request_key text NOT NULL,request_hash text NOT NULL,action text NOT NULL,reason text NOT NULL,result jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),UNIQUE(actor_id,campaign_id,request_key));
CREATE TRIGGER immutable_planner_card BEFORE UPDATE OR DELETE ON planner.cards FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TRIGGER immutable_planner_command BEFORE UPDATE OR DELETE ON planner.commands FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE FUNCTION planner.protect_run()RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 IF TG_OP='DELETE' OR NEW.campaign_id IS DISTINCT FROM OLD.campaign_id OR NEW.actor_id IS DISTINCT FROM OLD.actor_id OR NEW.auth_version IS DISTINCT FROM OLD.auth_version OR NEW.request_key IS DISTINCT FROM OLD.request_key OR NEW.request_hash IS DISTINCT FROM OLD.request_hash OR NEW.criteria IS DISTINCT FROM OLD.criteria OR NEW.payload IS DISTINCT FROM OLD.payload OR NEW.fingerprint IS DISTINCT FROM OLD.fingerprint OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN RAISE EXCEPTION 'Planner input evidence is immutable';END IF;
 IF OLD.state IN('ready','failed','cancelled') AND(NEW.state IS DISTINCT FROM OLD.state OR NEW.summary IS DISTINCT FROM OLD.summary OR NEW.error IS DISTINCT FROM OLD.error)THEN RAISE EXCEPTION 'Completed planner runs are immutable; create a retry';END IF;RETURN NEW;END $$;
CREATE TRIGGER protect_planner_run BEFORE UPDATE OR DELETE ON planner.runs FOR EACH ROW EXECUTE FUNCTION planner.protect_run();
INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove,key_columns)VALUES('planner.runs','job','is_deleted',true,false,ARRAY['id']),('planner.commands','evidence','none',false,false,ARRAY['id']);
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON planner.runs FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON planner.runs FOR EACH ROW EXECUTE FUNCTION record_audit.capture();
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON planner.commands FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON planner.commands FOR EACH ROW EXECUTE FUNCTION record_audit.capture();
