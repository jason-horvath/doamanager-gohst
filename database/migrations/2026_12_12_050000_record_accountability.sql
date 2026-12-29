CREATE SCHEMA record_audit;
CREATE TABLE record_audit.policies(relation text PRIMARY KEY,kind text NOT NULL,soft_mode text NOT NULL,physical_metadata boolean NOT NULL,allow_remove boolean NOT NULL,key_columns text[] NOT NULL DEFAULT '{}');
CREATE TABLE record_audit.records(relation text NOT NULL REFERENCES record_audit.policies(relation),record_key jsonb NOT NULL,created_at timestamptz,created_by bigint,updated_at timestamptz,updated_by bigint,deleted_at timestamptz,deleted_by bigint,is_deleted boolean NOT NULL DEFAULT false,baseline boolean NOT NULL,first_observed_at timestamptz NOT NULL DEFAULT clock_timestamp(),last_event_id bigint,PRIMARY KEY(relation,record_key));
CREATE TABLE record_audit.events(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,relation text NOT NULL,record_key jsonb NOT NULL,action text NOT NULL,actor_id bigint,actor_kind text NOT NULL,actor_label text NOT NULL,requested_by bigint,request_id text NOT NULL,operation text NOT NULL,campaign_id bigint,changed_fields text[] NOT NULL,before_state jsonb NOT NULL,after_state jsonb NOT NULL,occurred_at timestamptz NOT NULL DEFAULT clock_timestamp(),database_role text NOT NULL DEFAULT session_user);
CREATE INDEX record_audit_record ON record_audit.events(relation,record_key,id DESC);
CREATE INDEX record_audit_actor ON record_audit.events(actor_id,id DESC);
CREATE INDEX record_audit_campaign ON record_audit.events(campaign_id,id DESC);
CREATE TABLE record_audit.actions(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,actor_id bigint,actor_kind text NOT NULL,actor_label text NOT NULL,request_id text NOT NULL,action text NOT NULL,method text NOT NULL,route text NOT NULL,resource_type text NOT NULL DEFAULT '',resource_id text NOT NULL DEFAULT '',campaign_id bigint,status integer NOT NULL,occurred_at timestamptz NOT NULL DEFAULT clock_timestamp());
CREATE INDEX record_audit_actions_actor ON record_audit.actions(actor_id,id DESC);
CREATE INDEX record_audit_actions_campaign ON record_audit.actions(campaign_id,id DESC);
CREATE FUNCTION record_audit.immutable() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'Record accountability evidence is append-only';END $$;
CREATE TRIGGER record_audit_event_immutable BEFORE UPDATE OR DELETE ON record_audit.events FOR EACH ROW EXECUTE FUNCTION record_audit.immutable();
CREATE TRIGGER record_audit_action_immutable BEFORE UPDATE OR DELETE ON record_audit.actions FOR EACH ROW EXECUTE FUNCTION record_audit.immutable();
CREATE FUNCTION record_audit.scrub(doc jsonb) RETURNS jsonb LANGUAGE plpgsql IMMUTABLE AS $$ DECLARE result jsonb; k text;v jsonb; BEGIN
 IF jsonb_typeof(doc)='object' THEN result='{}';FOR k,v IN SELECT * FROM jsonb_each(doc) LOOP IF k ~* '(password|secret|token|credential|cookie|authorization|session|private_?key|access_?key|^auth_version$)' OR k IN('storage_key','source_key','destination_key','input_key','output_key','source_data','source_content','source_book','destination_book','snapshot','payload','manifest','original_source_bytes','original_source_encodings','document','filename') THEN result=result||jsonb_build_object(k,'[redacted]');ELSE result=result||jsonb_build_object(k,record_audit.scrub(v));END IF;END LOOP;RETURN result;
 ELSIF jsonb_typeof(doc)='array' THEN SELECT coalesce(jsonb_agg(record_audit.scrub(value)),'[]') INTO result FROM jsonb_array_elements(doc);RETURN result;END IF;RETURN doc;END $$;
