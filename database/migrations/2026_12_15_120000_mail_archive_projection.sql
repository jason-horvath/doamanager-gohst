-- Explicit, attributable repairs may change derived dates/state only, never original evidence.
CREATE TABLE mail_archive.projection_events(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,snapshot_id bigint NOT NULL REFERENCES mail_archive.snapshots(id),version integer NOT NULL,source_digest text NOT NULL,reason text NOT NULL,actor_label text NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),before_counts jsonb NOT NULL,after_counts jsonb NOT NULL,UNIQUE(snapshot_id,version));
CREATE TRIGGER archive_projection_history BEFORE UPDATE OR DELETE ON mail_archive.projection_events FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE FUNCTION mail_archive.guard_projection()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF TG_OP='UPDATE'AND current_setting('mail_archive.projection',true)='fractional_dates_v2'AND(to_jsonb(NEW)-ARRAY['state','queued_at','desired_at','sent_at','opened_at'])IS NOT DISTINCT FROM(to_jsonb(OLD)-ARRAY['state','queued_at','desired_at','sent_at','opened_at'])THEN RETURN NEW;END IF;
 RAISE EXCEPTION 'Original archive metadata is immutable outside a verified derived-date projection repair';END$$;
DROP TRIGGER archive_immutable ON mail_archive.messages;
CREATE TRIGGER archive_immutable BEFORE UPDATE OR DELETE ON mail_archive.messages FOR EACH ROW EXECUTE FUNCTION mail_archive.guard_projection();
