-- JSON predicates are correlated: without multicolumn statistics a new identity
-- index can appear to return one row and defeat LIMIT/KNN on national lists.
CREATE STATISTICS locations_coverage_scope(mcv,dependencies) ON source_table,(data->>'rowStatus'),((data->>'locationListId')::bigint) FROM rfp_coverage.source;
CREATE STATISTICS locations_grid_scope(mcv,dependencies) ON source_table,(data->>'rowStatus'),((data->>'locationListId')::bigint) FROM grid_source.source;
ANALYZE rfp_coverage.source;
ANALYZE grid_source.source;
