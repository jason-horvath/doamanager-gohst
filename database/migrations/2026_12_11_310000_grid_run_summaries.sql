-- Histories browse compact capture manifests, not every full worksheet of 25 runs.
-- Generated manifests cannot drift from the immutable full source/template.
CREATE FUNCTION grid.compact_book(book jsonb) RETURNS jsonb LANGUAGE sql IMMUTABLE AS $$ SELECT book||jsonb_build_object('sheets',coalesce(jsonb_agg(sheet-'rows'),'[]')) FROM jsonb_array_elements(coalesce(book->'sheets','[]')) sheet $$;
ALTER TABLE grid.runs ADD COLUMN source_summary jsonb GENERATED ALWAYS AS(grid.compact_book(source_book)) STORED,ADD COLUMN destination_summary jsonb GENERATED ALWAYS AS(grid.compact_book(destination_book)) STORED;
