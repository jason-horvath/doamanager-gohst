-- Read-only aggregate reconciliation; no credentials or personal payloads emitted.
BEGIN TRANSACTION READ ONLY;
WITH current AS(SELECT snapshot_id FROM legacy.current_snapshot),
 source_events AS(SELECT r.* FROM legacy.records r JOIN current c USING(snapshot_id) WHERE source_table='activity_feed_event'),
 source_notifications AS(SELECT r.* FROM legacy.records r JOIN current c USING(snapshot_id) WHERE source_table='activity_feed_notification'),
 source_preferences AS(SELECT r.* FROM legacy.records r JOIN current c USING(snapshot_id) WHERE source_table='activity_notification_preference')
SELECT jsonb_pretty(jsonb_build_object(
 'snapshot_version',(SELECT metadata->'version' FROM legacy.snapshots WHERE id=(SELECT snapshot_id FROM current)),
 'source_events',(SELECT count(*) FROM source_events),
 'imported_events',(SELECT count(*) FROM activity.events WHERE legacy_event_id IS NOT NULL),
 'source_notifications',(SELECT count(*) FROM source_notifications),
 'imported_notifications',(SELECT count(*) FROM activity.notifications WHERE legacy_notification_id IS NOT NULL),
 'source_preferences',(SELECT count(*) FROM source_preferences),
 'recorded_event_types',(SELECT count(DISTINCT data->>'eventType') FROM source_events),
 'catalog_event_types',(SELECT count(*) FROM activity.event_types),
 'source_subject_types',(SELECT count(DISTINCT data->>'subjectType') FROM source_events),
 'catalog_entity_types',(SELECT count(*) FROM activity.entity_types),
 'missing_event_types',(SELECT count(*) FROM source_events r LEFT JOIN activity.event_types t ON t.code=r.data->>'eventType' WHERE t.code IS NULL),
 'missing_subject_types',(SELECT count(*) FROM source_events r LEFT JOIN activity.entity_types t ON t.code=coalesce(r.data->>'subjectType','') WHERE t.code IS NULL),
 'event_field_mismatches',(SELECT count(*) FROM source_events r LEFT JOIN activity.events e ON e.legacy_event_id=r.source_id WHERE e.id IS NULL OR ROW(e.event_type,e.category,e.severity,e.occurred_raw,e.actor_type,e.actor_legacy_user_id,e.actor_contact_id,e.actor_company_id,e.subject_type,e.subject_id,e.campaign_id,e.vendor_id,e.agency_id,e.board_id,e.document_id,e.title,e.summary,e.metadata_raw,e.thumbnail_source,e.batch_count,e.batch_key,e.source_link) IS DISTINCT FROM ROW(coalesce(r.data->>'eventType',''),coalesce(r.data->>'category',''),coalesce(r.data->>'severity',''),coalesce(r.data->>'occurredAt',''),coalesce(r.data->>'actorType',''),(r.data->>'actorUserId')::bigint,(r.data->>'actorContactId')::bigint,(r.data->>'actorCompanyId')::bigint,coalesce(r.data->>'subjectType',''),(r.data->>'subjectId')::bigint,(r.data->>'proposalId')::bigint,(r.data->>'vendorId')::bigint,(r.data->>'agencyId')::bigint,(r.data->>'billboardId')::bigint,(r.data->>'documentId')::bigint,coalesce(r.data->>'title',''),coalesce(r.data->>'summary',''),coalesce(r.data->>'metadataJson',''),coalesce(r.data->>'thumbnailUrl',''),coalesce((r.data->>'batchCount')::integer,1),r.data->>'batchKey',r.data->>'linkUrl')),
 'notification_field_mismatches',(SELECT count(*) FROM source_notifications r LEFT JOIN activity.notifications n ON n.legacy_notification_id=r.source_id LEFT JOIN activity.principals p ON p.id=n.principal_id LEFT JOIN activity.events e ON e.id=n.event_id WHERE n.id IS NULL OR ROW(p.legacy_user_id,n.source_event_id,n.source_read_raw,n.source_created_raw,n.is_read) IS DISTINCT FROM ROW((r.data->>'userId')::bigint,(r.data->>'eventId')::bigint,r.data->>'readAt',r.data->>'createdAt',r.data->>'readAt' IS NOT NULL)),
 'preference_mismatches',(SELECT count(*) FROM source_preferences r JOIN activity.principals p ON p.legacy_user_id=(r.data->>'userId')::bigint LEFT JOIN activity.preference_sets s ON s.principal_id=p.id LEFT JOIN activity.preferences o ON o.principal_id=p.id AND o.event_type=r.data->>'eventType' WHERE CASE WHEN r.data->>'eventType'='*' THEN s.default_scope ELSE o.scope END IS DISTINCT FROM r.data->>'deliveryScope'),
 'missing_subject_references',(SELECT count(*) FROM activity.events e WHERE e.legacy_event_id IS NOT NULL AND e.subject_id IS NOT NULL AND NOT EXISTS(SELECT 1 FROM activity.event_entities er JOIN activity.entities en ON en.id=er.entity_id WHERE er.event_id=e.id AND er.relation='subject' AND en.kind=e.subject_type AND en.source_id=e.subject_id)),
 'missing_metadata',(SELECT count(*) FROM activity.events WHERE metadata_raw=''),
 'invalid_metadata',(SELECT count(*) FROM activity.events WHERE metadata_raw<>'' AND metadata IS NULL),
 'invalid_event_dates',(SELECT count(*) FROM activity.events WHERE occurred_at IS NULL),
 'orphan_notifications',(SELECT count(*) FROM activity.notifications WHERE event_id IS NULL)
));
ROLLBACK;
