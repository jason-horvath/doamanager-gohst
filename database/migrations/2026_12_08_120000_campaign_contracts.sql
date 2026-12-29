CREATE SCHEMA contracts;
CREATE TABLE contracts.snapshots(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,digest text UNIQUE NOT NULL,captured_at timestamptz NOT NULL,imported_at timestamptz NOT NULL DEFAULT clock_timestamp(),metadata jsonb NOT NULL,counts jsonb NOT NULL);
CREATE TABLE contracts.source(snapshot_id bigint NOT NULL REFERENCES contracts.snapshots(id),source_table text NOT NULL,source_id bigint NOT NULL,data jsonb NOT NULL,PRIMARY KEY(snapshot_id,source_table,source_id));
CREATE TABLE contracts.import(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),snapshot_id bigint NOT NULL REFERENCES contracts.snapshots(id));
CREATE SEQUENCE contracts.native_id START 1000000000000;
CREATE TABLE contracts.records(
 kind text NOT NULL,id bigint NOT NULL DEFAULT nextval('contracts.native_id'),legacy_id bigint,campaign_id bigint NOT NULL,party_id bigint NOT NULL DEFAULT 0,
 data jsonb NOT NULL,phase text NOT NULL DEFAULT 'legacy' CHECK(phase IN('legacy','draft','issued','executed','superseded','cancelled')),
 is_deleted boolean NOT NULL DEFAULT false,deleted_at timestamptz,revision bigint NOT NULL DEFAULT 1,updated_by bigint REFERENCES users(id),updated_at timestamptz,
 PRIMARY KEY(kind,id),UNIQUE(kind,legacy_id));
CREATE INDEX contract_campaign ON contracts.records(campaign_id,kind,party_id,id DESC);
CREATE INDEX contract_profiles ON contracts.records(party_id,id) WHERE kind='profile';
CREATE UNIQUE INDEX contract_version ON contracts.records(campaign_id,kind,party_id,((data->>'versionNumber')::bigint)) WHERE kind IN('vendor','agency') AND legacy_id IS NULL;
CREATE TABLE contracts.events(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL,kind text NOT NULL,record_id bigint NOT NULL,revision bigint NOT NULL,actor_id bigint NOT NULL REFERENCES users(id),action text NOT NULL,created_at timestamptz NOT NULL DEFAULT clock_timestamp(),evidence jsonb NOT NULL,UNIQUE(kind,record_id,revision));
CREATE INDEX contract_events_campaign ON contracts.events(campaign_id,id DESC);
CREATE TABLE contracts.commands(request_key text PRIMARY KEY,actor_id bigint NOT NULL REFERENCES users(id),campaign_id bigint NOT NULL,payload jsonb NOT NULL,kind text NOT NULL,record_id bigint NOT NULL);
CREATE TABLE contracts.delivery_outbox(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,event_id bigint NOT NULL REFERENCES contracts.events(id),recipient_snapshot jsonb NOT NULL,state text NOT NULL DEFAULT 'held' CHECK(state='held'),created_at timestamptz NOT NULL DEFAULT clock_timestamp());
-- File bytes are immutable and private. Replacing an attachment adds another
-- asset and record version; historical agreement snapshots keep the earlier key.
CREATE TABLE contracts.assets(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL,storage_key text NOT NULL,name text NOT NULL,mime text NOT NULL,size bigint NOT NULL,digest text NOT NULL,created_by bigint NOT NULL REFERENCES users(id),created_at timestamptz NOT NULL DEFAULT clock_timestamp());
CREATE FUNCTION contracts.seed(target_snapshot bigint) RETURNS void LANGUAGE plpgsql AS $$
DECLARE previous bigint;
BEGIN
 PERFORM pg_advisory_xact_lock(617230430);
 SELECT snapshot_id INTO previous FROM contracts.import;
 IF previous IS NOT NULL THEN
  IF EXISTS((SELECT source_table,source_id,data FROM contracts.source WHERE snapshot_id=previous EXCEPT SELECT source_table,source_id,data FROM contracts.source WHERE snapshot_id=target_snapshot) UNION ALL (SELECT source_table,source_id,data FROM contracts.source WHERE snapshot_id=target_snapshot EXCEPT SELECT source_table,source_id,data FROM contracts.source WHERE snapshot_id=previous)) THEN RAISE EXCEPTION 'Contract source drift requires reviewed merge; historical and native records were not overwritten'; END IF;
 ELSE
  INSERT INTO contracts.records(kind,id,legacy_id,campaign_id,party_id,data,is_deleted)
  SELECT CASE source_table WHEN 'insertion_order' THEN 'vendor' WHEN 'agency_contract' THEN 'agency' WHEN 'insertion_order_custom_line_items' THEN 'line' WHEN 'insertionOrderNotes' THEN 'note' WHEN 'insertionOrderDocuments' THEN 'attachment' WHEN 'vendor_billing_profile' THEN 'profile' WHEN 'proposal_vendor_billing_profile' THEN 'selection' WHEN 'insertion_order_approval' THEN 'approval' ELSE 'mbox' END,
   source_id,source_id,coalesce((data->>'proposalId')::bigint,0),coalesce((coalesce(data->>'vendorId',data->>'companyId',data->>'agencyId'))::bigint,0),data,
   CASE WHEN data ? 'rowStatus' THEN coalesce(data->>'rowStatus','0')<>'1' ELSE false END
  FROM contracts.source WHERE snapshot_id=target_snapshot;
 END IF;
 INSERT INTO contracts.import VALUES(true,target_snapshot) ON CONFLICT(singleton) DO UPDATE SET snapshot_id=excluded.snapshot_id;
END $$;
-- Snapshot facts cannot be edited or removed, including drafts. State changes
-- are recorded separately and any change to facts requires another version.
CREATE FUNCTION contracts.protect_facts() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.kind IN('vendor','agency') AND (TG_OP='DELETE' OR NEW.data IS DISTINCT FROM OLD.data OR NEW.campaign_id IS DISTINCT FROM OLD.campaign_id OR NEW.party_id IS DISTINCT FROM OLD.party_id OR NEW.kind IS DISTINCT FROM OLD.kind OR NEW.id IS DISTINCT FROM OLD.id) THEN RAISE EXCEPTION 'Agreement snapshots are immutable'; END IF;
 IF TG_OP='DELETE' THEN RETURN OLD; END IF; RETURN NEW;
END $$;
CREATE TRIGGER immutable_agreement BEFORE UPDATE OR DELETE ON contracts.records FOR EACH ROW EXECUTE FUNCTION contracts.protect_facts();
