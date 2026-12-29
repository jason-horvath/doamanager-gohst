-- Retain the original typed source snapshot when an association is removed or restored.
CREATE OR REPLACE FUNCTION documents.typed_owner() RETURNS trigger LANGUAGE plpgsql AS $$ DECLARE snap bigint;BEGIN
 IF TG_OP='UPDATE' AND ROW(NEW.document_id,NEW.owner_type,NEW.owner_id,NEW.vendor_id,NEW.source_table,NEW.legacy_id) IS DISTINCT FROM ROW(OLD.document_id,OLD.owner_type,OLD.owner_id,OLD.vendor_id,OLD.source_table,OLD.legacy_id) THEN RAISE EXCEPTION 'Remove the old document association and create a new one; ownership provenance cannot be rewritten';END IF;
 IF NEW.source_table IS NOT NULL THEN RETURN NEW;END IF;
 IF TG_OP='UPDATE' AND (OLD.company_id IS NOT NULL OR OLD.campaign_snapshot_id IS NOT NULL OR OLD.inventory_snapshot_id IS NOT NULL) THEN
 NEW.company_id=OLD.company_id;NEW.campaign_snapshot_id=OLD.campaign_snapshot_id;NEW.campaign_id=OLD.campaign_id;NEW.inventory_snapshot_id=OLD.inventory_snapshot_id;NEW.inventory_id=OLD.inventory_id;RETURN NEW;END IF;
 SELECT snapshot_id INTO snap FROM legacy.current_snapshot;
 NEW.company_id=NULL;NEW.campaign_id=NULL;NEW.campaign_snapshot_id=NULL;NEW.inventory_id=NULL;NEW.inventory_snapshot_id=NULL;
 IF NEW.owner_type=1 THEN NEW.company_id=NEW.owner_id;
 ELSIF NEW.owner_type IN(2,6) THEN NEW.campaign_id=NEW.owner_id;NEW.campaign_snapshot_id=snap;IF NEW.owner_type=6 THEN NEW.company_id=NEW.vendor_id;END IF;
 ELSIF NEW.owner_type=3 THEN NEW.inventory_id=NEW.owner_id;NEW.inventory_snapshot_id=snap;
 ELSE RAISE EXCEPTION 'Native document associations require a supported typed owner';END IF;
 IF NEW.document_id IS NULL OR NEW.owner_id<=0 OR NEW.owner_type IN(2,3,6) AND snap IS NULL THEN RAISE EXCEPTION 'Document association needs an existing document and owner';END IF;
 RETURN NEW;END $$;
