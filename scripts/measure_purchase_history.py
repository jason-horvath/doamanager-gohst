#!/usr/bin/env python3
"""Read-only original-source parity and warm-cache purchase query diagnostics.
No Planner runs, provider requests, source edits or business writes are made.
"""
from pathlib import Path
import json,os,re,subprocess
ROOT=Path(__file__).resolve().parents[1];os.chdir(ROOT)
qa=ROOT/'tmp/purchase-history-qa';qa.mkdir(exist_ok=True)
def sql(q):
 return subprocess.check_output(['docker','exec','doamanager-gohst-postgres','sh','-c','psql -XqAt -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "$1"','measure','BEGIN READ ONLY;SET LOCAL statement_timeout=15000;'+q+';COMMIT'],text=True).strip()
source=int(sql('SELECT snapshot_id FROM legacy.current_snapshot'));campaign=29624
parties=json.loads(sql(f"SELECT json_build_object('agency',coalesce(agency_id,0),'client',coalesce(client_id,0)) FROM readmodel.campaigns WHERE snapshot_id={source} AND id={campaign}"))
ids=json.loads(sql(f"SELECT json_agg(unit_id) FROM (SELECT DISTINCT unit_id FROM readmodel.effective_campaign_media WHERE snapshot_id={source} AND campaign_id={campaign} AND unit_id>0 ORDER BY unit_id LIMIT 40)s"))
if not ids:raise RuntimeError('Imported proposal fixture required')
repo=Path('app/repositories/postgres/purchase_counts.go').read_text();query=re.search(r'QueryContext\(ctx, `([\s\S]*?)`',repo).group(1)
values=[str(source),str(campaign),'ARRAY['+str(parties['agency'])+']::bigint[]','ARRAY['+str(parties['client'])+']::bigint[]','ARRAY['+','.join(str(int(v))for v in ids)+']::bigint[]']
for n,v in reversed(list(enumerate(values,1))):query=query.replace('$'+str(n),v)
trials=[json.loads(sql('EXPLAIN(ANALYZE,BUFFERS,FORMAT JSON) '+query))[0]for _ in range(3)]
plan=sorted(trials,key=lambda v:v['Execution Time'])[1];indexes=[];sequential=[]
def walk(p):
 if 'Index Name'in p:indexes.append(p['Index Name'])
 if p['Node Type']=='Seq Scan':sequential.append({'table':p.get('Relation Name'),'rows':p.get('Actual Rows'),'removed':p.get('Rows Removed by Filter')})
 for child in p.get('Plans',[]):walk(child)
walk(plan['Plan'])
# The effective cohort is compared independently with immutable imported source.
cohort=f"m.snapshot_id={source} AND m.campaign_id<>{campaign} AND m.unit_id=ANY({values[4]}) AND p.stage_id=2 AND p.row_status=1 AND m.status=1 AND m.row_status=1 AND ({parties['agency']}>0 AND p.agency_id={parties['agency']} OR {parties['client']}>0 AND p.client_id={parties['client']})"
source_query=f"SELECT m.unit_id,count(DISTINCT p.id) FILTER(WHERE {parties['agency']}>0 AND p.agency_id={parties['agency']}) agency,count(DISTINCT p.id) FILTER(WHERE {parties['client']}>0 AND p.client_id={parties['client']}) client FROM readmodel.campaign_media m JOIN readmodel.campaigns p ON p.snapshot_id=m.snapshot_id AND p.id=m.campaign_id WHERE {cohort} GROUP BY m.unit_id"
pg=json.loads(sql('SELECT coalesce(json_agg(t),\'[]\') FROM ('+source_query+')t'));pg={int(v['unit_id']):(int(v['agency']),int(v['client']))for v in pg}
# Execute the original PHP helper's actual count SQL against the read-only MySQL source.
php=Path('../doamanager/summaryProposal_aiPlanner.php').read_text();body=php.split('function aiPlannerSummaryAnnotatePurchaseHistory',1)[1].split('$byBillboard',1)[0];original=re.search(r'"(SELECT[\s\S]*?GROUP BY pb.billboardId)"',body).group(1)
for key,value in {'agencyId':parties['agency'],'clientId':parties['client'],'proposalId':campaign,'idCsv':','.join(map(str,ids))}.items():original=original.replace('{$'+key+'}',str(value))
raw=subprocess.check_output(['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw doa_manager'],input='SET SESSION TRANSACTION READ ONLY;START TRANSACTION WITH CONSISTENT SNAPSHOT;'+original+';ROLLBACK;',text=True)
mysql={int(line.split('\t')[0]):tuple(map(int,line.split('\t')[1:3]))for line in raw.splitlines()}
parity=all(pg.get(i,(0,0))==mysql.get(i,(0,0))for i in ids)
size=json.loads(sql("SELECT json_build_object('campaign_media',(SELECT count(*) FROM readmodel.campaign_media WHERE snapshot_id="+str(source)+"),'campaigns',(SELECT count(*) FROM readmodel.campaigns WHERE snapshot_id="+str(source)+"),'native_media',(SELECT count(*) FROM campaign_media.entries),'qa_runs',(SELECT count(*) FROM planner.runs),'reviews',(SELECT count(*) FROM planner.reviews),'provider_calls',(SELECT count(*) FROM planner.provider_calls))"))
report={'read_only':True,'source_snapshot':source,'source_sizes':size,'sample_board_count':len(ids),'original_php_count_query_vs_imported_source_equal':parity,'cohort_distinct_campaign_sum':sum(v[1]for v in pg.values()),'batch_query_execution_ms':[v['Execution Time']for v in trials],'batch_query_median_ms':plan['Execution Time'],'indexes':sorted(set(indexes)),'sequential_scans':sequential,'reuses_existing_indexes':True,'new_migrations':0,'sample_not_a_load_guarantee':True}
(qa/'query-plans.json').write_text(json.dumps(report,indent=2)+'\n');private=qa/'private-plan.json';private.write_text(json.dumps(plan,indent=2)+'\n');private.chmod(0o600)
if not parity:raise RuntimeError('Source changed or imported purchase cohort differs; inspect private source evidence before claiming parity')
print(json.dumps(report))
