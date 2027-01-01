#!/usr/bin/env python3
"""Export every source mapping table and full geometry in one read-only snapshot."""
import argparse,gzip,json,os,re,subprocess,hashlib
from datetime import datetime,timezone
from pathlib import Path

def main():
 p=argparse.ArgumentParser();p.add_argument('--out',required=True);p.add_argument('--container',default='multi-host-doamanager-mysql-1');a=p.parse_args()
 cmd=['docker','exec','-i',a.container,'sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw --quick --default-character-set=utf8mb4 doa_map_data']
 metadata="SET SESSION TRANSACTION READ ONLY;SELECT JSON_OBJECT('table',c.TABLE_NAME,'name',c.COLUMN_NAME,'type',c.COLUMN_TYPE,'charset',c.CHARACTER_SET_NAME,'primary',c.COLUMN_KEY='PRI') FROM information_schema.columns c JOIN information_schema.tables t ON t.TABLE_SCHEMA=c.TABLE_SCHEMA AND t.TABLE_NAME=c.TABLE_NAME AND t.TABLE_TYPE='BASE TABLE' WHERE c.TABLE_SCHEMA=DATABASE() ORDER BY c.TABLE_NAME,c.ORDINAL_POSITION;"
 raw=subprocess.check_output(cmd,input=metadata,text=True);columns={}
 for line in raw.splitlines():v=json.loads(line);v['primary']=bool(v['primary']);columns.setdefault(v.pop('table'),[]).append(v)
 if not {'geo_dataset','geo_area','geo_membership','geo_import_issue','geo_publication','zip_coord'}.issubset(columns):raise RuntimeError('Required mapping source tables missing')
 header={'kind':'header','version':1,'source':'doa_map_data','captured_at':datetime.now(timezone.utc).isoformat(),'columns':columns,'shape_encoding':'Standard WKB longitude/latitude order, EPSG:4326; source display geometry retained separately'}
 queries=['SET SESSION TRANSACTION READ ONLY;',"SET time_zone='+00:00';",'START TRANSACTION WITH CONSISTENT SNAPSHOT;',"SELECT JSON_SET(CONVERT(0x"+json.dumps(header).encode().hex()+" USING utf8mb4), '$.counts', JSON_OBJECT("+','.join("'"+t+"',(SELECT COUNT(*) FROM `"+t+"`)"for t in columns)+"));"]
 for table,cols in columns.items():
  if not re.fullmatch(r'[A-Za-z_][A-Za-z0-9_]*',table) or any(not re.fullmatch(r'[A-Za-z_][A-Za-z0-9_]*',c['name'])for c in cols):raise RuntimeError('Unsafe schema identifier')
  pk=[c['name']for c in cols if c['primary']]
  if not pk:raise RuntimeError('Explicit source occurrence identity required for '+table)
  key=','.join("'"+n+"',`"+n+'`'for n in pk);fields=[]
  for c in cols:
   n=c['name'];expression='`'+n+'`'
   if table=='geo_area' and n=='shape':expression="JSON_OBJECT('srid',ST_SRID(shape),'wkb',REPLACE(TO_BASE64(ST_AsWKB(shape,'axis-order=long-lat')),CHAR(10),''))"
   fields.extend(["'"+n+"'",expression])
  queries.append("SELECT JSON_OBJECT('kind','row','table','"+table+"','key',JSON_OBJECT("+key+"),'data',JSON_OBJECT("+','.join(fields)+")) FROM `"+table+'` ORDER BY '+','.join('`'+n+'`'for n in pk)+';')
  queries.append("SELECT JSON_OBJECT('kind','table_end','table','"+table+"','count',COUNT(*)) FROM `"+table+'`;')
 queries+= ["SELECT JSON_OBJECT('kind','complete');",'ROLLBACK;']
 path=Path(a.out);path.parent.mkdir(parents=True,exist_ok=True);handle=os.open(path,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600)
 try:
  with os.fdopen(handle,'wb')as file,gzip.GzipFile(fileobj=file,mode='wb',compresslevel=3,mtime=0)as output:
   proc=subprocess.Popen(cmd,stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.PIPE)
   # The SQL text is small; rows stream directly to the private gzip artifact.
   proc.stdin.write('\n'.join(queries).encode());proc.stdin.close()
   while True:
    block=proc.stdout.read(1024*1024)
    if not block:break
    output.write(block)
   error=proc.stderr.read();code=proc.wait()
   if code:raise RuntimeError('Source export failed: '+error.decode()[:500])
  if subprocess.check_output(cmd,input=metadata,text=True)!=raw:raise RuntimeError('Mapping schema changed during capture')
 except BaseException:
  path.unlink(missing_ok=True);raise
 sha=hashlib.file_digest(path.open('rb'),'sha256').hexdigest();print(json.dumps({'source':'doa_map_data','tables':len(columns),'gzip_bytes':path.stat().st_size,'sha256':sha}))
if __name__=='__main__':main()
