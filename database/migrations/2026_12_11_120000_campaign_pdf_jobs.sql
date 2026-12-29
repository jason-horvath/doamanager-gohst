CREATE SCHEMA campaign_pdf;
CREATE TABLE campaign_pdf.jobs(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL,actor_id bigint NOT NULL REFERENCES users(id),auth_version bigint NOT NULL,
 request_key text NOT NULL,request_hash text NOT NULL,payload jsonb NOT NULL,
 state text NOT NULL DEFAULT 'queued' CHECK(state IN('queued','running','ready','failed','cancelled')),progress integer NOT NULL DEFAULT 0 CHECK(progress BETWEEN 0 AND 100),
 lease_token text,lease_until timestamptz,attempts integer NOT NULL DEFAULT 0,error text NOT NULL DEFAULT '',
 artifact_key text,artifact_digest text,artifact_size bigint,artifact_name text,manifest jsonb NOT NULL DEFAULT '[]',
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),finished_at timestamptz,UNIQUE(actor_id,campaign_id,request_key)
);
CREATE INDEX campaign_pdf_queue ON campaign_pdf.jobs(state,id);
CREATE INDEX campaign_pdf_history ON campaign_pdf.jobs(campaign_id,id DESC);
CREATE TABLE campaign_pdf.events(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,job_id bigint NOT NULL REFERENCES campaign_pdf.jobs(id),actor_id bigint REFERENCES users(id),action text NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),metadata jsonb NOT NULL DEFAULT '{}');
CREATE TRIGGER immutable_pdf_events BEFORE UPDATE OR DELETE ON campaign_pdf.events FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE FUNCTION campaign_pdf.protect_snapshot() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' OR NEW.campaign_id IS DISTINCT FROM OLD.campaign_id OR NEW.actor_id IS DISTINCT FROM OLD.actor_id OR NEW.auth_version IS DISTINCT FROM OLD.auth_version OR NEW.request_key IS DISTINCT FROM OLD.request_key OR NEW.request_hash IS DISTINCT FROM OLD.request_hash OR NEW.payload IS DISTINCT FROM OLD.payload OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN RAISE EXCEPTION 'Campaign PDF input snapshots are immutable'; END IF;
 IF OLD.state='ready' AND (NEW.state IS DISTINCT FROM OLD.state OR NEW.artifact_key IS DISTINCT FROM OLD.artifact_key OR NEW.artifact_digest IS DISTINCT FROM OLD.artifact_digest OR NEW.artifact_size IS DISTINCT FROM OLD.artifact_size OR NEW.manifest IS DISTINCT FROM OLD.manifest) THEN RAISE EXCEPTION 'Completed PDF bytes and provenance are immutable'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER protect_pdf_snapshot BEFORE UPDATE OR DELETE ON campaign_pdf.jobs FOR EACH ROW EXECUTE FUNCTION campaign_pdf.protect_snapshot();
INSERT INTO activity.event_types(code,label,category) VALUES('campaign_pdf_requested','Campaign PDF requested','sales'),('campaign_pdf_ready','Campaign PDF ready','sales') ON CONFLICT DO NOTHING;
CREATE TABLE campaign_pdf.settings(campaign_id bigint PRIMARY KEY,format text NOT NULL CHECK(format IN('both','id','unitNumber')),revision bigint NOT NULL,actor_id bigint NOT NULL REFERENCES users(id));
CREATE TABLE campaign_pdf.settings_history(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL,actor_id bigint NOT NULL REFERENCES users(id),revision bigint NOT NULL,before_format text NOT NULL,after_format text NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp());
CREATE TRIGGER immutable_pdf_settings_history BEFORE UPDATE OR DELETE ON campaign_pdf.settings_history FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TABLE campaign_pdf.direction_snapshots(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,digest text UNIQUE NOT NULL,captured_at timestamptz NOT NULL,rows jsonb NOT NULL);
CREATE TABLE campaign_pdf.directions(source_id bigint PRIMARY KEY,data jsonb NOT NULL,snapshot_id bigint NOT NULL REFERENCES campaign_pdf.direction_snapshots(id));
CREATE TRIGGER immutable_pdf_direction_snapshot BEFORE UPDATE OR DELETE ON campaign_pdf.direction_snapshots FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
