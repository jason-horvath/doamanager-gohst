#!/usr/bin/env python3
"""Characterize PHP SELECT projections and emit the application-owned PostgreSQL port.
No PHP application bootstrap or source writes. Native Go uses only emitted SQL.
"""
import json,re,subprocess
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
queries=json.loads(subprocess.check_output(['php',str(ROOT/'scripts/trace_grid_sql.php'),str(ROOT.parent/'doamanager')],text=True))
def mysql(q):return subprocess.check_output(['docker','exec','-i','multi-host-doamanager-mysql-1','sh','-c','MYSQL_PWD="$MYSQL_ROOT_PASSWORD" exec mysql --user=root --batch --skip-column-names --raw doa_manager'],input=q,text=True)
tables=sorted(set(t for sql in queries.values()for t in re.findall(r'\b(?:FROM|JOIN)\s+([a-z_]+)',sql)))
metadata={}
for line in mysql("SET SESSION TRANSACTION READ ONLY; SELECT JSON_OBJECT('table',TABLE_NAME,'name',COLUMN_NAME,'type',COLUMN_TYPE) FROM information_schema.columns WHERE TABLE_SCHEMA='doa_manager' AND TABLE_NAME IN("+','.join("'"+t+"'"for t in tables)+") ORDER BY TABLE_NAME,ORDINAL_POSITION;").splitlines():
 c=json.loads(line);metadata.setdefault(c.pop('table'),[]).append(c)
# Function parser honours nested SQL expressions and literal strings.
def split_args(s):
 out=[];start=0;depth=0;quote=None
 for i,c in enumerate(s):
  if quote:
   if c==quote and(i==0 or s[i-1]!='\\'):quote=None
   continue
  if c in "'\"":quote=c
  elif c=='(':depth+=1
  elif c==')':depth-=1
  elif c==','and depth==0:out.append(s[start:i].strip());start=i+1
 out.append(s[start:].strip());return out
def calls(sql,name,convert):
 pattern=re.compile(r'\b'+name+r'\s*\(',re.I);matches=list(pattern.finditer(sql))
 for m in reversed(matches):
  start=m.end();depth=1;quote=None;end=start
  while end<len(sql):
   c=sql[end]
   if quote:
    if c==quote and sql[end-1]!='\\':quote=None
   elif c in "'\"":quote=c
   elif c=='(':depth+=1
   elif c==')':
    depth-=1
    if depth==0:break
   end+=1
  sql=sql[:m.start()]+convert(sql[start:end])+sql[end+1:]
 return sql
