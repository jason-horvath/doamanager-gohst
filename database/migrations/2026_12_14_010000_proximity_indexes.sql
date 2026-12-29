CREATE EXTENSION IF NOT EXISTS btree_gist;
CREATE SCHEMA proximity;
-- Invalid original values stay in source; only valid points enter the index.
CREATE FUNCTION proximity.point(lat text,lon text) RETURNS geography LANGUAGE plpgsql IMMUTABLE PARALLEL SAFE AS $$
DECLARE a double precision;b double precision;BEGIN
 a=nullif(trim(lat),'')::double precision;b=nullif(trim(lon),'')::double precision;
 IF a BETWEEN -90 AND 90 AND b BETWEEN -180 AND 180 AND(a<>0 OR b<>0) THEN RETURN ST_SetSRID(ST_MakePoint(b,a),4326)::geography;END IF;
 RETURN NULL;
EXCEPTION WHEN invalid_text_representation OR numeric_value_out_of_range THEN RETURN NULL;
END $$;
CREATE INDEX coverage_proximity_knn ON rfp_coverage.source USING gist(snapshot_id,((data->>'locationListId')::bigint),proximity.point(data->>'latitude',data->>'longitude')) WHERE source_table='location' AND data->>'rowStatus'='1' AND proximity.point(data->>'latitude',data->>'longitude') IS NOT NULL;
CREATE INDEX grid_proximity_knn ON grid_source.source USING gist(snapshot_id,((data->>'locationListId')::bigint),proximity.point(data->>'latitude',data->>'longitude')) WHERE source_table='location' AND data->>'rowStatus'='1' AND proximity.point(data->>'latitude',data->>'longitude') IS NOT NULL;
