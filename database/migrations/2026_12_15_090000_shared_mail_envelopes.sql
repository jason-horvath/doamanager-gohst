-- Shared application envelope; existing delivery IDs/MIME/attempts remain unchanged.
CREATE SEQUENCE mail_queue.notice_id START 1000000000000;
CREATE TABLE mail_queue.envelopes(
 id bigint PRIMARY KEY DEFAULT nextval('mail_queue.notice_id'),origin text NOT NULL CHECK(origin IN('confirmation','rfp')),source_id bigint NOT NULL,
 confirmation_id bigint UNIQUE REFERENCES confirmation.outbox(id),rfp_id bigint UNIQUE REFERENCES rfp.delivery_outbox(id),
 campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),company_id bigint NOT NULL REFERENCES crm.companies(id),contact_id bigint NOT NULL REFERENCES crm.contacts(id),
 request_id bigint NOT NULL,request_revision bigint NOT NULL DEFAULT 1,kind text NOT NULL CHECK(kind IN('hold','reconfirm','rfp')),
 name text NOT NULL,email text NOT NULL,subject text NOT NULL,payload jsonb NOT NULL,response_due timestamp,
 state text NOT NULL CHECK(state IN('prepared','cancelled')),cancel_reason text NOT NULL DEFAULT '',revision bigint NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),created_by bigint REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id),
 CHECK((origin='confirmation'AND confirmation_id IS NOT NULL AND confirmation_id=source_id AND rfp_id IS NULL AND kind IN('hold','reconfirm'))OR(origin='rfp'AND rfp_id IS NOT NULL AND rfp_id=source_id AND confirmation_id IS NULL AND kind='rfp')),
 UNIQUE(origin,source_id),UNIQUE(id,campaign_id),UNIQUE(id,campaign_id,company_id));
CREATE INDEX mail_envelope_campaign ON mail_queue.envelopes(campaign_id,company_id,id DESC);
CREATE INDEX mail_envelope_request ON mail_queue.envelopes(origin,request_id,request_revision)WHERE state='prepared';
CREATE FUNCTION mail_queue.source_time(v text)RETURNS timestamp LANGUAGE plpgsql IMMUTABLE AS $$BEGIN IF v IS NULL OR v LIKE '0000%'THEN RETURN NULL;END IF;RETURN nullif(v,'')::timestamp;EXCEPTION WHEN OTHERS THEN RETURN NULL;END$$;
INSERT INTO mail_queue.envelopes(id,origin,source_id,confirmation_id,campaign_id,company_id,contact_id,request_id,kind,name,email,subject,payload,response_due,state,cancel_reason,revision,created_at,created_by)
 SELECT o.id,'confirmation',o.id,o.id,o.campaign_id,o.company_id,o.contact_id,o.request_id,r.kind,o.name,o.email,o.subject,o.payload,r.response_due,o.state,o.cancel_reason,o.revision,coalesce(o.created_at,clock_timestamp()),o.created_by FROM confirmation.outbox o JOIN confirmation.requests r ON r.id=o.request_id;
INSERT INTO mail_queue.envelopes(origin,source_id,rfp_id,campaign_id,company_id,contact_id,request_id,request_revision,kind,name,email,subject,payload,response_due,state,cancel_reason,created_at,created_by)
 SELECT 'rfp',o.id,o.id,r.campaign_id,r.company_id,o.contact_id,o.request_id,o.request_revision,'rfp',o.recipient_name,o.recipient_email,o.subject,jsonb_build_object('portal_path',o.portal_path,'message',o.message,'brief',o.payload),mail_queue.source_time(o.payload->>'due'),CASE WHEN o.state='held'AND r.state IN('open','working')AND r.revision=o.request_revision THEN 'prepared'ELSE 'cancelled'END,'Earlier RFP state requires current publication review',coalesce(o.created_at,clock_timestamp()),o.from_account_id FROM rfp.delivery_outbox o JOIN rfp.requests r ON r.id=o.request_id;
