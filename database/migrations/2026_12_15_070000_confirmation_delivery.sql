-- SMTP acceptance is separate from preparation, final inbox delivery and a human read.
ALTER TABLE confirmation.outbox ADD UNIQUE(id,campaign_id,company_id),ADD UNIQUE(id,campaign_id);
CREATE TABLE confirmation.delivery_messages(
 notice_id bigint PRIMARY KEY REFERENCES confirmation.outbox(id),campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),payload jsonb NOT NULL,digest text NOT NULL,composition text NOT NULL,FOREIGN KEY(notice_id,campaign_id)REFERENCES confirmation.outbox(id,campaign_id),UNIQUE(notice_id,campaign_id),created_at timestamptz NOT NULL DEFAULT clock_timestamp());
CREATE TABLE confirmation.deliveries(
 notice_id bigint PRIMARY KEY REFERENCES confirmation.outbox(id),campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),company_id bigint NOT NULL REFERENCES crm.companies(id),
 state text NOT NULL CHECK(state IN('queued','checking','sending','accepted','failed','blocked','uncertain','cancelled','closed')),revision bigint NOT NULL DEFAULT 1,
 actor_id bigint NOT NULL REFERENCES users(id),auth_version bigint NOT NULL,config_signature text NOT NULL,attempt integer NOT NULL DEFAULT 0,
 lease_token text,lease_until timestamptz,intent_at timestamptz,accepted_at timestamptz,cancel_requested_at timestamptz,
 error text NOT NULL DEFAULT '',resolution text NOT NULL DEFAULT '',
 created_at timestamptz,created_by bigint REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id),
 FOREIGN KEY(notice_id,campaign_id)REFERENCES confirmation.delivery_messages(notice_id,campaign_id),FOREIGN KEY(notice_id,campaign_id,company_id)REFERENCES confirmation.outbox(id,campaign_id,company_id));
CREATE INDEX confirmation_delivery_queue ON confirmation.deliveries(notice_id)WHERE state='queued';
CREATE INDEX confirmation_delivery_lease ON confirmation.deliveries(lease_until)WHERE state IN('checking','sending');
CREATE INDEX confirmation_delivery_scope ON confirmation.deliveries(campaign_id,state,notice_id DESC);
CREATE TABLE confirmation.delivery_events(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,notice_id bigint NOT NULL REFERENCES confirmation.outbox(id),campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),attempt integer NOT NULL DEFAULT 0,
 action text NOT NULL,state text NOT NULL,actor_id bigint REFERENCES users(id),requested_by bigint REFERENCES users(id),actor_label text NOT NULL,reason text NOT NULL,evidence text NOT NULL DEFAULT '',code text NOT NULL DEFAULT '',stage text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT clock_timestamp());
CREATE INDEX confirmation_delivery_event_notice ON confirmation.delivery_events(notice_id,id DESC);
CREATE INDEX confirmation_delivery_rate ON confirmation.delivery_events(created_at)WHERE action='transport_intent';
CREATE TABLE confirmation.delivery_receipts(actor_id bigint NOT NULL REFERENCES users(id),request_key text NOT NULL,digest text NOT NULL,result jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),PRIMARY KEY(actor_id,request_key));
DO $$DECLARE t text;BEGIN FOREACH t IN ARRAY ARRAY['delivery_messages','delivery_events','delivery_receipts']LOOP
 EXECUTE format('CREATE TRIGGER confirmation_delivery_immutable BEFORE UPDATE OR DELETE ON confirmation.%I FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation()',t);
END LOOP;END$$;
CREATE FUNCTION confirmation.protect_delivery()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF TG_OP='DELETE' OR ROW(NEW.notice_id,NEW.campaign_id,NEW.company_id)IS DISTINCT FROM ROW(OLD.notice_id,OLD.campaign_id,OLD.company_id)THEN RAISE EXCEPTION 'Delivery identity and evidence cannot be deleted or reassigned';END IF;
 IF OLD.state IN('accepted','cancelled','closed')AND NEW.state<>OLD.state THEN RAISE EXCEPTION 'Terminal delivery evidence cannot be requeued';END IF;
 RETURN NEW;END$$;
CREATE TRIGGER confirmation_delivery_identity BEFORE UPDATE OR DELETE ON confirmation.deliveries FOR EACH ROW EXECUTE FUNCTION confirmation.protect_delivery();
INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove,key_columns)VALUES('confirmation.deliveries','job','none',true,false,ARRAY['notice_id']);
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON confirmation.deliveries FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON confirmation.deliveries FOR EACH ROW EXECUTE FUNCTION record_audit.capture();
-- Reset/withdraw and delivery cancellation share the campaign -> outbox -> delivery lock order.
CREATE FUNCTION confirmation.cancel_delivery()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF NEW.state='cancelled'AND OLD.state<>'cancelled'THEN
  WITH changed AS(UPDATE confirmation.deliveries SET cancel_requested_at=coalesce(cancel_requested_at,clock_timestamp()),
   state=CASE WHEN state IN('queued','checking','failed','blocked')THEN 'cancelled'ELSE state END,
   lease_token=CASE WHEN state='sending'THEN lease_token ELSE NULL END,lease_until=CASE WHEN state='sending'THEN lease_until ELSE NULL END,revision=revision+1
   WHERE notice_id=NEW.id AND cancel_requested_at IS NULL RETURNING *)
  INSERT INTO confirmation.delivery_events(notice_id,campaign_id,attempt,action,state,actor_id,actor_label,reason)
  SELECT notice_id,campaign_id,attempt,'cancellation_requested',state,nullif(nullif(current_setting('record_audit.actor_id',true),''),'0')::bigint,coalesce(nullif(current_setting('record_audit.actor_label',true),''),'Unattributed'),NEW.cancel_reason FROM changed;
 END IF;RETURN NEW;END$$;
CREATE TRIGGER confirmation_delivery_cancellation AFTER UPDATE OF state ON confirmation.outbox FOR EACH ROW EXECUTE FUNCTION confirmation.cancel_delivery();
