#!/usr/bin/env python3
"""Read-only coverage index; full email bodies/recipients are intentionally not read."""
import argparse,json,os,subprocess
from datetime import datetime,timezone
from pathlib import Path
p=argparse.ArgumentParser();p.add_argument('--out',required=True);a=p.parse_args()
def mysql(sql,**kwargs):
 return subprocess.run(['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw --quick --default-character-set=utf8mb4 doa_manager'],input=sql,text=True,check=True,**kwargs)
columns={}
for line in mysql("SET SESSION TRANSACTION READ ONLY;SELECT JSON_OBJECT('table',TABLE_NAME,'name',COLUMN_NAME,'type',COLUMN_TYPE) FROM information_schema.columns WHERE TABLE_SCHEMA='doa_manager' AND TABLE_NAME IN('location','location_lists','proposal_locations') ORDER BY TABLE_NAME,ORDINAL_POSITION;",capture_output=True).stdout.splitlines():
 c=json.loads(line);columns.setdefault(c.pop('table'),[]).append(c)
columns['rfp_queue_cohort']=[{'name':n,'type':'bigint'} for n in ['id','proposalId','companyId','queueRows','markedSentRows']]
header={'kind':'header','version':1,'source':'doa_manager_rfp_coverage','captured_at':datetime.now(timezone.utc).isoformat(),'columns':columns}
query=["SET SESSION TRANSACTION READ ONLY;SET SESSION time_zone='+00:00';START TRANSACTION WITH CONSISTENT SNAPSHOT;","SELECT CONVERT(0x"+json.dumps(header).encode().hex()+" USING utf8mb4);"]
queue="(SELECT min(id) id,proposalId,companyId,count(*) queueRows,sum(datetimeSent IS NOT NULL AND datetimeSent<>'0000-00-00 00:00:00') markedSentRows FROM email_queue WHERE emailTypeId=1 GROUP BY proposalId,companyId)"
for table in ['rfp_queue_cohort','location','location_lists','proposal_locations']:
 fields=','.join("'"+c['name']+"',`"+c['name']+'`' for c in columns[table])
 src=queue+' q' if table=='rfp_queue_cohort' else '`'+table+'`'
 query.append("SELECT JSON_OBJECT('kind','row','table','"+table+"','data',JSON_OBJECT("+fields+")) FROM "+src+" ORDER BY id;")
 query.append("SELECT JSON_OBJECT('kind','table_end','table','"+table+"','count',count(*)) FROM "+src+';')
query.append("SELECT JSON_OBJECT('kind','complete');ROLLBACK;")
path=Path(a.out);path.parent.mkdir(parents=True,exist_ok=True)
try:
 with os.fdopen(os.open(path,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600),'w') as out:mysql('\n'.join(query),stdout=out)
except BaseException:
 if path.exists():path.unlink()
 raise
print('Exported coverage cohort and complete location tables from one read-only snapshot.')
