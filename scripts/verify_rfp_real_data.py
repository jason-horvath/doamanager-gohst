#!/usr/bin/env python3
"""RFP business commands and browser checks using real MySQL rows in an isolated DB."""
import json,os,re,secrets,signal,socket,subprocess,tempfile,time
from datetime import datetime,timezone
from pathlib import Path
from urllib.parse import quote
from urllib.request import urlopen
ROOT=Path(__file__).resolve().parents[1];os.chdir(ROOT)
CONTAINER='doamanager-gohst-postgres'
contacts_only=os.environ.get('DOA_CONTACTS_ONLY')=='1'
notes_only=os.environ.get('DOA_VENDOR_NOTES_ONLY')=='1'
coverage_only=os.environ.get('DOA_COVERAGE_ONLY')=='1'
def mysql(sql):
 return subprocess.check_output(['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw --quick --default-character-set=utf8mb4 doa_manager'],input=sql,text=True)
selection_sql="""SET SESSION TRANSACTION READ ONLY;SET SESSION MAX_EXECUTION_TIME=30000;
SELECT JSON_OBJECT('campaign',p.id,'company',b.companyId,'unit',b.id,'contact',ct.id,'foreign_unit',(SELECT id FROM billboard WHERE companyId<>b.companyId AND rowStatus=1 LIMIT 1),'other_contact',(SELECT id FROM contacts WHERE companyId<>b.companyId AND status=1 AND rowStatus=1 LIMIT 1))
FROM proposal p JOIN proposal_market pm ON pm.proposalId=p.id JOIN billboard b ON (b.marketId=pm.marketId OR b.cbsaId=pm.marketId) AND b.status=1 AND b.rowStatus=1 JOIN company co ON co.id=b.companyId AND co.companyTypeId=3 AND co.status=1 AND co.rowStatus=1 JOIN contacts ct ON ct.companyId=co.id AND ct.status=1 AND ct.rowStatus=1 AND ct.email LIKE '%@%.%' LEFT JOIN company agency ON agency.id=p.agencyId
WHERE p.status IN(1,6,7) AND p.rowStatus=1 AND IFNULL(p.hideFromVendors,0)=0 AND p.startDate<>'0000-00-00' AND p.endDate>=p.startDate
AND(IFNULL(agency.discountAgency,0)=0 OR co.discountAgency=1)
AND(p.strength NOT IN('A','B','C') OR b.strength='' OR b.strength IS NULL OR(p.strength='A' AND b.strength='A') OR(p.strength='B' AND b.strength IN('A','B')) OR(p.strength='C' AND b.strength IN('A','B','C')))
AND NOT EXISTS(SELECT 1 FROM proposal_billboard_blacklist x WHERE x.proposalId=p.id AND x.billboardId=b.id)
AND(NOT EXISTS(SELECT 1 FROM proposal_ad_types a WHERE a.proposalId=p.id) OR EXISTS(SELECT 1 FROM proposal_ad_types a WHERE a.proposalId=p.id AND a.advertisingTypeId=b.typeId))
AND NOT EXISTS(SELECT 1 FROM availability a WHERE a.proposalId=p.id AND a.billboardId=b.id AND a.rowStatus=1)
LIMIT 1;
"""
selection=None
for candidate in mysql("SET SESSION TRANSACTION READ ONLY;SELECT id FROM proposal WHERE status IN(1,6,7) AND rowStatus=1 AND IFNULL(hideFromVendors,0)=0 AND startDate<>'0000-00-00' AND endDate>=startDate ORDER BY id DESC LIMIT 30;").splitlines():
 raw=mysql(selection_sql.replace("WHERE p.status IN(1,6,7)","WHERE p.id="+str(int(candidate))+" AND p.status IN(1,6,7)"))
 if raw.strip():selection=json.loads(raw);break
if selection is None:raise RuntimeError("No eligible actual-source campaign/unit/contact sample")
settings=dict(v.split('=',1) for v in json.loads(subprocess.check_output(['docker','inspect',CONTAINER,'--format','{{json .Config.Env}}'],text=True)) if '=' in v)
tables=['company','contacts','billboard','plu_states','lu_advertisingtype','lu_market','proposal','flight_date','proposal_billboard','proposal_billboard_details','proposal_billboard_blacklist','lu_proposalstatus','lu_jobstatus','products','users','proposal_market','lu_cancellation_clause','lu_billingTypes','lu_billingTimes','lu_coveragetype','proposal_locations','location_lists','activity_feed_event','activity_feed_notification','activity_notification_preference','document','insertion_order','proposal_pop','activity','proposal_contact','company_default_contact','vendorResponse','rfp_draft','availability','proposal_ad_types']
columns={}
for row in mysql("SET SESSION TRANSACTION READ ONLY;SELECT JSON_OBJECT('table',TABLE_NAME,'name',COLUMN_NAME,'type',COLUMN_TYPE) FROM information_schema.columns WHERE TABLE_SCHEMA='doa_manager' AND TABLE_NAME IN("+','.join("'"+t+"'" for t in tables)+") ORDER BY TABLE_NAME,ORDINAL_POSITION;").splitlines():
 column=json.loads(row);columns.setdefault(column.pop('table'),[]).append(column)
