CREATE SCHEMA campaign;
CREATE TABLE campaign.briefs (
 campaign_id bigint PRIMARY KEY,source_snapshot_id bigint NOT NULL REFERENCES legacy.snapshots(id),
 source_content jsonb NOT NULL,content jsonb NOT NULL,revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),
 updated_at timestamptz,updated_by bigint REFERENCES users(id)
);
CREATE TABLE campaign.brief_audit (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),
 revision bigint NOT NULL,actor_id bigint NOT NULL REFERENCES users(id),created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
 before_state jsonb NOT NULL,after_state jsonb NOT NULL,UNIQUE(campaign_id,revision)
);
CREATE INDEX brief_audit_campaign ON campaign.brief_audit(campaign_id,id DESC);
CREATE FUNCTION campaign.seed_briefs(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
 PERFORM pg_advisory_xact_lock(617230417);
 IF EXISTS(SELECT 1 FROM readmodel.campaigns p JOIN campaign.briefs b ON b.campaign_id=p.id
 WHERE p.snapshot_id=target_snapshot AND b.source_content IS DISTINCT FROM p.brief) THEN
 RAISE EXCEPTION 'Campaign brief source drift requires a reviewed merge; canonical edits were not overwritten'; END IF;
 INSERT INTO campaign.briefs(campaign_id,source_snapshot_id,source_content,content)
 SELECT id,snapshot_id,brief,brief FROM readmodel.campaigns WHERE snapshot_id=target_snapshot ON CONFLICT DO NOTHING;
END $$;
DO $$ DECLARE current_id bigint; BEGIN
 SELECT snapshot_id INTO current_id FROM legacy.current_snapshot;
 IF current_id IS NOT NULL THEN PERFORM campaign.seed_briefs(current_id); END IF;
END $$;
