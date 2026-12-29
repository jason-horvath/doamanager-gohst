CREATE SCHEMA campaign_media;
CREATE SEQUENCE campaign_media.native_id START 1000000000000;
CREATE TABLE campaign_media.entries(
 id bigint PRIMARY KEY DEFAULT nextval('campaign_media.native_id'),campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),unit_id bigint NOT NULL,
 source_snapshot_id bigint REFERENCES legacy.snapshots(id),source_data jsonb,data jsonb NOT NULL,revision bigint NOT NULL DEFAULT 1 CHECK(revision>0),
 updated_by bigint NOT NULL REFERENCES users(id),updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX media_entry_campaign ON campaign_media.entries(campaign_id,id);
CREATE INDEX media_entry_unit ON campaign_media.entries(unit_id,campaign_id);
CREATE TABLE campaign_media.exclusions(
 id bigint PRIMARY KEY DEFAULT nextval('campaign_media.native_id'),campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),unit_id bigint NOT NULL,
 source_snapshot_id bigint REFERENCES legacy.snapshots(id),source_data jsonb,data jsonb NOT NULL,is_deleted boolean NOT NULL DEFAULT false,
 revision bigint NOT NULL DEFAULT 1,updated_by bigint NOT NULL REFERENCES users(id),updated_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX media_exclusion_campaign ON campaign_media.exclusions(campaign_id,unit_id);
CREATE TABLE campaign_media.audit(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL,kind text NOT NULL,record_id bigint NOT NULL,revision bigint NOT NULL,
 action text NOT NULL,actor_id bigint NOT NULL REFERENCES users(id),reason text NOT NULL DEFAULT '',created_at timestamptz NOT NULL DEFAULT clock_timestamp(),before_state jsonb NOT NULL,after_state jsonb NOT NULL,UNIQUE(kind,record_id,revision)
);
CREATE INDEX media_audit_parent ON campaign_media.audit(campaign_id,id DESC);
CREATE TRIGGER immutable_media_audit BEFORE UPDATE OR DELETE ON campaign_media.audit FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TABLE campaign_media.receipts(actor_id bigint NOT NULL REFERENCES users(id),campaign_id bigint NOT NULL,request_key text NOT NULL,fingerprint text NOT NULL,result jsonb NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),PRIMARY KEY(actor_id,campaign_id,request_key));
CREATE TRIGGER immutable_media_receipt BEFORE UPDATE OR DELETE ON campaign_media.receipts FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE FUNCTION campaign_media.protect_origin() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
 IF TG_OP='DELETE' OR NEW.id IS DISTINCT FROM OLD.id OR NEW.campaign_id IS DISTINCT FROM OLD.campaign_id OR NEW.unit_id IS DISTINCT FROM OLD.unit_id OR NEW.source_snapshot_id IS DISTINCT FROM OLD.source_snapshot_id OR NEW.source_data IS DISTINCT FROM OLD.source_data THEN RAISE EXCEPTION 'Media identity and original source evidence are immutable'; END IF;
 RETURN NEW; END $$;
CREATE TRIGGER protect_media_origin BEFORE UPDATE OR DELETE ON campaign_media.entries FOR EACH ROW EXECUTE FUNCTION campaign_media.protect_origin();
CREATE TRIGGER protect_exclusion_origin BEFORE UPDATE OR DELETE ON campaign_media.exclusions FOR EACH ROW EXECUTE FUNCTION campaign_media.protect_origin();
CREATE VIEW readmodel.effective_campaign_media AS
 SELECT m.* FROM readmodel.campaign_media m WHERE NOT EXISTS(SELECT 1 FROM campaign_media.entries e WHERE e.id=m.id)
 UNION ALL
 SELECT s.snapshot_id,e.id,e.campaign_id,e.unit_id,(e.data->>'spots')::integer,(e.data->>'status')::integer,(e.data->>'rowStatus')::integer,
 (e.data->>'lineNumber')::integer,(e.data->>'insertionOrderId')::bigint,(e.data->>'vendorQuote')::numeric,(e.data->>'clientRate')::numeric,
 (e.data->>'agencyCommission')::numeric,(e.data->>'agencyPay')::numeric,(e.data->>'doaProfit')::numeric,(e.data->>'install')::numeric,(e.data->>'production')::numeric,(e.data->>'clientInstallCost')::numeric,(e.data->>'clientProductionCost')::numeric
 FROM campaign_media.entries e CROSS JOIN legacy.current_snapshot s;
CREATE VIEW readmodel.effective_campaign_blacklist AS
 SELECT m.* FROM readmodel.campaign_blacklist m WHERE NOT EXISTS(SELECT 1 FROM campaign_media.exclusions e WHERE e.id=m.id)
 UNION ALL SELECT s.snapshot_id,e.id,e.campaign_id,e.unit_id FROM campaign_media.exclusions e CROSS JOIN legacy.current_snapshot s WHERE NOT e.is_deleted;
CREATE FUNCTION campaign_media.check_source(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$ BEGIN
 IF EXISTS(SELECT 1 FROM campaign_media.entries e LEFT JOIN legacy.records r ON r.snapshot_id=target_snapshot AND r.source_table='proposal_billboard' AND r.source_id=e.id WHERE e.source_data IS NOT NULL AND r.data IS DISTINCT FROM e.source_data)
 OR EXISTS(SELECT 1 FROM campaign_media.exclusions e LEFT JOIN legacy.records r ON r.snapshot_id=target_snapshot AND r.source_table='proposal_billboard_blacklist' AND r.source_id=e.id WHERE e.source_data IS NOT NULL AND r.data IS DISTINCT FROM e.source_data)
 THEN RAISE EXCEPTION 'Media source drift requires reviewed merge; canonical edits were not overwritten'; END IF;
END $$;
INSERT INTO activity.event_types(code,label,category) VALUES('campaign_media_changed','Campaign media changed','sales') ON CONFLICT DO NOTHING;
