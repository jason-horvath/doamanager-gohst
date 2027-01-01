"""Merge all PDF pages/image frames; never skip an unsupported attachment."""
import base64,io,json,sys
from pypdf import PdfReader,PdfWriter
from PIL import Image,ImageSequence
payload=json.load(sys.stdin);writer=PdfWriter()
writer.append(PdfReader(io.BytesIO(base64.b64decode(payload['primary']))))
for encoded in payload['attachments']:
 raw=base64.b64decode(encoded,validate=True)
 if raw.lstrip().startswith(b'%PDF-'):
  source=PdfReader(io.BytesIO(raw))
  if source.is_encrypted:raise ValueError('An encrypted attachment must be unlocked before inclusion')
  writer.append(source)
 else:
  image=Image.open(io.BytesIO(raw));pages=[]
  for frame in ImageSequence.Iterator(image):
   rgb=Image.new('RGB',frame.size,'white')
   if frame.mode in ('RGBA','LA') or 'transparency' in frame.info:
    rgba=frame.convert('RGBA');rgb.paste(rgba,mask=rgba.getchannel('A'))
   else:rgb.paste(frame.convert('RGB'))
   pages.append(rgb)
  out=io.BytesIO();pages[0].save(out,format='PDF',save_all=True,append_images=pages[1:]);out.seek(0);writer.append(PdfReader(out))
output=io.BytesIO();writer.write(output);sys.stdout.buffer.write(output.getvalue())
