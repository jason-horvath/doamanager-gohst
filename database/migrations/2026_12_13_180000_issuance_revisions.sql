-- The shared audit stamp records lifecycle metadata; business version counters
-- are feature-owned. Advance issuance versions on meaningful state/config edits.
CREATE FUNCTION financial.stamp_issuance_revision() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF record_audit.content(to_jsonb(NEW)) IS DISTINCT FROM record_audit.content(to_jsonb(OLD)) THEN
  NEW.revision=OLD.revision+1;
 ELSE
  NEW.revision=OLD.revision;
 END IF;
 RETURN NEW;
END $$;
DO $$DECLARE t text;BEGIN
 FOREACH t IN ARRAY ARRAY['issuance_mappings','issuance_numbers','issuance_batches','issuance_documents','issuance_claims'] LOOP
  EXECUTE format('CREATE TRIGGER zy_issuance_revision BEFORE UPDATE ON financial.%I FOR EACH ROW EXECUTE FUNCTION financial.stamp_issuance_revision()',t);
 END LOOP;
END $$;
