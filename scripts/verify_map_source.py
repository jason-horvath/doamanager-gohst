#!/usr/bin/env python3
"""Read-only map comparisons with the already running preview; no fixture/application writes."""
import os,re,json,subprocess,tempfile,time
from urllib.request import urlopen
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
def main():
 os.chdir(ROOT);env=os.environ.copy();login=(ROOT/'tmp/admin-login.txt').read_text();env.update(DOA_MAP_SOURCE='1',PLAYWRIGHT_BASE_URL=env.get('PLAYWRIGHT_BASE_URL','http://localhost:62389'),DOA_BROWSER_STAFF_EMAIL=re.search(r'Email:\s*(\S+)',login)[1],DOA_BROWSER_STAFF_PASSWORD=re.search(r'Password:\s*(\S+)',login)[1])
 with tempfile.TemporaryDirectory(prefix='map-source-',dir=ROOT/'tmp')as folder:
  oracle={}
  for campaign in (29624,50,29662):oracle[str(campaign)]=json.loads(subprocess.check_output(['php','scripts/characterize_campaign_map.php',str(ROOT.parent/'doamanager'),str(campaign)]))
  path=Path(folder)/'oracle.json';path.write_text(json.dumps(oracle));path.chmod(0o600);env['DOA_MAP_ORACLE']=str(path)
  for _ in range(300):
   try:
    with urlopen(env['PLAYWRIGHT_BASE_URL']+'/auth/login',timeout=1):break
   except OSError:time.sleep(.1)
  else:raise RuntimeError('Preview unavailable after waiting for its rebuild')
  subprocess.run(['npx','playwright','test','tests/browser/campaign-map-source.spec.ts'],env=env,check=True)
if __name__=='__main__':main()
