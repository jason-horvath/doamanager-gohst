-- Build queryable typed projections once per immutable snapshot. Ordinary page
-- requests must not repeatedly decode the 244 MB source JSON archive.
CREATE SCHEMA readmodel;
CREATE TABLE readmodel.companies AS SELECT current.snapshot_id,d.* FROM directory_companies d CROSS JOIN legacy.current_snapshot current WITH NO DATA;
CREATE TABLE readmodel.contacts AS SELECT current.snapshot_id,d.* FROM directory_contacts d CROSS JOIN legacy.current_snapshot current WITH NO DATA;
CREATE TABLE readmodel.inventory AS SELECT current.snapshot_id,d.* FROM directory_inventory d CROSS JOIN legacy.current_snapshot current WITH NO DATA;
ALTER TABLE readmodel.companies ADD PRIMARY KEY(snapshot_id,id), ADD FOREIGN KEY(snapshot_id) REFERENCES legacy.snapshots(id);
ALTER TABLE readmodel.contacts ADD PRIMARY KEY(snapshot_id,id), ADD FOREIGN KEY(snapshot_id) REFERENCES legacy.snapshots(id);
ALTER TABLE readmodel.inventory ADD PRIMARY KEY(snapshot_id,id), ADD FOREIGN KEY(snapshot_id) REFERENCES legacy.snapshots(id);
CREATE INDEX directory_company_name ON readmodel.companies(snapshot_id,lower(name),id);
CREATE INDEX directory_company_type ON readmodel.companies(snapshot_id,type_id);
CREATE INDEX directory_contact_name ON readmodel.contacts(snapshot_id,lower(last_name),lower(first_name),id);
CREATE INDEX directory_contact_company ON readmodel.contacts(snapshot_id,company_id);
CREATE INDEX directory_inventory_number ON readmodel.inventory(snapshot_id,lower(unit_number),id);
CREATE INDEX directory_inventory_company ON readmodel.inventory(snapshot_id,company_id);
ALTER VIEW directory_companies SET SCHEMA legacy;
ALTER VIEW legacy.directory_companies RENAME TO project_companies;
ALTER VIEW directory_contacts SET SCHEMA legacy;
ALTER VIEW legacy.directory_contacts RENAME TO project_contacts;
ALTER VIEW directory_inventory SET SCHEMA legacy;
ALTER VIEW legacy.directory_inventory RENAME TO project_inventory;
CREATE FUNCTION legacy.build_directory(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 IF NOT EXISTS(SELECT 1 FROM legacy.current_snapshot WHERE snapshot_id=target_snapshot) THEN
  RAISE EXCEPTION 'directory projection requires the transaction current snapshot';
 END IF;
 INSERT INTO readmodel.companies SELECT target_snapshot,d.* FROM legacy.project_companies d;
 INSERT INTO readmodel.contacts SELECT target_snapshot,d.* FROM legacy.project_contacts d;
 INSERT INTO readmodel.inventory SELECT target_snapshot,d.* FROM legacy.project_inventory d;
END;
$$;
-- Populate an existing first-slice snapshot when upgrading this development DB.
DO $$ DECLARE active_snapshot bigint; BEGIN
 SELECT snapshot_id INTO active_snapshot FROM legacy.current_snapshot;
 IF active_snapshot IS NOT NULL THEN PERFORM legacy.build_directory(active_snapshot); END IF;
END $$;
CREATE VIEW directory_companies AS SELECT d.id,d.name,d.type_id,d.email,d.phone,d.address,d.city,d.state,d.postal_code,d.status,d.row_status FROM readmodel.companies d JOIN legacy.current_snapshot c ON c.snapshot_id=d.snapshot_id;
CREATE VIEW directory_contacts AS SELECT d.id,d.company_id,d.first_name,d.last_name,d.title,d.email,d.phone,d.status,d.row_status FROM readmodel.contacts d JOIN legacy.current_snapshot c ON c.snapshot_id=d.snapshot_id;
CREATE VIEW directory_inventory AS SELECT d.id,d.company_id,d.unit_number,d.name,d.address,d.city,d.state,d.postal_code,d.media_type,d.market,d.cbsa,d.latitude,d.longitude,d.height,d.width,d.description,d.status,d.row_status FROM readmodel.inventory d JOIN legacy.current_snapshot c ON c.snapshot_id=d.snapshot_id;
ANALYZE readmodel.companies;
ANALYZE readmodel.contacts;
ANALYZE readmodel.inventory;
ANALYZE legacy.current_snapshot;
ANALYZE legacy.snapshots;
