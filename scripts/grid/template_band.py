"""Expand a reviewed input band without silently moving or losing workbook parts."""
import copy,re
from openpyxl.formula import Tokenizer
from openpyxl.worksheet.cell_range import CellRange,MultiCellRange
from openpyxl.formula.translate import Translator

def expand(book,sheet,insert,missing,start,end,last_col):
 if not missing:return
 if sheet._charts or sheet._pivots:raise ValueError('An expanding template with charts or pivot tables needs a pre-sized input band')
 merges=[CellRange(str(x))for x in sheet.merged_cells.ranges]
 if any(r.min_row<insert<=r.max_row for r in merges):raise ValueError('A merged range crosses the template expansion boundary')
 # Capture formulas in every sheet: qualified references to this sheet must move,
 # while references to a different sheet retain their original coordinates.
 formulas=[(ws.title,c.row,c.column,c.value)for ws in book for line in ws for c in line if c.data_type=='f']
 dimensions={i:copy.copy(d)for i,d in sheet.row_dimensions.items()if i>=insert}
 for r in merges:sheet.unmerge_cells(str(r))
 sheet.insert_rows(insert,missing)
 for i in sorted(dimensions,reverse=True):
  d=dimensions[i];sheet.row_dimensions.pop(i,None);d.index=i+missing;sheet.row_dimensions[i+missing]=d
 for r in merges:
  if r.min_row>=insert:r.shift(row_shift=missing)
  sheet.merge_cells(str(r))
 def area(text):
  # A1 references only; defined names/structured references stay unchanged.
  match=re.fullmatch(r'(\$?[A-Z]{1,3})(\$?)([1-9]\d*)(?::(\$?[A-Z]{1,3})(\$?)([1-9]\d*))?',text)
  if not match:return text
  c,a,r,c2,a2,r2=match.groups();n=int(r);m=int(r2)if r2 else None
  if n>=insert:n+=missing
  if m is not None:
   if m>=insert:m+=missing
   elif m==end and int(r)<=end:m+=missing
  return c+a+str(n)+((':'+c2+a2+str(m))if m is not None else'')
 def formula(value,current):
  t=Tokenizer(value)
  for token in t.items:
   if token.type!='OPERAND'or token.subtype!='RANGE':continue
   raw=token.value
   if '!'in raw:
    prefix,ref=raw.rsplit('!',1);target=prefix.strip("'").replace("''", "'")
    if target==sheet.title:token.value=prefix+'!'+area(ref)
   elif current==sheet.title:token.value=area(raw)
  return t.render()
 for name,row,col,value in formulas:
  dest=row+missing if name==sheet.title and row>=insert else row
  book[name].cell(dest,col,formula(value,name))
 # Workbook names include print areas and print titles. Preserve their sheet scope.
 for defined in book.defined_names.values():
  if defined.attr_text and '!'in defined.attr_text:defined.attr_text=formula('='+defined.attr_text,'')[1:]
 if sheet.print_area:sheet.print_area=','.join(area(x.split('!',1)[-1])for x in str(sheet.print_area).split(','))
 if sheet.auto_filter.ref:sheet.auto_filter.ref=area(sheet.auto_filter.ref)
 for table in sheet.tables.values():table.ref=area(table.ref)
 for validation in sheet.data_validations.dataValidation:validation.sqref=MultiCellRange(' '.join(area(str(r))for r in validation.sqref.ranges))
 rules=list(sheet.conditional_formatting._cf_rules.items());sheet.conditional_formatting._cf_rules.clear()
 for cf,values in rules:
  cf.sqref=MultiCellRange(' '.join(area(str(r))for r in cf.sqref.ranges))
  for rule in values:sheet.conditional_formatting.add(cf,rule)
 for image in sheet._images:
  anchor=image.anchor
  for attr in ['_from','to']:
   point=getattr(anchor,attr,None)
   if point and point.row>=insert-1:point.row+=missing
 for row in range(insert,insert+missing):
  sheet.row_dimensions[row]=copy.copy(sheet.row_dimensions[end]);sheet.row_dimensions[row].index=row
  for col in range(1,last_col+1):
   source,target=sheet.cell(end,col),sheet.cell(row,col);target._style=copy.copy(source._style);target.protection=copy.copy(source.protection)
   if source.data_type=='f':target.value=Translator(source.value,origin=source.coordinate).translate_formula(target.coordinate)
