CREATE SCHEMA activity;
CREATE TABLE activity.event_types(code text PRIMARY KEY,label text NOT NULL,category text NOT NULL,configurable boolean NOT NULL DEFAULT true);
CREATE TABLE activity.entity_types(code text PRIMARY KEY,label text NOT NULL);
CREATE TABLE activity.entities(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,kind text NOT NULL REFERENCES activity.entity_types(code),source_id bigint NOT NULL,UNIQUE(kind,source_id));
CREATE TABLE activity.principals(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,legacy_user_id bigint UNIQUE,display_name text NOT NULL,legacy_email text NOT NULL DEFAULT '');
CREATE TABLE activity.account_links(user_id bigint PRIMARY KEY REFERENCES users(id),principal_id bigint NOT NULL UNIQUE REFERENCES activity.principals(id),linked_by bigint NOT NULL REFERENCES users(id),linked_at timestamptz NOT NULL DEFAULT clock_timestamp());
CREATE TABLE activity.events(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,legacy_event_id bigint UNIQUE,operation_key text UNIQUE,
 source_snapshot_id bigint REFERENCES legacy.snapshots(id),event_type text NOT NULL REFERENCES activity.event_types(code),category text NOT NULL,severity text NOT NULL,
 occurred_at timestamptz,occurred_raw text NOT NULL,actor_type text NOT NULL,actor_legacy_user_id bigint,actor_account_id bigint REFERENCES users(id),actor_label text NOT NULL,
 actor_contact_id bigint,actor_company_id bigint,subject_type text NOT NULL REFERENCES activity.entity_types(code),subject_id bigint,
 campaign_id bigint,vendor_id bigint,agency_id bigint,board_id bigint,document_id bigint,
 title text NOT NULL,summary text NOT NULL,metadata jsonb,metadata_raw text NOT NULL DEFAULT '',thumbnail_source text NOT NULL DEFAULT '',
 batch_count integer NOT NULL,batch_key text,source_link text,created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE activity.event_entities(event_id bigint NOT NULL REFERENCES activity.events(id),relation text NOT NULL,entity_id bigint NOT NULL REFERENCES activity.entities(id),PRIMARY KEY(event_id,relation,entity_id));
CREATE INDEX activity_event_type_cursor ON activity.events(event_type,id DESC);
CREATE INDEX activity_event_category_cursor ON activity.events(category,id DESC);
CREATE INDEX activity_event_campaign_cursor ON activity.events(campaign_id,id DESC);
CREATE INDEX activity_event_subject_cursor ON activity.events(subject_type,subject_id,id DESC);
CREATE INDEX activity_event_actor_cursor ON activity.events(actor_type,actor_legacy_user_id,id DESC);
CREATE INDEX activity_event_time ON activity.events(occurred_at,id);
CREATE INDEX activity_entity_events ON activity.event_entities(entity_id,event_id DESC);
CREATE TABLE activity.notifications(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,legacy_notification_id bigint UNIQUE,principal_id bigint NOT NULL REFERENCES activity.principals(id),event_id bigint REFERENCES activity.events(id),source_event_id bigint,
 is_read boolean NOT NULL DEFAULT false,read_at timestamptz,source_read_raw text,source_created_raw text,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 CHECK(is_read OR read_at IS NULL)
);
CREATE UNIQUE INDEX activity_new_notification_once ON activity.notifications(principal_id,event_id) WHERE legacy_notification_id IS NULL;
CREATE INDEX activity_notification_inbox ON activity.notifications(principal_id,id DESC);
CREATE INDEX activity_unread_inbox ON activity.notifications(principal_id,id DESC) WHERE NOT is_read;
CREATE TABLE activity.preference_sets(principal_id bigint PRIMARY KEY REFERENCES activity.principals(id),default_scope text NOT NULL DEFAULT 'related' CHECK(default_scope IN('related','all','none')),revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),updated_by bigint REFERENCES users(id),updated_at timestamptz);
CREATE TABLE activity.preferences(principal_id bigint NOT NULL REFERENCES activity.preference_sets(principal_id),event_type text NOT NULL REFERENCES activity.event_types(code),scope text NOT NULL CHECK(scope IN('related','all','none')),PRIMARY KEY(principal_id,event_type));
CREATE TABLE activity.settings_audit(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,principal_id bigint NOT NULL REFERENCES activity.principals(id),actor_id bigint NOT NULL REFERENCES users(id),revision bigint NOT NULL,changed_at timestamptz NOT NULL DEFAULT clock_timestamp(),before_state jsonb NOT NULL,after_state jsonb NOT NULL,UNIQUE(principal_id,revision));
CREATE FUNCTION activity.source_time(value text) RETURNS timestamptz LANGUAGE plpgsql IMMUTABLE AS $$ BEGIN
 IF value IS NULL OR value='' OR value LIKE '0000-%' THEN RETURN NULL; END IF;
 RETURN value::timestamp AT TIME ZONE 'America/New_York';
 EXCEPTION WHEN OTHERS THEN RETURN NULL;
