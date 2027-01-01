ALTER TABLE mail_archive.snapshots ADD COLUMN importer text NOT NULL DEFAULT 'Mail archive import CLI';
ALTER TABLE mail_archive.snapshots DROP CONSTRAINT snapshots_state_check;
ALTER TABLE mail_archive.snapshots ADD CHECK(state IN('loading','complete','failed'));
CREATE FUNCTION mail_archive.protect_snapshot()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF TG_OP='DELETE'OR OLD.state IN('complete','failed')OR ROW(NEW.id,NEW.digest,NEW.metadata,NEW.counts,NEW.captured_at,NEW.imported_by,NEW.created_at,NEW.importer)IS DISTINCT FROM ROW(OLD.id,OLD.digest,OLD.metadata,OLD.counts,OLD.captured_at,OLD.imported_by,OLD.created_at,OLD.importer)OR NEW.processed<OLD.processed THEN RAISE EXCEPTION 'Archive provenance and completed imports are immutable';END IF;RETURN NEW;END$$;
CREATE TRIGGER archive_provenance BEFORE UPDATE OR DELETE ON mail_archive.snapshots FOR EACH ROW EXECUTE FUNCTION mail_archive.protect_snapshot();
CREATE FUNCTION mail_archive.activate_complete()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF NOT EXISTS(SELECT 1 FROM mail_archive.snapshots WHERE id=NEW.snapshot_id AND state='complete')THEN RAISE EXCEPTION 'Only a reconciled complete archive may be activated';END IF;RETURN NEW;END$$;
CREATE TRIGGER archive_activation BEFORE INSERT OR UPDATE ON mail_archive.current FOR EACH ROW EXECUTE FUNCTION mail_archive.activate_complete();
