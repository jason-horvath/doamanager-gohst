CREATE SCHEMA rfp;
-- Source projections preserve every source row; imperfect legacy references remain
-- in the immutable archive rather than being coerced into invalid foreign keys.
CREATE TABLE readmodel.rfp_ad_types(snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),source_row bigint NOT NULL,campaign_id bigint,type_id bigint,PRIMARY KEY(snapshot_id,source_row));
CREATE INDEX rfp_ad_types_campaign ON readmodel.rfp_ad_types(snapshot_id,campaign_id,type_id);
CREATE TABLE readmodel.rfp_campaign_rules (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),campaign_id bigint NOT NULL,
 strength text NOT NULL,format_ids bigint[] NOT NULL,discount_agency boolean NOT NULL,
 PRIMARY KEY(snapshot_id,campaign_id)
);
CREATE TABLE readmodel.rfp_inventory_rules (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),unit_id bigint NOT NULL,
 company_id bigint,type_id bigint,market_id bigint,cbsa_id bigint,strength text NOT NULL,
 is_digital boolean NOT NULL, saved_rates jsonb NOT NULL,
 PRIMARY KEY(snapshot_id,unit_id)
);
CREATE INDEX rfp_inventory_vendor ON readmodel.rfp_inventory_rules(snapshot_id,company_id,market_id,type_id);
CREATE TABLE readmodel.rfp_contacts (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),source_row bigint NOT NULL,
 campaign_id bigint,contact_id bigint,avail integer,prod integer,contract integer,pop integer,
 PRIMARY KEY(snapshot_id,source_row)
);
CREATE INDEX rfp_contacts_campaign ON readmodel.rfp_contacts(snapshot_id,campaign_id,contact_id);
CREATE TABLE readmodel.rfp_availability (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),id bigint NOT NULL,
 campaign_id bigint,unit_id bigint,available integer,row_status integer,rate_type integer,
 entered_rate numeric,four_week_rate numeric,production numeric,installation numeric,spots integer,
 start_raw text,end_raw text,notes text,created_contact_id bigint,created_raw text,
 PRIMARY KEY(snapshot_id,id)
);
CREATE INDEX rfp_availability_current ON readmodel.rfp_availability(snapshot_id,campaign_id,unit_id,id DESC) WHERE row_status=1;
CREATE TABLE readmodel.rfp_vendor_responses (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),id bigint NOT NULL,
 campaign_id bigint,company_id bigint,contact_id bigint,status integer,row_status integer,
 submitted_raw text,note text,PRIMARY KEY(snapshot_id,id)
);
CREATE INDEX rfp_vendor_response_scope ON readmodel.rfp_vendor_responses(snapshot_id,campaign_id,company_id,id DESC);
CREATE TABLE rfp.campaign_contacts (
 campaign_id bigint NOT NULL,contact_id bigint NOT NULL REFERENCES crm.contacts(id),
 availability boolean NOT NULL,production boolean NOT NULL,contracts boolean NOT NULL,pop boolean NOT NULL,
 source_snapshot_id bigint REFERENCES legacy.snapshots(id),PRIMARY KEY(campaign_id,contact_id)
);
CREATE TABLE rfp.requests (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL,
 company_id bigint NOT NULL REFERENCES crm.companies(id),source_snapshot_id bigint NOT NULL,
 state text NOT NULL CHECK(state IN('open','working','submitted','declined','cancelled')),
 revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),native boolean NOT NULL DEFAULT false,
 message text NOT NULL DEFAULT '',note text NOT NULL DEFAULT '',decline_reason text NOT NULL DEFAULT '',
 created_by bigint REFERENCES users(id),created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),submitted_at timestamptz,
 FOREIGN KEY(source_snapshot_id,campaign_id) REFERENCES readmodel.campaigns(snapshot_id,id),
 UNIQUE(campaign_id,company_id),UNIQUE(id,company_id)
);
CREATE INDEX rfp_request_vendor ON rfp.requests(company_id,id DESC);
CREATE TABLE rfp.request_recipients (
 request_id bigint NOT NULL,company_id bigint NOT NULL,contact_id bigint NOT NULL,
 email text NOT NULL,name text NOT NULL,
 FOREIGN KEY(request_id,company_id) REFERENCES rfp.requests(id,company_id),
 FOREIGN KEY(contact_id,company_id) REFERENCES crm.contacts(id,company_id),
 PRIMARY KEY(request_id,contact_id)
);
CREATE TABLE rfp.draft_lines (
 request_id bigint NOT NULL REFERENCES rfp.requests(id),unit_id bigint NOT NULL,
 data jsonb NOT NULL CHECK(jsonb_typeof(data)='object'),updated_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(request_id,unit_id)
);
CREATE TABLE rfp.submissions (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,request_id bigint NOT NULL REFERENCES rfp.requests(id),
 request_revision bigint NOT NULL,actor_id bigint NOT NULL REFERENCES users(id),contact_id bigint NOT NULL REFERENCES crm.contacts(id),
 outcome text NOT NULL CHECK(outcome IN('submitted','declined')),note text NOT NULL,decline_reason text NOT NULL,
 lines jsonb NOT NULL CHECK(jsonb_typeof(lines)='array'),created_at timestamptz NOT NULL DEFAULT now(),UNIQUE(request_id,request_revision)
);
CREATE TABLE rfp.audit_events (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,request_id bigint REFERENCES rfp.requests(id),
 campaign_id bigint NOT NULL,actor_id bigint NOT NULL REFERENCES users(id),action text NOT NULL,
 metadata jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX rfp_audit_request ON rfp.audit_events(request_id,id DESC);
-- Requests and their recipient envelope are committed atomically. Delivery is held
-- until a transport is configured; queued never means sent. Historical source mail
-- is not replayed, and no web request calls a provider.
CREATE TABLE rfp.delivery_outbox (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,request_id bigint NOT NULL REFERENCES rfp.requests(id),
 request_revision bigint NOT NULL,contact_id bigint NOT NULL REFERENCES crm.contacts(id),
 recipient_email text NOT NULL,recipient_name text NOT NULL,from_account_id bigint NOT NULL REFERENCES users(id),
 cc_owner_id bigint,subject text NOT NULL,message text NOT NULL,portal_path text NOT NULL,
 state text NOT NULL DEFAULT 'held' CHECK(state IN('held','pending','sending','sent','failed')),
 attempts integer NOT NULL DEFAULT 0,available_at timestamptz NOT NULL DEFAULT now(),
 lease_until timestamptz,sent_at timestamptz,last_error text,
 UNIQUE(request_id,request_revision,contact_id)
);
CREATE INDEX rfp_outbox_due ON rfp.delivery_outbox(state,available_at,id) WHERE state IN('pending','failed');
INSERT INTO activity.event_types(code,label,category) VALUES
 ('rfp_request_created','RFP request published','sales'),('rfp_request_reopened','RFP response reopened','sales'),
 ('rfp_request_cancelled','RFP request cancelled','sales') ON CONFLICT DO NOTHING;

CREATE FUNCTION rfp.seed_from_snapshot(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO readmodel.rfp_ad_types SELECT snapshot_id,source_id,(data->>'proposalId')::bigint,(data->>'advertisingTypeId')::bigint FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='proposal_ad_types';
 INSERT INTO readmodel.rfp_campaign_rules
 SELECT p.snapshot_id,p.id,coalesce(pr.data->>'strength',''),
 ARRAY(SELECT DISTINCT ad.type_id FROM readmodel.rfp_ad_types ad JOIN legacy.records at ON at.snapshot_id=ad.snapshot_id AND at.source_table='lu_advertisingtype' AND at.source_id=ad.type_id AND (at.data->>'rowStatus')::integer=1 WHERE ad.snapshot_id=p.snapshot_id AND ad.campaign_id=p.id),
 coalesce((agency.data->>'discountAgency')::integer,0)=1
 FROM readmodel.campaigns p JOIN legacy.records pr ON pr.snapshot_id=p.snapshot_id AND pr.source_table='proposal' AND pr.source_id=p.id
 LEFT JOIN legacy.records agency ON agency.snapshot_id=p.snapshot_id AND agency.source_table='company' AND agency.source_id=p.agency_id
 WHERE p.snapshot_id=target_snapshot;
 INSERT INTO readmodel.rfp_inventory_rules
 SELECT b.snapshot_id,b.id,b.company_id,(r.data->>'typeId')::bigint,(r.data->>'marketId')::bigint,(r.data->>'cbsaId')::bigint,
 coalesce(r.data->>'strength',''),coalesce((t.data->>'isDigital')::integer,0)=1,
 jsonb_build_object('rate',r.data->>'savedAskingPrice','bulletin',r.data->>'savedBulletinCost','production',r.data->>'savedProductionCost','installation',r.data->>'savedInstallationCost','spots',r.data->>'savedSpots','first_install',r.data->>'firstInstallIncluded','forced_production',r.data->>'savedForcedProduction')
 FROM readmodel.inventory b JOIN legacy.records r ON r.snapshot_id=b.snapshot_id AND r.source_table='billboard' AND r.source_id=b.id
 LEFT JOIN legacy.records t ON t.snapshot_id=r.snapshot_id AND t.source_table='lu_advertisingtype' AND t.source_id=(r.data->>'typeId')::bigint WHERE b.snapshot_id=target_snapshot;
 INSERT INTO readmodel.rfp_contacts SELECT snapshot_id,source_id,(data->>'proposalId')::bigint,(data->>'contactId')::bigint,(data->>'avail')::integer,(data->>'prod')::integer,(data->>'contract')::integer,(data->>'pop')::integer FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='proposal_contact';
 INSERT INTO readmodel.rfp_availability SELECT snapshot_id,source_id,(data->>'proposalId')::bigint,(data->>'billboardId')::bigint,(data->>'available')::integer,(data->>'rowStatus')::integer,(data->>'rateType')::integer,(data->>'orgInput')::numeric,(data->>'askingPrice')::numeric,(data->>'productionCost')::numeric,(data->>'installationCost')::numeric,(data->>'spots')::integer,data->>'startDate',data->>'endDate',data->>'notes',(data->>'createdByContactId')::bigint,data->>'datetime' FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='availability';
 INSERT INTO readmodel.rfp_vendor_responses SELECT snapshot_id,source_id,(data->>'proposalId')::bigint,(data->>'companyId')::bigint,(data->>'contactId')::bigint,(data->>'status')::integer,(data->>'rowStatus')::integer,data->>'dateSubmitted',data->>'noteToBuyer' FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='vendorResponse';
 INSERT INTO rfp.campaign_contacts
 SELECT pc.campaign_id,pc.contact_id,bool_or(pc.avail=1),bool_or(pc.prod=1),bool_or(pc.contract=1),bool_or(pc.pop=1),target_snapshot
 FROM readmodel.rfp_contacts pc JOIN crm.contacts ct ON ct.id=pc.contact_id
 JOIN readmodel.campaigns p ON p.snapshot_id=pc.snapshot_id AND p.id=pc.campaign_id
 WHERE pc.snapshot_id=target_snapshot GROUP BY pc.campaign_id,pc.contact_id ON CONFLICT DO NOTHING;
 WITH candidates AS (
 SELECT pc.campaign_id,ct.company_id FROM rfp.campaign_contacts pc JOIN crm.contacts ct ON ct.id=pc.contact_id WHERE pc.availability
 UNION SELECT a.campaign_id,b.company_id FROM readmodel.rfp_availability a JOIN readmodel.inventory b ON b.snapshot_id=a.snapshot_id AND b.id=a.unit_id WHERE a.snapshot_id=target_snapshot
 UNION SELECT campaign_id,company_id FROM readmodel.rfp_vendor_responses WHERE snapshot_id=target_snapshot
 UNION SELECT (data->>'proposalId')::bigint,(data->>'companyId')::bigint FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='rfp_draft'
 )
 INSERT INTO rfp.requests(campaign_id,company_id,source_snapshot_id,state,note)
 SELECT v.campaign_id,v.company_id,target_snapshot,CASE WHEN vr.status=2 THEN 'submitted' ELSE 'open' END,coalesce(vr.note,'')
 FROM candidates v JOIN readmodel.campaigns p ON p.snapshot_id=target_snapshot AND p.id=v.campaign_id
 JOIN crm.companies c ON c.id=v.company_id AND c.type_id=3
 LEFT JOIN LATERAL(SELECT status,note FROM readmodel.rfp_vendor_responses vr WHERE vr.snapshot_id=target_snapshot AND vr.campaign_id=v.campaign_id AND vr.company_id=v.company_id AND vr.row_status=1 ORDER BY vr.id DESC LIMIT 1) vr ON true
 ON CONFLICT DO NOTHING;
 INSERT INTO rfp.request_recipients(request_id,company_id,contact_id,email,name)
 SELECT q.id,q.company_id,ct.id,ct.email,trim(concat_ws(' ',ct.first_name,ct.last_name)) FROM rfp.requests q
 JOIN rfp.campaign_contacts pc ON pc.campaign_id=q.campaign_id AND pc.availability
 JOIN crm.contacts ct ON ct.id=pc.contact_id AND ct.company_id=q.company_id
 WHERE NOT q.native ON CONFLICT DO NOTHING;
END $$;
DO $$ DECLARE s bigint; BEGIN SELECT snapshot_id INTO s FROM legacy.current_snapshot; IF s IS NOT NULL THEN PERFORM rfp.seed_from_snapshot(s); END IF; END $$;

CREATE FUNCTION rfp.eligible_units(s bigint,campaign bigint,vendor bigint,for_request boolean)
RETURNS TABLE(unit_id bigint) LANGUAGE sql STABLE AS $$
 SELECT b.id FROM readmodel.inventory b
 JOIN readmodel.rfp_inventory_rules i ON i.snapshot_id=b.snapshot_id AND i.unit_id=b.id
 JOIN readmodel.rfp_campaign_rules p ON p.snapshot_id=b.snapshot_id AND p.campaign_id=campaign
 JOIN crm.companies co ON co.id=b.company_id AND co.type_id=3 AND co.business_status=1 AND NOT co.is_deleted
 JOIN legacy.records cr ON cr.snapshot_id=b.snapshot_id AND cr.source_table='company' AND cr.source_id=co.legacy_id
 WHERE b.snapshot_id=s AND b.company_id=vendor AND b.row_status=1
 AND (b.status=1 OR (NOT for_request AND EXISTS(SELECT 1 FROM readmodel.rfp_availability a WHERE a.snapshot_id=s AND a.campaign_id=campaign AND a.unit_id=b.id AND a.row_status=1)))
 AND EXISTS(SELECT 1 FROM readmodel.campaign_markets m WHERE m.snapshot_id=s AND m.campaign_id=campaign AND (m.market_id=i.market_id OR m.market_id=i.cbsa_id))
 AND (cardinality(p.format_ids)=0 OR i.type_id=ANY(p.format_ids))
 AND (p.strength NOT IN('A','B','C') OR i.strength='' OR (p.strength='A' AND i.strength='A') OR (p.strength='B' AND i.strength IN('A','B')) OR (p.strength='C' AND i.strength IN('A','B','C')))
 AND (NOT p.discount_agency OR coalesce((cr.data->>'discountAgency')::integer,0)=1)
 AND (NOT EXISTS(SELECT 1 FROM readmodel.campaign_blacklist x WHERE x.snapshot_id=s AND x.campaign_id=campaign AND x.unit_id=b.id)
 OR (for_request AND EXISTS(SELECT 1 FROM readmodel.campaign_media m WHERE m.snapshot_id=s AND m.campaign_id=campaign AND m.unit_id=b.id AND m.status=1 AND m.row_status=1)))
$$;
