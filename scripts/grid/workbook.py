"""Bounded workbook file adapter for the Go Grid Wizard.
Reads cached values; never evaluates macros, external links or user code.
Business mapping/normalization happens in Go. Workbook structures stay here.
"""
import warnings
warnings.filterwarnings("error",message=".*(not supported|will be removed|cannot be read|will be lost|incomplete support).*",category=UserWarning)
import base64,copy,csv,datetime,io,json,os,re,subprocess,sys,tempfile,zipfile
from pathlib import Path
import openpyxl
from openpyxl.formula.translate import Translator
p=json.load(sys.stdin);mode=p['mode'];raw=base64.b64decode(p.get('data',''),validate=True);name=p.get('name','').lower();ext=name.rsplit('.',1)[-1]
def check_zip(raw):
 with zipfile.ZipFile(io.BytesIO(raw))as z:
  if len(z.infolist())>20000 or sum(x.file_size for x in z.infolist())>128*1024*1024:raise ValueError('Expanded workbook exceeds the safe size limit')
  if any('vbaProject' in n or n.startswith('/') or '..'in n.split('/') for n in z.namelist()):raise ValueError('Macros and unsafe archive members are not supported')
def value(v):
 if v is None:return ''
 if isinstance(v,(datetime.date,datetime.datetime)):return v.isoformat()
 if isinstance(v,bool):return '1' if v else '0'
 return str(v)
def location_value(cell):
 v=cell.value
 # Preserve displayed store/ZIP identifiers when Excel stores an integer with
 # an explicit zero mask. Text cells and coordinate precision remain unchanged.
 mask=cell.number_format
 if isinstance(v,(int,float))and not isinstance(v,bool)and v>=0 and float(v).is_integer()and re.fullmatch(r'0{2,32}',mask):return str(int(v)).zfill(len(mask))
 return value(v)
def bounded(rows):
 out=[]
 for row in rows:
  if len(out)>(25001 if mode=='locations_read'else 5080):raise ValueError('Uploaded sheet exceeds its bounded row limit')
  if len(row)>(32 if mode=='locations_read'else 180):raise ValueError('Uploaded sheet exceeds its column limit')
  r=[value(x)for x in row]
  if any(len(x)>32767 for x in r):raise ValueError('A cell exceeds the text limit')
  out.append(r)
 return out
