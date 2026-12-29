CREATE OR REPLACE VIEW locations.effective_lists AS
 SELECT s.source_id id,coalesce(s.data->>'title','') title,coalesce(s.data->>'description','') description,
 CASE WHEN coalesce(nullif(s.data->>'company_id','')::bigint,0)>0 THEN 'client' WHEN coalesce(nullif(s.data->>'company_id','')::bigint,0)=0 AND coalesce(s.data->>'createdByApi','0') IN('0','false') THEN 'shared' ELSE 'unclassified' END scope,
 CASE WHEN coalesce(nullif(s.data->>'company_id','')::bigint,0)>0 THEN(s.data->>'company_id')::bigint END client_id,''::text category,'source'::text origin,coalesce(s.data->>'createdByApi','0') NOT IN('0','false')automation,
 s.data->>'rowStatus' IS DISTINCT FROM '1' is_deleted,0::bigint revision,0::bigint points_version,locations.source_created(s.data->>'dateCreated')created_at,NULL::bigint created_by,NULL::timestamptz updated_at,NULL::bigint updated_by,
 s.snapshot_id source_snapshot_id,s.data source_data
 FROM rfp_coverage.source s WHERE s.snapshot_id=coalesce((SELECT snapshot_id FROM rfp_coverage.import),0) AND s.source_table='location_lists' AND NOT EXISTS(SELECT 1 FROM locations.lists n WHERE n.id=s.source_id)
 UNION ALL SELECT id,title,description,scope,client_id,category,origin,automation,is_deleted,revision,points_version,created_at,created_by,updated_at,updated_by,source_snapshot_id,source_data FROM locations.lists;
CREATE OR REPLACE VIEW locations.effective_links AS
 SELECT (s.data->>'proposalId')::bigint campaign_id,(s.data->>'locationListId')::bigint list_id,'target'::text role,false is_deleted,count(*) occurrences,min(s.source_id)id,0::bigint revision
 FROM rfp_coverage.source s WHERE s.snapshot_id=coalesce((SELECT snapshot_id FROM rfp_coverage.import),0) AND s.source_table='proposal_locations' AND NOT EXISTS(SELECT 1 FROM locations.campaign_links n WHERE n.campaign_id=(s.data->>'proposalId')::bigint AND n.list_id=(s.data->>'locationListId')::bigint AND n.role='target')GROUP BY 1,2
 UNION ALL SELECT s.campaign_id,s.list_id,'exclude',false,count(*),min(s.id),0 FROM planner.excluded_lists s WHERE s.snapshot_id=coalesce((SELECT snapshot_id FROM planner.source_import),0) AND NOT EXISTS(SELECT 1 FROM locations.campaign_links n WHERE n.campaign_id=s.campaign_id AND n.list_id=s.list_id AND n.role='exclude')GROUP BY s.campaign_id,s.list_id
 UNION ALL SELECT campaign_id,list_id,role,is_deleted,1,id,revision FROM locations.campaign_links;

ALTER FUNCTION locations.source_created(text) STABLE;
ANALYZE rfp_coverage.import;
ANALYZE grid_source.import;
ANALYZE planner.source_import;
