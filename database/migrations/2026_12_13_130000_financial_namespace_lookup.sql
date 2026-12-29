-- A singleton namespace mapping is a scalar lookup. A LEFT JOIN to the empty
-- connection table inflated estimates enough to trigger expensive JIT planning
-- for a few thousand archived observations. Keep identity and retained facts intact.
CREATE OR REPLACE VIEW financial.active_observations AS SELECT o.id,o.snapshot_id,o.source_id,o.item_key,o.campaign_id,o.source_campaign_id,
 CASE WHEN o.namespace='legacy-quickbooks' THEN coalesce((SELECT 'qbo:'||environment||':'||realm_id FROM financial.quickbooks_connection WHERE id AND legacy_alias AND NOT is_deleted),o.namespace) ELSE o.namespace END namespace,o.namespace original_namespace,
 o.kind,o.external_id,o.target_kind,o.target_id,o.status,o.number,o.currency,o.amount,o.balance,o.requested_amount,o.transaction_date,o.due_date,o.observed_on,o.batch_key,o.party_ref,o.problem,o.details,o.statement_id
 FROM financial.observations o LEFT JOIN financial.statement_batches b ON b.id=o.statement_id
 WHERE(o.snapshot_id=(SELECT snapshot_id FROM financial.import) OR b.state='confirmed' AND NOT b.is_deleted);
