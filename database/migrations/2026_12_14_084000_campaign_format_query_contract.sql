-- Shared format membership for current planning. Old captures without an RFP
-- rules projection retain their explicit original association semantics.
CREATE VIEW readmodel.effective_rfp_ad_types AS
 SELECT p.snapshot_id,p.campaign_id*10000+t.ordinality source_row,p.campaign_id,t.id type_id
 FROM readmodel.effective_rfp_campaign_rules p CROSS JOIN LATERAL unnest(p.format_ids)WITH ORDINALITY t(id,ordinality)
 UNION ALL SELECT a.* FROM readmodel.rfp_ad_types a WHERE NOT EXISTS(SELECT 1 FROM readmodel.effective_rfp_campaign_rules p WHERE p.snapshot_id=a.snapshot_id AND p.campaign_id=a.campaign_id);
