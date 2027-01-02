#!/usr/bin/env python3
"""Current-form integration checks on a disposable DB and local provider fixtures."""
import json,os,secrets,signal,socket,subprocess,tempfile,threading,time
from http.server import BaseHTTPRequestHandler,ThreadingHTTPServer
from pathlib import Path
from urllib.parse import quote
from urllib.request import urlopen
ROOT=Path(__file__).resolve().parents[1]
def main():
 os.chdir(ROOT);container='doamanager-gohst-postgres';settings=dict(v.split('=',1)for v in json.loads(subprocess.check_output(['docker','inspect',container,'--format','{{json .Config.Env}}'],text=True))if'='in v);port=subprocess.check_output(['docker','port',container,'5432/tcp'],text=True).splitlines()[0].rsplit(':',1)[1];name='doamanager_slice_test_'+secrets.token_hex(6);server=None
 with tempfile.TemporaryDirectory(prefix='integration-probes-',dir=ROOT/'tmp')as private:
  observed=[];lock=threading.Lock()
  class Provider(BaseHTTPRequestHandler):
   def log_message(self,*args):pass
   def do_GET(self):
    if self.path=='/health':body={'status':'ok','service':'doa-signal'}
    elif self.path.startswith('/v1beta/models/'):
     with lock:observed.append({'provider':'gemini','entered_key_used':self.headers.get('x-goog-api-key')=='browser-entered-fixture-key'})
     body={'name':self.path.removeprefix('/v1beta/'),'supportedGenerationMethods':['generateContent']}
    else:self.send_response(404);self.end_headers();return
    raw=json.dumps(body).encode();self.send_response(200);self.send_header('Content-Type','application/json');self.end_headers();self.wfile.write(raw)
   def do_POST(self):
    raw=self.rfile.read(int(self.headers.get('Content-Length',0)));v=json.loads(raw)
    if self.path=='/rank/boards':
     with lock:observed.append({'provider':'signal','candidates':len(v['candidates'])})
     body={'proposalId':v['proposalId'],'modelKey':v['modelKey'],'modelVersion':'browser-trained-fixture','ranked':[{'billboardId':b['billboardId'],'score':1,'displayScore':80,'rank':i+1,'modelUsed':'browser-trained-fixture'}for i,b in enumerate(v['candidates'])],'selected':[]}
    else:self.send_response(404);self.end_headers();return
    self.send_response(200);self.send_header('Content-Type','application/json');self.end_headers();self.wfile.write(json.dumps(body).encode())
  fixture=ThreadingHTTPServer(('127.0.0.1',0),Provider);threading.Thread(target=fixture.serve_forever,daemon=True).start();fixture_url='http://127.0.0.1:'+str(fixture.server_port)
  env=os.environ.copy();env.update(GOFLAGS='-buildvcs=false',DB_HOST='127.0.0.1',DB_PORT=port,DB_USER=settings['POSTGRES_USER'],DB_PASSWORD=settings['POSTGRES_PASSWORD'],DB_NAME=name,SESSION_STORE='file',SESSION_FILE_PATH=private+'/sessions',RATE_LIMIT_ENABLED='false',APP_SETTINGS_ENCRYPTION_KEY='AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=')
  env['DOA_INTEGRATION_TEST_DSN']='postgresql://'+quote(settings['POSTGRES_USER'],safe='')+':'+quote(settings['POSTGRES_PASSWORD'],safe='')+'@127.0.0.1:'+port+'/'+name+'?sslmode=disable';env['DOA_INTEGRATION_PROBE_EVIDENCE']=str(ROOT/'.ai/project/migration/evidence/integration-probes-backend.json')
  def run(cmd):
   r=subprocess.run(cmd,env=env,text=True,capture_output=True);out=r.stdout+r.stderr
   for k,v in env.items():
    if ('PASSWORD'in k or 'DSN'in k)and v:out=out.replace(v,'[redacted]')
   print(out,flush=True)
   if r.returncode:raise RuntimeError('Verification failed: '+' '.join(cmd))
  subprocess.run(['docker','exec',container,'sh','-c','createdb -U "$POSTGRES_USER" "$1"','verify',name],check=True,capture_output=True)
  try:
   run(['go','run','./cmd/migrate','run']);run(['go','test','-race','./app/integrations/checks','./app/services','-count=1']);run(['go','test','-race','./app/repositories/postgres','-run','^TestIntegrationProbes$','-count=1','-v'])
   if os.environ.get('DOA_PROBE_BACKEND_ONLY')=='1':return
   run(['npm','run','build']);env.update(DOA_BROWSER_STAFF_EMAIL='probe-browser@example.invalid',DOA_BROWSER_STAFF_PASSWORD=secrets.token_urlsafe(24),DOA_INTEGRATION_PROBE_BROWSER='1',DOA_INTEGRATION_PROBE_FIXTURE='1',INTEGRATION_PROBE_FIXTURE_URL=fixture_url,DOA_TEST_SIGNAL_URL=fixture_url)
   for key in ('DOA_SIGNAL_URL','DOA_SIGNAL_MODEL_KEY','DOA_GEMINI_API_KEY','DOA_GEMINI_MODEL','DOA_GEMINI_FALLBACK_MODELS'):env.pop(key,None)
   r=subprocess.run(['go','run','./cmd/admin','-email',env['DOA_BROWSER_STAFF_EMAIL'],'-first-name','Integration','-last-name','Browser','-password-stdin'],input=env['DOA_BROWSER_STAFF_PASSWORD'],text=True,env=env,capture_output=True)
   if r.returncode:raise RuntimeError('Disposable browser provisioning failed')
   with socket.socket()as sock:sock.bind(('127.0.0.1',0));web_port=sock.getsockname()[1]
   env.update(APP_ENV_KEY='production',APP_PORT=str(web_port),APP_URL='http://localhost:'+str(web_port),PLAYWRIGHT_BASE_URL='http://localhost:'+str(web_port))
   with open(private+'/server.log','w')as log:
    server=subprocess.Popen(['go','run','./cmd/web'],env=env,stdout=log,stderr=log,start_new_session=True)
    for _ in range(300):
     try:
      with urlopen(env['APP_URL'],timeout=1):break
     except OSError:
      if server.poll()is not None:raise RuntimeError('Integration probe server stopped')
      time.sleep(.1)
    else:raise RuntimeError('Integration probe server unavailable')
    run(['npx','playwright','test','tests/browser/integration-probes.spec.ts'])
    with lock:facts=list(observed)
    if len([x for x in facts if x['provider']=='signal'])!=1 or len([x for x in facts if x['provider']=='gemini' and x['entered_key_used']])!=1:raise RuntimeError('Current form values were not verified against local providers')
    path=ROOT/'.ai/project/migration/evidence/integration-probes-browser.json';report=json.loads(path.read_text());report['local_fixture_requests']=facts;path.write_text(json.dumps(report,indent=2)+'\n')
  finally:
   if Path(private+'/server.log').exists():
    target=ROOT/'tmp/integration-probes-server.log';target.write_bytes(Path(private+'/server.log').read_bytes());target.chmod(0o600)
   if server:
    try:os.killpg(server.pid,signal.SIGTERM);server.wait(timeout=10)
    except ProcessLookupError:pass
    except subprocess.TimeoutExpired:os.killpg(server.pid,signal.SIGKILL);server.wait(timeout=5)
   fixture.shutdown();fixture.server_close();subprocess.run(['docker','exec',container,'sh','-c','dropdb -f -U "$POSTGRES_USER" "$1"','verify',name],check=True,capture_output=True)
if __name__=='__main__':main()
