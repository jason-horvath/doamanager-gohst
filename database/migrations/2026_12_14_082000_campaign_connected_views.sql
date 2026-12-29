-- Rebind domain query views/functions, leaving source builders and evidence alone.
DO $$DECLARE v record;body text;updated text;BEGIN
 FOR v IN SELECT schemaname,viewname,definition FROM pg_views WHERE schemaname IN('locations','grid_source','proximity') LOOP
  body=v.definition;updated=replace(replace(replace(body,'readmodel.campaigns','readmodel.effective_campaigns'),'readmodel.campaign_context','readmodel.effective_campaign_context'),'readmodel.campaign_markets','readmodel.effective_campaign_markets');
  IF v.schemaname='grid_source'AND v.viewname='proposal' THEN updated=replace(updated,'legacy.records r','campaign.effective r');END IF;
  IF body IS DISTINCT FROM updated THEN EXECUTE format('CREATE OR REPLACE VIEW %I.%I AS %s',v.schemaname,v.viewname,updated);END IF;
 END LOOP;
 FOR v IN SELECT p.oid FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname IN('proximity','locations','rfp','contracts') AND p.prokind='f' AND p.proname NOT LIKE 'seed%' LOOP
  body=pg_get_functiondef(v.oid);updated=replace(replace(replace(body,'readmodel.campaigns','readmodel.effective_campaigns'),'readmodel.campaign_context','readmodel.effective_campaign_context'),'readmodel.campaign_markets','readmodel.effective_campaign_markets');
  IF body IS DISTINCT FROM updated THEN EXECUTE updated;END IF;
 END LOOP;
END$$;
CREATE OR REPLACE VIEW grid_source.proposal_tab AS SELECT a.id,a.campaign_id proposalid,nullif(a.data->>'demoId','')::bigint demoid,a.data->>'values' "values",nullif(a.data->>'sex','')::numeric sex FROM campaign.effective_audiences a;
CREATE SCHEMA campaign_catalog;
CREATE TABLE campaign_catalog.snapshots(id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,digest text NOT NULL UNIQUE,captured_at timestamptz NOT NULL,imported_at timestamptz NOT NULL DEFAULT clock_timestamp(),metadata jsonb NOT NULL,counts jsonb NOT NULL);
CREATE TABLE campaign_catalog.source(snapshot_id bigint NOT NULL REFERENCES campaign_catalog.snapshots(id),source_table text NOT NULL CHECK(source_table IN('team','team_member','lu_rfplostreasons')),source_id bigint NOT NULL,data jsonb NOT NULL,PRIMARY KEY(snapshot_id,source_table,source_id));
CREATE TABLE campaign_catalog.import(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),snapshot_id bigint NOT NULL REFERENCES campaign_catalog.snapshots(id));
CREATE TRIGGER campaign_catalog_immutable BEFORE UPDATE OR DELETE ON campaign_catalog.source FOR EACH ROW EXECUTE FUNCTION contracts.reject_evidence_mutation();
