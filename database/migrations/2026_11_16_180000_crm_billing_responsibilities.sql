CREATE TABLE crm.company_billing (
 company_id bigint PRIMARY KEY REFERENCES crm.companies(id),email text NOT NULL,phone text NOT NULL
);
CREATE TABLE crm.responsibility_catalog (
 key text PRIMARY KEY,label text NOT NULL,source_field text NOT NULL UNIQUE,enabled_value integer NOT NULL,editable boolean NOT NULL
);
INSERT INTO crm.responsibility_catalog VALUES
 ('availability','Availability','availabilityContact',1,true),('production','Production','prodContact',2,true),
 ('contracts','Contracts','contractContact',2,true),('billing','Billing','billingContact',2,true),
 ('pop','Proof of performance (POP)','locationContact',2,true),('programmatic','Programmatic','programmaticContact',2,true),
 ('legacy_pop','Separate legacy POP flag','popContact',2,false);
CREATE TABLE crm.contact_responsibilities (
 contact_id bigint NOT NULL REFERENCES crm.contacts(id),responsibility_key text NOT NULL REFERENCES crm.responsibility_catalog(key),
 enabled boolean NOT NULL,source_value integer,PRIMARY KEY(contact_id,responsibility_key)
);
CREATE TABLE crm.contact_business_notes (
 contact_id bigint PRIMARY KEY REFERENCES crm.contacts(id),responsibilities text NOT NULL
);
-- Preserve the first seed's ownership/drift guard and add related records exactly once.
ALTER FUNCTION crm.seed_from_snapshot(bigint) RENAME TO seed_profiles_from_snapshot;
CREATE FUNCTION crm.seed_from_snapshot(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 PERFORM crm.seed_profiles_from_snapshot(target_snapshot);
 INSERT INTO crm.company_billing
 SELECT c.id,coalesce(r.data->>'billingEmail',''),coalesce(r.data->>'billingPhone','')
 FROM crm.companies c JOIN legacy.records r ON r.snapshot_id=c.source_snapshot_id AND r.source_table='company' AND r.source_id=c.legacy_id
 ON CONFLICT DO NOTHING;
 INSERT INTO crm.contact_business_notes
 SELECT c.id,coalesce(r.data->>'responsibilities','')
 FROM crm.contacts c JOIN legacy.records r ON r.snapshot_id=c.source_snapshot_id AND r.source_table='contacts' AND r.source_id=c.legacy_id
 ON CONFLICT DO NOTHING;
 INSERT INTO crm.contact_responsibilities
 SELECT c.id,k.key,coalesce((r.data->>k.source_field)::integer,0)=k.enabled_value,(r.data->>k.source_field)::integer
 FROM crm.contacts c JOIN legacy.records r ON r.snapshot_id=c.source_snapshot_id AND r.source_table='contacts' AND r.source_id=c.legacy_id
 CROSS JOIN crm.responsibility_catalog k ON CONFLICT DO NOTHING;
END $$;
DO $$ DECLARE current_id bigint; BEGIN
 SELECT snapshot_id INTO current_id FROM legacy.current_snapshot;
 IF current_id IS NOT NULL THEN PERFORM crm.seed_from_snapshot(current_id); END IF;
END $$;
CREATE INDEX crm_responsibility_lookup ON crm.contact_responsibilities(responsibility_key,enabled,contact_id);
CREATE VIEW crm.contact_responsibility_summary AS
 SELECT contact_id,
 bool_or(enabled AND responsibility_key='availability') AS availability,
 bool_or(enabled AND responsibility_key='production') AS production,
 bool_or(enabled AND responsibility_key='contracts') AS contracts,
 bool_or(enabled AND responsibility_key='billing') AS billing,
 bool_or(enabled AND responsibility_key='pop') AS pop,
 bool_or(enabled AND responsibility_key='programmatic') AS programmatic,
 max(source_value) FILTER(WHERE responsibility_key='legacy_pop') AS legacy_pop_value
 FROM crm.contact_responsibilities GROUP BY contact_id;

CREATE OR REPLACE VIEW directory_companies AS
 SELECT c.id,c.name,c.type_id,c.email,c.phone,a.address1 AS address,a.city,coalesce(s.code,'') AS state,a.postal_code,
 c.business_status AS status,CASE WHEN c.is_deleted THEN CASE WHEN c.legacy_row_status<>1 THEN c.legacy_row_status ELSE 0 END ELSE 1 END AS row_status,
 a.address2,coalesce(s.id,0) AS state_id,c.internal_note,c.revision,c.is_deleted,c.deleted_at,c.updated_at,ba.address1 AS billing_address,ba.city AS billing_city,coalesce(bs.id,0) AS billing_state_id,coalesce(bs.code,'') AS billing_state,ba.postal_code AS billing_postal_code,bi.email AS billing_email,bi.phone AS billing_phone
 FROM crm.companies c JOIN crm.company_addresses a ON a.company_id=c.id AND a.kind='primary' LEFT JOIN crm.states s ON s.id=a.state_id JOIN crm.company_addresses ba ON ba.company_id=c.id AND ba.kind='billing' LEFT JOIN crm.states bs ON bs.id=ba.state_id JOIN crm.company_billing bi ON bi.company_id=c.id;
CREATE OR REPLACE VIEW directory_contacts AS
 SELECT c.id,coalesce(c.company_id,c.source_company_id) AS company_id,c.first_name,c.last_name,c.title,c.email,coalesce(nullif(c.office_phone,''),c.mobile_phone) AS phone,
 c.business_status AS status,CASE WHEN c.is_deleted THEN CASE WHEN c.legacy_row_status<>1 THEN c.legacy_row_status ELSE 0 END ELSE 1 END AS row_status,
 c.office_phone,c.mobile_phone,c.home_phone,c.fax_phone,a.address1 AS address,a.address2,a.city,coalesce(s.code,'') AS state,coalesce(s.id,0) AS state_id,a.postal_code,
 c.internal_note,c.revision,c.is_deleted,c.deleted_at,c.updated_at,n.responsibilities AS responsibility_text,r.availability,r.production,r.contracts,r.billing,r.pop,r.programmatic,coalesce(r.legacy_pop_value,0) AS legacy_pop_value
 FROM crm.contacts c JOIN crm.contact_addresses a ON a.contact_id=c.id LEFT JOIN crm.states s ON s.id=a.state_id JOIN crm.contact_business_notes n ON n.contact_id=c.id JOIN crm.contact_responsibility_summary r ON r.contact_id=c.id;
