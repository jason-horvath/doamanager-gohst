"""Meaningful workbook contract checks against actual file bytes, no app data."""
import base64,csv,io,json,subprocess,sys,zipfile
from pathlib import Path
import openpyxl
from openpyxl.styles import PatternFill,Border,Side
from openpyxl.worksheet.datavalidation import DataValidation
from openpyxl.formatting.rule import CellIsRule
ROOT=Path(__file__).resolve().parents[2]
def adapter(p,ok=True):
 r=subprocess.run([sys.executable,str(ROOT/'scripts/grid/workbook.py')],input=json.dumps(p),text=True,capture_output=True)
 if not ok:assert r.returncode!=0;return
 assert r.returncode==0,r.stderr
 return json.loads(r.stdout)
def main():
 b=openpyxl.Workbook();s=b.active;s.title='Template';s.append(['Unit Number','Rate','Zip','Formula']);s.append(['old',12,'00101','=B2*2']);s.append(['old2',14,'00202','=B3*2'])
 for row in s.iter_rows(min_row=2,max_row=3):
  for c in row:c.border=Border(bottom=Side(style='thin'));c.fill=PatternFill('solid',fgColor='F1F5F9')
 s.row_dimensions[row[0].row].height=27
 for c in s[4]:c.fill=PatternFill('solid',fgColor='002060')
 s['A4']='Totals';s['B5']='=SUM(B2:B3)';s['D5']='=Other!B8';s.row_dimensions[5].height=43;s.merge_cells('A6:D6');s['A6']='Terms stay below the input band'
 other=b.create_sheet('Other');other['A1']="='Template'!B5";other['B8']=321;other['C2']='=B8';other['A3']='Preserved';s.auto_filter.ref='A1:D3';s.print_area='A1:D6';s.print_options.horizontalCentered=True
 v=DataValidation(type='list',formula1='"00101,00202"');v.add('C2:C3');s.add_data_validation(v);s.conditional_formatting.add('B2:B3',CellIsRule(operator='lessThan',formula=['0'],fill=PatternFill('solid',fgColor='FF0000')))
 out=io.BytesIO();b.save(out);raw=out.getvalue();headers=['Unit Number','Rate','Zip','Formula'];rows=[['0001','-12.35','00101',''],['0002','0.00','00202',''],['0003','33.20','00303',''],['0004','44.00','00404','']]
 p={'mode':'write','name':'template.xlsx','data':base64.b64encode(raw).decode(),'headers':headers,'header_row':1,'types':['text','currency','text','text'],'mapped':headers[:3],'rows':rows,'settings':{'format':'xlsx','destination_sheet':0}}
 result=adapter(p);final=base64.b64decode(result['data']);book=openpyxl.load_workbook(io.BytesIO(final));s=book['Template']
 assert s['A2'].value=='0001'and s['C2'].value=='00101'and s['B2'].value==-12.35
 assert s['D2'].value=='=B2*2'and s['D5'].value=='=B5*2'
 assert s['A6'].value=='Totals'and s['B7'].value=='=SUM(B2:B5)'and s['D7'].value=='=Other!B8'
 assert book['Other']['A1'].value=="='Template'!B7"and book['Other']['C2'].value=='=B8'and book['Other']['A3'].value=='Preserved'
 assert s.row_dimensions[7].height==43 and s.row_dimensions[4].height==27 and s['B5'].border.bottom.style=='thin'
 assert str(s.merged_cells)=='A8:D8'and s['A8'].value=='Terms stay below the input band'
 assert str(s.data_validations.dataValidation[0].sqref)=='C2:C5'and s.auto_filter.ref=='A1:D5'
 assert 'B2:B5'in str(list(s.conditional_formatting)[0])and s.print_options.horizontalCentered
 p.update(rows=[['=SUM(1,2)','-12.35','00101','']],settings={'format':'csv','destination_sheet':0});csvbytes=base64.b64decode(adapter(p)['data']);values=list(csv.reader(io.StringIO(csvbytes.decode('utf-8-sig'))));assert values[1][0]=="'=SUM(1,2)"and values[1][1]=='-12.35'and values[1][2]=='00101'
 # Theme fills must retain section boundaries just like literal RGB fills.
 from openpyxl.styles import Color
 for cell in b.active[4]:cell.fill=PatternFill('solid',fgColor=Color(theme=4))
 out=io.BytesIO();b.save(out);theme=dict(p,data=base64.b64encode(out.getvalue()).decode(),rows=rows,settings={'format':'xlsx','destination_sheet':0})
 themed=openpyxl.load_workbook(io.BytesIO(base64.b64decode(adapter(theme)['data'])))['Template'];assert themed['A6'].value=='Totals'and themed['B7'].value=='=SUM(B2:B5)'
 # TSV and ODS sources retain actual text identifiers.
 tsv=adapter({'mode':'read','name':'source.tsv','data':base64.b64encode(b'Unit Number\tZip\n0001\t00123\n').decode()});assert tsv['sheets'][0]['rows'][1]==['0001','00123']
 ods=io.BytesIO()
 with zipfile.ZipFile(ods,'w')as z:
  z.writestr('mimetype','application/vnd.oasis.opendocument.spreadsheet')
  z.writestr('content.xml','''<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0" xmlns:table="urn:oasis:names:tc:opendocument:xmlns:table:1.0" xmlns:text="urn:oasis:names:tc:opendocument:xmlns:text:1.0"><office:body><office:spreadsheet><table:table table:name="Inventory"><table:table-row><table:table-cell><text:p>Unit Number</text:p></table:table-cell><table:table-cell><text:p>Zip</text:p></table:table-cell></table:table-row><table:table-row><table:table-cell><text:p>0001</text:p></table:table-cell><table:table-cell><text:p>00123</text:p></table:table-cell></table:table-row></table:table></office:spreadsheet></office:body></office:document-content>''')
 assert adapter({'mode':'read','name':'source.ods','data':base64.b64encode(ods.getvalue()).decode()})['sheets'][0]['rows'][1]==['0001','00123']
 legacy=ROOT/'tests/fixtures/grid-source.xls'
 assert adapter({'mode':'read','name':'source.xls','data':base64.b64encode(legacy.read_bytes()).decode()})['sheets'][0]['rows'][1][0]=='0001'
 # New header labels are text, even when they look like formulas.
 injected=dict(p,name='template.csv',data=base64.b64encode(b'header\n').decode(),headers=['=SUM(A2)'],types=['text'],mapped=['=SUM(A2)'],rows=[['=SUM(1,2)']],settings={'format':'xlsx','destination_sheet':0})
 safe=openpyxl.load_workbook(io.BytesIO(base64.b64decode(adapter(injected)['data']))).active
 assert safe['A1'].data_type=='s'and safe['A2'].data_type=='s'
 # Reads reject malformed archives and oversized sources without partial output.
 adapter({'mode':'read','name':'bad.xlsx','data':base64.b64encode(b'notzip').decode()},False)
 adapter({'mode':'read','name':'big.csv','data':base64.b64encode(('Unit Number\n'+'x\n'*6000).encode()).decode()},False)
 for filename in ['vbaProject.bin','../evil.xml']:
  out=io.BytesIO()
  with zipfile.ZipFile(out,'w')as z:z.writestr(filename,b'bad')
  adapter({'mode':'read','name':'bad.xlsx','data':base64.b64encode(out.getvalue()).decode()},False)
 # A smaller replacement clears prior constants but keeps formula helpers/footer.
 p.update(rows=rows[:1],settings={'format':'xlsx','destination_sheet':0});s=openpyxl.load_workbook(io.BytesIO(base64.b64decode(adapter(p)['data'])))['Template'];assert s['A3'].value is None and s['B3'].value is None and s['D3'].value=='=B3*2'and s['A4'].value=='Totals'
 print('PASS workbook bytes: signed money/text IDs, formulas, other sheets, footer ranges, merges, row styles, validation, conditional formatting, print settings, injection and malformed/oversized input')

if __name__=="__main__":main()