CREATE FUNCTION record_audit.content(doc jsonb) RETURNS jsonb LANGUAGE sql IMMUTABLE AS $$ SELECT doc-ARRAY['created_at','updated_at','created_by','updated_by','deleted_at','deleted_by','revision','lease_until','lease_token','attempts','progress','processed','current','completed','available_at'] $$;
CREATE FUNCTION record_audit.deleted(doc jsonb,mode text) RETURNS boolean LANGUAGE sql IMMUTABLE AS $$ SELECT CASE WHEN mode='is_deleted' THEN coalesce((doc->>'is_deleted')::boolean,false) WHEN mode='data_row_status' THEN coalesce(doc->'data' ? 'rowStatus' AND doc->'data'->>'rowStatus' IS NOT NULL AND doc->'data'->>'rowStatus'<>'1',false) ELSE false END $$;
CREATE FUNCTION record_audit.key(doc jsonb,columns text[]) RETURNS jsonb LANGUAGE sql IMMUTABLE AS $$ SELECT coalesce(jsonb_object_agg(k,doc->k),'{}') FROM unnest(columns) k $$;
CREATE FUNCTION record_audit.stamp() RETURNS trigger LANGUAGE plpgsql AS $$ DECLARE p record_audit.policies; olddoc jsonb='{}';newdoc jsonb;patch jsonb='{}';actor bigint;imported boolean;BEGIN
 SELECT * INTO p FROM record_audit.policies WHERE relation=TG_TABLE_SCHEMA||'.'||TG_TABLE_NAME;
 IF TG_OP='DELETE' THEN IF NOT p.allow_remove THEN RAISE EXCEPTION 'Use a permission-checked soft deletion; records and evidence cannot be physically deleted';END IF;RETURN OLD;END IF;
 newdoc=to_jsonb(NEW);IF TG_OP='UPDATE' THEN olddoc=to_jsonb(OLD);END IF;
 IF NOT p.physical_metadata THEN RETURN NEW;END IF;
 actor=nullif(nullif(current_setting('record_audit.actor_id',true),''),'0')::bigint;
 IF TG_TABLE_SCHEMA='public' AND TG_TABLE_NAME='users' AND TG_OP='INSERT' AND current_setting('record_audit.actor_kind',true)='self_service' THEN actor=(newdoc->>'id')::bigint;END IF;
 imported=TG_OP='INSERT' AND (current_setting('record_audit.actor_kind',true)='import' OR actor IS NULL AND coalesce(current_setting('record_audit.actor_kind',true),'unattributed') NOT IN('user','system','self_service') AND (newdoc->>'legacy_id' IS NOT NULL OR newdoc->>'source_snapshot_id' IS NOT NULL OR newdoc->>'source_snapshot' IS NOT NULL));
 IF TG_OP='INSERT' AND NOT imported THEN patch=jsonb_build_object('created_at',coalesce(newdoc->>'created_at',clock_timestamp()::text),'created_by',coalesce((newdoc->>'created_by')::bigint,actor));END IF;
 IF TG_OP='UPDATE' AND current_setting('record_audit.actor_kind',true) IS DISTINCT FROM 'import' AND record_audit.content(olddoc) IS DISTINCT FROM record_audit.content(newdoc) THEN patch=patch||jsonb_build_object('updated_at',clock_timestamp(),'updated_by',actor);END IF;
 IF p.soft_mode<>'none' THEN
 IF record_audit.deleted(newdoc,p.soft_mode) AND (TG_OP='INSERT' AND NOT imported OR TG_OP='UPDATE' AND NOT record_audit.deleted(olddoc,p.soft_mode)) THEN patch=patch||jsonb_build_object('deleted_at',coalesce(newdoc->>'deleted_at',clock_timestamp()::text),'deleted_by',actor);
 ELSIF TG_OP='UPDATE' AND NOT record_audit.deleted(newdoc,p.soft_mode) AND record_audit.deleted(olddoc,p.soft_mode) THEN patch=patch||jsonb_build_object('deleted_at',NULL,'deleted_by',NULL);END IF;END IF;
 IF TG_TABLE_SCHEMA='public' AND TG_TABLE_NAME='users' AND record_audit.deleted(newdoc,p.soft_mode) THEN patch=patch||jsonb_build_object('active',false);END IF;
 NEW=jsonb_populate_record(NEW,patch);RETURN NEW;END $$;
