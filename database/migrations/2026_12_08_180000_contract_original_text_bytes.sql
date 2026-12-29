-- PHP string lengths count pre-transcoding bytes. Preserve text values AND the
-- original bytes/column charset so historical arrays can be decoded safely.
ALTER TABLE contracts.source ADD COLUMN raw_columns jsonb NOT NULL DEFAULT '{}';
ALTER TABLE contracts.records ADD COLUMN original_source_bytes jsonb NOT NULL DEFAULT '{}';
ALTER TABLE contracts.records ADD COLUMN original_source_encodings jsonb NOT NULL DEFAULT '{}';
ALTER TABLE contracts.records ADD COLUMN bytes_snapshot_id bigint REFERENCES contracts.snapshots(id);
ALTER FUNCTION contracts.seed(bigint) RENAME TO seed_logical_records;
CREATE FUNCTION contracts.seed(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
DECLARE previous bigint;
BEGIN
 PERFORM pg_advisory_xact_lock(617230430);
 SELECT snapshot_id INTO previous FROM contracts.import;
 IF previous IS NOT NULL AND EXISTS(
  SELECT 1 FROM contracts.source old JOIN contracts.source fresh ON fresh.snapshot_id=target_snapshot AND fresh.source_table=old.source_table AND fresh.source_id=old.source_id
  WHERE old.snapshot_id=previous AND old.raw_columns<>'{}' AND old.raw_columns IS DISTINCT FROM fresh.raw_columns
 ) THEN RAISE EXCEPTION 'Original contract bytes changed; reviewed source merge required'; END IF;
 PERFORM contracts.seed_logical_records(target_snapshot);
 -- A v1 export can be enriched once with verified original bytes. Neither
 -- source logical fields nor native edits, revisions or signatures are changed.
 UPDATE contracts.records r SET original_source_bytes=s.raw_columns,bytes_snapshot_id=target_snapshot,
 original_source_encodings=coalesce((SELECT jsonb_object_agg(c->>'name',c->>'charset') FROM contracts.snapshots snapshot CROSS JOIN LATERAL jsonb_array_elements(snapshot.metadata->'columns'->s.source_table) c WHERE snapshot.id=target_snapshot AND coalesce(c->>'charset','')<>''),'{}')
 FROM contracts.source s WHERE s.snapshot_id=target_snapshot AND s.source_id=r.legacy_id AND r.original_source_bytes='{}' AND s.raw_columns<>'{}' AND
 r.kind=CASE s.source_table WHEN 'insertion_order' THEN 'vendor' WHEN 'agency_contract' THEN 'agency' WHEN 'insertion_order_custom_line_items' THEN 'line' WHEN 'insertionOrderNotes' THEN 'note' WHEN 'insertionOrderDocuments' THEN 'attachment' WHEN 'vendor_billing_profile' THEN 'profile' WHEN 'proposal_vendor_billing_profile' THEN 'selection' WHEN 'insertion_order_approval' THEN 'approval' ELSE 'mbox' END;
END $$;
CREATE FUNCTION contracts.protect_original_bytes() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.original_source_bytes<>'{}' AND (NEW.original_source_bytes IS DISTINCT FROM OLD.original_source_bytes OR NEW.original_source_encodings IS DISTINCT FROM OLD.original_source_encodings OR NEW.bytes_snapshot_id IS DISTINCT FROM OLD.bytes_snapshot_id) THEN RAISE EXCEPTION 'Original contract byte evidence is immutable'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER immutable_original_contract_bytes BEFORE UPDATE ON contracts.records FOR EACH ROW EXECUTE FUNCTION contracts.protect_original_bytes();
-- Retain any earlier reconstructed document too. More complete original-byte
-- evidence has a different fingerprint; it must not overwrite the earlier file.
ALTER TABLE contracts.document_artifacts DROP CONSTRAINT document_artifacts_pkey;
ALTER TABLE contracts.document_artifacts ADD PRIMARY KEY(kind,record_id,revision,unit_format,document_hash);
