#!/usr/bin/env python3
"""Offline DOA specification adapter. JSON in, PDF plus safe notices out."""
import base64,io,json,math,sys
from collections import defaultdict
from decimal import Decimal,InvalidOperation
from html import escape
from pathlib import Path
from reportlab.lib import colors
from reportlab.lib.enums import TA_CENTER
from reportlab.lib.pagesizes import A4
from reportlab.lib.styles import getSampleStyleSheet,ParagraphStyle
from reportlab.lib.units import inch
from reportlab.platypus import SimpleDocTemplate,Paragraph,Spacer,Table,TableStyle,PageBreak,KeepTogether,Flowable
from pypdf import PdfReader,PdfWriter

INK=colors.HexColor('#102a43');BLUE=colors.HexColor('#126a8c');MUTED=colors.HexColor('#52677c');PALE=colors.HexColor('#edf5f8')
styles=getSampleStyleSheet()
styles.add(ParagraphStyle(name='TitleDOA',fontName='Helvetica-Bold',fontSize=24,leading=29,textColor=INK,spaceAfter=9))
styles.add(ParagraphStyle(name='SectionDOA',fontName='Helvetica-Bold',fontSize=16,leading=21,textColor=INK,spaceAfter=10))
styles.add(ParagraphStyle(name='TextDOA',fontName='Helvetica',fontSize=9,leading=14,textColor=INK,spaceAfter=9))
styles.add(ParagraphStyle(name='CellDOA',fontName='Helvetica',fontSize=7.5,leading=10,textColor=INK))
styles.add(ParagraphStyle(name='HeadDOA',parent=styles['CellDOA'],fontName='Helvetica-Bold',textColor=colors.white))

def text(v):return escape(str(v or 'Pending')).replace('\n','<br/>')
def paragraph(v,style='TextDOA'):return Paragraph(v,styles[style])
def number(v):
 try:return Decimal(str(v or 0))
 except InvalidOperation:return Decimal(0)
