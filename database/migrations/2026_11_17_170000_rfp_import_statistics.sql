-- Bulk snapshot statistics are required before planning joins against new snapshot IDs.
CREATE OR REPLACE FUNCTION rfp.seed_context_from_snapshot(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO readmodel.rfp_ad_types SELECT snapshot_id,source_id,(data->>'proposalId')::bigint,(data->>'advertisingTypeId')::bigint FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='proposal_ad_types';

 ANALYZE readmodel.rfp_ad_types;
 INSERT INTO readmodel.rfp_campaign_rules
 SELECT p.snapshot_id,p.id,coalesce(pr.data->>'strength',''),
 ARRAY(SELECT DISTINCT ad.type_id FROM readmodel.rfp_ad_types ad JOIN legacy.records at ON at.snapshot_id=ad.snapshot_id AND at.source_table='lu_advertisingtype' AND at.source_id=ad.type_id AND (at.data->>'rowStatus')::integer=1 WHERE ad.snapshot_id=p.snapshot_id AND ad.campaign_id=p.id),
 coalesce((agency.data->>'discountAgency')::integer,0)=1
 FROM readmodel.campaigns p JOIN legacy.records pr ON pr.snapshot_id=p.snapshot_id AND pr.source_table='proposal' AND pr.source_id=p.id
 LEFT JOIN legacy.records agency ON agency.snapshot_id=p.snapshot_id AND agency.source_table='company' AND agency.source_id=p.agency_id
 WHERE p.snapshot_id=target_snapshot;

 ANALYZE readmodel.rfp_campaign_rules;
 INSERT INTO readmodel.rfp_inventory_rules
 SELECT b.snapshot_id,b.id,b.company_id,(r.data->>'typeId')::bigint,(r.data->>'marketId')::bigint,(r.data->>'cbsaId')::bigint,
 coalesce(r.data->>'strength',''),coalesce((t.data->>'isDigital')::integer,0)=1,
 jsonb_build_object('rate',r.data->>'savedAskingPrice','bulletin',r.data->>'savedBulletinCost','production',r.data->>'savedProductionCost','installation',r.data->>'savedInstallationCost','spots',r.data->>'savedSpots','first_install',r.data->>'firstInstallIncluded','forced_production',r.data->>'savedForcedProduction')
 FROM readmodel.inventory b JOIN legacy.records r ON r.snapshot_id=b.snapshot_id AND r.source_table='billboard' AND r.source_id=b.id
 LEFT JOIN legacy.records t ON t.snapshot_id=r.snapshot_id AND t.source_table='lu_advertisingtype' AND t.source_id=(r.data->>'typeId')::bigint WHERE b.snapshot_id=target_snapshot;

 ANALYZE readmodel.rfp_inventory_rules;
 INSERT INTO readmodel.rfp_contacts SELECT snapshot_id,source_id,(data->>'proposalId')::bigint,(data->>'contactId')::bigint,(data->>'avail')::integer,(data->>'prod')::integer,(data->>'contract')::integer,(data->>'pop')::integer FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='proposal_contact';

 ANALYZE readmodel.rfp_contacts;
 INSERT INTO readmodel.rfp_availability SELECT snapshot_id,source_id,(data->>'proposalId')::bigint,(data->>'billboardId')::bigint,(data->>'available')::integer,(data->>'rowStatus')::integer,(data->>'rateType')::integer,(data->>'orgInput')::numeric,(data->>'askingPrice')::numeric,(data->>'productionCost')::numeric,(data->>'installationCost')::numeric,(data->>'spots')::integer,data->>'startDate',data->>'endDate',data->>'notes',(data->>'createdByContactId')::bigint,data->>'datetime' FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='availability';
 INSERT INTO readmodel.rfp_vendor_responses SELECT snapshot_id,source_id,(data->>'proposalId')::bigint,(data->>'companyId')::bigint,(data->>'contactId')::bigint,(data->>'status')::integer,(data->>'rowStatus')::integer,data->>'dateSubmitted',data->>'noteToBuyer' FROM legacy.records WHERE snapshot_id=target_snapshot AND source_table='vendorResponse';

 ANALYZE readmodel.rfp_availability;
 ANALYZE readmodel.rfp_vendor_responses;
 INSERT INTO rfp.campaign_contacts
 SELECT pc.campaign_id,pc.contact_id,coalesce(bool_or(pc.avail=1),false),coalesce(bool_or(pc.prod=1),false),coalesce(bool_or(pc.contract=1),false),coalesce(bool_or(pc.pop=1),false),target_snapshot
 FROM readmodel.rfp_contacts pc JOIN crm.contacts ct ON ct.id=pc.contact_id
 JOIN readmodel.campaigns p ON p.snapshot_id=pc.snapshot_id AND p.id=pc.campaign_id
 WHERE pc.snapshot_id=target_snapshot GROUP BY pc.campaign_id,pc.contact_id ON CONFLICT DO NOTHING;

 ANALYZE rfp.campaign_contacts;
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

 ANALYZE rfp.requests;
 INSERT INTO rfp.request_recipients(request_id,company_id,contact_id,email,name)
 SELECT q.id,q.company_id,ct.id,ct.email,trim(concat_ws(' ',ct.first_name,ct.last_name)) FROM rfp.requests q
 JOIN rfp.campaign_contacts pc ON pc.campaign_id=q.campaign_id AND pc.availability
 JOIN crm.contacts ct ON ct.id=pc.contact_id AND ct.company_id=q.company_id
 WHERE NOT q.native ON CONFLICT DO NOTHING;
END $$;
