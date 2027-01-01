#!/usr/bin/env python3
"""Read-only local query-plan samples; no run creation, providers or business writes.

Use --campaign-id with an imported campaign that has a valid market anchor.
Three warm-cache trials per stage are diagnostics, not an API/load guarantee.
Only aggregates go to stdout; full plans remain private under ignored tmp/.
"""
from pathlib import Path
import argparse,json,os,re,statistics,subprocess

ROOT=Path(__file__).resolve().parents[1]
os.chdir(ROOT)
parser=argparse.ArgumentParser(description=__doc__)
parser.add_argument('--campaign-id',type=int,required=True)
parser.add_argument('--container',default='doamanager-gohst-postgres')
options=parser.parse_args()
if options.campaign_id<=0:parser.error('campaign-id must be positive')

def sql(q):
 p=subprocess.run(['docker','exec','-i',options.container,'sh','-c','psql -v ON_ERROR_STOP=1 -qAt -U "$POSTGRES_USER" -d "$POSTGRES_DB"'],input="BEGIN READ ONLY;SET LOCAL statement_timeout='25s';"+q+";ROLLBACK;",text=True,capture_output=True,check=True);return p.stdout.strip()
source=int(sql('SELECT snapshot_id FROM legacy.current_snapshot'))
campaign=options.campaign_id
origin=json.loads(sql("SELECT json_build_object('market',r.source_id,'latitude',(r.data->>'latitude')::numeric,'longitude',(r.data->>'longitude')::numeric) FROM legacy.records r JOIN readmodel.campaign_markets m ON m.snapshot_id=r.snapshot_id AND m.market_id=r.source_id WHERE r.snapshot_id="+str(source)+" AND r.source_table='lu_market' AND m.campaign_id="+str(campaign)+" AND nullif(r.data->>'latitude','')::numeric BETWEEN -90 AND 90 AND nullif(r.data->>'longitude','')::numeric BETWEEN -180 AND 180 AND NOT((r.data->>'latitude')::numeric=0 AND(r.data->>'longitude')::numeric=0) ORDER BY m.sort_order,r.source_id LIMIT 1"))
ids=json.loads(sql("SELECT coalesce(json_agg(DISTINCT unit_id),'[]') FROM readmodel.effective_campaign_media WHERE snapshot_id="+str(source)+" AND campaign_id="+str(campaign)+" AND row_status=1 AND unit_id>0"))
media=Path('app/repositories/postgres/campaign_media_candidates.go').read_text();repo=Path('app/repositories/postgres/planner_discovery.go').read_text()
quotes=re.search(r'const mediaQuotesCTE = `([\s\S]*?)`',media).group(1)
pool=re.search(r'const plannerDiscoveryPool = `([\s\S]*?)`',repo).group(1)
tail=re.search(r'query := mediaQuotesCTE \+ `([\s\S]*?)`',repo).group(1)
anchors=json.dumps([{'latitude':origin['latitude'],'longitude':origin['longitude']}],separators=(',',':'))
qa=Path('tmp/planner-discovery-qa');qa.mkdir(exist_ok=True);reports=[]
for label,radius,market in [('small_anchor',1,0),('wide_anchor',75,0),('wide_requested_market',75,origin['market'])]:
 scopeQuery=quotes+pool+' SELECT id FROM pool ORDER BY id';values=[str(campaign),str(source),"'"+anchors+"'::jsonb",str(radius*1609.344),str(market),'0','ARRAY['+','.join(str(int(i)) for i in ids)+']::bigint[]']
 for n,value in reversed(list(enumerate(values,1))):scopeQuery=scopeQuery.replace('$'+str(n),value)
 poolIDs=json.loads(sql("SELECT coalesce(json_agg(id),'[]'::json) FROM ("+scopeQuery+") found"))
 projection=quotes+tail;projectParams=[str(campaign),str(source),'ARRAY['+','.join(str(int(i)) for i in poolIDs)+']::bigint[]']
 for n,value in reversed(list(enumerate(projectParams,1))):projection=projection.replace('$'+str(n),value)
 stages=[]
 for stage,query in [('scope_ids',scopeQuery),('narrow_projection',projection)]:
  trials=[json.loads(sql("SET LOCAL jit=off;EXPLAIN(ANALYZE,BUFFERS,FORMAT JSON) "+query))[0]for _ in range(3)]
  plan=sorted(trials,key=lambda v:v['Execution Time'])[1]
  indexes=[];scans=[]
  def visit(p):
   if 'Index Name'in p:indexes.append(p['Index Name'])
   if p['Node Type']=='Seq Scan':scans.append({'relation':p.get('Relation Name'),'rows':p.get('Actual Rows'),'removed':p.get('Rows Removed by Filter')})
   for child in p.get('Plans',[]):visit(child)
  visit(plan['Plan']);stages.append({'stage':stage,'rows':plan['Plan']['Actual Rows'],'execution_ms':plan['Execution Time'],'execution_samples_ms':[v['Execution Time']for v in trials],'planning_ms':plan['Planning Time'],'indexes':sorted(set(indexes)),'spatial_index_used':'planner_inventory_nearby'in indexes,'sequential_scans':scans})
  private=qa/(label+'-'+stage+'-private.json');private.write_text(json.dumps(plan,indent=2)+'\n');private.chmod(0o600)
 reports.append({'case':label,'radius_miles':radius,'market_scope':market!=0,'stages':stages,'combined_execution_ms':round(sum(s['execution_ms'] for s in stages),3)})
