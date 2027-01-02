#!/usr/bin/env python3
"""Exercise vendor onboarding against verbatim real legacy contacts in a disposable DB."""
import json,os,re,secrets,signal,socket,subprocess,tempfile,time
from pathlib import Path
from urllib.parse import quote
from urllib.request import urlopen
ROOT=Path(__file__).resolve().parents[1];os.chdir(ROOT)
CONTAINER='doamanager-gohst-postgres'
settings=dict(v.split('=',1) for v in json.loads(subprocess.check_output(['docker','inspect',CONTAINER,'--format','{{json .Config.Env}}'],text=True)) if '=' in v)
def sql(query,database=None):
 p=subprocess.run(['docker','exec','-i',CONTAINER,'sh','-c','psql -X -q -t -A -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$1"','verify',database or settings['POSTGRES_DB']],input=query,text=True,capture_output=True,check=True);return p.stdout.strip()
def dbcmd(command,name):subprocess.run(['docker','exec',CONTAINER,'sh','-c',command,'verify',name],capture_output=True,check=True)
def run(command,env,**kwargs):
 p=subprocess.run(command,env=env,text=True,capture_output=True,**kwargs)
 if p.returncode:
  output=re.sub(r'(name="csrf_token" value=")[^"]+',r'\1[redacted]',p.stdout+p.stderr)
  for key,value in env.items():
   if 'PASSWORD' in key and value:output=output.replace(value,'[redacted]')
  output=re.sub(r'([?&]token=)[A-Za-z0-9_-]+',r'\1[redacted]',output)
  raise RuntimeError('Verification command failed: '+' '.join(command)+'\n'+output)
 return p.stdout
