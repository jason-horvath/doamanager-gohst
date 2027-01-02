#!/usr/bin/env python3
"""Verify Signal planning and encrypted settings in an isolated, freshly migrated database."""
import base64,json,os,secrets,subprocess,signal,socket,tempfile,time,threading
from http.server import BaseHTTPRequestHandler,ThreadingHTTPServer
from urllib.request import urlopen
from pathlib import Path
from urllib.parse import quote
ROOT=Path(__file__).resolve().parents[1]
CONTAINER='doamanager-gohst-postgres'
def main():
 os.chdir(ROOT)
 settings=dict(v.split('=',1) for v in json.loads(subprocess.check_output(['docker','inspect',CONTAINER,'--format','{{json .Config.Env}}'],text=True)) if '=' in v)
 port=subprocess.check_output(['docker','port',CONTAINER,'5432/tcp'],text=True).splitlines()[0].rsplit(':',1)[1]
 name='doamanager_slice_test_'+secrets.token_hex(6);server=None;private=tempfile.TemporaryDirectory(prefix='campaign-map-',dir=ROOT/'tmp')
 class GeminiFixture(BaseHTTPRequestHandler):
  def log_message(self,*args):pass
  def do_POST(self):
   body=json.loads(self.rfile.read(int(self.headers['Content-Length'])))
   source=json.loads(body['contents'][0]['parts'][0]['text'])
   objective=source['criteria'].get('objective','')
   if 'fixture-busy' in self.path:self.send_response(429);self.end_headers();self.wfile.write(b'{"error":"fixture transient capacity"}');return
   if objective=='fixture-failure':self.send_response(503);self.end_headers();self.wfile.write(b'{"error":"fixture unavailable"}');return
   ranked=[{'board_id':v['board_id'],'reason':'proximity'} for v in reversed(source['candidates'])]
   if objective=='fixture-invalid' and ranked:ranked[0]['board_id']=99999999
   result={'modelVersion':'fixture-gemini-version','candidates':[{'finishReason':'STOP','content':{'parts':[{'text':json.dumps({'ranked':ranked})}]}}],'usageMetadata':{'promptTokenCount':100,'candidatesTokenCount':50,'totalTokenCount':150}}
   data=json.dumps(result).encode();self.send_response(200);self.send_header('Content-Type','application/json');self.send_header('Content-Length',str(len(data)));self.end_headers();self.wfile.write(data)
 gemini=ThreadingHTTPServer(('127.0.0.1',0),GeminiFixture);threading.Thread(target=gemini.serve_forever,daemon=True).start()
 env=os.environ.copy();env.update(GOFLAGS='-buildvcs=false',DB_HOST='127.0.0.1',DB_PORT=port,DB_USER=settings['POSTGRES_USER'],DB_PASSWORD=settings['POSTGRES_PASSWORD'],DB_NAME=name,SESSION_STORE='file',SESSION_FILE_PATH=str(Path(private.name)/'sessions'),RATE_LIMIT_ENABLED='false')
 env['DOA_AUDIT_TEST_DSN']='postgresql://'+quote(settings['POSTGRES_USER'],safe='')+':'+quote(settings['POSTGRES_PASSWORD'],safe='')+'@127.0.0.1:'+port+'/'+name+'?sslmode=disable'
 env['DOA_MAP_TEST_DSN']=env['DOA_AUDIT_TEST_DSN']
 env['DOA_GEOGRAPHY_TEST_DSN']=env['DOA_AUDIT_TEST_DSN']
 env['DOA_PLANNER_TEST_DSN']=env['DOA_AUDIT_TEST_DSN']
 env['APP_SETTINGS_ENCRYPTION_KEY']=base64.b64encode(bytes(32)).decode()
 env['DOA_SIGNAL_URL']='http://127.0.0.1:8091'
 env['DOA_SIGNAL_LIVE_URL']='http://127.0.0.1:8091'
 env['DOA_GEMINI_BASE_URL']=f'http://127.0.0.1:{gemini.server_port}'
 # Never inherit real Gemini credentials or models into disposable provider tests.
 for key in ('DOA_GEMINI_API_KEY','DOA_GEMINI_MODEL','DOA_GEMINI_FALLBACK_MODELS'):env[key]=''
 env['CONTRACT_ASSET_ROOT']=str(Path(private.name)/'private-files')
 def run(cmd):
  result=subprocess.run(cmd,env=env,text=True,capture_output=True)
  output=result.stdout+result.stderr
  for k,v in env.items():
   if ('PASSWORD' in k or 'DSN' in k) and v:output=output.replace(v,'[redacted]')
  print(output,flush=True)
  if result.returncode:raise RuntimeError('Verification failed: '+' '.join(cmd))
 subprocess.run(['docker','exec',CONTAINER,'sh','-c','createdb -U "$POSTGRES_USER" "$1"','verify',name],check=True,capture_output=True)
 try:
  run(['go','run','./cmd/migrate','run'])
  run(['go','test','-race','./app/migration','-run','^TestGeographyImport$','-count=1','-v'])
  run(['go','test','-race','./app/repositories/postgres','-run','^TestCampaignMap$','-count=1','-v'])
  run(['go','test','-race','./app/repositories/postgres','-run','^TestGeography$','-count=1','-v'])
  run(['go','test','-race','./app/repositories/postgres','-run','^(TestSignalPlanner|TestIntegrationSettings)$','-count=1','-v'])
  run(['go','test','./app/integrations/signal','-run','TestLiveSignal','-count=1','-v'])
  env.update(DOA_BROWSER_STAFF_EMAIL='audit-browser@example.invalid',DOA_BROWSER_STAFF_PASSWORD=secrets.token_urlsafe(24),DOA_MAP_BROWSER='1',DOA_GEOGRAPHY_BROWSER='1',DOA_PLANNER_BROWSER='1')
  provision=subprocess.run(['go','run','./cmd/admin','-email',env['DOA_BROWSER_STAFF_EMAIL'],'-first-name','Audit','-last-name','Browser','-password-stdin'],env=env,input=env['DOA_BROWSER_STAFF_PASSWORD'],text=True,capture_output=True)
  if provision.returncode:raise RuntimeError('Disposable account provisioning failed')
  with socket.socket()as sock:sock.bind(('127.0.0.1',0));web_port=sock.getsockname()[1]
  env.update(APP_ENV_KEY='production',APP_PORT=str(web_port),APP_URL=f'http://localhost:{web_port}',PLAYWRIGHT_BASE_URL=f'http://localhost:{web_port}')
  with(Path(private.name)/'server.log').open('w')as log:
   server=subprocess.Popen(['go','run','./cmd/web'],env=env,stdout=log,stderr=log,start_new_session=True)
   for _ in range(300):
    try:
     with urlopen(env['APP_URL'],timeout=1):break
    except OSError:
     if server.poll()is not None:raise RuntimeError('Audit verification server stopped')
     time.sleep(.1)
   else:raise RuntimeError('Audit verification server unavailable')
   run(['npx','playwright','test','tests/browser/planner.spec.ts','tests/browser/planner-review.spec.ts','tests/browser/planner-engines.spec.ts','tests/browser/planner-nearby.spec.ts','tests/browser/planner-coverage.spec.ts','tests/browser/planner-discovery.spec.ts','tests/browser/planner-explorer.spec.ts','tests/browser/planner-map.spec.ts','tests/browser/purchase-history.spec.ts','tests/browser/integration-settings.spec.ts'])
 finally:
  if server:
   try:os.killpg(server.pid,signal.SIGTERM);server.wait(timeout=10)
   except ProcessLookupError:pass
   except subprocess.TimeoutExpired:
    try:os.killpg(server.pid,signal.SIGKILL);server.wait(timeout=5)
    except ProcessLookupError:pass
  private.cleanup()
  gemini.shutdown();gemini.server_close()
  subprocess.run(['docker','exec',CONTAINER,'sh','-c','dropdb -f -U "$POSTGRES_USER" "$1"','verify',name],check=True,capture_output=True)
if __name__=='__main__':main()
