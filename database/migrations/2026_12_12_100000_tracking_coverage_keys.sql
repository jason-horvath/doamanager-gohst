-- Initialize coverage entries whose key list uses the empty-array default.
DO $$ DECLARE p record_audit.policies;rel regclass;keys text[];BEGIN
 FOR p IN SELECT * FROM record_audit.policies WHERE cardinality(key_columns)=0 LOOP
 rel=p.relation::regclass;
 SELECT array_agg(a.attname ORDER BY k.ord) INTO keys FROM pg_index ix CROSS JOIN LATERAL unnest(ix.indkey) WITH ORDINALITY k(attnum,ord) JOIN pg_attribute a ON a.attrelid=ix.indrelid AND a.attnum=k.attnum WHERE ix.indrelid=rel AND ix.indisprimary;
 IF keys IS NULL THEN RAISE EXCEPTION 'Tracked relation % needs a complete primary key',p.relation;END IF;
 UPDATE record_audit.policies SET key_columns=keys WHERE relation=p.relation;
 EXECUTE format('CREATE TRIGGER zz_record_audit_stamp BEFORE INSERT OR UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION record_audit.stamp()',rel);
 EXECUTE format('CREATE TRIGGER zz_record_audit_capture AFTER INSERT OR UPDATE OR DELETE ON %s FOR EACH ROW EXECUTE FUNCTION record_audit.capture()',rel);
 END LOOP;END $$;
