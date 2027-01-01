#!/usr/bin/env python3
"""Read-only export of original Grid Wizard metadata and source enrichment."""
import argparse,json,os,re,subprocess
from datetime import datetime,timezone
from pathlib import Path
TABLES=['grid_wizard_run','grid_wizard_mapping_template','grid_wizard_mapping_field','grid_wizard_value_alias','lu_advertisingtypeparent','geopath_demo_category','billboard_tab_data','proposal_tab','lu_spreadsheet_order','proposal_spreadsheet','proposalCustomFields','location']
def main():
 parser=argparse.ArgumentParser(description=__doc__);parser.add_argument('--out',required=True);args=parser.parse_args()
 def mysql(q):return subprocess.check_output(['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw --quick --default-character-set=utf8mb4 doa_manager'],input=q,text=True)
 columns={}
 for line in mysql("SET SESSION TRANSACTION READ ONLY;SELECT JSON_OBJECT('table',TABLE_NAME,'name',COLUMN_NAME,'type',COLUMN_TYPE) FROM information_schema.columns WHERE TABLE_SCHEMA='doa_manager' AND TABLE_NAME IN("+','.join("'"+t+"'" for t in TABLES)+") ORDER BY TABLE_NAME,ORDINAL_POSITION;").splitlines():
  c=json.loads(line);columns.setdefault(c.pop('table'),[]).append(c)
 if set(columns)!=set(TABLES):raise RuntimeError('Incomplete source schema')
 header={'kind':'header','version':1,'source':'doa_manager_grid','captured_at':datetime.now(timezone.utc).isoformat(),'columns':columns}
 query=['SET SESSION TRANSACTION READ ONLY;START TRANSACTION WITH CONSISTENT SNAPSHOT;',"SELECT CONVERT(0x"+json.dumps(header).encode().hex()+" USING utf8mb4);"]
 for table in TABLES:
  names=[c['name'] for c in columns[table]]
  if not all(re.fullmatch(r'[A-Za-z_][A-Za-z0-9_]*',n) for n in names):raise RuntimeError('Unsafe source schema')
  fields=','.join("'"+n+"',`"+n+'`' for n in names)
  query.append("SELECT JSON_OBJECT('kind','row','table','"+table+"','data',JSON_OBJECT("+fields+")) FROM `"+table+"` ORDER BY id;")
  query.append("SELECT JSON_OBJECT('kind','table_end','table','"+table+"','count',COUNT(*)) FROM `"+table+"`;")
 query.append("SELECT JSON_OBJECT('kind','complete');ROLLBACK;")
 path=Path(args.out);path.parent.mkdir(parents=True,exist_ok=True)
 with os.fdopen(os.open(path,os.O_CREAT|os.O_EXCL|os.O_WRONLY,0o600),'w')as f:f.write(mysql('\n'.join(query)))
 print('Exported twelve Grid Wizard/source tables with complete original payloads.')
if __name__=='__main__':main()
