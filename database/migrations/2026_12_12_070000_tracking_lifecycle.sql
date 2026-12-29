CREATE OR REPLACE FUNCTION record_audit.capture() RETURNS trigger LANGUAGE plpgsql AS $$ DECLARE p record_audit.policies;oldraw jsonb='{}';newraw jsonb='{}';doc jsonb;key jsonb;actor bigint;initiator bigint;kind text;label text;fields text[];eid bigint;act text;was_deleted boolean;now_deleted boolean;imported boolean;BEGIN
 SELECT * INTO p FROM record_audit.policies WHERE relation=TG_TABLE_SCHEMA||'.'||TG_TABLE_NAME;
 IF TG_OP<>'INSERT' THEN oldraw=to_jsonb(OLD);END IF;IF TG_OP<>'DELETE' THEN newraw=to_jsonb(NEW);END IF;doc=CASE WHEN TG_OP='DELETE' THEN oldraw ELSE newraw END;key=record_audit.key(doc,p.key_columns);
 SELECT coalesce(array_agg(k ORDER BY k),'{}') INTO fields FROM (SELECT coalesce(n.key,o.key) k FROM jsonb_each(record_audit.content(oldraw)) o FULL JOIN jsonb_each(record_audit.content(newraw)) n ON n.key=o.key WHERE o.value IS DISTINCT FROM n.value) changes;
 IF TG_OP='UPDATE' AND cardinality(fields)=0 THEN RETURN NEW;END IF;
 actor=nullif(nullif(current_setting('record_audit.actor_id',true),''),'0')::bigint;initiator=nullif(nullif(current_setting('record_audit.requested_by',true),''),'0')::bigint;kind=coalesce(nullif(current_setting('record_audit.actor_kind',true),''),'unattributed');label=coalesce(nullif(current_setting('record_audit.actor_label',true),''),'Unattributed database operation');
 IF p.relation='public.users' AND TG_OP='INSERT' AND kind='self_service' THEN actor=(doc->>'id')::bigint;label=trim(concat_ws(' ',doc->>'firstname',doc->>'lastname'));END IF;
 IF kind='system' AND initiator IS NULL AND p.kind='job' THEN initiator=nullif(doc->>'actor_id','0')::bigint;END IF;
 imported=TG_OP='INSERT' AND (kind='import' OR actor IS NULL AND kind NOT IN('user','system','self_service') AND (doc->>'legacy_id' IS NOT NULL OR doc->>'source_snapshot_id' IS NOT NULL OR doc->>'source_snapshot' IS NOT NULL));
 IF imported THEN RETURN NEW;END IF;
 was_deleted=record_audit.deleted(oldraw,p.soft_mode);now_deleted=TG_OP='DELETE' OR record_audit.deleted(newraw,p.soft_mode);
 act=CASE WHEN TG_OP='DELETE' THEN 'unlink' WHEN TG_OP='INSERT' THEN 'create' WHEN NOT was_deleted AND now_deleted THEN 'soft_delete' WHEN was_deleted AND NOT now_deleted THEN 'restore' WHEN oldraw->>'archived'='false' AND newraw->>'archived'='true' THEN 'archive' WHEN oldraw->>'archived'='true' AND newraw->>'archived'='false' THEN 'unarchive' ELSE 'update' END;
 IF NOT imported THEN INSERT INTO record_audit.events(relation,record_key,action,actor_id,actor_kind,actor_label,requested_by,request_id,operation,campaign_id,changed_fields,before_state,after_state) VALUES(p.relation,key,act,actor,kind,label,initiator,coalesce(current_setting('record_audit.request_id',true),''),coalesce(current_setting('record_audit.operation',true),''),CASE WHEN p.relation='campaign.briefs' THEN (doc->>'campaign_id')::bigint ELSE nullif(doc->>'campaign_id','')::bigint END,fields,record_audit.scrub(record_audit.content(oldraw)),record_audit.scrub(record_audit.content(newraw))) RETURNING id INTO eid;END IF;
 INSERT INTO record_audit.records(relation,record_key,created_at,created_by,updated_at,updated_by,deleted_at,deleted_by,is_deleted,baseline,last_event_id) VALUES(p.relation,key,coalesce((doc->>'created_at')::timestamptz,CASE WHEN TG_OP='INSERT' THEN clock_timestamp() END),coalesce((doc->>'created_by')::bigint,CASE WHEN TG_OP='INSERT' THEN actor END),CASE WHEN TG_OP='INSERT' THEN (doc->>'updated_at')::timestamptz ELSE clock_timestamp() END,CASE WHEN TG_OP='INSERT' THEN (doc->>'updated_by')::bigint ELSE actor END,CASE WHEN now_deleted THEN (coalesce(doc->>'deleted_at',CASE WHEN TG_OP='DELETE' OR TG_OP='INSERT' OR NOT was_deleted THEN clock_timestamp()::text END))::timestamptz END,CASE WHEN now_deleted THEN coalesce((doc->>'deleted_by')::bigint,CASE WHEN TG_OP='DELETE' OR TG_OP='INSERT' OR NOT was_deleted THEN actor END) END,now_deleted,TG_OP<>'INSERT',eid)
 ON CONFLICT(relation,record_key) DO UPDATE SET updated_at=CASE WHEN imported THEN record_audit.records.updated_at ELSE clock_timestamp() END,updated_by=CASE WHEN imported THEN record_audit.records.updated_by ELSE actor END,is_deleted=excluded.is_deleted,deleted_at=CASE WHEN NOT excluded.is_deleted THEN NULL WHEN NOT record_audit.records.is_deleted THEN coalesce(excluded.deleted_at,clock_timestamp()) ELSE record_audit.records.deleted_at END,deleted_by=CASE WHEN NOT excluded.is_deleted THEN NULL WHEN NOT record_audit.records.is_deleted THEN actor ELSE record_audit.records.deleted_by END,last_event_id=coalesce(eid,record_audit.records.last_event_id);
 RETURN CASE WHEN TG_OP='DELETE' THEN OLD ELSE NEW END;END $$;

