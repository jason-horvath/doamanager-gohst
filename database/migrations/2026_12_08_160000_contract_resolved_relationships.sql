-- Keep source IDs even when their parent is absent. Verified canonical links
-- are nullable and restrictive, independently of immutable commercial facts.
ALTER TABLE contracts.records ADD COLUMN resolved_company_id bigint REFERENCES crm.companies(id) ON DELETE RESTRICT;
ALTER TABLE contracts.records ADD COLUMN resolved_campaign_snapshot_id bigint REFERENCES legacy.snapshots(id) ON DELETE RESTRICT;
ALTER TABLE contracts.records ADD COLUMN resolved_campaign_id bigint;
ALTER TABLE contracts.records ADD CONSTRAINT contract_resolved_campaign FOREIGN KEY(resolved_campaign_snapshot_id,resolved_campaign_id) REFERENCES readmodel.campaigns(snapshot_id,id) ON DELETE RESTRICT;
ALTER TABLE contracts.records ADD CONSTRAINT contract_company_identity CHECK(resolved_company_id IS NULL OR resolved_company_id=party_id);
ALTER TABLE contracts.records ADD CONSTRAINT contract_campaign_identity CHECK(resolved_campaign_id IS NULL OR resolved_campaign_id=campaign_id);
ALTER TABLE contracts.records ADD CONSTRAINT contract_campaign_pair CHECK((resolved_campaign_id IS NULL)=(resolved_campaign_snapshot_id IS NULL));
UPDATE contracts.records r SET resolved_company_id=(SELECT id FROM crm.companies c WHERE c.id=r.party_id),
 resolved_campaign_snapshot_id=(SELECT p.snapshot_id FROM readmodel.campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=r.campaign_id),
 resolved_campaign_id=(SELECT p.id FROM readmodel.campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=r.campaign_id);
CREATE FUNCTION contracts.resolve_relationships() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 NEW.resolved_company_id:=(SELECT id FROM crm.companies WHERE id=NEW.party_id);
 SELECT p.snapshot_id,p.id INTO NEW.resolved_campaign_snapshot_id,NEW.resolved_campaign_id FROM readmodel.campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=NEW.campaign_id;
 IF NEW.legacy_id IS NULL THEN
  IF NEW.kind<>'profile' AND NEW.resolved_campaign_id IS NULL THEN RAISE EXCEPTION 'Native contract record requires a verified campaign'; END IF;
  IF NEW.party_id>0 AND NEW.resolved_company_id IS NULL THEN RAISE EXCEPTION 'Native contract record requires a verified business party'; END IF;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER resolve_contract_relationships BEFORE INSERT OR UPDATE OF campaign_id,party_id,legacy_id ON contracts.records FOR EACH ROW EXECUTE FUNCTION contracts.resolve_relationships();
CREATE INDEX contract_resolved_company ON contracts.records(resolved_company_id,kind,id DESC) WHERE resolved_company_id IS NOT NULL;
CREATE INDEX contract_resolved_campaign ON contracts.records(resolved_campaign_snapshot_id,resolved_campaign_id) WHERE resolved_campaign_id IS NOT NULL;
