-- Materialize the small active vendor cohort before inventory joins. The prior
-- planner could multiply ~10,000 source companies by thousands of boards.
CREATE OR REPLACE FUNCTION rfp.eligible_units_for_formats(s bigint,campaign bigint,vendor bigint,for_request boolean,requested bigint[])
RETURNS TABLE(unit_id bigint) LANGUAGE sql STABLE AS $$
 WITH vendor_rules AS MATERIALIZED(
 SELECT co.id,coalesce((cr.data->>'discountAgency')::integer,0)=1 discount
 FROM crm.companies co JOIN legacy.records cr ON cr.snapshot_id=s AND cr.source_table='company' AND cr.source_id=co.legacy_id
 WHERE co.type_id=3 AND co.business_status=1 AND NOT co.is_deleted
 ) SELECT b.id FROM readmodel.inventory b
 JOIN readmodel.rfp_inventory_rules i ON i.snapshot_id=b.snapshot_id AND i.unit_id=b.id
 JOIN readmodel.rfp_campaign_rules p ON p.snapshot_id=b.snapshot_id AND p.campaign_id=campaign
 JOIN vendor_rules co ON co.id=b.company_id
 WHERE b.snapshot_id=s AND (vendor IS NULL OR b.company_id=vendor) AND b.row_status=1
 AND (b.status=1 OR (NOT for_request AND EXISTS(SELECT 1 FROM readmodel.rfp_availability a WHERE a.snapshot_id=s AND a.campaign_id=campaign AND a.unit_id=b.id AND a.row_status=1)))
 AND (NOT EXISTS(SELECT 1 FROM readmodel.campaign_markets m WHERE m.snapshot_id=s AND m.campaign_id=campaign)
 OR EXISTS(SELECT 1 FROM readmodel.campaign_markets m WHERE m.snapshot_id=s AND m.campaign_id=campaign AND (m.market_id=i.market_id OR m.market_id=i.cbsa_id)))
 AND (cardinality(requested)=0 OR i.type_id=ANY(requested))
 AND (p.strength NOT IN('A','B','C') OR i.strength='' OR (p.strength='A' AND i.strength='A') OR (p.strength='B' AND i.strength IN('A','B')) OR (p.strength='C' AND i.strength IN('A','B','C')))
 AND (NOT p.discount_agency OR co.discount)
 AND (NOT EXISTS(SELECT 1 FROM readmodel.effective_campaign_blacklist x WHERE x.snapshot_id=s AND x.campaign_id=campaign AND x.unit_id=b.id)
 OR (for_request AND EXISTS(SELECT 1 FROM readmodel.effective_campaign_media m WHERE m.snapshot_id=s AND m.campaign_id=campaign AND m.unit_id=b.id AND m.status=1 AND m.row_status=1)))
$$;

