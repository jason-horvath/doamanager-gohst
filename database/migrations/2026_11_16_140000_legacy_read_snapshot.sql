-- Immutable source evidence, kept separate from operational staff identities.
CREATE SCHEMA legacy;
CREATE TABLE legacy.snapshots (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 digest text NOT NULL UNIQUE CHECK (length(digest)=64),
 source text NOT NULL CHECK (source='doa_manager'),
 captured_at timestamptz NOT NULL,
 imported_at timestamptz NOT NULL DEFAULT now(),
 metadata jsonb NOT NULL,
 counts jsonb NOT NULL DEFAULT '{}'
);
CREATE TABLE legacy.records (
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),
 source_table text NOT NULL,
 source_id bigint NOT NULL,
 data jsonb NOT NULL CHECK (jsonb_typeof(data)='object'),
 PRIMARY KEY(snapshot_id,source_table,source_id)
);
CREATE TABLE legacy.current_snapshot (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id)
);
-- Search expressions keep business fields separate from credential-bearing raw records.
CREATE INDEX legacy_company_name ON legacy.records(snapshot_id,lower(data->>'companyName'),source_id) WHERE source_table='company';
CREATE INDEX legacy_contact_company ON legacy.records(snapshot_id,((data->>'companyId')::bigint),source_id) WHERE source_table='contacts';
CREATE INDEX legacy_inventory_company ON legacy.records(snapshot_id,((data->>'companyId')::bigint),source_id) WHERE source_table='billboard';
CREATE VIEW directory_companies AS
 SELECT r.source_id AS id, coalesce(r.data->>'companyName','') AS name,
 (r.data->>'companyTypeId')::integer AS type_id,
 coalesce(r.data->>'email','') AS email, coalesce(r.data->>'phone','') AS phone,
 coalesce(r.data->>'address1','') AS address, coalesce(r.data->>'city','') AS city,
 coalesce(s.data->>'abbreviation','') AS state, coalesce(r.data->>'zip','') AS postal_code,
 (r.data->>'status')::integer AS status, (r.data->>'rowStatus')::integer AS row_status
 FROM legacy.records r JOIN legacy.current_snapshot current ON current.snapshot_id=r.snapshot_id
 LEFT JOIN legacy.records s ON s.snapshot_id=r.snapshot_id AND s.source_table='plu_states' AND s.source_id=(r.data->>'state')::bigint
 WHERE r.source_table='company';
CREATE VIEW directory_contacts AS
 SELECT r.source_id AS id, (r.data->>'companyId')::bigint AS company_id,
 coalesce(r.data->>'firstname','') AS first_name, coalesce(r.data->>'lastname','') AS last_name,
 coalesce(r.data->>'title','') AS title, coalesce(r.data->>'email','') AS email,
 coalesce(nullif(r.data->>'officePhone',''),r.data->>'mobilePhone','') AS phone,
 (r.data->>'status')::integer AS status, (r.data->>'rowStatus')::integer AS row_status
 FROM legacy.records r JOIN legacy.current_snapshot current ON current.snapshot_id=r.snapshot_id
 WHERE r.source_table='contacts';
CREATE VIEW directory_inventory AS
 SELECT r.source_id AS id, (r.data->>'companyId')::bigint AS company_id,
 coalesce(r.data->>'unitNumber','') AS unit_number, coalesce(r.data->>'locationName','') AS name,
 coalesce(r.data->>'address','') AS address, coalesce(r.data->>'city','') AS city,
 coalesce(s.data->>'abbreviation','') AS state, coalesce(r.data->>'zip','') AS postal_code,
 coalesce(t.data->>'content','') AS media_type, coalesce(m.data->>'dmaShort','') AS market,
 coalesce(cbsa.data->>'dmaShort','') AS cbsa,
 (r.data->>'latitude')::numeric AS latitude, (r.data->>'longitude')::numeric AS longitude,
 (r.data->>'height')::numeric AS height, (r.data->>'width')::numeric AS width,
 coalesce(r.data->>'description','') AS description,
 (r.data->>'status')::integer AS status, (r.data->>'rowStatus')::integer AS row_status
 FROM legacy.records r JOIN legacy.current_snapshot current ON current.snapshot_id=r.snapshot_id
 LEFT JOIN legacy.records s ON s.snapshot_id=r.snapshot_id AND s.source_table='plu_states' AND s.source_id=(r.data->>'state')::bigint
 LEFT JOIN legacy.records t ON t.snapshot_id=r.snapshot_id AND t.source_table='lu_advertisingtype' AND t.source_id=(r.data->>'typeId')::bigint
 LEFT JOIN legacy.records m ON m.snapshot_id=r.snapshot_id AND m.source_table='lu_market' AND m.source_id=(r.data->>'marketId')::bigint
 LEFT JOIN legacy.records cbsa ON cbsa.snapshot_id=r.snapshot_id AND cbsa.source_table='lu_market' AND cbsa.source_id=(r.data->>'cbsaId')::bigint
 WHERE r.source_table='billboard';
