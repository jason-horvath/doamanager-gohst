#!/usr/bin/env python3
"""Hold/reconfirmation acceptance on a fresh disposable database, never the working database."""
import json,os,secrets,signal,socket,subprocess,tempfile,time
from pathlib import Path
from urllib.parse import quote
from urllib.request import urlopen
ROOT=Path(__file__).resolve().parents[1]
def main():
 os.chdir(ROOT);container='doamanager-gohst-postgres'
 settings=dict(v.split('=',1)for v in json.loads(subprocess.check_output(['docker','inspect',container,'--format','{{json .Config.Env}}'],text=True))if'='in v)
 port=subprocess.check_output(['docker','port',container,'5432/tcp'],text=True).splitlines()[0].rsplit(':',1)[1]
 name='doamanager_slice_test_'+secrets.token_hex(6);server=None
 with tempfile.TemporaryDirectory(prefix='confirmations-',dir=ROOT/'tmp')as private:
  env=os.environ.copy();env.update(GOFLAGS='-buildvcs=false',DB_HOST='127.0.0.1',DB_PORT=port,DB_USER=settings['POSTGRES_USER'],DB_PASSWORD=settings['POSTGRES_PASSWORD'],DB_NAME=name,SESSION_STORE='file',SESSION_FILE_PATH=private+'/sessions',RATE_LIMIT_ENABLED='false',CONTRACT_ASSET_ROOT=private+'/files')
  env['DOA_CONFIRMATIONS_LARGE']='1'
  env['DOA_BROWSER_VENDOR_PASSWORD']=secrets.token_urlsafe(24)
  env['DOA_BROWSER_VENDOR_EMAIL']='holds-vendor-0@example.invalid'
  env['DOA_CONFIRMATIONS_TEST_DSN']='postgresql://'+quote(settings['POSTGRES_USER'],safe='')+':'+quote(settings['POSTGRES_PASSWORD'],safe='')+'@127.0.0.1:'+port+'/'+name+'?sslmode=disable'
  def run(cmd):
   result=subprocess.run(cmd,env=env,text=True,capture_output=True);out=result.stdout+result.stderr
   for k,v in env.items():
    if ('PASSWORD'in k or'DSN'in k)and v:out=out.replace(v,'[redacted]')
   print(out,flush=True)
   if result.returncode:raise RuntimeError('Verification failed: '+' '.join(cmd))
  subprocess.run(['docker','exec',container,'sh','-c','createdb -U "$POSTGRES_USER" "$1"','verify',name],check=True,capture_output=True)
  try:
   run(['go','run','./cmd/migrate','run'])
   run(['go','test','-race','./app/confirmation','./app/services','-run','Confirmation','-count=1','-v'])
   run(['go','test','-race','./app/repositories/postgres','-run','^TestConfirmations$','-count=1','-v'])
   if os.environ.get('DOA_CONFIRMATIONS_BACKEND_ONLY')=='1':return
   run(['npm','run','build'])
   env.update(DOA_BROWSER_STAFF_EMAIL='confirmations-browser@example.invalid',DOA_BROWSER_STAFF_PASSWORD=secrets.token_urlsafe(24),DOA_CONFIRMATIONS_BROWSER='1')
   result=subprocess.run(['go','run','./cmd/admin','-email',env['DOA_BROWSER_STAFF_EMAIL'],'-first-name','Confirmations','-last-name','Browser','-password-stdin'],env=env,input=env['DOA_BROWSER_STAFF_PASSWORD'],text=True,capture_output=True)
   if result.returncode:raise RuntimeError('Disposable account provisioning failed')
   with socket.socket()as sock:sock.bind(('127.0.0.1',0));webport=sock.getsockname()[1]
   env.update(APP_ENV_KEY='production',APP_PORT=str(webport),APP_URL=f'http://localhost:{webport}',PLAYWRIGHT_BASE_URL=f'http://localhost:{webport}')
   with open(private+'/server.log','w')as log:
    server=subprocess.Popen(['go','run','./cmd/web'],env=env,stdout=log,stderr=log,start_new_session=True)
    for _ in range(300):
     try:
      with urlopen(env['APP_URL'],timeout=1):break
     except OSError:
      if server.poll()is not None:raise RuntimeError('Acceptance server stopped')
      time.sleep(.1)
    else:raise RuntimeError('Acceptance server unavailable')
    run(['npx','playwright','test','tests/browser/confirmations.spec.ts'])
  finally:
   if server:
    try:os.killpg(server.pid,signal.SIGTERM);server.wait(timeout=10)
    except ProcessLookupError:pass
    except subprocess.TimeoutExpired:
     try:os.killpg(server.pid,signal.SIGKILL);server.wait(timeout=5)
     except ProcessLookupError:pass
   subprocess.run(['docker','exec',container,'sh','-c','dropdb -f -U "$POSTGRES_USER" "$1"','verify',name],check=True,capture_output=True)
if __name__=='__main__':main()
