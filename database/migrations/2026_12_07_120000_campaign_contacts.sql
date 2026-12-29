-- One canonical responsibility matrix is shared with RFP publication. Revisions
-- also change when the existing RFP command changes availability recipients.
ALTER TABLE rfp.campaign_contacts ADD COLUMN revision bigint NOT NULL DEFAULT 1 CHECK(revision>0);
ALTER TABLE rfp.campaign_contacts ADD COLUMN updated_by bigint REFERENCES users(id);
ALTER TABLE rfp.campaign_contacts ADD COLUMN updated_at timestamptz;
CREATE FUNCTION campaign.track_contact_roles() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF ROW(NEW.availability,NEW.production,NEW.contracts,NEW.pop) IS DISTINCT FROM ROW(OLD.availability,OLD.production,OLD.contracts,OLD.pop) THEN
  NEW.revision=OLD.revision+1;NEW.updated_at=clock_timestamp();
 ELSE
  NEW.revision=OLD.revision;NEW.updated_by=OLD.updated_by;NEW.updated_at=OLD.updated_at;
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER track_contact_roles BEFORE UPDATE ON rfp.campaign_contacts FOR EACH ROW EXECUTE FUNCTION campaign.track_contact_roles();
CREATE TABLE campaign.contact_audit (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL,
 actor_id bigint NOT NULL REFERENCES users(id),action text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),changes jsonb NOT NULL CHECK(jsonb_typeof(changes)='array')
);
CREATE INDEX campaign_contact_audit_campaign ON campaign.contact_audit(campaign_id,id DESC);
CREATE TABLE campaign.contact_creations (
 request_key text PRIMARY KEY,campaign_id bigint NOT NULL,actor_id bigint NOT NULL REFERENCES users(id),
 fingerprint text NOT NULL,contact_id bigint NOT NULL REFERENCES crm.contacts(id)
);
-- New business contacts/companies have no invented legacy identity or source.
ALTER TABLE crm.contacts ALTER COLUMN legacy_id DROP NOT NULL;
ALTER TABLE crm.contacts ALTER COLUMN source_snapshot_id DROP NOT NULL;
ALTER TABLE crm.contacts ALTER COLUMN legacy_row_status DROP NOT NULL;
ALTER TABLE crm.companies ALTER COLUMN legacy_id DROP NOT NULL;
ALTER TABLE crm.companies ALTER COLUMN source_snapshot_id DROP NOT NULL;
ALTER TABLE crm.companies ALTER COLUMN legacy_row_status DROP NOT NULL;
ALTER TABLE crm.audit_events DROP CONSTRAINT audit_events_action_check;
ALTER TABLE crm.audit_events ADD CONSTRAINT audit_events_action_check CHECK(action IN('created','profile_updated','deleted','restored'));
INSERT INTO activity.event_types(code,label,category,configurable) VALUES
 ('campaign_contacts_updated','Campaign contacts updated','sales',true),
 ('campaign_contact_created','Campaign contact added','sales',true);

-- Legacy availability defaults use >0 (three local rows contain 2). Other
-- profile defaults retain their documented value-2 semantics. Do not undo a
-- deliberate canonical responsibility edit when correcting this source mapping.
CREATE FUNCTION crm.correct_availability_defaults() RETURNS void LANGUAGE sql AS $$
 WITH corrected AS (
 UPDATE crm.contact_responsibilities r SET enabled=true
 WHERE r.responsibility_key='availability' AND r.source_value>0 AND NOT r.enabled
 AND NOT EXISTS(SELECT 1 FROM crm.audit_events a WHERE a.entity_type='contact' AND a.entity_id=r.contact_id
 AND (a.before_state->'responsibilities'->'availability') IS DISTINCT FROM(a.after_state->'responsibilities'->'availability'))
 RETURNING r.contact_id)
 UPDATE crm.contacts c SET revision=revision+1,updated_at=clock_timestamp(),updated_by=NULL
 WHERE c.id IN(SELECT contact_id FROM corrected)
$$;
SELECT crm.correct_availability_defaults();
ALTER FUNCTION crm.seed_from_snapshot(bigint) RENAME TO seed_before_campaign_contacts;
CREATE FUNCTION crm.seed_from_snapshot(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 PERFORM crm.seed_before_campaign_contacts(target_snapshot);
 PERFORM crm.correct_availability_defaults();
END $$;

-- Legacy getContacts skips the market predicate when no markets are requested.
-- Keep one inventory policy for both Contacts and RFP tools.
CREATE OR REPLACE FUNCTION rfp.eligible_units(s bigint,campaign bigint,vendor bigint,for_request boolean)
RETURNS TABLE(unit_id bigint) LANGUAGE sql STABLE AS $$
 SELECT b.id FROM readmodel.inventory b
 JOIN readmodel.rfp_inventory_rules i ON i.snapshot_id=b.snapshot_id AND i.unit_id=b.id
 JOIN readmodel.rfp_campaign_rules p ON p.snapshot_id=b.snapshot_id AND p.campaign_id=campaign
 JOIN crm.companies co ON co.id=b.company_id AND co.type_id=3 AND co.business_status=1 AND NOT co.is_deleted
 JOIN legacy.records cr ON cr.snapshot_id=b.snapshot_id AND cr.source_table='company' AND cr.source_id=co.legacy_id
 WHERE b.snapshot_id=s AND (vendor IS NULL OR b.company_id=vendor) AND b.row_status=1
 AND (b.status=1 OR (NOT for_request AND EXISTS(SELECT 1 FROM readmodel.rfp_availability a WHERE a.snapshot_id=s AND a.campaign_id=campaign AND a.unit_id=b.id AND a.row_status=1)))
 AND (NOT EXISTS(SELECT 1 FROM readmodel.campaign_markets m WHERE m.snapshot_id=s AND m.campaign_id=campaign)
 OR EXISTS(SELECT 1 FROM readmodel.campaign_markets m WHERE m.snapshot_id=s AND m.campaign_id=campaign AND (m.market_id=i.market_id OR m.market_id=i.cbsa_id)))
 AND (cardinality(p.format_ids)=0 OR i.type_id=ANY(p.format_ids))
 AND (p.strength NOT IN('A','B','C') OR i.strength='' OR (p.strength='A' AND i.strength='A') OR (p.strength='B' AND i.strength IN('A','B')) OR (p.strength='C' AND i.strength IN('A','B','C')))
 AND (NOT p.discount_agency OR coalesce((cr.data->>'discountAgency')::integer,0)=1)
 AND (NOT EXISTS(SELECT 1 FROM readmodel.campaign_blacklist x WHERE x.snapshot_id=s AND x.campaign_id=campaign AND x.unit_id=b.id)
 OR (for_request AND EXISTS(SELECT 1 FROM readmodel.campaign_media m WHERE m.snapshot_id=s AND m.campaign_id=campaign AND m.unit_id=b.id AND m.status=1 AND m.row_status=1)))
$$;
