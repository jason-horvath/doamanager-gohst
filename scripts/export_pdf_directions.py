#!/usr/bin/env python3
"""Complete read-only direction lookup used by campaign one-sheets."""
import argparse,json,os,re,subprocess
from datetime import datetime,timezone
p=argparse.ArgumentParser();p.add_argument('--out',required=True);a=p.parse_args()
def mysql(sql):return subprocess.check_output(['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw doa_manager'],input=sql,text=True)
cols=mysql("SET SESSION TRANSACTION READ ONLY;SELECT COLUMN_NAME FROM information_schema.columns WHERE TABLE_SCHEMA='doa_manager' AND TABLE_NAME='lu_direction' ORDER BY ORDINAL_POSITION;").splitlines();assert all(re.fullmatch('[A-Za-z_][A-Za-z_0-9]*',c) for c in cols)
fields=','.join("'"+c+"',`"+c+'`' for c in cols)
rows=[json.loads(s) for s in mysql("SET SESSION TRANSACTION READ ONLY;START TRANSACTION READ ONLY;SELECT JSON_OBJECT("+fields+") FROM lu_direction ORDER BY id;ROLLBACK;").splitlines()]
with os.fdopen(os.open(a.out,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600),'w')as f:json.dump({'source':'doa_manager.lu_direction','captured_at':datetime.now(timezone.utc).isoformat(),'count':len(rows),'rows':rows},f)
print('Exported '+str(len(rows))+' complete source direction rows.')
