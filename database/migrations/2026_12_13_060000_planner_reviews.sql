CREATE TABLE planner.reviews(
 run_id bigint NOT NULL REFERENCES planner.runs(id),actor_id bigint NOT NULL REFERENCES users(id),
 campaign_id bigint NOT NULL,revision bigint NOT NULL CHECK(revision>0),
 board_ids bigint[] NOT NULL DEFAULT '{}',view jsonb NOT NULL DEFAULT '{}',
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),updated_at timestamptz,
 created_by bigint REFERENCES users(id),updated_by bigint REFERENCES users(id),
 PRIMARY KEY(run_id,actor_id),CHECK(cardinality(board_ids)<=2000)
);
CREATE INDEX planner_review_actor ON planner.reviews(actor_id,campaign_id,run_id DESC);
CREATE TABLE planner.review_receipts(
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,run_id bigint NOT NULL REFERENCES planner.runs(id),
 actor_id bigint NOT NULL REFERENCES users(id),campaign_id bigint NOT NULL,
 request_key text NOT NULL,request_hash text NOT NULL,result jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),UNIQUE(actor_id,run_id,request_key)
);
CREATE TRIGGER immutable_planner_review_receipt BEFORE UPDATE OR DELETE ON planner.review_receipts FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove,key_columns)VALUES
 ('planner.reviews','settings','none',true,false,ARRAY['run_id','actor_id']),
 ('planner.review_receipts','evidence','none',false,false,ARRAY['id']);
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON planner.reviews FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON planner.reviews FOR EACH ROW EXECUTE FUNCTION record_audit.capture();
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON planner.review_receipts FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON planner.review_receipts FOR EACH ROW EXECUTE FUNCTION record_audit.capture();
