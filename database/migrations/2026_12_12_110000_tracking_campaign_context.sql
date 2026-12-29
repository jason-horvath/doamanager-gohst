CREATE INDEX audit_requested_by ON record_audit.events(requested_by,id DESC) WHERE requested_by IS NOT NULL;
CREATE OR REPLACE FUNCTION record_audit.campaign_context() RETURNS trigger LANGUAGE plpgsql AS $$ DECLARE campaigns bigint[]='{}';n bigint;doc jsonb;BEGIN
 IF NEW.campaign_id IS NOT NULL THEN campaigns=array_append(campaigns,NEW.campaign_id);END IF;
 n=nullif(nullif(current_setting('record_audit.campaign_id',true),''),'0')::bigint;IF n IS NOT NULL THEN campaigns=array_append(campaigns,n);END IF;
 doc=CASE WHEN NEW.after_state='{}'::jsonb THEN NEW.before_state ELSE NEW.after_state END;
 IF NEW.relation='campaign.notes' THEN
 campaigns=campaigns||ARRAY(SELECT campaign_id FROM campaign.note_links WHERE note_id=(NEW.record_key->>'id')::bigint);
 ELSIF NEW.relation IN('documents.records','documents.files') THEN
 n=CASE WHEN NEW.relation='documents.records' THEN (NEW.record_key->>'id')::bigint ELSE (doc->>'document_id')::bigint END;
 campaigns=campaigns||ARRAY(SELECT owner_id FROM documents.links WHERE document_id=n AND owner_type=2);
 ELSIF NEW.relation='grid.jobs' THEN
 campaigns=campaigns||ARRAY(SELECT campaign_id FROM grid.runs WHERE id=(doc->>'run_id')::bigint);
 ELSIF NEW.relation IN('rfp.request_recipients','rfp.draft_lines','rfp.delivery_outbox','rfp.submissions') THEN
 campaigns=campaigns||ARRAY(SELECT campaign_id FROM rfp.requests WHERE id=(doc->>'request_id')::bigint);
 ELSIF NEW.relation IN('rfp.submission_lines','rfp.submission_legacy_lines') THEN
 campaigns=campaigns||ARRAY(SELECT r.campaign_id FROM rfp.submissions s JOIN rfp.requests r ON r.id=s.request_id WHERE s.id=(doc->>'submission_id')::bigint);
 ELSIF NEW.relation='contracts.delivery_outbox' THEN
 campaigns=campaigns||ARRAY(SELECT campaign_id FROM contracts.events WHERE id=(doc->>'event_id')::bigint);
 ELSIF NEW.relation='production.updates' THEN
 campaigns=campaigns||ARRAY(SELECT campaign_id FROM production.orders WHERE id=(doc->>'order_id')::bigint);
 END IF;
 INSERT INTO record_audit.event_campaigns SELECT NEW.id,c FROM unnest(campaigns) c WHERE c IS NOT NULL ON CONFLICT DO NOTHING;
 -- A newly created note/document obtains its campaign link later in the same transaction.
 IF NEW.relation='campaign.note_links' THEN
 INSERT INTO record_audit.event_campaigns SELECT id,(doc->>'campaign_id')::bigint FROM record_audit.events WHERE relation='campaign.notes' AND record_key=jsonb_build_object('id',(doc->>'note_id')::bigint) ON CONFLICT DO NOTHING;
 ELSIF NEW.relation='documents.links' AND doc->>'owner_type'='2' THEN
 INSERT INTO record_audit.event_campaigns SELECT id,(doc->>'owner_id')::bigint FROM record_audit.events WHERE (relation='documents.records' AND record_key=jsonb_build_object('id',(doc->>'document_id')::bigint) OR relation='documents.files' AND coalesce(after_state->>'document_id',before_state->>'document_id')=doc->>'document_id') ON CONFLICT DO NOTHING;
 END IF;
 RETURN NEW;END $$;