out={}
for kind,sql in queries.items():
 sql=sql.replace(':proposal_id','$1')
 # MySQL compares zero DATE and DATETIME literals as equal. PostgreSQL text
 # needs both representations removed before date fallback selection.
 sql=re.sub(r"NULLIF\((\w+\.\w+), ['\"]0000-00-00(?: 00:00:00)?['\"]\)",r"grid_source.valid_date(\1)",sql)

 sql=re.sub(r'\bproposalId\s*=\s*1\b','proposalId=$1',sql,flags=re.I)
 for table in tables:sql=re.sub(r'\b(FROM|JOIN)\s+'+table+r'\b',lambda m:m[1]+' grid_source.'+table,sql)
 # Literal double quotes are MySQL strings; backticks are exported column labels.
 sql=re.sub(r'"((?:\\.|[^"\\])*)"',lambda m:"'"+m[1].replace("'","''").replace('\\n','\n')+"'",sql)
 sql=re.sub(r'`([^`]+)`',r'"\1"',sql)
 # MySQL's nonbinary string comparison ignores trailing spaces. Keep original
 # text values but treat space-only IDs/names as blank in fallback decisions.
 sql=re.sub(r"NULLIF\((\w+\.\w+), ''\)",r"grid_source.nonblank(\1)",sql)
 sql=re.sub(r"COALESCE\((\w+\.\w+), ''\)(\s*(?:=|<>|!=)\s*'')",r"COALESCE(grid_source.nonblank(\1), '')\2",sql)

 sql=re.sub(r'\bDATE_FORMAT\s*\(','grid_source.date_format(',sql,flags=re.I)
 sql=re.sub(r'\bIFNULL\s*\(','COALESCE(',sql,flags=re.I)
 # Source financial list displays are text, never a newly calculated amount.
 sql=re.sub(r'CASE WHEN COUNT\(DISTINCT (\w+\.\w+)\) = 1 THEN MAX\(\1\) ELSE GROUP_CONCAT\(DISTINCT \1 ORDER BY \1 SEPARATOR \'\n\'\) END',lambda m:"array_to_string(array_agg(DISTINCT "+m[1]+" ORDER BY "+m[1]+"), E'\\n')",sql)
 sql=re.sub(r'GROUP_CONCAT\(DISTINCT (\w+\.\w+) ORDER BY \1 SEPARATOR \'\n\'\)',lambda m:"array_to_string(array_agg(DISTINCT "+m[1]+" ORDER BY "+m[1]+"), E'\\n')",sql)
 # Date ranges are grouped and ordered by their real dates rather than display strings.
 pattern=r"GROUP_CONCAT\(DISTINCT CONCAT\(grid_source.date_format\((.+?), '%c/%e/%Y'\), ' - ', grid_source.date_format\((.+?), '%c/%e/%Y'\)\) ORDER BY .+? SEPARATOR '\n'\)"
 sql=re.sub(pattern,lambda m:'grid_source.flight_dates(array_agg(DISTINCT jsonb_build_array('+m[1]+','+m[2]+')))',sql)
 sql=sql.replace('AS UNSIGNED','AS bigint')
 sql=calls(sql,'IF',lambda v:'(CASE WHEN '+split_args(v)[0]+' THEN '+split_args(v)[1]+' ELSE '+split_args(v)[2]+' END)')
 # MySQL coerces numeric expressions to text inside CONCAT/TRIM/COALESCE.
 sql=calls(sql,'CONCAT',lambda s:'grid_source.concat('+','.join('('+a+')::text'for a in split_args(s))+')')
 sql=re.sub(r"(TRIM\(TRAILING '[^']*' FROM )(ROUND\([^\n]*?\))\)\)",r'\1(\2)::text))',sql)
 # Mixed CASE branches: empty numeric results are null (exported as blank).
 sql=re.sub(r"THEN '' ELSE (b\.\w+) END",r'THEN NULL ELSE \1 END',sql)
 sql=re.sub(r"(THEN ROUND\([^\n]+?\)|THEN [a-z]+\.[a-zA-Z0-9_]+) ELSE ''",r'\1 ELSE NULL',sql)
 # Explicit heterogeneous COALESCE cases in the audited source projections.
 sql=sql.replace("COALESCE(NULLIF(b.unitNumber, ''), b.id)","COALESCE(NULLIF(b.unitNumber, ''), b.id::text)")
 sql=sql.replace('COALESCE(grid_source.nonblank(b.unitNumber), b.id)','COALESCE(grid_source.nonblank(b.unitNumber), b.id::text)')
 sql=sql.replace('COALESCE(assigned_dates.periods, proposal_dates.periods, p.periods)','COALESCE(assigned_dates.periods, proposal_dates.periods, p.periods::text)')
 sql=re.sub(r"COALESCE\(NULLIF\(([^,]+), ''\), ([^)]+)\)",lambda m:"COALESCE(NULLIF("+m[1]+", ''), "+m[2]+")",sql)
 numeric_headers=['Impressions Per Cycle','Non-Audited Total Impressions','Geopath Total 18+ Impressions','Impressions','4-Week Impressions','Geopath 18+ 4-Week Impressions','Selected Demo 4-Week Impressions','Weekly Non-Geopath Impressions','4-Week Non-Geopath Impressions','Share of Voice','SOV','Spots Per Day']
 for header in numeric_headers:sql=re.sub(r"ELSE\s*''\s*END AS \""+re.escape(header)+r"\"",'ELSE NULL END AS "'+header+'"',sql)
 out[kind]=sql
