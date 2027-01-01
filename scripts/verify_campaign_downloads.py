#!/usr/bin/env python3
"""Verify Proposal downloads, specification PDFs, source parity and connected workflows in a disposable database."""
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
 with tempfile.TemporaryDirectory(prefix='campaign-download-',dir=ROOT/'tmp')as directory:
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
    expected_photos=mysql("SET SESSION TRANSACTION READ ONLY;SELECT JSON_OBJECT('entry_id',p.id,'board_id',b.id,'market_id',b.marketId,'market',m.dmaShort,'number',b.unitNumber,'assigned',b.imageId>0,'key',coalesce(d.document,'')) FROM proposal_billboard p JOIN billboard b ON b.id=p.billboardId LEFT JOIN document d ON d.id=b.imageId LEFT JOIN lu_market m ON m.id=b.marketId WHERE p.proposalId=29624 AND p.rowStatus=1 AND p.status=1 AND b.imageId>0 ORDER BY p.id;")
    spec_query="SET SESSION TRANSACTION READ ONLY;SELECT JSON_OBJECT('entry_id',p.id,'board_id',b.id,'market_id',b.marketId,'market',m.dmaShort,'number',b.unitNumber,'vendor',v.companyName,'type',at.content,'digital',at.isDigital,'height',b.height,'width',b.width,'bleed_height',b.bleedHeight,'bleed_width',b.bleedWidth,'pixel_height',b.adHeight,'pixel_width',b.adWidth,'shipping_id',b.shipToLocationId,'custom_id',b.customSpecsheetId,'shipping',CASE WHEN l.id IS NULL THEN 'Pending' ELSE TRIM(CONCAT_WS('\\n',l.locationName,l.address,TRIM(CONCAT(coalesce(l.city,''),', ',coalesce(st.abbreviation,''),' ',coalesce(l.zip,''))))) END) FROM proposal_billboard p JOIN billboard b ON b.id=p.billboardId AND b.rowStatus=1 LEFT JOIN lu_market m ON m.id=b.marketId LEFT JOIN company v ON v.id=b.companyId LEFT JOIN lu_advertisingtype at ON at.id=b.typeId LEFT JOIN location l ON l.id=b.shipToLocationId AND l.rowStatus=1 LEFT JOIN plu_states st ON st.id=l.state WHERE p.proposalId=29624 AND p.rowStatus=1 AND p.status=1 ORDER BY p.id;"
    expected_specs=mysql(spec_query)
    source_cases={'photos':[json.loads(x)for x in expected_photos.splitlines()],'specs':[json.loads(x)for x in expected_specs.splitlines()]}
    for cohort in [50,28536,29631]:
     for kind,query in [('photos',"SET SESSION TRANSACTION READ ONLY;SELECT JSON_OBJECT('entry_id',p.id,'board_id',b.id,'market_id',b.marketId,'market',m.dmaShort,'number',b.unitNumber,'assigned',b.imageId>0,'key',coalesce(d.document,'')) FROM proposal_billboard p JOIN billboard b ON b.id=p.billboardId LEFT JOIN document d ON d.id=b.imageId LEFT JOIN lu_market m ON m.id=b.marketId WHERE p.proposalId=29624 AND p.rowStatus=1 AND p.status=1 AND b.imageId>0 ORDER BY p.id;"),('specs',None)]:
      if query is None:
       # The same independent specification projection covers static/archived/other markets.
       query=spec_query
      source_cases[kind+'_'+str(cohort)]=[json.loads(x)for x in mysql(query.replace('p.proposalId=29624','p.proposalId='+str(cohort))).splitlines()]
    expected.write_text(json.dumps(source_cases))
    env['DOA_DOWNLOAD_EXPECTED']=str(expected)
    env['CAMPAIGN_DOWNLOAD_ROOT']=str(private/'downloads')
    env.update(DOA_BROWSER_STAFF_EMAIL='media-verification@example.invalid',DOA_BROWSER_STAFF_PASSWORD=secrets.token_urlsafe(24),DOA_ALLOW_DOWNLOAD_MUTATIONS='1',CONTRACT_ASSET_ROOT=str(private/'contract-assets'),CAMPAIGN_PDF_ROOT=str(private/'pdf-artifacts'),ACTIVITY_ASSET_ROOT=str(ROOT.parent/'doamanager'))
    env['DOA_DOWNLOAD_EVIDENCE_FILE']=str(private/'download-evidence.json')
    run(['go','run','./cmd/admin','-email',env['DOA_BROWSER_STAFF_EMAIL'],'-first-name','Media','-last-name','Verification','-password-stdin'],env,input=env['DOA_BROWSER_STAFF_PASSWORD'])
    print(run(['go','test','-race','./app/migration','-run','^TestRealCampaignDownloads$','-count=1','-v'],env),flush=True)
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
     print(run(['npx','playwright','test','tests/browser/campaign-downloads.spec.ts'],env),flush=True)
    (ROOT/'.ai/project/migration/evidence/campaign-download-browser.json').write_text((ROOT/'tmp/download-qa/browser-evidence.json').read_text()+'\n')
    (ROOT/'.ai/project/migration/evidence/campaign-download-reconciliation.json').write_text((private/'download-evidence.json').read_text()+'\n')
    print('PASS: proposal download source parity and connected workflow verification.',flush=True)
   finally:
    if (private/'server.log').exists():
     (ROOT/'tmp/campaign-download-qa').mkdir(parents=True,exist_ok=True)
     (ROOT/'tmp/campaign-download-qa/test-server.log').write_text((private/'server.log').read_text())
    if server:
     try:os.killpg(server.pid,signal.SIGTERM);server.wait(timeout=10)
     except(ProcessLookupError,subprocess.TimeoutExpired):
      if server.poll()is None:os.killpg(server.pid,signal.SIGKILL);server.wait(timeout=5)
    dbcmd('dropdb -U "$POSTGRES_USER" --force "$1"',name)
    print('Removed disposable '+mode+' database.',flush=True)
if __name__=='__main__':main()
