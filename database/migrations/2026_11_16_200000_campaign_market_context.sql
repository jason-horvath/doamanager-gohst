-- Snapshot read projections retain source references, including unresolved IDs.
-- They do not confer write ownership or discard historical/deleted records.
CREATE TABLE readmodel.markets (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),id bigint NOT NULL,
 name text NOT NULL,short_name text NOT NULL,row_status integer,PRIMARY KEY(snapshot_id,id)
);
CREATE TABLE readmodel.inventory_markets (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),unit_id bigint NOT NULL,
 market_id bigint,PRIMARY KEY(snapshot_id,unit_id)
);
CREATE INDEX inventory_market_scope ON readmodel.inventory_markets(snapshot_id,market_id,unit_id);
CREATE TABLE readmodel.campaign_markets (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),id bigint NOT NULL,
 campaign_id bigint,market_id bigint,sort_order integer,agency_contract_number text,
 PRIMARY KEY(snapshot_id,id)
);
CREATE INDEX campaign_market_scope ON readmodel.campaign_markets(snapshot_id,campaign_id,market_id);
CREATE TABLE readmodel.campaign_context (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),campaign_id bigint NOT NULL,
 cancellation_id bigint,cancellation_title text NOT NULL,cancellation_content text NOT NULL,
 coverage_id bigint,coverage text NOT NULL,billing_type_id bigint,billing_type text NOT NULL,
 billing_time_id bigint,billing_time text NOT NULL,strength text NOT NULL,client_rate_percent text,
 photo_fee text,hold_until_raw text NOT NULL,submitted_raw text NOT NULL,
 specs_requested integer,pops_requested integer,media_id_format text NOT NULL,
 radius1 text,radius2 text,radius3 text,external_id text NOT NULL,created_by_api integer,
 PRIMARY KEY(snapshot_id,campaign_id)
);
CREATE TABLE readmodel.location_lists (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),id bigint NOT NULL,
 title text NOT NULL,row_status integer,PRIMARY KEY(snapshot_id,id)
);
CREATE TABLE readmodel.campaign_locations (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),id bigint NOT NULL,
 campaign_id bigint,location_list_id bigint,PRIMARY KEY(snapshot_id,id)
);
CREATE INDEX campaign_location_scope ON readmodel.campaign_locations(snapshot_id,campaign_id,id);
CREATE FUNCTION legacy.build_campaign_context(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO readmodel.markets
 SELECT snapshot_id,source_id,coalesce(data->>'dma',''),coalesce(data->>'dmaShort',''),(data->>'rowStatus')::integer
 FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='lu_market';
 INSERT INTO readmodel.inventory_markets
 SELECT snapshot_id,source_id,(data->>'marketId')::bigint FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='billboard';
 INSERT INTO readmodel.campaign_markets
 SELECT snapshot_id,source_id,(data->>'proposalId')::bigint,(data->>'marketId')::bigint,(data->>'sortOrder')::integer,data->>'agencyContractNumber'
 FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='proposal_market';
 INSERT INTO readmodel.campaign_context
 SELECT r.snapshot_id,r.source_id,(r.data->>'cancellationId')::bigint,coalesce(c.data->>'title',''),coalesce(c.data->>'content',''),
 (r.data->>'coverageTypeId')::bigint,coalesce(cv.data->>'content',''),(r.data->>'billingTypeId')::bigint,coalesce(bt.data->>'content',''),
 (r.data->>'billingTime')::bigint,coalesce(tm.data->>'content',''),coalesce(r.data->>'strength',''),r.data->>'crPercent',r.data->>'photoFee',
 coalesce(r.data->>'holdUntilDate',''),coalesce(r.data->>'dateSubmitted',''),(r.data->>'specsRequested')::integer,(r.data->>'popsRequested')::integer,
 coalesce(r.data->>'agencyBillboardIdDisplayFormat',''),r.data->>'locationRadius1',r.data->>'locationRadius2',r.data->>'locationRadius3',coalesce(r.data->>'externalId',''),(r.data->>'createdByApi')::integer
 FROM legacy.records r
 LEFT JOIN legacy.records c ON c.snapshot_id=r.snapshot_id AND c.source_table='lu_cancellation_clause' AND c.source_id=(r.data->>'cancellationId')::bigint
 LEFT JOIN legacy.records cv ON cv.snapshot_id=r.snapshot_id AND cv.source_table='lu_coveragetype' AND cv.source_id=(r.data->>'coverageTypeId')::bigint
 LEFT JOIN legacy.records bt ON bt.snapshot_id=r.snapshot_id AND bt.source_table='lu_billingTypes' AND bt.source_id=(r.data->>'billingTypeId')::bigint
 LEFT JOIN legacy.records tm ON tm.snapshot_id=r.snapshot_id AND tm.source_table='lu_billingTimes' AND tm.source_id=(r.data->>'billingTime')::bigint
 WHERE r.snapshot_id=target_snapshot AND r.source_table='proposal';
 INSERT INTO readmodel.location_lists SELECT snapshot_id,source_id,coalesce(data->>'title',''),(data->>'rowStatus')::integer
 FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='location_lists';
 INSERT INTO readmodel.campaign_locations SELECT snapshot_id,source_id,(data->>'proposalId')::bigint,(data->>'locationListId')::bigint
 FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='proposal_locations';
END $$;
DO $$ DECLARE active_snapshot bigint; BEGIN
 SELECT snapshot_id INTO active_snapshot FROM legacy.current_snapshot;
 IF active_snapshot IS NOT NULL THEN PERFORM legacy.build_campaign_context(active_snapshot); END IF;
END $$;
