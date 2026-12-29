-- Small indexed catalog metadata must not require decoding display polygons.
ALTER TABLE geodata.records ADD COLUMN area_name text GENERATED ALWAYS AS(CASE WHEN source_table='geo_area' THEN data->>'name' END) STORED;
CREATE INDEX geo_area_catalog ON geodata.records(snapshot_id,dataset_id,kind,code) INCLUDE(area_id,area_name,market_key,valid) WHERE source_table='geo_area';
ANALYZE geodata.records;
