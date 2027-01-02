-- Run against the local development target. Only aggregate counts leave the DB.
SET statement_timeout='300s';
DO $$ BEGIN IF NOT EXISTS(SELECT 1 FROM legacy.snapshots s JOIN legacy.current_snapshot c ON c.snapshot_id=s.id WHERE(s.metadata->>'version')::integer>=5 AND(s.counts->>'availability')::bigint>0) THEN RAISE EXCEPTION 'A complete version-5 RFP snapshot is required';END IF;END $$;
WITH current AS(SELECT snapshot_id FROM legacy.current_snapshot),source AS(
 SELECT source_table,count(*) n FROM legacy.records r JOIN current c ON c.snapshot_id=r.snapshot_id
 WHERE source_table IN('availability','proposal_contact','vendorResponse','rfp_draft','company_default_contact','proposal_ad_types') GROUP BY source_table
),projected AS(
 SELECT 'availability'::text kind,count(*) n FROM readmodel.rfp_availability r JOIN current c ON c.snapshot_id=r.snapshot_id
 UNION ALL SELECT 'proposal_contact',count(*) FROM readmodel.rfp_contacts r JOIN current c ON c.snapshot_id=r.snapshot_id
 UNION ALL SELECT 'vendorResponse',count(*) FROM readmodel.rfp_vendor_responses r JOIN current c ON c.snapshot_id=r.snapshot_id
 UNION ALL SELECT 'proposal_ad_types',count(*) FROM readmodel.rfp_ad_types r JOIN current c ON c.snapshot_id=r.snapshot_id
)
SELECT jsonb_build_object('table',s.source_table,'archived_rows',s.n,'projected_rows',p.n,'difference',s.n-p.n) FROM source s LEFT JOIN projected p ON p.kind=s.source_table ORDER BY s.source_table;
SELECT jsonb_build_object('availability_field_differences',count(*)) FROM readmodel.rfp_availability a
JOIN legacy.current_snapshot c ON c.snapshot_id=a.snapshot_id
JOIN legacy.records r ON r.snapshot_id=a.snapshot_id AND r.source_table='availability' AND r.source_id=a.id
CROSS JOIN LATERAL jsonb_to_record(r.data) d("proposalId" bigint,"billboardId" bigint,available integer,"rowStatus" integer,"rateType" integer,"orgInput" numeric,"askingPrice" numeric,"productionCost" numeric,"installationCost" numeric,spots integer,"startDate" text,"endDate" text,notes text,"createdByContactId" bigint,datetime text)
WHERE ROW(a.campaign_id,a.unit_id,a.available,a.row_status,a.rate_type,a.entered_rate,a.four_week_rate,a.production,a.installation,a.spots,a.start_raw,a.end_raw,a.notes,a.created_contact_id,a.created_raw)
IS DISTINCT FROM ROW(d."proposalId",d."billboardId",d.available,d."rowStatus",d."rateType",d."orgInput",d."askingPrice",d."productionCost",d."installationCost",d.spots,d."startDate",d."endDate",d.notes,d."createdByContactId",d.datetime);
SELECT jsonb_build_object('source_contacts',(SELECT count(*) FROM legacy.records r JOIN legacy.current_snapshot c ON c.snapshot_id=r.snapshot_id WHERE r.source_table='contacts'),'canonical_contacts',(SELECT count(*) FROM crm.contacts),'native_vendor_accounts',(SELECT count(*) FROM users u JOIN roles r ON r.id=u.role_id WHERE r.name='vendor'),'memberships',(SELECT count(*) FROM portal.memberships),'native_rfp_submissions',(SELECT count(*) FROM rfp.submissions),'held_email_notices',(SELECT count(*) FROM rfp.delivery_outbox),'source_availability_deleted',(SELECT count(*) FROM readmodel.rfp_availability a JOIN legacy.current_snapshot c ON c.snapshot_id=a.snapshot_id WHERE a.row_status IS DISTINCT FROM 1));
