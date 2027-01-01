#!/usr/bin/env python3
"""Copy this project's development DB to host-backed storage, retaining the old container.

This avoids a full Docker VM disk without deleting any volumes/images or restarting
other applications. Credentials and the pg_dump stay in private ignored files.
"""
import json,os,subprocess,time
from pathlib import Path
root=Path(__file__).resolve().parents[1];os.chdir(root)
old='doamanager-gohst-postgres';new='doamanager-gohst-postgres-host'
info=json.loads(subprocess.check_output(['docker','inspect',old],text=True))[0]
env={v.split('=',1)[0]:v.split('=',1)[1] for v in info['Config']['Env'] if '=' in v}
private=root/'.local'/'postgres';private.mkdir(mode=0o700,exist_ok=True,parents=True)
if any(m.get('Type')=='bind' and m.get('Destination')=='/var/lib/postgresql/data' and Path(m.get('Source','')).resolve()==(private/'data').resolve() for m in info.get('Mounts',[])):
 print('Development PostgreSQL already uses the private host-backed data directory.');raise SystemExit(0)
settings=private/'container.env'
with os.fdopen(os.open(settings,os.O_WRONLY|os.O_CREAT|os.O_TRUNC,0o600),'w')as f:
 for k in ['POSTGRES_USER','POSTGRES_PASSWORD','POSTGRES_DB']:f.write(k+'='+env[k]+'\n')
dump=private/'before-rfp.dump'
try:
 if not dump.exists():
  with os.fdopen(os.open(dump,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600),'wb')as f:
   subprocess.run(['docker','exec',old,'sh','-c','exec pg_dump -U "$POSTGRES_USER" -d "$POSTGRES_DB" -Fc --no-owner --no-privileges'],stdout=f,check=True)
 print('Created private pre-RFP database backup.',flush=True)
 data=private/'data';data.mkdir(mode=0o700,exist_ok=True)
 subprocess.run(['docker','run','-d','--name',new,'--restart','unless-stopped','--env-file',str(settings),'-p','127.0.0.1:5559:5432','--mount','type=bind,source='+str(data)+',target=/var/lib/postgresql/data',info['Config']['Image']],capture_output=True,check=True)
 for _ in range(300):
  p=subprocess.run(['docker','exec',new,'sh','-c','pg_isready -h 127.0.0.1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"'],capture_output=True)
  if p.returncode==0:break
  time.sleep(.2)
 else:raise RuntimeError('Host-backed PostgreSQL did not become ready')
 with dump.open('rb')as f:
  subprocess.run(['docker','exec','-i',new,'sh','-c','exec pg_restore --no-owner --no-privileges -U "$POSTGRES_USER" -d "$POSTGRES_DB"'],stdin=f,stdout=subprocess.DEVNULL,check=True)
 for network in info['NetworkSettings']['Networks']:
  if network!='bridge':subprocess.run(['docker','network','connect','--alias','postgres','--alias',old,network,new],capture_output=True,check=True)
 print('Restored copy into host-backed storage.',flush=True)
 def verify(container):
  return subprocess.check_output(['docker','exec',container,'sh','-c','psql -X -q -t -A -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "SELECT (SELECT count(*) FROM legacy.records),(SELECT count(*) FROM crm.contacts),(SELECT count(*) FROM activity.events),(SELECT count(*) FROM users),(SELECT snapshot_id FROM legacy.current_snapshot)"'],text=True).strip()
 if verify(old)!=verify(new):raise RuntimeError('Database copy reconciliation failed; original remains running')
 subprocess.run(['docker','stop',old],capture_output=True,check=True)
 subprocess.run(['docker','rename',old,old+'-retained'],capture_output=True,check=True)
 subprocess.run(['docker','rename',new,old],capture_output=True,check=True)
 p=root/'.env';s=p.read_text();import re
 s=re.sub(r'(?m)^DB_PORT=.*$', 'DB_PORT=5559',s);p.write_text(s)
 print('Reconciled database copy. Development port is now 5559; original container and volume retained.',flush=True)
finally:
 settings.unlink(missing_ok=True)
