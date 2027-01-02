#!/usr/bin/env python3
"""Read-only main acceptance: admin mail setup, disabled delivery and retained archive."""
import os,re,subprocess
from pathlib import Path
root=Path(__file__).resolve().parents[1]
if __name__=='__main__':
 os.chdir(root);login=(root/'tmp/admin-login.txt').read_text();env=os.environ.copy();env.update(DOA_SENDGRID_SOURCE='1',PLAYWRIGHT_BASE_URL='http://localhost:62389',DOA_BROWSER_STAFF_EMAIL=re.search(r'Email:\s*(\S+)',login)[1],DOA_BROWSER_STAFF_PASSWORD=re.search(r'Password:\s*(\S+)',login)[1])
 subprocess.run(['npx','playwright','test','tests/browser/sendgrid-source.spec.ts'],env=env,check=True)
