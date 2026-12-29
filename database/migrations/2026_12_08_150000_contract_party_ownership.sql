-- Source agency agreements belong to their stored clientId. Keep agencyId
-- separately in the immutable facts; never guess ownership from a contact.
CREATE OR REPLACE FUNCTION contracts.seed(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
DECLARE previous bigint;
BEGIN
 PERFORM pg_advisory_xact_lock(617230430);
 SELECT snapshot_id INTO previous FROM contracts.import;
 IF previous IS NOT NULL THEN
  IF EXISTS((SELECT source_table,source_id,data FROM contracts.source WHERE snapshot_id=previous EXCEPT SELECT source_table,source_id,data FROM contracts.source WHERE snapshot_id=target_snapshot) UNION ALL (SELECT source_table,source_id,data FROM contracts.source WHERE snapshot_id=target_snapshot EXCEPT SELECT source_table,source_id,data FROM contracts.source WHERE snapshot_id=previous)) THEN RAISE EXCEPTION 'Contract source drift requires reviewed merge; historical and native records were not overwritten'; END IF;
 ELSE
  INSERT INTO contracts.records(kind,id,legacy_id,campaign_id,party_id,data,is_deleted)
  SELECT CASE source_table WHEN 'insertion_order' THEN 'vendor' WHEN 'agency_contract' THEN 'agency' WHEN 'insertion_order_custom_line_items' THEN 'line' WHEN 'insertionOrderNotes' THEN 'note' WHEN 'insertionOrderDocuments' THEN 'attachment' WHEN 'vendor_billing_profile' THEN 'profile' WHEN 'proposal_vendor_billing_profile' THEN 'selection' WHEN 'insertion_order_approval' THEN 'approval' ELSE 'mbox' END,
   source_id,source_id,coalesce((data->>'proposalId')::bigint,0),coalesce((CASE WHEN source_table='agency_contract' THEN data->>'clientId' ELSE coalesce(data->>'vendorId',data->>'companyId',data->>'agencyId') END)::bigint,0),data,
   CASE WHEN data ? 'rowStatus' THEN coalesce(data->>'rowStatus','0')<>'1' ELSE false END
  FROM contracts.source WHERE snapshot_id=target_snapshot;
 END IF;
 INSERT INTO contracts.import VALUES(true,target_snapshot) ON CONFLICT(singleton) DO UPDATE SET snapshot_id=excluded.snapshot_id;
END $$;
