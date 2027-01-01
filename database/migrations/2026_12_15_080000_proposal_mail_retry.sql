-- Retry automation is explicitly approved and only consumes a bounded budget after known non-acceptance.
ALTER TABLE confirmation.deliveries ADD COLUMN available_at timestamptz NOT NULL DEFAULT clock_timestamp(),ADD COLUMN retry_remaining integer NOT NULL DEFAULT 0 CHECK(retry_remaining BETWEEN 0 AND 5),ADD COLUMN retry_limit integer NOT NULL DEFAULT 0 CHECK(retry_limit BETWEEN 0 AND 5),ADD COLUMN last_code text NOT NULL DEFAULT '',ADD COLUMN last_stage text NOT NULL DEFAULT '';
CREATE INDEX confirmation_delivery_due ON confirmation.deliveries(available_at,notice_id)WHERE state='queued';
CREATE INDEX confirmation_delivery_campaign_events ON confirmation.delivery_events(campaign_id,id DESC);
ALTER TABLE confirmation.delivery_events ADD COLUMN next_attempt_at timestamptz,ADD COLUMN retry_remaining integer CHECK(retry_remaining BETWEEN 0 AND 5);
-- Compact, proposal-filtered projections. Bodies and original files are never loaded by this view.
-- Preserve unknown older timestamps; genuine new RFP queue writes gain physical lifecycle metadata.
ALTER TABLE rfp.delivery_outbox ADD COLUMN created_at timestamptz,ADD COLUMN updated_at timestamptz,ADD COLUMN created_by bigint REFERENCES users(id),ADD COLUMN updated_by bigint REFERENCES users(id);
UPDATE record_audit.policies SET physical_metadata=true WHERE relation='rfp.delivery_outbox';
CREATE SCHEMA mail_queue;
CREATE VIEW mail_queue.proposal_messages AS
 SELECT o.campaign_id,'confirmation'::text source,o.id source_id,o.company_id,o.contact_id,o.name recipient_name,o.email recipient_email,o.subject,r.kind purpose,
 CASE WHEN d.state='queued'AND d.available_at>transaction_timestamp()THEN 'scheduled'ELSE coalesce(d.state,CASE WHEN o.state='cancelled'THEN 'cancelled'ELSE 'prepared'END)END state,
 o.created_at prepared_at,d.updated_at,d.accepted_at,NULL::timestamptz opened_at,
 CASE WHEN d.state='queued'THEN d.available_at END next_attempt_at,coalesce(d.attempt,0)attempts,coalesce(d.retry_remaining,0)retry_remaining,coalesce(d.error,'')error,coalesce(d.last_code,'')last_code,coalesce(d.last_stage,'')last_stage,
 coalesce(d.resolution,'')resolution,o.created_by prepared_by,d.actor_id approved_by,d.cancel_requested_at,
 true transport_supported,coalesce(d.revision,0)revision,NULL::timestamptz earlier_sent_at
 FROM confirmation.outbox o JOIN confirmation.requests r ON r.id=o.request_id LEFT JOIN confirmation.deliveries d ON d.notice_id=o.id
 UNION ALL
 SELECT r.campaign_id,'rfp',o.id,r.company_id,o.contact_id,o.recipient_name,o.recipient_email,o.subject,'rfp',
 CASE WHEN r.state='cancelled'THEN 'cancelled'WHEN o.state='held'THEN 'held'WHEN o.state='sent'THEN 'source_sent'ELSE o.state END,
 o.created_at,o.updated_at,NULL::timestamptz,NULL::timestamptz,NULL::timestamptz,o.attempts,0,coalesce(o.last_error,''),'','','',o.from_account_id,NULL::bigint,NULL::timestamptz,
 false,0::bigint,o.sent_at
 FROM rfp.delivery_outbox o JOIN rfp.requests r ON r.id=o.request_id;
