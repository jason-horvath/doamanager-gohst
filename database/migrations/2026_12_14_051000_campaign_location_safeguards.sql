ALTER TABLE locations.points ADD CONSTRAINT coordinates_complete CHECK((latitude IS NULL AND longitude IS NULL) OR(latitude IS NOT NULL AND longitude IS NOT NULL AND latitude BETWEEN -90 AND 90 AND longitude BETWEEN -180 AND 180 AND(latitude<>0 OR longitude<>0)));
ALTER TABLE locations.imports RENAME COLUMN file TO document;
ALTER TABLE locations.imports RENAME COLUMN book TO source_book;
ALTER TABLE locations.imports RENAME COLUMN preview TO payload;
CREATE OR REPLACE VIEW locations.coverage_points AS
 SELECT s.snapshot_id,s.source_id id,(s.data->>'locationListId')::bigint list_id,coalesce(s.data->>'locationName','')name,coalesce(s.data->>'locationNumber','')number,coalesce(s.data->>'address','')address,coalesce(s.data->>'city','')city,coalesce(st.code,s.data->>'state','')state,coalesce(nullif(s.data->>'state','')::bigint,0)state_id,coalesce(s.data->>'zip','')postal,coalesce(s.data->>'country','')country,
 coalesce(nullif(s.data->>'locationTypeId','')::integer,0)kind,coalesce(nullif(s.data->>'marketId','')::bigint,0)market_id,
 CASE WHEN proximity.point(s.data->>'latitude',s.data->>'longitude') IS NOT NULL THEN(s.data->>'latitude')::double precision END latitude,CASE WHEN proximity.point(s.data->>'latitude',s.data->>'longitude') IS NOT NULL THEN(s.data->>'longitude')::double precision END longitude,
 proximity.point(s.data->>'latitude',s.data->>'longitude')geog,s.data->>'rowStatus' IS DISTINCT FROM '1' is_deleted,0::bigint revision,NULL::timestamptz created_at,NULL::bigint created_by,NULL::timestamptz updated_at,NULL::bigint updated_by,
 s.snapshot_id source_snapshot_id,s.data source_data,locations.identity_key(s.data)identity_key,'source'::text coordinate_origin
 FROM rfp_coverage.source s LEFT JOIN crm.states st ON st.id=nullif(s.data->>'state','')::bigint WHERE s.source_table='location' AND NOT EXISTS(SELECT 1 FROM locations.points p WHERE p.id=s.source_id)
 UNION ALL SELECT coalesce((SELECT snapshot_id FROM rfp_coverage.import),0),id,list_id,name,number,address,city,state,state_id,postal,country,kind,market_id,latitude,longitude,geog,is_deleted,revision,created_at,created_by,updated_at,updated_by,source_snapshot_id,source_data,identity_key,coordinate_origin FROM locations.points;
