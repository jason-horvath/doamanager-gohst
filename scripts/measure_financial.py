#!/usr/bin/env python3
"""Read-only indexed financial projection diagnostics; private plans stay in tmp/."""
import json,re,subprocess
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
def sql(query):
 return subprocess.check_output(['docker','exec','doamanager-gohst-postgres','sh','-c','psql -XqAt -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "$1"','measure','BEGIN READ ONLY;SET LOCAL statement_timeout=15000;'+query+';COMMIT'],cwd=ROOT,text=True).strip()
source=int(sql('SELECT snapshot_id FROM financial.import'))
campaign=int(sql('SELECT campaign_id FROM financial.observations WHERE snapshot_id='+str(source)+' AND campaign_id IS NOT NULL GROUP BY campaign_id ORDER BY count(*) DESC,campaign_id LIMIT 1'))
text=(ROOT/'app/repositories/postgres/financial.go').read_text()
columns=re.search(r'const financialColumns = `([^`]+)`',text).group(1)
active=re.search(r'const active = `([^`]+)`',text).group(1)
queries=re.findall(r'tx.QueryContext\(ctx, active\+`([^`]+)`',text)
fact_match=re.search(r'tx.QueryContext\(ctx, active\+`SELECT `\+financialColumns\+`([^`]+)`',text)
facts='SELECT '+columns+fact_match.group(1)
plans={};summary={}
for label,c,q in [('proposal_evidence',campaign,facts),('proposal_identity_conflicts',campaign,queries[1]),('global_evidence',0,facts)]:
 # The first SQL expression includes a Go string concatenation around columns.
 query=(active+q).replace('$2',str(source)).replace('$1',str(c))
 samples=[json.loads(sql('EXPLAIN(ANALYZE,BUFFERS,FORMAT JSON) '+query))[0]for _ in range(3)]
 plan=sorted(samples,key=lambda v:v['Execution Time'])[1];indexes=set();scans=[]
 def walk(p):
  if 'Index Name'in p:indexes.add(p['Index Name'])
  if p['Node Type']=='Seq Scan':scans.append({'table':p.get('Relation Name'),'rows':p.get('Actual Rows'),'removed':p.get('Rows Removed by Filter')})
  for child in p.get('Plans',[]):walk(child)
 walk(plan['Plan']);plans[label]=plan;summary[label]={'samples_ms':[v['Execution Time']for v in samples],'median_ms':plan['Execution Time'],'indexes':sorted(indexes),'sequential_scans':scans}
counts=json.loads(sql("SELECT json_build_object('financial_snapshot',(SELECT snapshot_id FROM financial.import),'campaign_snapshot',(SELECT snapshot_id FROM legacy.current_snapshot),'relationships',(SELECT count(*) FROM financial.relationships WHERE snapshot_id="+str(source)+"),'exports',(SELECT count(*) FROM financial.source WHERE snapshot_id="+str(source)+" AND source_table='quickbooks_export'),'observations',(SELECT count(*) FROM financial.observations WHERE snapshot_id="+str(source)+"),'statement_batches',(SELECT count(*) FROM financial.statement_batches),'quickbooks_jobs',(SELECT count(*) FROM financial.quickbooks_jobs),'planner_runs',(SELECT count(*) FROM planner.runs),'planner_reviews',(SELECT count(*) FROM planner.reviews),'provider_calls',(SELECT count(*) FROM planner.provider_calls),'native_media',(SELECT count(*) FROM campaign_media.entries))"))
report={'read_only':True,'counts':counts,'queries':summary,'batch_scalar_reads_no_raw_payload_parsing':True,'local_samples_not_production_latency_guarantees':True}
out=ROOT/'tmp/financial-qa';out.mkdir(exist_ok=True)
for name,data in [('performance.json',report),('private-plans.json',plans)]:
 path=out/name;path.write_text(json.dumps(data,indent=2)+'\n');path.chmod(0o600)
print(json.dumps(report))
