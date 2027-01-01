#!/usr/bin/env python3
"""Stream a private, consistent, read-only DOA mail archive; never exports employee secrets."""
import argparse,datetime,gzip,hashlib,json,os,re,subprocess
from pathlib import Path
MYSQL=['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql -uroot --batch --skip-column-names --raw --quick --default-character-set=utf8mb4 doa_manager']
TABLES={'email_queue':None,'mass_email_queue':None,'lu_emailtype':None,'documentlookup':None,'document':None,'contacts':['id','firstname','lastname','email','companyId'],'users':['user_id','firstname','lastname'],'company':['id','companyName']}
WHERE={'documentlookup':' WHERE documentForTable=4','document':' WHERE id IN(SELECT documentId FROM documentlookup WHERE documentForTable=4)'}
def main():
 parser=argparse.ArgumentParser(description=__doc__);parser.add_argument('--out',required=True);args=parser.parse_args();path=Path(args.out);path.parent.mkdir(parents=True,exist_ok=True)
 if path.exists() or Path(str(path)+'.partial').exists():raise RuntimeError('Choose a new output path; existing exports are retained')
 schema={}
 q="SET SESSION TRANSACTION READ ONLY;SELECT JSON_OBJECT('table',TABLE_NAME,'name',COLUMN_NAME,'type',COLUMN_TYPE) FROM information_schema.columns WHERE TABLE_SCHEMA='doa_manager'AND TABLE_NAME IN("+','.join("'"+t+"'"for t in TABLES)+")ORDER BY TABLE_NAME,ORDINAL_POSITION;"
 for line in subprocess.check_output(MYSQL,input=q,text=True).splitlines():
  col=json.loads(line);schema.setdefault(col.pop('table'),[]).append(col)
 if set(schema)!=set(TABLES):raise RuntimeError('Missing archive source tables')
 header={'kind':'header','version':1,'source':'doa_manager_mail_archive','captured_at':datetime.datetime.now(datetime.timezone.utc).isoformat(),'schema':{t:[c for c in schema[t]if TABLES[t]is None or c['name']in TABLES[t]]for t in TABLES}}
 queries=['SET SESSION TRANSACTION READ ONLY;START TRANSACTION WITH CONSISTENT SNAPSHOT;']
 for table,selected in TABLES.items():
  columns=selected or[c['name']for c in schema[table]]
  if any(not re.fullmatch('[A-Za-z_][A-Za-z0-9_]*',v)for v in columns):raise RuntimeError('Unsafe column')
  fields=','.join("'"+c+"',`"+c+'`'for c in columns);where=WHERE.get(table,'');pk='user_id'if table=='users'else'id'
  queries.append("SELECT JSON_OBJECT('kind','row','table','"+table+"','data',JSON_OBJECT("+fields+"))FROM `"+table+'`'+where+' ORDER BY `'+pk+'`;')
  queries.append("SELECT JSON_OBJECT('kind','table_end','table','"+table+"','count',COUNT(*))FROM `"+table+'`'+where+';')
 queries.append('ROLLBACK;')
 digest=hashlib.sha256();counts={};seen={};process=subprocess.Popen(MYSQL,stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.PIPE)
 # SQL is small; output is streamed, never accumulated in memory.
 process.stdin.write(('\n'.join(queries)+'\n').encode());process.stdin.close()
 partial=Path(str(path)+'.partial')
 with os.fdopen(os.open(partial,os.O_CREAT|os.O_EXCL|os.O_WRONLY,0o600),'wb')as file,gzip.GzipFile(fileobj=file,mode='wb',mtime=0)as output:
  output.write(json.dumps(header,separators=(',',':')).encode()+b'\n')
  for raw in process.stdout:
   row=json.loads(raw)
   if row['kind']=='row':
    digest.update(raw);seen[row['table']]=seen.get(row['table'],0)+1
    if seen[row['table']]%100000==0:print(row['table'],seen[row['table']],flush=True)
   elif row['kind']=='table_end':counts[row['table']]=row['count']
   else:raise RuntimeError('Unexpected export row')
   output.write(raw)
  status=process.wait();error=process.stderr.read()
  if status or any(counts.get(t)!=seen.get(t,0)for t in TABLES):raise RuntimeError('Source export incomplete; partial file retained')
  output.write(json.dumps({'kind':'complete','sha256':digest.hexdigest(),'counts':counts},separators=(',',':')).encode()+b'\n')
 os.rename(partial,path);print(json.dumps({'complete':True,'counts':counts,'compressed_bytes':path.stat().st_size,'sha256':digest.hexdigest()}),flush=True)
if __name__=='__main__':main()
