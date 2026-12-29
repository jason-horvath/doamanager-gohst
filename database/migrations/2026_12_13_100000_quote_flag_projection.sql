-- Build native forced-production flags once per immutable submission, rather
-- than repeatedly scanning its entire JSON line array for each quoted board.
-- Duplicate identities retain the old scalar-subquery failure behavior.
CREATE FUNCTION rfp.quote_forced_flags(lines jsonb) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE PARALLEL SAFE AS $$
DECLARE total bigint; distinct_units bigint; flags jsonb;
BEGIN
 SELECT count(*),count(DISTINCT unit_id),coalesce(jsonb_object_agg(unit_id::text,coalesce(forced,'false')='true'),'{}'::jsonb)
 INTO total,distinct_units,flags
 FROM(SELECT (value->>'unit_id')::bigint unit_id,value->>'forced_production' forced
      FROM jsonb_array_elements(lines) WHERE value->>'unit_id' IS NOT NULL) values_by_unit;
 IF total<>distinct_units THEN RAISE EXCEPTION 'Duplicate billboard identity in immutable RFP line evidence'; END IF;
 RETURN flags;
END;
$$;
