-- Native proposal records overlay source evidence; source projections are never edited.
CREATE SEQUENCE campaign.native_id START 1000000000 MAXVALUE 2147483647;
CREATE TABLE campaign.records(
 campaign_id bigint PRIMARY KEY REFERENCES campaign.briefs(campaign_id),source_snapshot_id bigint REFERENCES legacy.snapshots(id),source_data jsonb,
 data jsonb NOT NULL CHECK(jsonb_typeof(data)='object'),revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),
 duplicated_from bigint REFERENCES campaign.briefs(campaign_id),reason text NOT NULL,
 is_deleted boolean NOT NULL DEFAULT false,created_at timestamptz,created_by bigint REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id),deleted_at timestamptz,deleted_by bigint REFERENCES users(id)
);
CREATE INDEX campaign_native_agency ON campaign.records(((data->>'agencyId')::bigint),campaign_id);
CREATE INDEX campaign_native_client ON campaign.records(((data->>'clientId')::bigint),campaign_id);
CREATE INDEX campaign_native_stage ON campaign.records(((data->>'status')::integer),is_deleted,campaign_id);
CREATE TABLE campaign.counters(campaign_id bigint PRIMARY KEY REFERENCES campaign.briefs(campaign_id),number integer NOT NULL CHECK(number>0));
CREATE TABLE campaign.versions(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),number integer NOT NULL,
 actor_id bigint REFERENCES users(id),reason text NOT NULL,digest text NOT NULL,payload jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),UNIQUE(campaign_id,number)
);
CREATE INDEX campaign_version_page ON campaign.versions(campaign_id,id DESC);
CREATE TABLE campaign.command_receipts(actor_id bigint NOT NULL REFERENCES users(id),campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),request_key text NOT NULL,digest text NOT NULL,result jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),PRIMARY KEY(actor_id,request_key));
CREATE TABLE campaign.market_preferences(campaign_id bigint PRIMARY KEY REFERENCES campaign.briefs(campaign_id),market_ids bigint[] NOT NULL,revision bigint NOT NULL DEFAULT 1,created_at timestamptz,created_by bigint REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id));
CREATE TABLE campaign.audience_preferences(campaign_id bigint PRIMARY KEY REFERENCES campaign.briefs(campaign_id),audiences jsonb NOT NULL CHECK(jsonb_typeof(audiences)='array'),revision bigint NOT NULL DEFAULT 1,created_at timestamptz,created_by bigint REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id));
CREATE TABLE campaign.media_details(id bigint PRIMARY KEY DEFAULT nextval('campaign_media.native_id'),campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),media_id bigint NOT NULL REFERENCES campaign_media.entries(id),data jsonb NOT NULL,source_id bigint,created_at timestamptz,created_by bigint REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id));
CREATE INDEX native_campaign_details ON campaign.media_details(campaign_id,media_id,id);
CREATE TABLE crm.products(id bigint PRIMARY KEY DEFAULT nextval('campaign.native_id'),company_id bigint NOT NULL REFERENCES crm.companies(id),name text NOT NULL,code text NOT NULL,is_deleted boolean NOT NULL DEFAULT false,revision bigint NOT NULL DEFAULT 1,created_at timestamptz,created_by bigint REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id),deleted_at timestamptz,deleted_by bigint REFERENCES users(id));
CREATE UNIQUE INDEX crm_product_code ON crm.products(company_id,lower(code)) WHERE NOT is_deleted;
CREATE INDEX crm_product_owner ON crm.products(company_id,lower(name),id) WHERE NOT is_deleted;
DO $$DECLARE t text;BEGIN FOREACH t IN ARRAY ARRAY['campaign.versions','campaign.command_receipts']LOOP EXECUTE format('CREATE TRIGGER proposal_evidence_guard BEFORE UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation()',t);END LOOP;END$$;
INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove,key_columns)VALUES
 ('campaign.records','record','is_deleted',true,false,ARRAY['campaign_id']),('campaign.market_preferences','record','none',true,false,ARRAY['campaign_id']),('campaign.audience_preferences','record','none',true,false,ARRAY['campaign_id']),('campaign.media_details','record','none',true,false,ARRAY['id']),('crm.products','record','is_deleted',true,false,ARRAY['id']);
