-- Match source blank-string decisions without rewriting raw identifiers or names.
CREATE FUNCTION grid_source.nonblank(value text) RETURNS text LANGUAGE sql IMMUTABLE AS $$ SELECT CASE WHEN btrim(value)='' THEN NULL ELSE value END $$;
