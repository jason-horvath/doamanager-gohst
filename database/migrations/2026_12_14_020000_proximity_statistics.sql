-- Populate expression statistics after the first spatial index build. These
-- relations are immutable source projections, not business-record mutations.
ANALYZE rfp_coverage.source;
ANALYZE grid_source.source;
