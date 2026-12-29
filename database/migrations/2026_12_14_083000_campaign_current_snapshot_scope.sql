-- Anchor the archive primary-key prefix inside the source arm of the union.
-- An outer current-snapshot join could otherwise scan every archived snapshot.
CREATE OR REPLACE VIEW campaign.effective AS
 SELECT r.snapshot_id,r.source_table,r.source_id,r.data||coalesce(b.content,'{}')||CASE WHEN d.campaign_id IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('dueDate',coalesce(to_char(d.vendor_due,'YYYY-MM-DD HH24:MI:SS'),''),'clientDueDate',coalesce(to_char(d.client_due,'YYYY-MM-DD HH24:MI:SS'),'')) END data
 FROM legacy.records r LEFT JOIN campaign.briefs b ON b.campaign_id=r.source_id LEFT JOIN rfp.campaign_settings d ON d.campaign_id=r.source_id
 WHERE r.source_table='proposal' AND r.snapshot_id=(SELECT snapshot_id FROM legacy.current_snapshot) AND NOT EXISTS(SELECT 1 FROM campaign.records n WHERE n.campaign_id=r.source_id)
 UNION ALL
 SELECT s.snapshot_id,'proposal',n.campaign_id,n.data||coalesce(b.content,'{}')||jsonb_build_object('id',n.campaign_id,'rowStatus',CASE WHEN n.is_deleted THEN 0 ELSE 1 END,'version',coalesce(v.number,nullif(n.data->>'version','')::integer,1))||CASE WHEN d.campaign_id IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('dueDate',coalesce(to_char(d.vendor_due,'YYYY-MM-DD HH24:MI:SS'),''),'clientDueDate',coalesce(to_char(d.client_due,'YYYY-MM-DD HH24:MI:SS'),'')) END
 FROM campaign.records n CROSS JOIN legacy.current_snapshot s JOIN campaign.briefs b ON b.campaign_id=n.campaign_id LEFT JOIN campaign.counters v ON v.campaign_id=n.campaign_id LEFT JOIN rfp.campaign_settings d ON d.campaign_id=n.campaign_id;
