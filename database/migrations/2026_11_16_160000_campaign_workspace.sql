-- Preserve original date text alongside a nullable validated date. Legacy zero
-- dates and reversed ranges are reviewable evidence, never silently repaired.
CREATE FUNCTION legacy.source_date(value text) RETURNS date LANGUAGE plpgsql IMMUTABLE STRICT AS $$
BEGIN
 IF value !~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$' THEN RETURN NULL; END IF;
 RETURN value::date;
EXCEPTION WHEN SQLSTATE '22007' OR SQLSTATE '22008' THEN RETURN NULL;
END $$;
CREATE TABLE readmodel.campaign_people (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id), id bigint NOT NULL,
 name text NOT NULL, PRIMARY KEY(snapshot_id,id)
);
CREATE TABLE readmodel.campaign_products (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id), id bigint NOT NULL,
 company_id bigint, name text NOT NULL, PRIMARY KEY(snapshot_id,id)
);
CREATE TABLE readmodel.campaign_stages (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id), kind text NOT NULL,
 id bigint NOT NULL, label text NOT NULL, row_status integer,
 PRIMARY KEY(snapshot_id,kind,id)
);
CREATE TABLE readmodel.campaigns (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),id bigint NOT NULL,
 name text NOT NULL,title text NOT NULL,agency_id bigint,client_id bigint,product_id bigint,
 owner_id bigint,csr_id bigint,contact_id bigint,team_id bigint,plant_id bigint,
 stage_id integer,job_stage_id integer,row_status integer,version integer,
 start_raw text NOT NULL,end_raw text NOT NULL,start_date date,end_date date,
 due_raw text NOT NULL,client_due_raw text NOT NULL,created_raw text NOT NULL,
 budget text NOT NULL,agency_approval integer,hide_from_vendors integer,
 brief jsonb NOT NULL, PRIMARY KEY(snapshot_id,id)
);
CREATE TABLE readmodel.campaign_flights (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),id bigint NOT NULL,
 campaign_id bigint,start_raw text NOT NULL,end_raw text NOT NULL,
 start_date date,end_date date,periods numeric,is_billable integer,row_status integer,
 PRIMARY KEY(snapshot_id,id)
);
CREATE TABLE readmodel.campaign_media (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),id bigint NOT NULL,
 campaign_id bigint,unit_id bigint,spots integer,status integer,row_status integer,
 line_number integer,insertion_order_id bigint,vendor_quote numeric,client_rate numeric,
 agency_commission numeric,agency_pay numeric,doa_profit numeric,
 install numeric,production numeric,client_install_cost numeric,client_production_cost numeric,
 PRIMARY KEY(snapshot_id,id)
);
CREATE TABLE readmodel.campaign_blacklist (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),id bigint NOT NULL,
 campaign_id bigint,unit_id bigint,PRIMARY KEY(snapshot_id,id)
);
CREATE INDEX campaign_stage ON readmodel.campaigns(snapshot_id,stage_id,id DESC);
CREATE INDEX campaign_agency ON readmodel.campaigns(snapshot_id,agency_id,id DESC);
CREATE INDEX campaign_client ON readmodel.campaigns(snapshot_id,client_id,id DESC);
CREATE INDEX campaign_flight_parent ON readmodel.campaign_flights(snapshot_id,campaign_id,start_date,id);
CREATE INDEX campaign_media_parent ON readmodel.campaign_media(snapshot_id,campaign_id,status,row_status,line_number,id);
CREATE INDEX campaign_excluded_parent ON readmodel.campaign_blacklist(snapshot_id,campaign_id,id);
CREATE FUNCTION legacy.build_campaigns(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 IF NOT EXISTS(SELECT 1 FROM legacy.current_snapshot WHERE snapshot_id=target_snapshot) THEN RAISE EXCEPTION 'campaign projection requires current transaction snapshot'; END IF;
 INSERT INTO readmodel.campaign_people
 SELECT snapshot_id,source_id,trim(concat_ws(' ',data->>'firstname',data->>'lastname')) FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='users';
 INSERT INTO readmodel.campaign_products
 SELECT snapshot_id,source_id,(data->>'companyId')::bigint,coalesce(data->>'productName','') FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='products';
 INSERT INTO readmodel.campaign_stages
 SELECT snapshot_id,CASE source_table WHEN 'lu_proposalstatus' THEN 'campaign' ELSE 'job' END,source_id,coalesce(data->>'content',''),(data->>'rowStatus')::integer FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table IN ('lu_proposalstatus','lu_jobstatus');
 INSERT INTO readmodel.campaigns
 SELECT snapshot_id,source_id,coalesce(data->>'campaignName',''),coalesce(data->>'title',''),
 (data->>'agencyId')::bigint,(data->>'clientId')::bigint,(data->>'productId')::bigint,
 (data->>'userId')::bigint,(data->>'csrId')::bigint,(data->>'contactId')::bigint,(data->>'teamId')::bigint,(data->>'plantId')::bigint,
 (data->>'status')::integer,(data->>'jobStatus')::integer,(data->>'rowStatus')::integer,(data->>'version')::integer,
 coalesce(data->>'startDate',''),coalesce(data->>'endDate',''),legacy.source_date(data->>'startDate'),legacy.source_date(data->>'endDate'),
 coalesce(data->>'dueDate',''),coalesce(data->>'clientDueDate',''),coalesce(data->>'dateCreated',''),coalesce(data->>'oohBudget',''),(data->>'agencyApproval')::integer,(data->>'hideFromVendors')::integer,
 jsonb_build_object('rfpSpecifics',data->>'rfpSpecifics','campaignObjective',data->>'campaignObjective','campaignGoal',data->>'campaignGoal','targetAudienceDetails',data->>'targetAudienceDetails','otherMedia',data->>'otherMedia','restrictedMedia',data->>'restrictedMedia','reachGoals',data->>'reachGoals','addedValueRequirement',data->>'addedValueRequirement','creativeDetails',data->>'creativeDetails','zipCodes',data->>'zipCodes','counties',data->>'counties','specialNotes',data->>'specialNotes','specialInstructions',data->>'specialInstructions','additionalComments',data->>'additionalComments','lostReason',data->>'lostReason','creativeContactName',data->>'creativeContactName','creativeContactPhone',data->>'creativeContactPhone','creativeContactEmail',data->>'creativeContactEmail')
 FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='proposal';
 INSERT INTO readmodel.campaign_flights
 SELECT snapshot_id,source_id,(data->>'proposalId')::bigint,coalesce(data->>'startDate',''),coalesce(data->>'endDate',''),legacy.source_date(data->>'startDate'),legacy.source_date(data->>'endDate'),(data->>'periods')::numeric,(data->>'isBillable')::integer,(data->>'rowStatus')::integer
 FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='flight_date';
 INSERT INTO readmodel.campaign_media
 SELECT snapshot_id,source_id,(data->>'proposalId')::bigint,(data->>'billboardId')::bigint,(data->>'spots')::integer,(data->>'status')::integer,(data->>'rowStatus')::integer,(data->>'lineNumber')::integer,(data->>'insertionOrderId')::bigint,
 (data->>'vendorQuote')::numeric,(data->>'clientRate')::numeric,(data->>'agencyCommission')::numeric,(data->>'agencyPay')::numeric,(data->>'doaProfit')::numeric,(data->>'install')::numeric,(data->>'production')::numeric,(data->>'clientInstallCost')::numeric,(data->>'clientProductionCost')::numeric
 FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='proposal_billboard';
 INSERT INTO readmodel.campaign_blacklist SELECT snapshot_id,source_id,(data->>'proposalId')::bigint,(data->>'billboardId')::bigint FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='proposal_billboard_blacklist';
END $$;
DO $$ DECLARE active_snapshot bigint; BEGIN
 SELECT snapshot_id INTO active_snapshot FROM legacy.current_snapshot;
 IF active_snapshot IS NOT NULL THEN PERFORM legacy.build_campaigns(active_snapshot); END IF;
END $$;
