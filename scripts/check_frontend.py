#!/usr/bin/env python3
"""Enforce the application browser-source boundary; Vite output is generated JavaScript."""
from pathlib import Path
import re,sys
root=Path(__file__).resolve().parents[1]
errors=[]
for folder in ('assets','public','static'):
 for path in (root/folder).rglob('*'):
  if folder=='static' and path.is_relative_to(root/'static/dist'):continue
  if path.is_file() and path.suffix.lower() in ('.js','.jsx','.mjs','.cjs'):
   errors.append(f'{path.relative_to(root)}: browser source must be TypeScript')
for path in (root/'views').rglob('*.templ'):
 text=path.read_text()
 if re.search(r'\btype\s*=\s*["\']file["\']',text,re.I) and path!=root/'views/components/forms/upload.templ':errors.append(f'{path.relative_to(root)}: compose the shared dotted UploadArea instead of a bare file input')
 if re.search(r'<script\b(?![^>]*type=["\']application/(?:ld\+)?json["\'])',text,re.I):errors.append(f'{path.relative_to(root)}: declare a TypeScript asset instead of an inline script')
 if re.search(r'\bon(?:click|change|submit|load|input|error|mouseover|mouseout)\s*=',text,re.I):errors.append(f'{path.relative_to(root)}: move inline behavior into TypeScript')
if errors:print('\n'.join(errors),file=sys.stderr);sys.exit(1)
print('Browser sources: TypeScript; templates: no inline executable behavior.')
