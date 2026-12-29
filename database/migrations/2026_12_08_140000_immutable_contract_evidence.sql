CREATE FUNCTION contracts.reject_evidence_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN RAISE EXCEPTION 'Contract evidence is append-only'; END $$;
CREATE TRIGGER immutable_contract_events BEFORE UPDATE OR DELETE ON contracts.events FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TRIGGER immutable_contract_artifacts BEFORE UPDATE OR DELETE ON contracts.document_artifacts FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TRIGGER immutable_contract_assets BEFORE UPDATE OR DELETE ON contracts.assets FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TRIGGER immutable_contract_source BEFORE UPDATE OR DELETE ON contracts.source FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