header={'kind':'header','version':5,'source':'doa_manager','captured_at':datetime.now(timezone.utc).isoformat(),'columns':columns}

expected_sql="""SET SESSION TRANSACTION READ ONLY;
SELECT coalesce(JSON_ARRAYAGG(b.id),JSON_ARRAY()) FROM billboard b JOIN company co ON co.id=b.companyId JOIN proposal p ON p.id=CAMPAIGN_ID
WHERE b.companyId=VENDOR_ID AND b.rowStatus=1 AND co.rowStatus=1 AND co.status=1
AND(b.status=1 OR EXISTS(SELECT 1 FROM availability a WHERE a.proposalId=p.id AND a.billboardId=b.id AND a.rowStatus=1))
AND EXISTS(SELECT 1 FROM proposal_market pm WHERE pm.proposalId=p.id AND(pm.marketId=b.marketId OR pm.marketId=b.cbsaId))
AND(NOT EXISTS(SELECT 1 FROM proposal_ad_types pat JOIN lu_advertisingtype at ON at.id=pat.advertisingTypeId AND at.rowStatus=1 WHERE pat.proposalId=p.id) OR EXISTS(SELECT 1 FROM proposal_ad_types pat JOIN lu_advertisingtype at ON at.id=pat.advertisingTypeId AND at.rowStatus=1 WHERE pat.proposalId=p.id AND pat.advertisingTypeId=b.typeId))
AND(coalesce(p.strength,'') NOT IN('A','B','C') OR coalesce(b.strength,'')='' OR(p.strength='A' AND b.strength='A') OR(p.strength='B' AND b.strength IN('A','B')) OR(p.strength='C' AND b.strength IN('A','B','C')))
AND NOT EXISTS(SELECT 1 FROM proposal_billboard_blacklist x WHERE x.proposalId=p.id AND x.billboardId=b.id);
"""
header['fixture_expected_units']=json.loads(mysql(expected_sql.replace('CAMPAIGN_ID',str(int(selection['campaign']))).replace('VENDOR_ID',str(int(selection['company'])))))

campaign=int(selection['campaign']);company=int(selection['company']);foreign=int(selection['foreign_unit'])
filters={t:f'proposalId={campaign}' for t in ['flight_date','proposal_billboard','proposal_billboard_blacklist','proposal_market','proposal_locations','proposal_contact','vendorResponse','rfp_draft','availability','proposal_ad_types']}
filters.update(proposal=f'id={campaign}',billboard=f'companyId={company} OR id={foreign}',proposal_billboard_details='false',activity_feed_event='false',activity_feed_notification='false',activity_notification_preference='false',document='false',insertion_order='false',proposal_pop='false',activity='false')
if notes_only:filters['proposal']=f'id IN({campaign},29414)'
if coverage_only:
 filters['proposal']=f'id IN({campaign},28536)'
 filters['billboard']='true'
 for t in ['flight_date','proposal_billboard','proposal_billboard_blacklist','proposal_market','proposal_locations','proposal_contact','vendorResponse','rfp_draft','availability','proposal_ad_types']:filters[t]=f'proposalId IN({campaign},28536)'
