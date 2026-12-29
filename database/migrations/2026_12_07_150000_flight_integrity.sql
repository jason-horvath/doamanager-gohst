ALTER TABLE flights.assets ADD COLUMN width integer NOT NULL DEFAULT 0, ADD COLUMN height integer NOT NULL DEFAULT 0;
ALTER TABLE flights.records ADD CONSTRAINT flight_record_kind CHECK(kind IN('flight','creative','group','assignment','variant','dynamic','conflict')),
 ADD CONSTRAINT flight_payload_object CHECK(jsonb_typeof(data)='object'), ADD CONSTRAINT flight_positive_revision CHECK(revision>0);
ALTER TABLE flights.source ADD CONSTRAINT flight_source_object CHECK(jsonb_typeof(data)='object'), ADD CONSTRAINT flight_source_id CHECK(source_id>0),
 ADD CONSTRAINT flight_source_table CHECK(source_table IN('flight_date','creative','content_group','creative_dimensions','billboard_pop','dynamic_content','conflicting_ads','lu_periodtypes','lu_dynamicContentType','lu_font','lu_alignment','lu_overflow','data_connection'));
CREATE INDEX flight_conflict_pairs ON flights.records(((data->>'billboardId')::bigint),((data->>'proposal1Id')::bigint),((data->>'proposal2Id')::bigint)) WHERE kind='conflict';