DO $$DECLARE t text;BEGIN FOREACH t IN ARRAY ARRAY['campaign.records','campaign.market_preferences','campaign.audience_preferences','campaign.media_details','crm.products']LOOP
 EXECUTE format('CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION record_audit.stamp()',t);
 EXECUTE format('CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION record_audit.capture()',t);
END LOOP;END$$;
CREATE FUNCTION campaign.protect_source() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF TG_OP='DELETE' OR ROW(NEW.campaign_id,NEW.source_snapshot_id,NEW.source_data,NEW.duplicated_from) IS DISTINCT FROM ROW(OLD.campaign_id,OLD.source_snapshot_id,OLD.source_data,OLD.duplicated_from) THEN RAISE EXCEPTION 'Proposal identity and source lineage are immutable';END IF;RETURN NEW;END$$;
CREATE TRIGGER proposal_source_guard BEFORE UPDATE OR DELETE ON campaign.records FOR EACH ROW EXECUTE FUNCTION campaign.protect_source();
-- Financial records reference the durable parent, not cache membership.
DO $$DECLARE k record;BEGIN FOR k IN SELECT conrelid::regclass rel,conname FROM pg_constraint WHERE confrelid='readmodel.campaigns'::regclass AND contype='f' LOOP EXECUTE format('ALTER TABLE %s DROP CONSTRAINT %I',k.rel,k.conname);END LOOP;END$$;
ALTER TABLE rfp.requests ADD FOREIGN KEY(source_snapshot_id) REFERENCES legacy.snapshots(id),ADD FOREIGN KEY(campaign_id)REFERENCES campaign.briefs(campaign_id);
ALTER TABLE contracts.records ADD FOREIGN KEY(resolved_campaign_id) REFERENCES campaign.briefs(campaign_id) ON DELETE RESTRICT;
-- Clearing both native deadlines is a supported draft state, never a source fallback.
ALTER TABLE rfp.campaign_settings ALTER COLUMN vendor_due DROP NOT NULL,ALTER COLUMN client_due DROP NOT NULL;
ALTER TABLE rfp.campaign_settings ADD CONSTRAINT campaign_deadline_pair CHECK((vendor_due IS NULL)=(client_due IS NULL));
CREATE VIEW campaign.effective AS
 SELECT r.snapshot_id,r.source_table,r.source_id,r.data||coalesce(b.content,'{}')||CASE WHEN d.campaign_id IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('dueDate',coalesce(to_char(d.vendor_due,'YYYY-MM-DD HH24:MI:SS'),''),'clientDueDate',coalesce(to_char(d.client_due,'YYYY-MM-DD HH24:MI:SS'),'')) END data
 FROM legacy.records r LEFT JOIN campaign.briefs b ON b.campaign_id=r.source_id LEFT JOIN rfp.campaign_settings d ON d.campaign_id=r.source_id
 WHERE r.source_table='proposal' AND NOT EXISTS(SELECT 1 FROM campaign.records n WHERE n.campaign_id=r.source_id)
 UNION ALL
 SELECT s.snapshot_id,'proposal',n.campaign_id,n.data||coalesce(b.content,'{}')||jsonb_build_object('id',n.campaign_id,'rowStatus',CASE WHEN n.is_deleted THEN 0 ELSE 1 END,'version',coalesce(v.number,nullif(n.data->>'version','')::integer,1))||CASE WHEN d.campaign_id IS NULL THEN '{}'::jsonb ELSE jsonb_build_object('dueDate',coalesce(to_char(d.vendor_due,'YYYY-MM-DD HH24:MI:SS'),''),'clientDueDate',coalesce(to_char(d.client_due,'YYYY-MM-DD HH24:MI:SS'),'')) END
 FROM campaign.records n CROSS JOIN legacy.current_snapshot s JOIN campaign.briefs b ON b.campaign_id=n.campaign_id LEFT JOIN campaign.counters v ON v.campaign_id=n.campaign_id LEFT JOIN rfp.campaign_settings d ON d.campaign_id=n.campaign_id;
