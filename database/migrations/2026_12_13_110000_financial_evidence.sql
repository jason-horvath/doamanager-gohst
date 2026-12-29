CREATE SCHEMA financial;
CREATE TABLE financial.snapshots(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,digest text NOT NULL UNIQUE,captured_at timestamptz NOT NULL,imported_at timestamptz NOT NULL DEFAULT clock_timestamp(),metadata jsonb NOT NULL,counts jsonb NOT NULL,projection_version integer NOT NULL DEFAULT 1);
CREATE TABLE financial.source(snapshot_id bigint NOT NULL REFERENCES financial.snapshots(id),source_table text NOT NULL,source_id bigint NOT NULL,data jsonb NOT NULL,PRIMARY KEY(snapshot_id,source_table,source_id));
CREATE TABLE financial.import(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),snapshot_id bigint NOT NULL REFERENCES financial.snapshots(id));
CREATE TABLE financial.relationships(snapshot_id bigint NOT NULL REFERENCES financial.snapshots(id),source_id bigint NOT NULL,parent_source_id bigint,child_source_id bigint,parent_id bigint REFERENCES crm.companies(id),child_id bigint REFERENCES crm.companies(id),row_status integer,start_raw text,end_raw text,description text NOT NULL DEFAULT '',PRIMARY KEY(snapshot_id,source_id));
CREATE INDEX financial_relationship_child ON financial.relationships(snapshot_id,child_id,parent_id);
CREATE INDEX financial_relationship_parent ON financial.relationships(snapshot_id,parent_id,child_id);
CREATE TABLE financial.observations(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,snapshot_id bigint REFERENCES financial.snapshots(id),source_id bigint,item_key text NOT NULL,
 campaign_id bigint,source_campaign_id bigint,namespace text NOT NULL,kind text NOT NULL CHECK(kind IN('invoice','bill','payment','credit')),external_id text NOT NULL DEFAULT '',target_kind text NOT NULL DEFAULT 'invoice' CHECK(target_kind IN('invoice','bill')),target_id text NOT NULL DEFAULT '',
 status text NOT NULL,number text NOT NULL DEFAULT '',currency text NOT NULL DEFAULT '',amount numeric,balance numeric,requested_amount numeric,transaction_date date,due_date date,observed_on date NOT NULL,
 batch_key text NOT NULL DEFAULT '',party_ref text NOT NULL DEFAULT '',problem text NOT NULL DEFAULT '',details jsonb NOT NULL DEFAULT '{}',statement_id bigint,UNIQUE(snapshot_id,source_id,item_key),CHECK((snapshot_id IS NOT NULL)<>(statement_id IS NOT NULL))
);
CREATE INDEX financial_observation_campaign ON financial.observations(campaign_id,id);
CREATE INDEX financial_observation_identity ON financial.observations(namespace,kind,external_id,observed_on,id);
CREATE INDEX financial_observation_target ON financial.observations(namespace,target_kind,target_id) WHERE kind IN('payment','credit');
CREATE TABLE financial.statement_batches(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),namespace text NOT NULL,file_digest text NOT NULL,document_id bigint NOT NULL REFERENCES documents.records(id),file_id bigint NOT NULL REFERENCES documents.files(id),
 observed_on date NOT NULL,complete_history boolean NOT NULL DEFAULT false,payload jsonb NOT NULL,fingerprint text NOT NULL,baseline_fingerprint text NOT NULL,request_key text NOT NULL,
 state text NOT NULL DEFAULT 'draft' CHECK(state IN('draft','confirmed','cancelled')),reason text NOT NULL DEFAULT '',revision bigint NOT NULL DEFAULT 1,
 created_by bigint NOT NULL REFERENCES users(id),created_at timestamptz NOT NULL DEFAULT clock_timestamp(),updated_by bigint REFERENCES users(id),updated_at timestamptz,
 is_deleted boolean NOT NULL DEFAULT false,deleted_at timestamptz,deleted_by bigint REFERENCES users(id),
 UNIQUE(created_by,request_key)
);
CREATE UNIQUE INDEX financial_statement_digest ON financial.statement_batches(campaign_id,namespace,file_digest,observed_on,complete_history) WHERE state<>'cancelled';
ALTER TABLE financial.observations ADD FOREIGN KEY(statement_id) REFERENCES financial.statement_batches(id);
CREATE UNIQUE INDEX financial_statement_row ON financial.observations(statement_id,item_key) WHERE statement_id IS NOT NULL;
CREATE TABLE financial.reviews(
 campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),document_key text NOT NULL,fingerprint text NOT NULL,state text NOT NULL CHECK(state IN('accepted','disputed','follow_up')),reason text NOT NULL,revision bigint NOT NULL DEFAULT 1,
 created_by bigint NOT NULL REFERENCES users(id),created_at timestamptz NOT NULL DEFAULT clock_timestamp(),updated_by bigint REFERENCES users(id),updated_at timestamptz,
 PRIMARY KEY(campaign_id,document_key)
);
CREATE FUNCTION financial.protect_statement() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF TG_OP='DELETE' OR (to_jsonb(NEW)-ARRAY['state','reason','revision','updated_by','updated_at','is_deleted','deleted_at','deleted_by']) IS DISTINCT FROM (to_jsonb(OLD)-ARRAY['state','reason','revision','updated_by','updated_at','is_deleted','deleted_at','deleted_by']) THEN RAISE EXCEPTION 'Statement evidence is immutable';END IF;
 IF NEW.state IS DISTINCT FROM OLD.state AND (OLD.state<>'draft' OR NEW.state NOT IN('confirmed','cancelled')) THEN RAISE EXCEPTION 'Statement cannot be reconfirmed';END IF;
 RETURN NEW;END$$;
CREATE TRIGGER financial_statement_immutable BEFORE UPDATE OR DELETE ON financial.statement_batches FOR EACH ROW EXECUTE FUNCTION financial.protect_statement();
CREATE TRIGGER financial_observation_immutable BEFORE UPDATE OR DELETE ON financial.observations FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TRIGGER financial_source_immutable BEFORE UPDATE OR DELETE ON financial.source FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
CREATE TRIGGER financial_relationship_immutable BEFORE UPDATE OR DELETE ON financial.relationships FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove,key_columns)VALUES
 ('financial.statement_batches','record','is_deleted',true,false,ARRAY['id']),('financial.reviews','settings','none',true,false,ARRAY['campaign_id','document_key']);
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON financial.statement_batches FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON financial.statement_batches FOR EACH ROW EXECUTE FUNCTION record_audit.capture();
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON financial.reviews FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON financial.reviews FOR EACH ROW EXECUTE FUNCTION record_audit.capture();

CREATE FUNCTION financial.protect_snapshot() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF TG_OP='DELETE' OR OLD.counts<>'{}'::jsonb OR NEW.digest IS DISTINCT FROM OLD.digest OR NEW.captured_at IS DISTINCT FROM OLD.captured_at OR NEW.metadata IS DISTINCT FROM OLD.metadata OR NEW.projection_version IS DISTINCT FROM OLD.projection_version THEN RAISE EXCEPTION 'Financial import provenance is immutable';END IF;RETURN NEW;END$$;
CREATE TRIGGER financial_snapshot_immutable BEFORE UPDATE OR DELETE ON financial.snapshots FOR EACH ROW EXECUTE FUNCTION financial.protect_snapshot();
