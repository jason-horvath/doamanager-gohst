CREATE SCHEMA rfp_coverage;
CREATE TABLE rfp_coverage.snapshots(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,digest text NOT NULL UNIQUE,captured_at timestamptz NOT NULL,imported_at timestamptz NOT NULL DEFAULT clock_timestamp(),metadata jsonb NOT NULL,counts jsonb NOT NULL);
CREATE TABLE rfp_coverage.source(snapshot_id bigint NOT NULL REFERENCES rfp_coverage.snapshots(id),source_table text NOT NULL CHECK(source_table IN('rfp_queue_cohort','location','location_lists','proposal_locations')),source_id bigint NOT NULL,data jsonb NOT NULL,PRIMARY KEY(snapshot_id,source_table,source_id));
CREATE TABLE rfp_coverage.import(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),snapshot_id bigint NOT NULL REFERENCES rfp_coverage.snapshots(id));
CREATE TRIGGER immutable_coverage_source BEFORE UPDATE OR DELETE ON rfp_coverage.source FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE INDEX coverage_queue_campaign ON rfp_coverage.source(snapshot_id,((data->>'proposalId')::bigint),((data->>'companyId')::bigint)) WHERE source_table='rfp_queue_cohort';
CREATE INDEX coverage_location_list ON rfp_coverage.source(snapshot_id,((data->>'locationListId')::bigint),source_id) WHERE source_table='location';
CREATE INDEX coverage_campaign_list ON rfp_coverage.source(snapshot_id,((data->>'proposalId')::bigint),((data->>'locationListId')::bigint)) WHERE source_table='proposal_locations';
CREATE FUNCTION rfp_coverage.seed(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO rfp_coverage.import VALUES(true,target_snapshot) ON CONFLICT(singleton) DO UPDATE SET snapshot_id=excluded.snapshot_id;
 ANALYZE rfp_coverage.source;
END $$;
