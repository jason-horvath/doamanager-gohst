CREATE INDEX grid_source_location_list ON grid_source.source(snapshot_id,((data->>'locationListId')::bigint),source_id) WHERE source_table='location';
