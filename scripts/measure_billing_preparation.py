#!/usr/bin/env python3
"""Read-only diagnostics on the actual imported billing-code cohort."""
import hashlib,json,re,subprocess
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
def sql(q):
 return subprocess.check_output(['docker','exec','doamanager-gohst-postgres','sh','-c','psql -XqAt -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "$1"','measure','BEGIN READ ONLY;SET LOCAL statement_timeout=15000;'+q+';COMMIT'],text=True,cwd=ROOT).strip()
snapshot=int(sql('SELECT snapshot_id FROM financial.import'))
# Select by actual retained event ownership, not a fabricated campaign fixture.
campaign=int(sql("SELECT f.campaign_id FROM financial.source s JOIN financial.import i ON i.snapshot_id=s.snapshot_id JOIN flights.records f ON f.kind='assignment' AND f.legacy_id::text=s.data->>'billboardPopId' WHERE s.source_table='agency_billing_code' AND NOT f.is_deleted GROUP BY f.campaign_id ORDER BY count(*) DESC,f.campaign_id LIMIT 1"))
ids=json.loads(sql("SELECT coalesce(json_agg(legacy_id::text),'[]') FROM flights.records WHERE kind='assignment' AND campaign_id="+str(campaign)+" AND legacy_id IS NOT NULL AND NOT is_deleted"))
source=(ROOT/'app/repositories/postgres/billing_preparation.go').read_text()
query=[q for q in re.findall(r'tx.QueryContext\(ctx, `([^`]+)`',source)if "data->>'lineItemType'"in q][0]
query=query.replace('$1',str(snapshot)).replace('$2',"ARRAY["+','.join("'"+str(int(v))+"'"for v in ids)+']::text[]')
trials=[json.loads(sql('EXPLAIN(ANALYZE,BUFFERS,FORMAT JSON) '+query))[0]for _ in range(3)]
plan=sorted(trials,key=lambda v:v['Execution Time'])[1];indexes=[]
def walk(p):
 if 'Index Name'in p:indexes.append(p['Index Name'])
 for c in p.get('Plans',[]):walk(c)
walk(plan['Plan'])
narrow_query=query.replace("ARRAY["+','.join("'"+str(int(v))+"'"for v in ids)+']::text[]',"ARRAY['"+str(int(ids[0]))+"']::text[]")
narrow=json.loads(sql('EXPLAIN(ANALYZE,BUFFERS,FORMAT JSON) '+narrow_query))[0]
narrow_indexes=[]
def narrow_walk(p):
 if 'Index Name'in p:narrow_indexes.append(p['Index Name'])
 for child in p.get('Plans',[]):narrow_walk(child)
narrow_walk(narrow['Plan'])
counts=json.loads(sql("SELECT json_build_object('source_billing_codes',(SELECT count(*) FROM financial.source WHERE snapshot_id="+str(snapshot)+" AND source_table='agency_billing_code'),'code_types',(SELECT count(*) FROM financial.source WHERE snapshot_id="+str(snapshot)+" AND source_table='lu_agency_billing_code_type'),'native_profiles',(SELECT count(*) FROM financial.preparation_profiles),'native_cells',(SELECT count(*) FROM financial.preparation_cells),'quickbooks_jobs',(SELECT count(*) FROM financial.quickbooks_jobs),'planner_runs',(SELECT count(*) FROM planner.runs))"))
paths=['summaryProposal_quickbooks.php','includes/class/class.agencyBillingCode.php','includes/class/class.proposal.php','report_quickbooksInvoiceExport.php','edit_agency.php']
report={'read_only':True,'source_repository_head':subprocess.check_output(['git','-C',str(ROOT/'../doamanager'),'rev-parse','HEAD'],text=True).strip(),'source_hashes':{p:hashlib.sha256((ROOT/'../doamanager'/p).read_bytes()).hexdigest()for p in paths},'counts':counts,'campaign':campaign,'assignment_count':len(ids),'matched_source_records':plan['Plan']['Actual Rows'],'samples_ms':[t['Execution Time']for t in trials],'median_ms':plan['Execution Time'],'indexes':sorted(set(indexes)),'narrow_lookup_ms':narrow['Execution Time'],'narrow_indexes':sorted(set(narrow_indexes)),'batch_lookup_not_per_row_or_column':True,'local_samples_not_production_guarantees':True}
out=ROOT/'tmp/preparation-qa';out.mkdir(exist_ok=True)
(out/'performance.json').write_text(json.dumps(report,indent=2)+'\n');private=out/'private-plan.json';private.write_text(json.dumps(plan,indent=2)+'\n');private.chmod(0o600)
(ROOT/'tmp/preparation-main-campaign.json').write_text(json.dumps({'campaign_id':campaign}))
print(json.dumps({k:v for k,v in report.items()if k not in ['source_hashes','campaign']}))