END $$;
CREATE FUNCTION activity.source_json(value text) RETURNS jsonb LANGUAGE plpgsql IMMUTABLE AS $$ BEGIN
 RETURN NULLIF(value,'')::jsonb; EXCEPTION WHEN OTHERS THEN RETURN NULL;
END $$;
CREATE TABLE readmodel.activity_documents(snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),id bigint NOT NULL,title text NOT NULL,original_name text NOT NULL,path text NOT NULL,size bigint,mime text NOT NULL,created_raw text NOT NULL,row_status integer,PRIMARY KEY(snapshot_id,id));
CREATE TABLE readmodel.activity_orders(snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),id bigint NOT NULL,contract_number text NOT NULL,version text,total_cost text,vendor_name text NOT NULL,contract_date text NOT NULL,status integer,PRIMARY KEY(snapshot_id,id));
CREATE TABLE readmodel.activity_pop(snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),id bigint NOT NULL,row_status integer,processed_by bigint,processed_raw text NOT NULL,type_id bigint,PRIMARY KEY(snapshot_id,id));
CREATE TABLE readmodel.activity_tasks(snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),id bigint NOT NULL,description text NOT NULL,due_raw text NOT NULL,completed_raw text NOT NULL,row_status integer,type_id bigint,PRIMARY KEY(snapshot_id,id));
INSERT INTO activity.event_types(code,label,category,configurable) VALUES
('proposal_intake_received','Imported RFP received','system',true),
('proposal_intake_created','DoMedia RFP created','system',true),
('proposal_intake_source_changed','Imported RFP changed','system',true),
('proposal_intake_claimed','Imported RFP assigned','sales',true),
('proposal_intake_linked','Imported RFP linked','sales',true),
('proposal_intake_reviewed','Imported RFP reviewed','sales',true),
('billboard_image_bulk_approved','Billboard images bulk approved','system',true),
('billboard_image_updated','Billboard image updated','vendor',true),
('billboard_import_completed','Billboard import completed','system',true),
('bulk_company_import_completed','Company import completed','system',true),
('activity_shared','Activity shared','sales',false),
('company_agency_created','Agency created','sales',true),
('company_client_created','Client created','sales',true),
('company_vendor_created','Vendor created','vendor',true),
('insertion_order_generated','Insertion order generated','sales',true),
('insertion_order_internal_signed','Internal signed insertion order','sales',true),
('insertion_order_vendor_signed','Vendor signed insertion order','vendor',true),
('pop_processed','POP processed','sales',true),
('pop_uploaded','POP uploaded','vendor',true),
('proposal_activity_completed','Proposal activity completed','sales',true),
('proposal_activity_scheduled','Proposal activity scheduled','sales',true),
('proposal_created','Proposal created','sales',true),
('proposal_document_attached','Proposal document attached','sales',true),
('proposal_pop_uploaded','Proposal POP uploaded','sales',true),
('proposal_updated','Proposal updated','sales',true),
('proposal_won','Proposal won','sales',true),
('rfp_response_coverage_complete','RFP response coverage complete','system',true),
('vendor_billboard_image_uploaded','Vendor billboard image uploaded','vendor',true),
('vendor_custom_spec_sheet_uploaded','Vendor custom spec sheet uploaded','vendor',true),
('vendor_document_uploaded','Vendor document uploaded','vendor',true),
('vendor_apparatix_linked','Vendor linked to Apparatix','vendor',true),
('vendor_hold_response_submitted','Vendor hold response submitted','vendor',true),
('vendor_missing_inventory_completed','Vendor completed missing inventory details','vendor',true),
('vendor_response_declined','Vendor response declined','vendor',true),
('vendor_response_submitted','Vendor response submitted','vendor',true),
('company_updated','Company updated','sales',true),
('company_deleted','Company deleted','sales',true),
('company_restored','Company restored','sales',true),
('contact_updated','Contact updated','sales',true),
('contact_deleted','Contact deleted','sales',true),
('contact_restored','Contact restored','sales',true),
('campaign_brief_updated','Campaign brief updated','sales',true);
INSERT INTO activity.entity_types VALUES ('proposal','Campaign'),('billboard','Board'),('company','Company'),('contact','Contact'),('user','Staff member'),('document','Document'),('insertion_order','Insertion order'),('proposal_pop','Proof of performance'),('proposal_activity','Campaign activity'),('proposal_hold','Hold response'),('import','Import');
CREATE FUNCTION activity.seed_from_snapshot(target bigint) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 PERFORM pg_advisory_xact_lock(617230418);
 INSERT INTO readmodel.activity_documents SELECT snapshot_id,source_id,coalesce(data->>'title',''),coalesce(data->>'originalFileName',''),coalesce(data->>'document',''),(data->>'size')::bigint,coalesce(data->>'type',''),coalesce(data->>'datetime',''),(data->>'rowStatus')::integer FROM legacy.records WHERE snapshot_id=target AND source_table='document';
 INSERT INTO readmodel.activity_orders SELECT snapshot_id,source_id,coalesce(data->>'contractNumber',''),data->>'versionNumber',data->>'totalCost',coalesce(data->>'vendorName',''),coalesce(data->>'contractDate',''),(data->>'status')::integer FROM legacy.records WHERE snapshot_id=target AND source_table='insertion_order';
 INSERT INTO readmodel.activity_pop SELECT snapshot_id,source_id,(data->>'rowStatus')::integer,(data->>'processedBy')::bigint,coalesce(data->>'dateProcessed',''),(data->>'typeId')::bigint FROM legacy.records WHERE snapshot_id=target AND source_table='proposal_pop';
 INSERT INTO readmodel.activity_tasks SELECT snapshot_id,source_id,coalesce(data->>'description',''),coalesce(data->>'dueDate',''),coalesce(data->>'completedDate',''),(data->>'rowStatus')::integer,(data->>'activityTypeId')::bigint FROM legacy.records WHERE snapshot_id=target AND source_table='activity';
 INSERT INTO activity.event_types(code,label,category)
 SELECT code,coalesce(nullif(initcap(replace(code,'_',' ')),''),'Unclassified activity'),category FROM (
  SELECT DISTINCT coalesce(data->>'eventType','') AS code,min(coalesce(data->>'category','sales')) AS category FROM legacy.records WHERE snapshot_id=target AND source_table='activity_feed_event' GROUP BY coalesce(data->>'eventType','')
  UNION SELECT DISTINCT data->>'eventType','other' FROM legacy.records WHERE snapshot_id=target AND source_table='activity_notification_preference' AND data->>'eventType'<>'*'
 ) x ON CONFLICT DO NOTHING;
 INSERT INTO activity.entity_types SELECT DISTINCT coalesce(data->>'subjectType',''),coalesce(nullif(initcap(replace(data->>'subjectType','_',' ')),''),'Unspecified entity') FROM legacy.records WHERE snapshot_id=target AND source_table='activity_feed_event' ON CONFLICT DO NOTHING;
 INSERT INTO activity.principals(legacy_user_id,display_name,legacy_email)
 SELECT source_id,trim(concat_ws(' ',data->>'firstname',data->>'lastname')),coalesce(data->>'email','') FROM legacy.records WHERE snapshot_id=target AND source_table='users' ON CONFLICT(legacy_user_id) DO NOTHING;
 INSERT INTO activity.principals(legacy_user_id,display_name)
 SELECT DISTINCT uid,'Legacy staff #'||uid FROM (
 SELECT (data->>'userId')::bigint uid FROM legacy.records WHERE snapshot_id=target AND source_table IN('activity_feed_notification','activity_notification_preference')
 UNION SELECT (data->>'actorUserId')::bigint FROM legacy.records WHERE snapshot_id=target AND source_table='activity_feed_event'
 ) u WHERE uid IS NOT NULL ON CONFLICT(legacy_user_id) DO NOTHING;
 INSERT INTO activity.preference_sets(principal_id,default_scope)
 SELECT p.id,coalesce((SELECT r.data->>'deliveryScope' FROM legacy.records r WHERE r.snapshot_id=target AND r.source_table='activity_notification_preference' AND (r.data->>'userId')::bigint=p.legacy_user_id AND r.data->>'eventType'='*' ORDER BY source_id DESC LIMIT 1),'related')
 FROM activity.principals p WHERE p.legacy_user_id IS NOT NULL AND EXISTS(SELECT 1 FROM legacy.snapshots WHERE id=target AND metadata->'columns' ? 'activity_notification_preference') ON CONFLICT DO NOTHING;
 INSERT INTO activity.preferences(principal_id,event_type,scope)
 SELECT p.id,r.data->>'eventType',r.data->>'deliveryScope' FROM legacy.records r JOIN activity.principals p ON p.legacy_user_id=(r.data->>'userId')::bigint
 WHERE r.snapshot_id=target AND r.source_table='activity_notification_preference' AND r.data->>'eventType'<>'*' ON CONFLICT DO NOTHING;
 INSERT INTO activity.events(legacy_event_id,source_snapshot_id,event_type,category,severity,occurred_at,occurred_raw,actor_type,actor_legacy_user_id,actor_label,actor_contact_id,actor_company_id,subject_type,subject_id,campaign_id,vendor_id,agency_id,board_id,document_id,title,summary,metadata,metadata_raw,thumbnail_source,batch_count,batch_key,source_link)
 SELECT r.source_id,target,coalesce(r.data->>'eventType',''),coalesce(r.data->>'category',''),coalesce(r.data->>'severity',''),activity.source_time(r.data->>'occurredAt'),coalesce(r.data->>'occurredAt',''),coalesce(r.data->>'actorType',''),(r.data->>'actorUserId')::bigint,
 CASE r.data->>'actorType' WHEN 'user' THEN coalesce(nullif(u.name,''),'Unknown staff member') WHEN 'contact' THEN coalesce(nullif(trim(concat_ws(' ',ct.first_name,ct.last_name)),''),nullif(co.name,''),'Unknown contact') WHEN 'system' THEN 'System' ELSE 'Unknown actor' END,
 (r.data->>'actorContactId')::bigint,(r.data->>'actorCompanyId')::bigint,coalesce(r.data->>'subjectType',''),(r.data->>'subjectId')::bigint,(r.data->>'proposalId')::bigint,(r.data->>'vendorId')::bigint,(r.data->>'agencyId')::bigint,(r.data->>'billboardId')::bigint,(r.data->>'documentId')::bigint,coalesce(r.data->>'title',''),coalesce(r.data->>'summary',''),activity.source_json(r.data->>'metadataJson'),coalesce(r.data->>'metadataJson',''),coalesce(r.data->>'thumbnailUrl',''),coalesce((r.data->>'batchCount')::integer,1),r.data->>'batchKey',r.data->>'linkUrl'
 FROM legacy.records r
 LEFT JOIN readmodel.campaign_people u ON u.snapshot_id=target AND u.id=(r.data->>'actorUserId')::bigint
 LEFT JOIN readmodel.contacts ct ON ct.snapshot_id=target AND ct.id=(r.data->>'actorContactId')::bigint
 LEFT JOIN readmodel.companies co ON co.snapshot_id=target AND co.id=(r.data->>'actorCompanyId')::bigint
 WHERE r.snapshot_id=target AND r.source_table='activity_feed_event' ORDER BY r.source_id ON CONFLICT(legacy_event_id) DO NOTHING;
 INSERT INTO activity.entities(kind,source_id)
 SELECT DISTINCT kind,sid FROM activity.events e CROSS JOIN LATERAL (VALUES
 (e.subject_type,e.subject_id),('proposal',e.campaign_id),('company',e.vendor_id),('company',e.agency_id),('billboard',e.board_id),('document',e.document_id),('user',e.actor_legacy_user_id),('contact',e.actor_contact_id),('company',e.actor_company_id)) refs(kind,sid)
 WHERE sid IS NOT NULL ON CONFLICT DO NOTHING;
 INSERT INTO activity.event_entities(event_id,relation,entity_id)
 SELECT e.id,refs.relation,n.id FROM activity.events e CROSS JOIN LATERAL(VALUES
 ('subject',e.subject_type,e.subject_id),('campaign','proposal',e.campaign_id),('vendor','company',e.vendor_id),('agency','company',e.agency_id),('board','billboard',e.board_id),('document','document',e.document_id),('actor','user',e.actor_legacy_user_id),('actor','contact',e.actor_contact_id),('actor','company',e.actor_company_id)) refs(relation,kind,sid)
 JOIN activity.entities n ON n.kind=refs.kind AND n.source_id=refs.sid ON CONFLICT DO NOTHING;
 INSERT INTO activity.notifications(legacy_notification_id,principal_id,event_id,source_event_id,is_read,read_at,source_read_raw,source_created_raw)
 SELECT r.source_id,p.id,e.id,(r.data->>'eventId')::bigint,r.data->>'readAt' IS NOT NULL,activity.source_time(r.data->>'readAt'),r.data->>'readAt',r.data->>'createdAt'
 FROM legacy.records r JOIN activity.principals p ON p.legacy_user_id=(r.data->>'userId')::bigint LEFT JOIN activity.events e ON e.legacy_event_id=(r.data->>'eventId')::bigint
 WHERE r.snapshot_id=target AND r.source_table='activity_feed_notification' ORDER BY r.source_id ON CONFLICT(legacy_notification_id) DO NOTHING;
END $$;
DO $$ DECLARE target bigint; BEGIN SELECT snapshot_id INTO target FROM legacy.current_snapshot; IF target IS NOT NULL THEN PERFORM activity.seed_from_snapshot(target); END IF; END $$;
