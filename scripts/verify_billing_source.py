#!/usr/bin/env python3
"""Read-only PHP/native comparisons against the already running local preview. No fixture writes."""
import os,re,subprocess,tempfile
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
def main():
 os.chdir(ROOT);env=os.environ.copy();login=(ROOT/'tmp/admin-login.txt').read_text()
 env.update(DOA_BILLING_SOURCE='1',PLAYWRIGHT_BASE_URL=env.get('PLAYWRIGHT_BASE_URL','http://localhost:62389'),DOA_BROWSER_STAFF_EMAIL=re.search(r'Email:\s*(\S+)',login)[1],DOA_BROWSER_STAFF_PASSWORD=re.search(r'Password:\s*(\S+)',login)[1])
 with tempfile.TemporaryDirectory(prefix='billing-source-',dir=ROOT/'tmp') as folder:
  oracle=Path(folder)/'oracle.json';oracle.write_bytes(subprocess.check_output(['php','scripts/characterize_billing.php',str(ROOT.parent/'doamanager'),'29624','30','2152','2782','8277','7570']));oracle.chmod(0o600);env['DOA_BILLING_ORACLE']=str(oracle)
  subprocess.run(['npx','playwright','test','tests/browser/campaign-billing-source.spec.ts'],env=env,check=True)
if __name__=='__main__':main()