if contacts_only:
 filters['billboard']='true'
 contacts_expected_sql="""SET SESSION TRANSACTION READ ONLY;
 SELECT coalesce(JSON_ARRAYAGG(v.companyId),JSON_ARRAY()) FROM(
 SELECT DISTINCT b.companyId FROM billboard b JOIN company co ON co.id=b.companyId JOIN proposal p ON p.id=CAMPAIGN_ID
 WHERE b.status=1 AND b.rowStatus=1 AND co.companyTypeId=3 AND co.status=1 AND co.rowStatus=1
 AND(NOT EXISTS(SELECT 1 FROM proposal_market m WHERE m.proposalId=p.id) OR EXISTS(SELECT 1 FROM proposal_market m WHERE m.proposalId=p.id AND(m.marketId=b.marketId OR m.marketId=b.cbsaId)))
 AND(NOT EXISTS(SELECT 1 FROM proposal_ad_types atp JOIN lu_advertisingtype at ON at.id=atp.advertisingTypeId AND at.rowStatus=1 WHERE atp.proposalId=p.id) OR EXISTS(SELECT 1 FROM proposal_ad_types atp JOIN lu_advertisingtype at ON at.id=atp.advertisingTypeId AND at.rowStatus=1 WHERE atp.proposalId=p.id AND atp.advertisingTypeId=b.typeId))
 AND(coalesce(p.strength,'') NOT IN('A','B','C') OR b.strength IS NULL OR b.strength='' OR(p.strength='A' AND b.strength='A') OR(p.strength='B' AND b.strength IN('A','B')) OR(p.strength='C' AND b.strength IN('A','B','C')))
 AND(coalesce((SELECT discountAgency FROM company WHERE id=p.agencyId),0)=0 OR co.discountAgency=1)
 AND(NOT EXISTS(SELECT 1 FROM proposal_billboard_blacklist x WHERE x.proposalId=p.id AND x.billboardId=b.id) OR EXISTS(SELECT 1 FROM proposal_billboard pb WHERE pb.proposalId=p.id AND pb.billboardId=b.id AND pb.rowStatus=1 AND pb.status=1))
 )v;
 """
 header['fixture_expected_contact_vendors']=json.loads(mysql(contacts_expected_sql.replace('CAMPAIGN_ID',str(campaign))))
name='doamanager_slice_test_'+secrets.token_hex(5);server=None

def dbcmd(command,database=None):subprocess.run(['docker','exec',CONTAINER,'sh','-c',command,'verify',database or name],capture_output=True,check=True)
def run(command,env,**kwargs):
 p=subprocess.run(command,env=env,text=True,capture_output=True,**kwargs)
 if p.returncode:
  output=p.stdout+p.stderr
  for k,v in env.items():
   if 'PASSWORD' in k and v:output=output.replace(v,'[redacted]')
  output=re.sub(r'([?&]token=)[A-Za-z0-9_-]+',r'\1[redacted]',output)
  raise RuntimeError('Verification failed: '+' '.join(command)+'\n'+output)
 return p.stdout