# Select an actual duplicate email across different active vendor companies plus another vendor contact.
selection=json.loads(sql("""WITH candidates AS(SELECT ct.id,ct.company_id,lower(trim(ct.email)) email FROM crm.contacts ct JOIN crm.companies c ON c.id=ct.company_id WHERE ct.business_status=1 AND NOT ct.is_deleted AND c.type_id=3 AND c.business_status=1 AND NOT c.is_deleted AND ct.email LIKE '%@%.%' AND NOT EXISTS(SELECT 1 FROM users u WHERE lower(trim(u.email))=lower(trim(ct.email)))), chosen AS(SELECT email FROM candidates GROUP BY email HAVING count(DISTINCT company_id)>1 ORDER BY count(*) DESC,email LIMIT 1),a AS(SELECT * FROM candidates WHERE email=(SELECT email FROM chosen) ORDER BY id LIMIT 1),b AS(SELECT * FROM candidates WHERE email=(SELECT email FROM chosen) AND company_id<>(SELECT company_id FROM a) ORDER BY id LIMIT 1),c AS(SELECT * FROM candidates WHERE email<>(SELECT email FROM chosen) AND company_id NOT IN(SELECT company_id FROM a UNION SELECT company_id FROM b) ORDER BY id LIMIT 1) SELECT json_build_object('contact_a',(SELECT id FROM a),'company_a',(SELECT company_id FROM a),'contact_b',(SELECT id FROM b),'company_b',(SELECT company_id FROM b),'contact_c',(SELECT id FROM c),'company_c',(SELECT company_id FROM c))"""))
if any(v is None for v in selection.values()):raise RuntimeError('Real duplicate-email vendor sample unavailable')
snapshot=int(sql('SELECT snapshot_id FROM legacy.current_snapshot'))
header=json.loads(sql(f'SELECT metadata FROM legacy.snapshots WHERE id={snapshot}'))
tables=['company','contacts','billboard','plu_states','lu_advertisingtype','lu_market','proposal','flight_date','proposal_billboard','proposal_billboard_details','proposal_billboard_blacklist','lu_proposalstatus','lu_jobstatus','products','users','proposal_market','lu_cancellation_clause','lu_billingTypes','lu_billingTimes','lu_coveragetype','proposal_locations','location_lists','activity_feed_event','activity_feed_notification','activity_notification_preference','document','insertion_order','proposal_pop','activity']
# These regression fixtures deliberately exercise the supported version-4 subset.
header['version']=4
header['columns']={table:header['columns'][table] for table in tables}
companies=','.join(str(selection['company_'+k]) for k in 'abc')
name='doamanager_slice_test_'+secrets.token_hex(5);server=None
with tempfile.TemporaryDirectory(prefix='vendor-real-',dir=ROOT/'tmp') as private:
 private=Path(private);fixture=private/'source.ndjson'
 with os.fdopen(os.open(fixture,os.O_CREAT|os.O_EXCL|os.O_WRONLY,0o600),'w') as f:
  f.write(json.dumps(header)+'\n')
  for table in tables:
   condition='true' if table in ('company','contacts','users','plu_states','lu_market','lu_advertisingtype') else (f"(data->>'companyId')::bigint IN({companies})" if table=='billboard' else 'false')
   raw=sql(f"SELECT json_build_object('kind','row','table','{table}','data',data) FROM legacy.records WHERE snapshot_id={snapshot} AND source_table='{table}' AND {condition} ORDER BY source_id")
   rows=raw.splitlines() if raw else []
   for row in rows:f.write(row+'\n')
   f.write(json.dumps({'kind':'table_end','table':table,'count':len(rows)})+'\n')
  f.write(json.dumps({'kind':'complete'})+'\n')
 env=os.environ.copy();port=subprocess.check_output(['docker','port',CONTAINER,'5432/tcp'],text=True).splitlines()[0].rsplit(':',1)[1]
 env.update(APP_ENV_KEY='development',DB_HOST='127.0.0.1',DB_PORT=port,DB_USER=settings['POSTGRES_USER'],DB_PASSWORD=settings['POSTGRES_PASSWORD'],DB_NAME=name,SESSION_STORE='file',SESSION_FILE_PATH=str(private/'sessions'),RATE_LIMIT_ENABLED='false')
 env['DOA_TEST_DATABASE_DSN']='postgresql://'+quote(settings['POSTGRES_USER'],safe='')+':'+quote(settings['POSTGRES_PASSWORD'],safe='')+'@127.0.0.1:'+port+'/'+name+'?sslmode=disable'
 for k,v in selection.items():env['DOA_VENDOR_'+k.upper()]=str(v)
 env.update(DOA_VENDOR_FIXTURE=str(fixture),DOA_BROWSER_STAFF_EMAIL='vendor-verification@example.invalid',DOA_BROWSER_STAFF_PASSWORD=secrets.token_urlsafe(24),DOA_VENDOR_INITIAL_PASSWORD=secrets.token_urlsafe(24),DOA_VENDOR_PASSWORD=secrets.token_urlsafe(24),DOA_ALLOW_VENDOR_MUTATIONS='1')
 dbcmd('createdb -U "$POSTGRES_USER" "$1"',name)
 try:
  run(['go','run','./cmd/migrate','run'],env)
  run(['go','run','./cmd/legacy','import','-file',str(fixture)],env)
  run(['go','run','./cmd/admin','-email',env['DOA_BROWSER_STAFF_EMAIL'],'-first-name','Vendor','-last-name','Verification','-password-stdin'],env,input=env['DOA_BROWSER_STAFF_PASSWORD'])
  print(run(['go','test','-race','./app/migration','-run','^TestRealVendorAccess$','-count=1','-v'],env),flush=True)
  with socket.socket() as sock:sock.bind(('127.0.0.1',0));app_port=sock.getsockname()[1]
  env.update(APP_ENV_KEY='production',APP_PORT=str(app_port),APP_URL=f'http://localhost:{app_port}',PLAYWRIGHT_BASE_URL=f'http://localhost:{app_port}')
  # Verified credentials stay in process environment; no secrets are persisted or printed.
  env['DOA_VENDOR_EMAIL']=sql(f"SELECT lower(trim(email)) FROM crm.contacts WHERE id={selection['contact_a']}",name)
  with (private/'server.log').open('w') as log:
   server=subprocess.Popen(['go','run','./cmd/web'],env=env,stdout=log,stderr=log,start_new_session=True)
   for _ in range(400):
    try:
     with urlopen(env['APP_URL'],timeout=1):break
    except OSError:
     if server.poll() is not None:raise RuntimeError('Verification server exited')
     time.sleep(.1)
   else:raise RuntimeError('Verification server did not become ready')
   print(run(['npx','playwright','test','tests/browser/vendor-access.spec.ts'],env),flush=True)
  print('PASS: real duplicate-email contacts, explicit memberships, invitation safety, scoped accounts and self-service.',flush=True)
 finally:
  if server:
   try:os.killpg(server.pid,signal.SIGTERM);server.wait(timeout=15)
   except (ProcessLookupError,subprocess.TimeoutExpired):
    if server.poll() is None:os.killpg(server.pid,signal.SIGKILL);server.wait(timeout=5)
  dbcmd('dropdb -U "$POSTGRES_USER" --force "$1"',name)
  print('Removed disposable vendor database, source fixture, sessions and credentials.',flush=True)