-- Preserve campaign context independently of later record ownership/link changes.
CREATE TABLE record_audit.event_campaigns(event_id bigint NOT NULL REFERENCES record_audit.events(id),campaign_id bigint NOT NULL,PRIMARY KEY(event_id,campaign_id));
CREATE INDEX audit_campaign_context ON record_audit.event_campaigns(campaign_id,event_id DESC);
CREATE INDEX audit_events_request ON record_audit.events(request_id,id DESC) WHERE request_id<>'';
CREATE INDEX audit_actions_request ON record_audit.actions(request_id,id DESC) WHERE request_id<>'';
CREATE INDEX audit_events_time ON record_audit.events(occurred_at,id);
CREATE INDEX audit_actions_time ON record_audit.actions(occurred_at,id);
CREATE TRIGGER audit_context_immutable BEFORE UPDATE OR DELETE ON record_audit.event_campaigns FOR EACH ROW EXECUTE FUNCTION record_audit.immutable();
CREATE FUNCTION record_audit.campaign_context() RETURNS trigger LANGUAGE plpgsql AS $$ DECLARE campaigns bigint[]='{}';n bigint;doc jsonb;BEGIN
 IF NEW.campaign_id IS NOT NULL THEN campaigns=array_append(campaigns,NEW.campaign_id);END IF;
 n=nullif(nullif(current_setting('record_audit.campaign_id',true),''),'0')::bigint;IF n IS NOT NULL THEN campaigns=array_append(campaigns,n);END IF;
 doc=CASE WHEN NEW.after_state='{}'::jsonb THEN NEW.before_state ELSE NEW.after_state END;
 IF NEW.relation='campaign.notes' THEN
 campaigns=campaigns||ARRAY(SELECT campaign_id FROM campaign.note_links WHERE note_id=(NEW.record_key->>'id')::bigint);
 ELSIF NEW.relation IN('documents.records','documents.files') THEN
 n=CASE WHEN NEW.relation='documents.records' THEN (NEW.record_key->>'id')::bigint ELSE (doc->>'document_id')::bigint END;
 campaigns=campaigns||ARRAY(SELECT owner_id FROM documents.links WHERE document_id=n AND owner_type=2);
 ELSIF NEW.relation='production.updates' THEN
 campaigns=campaigns||ARRAY(SELECT campaign_id FROM production.orders WHERE id=(doc->>'order_id')::bigint);
 END IF;
 INSERT INTO record_audit.event_campaigns SELECT NEW.id,c FROM unnest(campaigns) c WHERE c IS NOT NULL ON CONFLICT DO NOTHING;
 -- A newly created note/document obtains its campaign link later in the same transaction.
 IF NEW.relation='campaign.note_links' THEN
 INSERT INTO record_audit.event_campaigns SELECT id,(doc->>'campaign_id')::bigint FROM record_audit.events WHERE relation='campaign.notes' AND record_key=jsonb_build_object('id',(doc->>'note_id')::bigint) ON CONFLICT DO NOTHING;
 ELSIF NEW.relation='documents.links' AND doc->>'owner_type'='2' THEN
 INSERT INTO record_audit.event_campaigns SELECT id,(doc->>'owner_id')::bigint FROM record_audit.events WHERE relation='documents.records' AND record_key=jsonb_build_object('id',(doc->>'document_id')::bigint) ON CONFLICT DO NOTHING;
 END IF;
 RETURN NEW;END $$;
CREATE TRIGGER audit_campaign_context AFTER INSERT ON record_audit.events FOR EACH ROW EXECUTE FUNCTION record_audit.campaign_context();
INSERT INTO record_audit.event_campaigns SELECT id,campaign_id FROM record_audit.events WHERE campaign_id IS NOT NULL ON CONFLICT DO NOTHING;
