-- Aggregate-only evidence. No personal values or source secrets are emitted.
WITH seed AS (SELECT snapshot_id FROM crm.seed_state WHERE singleton)
SELECT json_build_object(
 'source_snapshot_id',(SELECT snapshot_id FROM seed),
 'billing_rows',(SELECT count(*) FROM crm.company_billing),
 'billing_delivery_differences',(SELECT count(*) FROM crm.company_billing b JOIN crm.companies c ON c.id=b.company_id JOIN legacy.records r ON r.snapshot_id=c.source_snapshot_id AND r.source_table='company' AND r.source_id=c.legacy_id WHERE b.email IS DISTINCT FROM coalesce(r.data->>'billingEmail','') OR b.phone IS DISTINCT FROM coalesce(r.data->>'billingPhone','')),
 'responsibility_rows',(SELECT count(*) FROM crm.contact_responsibilities),
 'responsibility_source_differences',(SELECT count(*) FROM crm.contact_responsibilities a JOIN crm.contacts c ON c.id=a.contact_id JOIN crm.responsibility_catalog k ON k.key=a.responsibility_key JOIN legacy.records r ON r.snapshot_id=c.source_snapshot_id AND r.source_table='contacts' AND r.source_id=c.legacy_id WHERE a.source_value IS DISTINCT FROM (r.data->>k.source_field)::integer),
 'responsibility_mapping_differences',(SELECT count(*) FROM crm.contact_responsibilities a JOIN crm.responsibility_catalog k ON k.key=a.responsibility_key WHERE a.enabled IS DISTINCT FROM (coalesce(a.source_value,0)=k.enabled_value)),
 'responsibility_note_differences',(SELECT count(*) FROM crm.contact_business_notes n JOIN crm.contacts c ON c.id=n.contact_id JOIN legacy.records r ON r.snapshot_id=c.source_snapshot_id AND r.source_table='contacts' AND r.source_id=c.legacy_id WHERE n.responsibilities IS DISTINCT FROM coalesce(r.data->>'responsibilities','')),
 'nonstandard_responsibility_values',(SELECT count(*) FROM crm.contact_responsibilities a JOIN crm.responsibility_catalog k ON k.key=a.responsibility_key WHERE a.source_value<>0 AND a.source_value<>k.enabled_value),
 'campaign_briefs',(SELECT count(*) FROM campaign.briefs),
 'campaign_brief_source_differences',(SELECT count(*) FROM campaign.briefs b JOIN readmodel.campaigns p ON p.id=b.campaign_id AND p.snapshot_id=b.source_snapshot_id WHERE b.source_content IS DISTINCT FROM p.brief),
 'campaign_brief_content_differences',(SELECT count(*) FROM campaign.briefs WHERE content IS DISTINCT FROM source_content),
 'rfp_specifics_with_html',(SELECT count(*) FROM campaign.briefs WHERE source_content->>'rfpSpecifics' ~ '<[a-zA-Z]'),
 'brief_audit_events',(SELECT count(*) FROM campaign.brief_audit)
);
