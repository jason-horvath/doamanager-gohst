CREATE EXTENSION IF NOT EXISTS postgis;
CREATE SCHEMA geodata;
CREATE TABLE geodata.snapshots(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,digest text NOT NULL UNIQUE,
 source text NOT NULL,captured_at timestamptz NOT NULL,imported_at timestamptz NOT NULL DEFAULT clock_timestamp(),metadata jsonb NOT NULL,counts jsonb NOT NULL
);
-- All mapping tables, all versions, legacy rows and issues are retained. Geometry
-- is the lossless typed destination for geo_area.shape, not a second JSON copy.
CREATE TABLE geodata.records(
 snapshot_id bigint NOT NULL REFERENCES geodata.snapshots(id),source_table text NOT NULL,source_key text NOT NULL,data jsonb NOT NULL,
 shape geometry(Geometry,4326),shape_sha256 text,shape_order smallint,
 area_id bigint GENERATED ALWAYS AS(CASE WHEN source_table='geo_area' THEN (data->>'id')::bigint END) STORED,
 dataset_id bigint GENERATED ALWAYS AS((data->>'dataset_id')::bigint) STORED,
 kind text GENERATED ALWAYS AS(data->>'kind') STORED,
 code text GENERATED ALWAYS AS(data->>'code') STORED,
 market_key text GENERATED ALWAYS AS(data->>'market_key') STORED,
 zip text GENERATED ALWAYS AS(CASE WHEN coalesce(data->>'ZIP',data->>'zip') ~ '^[0-9]{1,5}$' THEN lpad(coalesce(data->>'ZIP',data->>'zip'),5,'0') END) STORED,
 valid boolean GENERATED ALWAYS AS(CASE WHEN shape IS NOT NULL THEN ST_IsValid(shape) END) STORED,
 PRIMARY KEY(snapshot_id,source_table,source_key),
 CHECK((source_table='geo_area')=(shape IS NOT NULL)),
 CHECK(shape IS NULL OR shape_sha256 ~ '^[a-f0-9]{64}$'),CHECK(shape_order IS NULL OR shape_order IN(0,1))
);
CREATE UNIQUE INDEX geo_area_identity ON geodata.records(snapshot_id,area_id) WHERE source_table='geo_area';
CREATE UNIQUE INDEX geo_area_code ON geodata.records(snapshot_id,dataset_id,kind,code) WHERE source_table='geo_area';
CREATE INDEX geo_area_market ON geodata.records(snapshot_id,dataset_id,market_key) WHERE source_table='geo_area' AND kind='market';
CREATE INDEX geo_area_geometry ON geodata.records USING gist(shape) WHERE source_table='geo_area' AND valid;
CREATE INDEX geo_zip_geography ON geodata.records USING gist((shape::geography)) WHERE source_table='geo_area' AND kind='zip' AND valid;
CREATE INDEX geo_legacy_zip ON geodata.records(snapshot_id,source_table,zip) WHERE zip IS NOT NULL;
CREATE INDEX geo_membership_market ON geodata.records(snapshot_id,dataset_id,(data->>'market_code'),(data->>'area_kind'),(data->>'area_code')) WHERE source_table='geo_membership';
CREATE TRIGGER immutable_geography_source BEFORE UPDATE OR DELETE ON geodata.records FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TRIGGER immutable_geography_snapshot BEFORE UPDATE OR DELETE ON geodata.snapshots FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TABLE geodata.publication(id boolean PRIMARY KEY DEFAULT true CHECK(id),snapshot_id bigint NOT NULL REFERENCES geodata.snapshots(id),dataset_id bigint,revision bigint NOT NULL DEFAULT 1,source_publication jsonb NOT NULL);
INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove,key_columns)VALUES('geodata.publication','record','none',false,false,ARRAY['id']);
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON geodata.publication FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON geodata.publication FOR EACH ROW EXECUTE FUNCTION record_audit.capture();