def feet(v):
 n=number(v)
 if n<=0:return 'Pending'
 ft=int(n//12);inc=n-ft*12
 def fmt(n):return format(n,'f').rstrip('0').rstrip('.')if '.'in format(n,'f')else str(n)
 return (str(ft)+"'"if ft else '')+(fmt(inc)+'"'if inc else '')
def size(h,w):return 'Pending'if number(h)<=0 or number(w)<=0 else feet(h)+' x '+feet(w)
def identifier(b,fmt):
 if fmt=='id':return str(b['board_id'])
 if fmt=='unitNumber':return b.get('number')or 'Pending'
 return str(b['board_id'])+(' ('+b['number']+')'if b.get('number')else'')
def table(headers,rows,widths):
 data=[[paragraph(text(h),'HeadDOA')for h in headers]]+[[paragraph(text(v),'CellDOA')for v in row]for row in rows]
 t=Table(data,colWidths=widths,repeatRows=1,hAlign='LEFT',splitByRow=1)
 t.setStyle(TableStyle([('BACKGROUND',(0,0),(-1,0),INK),('VALIGN',(0,0),(-1,-1),'TOP'),('LEFTPADDING',(0,0),(-1,-1),7),('RIGHTPADDING',(0,0),(-1,-1),7),('TOPPADDING',(0,0),(-1,-1),9),('BOTTOMPADDING',(0,0),(-1,-1),9),('ROWBACKGROUNDS',(0,1),(-1,-1),[PALE,colors.white]),('LINEBELOW',(0,0),(-1,0),1,BLUE),('LINEBELOW',(0,1),(-1,-1),.3,colors.HexColor('#d9e3ea'))]))
 return t
class Diagram(Flowable):
 def __init__(self,orientation):super().__init__();self.width=490;self.height=125;self.orientation=orientation
 def draw(self):
  c=self.canv;w,h={'Horizontal':(170,65),'Vertical':(65,95),'Square':(90,90)}[self.orientation];x=20;y=(120-h)/2
  c.setFillColor(PALE);c.setStrokeColor(BLUE);c.rect(x,y,w,h,fill=1);c.setDash(3,3);c.rect(x+7,y+7,w-14,h-14);c.setDash();c.setFillColor(INK);c.setFont('Helvetica-Bold',10);c.drawString(225,85,self.orientation+' production layout');c.setFont('Helvetica',9);c.drawString(225,64,'Outer edge: final trim / full bleed');c.drawString(225,48,'Dashed inset: visual area');c.setFillColor(MUTED);c.drawString(225,27,'Illustration only. Use the dimensions above.')
def footer(c,doc):
 w,h=A4;c.saveState();c.setStrokeColor(colors.HexColor('#d9e3ea'));c.line(42,43,w-42,43);c.setFillColor(MUTED);c.setFont('Helvetica',8);c.drawString(42,29,'DIGITAL OUTDOOR ADVERTISING  |  Production specifications');c.drawRightString(w-42,29,str(doc.page));c.restoreState()
def render(data):
 source=data['source'];member=data['member'];fmt=data['format'];shipping=member['kind']=='shipping';boards=source['specs'];story=[];attachments=[];notes=[];standard=[]
 for b in boards:
  original=b.get('custom_data')
  if original:
   raw=base64.b64decode(original)
   try:
    reader=PdfReader(io.BytesIO(raw),strict=True)
    if reader.is_encrypted or not reader.pages:raise ValueError('invalid custom PDF')
    attachments.append(raw);continue
   except Exception:notes.append('Custom specifications for '+str(b['board_id'])+' could not be read. Standard specifications were generated.')
  standard.append(b)
 # Preserve an individual custom PDF byte for byte, including original signatures.
 if len(boards)==1 and len(attachments)==1:return attachments[0],notes
 if standard:
  def heading(title):
   logo=Path('public/brand/doa-logo.png')
   if logo.exists():
    from reportlab.platypus import Image
    story.append(Image(str(logo),width=190,height=59,hAlign='LEFT'));story.append(Spacer(1,20))
   story.extend([paragraph(title,'TitleDOA'),paragraph(text(data['campaign'])+'<br/>'+text(member['label'])),Spacer(1,14)])
  digital=[b for b in standard if b['digital']]
  if digital:
   heading('Specifications + shipping'if shipping else'Production specifications')
   story.append(paragraph('Digital display requirements','SectionDOA'))
   rows=[[size(b['height'],b['width']),b['market'],b['type'],identifier(b,fmt),b['pixel_height'],b['pixel_width'],'JPEG\nRGB\n72 DPI']for b in digital]
   story.extend([table(['Physical H x W','Market','Type','Unit','Pixel H','Pixel W','Delivery'],rows,[65,68,56,80,45,45,52]),Spacer(1,16)])
   story.append(paragraph('<b>Creative delivery: '+text(source['digital_due'])+'</b><br/>Five business days before the earliest active flight. Email production@digitaloutdooradvertising.com.'))
   story.append(paragraph('<b>JPEG / RGB / 72 DPI. 100% quality, no compression. Maximum file size: 1 MB.</b><br/>Pixel dimensions are pixels, not inches.'))
   for title,body in [('Color and contrast','Use bold, high-contrast colors. Avoid white or light backgrounds that can produce glare.'),('Keep it brief','Aim for seven words or fewer. Artwork should be readable from 500 feet.'),('Type and readability','Use bold sans-serif type. Avoid italics and serif fonts. Mixed case improves readability; avoid all-capital copy.')]:story.append(paragraph('<b>'+title+'</b><br/>'+body))
   if shipping:
    story.append(paragraph('Shipping contacts','SectionDOA'));story.append(table(['Unit','Ship-to / location'],[[identifier(b,fmt),b['shipping']]for b in digital],[130,381]))
  groups=defaultdict(list)
  for b in standard:
   if b['digital']:continue
   h,w=number(b['height']),number(b['width']);orientation='Horizontal'if w>h else'Vertical'if h>w else'Square';groups[(orientation,b['shipping_id'])].append(b)
  for (orientation,sid),items in sorted(groups.items(),key=lambda x:({'Horizontal':0,'Vertical':1,'Square':2}[x[0][0]],x[0][1])):
   if digital or story:story.append(PageBreak())
   heading('Static display requirements');story.append(paragraph(orientation+' layouts','SectionDOA'))
   headers=['Visual H x W','Final trim H x W','Market / type','Unit'];widths=[105,105,171,130]
   if shipping:headers+=['Ship-to'];widths=[82,82,105,105,137]
   rows=[]
   for b in items:
    row=[size(b['height'],b['width']),size(b['bleed_height'],b['bleed_width']),b['market']+'\n'+b['type'],identifier(b,fmt)]
    if shipping:row.append(b['shipping'])
    rows.append(row)
   story.extend([table(headers,rows,widths),Spacer(1,14),paragraph('<b>Delivery format: PDF / CMYK / 300 DPI.</b>'),Diagram(orientation),Spacer(1,12),paragraph('<b>Materials due at each shipping location: '+text(source['static_due'])+'</b><br/>Seven calendar days before the earliest active flight. Arrange delivery to the ship-to address listed for each unit.')])
   story.append(paragraph('<b>Production and finishing</b><br/>Vertical seams only. Use 3-inch pockets with full bleed on all sides and heat-seamed edges. Build artwork to a mechanical scale of 1 inch = 1 foot. Preferred substrate weight is 7 oz.'))
   story.append(paragraph('<b>Extensions and questions</b><br/>Obtain approval for extensions before production. Contact production@digitaloutdooradvertising.com'+(' or '+text(data['phone'])if data.get('phone')else'')+'.'))
  buf=io.BytesIO();doc=SimpleDocTemplate(buf,pagesize=A4,rightMargin=42,leftMargin=42,topMargin=38,bottomMargin=58,title=data['campaign']+' - Specifications',author='Digital Outdoor Advertising');doc.build(story,onFirstPage=footer,onLaterPages=footer);attachments.insert(0,buf.getvalue())
 if not attachments:raise ValueError('No eligible specification rows')
 if len(attachments)==1:return attachments[0],notes
 writer=PdfWriter()
 for raw in attachments:
  for page in PdfReader(io.BytesIO(raw)).pages:writer.add_page(page)
 out=io.BytesIO();writer.write(out);return out.getvalue(),notes
if __name__=='__main__':
 data=json.load(sys.stdin);pdf,warnings=render(data);json.dump({'pdf':base64.b64encode(pdf).decode('ascii'),'warnings':warnings},sys.stdout)
