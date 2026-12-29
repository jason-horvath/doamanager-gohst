-- Keep independently deleted source links deleted when a newer campaign
-- removal is restored. Earlier source/audit evidence is never rewritten.
ALTER TABLE documents.links ADD COLUMN removed_by_application boolean NOT NULL DEFAULT false;
ALTER TABLE documents.files ADD UNIQUE(document_id,id);
ALTER TABLE documents.records ADD CONSTRAINT document_file_owner FOREIGN KEY(id,current_file) REFERENCES documents.files(document_id,id);
ALTER TABLE documents.files ADD CONSTRAINT document_native_file CHECK(created_by IS NULL OR (size>0 AND length(digest)=64));
CREATE TRIGGER retain_document_records BEFORE DELETE ON documents.records FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TRIGGER retain_document_links BEFORE DELETE ON documents.links FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