CREATE FUNCTION record_audit.capture() RETURNS trigger LANGUAGE plpgsql AS $$ DECLARE p record_audit.policies;oldraw jsonb='{}';newraw jsonb='{}';doc jsonb;key jsonb;actor bigint;initiator bigint;kind text;label text;fields text[];eid bigint;act text;was_deleted boolean;now_deleted boolean;imported boolean;BEGIN
 SELECT * INTO p FROM record_audit.policies WHERE relation=TG_TABLE_SCHEMA||'.'||TG_TABLE_NAME;
 IF TG_OP<>'INSERT' THEN oldraw=to_jsonb(OLD);END IF;IF TG_OP<>'DELETE' THEN newraw=to_jsonb(NEW);END IF;doc=CASE WHEN TG_OP='DELETE' THEN oldraw ELSE newraw END;key=record_audit.key(doc,p.key_columns);
 SELECT coalesce(array_agg(k ORDER BY k),'{}') INTO fields FROM (SELECT coalesce(n.key,o.key) k FROM jsonb_each(record_audit.content(oldraw)) o FULL JOIN jsonb_each(record_audit.content(newraw)) n ON n.key=o.key WHERE o.value IS DISTINCT FROM n.value) changes;
 IF TG_OP='UPDATE' AND cardinality(fields)=0 THEN RETURN NEW;END IF;
 actor=nullif(nullif(current_setting('record_audit.actor_id',true),''),'0')::bigint;initiator=nullif(nullif(current_setting('record_audit.requested_by',true),''),'0')::bigint;kind=coalesce(nullif(current_setting('record_audit.actor_kind',true),''),'unattributed');label=coalesce(nullif(current_setting('record_audit.actor_label',true),''),'Unattributed database operation');
 IF p.relation='public.users' AND TG_OP='INSERT' AND kind='self_service' THEN actor=(doc->>'id')::bigint;label=trim(concat_ws(' ',doc->>'firstname',doc->>'lastname'));END IF;
 IF kind='system' AND initiator IS NULL AND p.kind='job' THEN initiator=nullif(doc->>'actor_id','0')::bigint;END IF;
 imported=TG_OP='INSERT' AND (kind='import' OR actor IS NULL AND kind NOT IN('user','system','self_service') AND (doc->>'legacy_id' IS NOT NULL OR doc->>'source_snapshot_id' IS NOT NULL OR doc->>'source_snapshot' IS NOT NULL));
 was_deleted=record_audit.deleted(oldraw,p.soft_mode);now_deleted=TG_OP='DELETE' OR record_audit.deleted(newraw,p.soft_mode);
 act=CASE WHEN TG_OP='DELETE' THEN 'unlink' WHEN TG_OP='INSERT' THEN 'create' WHEN NOT was_deleted AND now_deleted THEN 'soft_delete' WHEN was_deleted AND NOT now_deleted THEN 'restore' WHEN oldraw->>'archived'='false' AND newraw->>'archived'='true' THEN 'archive' WHEN oldraw->>'archived'='true' AND newraw->>'archived'='false' THEN 'unarchive' ELSE 'update' END;
 IF NOT imported THEN INSERT INTO record_audit.events(relation,record_key,action,actor_id,actor_kind,actor_label,requested_by,request_id,operation,campaign_id,changed_fields,before_state,after_state) VALUES(p.relation,key,act,actor,kind,label,initiator,coalesce(current_setting('record_audit.request_id',true),''),coalesce(current_setting('record_audit.operation',true),''),CASE WHEN p.relation='campaign.briefs' THEN (doc->>'campaign_id')::bigint ELSE nullif(doc->>'campaign_id','')::bigint END,fields,record_audit.scrub(record_audit.content(oldraw)),record_audit.scrub(record_audit.content(newraw))) RETURNING id INTO eid;END IF;
 INSERT INTO record_audit.records(relation,record_key,created_at,created_by,updated_at,updated_by,deleted_at,deleted_by,is_deleted,baseline,last_event_id) VALUES(p.relation,key,(doc->>'created_at')::timestamptz,(doc->>'created_by')::bigint,CASE WHEN TG_OP='INSERT' THEN (doc->>'updated_at')::timestamptz ELSE clock_timestamp() END,CASE WHEN TG_OP='INSERT' THEN (doc->>'updated_by')::bigint ELSE actor END,CASE WHEN now_deleted THEN (coalesce(doc->>'deleted_at',CASE WHEN TG_OP='DELETE' THEN clock_timestamp()::text END))::timestamptz END,CASE WHEN now_deleted THEN coalesce((doc->>'deleted_by')::bigint,CASE WHEN TG_OP='DELETE' THEN actor END) END,now_deleted,imported,eid)
 ON CONFLICT(relation,record_key) DO UPDATE SET updated_at=CASE WHEN imported THEN record_audit.records.updated_at ELSE clock_timestamp() END,updated_by=CASE WHEN imported THEN record_audit.records.updated_by ELSE actor END,is_deleted=excluded.is_deleted,deleted_at=CASE WHEN NOT excluded.is_deleted THEN NULL WHEN NOT record_audit.records.is_deleted THEN coalesce(excluded.deleted_at,clock_timestamp()) ELSE record_audit.records.deleted_at END,deleted_by=CASE WHEN NOT excluded.is_deleted THEN NULL WHEN NOT record_audit.records.is_deleted THEN actor ELSE record_audit.records.deleted_by END,last_event_id=coalesce(eid,record_audit.records.last_event_id);
 RETURN CASE WHEN TG_OP='DELETE' THEN OLD ELSE NEW END;END $$;

INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove) VALUES
('public.users','record','is_deleted',true,false),
('crm.companies','record','is_deleted',true,false),
('crm.contacts','record','is_deleted',true,false),
('campaign.notes','record','is_deleted',true,false),
('campaign.briefs','record','none',true,false),
('flights.records','record','is_deleted',true,false),
('contracts.records','record','is_deleted',true,false),
('documents.records','record','is_deleted',true,false),
('campaign_media.entries','record','data_row_status',true,false),
('campaign_media.exclusions','record','is_deleted',true,false),
('inventory.records','record','data_row_status',true,false),
('grid.templates','record','is_deleted',true,false),
('grid.layouts','record','none',true,false),
('production.plans','record','none',true,false),
('production.orders','record','none',true,false),
('vendor_notes.records','record','none',true,false),
('rfp.requests','record','none',true,false),
('rfp.campaign_settings','record','none',true,false),
('campaign_pdf.settings','record','none',true,false),
('crm.company_addresses','association','none',false,true),
('crm.contact_addresses','association','none',false,true),
('crm.company_billing','association','none',false,true),
('crm.contact_business_notes','association','none',false,true),
('crm.contact_responsibilities','association','none',false,true),
('campaign.note_links','association','is_deleted',false,true),
('documents.links','association','is_deleted',false,true),
('rfp.campaign_contacts','association','none',false,true),
('rfp.request_recipients','association','none',false,true),
('rfp.draft_lines','association','none',false,true),
('portal.membership_contacts','association','none',false,true),
('activity.preferences','association','none',false,true),
('activity.preference_sets','association','none',false,true),
('activity.account_links','association','none',false,true),
('activity.notifications','association','none',false,true),
('portal.memberships','control','none',false,false),
('portal.invitations','control','none',false,false),
('public.roles','control','none',false,false),
('campaign_pdf.jobs','job','none',false,false),
('downloads.jobs','job','none',false,false),
('grid.jobs','job','none',false,false),
('inventory.previews','job','none',false,false),
('rfp.delivery_outbox','job','none',false,false),
('contracts.assets','evidence','none',false,false),
('contracts.document_artifacts','evidence','none',false,false),
('documents.files','evidence','none',false,false),
('flights.assets','evidence','none',false,false),
('inventory.reviews','evidence','none',false,false),
('inventory.versions','evidence','none',false,false),
('production.updates','evidence','none',false,false),
('rfp.submissions','evidence','none',false,false),
('rfp.submission_lines','evidence','none',false,false),
('rfp.submission_legacy_lines','evidence','none',false,false),
('downloads.parts','evidence','none',false,false);

ALTER TABLE users ADD COLUMN is_deleted boolean NOT NULL DEFAULT false;
DO $$ DECLARE p record_audit.policies; rel regclass;keys text[];c text;BEGIN
 FOR p IN SELECT * FROM record_audit.policies LOOP rel=p.relation::regclass;
 SELECT array_agg(a.attname ORDER BY k.ord) INTO keys FROM pg_index ix CROSS JOIN LATERAL unnest(ix.indkey) WITH ORDINALITY k(attnum,ord) JOIN pg_attribute a ON a.attrelid=ix.indrelid AND a.attnum=k.attnum WHERE ix.indrelid=rel AND ix.indisprimary;
 IF keys IS NULL THEN RAISE EXCEPTION 'Tracked relation % needs a complete primary key',p.relation;END IF;
 UPDATE record_audit.policies SET key_columns=keys WHERE relation=p.relation;
 IF p.physical_metadata THEN
 FOREACH c IN ARRAY ARRAY['created_at','updated_at'] LOOP IF NOT EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid=rel AND attname=c AND NOT attisdropped) THEN EXECUTE format('ALTER TABLE %s ADD COLUMN %I timestamptz',rel,c);END IF;END LOOP;
 FOREACH c IN ARRAY ARRAY['created_by','updated_by'] LOOP IF NOT EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid=rel AND attname=c AND NOT attisdropped) THEN EXECUTE format('ALTER TABLE %s ADD COLUMN %I bigint',rel,c);END IF;END LOOP;
 IF p.soft_mode<>'none' THEN FOREACH c IN ARRAY ARRAY['deleted_at','deleted_by'] LOOP IF NOT EXISTS(SELECT 1 FROM pg_attribute WHERE attrelid=rel AND attname=c AND NOT attisdropped) THEN EXECUTE format('ALTER TABLE %s ADD COLUMN %I %s',rel,c,CASE WHEN c='deleted_at' THEN 'timestamptz' ELSE 'bigint' END);END IF;END LOOP;END IF;
 END IF;
 -- Existing metadata stays on its original rows. The sidecar is populated on
 -- real changes; no synthetic per-row history or mass legacy backfill is created.

 EXECUTE format('CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION record_audit.stamp()',rel);
 EXECUTE format('CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION record_audit.capture()',rel);
 END LOOP;END $$;
ALTER TABLE users ADD CONSTRAINT deleted_account_inactive CHECK(NOT is_deleted OR NOT active);
