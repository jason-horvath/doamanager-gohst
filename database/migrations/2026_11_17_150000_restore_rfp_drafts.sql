-- A legacy draft remains a draft. Only recognized unit fields are projected;
-- the complete original form JSON remains in legacy.records, including extras.
CREATE FUNCTION rfp.source_int(value text) RETURNS integer LANGUAGE plpgsql IMMUTABLE AS $$
BEGIN RETURN coalesce(nullif(value,'')::integer,0); EXCEPTION WHEN OTHERS THEN RETURN 0; END $$;
ALTER FUNCTION rfp.seed_from_snapshot(bigint) RENAME TO seed_context_from_snapshot;
CREATE FUNCTION rfp.seed_from_snapshot(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 PERFORM rfp.seed_context_from_snapshot(target_snapshot);
 WITH drafts AS (
 SELECT DISTINCT ON (q.id) q.id,q.company_id,activity.source_json(r.data->>'formData') body
 FROM legacy.records r JOIN rfp.requests q ON q.campaign_id=(r.data->>'proposalId')::bigint AND q.company_id=(r.data->>'companyId')::bigint
 WHERE r.snapshot_id=target_snapshot AND r.source_table='rfp_draft' AND (r.data->>'rowStatus')::integer=1 AND NOT q.native AND q.state IN('open','working')
 ORDER BY q.id,r.source_id DESC
 ), entries AS (
 SELECT d.id,d.company_id,d.body,k.key, k.value FROM drafts d CROSS JOIN LATERAL jsonb_each_text(CASE WHEN jsonb_typeof(d.body->'available')='object' THEN d.body->'available' ELSE '{}'::jsonb END) k
 WHERE k.key ~ '^[0-9]{1,15}$'
 )
 INSERT INTO rfp.draft_lines(request_id,unit_id,data)
 SELECT e.id,e.key::bigint,jsonb_build_object('unit_id',e.key::bigint,'available',rfp.source_int(e.value),'rate_type',rfp.source_int(e.body->>'rateType'),
 'rate',regexp_replace(coalesce(nullif(e.body->'bulletinCost'->>e.key,''),e.body->'askingPrice'->>e.key,''),'[$, ]','','g'),
 'production',regexp_replace(coalesce(e.body->'productionCost'->>e.key,''),'[$, ]','','g'),
 'installation',regexp_replace(coalesce(e.body->'installationCost'->>e.key,''),'[$, ]','','g'),
 'market_rate',regexp_replace(coalesce(e.body->'marketRate'->>e.key,''),'[$, ]','','g'),
 'discount',coalesce(e.body->'discountPercent'->>e.key,''),'spots',rfp.source_int(e.body->'spots'->>e.key),
 'first_install',rfp.source_int(e.body->'firstInstallIncluded'->>e.key)=1,'forced_production',rfp.source_int(e.body->'forcedProduction'->>e.key)=1,
 'start',coalesce(e.body->'startDate'->>e.key,''),'end',coalesce(e.body->'endDate'->>e.key,''),'notes',coalesce(e.body->'notes'->>e.key,''))
 FROM entries e JOIN readmodel.inventory b ON b.snapshot_id=target_snapshot AND b.id=e.key::bigint AND b.company_id=e.company_id
 ON CONFLICT DO NOTHING;
 UPDATE rfp.requests q SET note=coalesce(d.body->>'additionalNotes','') FROM (
 SELECT DISTINCT ON((r.data->>'proposalId')::bigint,(r.data->>'companyId')::bigint) (r.data->>'proposalId')::bigint campaign_id,(r.data->>'companyId')::bigint company_id,activity.source_json(r.data->>'formData') body
 FROM legacy.records r WHERE r.snapshot_id=target_snapshot AND r.source_table='rfp_draft' AND (r.data->>'rowStatus')::integer=1 ORDER BY (r.data->>'proposalId')::bigint,(r.data->>'companyId')::bigint,r.source_id DESC
 ) d WHERE q.campaign_id=d.campaign_id AND q.company_id=d.company_id AND NOT q.native AND q.state IN('open','working');
END $$;
-- Existing version-4 projections were built by the prior migration. Backfill only
-- draft data here; the next full snapshot runs the wrapped seeder atomically.
CREATE TABLE rfp.campaign_settings(
 campaign_id bigint PRIMARY KEY REFERENCES campaign.briefs(campaign_id),revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),
 vendor_due timestamp without time zone NOT NULL,client_due timestamp without time zone NOT NULL,
 updated_by bigint NOT NULL REFERENCES users(id),updated_at timestamptz NOT NULL DEFAULT now(),CHECK(client_due>=vendor_due)
);
ALTER TABLE rfp.delivery_outbox ADD COLUMN payload jsonb NOT NULL DEFAULT '{}'::jsonb;
