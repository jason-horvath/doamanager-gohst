-- Explicit staff summaries reuse shared transport and immutable original message identity.
ALTER TABLE mail_queue.envelopes ALTER COLUMN contact_id DROP NOT NULL;
ALTER TABLE mail_queue.envelopes ADD COLUMN parent_notice_id bigint;
ALTER TABLE mail_queue.envelopes ADD COLUMN staff_user_id bigint REFERENCES users(id);
ALTER TABLE mail_queue.envelopes ADD FOREIGN KEY(parent_notice_id,campaign_id,company_id) REFERENCES mail_queue.envelopes(id,campaign_id,company_id);
DO $$DECLARE r record;BEGIN FOR r IN SELECT conname FROM pg_constraint WHERE conrelid='mail_queue.envelopes'::regclass AND contype='c' AND (pg_get_constraintdef(oid) LIKE '%origin%' OR pg_get_constraintdef(oid) LIKE '%kind%') LOOP EXECUTE format('ALTER TABLE mail_queue.envelopes DROP CONSTRAINT %I',r.conname);END LOOP;END$$;
ALTER TABLE mail_queue.envelopes ADD CONSTRAINT mail_envelope_purpose CHECK(
 (origin='confirmation'AND confirmation_id IS NOT NULL AND confirmation_id=source_id AND rfp_id IS NULL AND kind IN('hold','reconfirm')AND contact_id IS NOT NULL AND parent_notice_id IS NULL AND staff_user_id IS NULL)
 OR(origin='rfp'AND rfp_id IS NOT NULL AND rfp_id=source_id AND confirmation_id IS NULL AND kind='rfp'AND contact_id IS NOT NULL AND parent_notice_id IS NULL AND staff_user_id IS NULL)
 OR(origin='staff'AND parent_notice_id IS NOT NULL AND source_id=id AND staff_user_id IS NOT NULL AND request_revision>0 AND confirmation_id IS NULL AND rfp_id IS NULL AND kind='staff_copy'AND contact_id IS NULL AND request_id=parent_notice_id AND response_due IS NOT NULL));
CREATE UNIQUE INDEX mail_coordination_recipient ON mail_queue.envelopes(parent_notice_id,staff_user_id,request_revision,lower(email)) WHERE origin='staff';
CREATE INDEX mail_coordination_history ON mail_queue.envelopes(parent_notice_id,id DESC) WHERE origin='staff';
CREATE FUNCTION mail_queue.validate_coordination()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF NEW.origin='staff'AND NOT EXISTS(SELECT 1 FROM mail_queue.envelopes p JOIN confirmation.delivery_messages m ON m.notice_id=p.id WHERE p.id=NEW.parent_notice_id AND p.origin IN('confirmation','rfp') AND m.digest=NEW.payload->>'parent_digest' AND (NEW.payload->>'parent_id')::bigint=p.id)THEN RAISE EXCEPTION 'Staff coordination requires a retained original vendor email';END IF;RETURN NEW;END$$;
CREATE TRIGGER mail_coordination_parent BEFORE INSERT ON mail_queue.envelopes FOR EACH ROW EXECUTE FUNCTION mail_queue.validate_coordination();
CREATE TABLE mail_queue.coordination_receipts(actor_id bigint NOT NULL REFERENCES users(id),request_key text NOT NULL,digest text NOT NULL,result jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),created_by bigint REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id),PRIMARY KEY(actor_id,request_key));
CREATE TRIGGER immutable_coordination_receipt BEFORE UPDATE OR DELETE ON mail_queue.coordination_receipts FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove,key_columns)VALUES('mail_queue.coordination_receipts','evidence','none',true,false,ARRAY['actor_id','request_key']);
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON mail_queue.coordination_receipts FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON mail_queue.coordination_receipts FOR EACH ROW EXECUTE FUNCTION record_audit.capture();

-- Preserve all historical/native columns while exposing creation dates for staff notices.
CREATE OR REPLACE VIEW mail_queue.proposal_message_sources AS
 SELECT e.campaign_id,e.origin source,e.source_id,e.company_id,e.contact_id,e.name recipient_name,e.email recipient_email,e.subject,e.kind purpose,
 CASE WHEN e.origin='rfp'AND d.state IS NULL AND ro.state='sent'THEN 'source_sent'WHEN d.state='queued'AND d.available_at>transaction_timestamp()THEN 'scheduled'ELSE coalesce(d.state,e.state)END state,
 CASE WHEN e.origin='staff'THEN e.created_at WHEN e.origin='rfp'THEN ro.created_at ELSE co.created_at END prepared_at,d.updated_at,d.accepted_at,NULL::timestamptz opened_at,CASE WHEN d.state='queued'THEN d.available_at END next_attempt_at,
 coalesce(d.attempt,0)attempts,coalesce(d.retry_remaining,0)retry_remaining,coalesce(d.error,'')error,coalesce(d.last_code,'')last_code,coalesce(d.last_stage,'')last_stage,coalesce(d.resolution,'')resolution,e.created_by prepared_by,d.actor_id approved_by,d.cancel_requested_at,true transport_supported,coalesce(d.revision,0)revision,ro.sent_at earlier_sent_at,e.id delivery_id,''::text type_label,''::text vendor_label,''::text source_actor,0::bigint type_id
 FROM mail_queue.envelopes e LEFT JOIN confirmation.outbox co ON co.id=e.confirmation_id LEFT JOIN rfp.delivery_outbox ro ON ro.id=e.rfp_id LEFT JOIN confirmation.deliveries d ON d.notice_id=e.id
 UNION ALL
 SELECT m.campaign_id,'legacy',m.id,m.company_id,m.contact_id,m.recipient,m.email,m.subject,'historical',m.state,m.queued_at,NULL::timestamptz,NULL::timestamptz,m.opened_at,NULL::timestamptz,m.attempts,0,'','','','',NULL::bigint,NULL::bigint,NULL::timestamptz,false,0::bigint,m.sent_at,NULL::bigint,m.type_label,m.vendor,m.source_actor,m.type_id
 FROM mail_archive.messages m JOIN mail_archive.current active ON active.snapshot_id=m.snapshot_id JOIN mail_archive.snapshots s ON s.id=active.snapshot_id AND s.state='complete';