with tempfile.TemporaryDirectory(prefix='rfp-real-',dir=ROOT/'tmp') as private:
 private=Path(private);fixture=private/'source.ndjson';query=["SET SESSION TRANSACTION ISOLATION LEVEL REPEATABLE READ;SET SESSION TRANSACTION READ ONLY;SET SESSION time_zone='+00:00';START TRANSACTION WITH CONSISTENT SNAPSHOT;"]
 query.append("SELECT CONVERT(0x"+json.dumps(header).encode().hex()+" USING utf8mb4);")
 for table in tables:
  columns=[c['name'] for c in header['columns'][table]]
  if not all(re.fullmatch(r'[A-Za-z_][A-Za-z0-9_]*',c) for c in columns):raise RuntimeError('Unsafe source schema')
  fields=','.join("'"+c+"',`"+c+'`' for c in columns);order=','.join('`'+c+'`' for c in columns);where=filters.get(table,'true')
  source_id=",'source_id',ROW_NUMBER() OVER(ORDER BY "+order+")" if table in ['proposal_contact','company_default_contact','proposal_ad_types'] else ''
  query.append("SELECT JSON_OBJECT('kind','row','table','"+table+"'"+source_id+",'data',JSON_OBJECT("+fields+")) FROM `"+table+"` WHERE ("+where+") ORDER BY "+order+";")
  query.append("SELECT JSON_OBJECT('kind','table_end','table','"+table+"','count',count(*)) FROM `"+table+"` WHERE ("+where+");")
 query.append("SELECT JSON_OBJECT('kind','complete');ROLLBACK;")
 with os.fdopen(os.open(fixture,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600),'w')as out:
  p=subprocess.run(['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw --quick --default-character-set=utf8mb4 doa_manager'],input='\n'.join(query),text=True,stdout=out,stderr=subprocess.PIPE)
  if p.returncode:raise RuntimeError('Private source fixture export failed')
 port=subprocess.check_output(['docker','port',CONTAINER,'5432/tcp'],text=True).splitlines()[0].rsplit(':',1)[1]
 env=os.environ.copy();env.update(APP_ENV_KEY='development',DB_HOST='127.0.0.1',DB_PORT=port,DB_USER=settings['POSTGRES_USER'],DB_PASSWORD=settings['POSTGRES_PASSWORD'],DB_NAME=name,SESSION_STORE='file',SESSION_FILE_PATH=str(private/'sessions'),RATE_LIMIT_ENABLED='false',DOA_RFP_FIXTURE=str(fixture),DOA_BROWSER_STAFF_EMAIL='rfp-verification@example.invalid',DOA_BROWSER_STAFF_PASSWORD=secrets.token_urlsafe(24),DOA_RFP_VENDOR_PASSWORD=secrets.token_urlsafe(24),DOA_ALLOW_RFP_MUTATIONS='1')
 env['DOA_TEST_DATABASE_DSN']='postgresql://'+quote(settings['POSTGRES_USER'],safe='')+':'+quote(settings['POSTGRES_PASSWORD'],safe='')+'@127.0.0.1:'+port+'/'+name+'?sslmode=disable'
 for k,v in selection.items():env['DOA_RFP_'+k.upper()]=str(v)
 dbcmd('createdb -U "$POSTGRES_USER" "$1"')
 try:
  if contacts_only:
   edge_name='doamanager_slice_test_'+secrets.token_hex(5)
   edge_env=env.copy();edge_env['DB_NAME']=edge_name;edge_env['DOA_TEST_DATABASE_DSN']=env['DOA_TEST_DATABASE_DSN'].replace('/'+name+'?', '/'+edge_name+'?')
   dbcmd('createdb -U "$POSTGRES_USER" "$1"',edge_name)
   try:print(run(['go','test','-race','./app/migration','-run','^TestSnapshotImportReconciliationAndDirectory$','-count=1','-v'],edge_env),flush=True)
   finally:dbcmd('dropdb -U "$POSTGRES_USER" --force "$1"',edge_name)
  run(['go','run','./cmd/migrate','run'],env);run(['go','run','./cmd/legacy','import','-file',str(fixture)],env)
  if coverage_only:
   coverage_export=ROOT/'.local/rfp-coverage-index.ndjson'
   if not coverage_export.exists():run(['python3','scripts/export_rfp_coverage.py','--out',str(coverage_export)],env)
   print(run(['go','run','./cmd/legacy','import-coverage','-file',str(coverage_export)],env),flush=True)
   env['DOA_ALLOW_COVERAGE_MUTATIONS']='1';env['DOA_COVERAGE_EVIDENCE']=str(private/'coverage-evidence.json')
   expected=private/'coverage-php.json'
   expected.write_text(run(['php','scripts/characterize_rfp_coverage.php',str(ROOT.parent/'doamanager'),'28536'],env))
   source_expected=json.loads(expected.read_text())
   board_sql=expected_sql.replace("coalesce(JSON_ARRAYAGG(b.id),JSON_ARRAY())", "coalesce(JSON_ARRAYAGG(JSON_OBJECT('id',b.id,'company',b.companyId,'available',(SELECT a.available FROM availability a WHERE a.proposalId=p.id AND a.billboardId=b.id AND a.rowStatus=1 ORDER BY a.id DESC LIMIT 1),'evidence',(SELECT a.id FROM availability a WHERE a.proposalId=p.id AND a.billboardId=b.id AND a.rowStatus=1 ORDER BY a.id DESC LIMIT 1))),JSON_ARRAY())")
   board_sql=board_sql.replace('b.companyId=VENDOR_ID', 'co.companyTypeId=3 AND b.companyId IN(SELECT DISTINCT companyId FROM email_queue WHERE proposalId=28536 AND emailTypeId=1)').replace('CAMPAIGN_ID','28536')
   source_expected['canonical_boards']=json.loads(mysql(board_sql))
   expected.write_text(json.dumps(source_expected))
   env['DOA_COVERAGE_EXPECTED']=str(expected)
  if notes_only:
   note_export=private/'vendor-notes.ndjson'
   print(run(['go','run','./cmd/legacy','export-vendor-notes','-out',str(note_export)],env),flush=True)
   print(run(['go','run','./cmd/legacy','import-vendor-notes','-file',str(note_export)],env),flush=True)
   env['DOA_VENDOR_NOTE_EXPORT']=str(note_export)
   env['DOA_ALLOW_VENDOR_NOTE_MUTATIONS']='1'
   env['DOA_VENDOR_NOTE_EVIDENCE']=str(private/'vendor-note-evidence.json')
   expected=private/'expected-notes.json'
   expected.write_text(mysql("SET SESSION TRANSACTION READ ONLY;SELECT coalesce(JSON_ARRAYAGG(n.id),JSON_ARRAY()) FROM proposal_vendor_note n JOIN company c ON c.id=n.vendorId WHERE c.rowStatus=1 AND n.proposalId=29414;"))
   env['DOA_VENDOR_NOTE_EXPECTED']=str(expected)
  run(['go','run','./cmd/admin','-email',env['DOA_BROWSER_STAFF_EMAIL'],'-first-name','RFP','-last-name','Verification','-password-stdin'],env,input=env['DOA_BROWSER_STAFF_PASSWORD'])
  if coverage_only:
   print(run(['go','test','-race','./app/migration','-run','^TestRealRFPCoverageSource$','-count=1','-v'],env),flush=True)
  env['DOA_ALLOW_CONTACT_MUTATIONS']='1' if contacts_only else '0'
  env['DOA_CONTACT_EVIDENCE_FILE']=str(private/'contact-evidence.json')
  print(run(['go','test','-race','./app/migration','-run','^TestRealCampaignContacts$' if contacts_only else '^TestRealRFPWorkflow$','-count=1','-v'],env),flush=True)
  if coverage_only:
   print(run(['go','test','-race','./app/migration','-run','^TestRealRFPCoverageNative$','-count=1','-v'],env),flush=True)
   (ROOT/'.ai/project/migration/evidence/rfp-coverage-reconciliation.json').write_text((private/'coverage-evidence.json').read_text()+'\n')
  if notes_only:
   print(run(['go','test','-race','./app/migration','-run','^TestRealVendorNotes$','-count=1','-v'],env),flush=True)
   (ROOT/'.ai/project/migration/evidence/vendor-notes-reconciliation.json').write_text((private/'vendor-note-evidence.json').read_text()+'\n')
  with socket.socket()as sock:sock.bind(('127.0.0.1',0));app_port=sock.getsockname()[1]
  env.update(APP_ENV_KEY='production',APP_PORT=str(app_port),APP_URL=f'http://localhost:{app_port}',PLAYWRIGHT_BASE_URL=f'http://localhost:{app_port}')
  env['DOA_RFP_VENDOR_EMAIL']=subprocess.check_output(['docker','exec',CONTAINER,'sh','-c','psql -X -q -t -A -U "$POSTGRES_USER" -d "$1" -c "$2"','verify',name,f'SELECT lower(trim(email)) FROM crm.contacts WHERE id={int(selection["contact"])}'],text=True).strip()
  with (private/'server.log').open('w')as log:
   server=subprocess.Popen(['go','run','./cmd/web'],env=env,stdout=log,stderr=log,start_new_session=True)
   for _ in range(400):
    try:
     with urlopen(env['APP_URL'],timeout=1):break
    except OSError:
     if server.poll() is not None:raise RuntimeError('Verification web server stopped')
     time.sleep(.1)
   else:raise RuntimeError('Verification server not ready')
   print(run(['npx','playwright','test',*(['tests/browser/vendor-notes.spec.ts','tests/browser/upload-area.spec.ts','tests/browser/rfp.spec.ts'] if notes_only else ['tests/browser/rfp-coverage.spec.ts','tests/browser/rfp.spec.ts'] if coverage_only else ['tests/browser/campaign-contacts.spec.ts' if contacts_only else 'tests/browser/rfp.spec.ts'])],env),flush=True)
  if contacts_only:
   evidence=json.loads((private/'contact-evidence.json').read_text());evidence['browser_checks']='passed';evidence['race_enabled_edge_checks']='passed';evidence['mutations']='disposable database only';(ROOT/'.ai/project/migration/evidence/campaign-contacts-reconciliation.json').write_text(json.dumps(evidence,indent=2)+'\n')
  print('PASS: campaign Contacts defaults, roles, creation, RFP revision conflicts and browser checks.' if contacts_only else 'PASS: legacy recipients, eligible availability, exact rates, drafts, submission locks, company/campaign boundaries and historical preservation.',flush=True)
 finally:
  if (notes_only or coverage_only) and (private/'server.log').exists():
   qa=ROOT/('tmp/rfp-coverage-qa' if coverage_only else 'tmp/vendor-notes-qa');qa.mkdir(parents=True,exist_ok=True);(qa/'test-server.log').write_text((private/'server.log').read_text())
  if server:
   try:os.killpg(server.pid,signal.SIGTERM);server.wait(timeout=15)
   except(ProcessLookupError,subprocess.TimeoutExpired):
    if server.poll() is None:os.killpg(server.pid,signal.SIGKILL);server.wait(timeout=5)
  dbcmd('dropdb -U "$POSTGRES_USER" --force "$1"');print('Removed disposable RFP database, private fixture, credentials and sessions.',flush=True)
