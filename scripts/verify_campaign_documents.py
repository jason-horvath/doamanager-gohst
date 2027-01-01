#!/usr/bin/env python3
"""Verify Documents using full source preservation and actual PHP predicates in disposable databases."""
import json,os,re,secrets,signal,socket,subprocess,tempfile,time
from datetime import datetime,timezone
from pathlib import Path
from urllib.parse import quote
from urllib.request import urlopen

ROOT=Path(__file__).resolve().parents[1]
CONTAINER='doamanager-gohst-postgres'
TABLES=['company','contacts','billboard','plu_states','lu_advertisingtype','lu_market','proposal','flight_date','proposal_billboard','proposal_billboard_details','proposal_billboard_blacklist','lu_proposalstatus','lu_jobstatus','products','users','proposal_market','lu_cancellation_clause','lu_billingTypes','lu_billingTimes','lu_coveragetype','proposal_locations','location_lists','activity_feed_event','activity_feed_notification','activity_notification_preference','document','insertion_order','proposal_pop','activity','proposal_contact','company_default_contact','vendorResponse','rfp_draft','availability','proposal_ad_types']

def main():
 os.chdir(ROOT)
 def mysql(query):
  return subprocess.check_output(['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw --quick --default-character-set=utf8mb4 doa_manager'],input=query,text=True)
 settings=dict(v.split('=',1) for v in json.loads(subprocess.check_output(['docker','inspect',CONTAINER,'--format','{{json .Config.Env}}'],text=True)) if '=' in v)
 port=subprocess.check_output(['docker','port',CONTAINER,'5432/tcp'],text=True).splitlines()[0].rsplit(':',1)[1]
 def run(command,env,**kwargs):
  p=subprocess.run(command,env=env,text=True,capture_output=True,**kwargs)
  if p.returncode:
   message=p.stdout+p.stderr
   for k,v in env.items():
    if 'PASSWORD' in k and v:message=message.replace(v,'[redacted]')
   raise RuntimeError('Verification failed: '+' '.join(command)+'\n'+message)
  return p.stdout
 def dbcmd(command,name):
  subprocess.run(['docker','exec',CONTAINER,'sh','-c',command,'verify',name],check=True,capture_output=True)
 (ROOT/'tmp').mkdir(exist_ok=True)
 with tempfile.TemporaryDirectory(prefix='campaign-documents-',dir=ROOT/'tmp')as directory:
  private=Path(directory)
  env=os.environ.copy();env.update(APP_ENV_KEY='development',DB_HOST='127.0.0.1',DB_PORT=port,DB_USER=settings['POSTGRES_USER'],DB_PASSWORD=settings['POSTGRES_PASSWORD'],SESSION_STORE='file',SESSION_FILE_PATH=str(private/'sessions'),RATE_LIMIT_ENABLED='false')
  for mode in ['real']:
   name='doamanager_slice_test_'+secrets.token_hex(5);server=None
   env['DB_NAME']=name;env['DOA_TEST_DATABASE_DSN']='postgresql://'+quote(settings['POSTGRES_USER'],safe='')+':'+quote(settings['POSTGRES_PASSWORD'],safe='')+'@127.0.0.1:'+port+'/'+name+'?sslmode=disable'
   dbcmd('createdb -U "$POSTGRES_USER" "$1"',name)
   try:
    campaign=29624
    env['DOA_DOCUMENTS_CAMPAIGN']=str(campaign)
    expected=private/'expected.json'
    expected.write_text(subprocess.check_output(['php','-d','short_open_tag=1','scripts/characterize_documents.php',str(ROOT.parent/'doamanager')],text=True))
    env['DOA_DOCUMENT_EXPECTED']=str(expected)
    columns={}
    for line in mysql("SET SESSION TRANSACTION READ ONLY;SELECT JSON_OBJECT('table',TABLE_NAME,'name',COLUMN_NAME,'type',COLUMN_TYPE) FROM information_schema.columns WHERE TABLE_SCHEMA='doa_manager' AND TABLE_NAME IN("+','.join("'"+t+"'" for t in TABLES)+") ORDER BY TABLE_NAME,ORDINAL_POSITION;").splitlines():
     c=json.loads(line);columns.setdefault(c.pop('table'),[]).append(c)
    header={'kind':'header','version':5,'source':'doa_manager','captured_at':datetime.now(timezone.utc).isoformat(),'columns':columns}
    query=["SET SESSION TRANSACTION READ ONLY;START TRANSACTION WITH CONSISTENT SNAPSHOT;","SELECT CONVERT(0x"+json.dumps(header).encode().hex()+" USING utf8mb4);"]
    for table in TABLES:
     names=[c['name'] for c in columns[table]]
     if not all(re.fullmatch(r'[A-Za-z_][A-Za-z0-9_]*',n) for n in names):raise RuntimeError('Unsafe source schema')
     fields=','.join("'"+n+"',`"+n+'`' for n in names)
     if table=='proposal':where=f'id IN({campaign},50,29631,15577)'
     elif table in ['flight_date','proposal_billboard','proposal_market','proposal_contact','vendorResponse','rfp_draft','availability','proposal_ad_types']:where=f'proposalId IN({campaign},50,29631,15577)'
     elif table=='billboard':where=f'id IN(SELECT billboardId FROM proposal_billboard WHERE proposalId IN({campaign},50,29631,15577))'
     elif table=='document':where=f'id IN(SELECT documentId FROM billboard_pop WHERE proposalId IN({campaign},50,29631,15577))'
     elif table in ['company','contacts','users','lu_proposalstatus','lu_jobstatus','lu_advertisingtype','lu_market','plu_states']:where='true'
     else:where='false' 
     occurrence=",'source_id',ROW_NUMBER() OVER()" if table in ['proposal_contact','company_default_contact','proposal_ad_types'] else ''
     query.append("SELECT JSON_OBJECT('kind','row','table','"+table+"'"+occurrence+",'data',JSON_OBJECT("+fields+")) FROM `"+table+"` WHERE "+where+";")
     query.append("SELECT JSON_OBJECT('kind','table_end','table','"+table+"','count',COUNT(*)) FROM `"+table+"` WHERE "+where+";")
    query.append("SELECT JSON_OBJECT('kind','complete');ROLLBACK;")
    fixture=private/'base.ndjson'
    with os.fdopen(os.open(fixture,os.O_CREAT|os.O_EXCL|os.O_WRONLY,0o600),'w')as f:f.write(mysql('\n'.join(query)))
    print(run(['go','run','./cmd/migrate','run'],env),flush=True)
    print(run(['go','run','./cmd/legacy','import','-file',str(fixture)],env),flush=True)
    notes=private/'flights.ndjson'
    print(run(['go','run','./cmd/legacy','export-flights','-out',str(notes)],env),flush=True)
    print(run(['go','run','./cmd/legacy','import-flights','-file',str(notes)],env),flush=True)
    contracts=private/'contracts.ndjson'
    print(run(['go','run','./cmd/legacy','export-contracts','-out',str(contracts)],env),flush=True)
    print(run(['go','run','./cmd/legacy','import-contracts','-file',str(contracts)],env),flush=True)
    documents=Path(os.environ.get('DOA_DOCUMENT_EXPORT',str(ROOT/'.local/documents-source.ndjson')))
    if not documents.is_file():
     documents=private/'documents.ndjson'
     print(run(['go','run','./cmd/legacy','export-documents','-out',str(documents)],env),flush=True)
    print(run(['go','run','./cmd/legacy','import-documents','-file',str(documents)],env),flush=True)
    env.update(DOA_BROWSER_STAFF_EMAIL='documents-verification@example.invalid',DOA_BROWSER_STAFF_PASSWORD=secrets.token_urlsafe(24),DOA_BROWSER_VENDOR_PASSWORD=secrets.token_urlsafe(24),DOA_ALLOW_DOCUMENT_MUTATIONS='1',CONTRACT_ASSET_ROOT=str(private/'contract-assets'),ACTIVITY_ASSET_ROOT=str(ROOT.parent/'doamanager'))
    env['DOA_DOCUMENT_EVIDENCE_FILE']=str(private/'document-evidence.json')
    run(['go','run','./cmd/admin','-email',env['DOA_BROWSER_STAFF_EMAIL'],'-first-name','Documents','-last-name','Verification','-password-stdin'],env,input=env['DOA_BROWSER_STAFF_PASSWORD'])
    print(run(['go','test','-race','./app/migration','-run','^TestRealCampaignDocuments$','-count=1','-v'],env),flush=True)
    evidence=json.loads((private/'document-evidence.json').read_text())
    env['DOA_DOCUMENT_PARTY']=str(evidence['vendor_id'])
    env['DOA_DOCUMENT_REQUEST']=str(evidence['request_id'])
    env['DOA_BROWSER_VENDOR_EMAIL']='documents-vendor@example.invalid'
    with socket.socket()as sock:sock.bind(('127.0.0.1',0));web_port=sock.getsockname()[1]
    env.update(APP_ENV_KEY='production',APP_PORT=str(web_port),APP_URL=f'http://localhost:{web_port}',PLAYWRIGHT_BASE_URL=f'http://localhost:{web_port}')
    with(private/'server.log').open('w')as log:
     server=subprocess.Popen(['go','run','./cmd/web'],env=env,stdout=log,stderr=log,start_new_session=True)
     for _ in range(300):
      try:
       with urlopen(env['APP_URL'],timeout=1):break
      except OSError:
       if server.poll()is not None:raise RuntimeError('Verification server stopped')
       time.sleep(.1)
     else:raise RuntimeError('Verification server not ready')
     print(run(['npx','playwright','test','tests/browser/campaign-documents.spec.ts'],env),flush=True)
    (ROOT/'.ai/project/migration/evidence/campaign-documents-reconciliation.json').write_text((private/'document-evidence.json').read_text()+'\n')
    print('PASS: document source preservation and connected workflow verification.',flush=True)
   finally:
    if (private/'server.log').exists():
     (ROOT/'tmp/documents-qa').mkdir(parents=True,exist_ok=True)
     (ROOT/'tmp/documents-qa/test-server.log').write_text((private/'server.log').read_text())
    if server:
     try:os.killpg(server.pid,signal.SIGTERM);server.wait(timeout=10)
     except(ProcessLookupError,subprocess.TimeoutExpired):
      if server.poll()is None:os.killpg(server.pid,signal.SIGKILL);server.wait(timeout=5)
    dbcmd('dropdb -U "$POSTGRES_USER" --force "$1"',name)
    print('Removed disposable '+mode+' database.',flush=True)
if __name__=='__main__':main()