-- Point transport evidence at real shared envelopes, never fabricated confirmation requests.
DO $$DECLARE x record;BEGIN FOR x IN SELECT conrelid::regclass rel,conname FROM pg_constraint WHERE contype='f'AND confrelid='confirmation.outbox'::regclass AND conrelid IN('confirmation.deliveries'::regclass,'confirmation.delivery_messages'::regclass,'confirmation.delivery_events'::regclass)LOOP EXECUTE format('ALTER TABLE %s DROP CONSTRAINT %I',x.rel,x.conname);END LOOP;END$$;
ALTER TABLE confirmation.deliveries ADD FOREIGN KEY(notice_id,campaign_id,company_id)REFERENCES mail_queue.envelopes(id,campaign_id,company_id);
ALTER TABLE confirmation.delivery_messages ADD FOREIGN KEY(notice_id,campaign_id)REFERENCES mail_queue.envelopes(id,campaign_id);
ALTER TABLE confirmation.delivery_events ADD FOREIGN KEY(notice_id,campaign_id)REFERENCES mail_queue.envelopes(id,campaign_id);
CREATE FUNCTION mail_queue.capture_confirmation()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF TG_OP='INSERT'THEN INSERT INTO mail_queue.envelopes(id,origin,source_id,confirmation_id,campaign_id,company_id,contact_id,request_id,kind,name,email,subject,payload,response_due,state,cancel_reason,revision,created_at,created_by)SELECT NEW.id,'confirmation',NEW.id,NEW.id,NEW.campaign_id,NEW.company_id,NEW.contact_id,NEW.request_id,r.kind,NEW.name,NEW.email,NEW.subject,NEW.payload,r.response_due,NEW.state,NEW.cancel_reason,NEW.revision,coalesce(NEW.created_at,clock_timestamp()),NEW.created_by FROM confirmation.requests r WHERE r.id=NEW.request_id;
 ELSIF NEW.state='cancelled'AND OLD.state<>'cancelled'THEN UPDATE mail_queue.envelopes SET state='cancelled',cancel_reason=NEW.cancel_reason,revision=revision+1 WHERE confirmation_id=NEW.id AND state='prepared';END IF;RETURN NEW;END$$;
CREATE TRIGGER mail_capture AFTER INSERT OR UPDATE OF state ON confirmation.outbox FOR EACH ROW EXECUTE FUNCTION mail_queue.capture_confirmation();
CREATE FUNCTION mail_queue.capture_rfp()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 INSERT INTO mail_queue.envelopes(origin,source_id,rfp_id,campaign_id,company_id,contact_id,request_id,request_revision,kind,name,email,subject,payload,response_due,state,created_at,created_by)SELECT 'rfp',NEW.id,NEW.id,r.campaign_id,r.company_id,NEW.contact_id,NEW.request_id,NEW.request_revision,'rfp',NEW.recipient_name,NEW.recipient_email,NEW.subject,jsonb_build_object('portal_path',NEW.portal_path,'message',NEW.message,'brief',NEW.payload),mail_queue.source_time(NEW.payload->>'due'),CASE WHEN NEW.state='held'AND r.state IN('open','working')AND r.revision=NEW.request_revision THEN 'prepared'ELSE 'cancelled'END,coalesce(NEW.created_at,clock_timestamp()),NEW.from_account_id FROM rfp.requests r WHERE r.id=NEW.request_id;RETURN NEW;END$$;
CREATE TRIGGER mail_capture AFTER INSERT ON rfp.delivery_outbox FOR EACH ROW EXECUTE FUNCTION mail_queue.capture_rfp();
CREATE FUNCTION mail_queue.obsolete_rfp()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF NEW.state NOT IN('open','working')OR NEW.revision<>OLD.revision THEN UPDATE mail_queue.envelopes SET state='cancelled',cancel_reason='RFP request changed, was answered or cancelled. Review a fresh publication.',revision=revision+1 WHERE origin='rfp'AND request_id=NEW.id AND state='prepared';END IF;RETURN NEW;END$$;
CREATE TRIGGER mail_obsolete AFTER UPDATE OF state,revision ON rfp.requests FOR EACH ROW EXECUTE FUNCTION mail_queue.obsolete_rfp();
CREATE FUNCTION mail_queue.protect_envelope()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF TG_OP='DELETE'OR(to_jsonb(NEW)-ARRAY['state','cancel_reason','revision','updated_at','updated_by'])IS DISTINCT FROM(to_jsonb(OLD)-ARRAY['state','cancel_reason','revision','updated_at','updated_by'])OR OLD.state='cancelled'AND NEW.state<>OLD.state THEN RAISE EXCEPTION 'Captured email identity, payload and cancellation history are immutable';END IF;RETURN NEW;END$$;
CREATE TRIGGER mail_identity BEFORE UPDATE OR DELETE ON mail_queue.envelopes FOR EACH ROW EXECUTE FUNCTION mail_queue.protect_envelope();
DROP TRIGGER confirmation_delivery_cancellation ON confirmation.outbox;
CREATE TRIGGER mail_cancellation AFTER UPDATE OF state ON mail_queue.envelopes FOR EACH ROW EXECUTE FUNCTION confirmation.cancel_delivery();
INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove,key_columns)VALUES('mail_queue.envelopes','evidence','none',true,false,ARRAY['id']);
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON mail_queue.envelopes FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON mail_queue.envelopes FOR EACH ROW EXECUTE FUNCTION record_audit.capture();