report={'source_snapshot':source,'captured_baseline_ids':len(ids),'queries':reports,'read_only':True,'execution_ms_is_three_trial_stage_median':True,'sample_not_a_production_load_benchmark':True}
(qa/'query-plans.json').write_text(json.dumps(report,indent=2)+'\n')
# Equivalent pure flag extraction in a synthetic 1000-line immutable submission.
# This is deliberately separate from imported-data and end-to-end measurements.
base="WITH d AS MATERIALIZED(SELECT jsonb_agg(jsonb_build_object('unit_id',i,'forced_production',i%2=0)) body FROM generate_series(1,1000)i)"
queries={
 'prior_per_line_scan':base+" SELECT sum(CASE WHEN coalesce((SELECT x->>'forced_production' FROM jsonb_array_elements(d.body)x WHERE(x->>'unit_id')::bigint=i),'false')='true' THEN 1 ELSE 0 END) FROM d CROSS JOIN generate_series(1,1000)i",
 'per_submission_projection':base+",f AS MATERIALIZED(SELECT rfp.quote_forced_flags(body) flags FROM d) SELECT sum(CASE WHEN coalesce(f.flags->>i::text,'false')='true' THEN 1 ELSE 0 END) FROM f CROSS JOIN generate_series(1,1000)i"
}
flags={}
for key,query in queries.items():
 result=int(sql(query))
 if result!=500:raise RuntimeError('Equivalent flag projection failed')
 times=[json.loads(sql('SET LOCAL jit=off;EXPLAIN(ANALYZE,FORMAT JSON) '+query))[0]['Execution Time']for _ in range(3)]
 flags[key]={'matching_true_flags':result,'execution_ms':times,'median_execution_ms':statistics.median(times)}
benchmark={'case':'Synthetic 1000-line immutable submission; equivalent forced-production flags','results':flags,'median_ratio':round(flags['prior_per_line_scan']['median_execution_ms']/flags['per_submission_projection']['median_execution_ms'],2),'read_only':True,'not_an_end_to_end_quote_or_production_load_benchmark':True}
(qa/'native-flag-performance.json').write_text(json.dumps(benchmark,indent=2)+'\n')
print(json.dumps({'imported_query_samples':report,'synthetic_flag_expression':benchmark},indent=2))
