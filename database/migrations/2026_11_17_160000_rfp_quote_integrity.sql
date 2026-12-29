-- Drafts are flexible, but every inventory reference and submitted quote has a
-- constrained relational destination in addition to the immutable receipt JSON.
ALTER TABLE rfp.draft_lines ADD COLUMN source_snapshot_id bigint;
UPDATE rfp.draft_lines d SET source_snapshot_id=q.source_snapshot_id FROM rfp.requests q WHERE q.id=d.request_id;
ALTER TABLE rfp.draft_lines ALTER COLUMN source_snapshot_id SET NOT NULL;
ALTER TABLE rfp.draft_lines ADD FOREIGN KEY(source_snapshot_id,unit_id) REFERENCES readmodel.inventory(snapshot_id,id);
ALTER TABLE rfp.submissions ADD COLUMN source_snapshot_id bigint REFERENCES legacy.snapshots(id);
UPDATE rfp.submissions s SET source_snapshot_id=q.source_snapshot_id FROM rfp.requests q WHERE q.id=s.request_id;
ALTER TABLE rfp.submissions ALTER COLUMN source_snapshot_id SET NOT NULL;
CREATE TABLE rfp.submission_lines(
 submission_id bigint NOT NULL REFERENCES rfp.submissions(id),source_snapshot_id bigint NOT NULL,
 unit_id bigint NOT NULL,available integer NOT NULL CHECK(available IN(1,2)),
 rate_type integer NOT NULL CHECK(rate_type IN(0,1,2,3,4,11)),entered_rate numeric(20,2) NOT NULL CHECK(entered_rate>=0),
 four_week_rate numeric(20,2) NOT NULL CHECK(four_week_rate>=0),
 production numeric(20,2) NOT NULL CHECK(production>=0),installation numeric(20,2) NOT NULL CHECK(installation>=0),
 spots integer NOT NULL CHECK(spots BETWEEN 0 AND 10000),start_date date,end_date date,notes text NOT NULL,
 PRIMARY KEY(submission_id,unit_id),FOREIGN KEY(source_snapshot_id,unit_id) REFERENCES readmodel.inventory(snapshot_id,id),
 CHECK(available<>1 OR (entered_rate>0 AND rate_type IN(1,2,3,4,11))),CHECK(end_date>=start_date)
);
CREATE TABLE rfp.submission_legacy_lines(
 submission_id bigint NOT NULL REFERENCES rfp.submissions(id),source_snapshot_id bigint NOT NULL,availability_id bigint NOT NULL,
 PRIMARY KEY(submission_id,availability_id),FOREIGN KEY(source_snapshot_id,availability_id) REFERENCES readmodel.rfp_availability(snapshot_id,id)
);
CREATE INDEX rfp_availability_history ON readmodel.rfp_availability(snapshot_id,campaign_id,id DESC);
CREATE INDEX rfp_audit_campaign ON rfp.audit_events(campaign_id,id DESC);
-- Keep draft restoration compatible with the new inventory reference constraint.
ALTER FUNCTION rfp.seed_from_snapshot(bigint) RENAME TO seed_legacy_drafts_from_snapshot;
CREATE FUNCTION rfp.seed_from_snapshot(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 -- The old draft seeder omits this new field. Scope the default to this
 -- transaction and supply it only during import, never from a web request.
 PERFORM set_config('rfp.import_snapshot',target_snapshot::text,true);
 PERFORM rfp.seed_legacy_drafts_from_snapshot(target_snapshot);
END $$;
ALTER TABLE rfp.draft_lines ALTER COLUMN source_snapshot_id SET DEFAULT nullif(current_setting('rfp.import_snapshot',true),'')::bigint;
