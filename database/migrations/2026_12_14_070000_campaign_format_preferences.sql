-- Source preferences are immutable. Native selections are revisioned and audited.
CREATE TABLE campaign.format_preferences(
 campaign_id bigint PRIMARY KEY REFERENCES campaign.briefs(campaign_id),
 format_ids bigint[] NOT NULL, revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),
 reason text NOT NULL CHECK(length(reason) BETWEEN 1 AND 500),
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),created_by bigint REFERENCES users(id),
 updated_at timestamptz,updated_by bigint REFERENCES users(id)
);
INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove,key_columns)
 VALUES('campaign.format_preferences','record','none',true,false,ARRAY['campaign_id']);
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON campaign.format_preferences FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON campaign.format_preferences FOR EACH ROW EXECUTE FUNCTION record_audit.capture();
CREATE TABLE campaign.format_events(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),
 revision bigint NOT NULL,actor_id bigint NOT NULL REFERENCES users(id),reason text NOT NULL,
 before_ids bigint[] NOT NULL,after_ids bigint[] NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 UNIQUE(campaign_id,revision)
);
CREATE INDEX campaign_format_history ON campaign.format_events(campaign_id,id DESC);
CREATE TRIGGER campaign_format_evidence BEFORE UPDATE OR DELETE ON campaign.format_events FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE VIEW readmodel.effective_rfp_campaign_rules AS
 SELECT p.snapshot_id,p.campaign_id,p.strength,
 CASE WHEN n.campaign_id IS NULL THEN p.format_ids ELSE ARRAY(
 SELECT DISTINCT t.source_id FROM legacy.records t WHERE t.snapshot_id=p.snapshot_id
 AND t.source_table='lu_advertisingtype' AND t.source_id=ANY(n.format_ids) AND t.data->>'rowStatus'='1' ORDER BY t.source_id) END format_ids,p.discount_agency
 FROM readmodel.rfp_campaign_rules p LEFT JOIN campaign.format_preferences n ON n.campaign_id=p.campaign_id;
CREATE OR REPLACE FUNCTION rfp.eligible_units_for_formats(s bigint,campaign bigint,vendor bigint,for_request boolean,requested bigint[])
RETURNS TABLE(unit_id bigint) LANGUAGE sql STABLE AS $$
 SELECT b.id FROM readmodel.inventory b
 JOIN readmodel.rfp_inventory_rules i ON i.snapshot_id=b.snapshot_id AND i.unit_id=b.id
 JOIN readmodel.effective_rfp_campaign_rules p ON p.snapshot_id=b.snapshot_id AND p.campaign_id=campaign
 JOIN crm.companies co ON co.id=b.company_id AND co.type_id=3 AND co.business_status=1 AND NOT co.is_deleted
 JOIN legacy.records cr ON cr.snapshot_id=b.snapshot_id AND cr.source_table='company' AND cr.source_id=co.legacy_id
 WHERE b.snapshot_id=s AND (vendor IS NULL OR b.company_id=vendor) AND b.row_status=1
 AND (b.status=1 OR (NOT for_request AND EXISTS(SELECT 1 FROM readmodel.rfp_availability a WHERE a.snapshot_id=s AND a.campaign_id=campaign AND a.unit_id=b.id AND a.row_status=1)))
 AND (NOT EXISTS(SELECT 1 FROM readmodel.campaign_markets m WHERE m.snapshot_id=s AND m.campaign_id=campaign)
 OR EXISTS(SELECT 1 FROM readmodel.campaign_markets m WHERE m.snapshot_id=s AND m.campaign_id=campaign AND (m.market_id=i.market_id OR m.market_id=i.cbsa_id)))
 AND (cardinality(requested)=0 OR i.type_id=ANY(requested))
 AND (p.strength NOT IN('A','B','C') OR i.strength='' OR (p.strength='A' AND i.strength='A') OR (p.strength='B' AND i.strength IN('A','B')) OR (p.strength='C' AND i.strength IN('A','B','C')))
 AND (NOT p.discount_agency OR coalesce((cr.data->>'discountAgency')::integer,0)=1)
 AND (NOT EXISTS(SELECT 1 FROM readmodel.effective_campaign_blacklist x WHERE x.snapshot_id=s AND x.campaign_id=campaign AND x.unit_id=b.id)
 OR (for_request AND EXISTS(SELECT 1 FROM readmodel.effective_campaign_media m WHERE m.snapshot_id=s AND m.campaign_id=campaign AND m.unit_id=b.id AND m.status=1 AND m.row_status=1)))
$$;

CREATE OR REPLACE FUNCTION rfp.eligible_units(s bigint,campaign bigint,vendor bigint,for_request boolean)
RETURNS TABLE(unit_id bigint) LANGUAGE sql STABLE AS $$
 SELECT e.unit_id FROM readmodel.effective_rfp_campaign_rules p
 CROSS JOIN LATERAL rfp.eligible_units_for_formats(s,campaign,vendor,for_request,p.format_ids) e
 WHERE p.snapshot_id=s AND p.campaign_id=campaign
$$;
