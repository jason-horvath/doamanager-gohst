#!/usr/bin/env python3
"""Verify Grid Wizard parity, workbook artifacts and connected workflows in a disposable database."""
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
 with tempfile.TemporaryDirectory(prefix='campaign-grid-',dir=ROOT/'tmp')as directory:
  private=Path(directory)
  env=os.environ.copy();env.update(APP_ENV_KEY='development',DB_HOST='127.0.0.1',DB_PORT=port,DB_USER=settings['POSTGRES_USER'],DB_PASSWORD=settings['POSTGRES_PASSWORD'],SESSION_STORE='file',SESSION_FILE_PATH=str(private/'sessions'),RATE_LIMIT_ENABLED='false')
  for mode in ['real']:
   name='doamanager_slice_test_'+secrets.token_hex(5);server=None
   env['DB_NAME']=name;env['DOA_TEST_DATABASE_DSN']='postgresql://'+quote(settings['POSTGRES_USER'],safe='')+':'+quote(settings['POSTGRES_PASSWORD'],safe='')+'@127.0.0.1:'+port+'/'+name+'?sslmode=disable'
   dbcmd('createdb -U "$POSTGRES_USER" "$1"',name)
   try:
    campaign=29624
    env['DOA_MEDIA_CAMPAIGN']=str(campaign)
    expected=private/'expected.json'
    expected.write_text('{}')
    env['DOA_MEDIA_EXPECTED']=str(expected)
    columns={}
    for line in mysql("SET SESSION TRANSACTION READ ONLY;SELECT JSON_OBJECT('table',TABLE_NAME,'name',COLUMN_NAME,'type',COLUMN_TYPE) FROM information_schema.columns WHERE TABLE_SCHEMA='doa_manager' AND TABLE_NAME IN("+','.join("'"+t+"'" for t in TABLES)+") ORDER BY TABLE_NAME,ORDINAL_POSITION;").splitlines():
     c=json.loads(line);columns.setdefault(c.pop('table'),[]).append(c)
    header={'kind':'header','version':5,'source':'doa_manager','captured_at':datetime.now(timezone.utc).isoformat(),'columns':columns}
    query=["SET SESSION TRANSACTION READ ONLY;START TRANSACTION WITH CONSISTENT SNAPSHOT;","SELECT CONVERT(0x"+json.dumps(header).encode().hex()+" USING utf8mb4);"]
    for table in TABLES:
     names=[c['name'] for c in columns[table]]
     if not all(re.fullmatch(r'[A-Za-z_][A-Za-z0-9_]*',n) for n in names):raise RuntimeError('Unsafe source schema')
     fields=','.join("'"+n+"',`"+n+'`' for n in names)
     if table=='proposal':where=f'id IN({campaign},50,29631,28536)'
     elif table in ['flight_date','proposal_billboard','proposal_market','proposal_contact','vendorResponse','rfp_draft','availability','proposal_ad_types','proposal_locations']:where=f'proposalId IN({campaign},50,29631,28536)'
     elif table=='billboard':where=f'id IN(SELECT billboardId FROM proposal_billboard WHERE proposalId IN({campaign},50,29631,28536)) OR id IN(SELECT billboardId FROM availability WHERE proposalId=28536)'
     elif table=='availability':where='proposalId=28536'
     elif table=='document':
      scope=f'id IN(SELECT billboardId FROM proposal_billboard WHERE proposalId IN({campaign},50,29631,28536)) OR id IN(SELECT billboardId FROM availability WHERE proposalId=28536)'
      where=' OR '.join('id IN(SELECT '+column+' FROM billboard WHERE '+scope+')'for column in ['imageId','locationImageId','detailImgId','oneSheetId','customSpecsheetId'])
     elif table in ['company','contacts','users','lu_proposalstatus','lu_jobstatus','lu_advertisingtype','lu_market','plu_states','location_lists']:where='true'
     else:where='false' 
     occurrence=",'source_id',ROW_NUMBER() OVER()" if table in ['proposal_contact','company_default_contact','proposal_ad_types'] else ''
     query.append("SELECT JSON_OBJECT('kind','row','table','"+table+"'"+occurrence+",'data',JSON_OBJECT("+fields+")) FROM `"+table+"` WHERE "+where+";")
     query.append("SELECT JSON_OBJECT('kind','table_end','table','"+table+"','count',COUNT(*)) FROM `"+table+"` WHERE "+where+";")
    query.append("SELECT JSON_OBJECT('kind','complete');ROLLBACK;")
    fixture=private/'base.ndjson'
    with os.fdopen(os.open(fixture,os.O_CREAT|os.O_EXCL|os.O_WRONLY,0o600),'w')as f:f.write(mysql('\n'.join(query)))
    print(run(['go','run','./cmd/migrate','run'],env),flush=True)
    print(run(['go','run','./cmd/legacy','import','-file',str(fixture)],env),flush=True)
    run(['go','run','./cmd/legacy','import-pdf-directions','-file','.local/campaign-pdf-directions.json'],env)
    # A fresh complete cohort includes every referenced shipping/target location;
    # the production archive separately retains all 1.48 million original rows.
    from export_grid_source import TABLES as grid_tables
    grid_columns={}
    for line in mysql("SET SESSION TRANSACTION READ ONLY;SELECT JSON_OBJECT('table',TABLE_NAME,'name',COLUMN_NAME,'type',COLUMN_TYPE) FROM information_schema.columns WHERE TABLE_SCHEMA='doa_manager' AND TABLE_NAME IN("+','.join("'"+t+"'"for t in grid_tables)+") ORDER BY TABLE_NAME,ORDINAL_POSITION;").splitlines():
     column=json.loads(line);grid_columns.setdefault(column.pop('table'),[]).append(column)
    grid_header={'kind':'header','version':1,'source':'doa_manager_grid','captured_at':datetime.now(timezone.utc).isoformat(),'columns':grid_columns}
    grid_queries=['SET SESSION TRANSACTION READ ONLY;START TRANSACTION WITH CONSISTENT SNAPSHOT;',"SELECT CONVERT(0x"+json.dumps(grid_header).encode().hex()+" USING utf8mb4);"]
    board_scope=f'id IN(SELECT billboardId FROM proposal_billboard WHERE proposalId IN({campaign},50,29631,28536)) OR id IN(SELECT billboardId FROM availability WHERE proposalId=28536)'
    for table in grid_tables:
     fields=','.join("'"+x['name']+"',`"+x['name']+"`"for x in grid_columns[table]);where='true'
     if table=='location':where='id IN(SELECT shipToLocationId FROM billboard WHERE '+board_scope+') OR locationListId IN(SELECT locationListId FROM proposal_locations WHERE proposalId IN('+str(campaign)+',50,29631,28536))'
     if table=='billboard_tab_data':where='billboardId IN(SELECT id FROM billboard WHERE '+board_scope+')'
     if table in ['proposal_tab','proposal_spreadsheet','proposalCustomFields']:where='proposalId IN('+str(campaign)+',50,29631,28536)'
     grid_queries.append("SELECT JSON_OBJECT('kind','row','table','"+table+"','data',JSON_OBJECT("+fields+")) FROM `"+table+"` WHERE "+where+" ORDER BY id;")
     grid_queries.append("SELECT JSON_OBJECT('kind','table_end','table','"+table+"','count',COUNT(*)) FROM `"+table+"` WHERE "+where+";")
    grid_queries.append("SELECT JSON_OBJECT('kind','complete');ROLLBACK;")
    grid_fixture=private/'grid-source.ndjson';grid_fixture.write_text(mysql('\n'.join(grid_queries)));grid_fixture.chmod(0o600)
    print(run(['go','run','./cmd/legacy','import-grid','-file',str(grid_fixture)],env),flush=True)
    history=private/'image-history.ndjson'
    run(['python3','scripts/export_image_history.py','--out',str(history)],env)
    run(['go','run','./cmd/legacy','import-image-history','-file',str(history)],env)
    flights=private/'flights.ndjson'
    flight_tables=['flight_date','creative','content_group','creative_dimensions','billboard_pop','dynamic_content','conflicting_ads','lu_periodtypes','lu_dynamicContentType','lu_font','lu_alignment','lu_overflow','data_connection']
    flight_columns={}
    for line in mysql("SET SESSION TRANSACTION READ ONLY;SELECT JSON_OBJECT('table',TABLE_NAME,'name',COLUMN_NAME,'type',COLUMN_TYPE) FROM information_schema.columns WHERE TABLE_SCHEMA='doa_manager' AND TABLE_NAME IN("+','.join("'"+t+"'"for t in flight_tables)+") ORDER BY TABLE_NAME,ORDINAL_POSITION;").splitlines():
     column=json.loads(line);flight_columns.setdefault(column.pop('table'),[]).append(column)
    flight_header={'kind':'header','version':1,'source':'doa_manager_flights','captured_at':datetime.now(timezone.utc).isoformat(),'columns':flight_columns}
    flight_query=['SET SESSION TRANSACTION READ ONLY;START TRANSACTION WITH CONSISTENT SNAPSHOT;',"SELECT CONVERT(0x"+json.dumps(flight_header).encode().hex()+" USING utf8mb4);"]
    for table in flight_tables:
     fields=','.join("'"+x['name']+"',`"+x['name']+"`"for x in flight_columns[table])
     where=f'proposalId={campaign}'if table=='billboard_pop'else(f'proposalId={campaign} OR id IN(SELECT flightDateId FROM billboard_pop WHERE proposalId={campaign})'if table=='flight_date'else'false')
     flight_query.append("SELECT JSON_OBJECT('kind','row','table','"+table+"','data',JSON_OBJECT("+fields+")) FROM `"+table+"` WHERE "+where+";")
     flight_query.append("SELECT JSON_OBJECT('kind','table_end','table','"+table+"','count',COUNT(*)) FROM `"+table+"` WHERE "+where+";")
    flight_query.append("SELECT JSON_OBJECT('kind','complete');ROLLBACK;")
    flights.write_text(mysql('\n'.join(flight_query)));flights.chmod(0o600)
    run(['go','run','./cmd/legacy','import-flights','-file',str(flights)],env)
    # Independently execute audited PHP SELECT projections in a read-only source transaction.
    projections=json.loads(subprocess.check_output(['php','scripts/trace_grid_sql.php',str(ROOT.parent/'doamanager'),str(campaign)],text=True))
    source_expected={}
    for kind in ['proposal_media','proposal_spreadsheet']:
     sql=projections[kind].replace(':proposal_id',str(campaign))
     labels=re.findall(r'AS `([^`]+)`',sql)
     encoded=','.join("'"+h.replace("'","''")+"',r.`"+h+"`" for h in labels)
     result=mysql('SET SESSION TRANSACTION READ ONLY;START TRANSACTION WITH CONSISTENT SNAPSHOT;SELECT JSON_OBJECT('+encoded+') FROM('+sql+')r;ROLLBACK;')
     source_expected[kind]=[json.loads(line)for line in result.splitlines()]
    alternate=json.loads(subprocess.check_output(['php','scripts/trace_grid_sql.php',str(ROOT.parent/'doamanager'),'28536'],text=True))['proposal_spreadsheet'].replace(':proposal_id','28536')
    labels=re.findall(r'AS `([^`]+)`',alternate);encoded=','.join("'"+h.replace("'","''")+"',r.`"+h+"`"for h in labels)
    result=mysql('SET SESSION TRANSACTION READ ONLY;START TRANSACTION WITH CONSISTENT SNAPSHOT;SELECT JSON_OBJECT('+encoded+') FROM('+alternate+')r;ROLLBACK;')
    source_expected['availability_28536']=[json.loads(line)for line in result.splitlines()]
    expected.write_text(json.dumps(source_expected))
    env['DOA_GRID_EXPECTED']=str(expected)
    env['GRID_ASSET_ROOT']=str(private/'grid-artifacts')
    template=private/'template.xlsx'
    run([str(ROOT/'.local/contract-tools/bin/python'),'-c',"import openpyxl,sys;w=openpyxl.Workbook();s=w.active;s.title='Template';s.append(['Unit Number','Rate','Zip','Read','Formula']);s.append(['example',0,'00000','RHR','=B2*2']);w.create_sheet('Notes')['A1']='Retain this sheet';w.save(sys.argv[1])",str(template)],env)
    env['DOA_GRID_TEMPLATE']=str(template)
    env.update(DOA_BROWSER_STAFF_EMAIL='media-verification@example.invalid',DOA_BROWSER_STAFF_PASSWORD=secrets.token_urlsafe(24),DOA_ALLOW_GRID_MUTATIONS='1',CONTRACT_ASSET_ROOT=str(private/'contract-assets'),CAMPAIGN_PDF_ROOT=str(private/'pdf-artifacts'),ACTIVITY_ASSET_ROOT=str(ROOT.parent/'doamanager'))
    env['DOA_GRID_EVIDENCE_FILE']=str(private/'grid-evidence.json')
    run(['go','run','./cmd/admin','-email',env['DOA_BROWSER_STAFF_EMAIL'],'-first-name','Media','-last-name','Verification','-password-stdin'],env,input=env['DOA_BROWSER_STAFF_PASSWORD'])
    print(run(['go','test','-race','./app/migration','-run','^TestRealCampaignGrid$','-count=1','-v'],env),flush=True)
    with socket.socket()as sock:sock.bind(('127.0.0.1',0));web_port=sock.getsockname()[1]
    env.update(APP_ENV_KEY='production',APP_PORT=str(web_port),APP_URL=f'http://localhost:{web_port}',PLAYWRIGHT_BASE_URL=f'http://localhost:{web_port}')
    with(private/'server.log').open('w')as log:
     server=subprocess.Popen(['go','run','-buildvcs=false','./cmd/web'],env=env,stdout=log,stderr=log,start_new_session=True)
     for _ in range(300):
      try:
       with urlopen(env['APP_URL'],timeout=1):break
      except OSError:
       if server.poll()is not None:raise RuntimeError('Verification server stopped')
       time.sleep(.1)
     else:raise RuntimeError('Verification server not ready')
     print(run(['npx','playwright','test','tests/browser/campaign-grid.spec.ts'],env),flush=True)
    (ROOT/'.ai/project/migration/evidence/campaign-grid-reconciliation.json').write_text((private/'grid-evidence.json').read_text()+'\n')
    print('PASS: proposal grid source preservation and connected workflow verification.',flush=True)
   finally:
    if (private/'server.log').exists():
     (ROOT/'tmp/campaign-grid-qa').mkdir(parents=True,exist_ok=True)
     (ROOT/'tmp/campaign-grid-qa/test-server.log').write_text((private/'server.log').read_text())
    if server:
     try:os.killpg(server.pid,signal.SIGTERM);server.wait(timeout=10)
     except(ProcessLookupError,subprocess.TimeoutExpired):
      if server.poll()is None:os.killpg(server.pid,signal.SIGKILL);server.wait(timeout=5)
    dbcmd('dropdb -U "$POSTGRES_USER" --force "$1"',name)
    print('Removed disposable '+mode+' database.',flush=True)
if __name__=='__main__':main()
