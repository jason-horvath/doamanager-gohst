CREATE OR REPLACE FUNCTION campaign_pdf.protect_snapshot() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' OR NEW.campaign_id IS DISTINCT FROM OLD.campaign_id OR NEW.actor_id IS DISTINCT FROM OLD.actor_id OR NEW.auth_version IS DISTINCT FROM OLD.auth_version OR NEW.request_key IS DISTINCT FROM OLD.request_key OR NEW.request_hash IS DISTINCT FROM OLD.request_hash OR NEW.payload IS DISTINCT FROM OLD.payload OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN RAISE EXCEPTION 'Campaign PDF input snapshots are immutable'; END IF;
 IF OLD.state IN('ready','failed','cancelled') AND NEW IS DISTINCT FROM OLD THEN RAISE EXCEPTION 'Completed PDF requests and provenance are immutable'; END IF;
 RETURN NEW;
END $$;
ALTER TABLE campaign_pdf.jobs ADD CONSTRAINT ready_pdf_artifact CHECK(state<>'ready' OR (artifact_key IS NOT NULL AND artifact_digest IS NOT NULL AND artifact_size>0 AND artifact_name IS NOT NULL AND artifact_digest ~ '^[0-9a-f]{64}$' AND progress=100));