CREATE VIEW readmodel.effective_campaign_products AS
 SELECT p.* FROM readmodel.campaign_products p WHERE NOT EXISTS(SELECT 1 FROM crm.products n WHERE n.id=p.id)
 UNION ALL SELECT s.snapshot_id,n.id,n.company_id,n.name FROM crm.products n CROSS JOIN legacy.current_snapshot s WHERE NOT n.is_deleted;
CREATE VIEW readmodel.effective_campaigns AS
 SELECT p.snapshot_id,p.id,p.name,p.title,p.agency_id,p.client_id,p.product_id,p.owner_id,p.csr_id,p.contact_id,p.team_id,p.plant_id,p.stage_id,p.job_stage_id,p.row_status,coalesce(v.number,p.version)version,p.start_raw,p.end_raw,p.start_date,p.end_date,p.due_raw,p.client_due_raw,p.created_raw,p.budget,p.agency_approval,p.hide_from_vendors,p.brief FROM readmodel.campaigns p LEFT JOIN campaign.counters v ON v.campaign_id=p.id WHERE NOT EXISTS(SELECT 1 FROM campaign.records n WHERE n.campaign_id=p.id)
 UNION ALL
 SELECT s.snapshot_id,n.campaign_id,coalesce(n.data->>'campaignName',''),coalesce(n.data->>'title',''),nullif(n.data->>'agencyId','')::bigint,nullif(n.data->>'clientId','')::bigint,nullif(n.data->>'productId','')::bigint,nullif(n.data->>'userId','')::bigint,nullif(n.data->>'csrId','')::bigint,nullif(n.data->>'contactId','')::bigint,nullif(n.data->>'teamId','')::bigint,nullif(n.data->>'plantId','')::bigint,nullif(n.data->>'status','')::integer,nullif(n.data->>'jobStatus','')::integer,CASE WHEN n.is_deleted THEN 0 ELSE 1 END,coalesce(v.number,nullif(n.data->>'version','')::integer,1),coalesce(n.data->>'startDate',''),coalesce(n.data->>'endDate',''),legacy.source_date(n.data->>'startDate'),legacy.source_date(n.data->>'endDate'),coalesce(n.data->>'dueDate',''),coalesce(n.data->>'clientDueDate',''),coalesce(n.data->>'dateCreated',''),coalesce(n.data->>'oohBudget',''),nullif(n.data->>'agencyApproval','')::integer,nullif(n.data->>'hideFromVendors','')::integer,b.content
 FROM campaign.records n CROSS JOIN legacy.current_snapshot s JOIN campaign.briefs b ON b.campaign_id=n.campaign_id LEFT JOIN campaign.counters v ON v.campaign_id=n.campaign_id;
CREATE VIEW readmodel.effective_campaign_markets AS
 SELECT m.* FROM readmodel.campaign_markets m WHERE NOT EXISTS(SELECT 1 FROM campaign.market_preferences n WHERE n.campaign_id=m.campaign_id)
 UNION ALL SELECT m.snapshot_id,m.id,m.campaign_id,m.market_id,k.ordinality::integer,m.agency_contract_number FROM campaign.market_preferences n CROSS JOIN LATERAL unnest(n.market_ids)WITH ORDINALITY k(id,ordinality) JOIN readmodel.campaign_markets m ON m.campaign_id=n.campaign_id AND m.market_id=k.id
 UNION ALL SELECT s.snapshot_id,n.campaign_id*100000+k.ordinality,n.campaign_id,k.id,k.ordinality::integer,NULL::text FROM campaign.market_preferences n CROSS JOIN legacy.current_snapshot s CROSS JOIN LATERAL unnest(n.market_ids)WITH ORDINALITY k(id,ordinality) WHERE NOT EXISTS(SELECT 1 FROM readmodel.campaign_markets m WHERE m.snapshot_id=s.snapshot_id AND m.campaign_id=n.campaign_id AND m.market_id=k.id);
