-- Scope is enforced in storage as well as in the shared HTML/API service.
ALTER TABLE confirmation.requests ADD UNIQUE(id,campaign_id,company_id,kind),ADD UNIQUE(id,campaign_id,company_id);
ALTER TABLE confirmation.items ADD UNIQUE(request_id,target_id,generation);
ALTER TABLE confirmation.targets ADD FOREIGN KEY(request_id,campaign_id,company_id,kind)REFERENCES confirmation.requests(id,campaign_id,company_id,kind),ADD FOREIGN KEY(request_id,target_id,generation)REFERENCES confirmation.items(request_id,target_id,generation);
ALTER TABLE confirmation.responses ADD FOREIGN KEY(request_id,target_id,generation)REFERENCES confirmation.items(request_id,target_id,generation);
ALTER TABLE confirmation.outbox ADD COLUMN campaign_id bigint,ADD COLUMN company_id bigint;
UPDATE confirmation.outbox o SET campaign_id=r.campaign_id,company_id=r.company_id FROM confirmation.requests r WHERE r.id=o.request_id;
ALTER TABLE confirmation.outbox ALTER COLUMN campaign_id SET NOT NULL,ALTER COLUMN company_id SET NOT NULL,ADD FOREIGN KEY(request_id,campaign_id,company_id)REFERENCES confirmation.requests(id,campaign_id,company_id);
CREATE INDEX confirmation_outbox_campaign ON confirmation.outbox(campaign_id,company_id,id DESC);
CREATE FUNCTION confirmation.protect_target()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'Withdraw a confirmation; prior state cannot be deleted';END IF;
 IF ROW(NEW.campaign_id,NEW.kind,NEW.target_id,NEW.company_id,NEW.unit_id)IS DISTINCT FROM ROW(OLD.campaign_id,OLD.kind,OLD.target_id,OLD.company_id,OLD.unit_id)THEN RAISE EXCEPTION 'Confirmation target identity and ownership are immutable';END IF;
 IF NEW.request_id<>OLD.request_id THEN
  IF NEW.generation<>OLD.generation+1 OR NEW.state<>'pending'OR NEW.response<>'{}'::jsonb OR NEW.answered_by IS NOT NULL OR NEW.answered_contact IS NOT NULL OR NEW.answered_at IS NOT NULL THEN RAISE EXCEPTION 'A new confirmation round must start pending with the next generation';END IF;
 ELSIF NEW.generation<>OLD.generation THEN RAISE EXCEPTION 'Generation changes require a new immutable request';END IF;
 RETURN NEW;
END$$;
CREATE TRIGGER confirmation_identity BEFORE UPDATE OR DELETE ON confirmation.targets FOR EACH ROW EXECUTE FUNCTION confirmation.protect_target();
CREATE FUNCTION confirmation.protect_notification()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF TG_OP='DELETE'THEN RAISE EXCEPTION 'Notification evidence cannot be deleted';END IF;
 IF ROW(NEW.id,NEW.request_id,NEW.campaign_id,NEW.company_id,NEW.contact_id,NEW.email,NEW.name,NEW.subject,NEW.payload)IS DISTINCT FROM ROW(OLD.id,OLD.request_id,OLD.campaign_id,OLD.company_id,OLD.contact_id,OLD.email,OLD.name,OLD.subject,OLD.payload)OR OLD.state='cancelled'AND NEW.state<>'cancelled'THEN RAISE EXCEPTION 'Prepare a new reviewed notification; captured recipients and content are immutable';END IF;
 RETURN NEW;
END$$;
CREATE TRIGGER confirmation_notification_evidence BEFORE UPDATE OR DELETE ON confirmation.outbox FOR EACH ROW EXECUTE FUNCTION confirmation.protect_notification();
