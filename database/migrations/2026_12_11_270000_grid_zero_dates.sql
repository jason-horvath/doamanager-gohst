-- PHP/MySQL DATE comparison treats all fractional zero timestamps as the same
-- sentinel. Keep them unknown before choosing a referenced flight's real dates.
CREATE FUNCTION grid_source.valid_date(value text) RETURNS text LANGUAGE sql IMMUTABLE AS $$ SELECT CASE WHEN value LIKE '0000-%' THEN NULL ELSE nullif(value,'') END $$;