CREATE VIEW readmodel.effective_campaign_context AS SELECT c.* FROM readmodel.campaign_context c WHERE NOT EXISTS(SELECT 1 FROM campaign.records n WHERE n.campaign_id=c.campaign_id) UNION ALL SELECT r.snapshot_id,r.source_id,(r.data->>'cancellationId')::bigint,coalesce(c.data->>'title',''),coalesce(c.data->>'content',''),
 (r.data->>'coverageTypeId')::bigint,coalesce(cv.data->>'content',''),(r.data->>'billingTypeId')::bigint,coalesce(bt.data->>'content',''),
 (r.data->>'billingTime')::bigint,coalesce(tm.data->>'content',''),coalesce(r.data->>'strength',''),r.data->>'crPercent',r.data->>'photoFee',
 coalesce(r.data->>'holdUntilDate',''),coalesce(r.data->>'dateSubmitted',''),(r.data->>'specsRequested')::integer,(r.data->>'popsRequested')::integer,
 coalesce(r.data->>'agencyBillboardIdDisplayFormat',''),r.data->>'locationRadius1',r.data->>'locationRadius2',r.data->>'locationRadius3',coalesce(r.data->>'externalId',''),(r.data->>'createdByApi')::integer
 FROM campaign.effective r
 LEFT JOIN legacy.records c ON c.snapshot_id=r.snapshot_id AND c.source_table='lu_cancellation_clause' AND c.source_id=(r.data->>'cancellationId')::bigint
 LEFT JOIN legacy.records cv ON cv.snapshot_id=r.snapshot_id AND cv.source_table='lu_coveragetype' AND cv.source_id=(r.data->>'coverageTypeId')::bigint
 LEFT JOIN legacy.records bt ON bt.snapshot_id=r.snapshot_id AND bt.source_table='lu_billingTypes' AND bt.source_id=(r.data->>'billingTypeId')::bigint
 LEFT JOIN legacy.records tm ON tm.snapshot_id=r.snapshot_id AND tm.source_table='lu_billingTimes' AND tm.source_id=(r.data->>'billingTime')::bigint
 WHERE EXISTS(SELECT 1 FROM campaign.records n WHERE n.campaign_id=r.source_id);
CREATE VIEW campaign.effective_details AS
 SELECT r.source_id id,(r.data->>'proposalId')::bigint campaign_id,nullif(r.data->>'proposalBillboardId','')::bigint media_id,r.data FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE r.source_table='proposal_billboard_details'
 UNION ALL SELECT id,campaign_id,media_id,data FROM campaign.media_details;
CREATE VIEW campaign.effective_audiences AS
 SELECT r.source_id id,(r.data->>'proposalId')::bigint campaign_id,r.data FROM grid_source.source r JOIN grid_source.import s ON s.snapshot_id=r.snapshot_id WHERE r.source_table='proposal_tab' AND NOT EXISTS(SELECT 1 FROM campaign.audience_preferences n WHERE n.campaign_id=(r.data->>'proposalId')::bigint)
 UNION ALL SELECT n.campaign_id*100000+a.ordinality,n.campaign_id,a.data||jsonb_build_object('proposalId',n.campaign_id,'id',n.campaign_id*100000+a.ordinality) FROM campaign.audience_preferences n CROSS JOIN LATERAL jsonb_array_elements(n.audiences)WITH ORDINALITY a(data,ordinality);
CREATE OR REPLACE VIEW readmodel.effective_rfp_campaign_rules AS
 SELECT p.snapshot_id,p.id campaign_id,coalesce(n.data->>'strength',r.strength,'')strength,
 CASE WHEN f.campaign_id IS NULL THEN coalesce(r.format_ids,'{}'::bigint[]) ELSE ARRAY(SELECT DISTINCT t.source_id FROM legacy.records t WHERE t.snapshot_id=p.snapshot_id AND t.source_table='lu_advertisingtype' AND t.source_id=ANY(f.format_ids) AND t.data->>'rowStatus'='1' ORDER BY t.source_id)END format_ids,
 CASE WHEN n.campaign_id IS NULL THEN coalesce(r.discount_agency,false) ELSE coalesce((SELECT c.data->>'discountAgency'='1' FROM legacy.records c WHERE c.snapshot_id=p.snapshot_id AND c.source_table='company' AND c.source_id=p.agency_id),false) END discount_agency
 FROM readmodel.effective_campaigns p LEFT JOIN readmodel.rfp_campaign_rules r ON r.snapshot_id=p.snapshot_id AND r.campaign_id=p.id LEFT JOIN campaign.records n ON n.campaign_id=p.id LEFT JOIN campaign.format_preferences f ON f.campaign_id=p.id
 WHERE r.campaign_id IS NOT NULL OR n.campaign_id IS NOT NULL;
