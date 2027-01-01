#!/usr/bin/env python3
"""Capture complete excluded-location membership, read-only; never boot PHP."""
import argparse,gzip,json,subprocess,re,os
from datetime import datetime,timezone
from pathlib import Path
p=argparse.ArgumentParser();p.add_argument('--out',required=True);a=p.parse_args()
command=['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw --quick --default-character-set=utf8mb4 doa_manager']
metadata="SET SESSION TRANSACTION READ ONLY;SELECT JSON_OBJECT('name',COLUMN_NAME,'type',COLUMN_TYPE,'primary',COLUMN_KEY='PRI') FROM information_schema.columns WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='proposal_exclude_locations' ORDER BY ORDINAL_POSITION;"
raw=subprocess.check_output(command,input=metadata,text=True);columns=[json.loads(v)for v in raw.splitlines()]
if not columns or any(not re.fullmatch('[A-Za-z_][A-Za-z0-9_]*',c['name'])for c in columns):raise RuntimeError('Source exclusion membership schema unavailable')
header={'kind':'header','version':1,'source':'doa_manager.proposal_exclude_locations','captured_at':datetime.now(timezone.utc).isoformat(),'columns':columns}
fields=','.join("'"+c['name']+"',`"+c['name']+'`'for c in columns)
sql="SET SESSION TRANSACTION READ ONLY;SET time_zone='+00:00';START TRANSACTION WITH CONSISTENT SNAPSHOT;SELECT JSON_SET(CONVERT(0x"+json.dumps(header).encode().hex()+" USING utf8mb4),'$.count',(SELECT COUNT(*)FROM proposal_exclude_locations));SELECT JSON_OBJECT('kind','row','data',JSON_OBJECT("+fields+"))FROM proposal_exclude_locations ORDER BY id;SELECT JSON_OBJECT('kind','complete');ROLLBACK;"
path=Path(a.out);path.parent.mkdir(exist_ok=True,parents=True);fd=os.open(path,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600)
try:
 with os.fdopen(fd,'wb')as file,gzip.GzipFile(fileobj=file,mode='wb',mtime=0)as output:
  result=subprocess.run(command,input=sql,text=True,capture_output=True,check=True);output.write(result.stdout.encode())
 if subprocess.check_output(command,input=metadata,text=True)!=raw:raise RuntimeError('Source schema changed during capture')
except BaseException:path.unlink(missing_ok=True);raise
print(json.dumps({'source_tables':1,'gzip_bytes':path.stat().st_size}))
