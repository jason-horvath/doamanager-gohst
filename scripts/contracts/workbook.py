"""Bounded values-only XLSX/XLS/CSV reader. Formula/macros are never executed."""
import base64,csv,io,json,sys,zipfile
p=json.load(sys.stdin);raw=base64.b64decode(p['data'],validate=True);name=p['name'].lower();sheets=[]
def cells(rows):
 out=[]
 for i,row in enumerate(rows):
  if i>=5041:raise ValueError('A sheet exceeds the 5,000 data row limit')
  if len(row)>120:raise ValueError('A sheet exceeds the 120 column limit')
  values=['' if v is None else str(v) for v in row]
  if any(len(v)>8192 for v in values):raise ValueError('A cell exceeds the text limit')
  out.append(values)
 return out
if name.endswith('.csv'):
 text=raw.decode('utf-8-sig')
 try:dialect=csv.Sniffer().sniff(text[:65536],delimiters=',;\t')
 except csv.Error:dialect=csv.excel
 sheets=[{'name':'CSV','rows':cells(csv.reader(io.StringIO(text),dialect))}]
elif name.endswith('.xlsx'):
 import openpyxl
 with zipfile.ZipFile(io.BytesIO(raw)) as z:
  if sum(v.file_size for v in z.infolist())>64*1024*1024:raise ValueError('Expanded workbook exceeds limit')
 book=openpyxl.load_workbook(io.BytesIO(raw),read_only=True,data_only=True,keep_links=False)
 if len(book.worksheets)>20:raise ValueError('Too many sheets')
 for sheet in book.worksheets:sheets.append({'name':sheet.title,'rows':cells(sheet.iter_rows(values_only=True))})
 book.close()
elif name.endswith('.xls'):
 import xlrd
 book=xlrd.open_workbook(file_contents=raw,on_demand=True)
 if book.nsheets>20:raise ValueError('Too many sheets')
 for i in range(book.nsheets):
  sheet=book.sheet_by_index(i);sheets.append({'name':sheet.name,'rows':cells(sheet.row_values(j) for j in range(sheet.nrows))})
 book.release_resources()
else:raise ValueError('Choose an XLSX, XLS or CSV workbook')
json.dump({'sheets':sheets},sys.stdout)
