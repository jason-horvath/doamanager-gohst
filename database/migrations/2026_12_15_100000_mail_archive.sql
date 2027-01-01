CREATE SCHEMA mail_archive;
CREATE TABLE mail_archive.snapshots(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,digest text NOT NULL UNIQUE CHECK(length(digest)=64),metadata jsonb NOT NULL,counts jsonb NOT NULL,state text NOT NULL CHECK(state IN('loading','complete')),processed bigint NOT NULL DEFAULT 0,captured_at timestamptz NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),completed_at timestamptz,imported_by bigint REFERENCES users(id));
CREATE TABLE mail_archive.current(id boolean PRIMARY KEY DEFAULT true CHECK(id),snapshot_id bigint NOT NULL REFERENCES mail_archive.snapshots(id));
CREATE TABLE mail_archive.messages(
 snapshot_id bigint NOT NULL REFERENCES mail_archive.snapshots(id),id bigint NOT NULL,campaign_id bigint NOT NULL,company_id bigint NOT NULL,contact_id bigint NOT NULL,type_id bigint NOT NULL,parent_id bigint NOT NULL,batch_id bigint NOT NULL,
 recipient text NOT NULL,email text NOT NULL,vendor text NOT NULL,type_label text NOT NULL,subject text NOT NULL,from_name text NOT NULL,from_email text NOT NULL,cc text NOT NULL,source_actor text NOT NULL,
 state text NOT NULL CHECK(state IN('legacy_sent','legacy_pending','legacy_failed','legacy_deleted')),attempts integer NOT NULL,queued_at timestamptz,desired_at timestamptz,sent_at timestamptz,opened_at timestamptz,
 digest text NOT NULL CHECK(length(digest)=64),raw_bytes integer NOT NULL CHECK(raw_bytes>0),PRIMARY KEY(snapshot_id,id));
CREATE INDEX mail_archive_campaign ON mail_archive.messages(snapshot_id,campaign_id,queued_at DESC,id DESC);
CREATE INDEX mail_archive_company ON mail_archive.messages(snapshot_id,campaign_id,company_id,id DESC);
CREATE INDEX mail_archive_state ON mail_archive.messages(snapshot_id,campaign_id,state,id DESC);
CREATE TABLE mail_archive.contents(snapshot_id bigint NOT NULL,id bigint NOT NULL,compressed bytea NOT NULL,PRIMARY KEY(snapshot_id,id),FOREIGN KEY(snapshot_id,id)REFERENCES mail_archive.messages(snapshot_id,id));
CREATE TABLE mail_archive.records(snapshot_id bigint NOT NULL REFERENCES mail_archive.snapshots(id),kind text NOT NULL,id bigint NOT NULL,data jsonb NOT NULL,PRIMARY KEY(snapshot_id,kind,id));
CREATE INDEX mail_archive_attachment_links ON mail_archive.records(snapshot_id,((data->>'documentForId')::bigint),id)WHERE kind='documentlookup';
DO $$DECLARE t text;BEGIN FOREACH t IN ARRAY ARRAY['messages','contents','records']LOOP EXECUTE format('CREATE TRIGGER archive_immutable BEFORE UPDATE OR DELETE ON mail_archive.%I FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation()',t);END LOOP;END$$;
-- Compact union: historical content can never enter the claimable shared envelope table.
CREATE OR REPLACE VIEW mail_queue.proposal_messages AS
 SELECT e.campaign_id,e.origin source,e.source_id,e.company_id,e.contact_id,e.name recipient_name,e.email recipient_email,e.subject,e.kind purpose,
 CASE WHEN e.origin='rfp'AND d.state IS NULL AND ro.state='sent'THEN 'source_sent'WHEN d.state='queued'AND d.available_at>transaction_timestamp()THEN 'scheduled'ELSE coalesce(d.state,e.state)END state,
 CASE WHEN e.origin='rfp'THEN ro.created_at ELSE co.created_at END prepared_at,d.updated_at,d.accepted_at,NULL::timestamptz opened_at,CASE WHEN d.state='queued'THEN d.available_at END next_attempt_at,
 coalesce(d.attempt,0)attempts,coalesce(d.retry_remaining,0)retry_remaining,coalesce(d.error,'')error,coalesce(d.last_code,'')last_code,coalesce(d.last_stage,'')last_stage,coalesce(d.resolution,'')resolution,e.created_by prepared_by,d.actor_id approved_by,d.cancel_requested_at,true transport_supported,coalesce(d.revision,0)revision,ro.sent_at earlier_sent_at,e.id delivery_id,''::text type_label,''::text vendor_label,''::text source_actor,0::bigint type_id
 FROM mail_queue.envelopes e LEFT JOIN confirmation.outbox co ON co.id=e.confirmation_id LEFT JOIN rfp.delivery_outbox ro ON ro.id=e.rfp_id LEFT JOIN confirmation.deliveries d ON d.notice_id=e.id
 UNION ALL
 SELECT m.campaign_id,'legacy',m.id,m.company_id,m.contact_id,m.recipient,m.email,m.subject,'historical',m.state,m.queued_at,NULL::timestamptz,NULL::timestamptz,m.opened_at,NULL::timestamptz,m.attempts,0,'','','','',NULL::bigint,NULL::bigint,NULL::timestamptz,false,0::bigint,m.sent_at,NULL::bigint,m.type_label,m.vendor,m.source_actor,m.type_id
 FROM mail_archive.messages m JOIN mail_archive.current active ON active.snapshot_id=m.snapshot_id JOIN mail_archive.snapshots s ON s.id=active.snapshot_id AND s.state='complete';