CREATE OR REPLACE FUNCTION rfp.eligible_units_for_formats(s bigint,campaign bigint,vendor bigint,for_request boolean,requested bigint[])
RETURNS TABLE(unit_id bigint) LANGUAGE sql STABLE AS $$
 WITH vendor_rules AS MATERIALIZED(
 SELECT co.id,coalesce((cr.data->>'discountAgency')::integer,0)=1 discount
 FROM crm.companies co JOIN legacy.records cr ON cr.snapshot_id=s AND cr.source_table='company' AND cr.source_id=co.legacy_id
 WHERE co.type_id=3 AND co.business_status=1 AND NOT co.is_deleted
 ) SELECT b.id FROM readmodel.inventory b
 JOIN readmodel.rfp_inventory_rules i ON i.snapshot_id=b.snapshot_id AND i.unit_id=b.id
 JOIN readmodel.effective_rfp_campaign_rules p ON p.snapshot_id=b.snapshot_id AND p.campaign_id=campaign
 JOIN vendor_rules co ON co.id=b.company_id
 WHERE b.snapshot_id=s AND (vendor IS NULL OR b.company_id=vendor) AND b.row_status=1
 AND (b.status=1 OR (NOT for_request AND EXISTS(SELECT 1 FROM readmodel.rfp_availability a WHERE a.snapshot_id=s AND a.campaign_id=campaign AND a.unit_id=b.id AND a.row_status=1)))
 AND (NOT EXISTS(SELECT 1 FROM readmodel.effective_campaign_markets m WHERE m.snapshot_id=s AND m.campaign_id=campaign)
 OR EXISTS(SELECT 1 FROM readmodel.effective_campaign_markets m WHERE m.snapshot_id=s AND m.campaign_id=campaign AND (m.market_id=i.market_id OR m.market_id=i.cbsa_id)))
 AND (cardinality(requested)=0 OR i.type_id=ANY(requested))
 AND (p.strength NOT IN('A','B','C') OR i.strength='' OR (p.strength='A' AND i.strength='A') OR (p.strength='B' AND i.strength IN('A','B')) OR (p.strength='C' AND i.strength IN('A','B','C')))
 AND (NOT p.discount_agency OR co.discount)
 AND (NOT EXISTS(SELECT 1 FROM readmodel.effective_campaign_blacklist x WHERE x.snapshot_id=s AND x.campaign_id=campaign AND x.unit_id=b.id)
 OR (for_request AND EXISTS(SELECT 1 FROM readmodel.effective_campaign_media m WHERE m.snapshot_id=s AND m.campaign_id=campaign AND m.unit_id=b.id AND m.status=1 AND m.row_status=1)))
$$;

CREATE OR REPLACE FUNCTION contracts.resolve_relationships() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 NEW.resolved_company_id:=(SELECT id FROM crm.companies WHERE id=NEW.party_id);
 SELECT p.snapshot_id,p.id INTO NEW.resolved_campaign_snapshot_id,NEW.resolved_campaign_id FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=NEW.campaign_id;
 IF NEW.legacy_id IS NULL THEN
  IF NEW.kind<>'profile' AND NEW.resolved_campaign_id IS NULL THEN RAISE EXCEPTION 'Native contract record requires a verified campaign'; END IF;
  IF NEW.party_id>0 AND NEW.resolved_company_id IS NULL THEN RAISE EXCEPTION 'Native contract record requires a verified business party'; END IF;
 END IF;
 RETURN NEW;
END $$;
