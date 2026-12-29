CREATE SCHEMA vendor_notes;
CREATE TABLE vendor_notes.snapshots(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,digest text NOT NULL UNIQUE,captured_at timestamptz NOT NULL,imported_at timestamptz NOT NULL DEFAULT clock_timestamp(),metadata jsonb NOT NULL,counts jsonb NOT NULL);
CREATE TABLE vendor_notes.source(snapshot_id bigint NOT NULL REFERENCES vendor_notes.snapshots(id),source_table text NOT NULL CHECK(source_table='proposal_vendor_note'),source_id bigint NOT NULL,data jsonb NOT NULL,PRIMARY KEY(snapshot_id,source_table,source_id));
CREATE TABLE vendor_notes.import(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),snapshot_id bigint NOT NULL REFERENCES vendor_notes.snapshots(id));
CREATE SEQUENCE vendor_notes.native_id START 1000000000000;
CREATE TABLE vendor_notes.records(id bigint PRIMARY KEY DEFAULT nextval('vendor_notes.native_id'),legacy_id bigint UNIQUE,campaign_id bigint NOT NULL,vendor_id bigint NOT NULL,body text NOT NULL,format text NOT NULL CHECK(format IN('legacy','plain','rich')),visibility text NOT NULL CHECK(visibility IN('vendor','staff')),origin text NOT NULL CHECK(origin IN('legacy','response','decline','internal')),source_user_id bigint,source_date text,created_by bigint REFERENCES users(id),contact_id bigint REFERENCES crm.contacts(id),created_at timestamptz,submission_id bigint REFERENCES rfp.submissions(id),revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),archived boolean NOT NULL DEFAULT false,UNIQUE(submission_id,origin));
CREATE INDEX vendor_note_scope ON vendor_notes.records(campaign_id,vendor_id,id);
CREATE TABLE vendor_notes.events(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,note_id bigint NOT NULL REFERENCES vendor_notes.records(id),revision bigint NOT NULL,actor_id bigint NOT NULL REFERENCES users(id),action text NOT NULL,reason text NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),before_state jsonb NOT NULL,after_state jsonb NOT NULL,UNIQUE(note_id,revision));
CREATE TABLE vendor_notes.commands(request_key text PRIMARY KEY,actor_id bigint NOT NULL REFERENCES users(id),campaign_id bigint NOT NULL,payload jsonb NOT NULL,note_id bigint NOT NULL REFERENCES vendor_notes.records(id));
CREATE TRIGGER immutable_vendor_note_source BEFORE UPDATE OR DELETE ON vendor_notes.source FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TRIGGER immutable_vendor_note_events BEFORE UPDATE OR DELETE ON vendor_notes.events FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TRIGGER immutable_vendor_note_commands BEFORE UPDATE OR DELETE ON vendor_notes.commands FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE FUNCTION vendor_notes.protect_origin() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP='DELETE' OR NEW.id IS DISTINCT FROM OLD.id OR NEW.legacy_id IS DISTINCT FROM OLD.legacy_id OR NEW.campaign_id IS DISTINCT FROM OLD.campaign_id OR NEW.vendor_id IS DISTINCT FROM OLD.vendor_id OR NEW.origin IS DISTINCT FROM OLD.origin OR NEW.visibility IS DISTINCT FROM OLD.visibility OR NEW.source_user_id IS DISTINCT FROM OLD.source_user_id OR NEW.source_date IS DISTINCT FROM OLD.source_date OR NEW.created_by IS DISTINCT FROM OLD.created_by OR NEW.created_at IS DISTINCT FROM OLD.created_at OR NEW.contact_id IS DISTINCT FROM OLD.contact_id OR NEW.submission_id IS DISTINCT FROM OLD.submission_id THEN RAISE EXCEPTION 'Vendor note provenance and ownership are immutable'; END IF;RETURN NEW;
END $$;
CREATE TRIGGER protect_vendor_note_origin BEFORE UPDATE OR DELETE ON vendor_notes.records FOR EACH ROW EXECUTE FUNCTION vendor_notes.protect_origin();
CREATE FUNCTION vendor_notes.seed(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
DECLARE previous bigint;
BEGIN
 PERFORM pg_advisory_xact_lock(617230450);
 SELECT snapshot_id INTO previous FROM vendor_notes.import;
 IF previous IS NOT NULL THEN
  IF EXISTS((SELECT source_table,source_id,data FROM vendor_notes.source WHERE snapshot_id=previous EXCEPT SELECT source_table,source_id,data FROM vendor_notes.source WHERE snapshot_id=target_snapshot) UNION ALL(SELECT source_table,source_id,data FROM vendor_notes.source WHERE snapshot_id=target_snapshot EXCEPT SELECT source_table,source_id,data FROM vendor_notes.source WHERE snapshot_id=previous)) THEN RAISE EXCEPTION 'Vendor-note source drift requires reviewed merge'; END IF;
 ELSE
  INSERT INTO vendor_notes.records(id,legacy_id,campaign_id,vendor_id,body,format,visibility,origin,source_user_id,source_date)
  SELECT source_id,source_id,(data->>'proposalId')::bigint,(data->>'vendorId')::bigint,coalesce(data->>'note',''),'legacy','vendor','legacy',(data->>'userId')::bigint,data->>'datetime' FROM vendor_notes.source WHERE snapshot_id=target_snapshot;
 END IF;
 INSERT INTO vendor_notes.import VALUES(true,target_snapshot) ON CONFLICT(singleton) DO UPDATE SET snapshot_id=excluded.snapshot_id;
END $$;
-- Project immutable Go receipts once. Capturing notes never updates the receipt.
CREATE FUNCTION vendor_notes.capture_submission(target_submission bigint) RETURNS void LANGUAGE sql AS $$
 INSERT INTO vendor_notes.records(campaign_id,vendor_id,body,format,visibility,origin,created_by,contact_id,created_at,submission_id)
 SELECT q.campaign_id,q.company_id,n.body,'plain','vendor',n.origin,s.actor_id,s.contact_id,s.created_at,s.id
 FROM rfp.submissions s JOIN rfp.requests q ON q.id=s.request_id CROSS JOIN LATERAL(VALUES(s.note,'response'),(CASE WHEN s.outcome='declined' THEN 'Decline reason: '||s.decline_reason END,'decline')) n(body,origin)
 WHERE s.id=target_submission AND nullif(btrim(CASE WHEN n.origin='decline' THEN s.decline_reason ELSE n.body END),'') IS NOT NULL ON CONFLICT(submission_id,origin) DO NOTHING;
$$;
SELECT vendor_notes.capture_submission(id) FROM rfp.submissions;
INSERT INTO activity.event_types(code,label,category,configurable) VALUES('vendor_note_created','Internal vendor note added','sales',true),('vendor_note_corrected','Vendor note corrected','sales',true),('vendor_note_archived','Vendor note archived','sales',true),('vendor_note_restored','Vendor note restored','sales',true) ON CONFLICT(code) DO NOTHING;