# Isolate each typed projection so repeated joins cannot expand whole JSON views.
for kind,query in list(out.items()):
 names=list(dict.fromkeys(re.findall(r'grid_source\.([a-z_]+)\s+\w+',query)))
 aliases={t:set(re.findall(r'grid_source\.'+t+r'\s+(\w+)',query))for t in names};ctes=[]
 for table in names:
  columns=set()
  for alias in aliases[table]:columns.update(re.findall(r'\b'+alias+r'\.(\w+)',query,re.I))
  if table=='availability':columns.update(['proposalId','billboardId','id','rowStatus'])
  scope=''
  if kind!='inventory'and table in ['proposal_billboard','availability','billboard_pop','flight_date','proposal_tab']:scope=' WHERE proposalId=$1'
  if kind!='inventory'and table=='proposal':scope=' WHERE id=$1'
  if kind=='proposal_media'and table=='flight_date':scope=' WHERE proposalId=$1 OR id IN (SELECT flightDateId FROM billboard_pop)'
  parent='proposal_billboard'if kind=='proposal_media'else'availability'
  if kind!='inventory'and table=='billboard':scope=' WHERE id IN (SELECT billboardId FROM '+parent+')'
  if kind!='inventory'and table=='billboard_tab_data':scope=' WHERE billboardId IN (SELECT billboardId FROM '+parent+')'
  if kind!='inventory'and table=='location':scope=' WHERE id IN (SELECT shipToLocationId FROM billboard)'
  if kind=='proposal_spreadsheet'and table=='document':scope=' WHERE id IN (SELECT imageId FROM billboard UNION SELECT oneSheetId FROM billboard UNION SELECT customSpecsheetId FROM billboard)'
  if kind=='inventory'and table=='billboard':scope=' WHERE rowStatus=1 AND status=1 AND companyId>0 AND companyId NOT IN (2399,2400,2401,1341,2460,9159,9067,2466,2461,1342,2467,2465,8643,6407)'
  if kind=='inventory'and table=='document':scope=' WHERE id IN (SELECT imageId FROM billboard)'
  ctes.append(table+' AS MATERIALIZED (SELECT '+','.join(sorted(columns))+' FROM grid_source.'+table+scope+')')
 for table in names:query=re.sub(r'grid_source\.'+table+r'\b',table,query)
 if kind in ['proposal_media','proposal_spreadsheet']:
  # Resolve each latest demographic row once. A correlated MAX inside the
  # outer join otherwise repeats for every candidate measurement/board pair.
  ctes.append("primary_demo_latest AS MATERIALIZED (SELECT DISTINCT ON (btd.billboardId) btd.* FROM billboard_tab_data btd CROSS JOIN proposal p WHERE p.id=$1 AND btd.demoId=(SELECT pt.demoId FROM proposal_tab pt WHERE pt.proposalId=$1 AND pt.demoId IS NOT NULL ORDER BY pt.id ASC LIMIT 1) AND btd.rowStatus=1 AND (p.geopathRange IS NULL OR p.geopathRange=0 OR btd.geopathRange=p.geopathRange) AND (p.geopathRatingsBy IS NULL OR p.geopathRatingsBy=0 OR btd.geopathRatingsBy=p.geopathRatingsBy) ORDER BY btd.billboardId,btd.id DESC)")
  query,count=re.subn(r'LEFT JOIN billboard_tab_data primary_demo\s+ON primary_demo\.id = \(\s*SELECT MAX\(btd\.id\)[\s\S]+?\n\s*\)', 'LEFT JOIN primary_demo_latest primary_demo ON primary_demo.billboardId=b.id', query)
  if count!=1:raise RuntimeError('The source primary-demographic join changed; review its business contract')
 out[kind]='WITH '+',\n'.join(ctes)+'\n'+query
folder=ROOT/'app/grid/sql';folder.mkdir(exist_ok=True)
for k,s in out.items():(folder/(k+'.sql')).write_text(s+'\n')
(ROOT/'app/grid/source_schema.json').write_text(json.dumps(metadata,indent=2)+'\n')
print('Emitted three audited source projections; referenced source tables:',len(tables))
