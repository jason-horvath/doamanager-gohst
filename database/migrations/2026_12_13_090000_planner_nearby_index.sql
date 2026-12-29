-- Radius lookup across current active inventory. Geography handles antimeridian
-- and high-latitude distances without the legacy approximate bounding box.
-- Invalid/placeholder coordinates remain preserved, outside the usable index.
CREATE INDEX planner_inventory_nearby ON readmodel.inventory USING gist
 ((ST_SetSRID(ST_MakePoint(longitude::double precision,latitude::double precision),4326)::geography))
 WHERE row_status=1 AND status=1 AND latitude BETWEEN -90 AND 90
 AND longitude BETWEEN -180 AND 180 AND NOT(latitude=0 AND longitude=0);
