CREATE TABLE financial.preparation_profiles(
 campaign_id bigint PRIMARY KEY REFERENCES campaign.briefs(campaign_id),mode text NOT NULL DEFAULT 'inherit' CHECK(mode IN('inherit','custom')),template text NOT NULL DEFAULT '',columns jsonb NOT NULL DEFAULT '[]',parent_id bigint NOT NULL DEFAULT 0,unit_preference text NOT NULL DEFAULT 'DOA_UNIT_ID' CHECK(unit_preference IN('DOA_UNIT_ID','VENDOR_UNIT_ID')),revision bigint NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),created_by bigint NOT NULL REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id),reason text NOT NULL
);
CREATE TABLE financial.preparation_cells(
 campaign_id bigint NOT NULL REFERENCES campaign.briefs(campaign_id),row_key text NOT NULL,code_type bigint NOT NULL,value text NOT NULL,use_source boolean NOT NULL DEFAULT false,revision bigint NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp(),created_by bigint NOT NULL REFERENCES users(id),updated_at timestamptz,updated_by bigint REFERENCES users(id),reason text NOT NULL,is_deleted boolean NOT NULL DEFAULT false,deleted_at timestamptz,deleted_by bigint REFERENCES users(id),PRIMARY KEY(campaign_id,row_key,code_type)
);
CREATE INDEX financial_source_billing_event ON financial.source(snapshot_id,(data->>'billboardPopId')) WHERE source_table='agency_billing_code';
INSERT INTO record_audit.policies(relation,kind,soft_mode,physical_metadata,allow_remove,key_columns)VALUES('financial.preparation_profiles','settings','none',true,false,ARRAY['campaign_id']),('financial.preparation_cells','record','is_deleted',true,false,ARRAY['campaign_id','row_key','code_type']);
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON financial.preparation_profiles FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON financial.preparation_profiles FOR EACH ROW EXECUTE FUNCTION record_audit.capture();
CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON financial.preparation_cells FOR EACH ROW EXECUTE FUNCTION record_audit.stamp();
CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON financial.preparation_cells FOR EACH ROW EXECUTE FUNCTION record_audit.capture();
