#!/usr/bin/env python3
"""Reconcile all geography data and compare original spatial behavior read-only."""
import os,re,json,subprocess,tempfile,time,hashlib
from urllib.request import urlopen
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
def main():
 os.chdir(ROOT);env=os.environ.copy();login=(ROOT/'tmp/admin-login.txt').read_text();env.update(DOA_GEOGRAPHY_SOURCE='1',PLAYWRIGHT_BASE_URL=env.get('PLAYWRIGHT_BASE_URL','http://localhost:62389'),DOA_BROWSER_STAFF_EMAIL=re.search(r'Email:\s*(\S+)',login)[1],DOA_BROWSER_STAFF_PASSWORD=re.search(r'Password:\s*(\S+)',login)[1])
 source=dict(v.split('=',1)for v in json.loads(subprocess.check_output(['docker','inspect','multi-host-doamanager-mysql-1','--format','{{json .Config.Env}}'],text=True))if '='in v);env['DOA_SOURCE_MAP_PASSWORD']=source['MYSQL_ROOT_PASSWORD'];env['DOA_SOURCE_MAP_PORT']=subprocess.check_output(['docker','port','multi-host-doamanager-mysql-1','3306/tcp'],text=True).splitlines()[0].rsplit(':',1)[1]
 with tempfile.TemporaryDirectory(prefix='geography-source-',dir=ROOT/'tmp')as folder:
  oracle=json.loads(subprocess.check_output(['php','-d','zend.exception_ignore_args=1','scripts/characterize_geography.php',str(ROOT.parent/'doamanager')],env=env));path=Path(folder)/'oracle.json';path.write_text(json.dumps(oracle));path.chmod(0o600);env['DOA_GEOGRAPHY_ORACLE']=str(path)
  query="""BEGIN READ ONLY;
 SELECT jsonb_build_object('snapshot_id',s.id,'digest',s.digest,'captured_at',s.captured_at,'source_counts',s.counts,'native_counts',(SELECT jsonb_object_agg(source_table,n)FROM(SELECT source_table,count(*)n FROM geodata.records WHERE snapshot_id=s.id GROUP BY 1)c),'versions',(SELECT jsonb_agg(v ORDER BY dataset_id,kind) FROM(SELECT dataset_id,kind,count(*)areas,sum(octet_length(ST_AsBinary(shape,CASE shape_order WHEN 0 THEN 'XDR' ELSE 'NDR' END)))full_wkb_bytes,count(*)FILTER(WHERE NOT valid)invalid,count(*)FILTER(WHERE encode(sha256(ST_AsBinary(shape,CASE shape_order WHEN 0 THEN 'XDR' ELSE 'NDR' END)),'hex')<>shape_sha256)byte_mismatches FROM geodata.records WHERE snapshot_id=s.id AND source_table='geo_area' GROUP BY 1,2)v),'published_dataset',p.dataset_id) FROM geodata.snapshots s JOIN geodata.publication p ON p.snapshot_id=s.id;
 ROLLBACK;"""
  result=subprocess.check_output(['docker','exec','-i','doamanager-gohst-postgres','sh','-c','exec psql -X -qAt -U "$POSTGRES_USER" -d "$POSTGRES_DB"'],input=query,text=True);reconciliation=json.loads(result);assert reconciliation['source_counts']==reconciliation['native_counts'];assert all(v['byte_mismatches']==0 for v in reconciliation['versions'])
  with(ROOT/'.local/geography-source.ndjson.gz').open('rb')as archive:assert hashlib.file_digest(archive,'sha256').hexdigest()==reconciliation['digest']
  for _ in range(300):
   try:
    with urlopen(env['PLAYWRIGHT_BASE_URL']+'/auth/login',timeout=1):break
   except OSError:time.sleep(.1)
  else:raise RuntimeError('Preview unavailable after waiting for its rebuild')
  subprocess.run(['npx','playwright','test','tests/browser/geography-source.spec.ts'],env=env,check=True)
  evidence=json.loads((ROOT/'tmp/geography-source-qa/evidence.json').read_text());evidence['reconciliation']=reconciliation;evidence['source_access']='Original AreaRepository invoked under a read-only consistent MySQL transaction; all 12 tables retained; no source/provider writes.'
  (ROOT/'.ai/project/migration/evidence/planner-geography-verification.json').write_text(json.dumps(evidence,indent=2)+'\n');print(json.dumps({'all_tables_reconciled':len(reconciliation['native_counts']),'full_shape_bytes_reconciled':sum(v['full_wkb_bytes']for v in reconciliation['versions']),'published_dataset':reconciliation['published_dataset']}))
if __name__=='__main__':main()
