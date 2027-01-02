-- Aggregate-only reconciliation against the real immutable seed. No person,
-- contact value, password, message or private key is emitted by this query.
WITH source AS (SELECT snapshot_id FROM crm.seed_state WHERE singleton),
companies AS (SELECT source_id,data FROM legacy.records WHERE snapshot_id=(SELECT snapshot_id FROM source) AND source_table='company'),
contacts AS (SELECT source_id,data FROM legacy.records WHERE snapshot_id=(SELECT snapshot_id FROM source) AND source_table='contacts')
SELECT json_build_object(
 'source_snapshot_id',(SELECT snapshot_id FROM source),
 'source_companies',(SELECT count(*) FROM companies),
 'canonical_companies',(SELECT count(*) FROM crm.companies),
 'source_contacts',(SELECT count(*) FROM contacts),
 'canonical_contacts',(SELECT count(*) FROM crm.contacts),
 'company_profile_differences',(SELECT count(*) FROM companies r FULL JOIN crm.companies c ON c.legacy_id=r.source_id WHERE c.id IS NULL OR r.source_id IS NULL OR c.name IS DISTINCT FROM coalesce(r.data->>'companyName','') OR c.email IS DISTINCT FROM coalesce(r.data->>'email','') OR c.phone IS DISTINCT FROM coalesce(r.data->>'phone','') OR c.type_id IS DISTINCT FROM (r.data->>'companyTypeId')::integer OR c.internal_note IS DISTINCT FROM coalesce(r.data->>'internalNote','') OR c.business_status IS DISTINCT FROM (r.data->>'status')::integer OR c.legacy_row_status IS DISTINCT FROM (r.data->>'rowStatus')::integer OR c.is_deleted IS DISTINCT FROM ((r.data->>'rowStatus')::integer<>1)),
 'company_address_differences',(SELECT count(*) FROM companies r JOIN crm.company_addresses a ON a.company_id=r.source_id AND a.kind='primary' WHERE a.address1 IS DISTINCT FROM coalesce(r.data->>'address1','') OR a.address2 IS DISTINCT FROM coalesce(r.data->>'address2','') OR a.city IS DISTINCT FROM coalesce(r.data->>'city','') OR a.source_state_id IS DISTINCT FROM (r.data->>'state')::bigint OR a.postal_code IS DISTINCT FROM coalesce(r.data->>'zip','')),
 'contact_profile_differences',(SELECT count(*) FROM contacts r FULL JOIN crm.contacts c ON c.legacy_id=r.source_id WHERE c.id IS NULL OR r.source_id IS NULL OR c.source_company_id IS DISTINCT FROM (r.data->>'companyId')::bigint OR c.first_name IS DISTINCT FROM coalesce(r.data->>'firstname','') OR c.last_name IS DISTINCT FROM coalesce(r.data->>'lastname','') OR c.title IS DISTINCT FROM coalesce(r.data->>'title','') OR c.email IS DISTINCT FROM coalesce(r.data->>'email','') OR c.office_phone IS DISTINCT FROM coalesce(r.data->>'officePhone','') OR c.mobile_phone IS DISTINCT FROM coalesce(r.data->>'mobilePhone','') OR c.home_phone IS DISTINCT FROM coalesce(r.data->>'homePhone','') OR c.fax_phone IS DISTINCT FROM coalesce(r.data->>'faxPhone','') OR c.internal_note IS DISTINCT FROM coalesce(r.data->>'internalNote','') OR c.business_status IS DISTINCT FROM (r.data->>'status')::integer OR c.legacy_row_status IS DISTINCT FROM (r.data->>'rowStatus')::integer OR c.is_deleted IS DISTINCT FROM ((r.data->>'rowStatus')::integer<>1)),
 'contact_address_differences',(SELECT count(*) FROM contacts r JOIN crm.contact_addresses a ON a.contact_id=r.source_id WHERE a.address1 IS DISTINCT FROM coalesce(r.data->>'address1','') OR a.address2 IS DISTINCT FROM coalesce(r.data->>'address2','') OR a.city IS DISTINCT FROM coalesce(r.data->>'city','') OR a.source_state_id IS DISTINCT FROM (r.data->>'state')::bigint OR a.postal_code IS DISTINCT FROM coalesce(r.data->>'zip','')),
 'company_address_rows',(SELECT count(*) FROM crm.company_addresses),
 'contact_address_rows',(SELECT count(*) FROM crm.contact_addresses),
 'billing_address_differences',(SELECT count(*) FROM companies r JOIN crm.company_addresses a ON a.company_id=r.source_id AND a.kind='billing' WHERE a.address1 IS DISTINCT FROM coalesce(r.data->>'billingAddress','') OR a.city IS DISTINCT FROM coalesce(r.data->>'billingCity','') OR a.source_state_id IS DISTINCT FROM (r.data->>'billingState')::bigint OR a.postal_code IS DISTINCT FROM coalesce(r.data->>'billingZip','')),
 'resolved_contact_company_differences',(SELECT count(*) FROM crm.contacts c LEFT JOIN crm.companies p ON p.legacy_id=c.source_company_id WHERE c.company_id IS DISTINCT FROM p.id),
 'unresolved_contact_companies' ,(SELECT count(*) FROM crm.contacts WHERE company_id IS NULL),
 'duplicate_email_groups',(SELECT count(*) FROM (SELECT lower(trim(email)) FROM crm.contacts WHERE trim(email)<>'' GROUP BY lower(trim(email)) HAVING count(*)>1) d),
 'invented_legacy_deletion_times',(SELECT count(*) FROM crm.companies WHERE deletion_origin='legacy' AND deleted_at IS NOT NULL)+(SELECT count(*) FROM crm.contacts WHERE deletion_origin='legacy' AND deleted_at IS NOT NULL),
 'new_app_audit_events',(SELECT count(*) FROM crm.audit_events)
);