def convert(raw,extension):
 executable=os.getenv('GRID_CONVERTER','')
 if not executable:raise ValueError('XLS/ODS destination templates require the configured workbook converter; use XLSX to retain formulas and styling')
 with tempfile.TemporaryDirectory(prefix='grid-convert-')as d:
  source=Path(d)/('template.'+extension);source.write_bytes(raw);profile=Path(d)/'profile';out=Path(d)/'out';out.mkdir()
  subprocess.run([executable,'-env:UserInstallation='+profile.as_uri(),'--headless','--convert-to','xlsx','--outdir',str(out),str(source)],check=True,timeout=45,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
  target=out/'template.xlsx'
  if not target.is_file():raise ValueError('Workbook conversion produced no file')
  return target.read_bytes()
if mode in ('read','locations_read'):
 sheets=[];notices=[]
 if ext in ['csv','tsv']:
  text=raw.decode('utf-8-sig');delimiter='\t'if ext=='tsv'else ',';sheets=[{'name':ext.upper(),'rows':bounded(csv.reader(io.StringIO(text),delimiter=delimiter))}]
 elif ext=='xlsx':
  check_zip(raw);book=openpyxl.load_workbook(io.BytesIO(raw),read_only=True,data_only=True,keep_links=False)
  if len(book.worksheets)>20:raise ValueError('Use at most twenty worksheets')
  for sheet in book.worksheets:sheets.append({'name':sheet.title,'rows':bounded(([location_value(c)for c in row]for row in sheet.iter_rows())if mode=='locations_read'else sheet.iter_rows(values_only=True))})
  formulas=openpyxl.load_workbook(io.BytesIO(raw),read_only=True,data_only=False,keep_links=False)
  missing=0
  for i,sheet in enumerate(formulas.worksheets):
   for formula_row,cached_row in zip(sheet.iter_rows(),book.worksheets[i].iter_rows(values_only=True)):
    for cell,cached in zip(formula_row,cached_row):
     if cell.data_type=='f'and cached is None:missing+=1
  formulas.close()
  if missing:notices.append(str(missing)+' formula cells have no cached value. Recalculate and save the source in your spreadsheet app before using those values; formula columns in the destination workbook are retained.')
  book.close()
 elif ext=='xls':
  import xlrd
  book=xlrd.open_workbook(file_contents=raw,on_demand=True)
  if book.nsheets>20:raise ValueError('Use at most twenty worksheets')
  for i in range(book.nsheets):
   sheet=book.sheet_by_index(i);sheets.append({'name':sheet.name,'rows':bounded(sheet.row_values(j)for j in range(sheet.nrows))})
  book.release_resources()
 elif ext=='ods':
  import xml.etree.ElementTree as ET
  check_zip(raw)
  with zipfile.ZipFile(io.BytesIO(raw))as z:document=ET.fromstring(z.read('content.xml'))
  ns={'t':'urn:oasis:names:tc:opendocument:xmlns:table:1.0','o':'urn:oasis:names:tc:opendocument:xmlns:office:1.0','text':'urn:oasis:names:tc:opendocument:xmlns:text:1.0'}
  for table in document.findall('.//t:table',ns):
   rows=[]
   for node in table.findall('t:table-row',ns):
    row=[]
    for c in list(node):
     repeat=int(c.get('{'+ns['t']+'}number-columns-repeated','1'))
     text=' '.join(''.join(v.itertext())for v in c.findall('text:p',ns));val=c.get('{'+ns['o']+'}value',c.get('{'+ns['o']+'}date-value',text))
     if val or repeat<181:row.extend([val]*min(repeat,181))
    if any(str(v).strip()for v in row):
     repeat=int(node.get('{'+ns['t']+'}number-rows-repeated','1'))
     if len(rows)+repeat>5080:raise ValueError('ODS row limit exceeded')
     rows.extend([row]*repeat)
   sheets.append({'name':table.get('{'+ns['t']+'}name','Sheet'),'rows':bounded(rows)})
 else:raise ValueError('Use CSV, TSV, XLSX, XLS or ODS')
 if len(sheets)>20:raise ValueError('Use at most twenty worksheets')
 json.dump({'format':ext,'sheets':sheets,'warnings':notices},sys.stdout)
elif mode=='write':
 rows=p['rows'];headers=p['headers'];settings=p['settings'];format=settings['format'];sheet_idx=settings.get('destination_sheet',0);header_row=p['header_row'];types=p['types'];mapped=set(p['mapped'])
 if len(rows)>100000 or len(headers)>180 or len(rows)*len(headers)>5000000:raise ValueError('Split this export into a smaller source scope')
 if format in ['csv','tsv']:
  out=io.StringIO(newline='');writer=csv.writer(out,delimiter='\t'if format=='tsv'else ',',lineterminator='\r\n');writer.writerow(["'"+h if h.startswith(('=','+','-','@','\t','\r'))else h for h in headers])
  for row in rows:writer.writerow([("'"+str(v))if str(v).startswith(('=','+','@','\t','\r'))or(str(v).startswith('-')and not re.fullmatch(r'-?\d+(?:\.\d+)?',str(v)))else v for v in row])
  payload=out.getvalue().encode('utf-8-sig')
 else:
  if ext in ['xls','ods']:raw=convert(raw,ext);ext='xlsx'
  if ext=='xlsx':check_zip(raw);book=openpyxl.load_workbook(io.BytesIO(raw),keep_links=True)
  else:
   book=openpyxl.Workbook();book.active.title='Template';sheet_idx=0;header_row=1
   for col,h in enumerate(headers,1):
    cell=book.active.cell(1,col);cell.value=str(h);cell.data_type='s'
  sheet=book.worksheets[sheet_idx];last_col=len(headers);
  for col,h in enumerate(headers,1):
   if col>sheet.max_column or sheet.cell(header_row,col).value is None:
    cell=sheet.cell(header_row,col);cell.value=str(h);cell.data_type='s'
  start=header_row+1;end=start;boundary=0
  theme_colours=[]
  if book.loaded_theme:
   import xml.etree.ElementTree as ET
   namespace={'a':'http://schemas.openxmlformats.org/drawingml/2006/main'};scheme=ET.fromstring(book.loaded_theme).find('.//a:clrScheme',namespace)
   for key in ['lt1','dk1','lt2','dk2','accent1','accent2','accent3','accent4','accent5','accent6','hlink','folHlink']:
    entry=scheme.find('a:'+key,namespace)if scheme is not None else None
    theme_colours.append(entry[0].get('lastClr',entry[0].get('val',''))[-6:]if entry is not None and len(entry)else None)
  def fill_colour(cell):
   colour=cell.fill.fgColor
   if colour.type=='rgb':return colour.rgb[-6:]
   if colour.type=='indexed':
    from openpyxl.styles.colors import COLOR_INDEXED
    if colour.indexed<len(COLOR_INDEXED):return COLOR_INDEXED[colour.indexed][-6:]
   if colour.type=='theme'and colour.theme<len(theme_colours):return theme_colours[colour.theme]
   return None
  def is_boundary(row):
   colours={};nonempty=0
   for c in sheet[row][:last_col]:
    if c.value is not None and str(c.value).strip():nonempty+=1
    rgb=fill_colour(c)
    if rgb and rgb[-6:]not in ['FFFFFF','000000']:colours[rgb[-6:]]=colours.get(rgb[-6:],0)+1
   if not colours:return False
   colour,count=max(colours.items(),key=lambda x:x[1]);return count/max(1,last_col)>=.75 and(0<nonempty<=2 or colour in ['F4827C','002060','203864'])
  while start<=sheet.max_row and is_boundary(start):start+=1
  if start>sheet.max_row:start=header_row+1
  usable=start
  for row in range(start+1,sheet.max_row+1):
   if is_boundary(row):boundary=row;break
   nonempty=any(sheet.cell(row,c).value is not None for c in range(1,last_col+1));bordered=sum(any(getattr(getattr(sheet.cell(row,c).border,s,None),'style',None) for s in ['left','right','top','bottom'])for c in range(1,last_col+1))
   if nonempty or bordered/max(1,last_col)>=.25:usable=row
  end=max(start,usable);capacity=end-start+1;missing=max(0,len(rows)-capacity);template_row=end
  if missing:
   from template_band import expand
   expand(book,sheet,boundary or end+1,missing,start,end,last_col)
   end+=missing
  for row in range(start,end+1):
   for col in range(1,last_col+1):
    c=sheet.cell(row,col)
    if c.data_type!='f':c.value=None
  for offset,row in enumerate(rows):
   for col,h in enumerate(headers,1):
    if h not in mapped:continue
    v=row[col-1]if col<=len(row)else '';cell=sheet.cell(start+offset,col)
    if v==''or v is None:cell.value=None;continue
    typ=types[col-1]
    if typ in ['currency','number','integer']and re.fullmatch(r'-?\d+(?:\.\d+)?',str(v)):
     from decimal import Decimal
     cell.value=Decimal(v);cell.number_format='0.00'if typ=='currency'else('0'if typ=='integer'else'0.########')
    else:cell.value=str(v);cell.data_type='s'
  book.active=sheet_idx
  from openpyxl.workbook.properties import CalcProperties
  book.calculation=CalcProperties(fullCalcOnLoad=True)
  out=io.BytesIO();book.save(out);book.close();payload=out.getvalue()
 json.dump({'data':base64.b64encode(payload).decode(),'count':len(rows),'format':format},sys.stdout)
else:raise ValueError('Unknown adapter mode')
