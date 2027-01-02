#!/usr/bin/env python3
"""Exercise reviewed coordinate enrichment only in an isolated, freshly migrated database."""
import base64,json,os,secrets,subprocess,signal,socket,tempfile,time,threading
from http.server import BaseHTTPRequestHandler,ThreadingHTTPServer
from urllib.request import urlopen
from pathlib import Path
from urllib.parse import quote
ROOT=Path(__file__).resolve().parents[1]
CONTAINER='doamanager-gohst-postgres'
class GeocodingFixture(BaseHTTPRequestHandler):
 calls=0
 def log_message(self,*args):pass
 def do_GET(self):
  self.send_response(200);self.send_header('Content-Type','application/json');self.end_headers();self.wfile.write(json.dumps({'calls':type(self).calls}).encode())
 def do_POST(self):
  if self.headers.get('Authorization')!='Bearer fixture-private-geocoding-browser-key' or self.path!='/v2.2/geocode?limit=5':self.send_response(401);self.end_headers();return
  type(self).calls+=1
  try:addresses=json.loads(self.rfile.read(int(self.headers.get('Content-Length',0))))
  except Exception:self.send_response(422);self.end_headers();return
  results={}
  for key,address in addresses.items():
   street=address.get('street','');matches=[]
   if 'NoMatch'not in street:
    approximate='Approx'in street
    matches=[{'formatted_address':', '.join(address.get(k,'')for k in ['street','city','state_province','postal_code','country']),'location':{'lat':40.001,'lng':-75},'accuracy':.6 if approximate else 1,'accuracy_type':'street_center'if approximate else 'rooftop','source':'Offline municipal browser fixture','address_components':{'country':address.get('country','US')}}]
   results[key]={'response':{'results':matches}}
  self.send_response(200);self.send_header('Content-Type','application/json');self.end_headers();self.wfile.write(json.dumps({'results':results}).encode())
def main():
 os.chdir(ROOT)
 settings=dict(v.split('=',1) for v in json.loads(subprocess.check_output(['docker','inspect',CONTAINER,'--format','{{json .Config.Env}}'],text=True)) if '=' in v)
 port=subprocess.check_output(['docker','port',CONTAINER,'5432/tcp'],text=True).splitlines()[0].rsplit(':',1)[1]
 fixture=ThreadingHTTPServer(('127.0.0.1',0),GeocodingFixture);threading.Thread(target=fixture.serve_forever,daemon=True).start()
 name='doamanager_slice_test_'+secrets.token_hex(6);server=None;private=tempfile.TemporaryDirectory(prefix='campaign-map-',dir=ROOT/'tmp')
 env=os.environ.copy();env.update(GOFLAGS='-buildvcs=false',DB_HOST='127.0.0.1',DB_PORT=port,DB_USER=settings['POSTGRES_USER'],DB_PASSWORD=settings['POSTGRES_PASSWORD'],DB_NAME=name,SESSION_STORE='file',SESSION_FILE_PATH=str(Path(private.name)/'sessions'),RATE_LIMIT_ENABLED='false')
 env['DOA_AUDIT_TEST_DSN']='postgresql://'+quote(settings['POSTGRES_USER'],safe='')+':'+quote(settings['POSTGRES_PASSWORD'],safe='')+'@127.0.0.1:'+port+'/'+name+'?sslmode=disable'
 env['DOA_MAP_TEST_DSN']=env['DOA_AUDIT_TEST_DSN']
 env['DOA_PROXIMITY_TEST_DSN']=env['DOA_AUDIT_TEST_DSN']
 env['DOA_LOCATIONS_TEST_DSN']=env['DOA_AUDIT_TEST_DSN']
 env['DOA_GEOCODING_TEST_DSN']=env['DOA_AUDIT_TEST_DSN']
 env['DOA_PHP_FEATURE_ORACLE']='1'
 env['APP_SETTINGS_ENCRYPTION_KEY']=base64.b64encode(bytes(32)).decode()
 env['GEOCODIO_API_KEY']='fixture-private-geocoding-browser-key'
 env['GEOCODING_DAILY_LIMIT']='1000'
 env['GEOCODING_FIXTURE_URL']='http://127.0.0.1:'+str(fixture.server_address[1])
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
  env['DOA_LOCATIONS_WORKBOOK_TEST']='1'
  run(['go','test','-race','./app/locations','./app/storage','-run','Location','-count=1','-v'])
  run(['go','test','-race','./app/integrations/geocodio','-count=1','-v'])
  run(['go','test','-race','./app/proximity','./app/planner','./app/services','-count=1','-v'])
  run(['go','test','-race','./app/repositories/postgres','-run','^TestCampaignMap$','-count=1','-v'])
  run(['go','test','-race','./app/repositories/postgres','-run','^TestProximity$','-count=1','-v'])
  run(['go','test','-race','./app/repositories/postgres','-run','^TestLocations$','-count=1','-v'])
  run(['go','test','-race','./app/repositories/postgres','-run','^TestGeocoding$','-count=1','-v'])
  run(['npm','run','build'])
  env.update(DOA_BROWSER_STAFF_EMAIL='audit-browser@example.invalid',DOA_BROWSER_STAFF_PASSWORD=secrets.token_urlsafe(24),DOA_GEOCODING_BROWSER='1')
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
   run(['npx','playwright','test','tests/browser/geocoding.spec.ts'])
 finally:
  if server:
   try:os.killpg(server.pid,signal.SIGTERM);server.wait(timeout=10)
   except ProcessLookupError:pass
   except subprocess.TimeoutExpired:
    try:os.killpg(server.pid,signal.SIGKILL);server.wait(timeout=5)
    except ProcessLookupError:pass
  if (Path(private.name)/'server.log').exists():
   (ROOT/'tmp/geocoding-qa').mkdir(exist_ok=True);(ROOT/'tmp/geocoding-qa/server.log').write_text((Path(private.name)/'server.log').read_text())
  private.cleanup()
  fixture.shutdown();fixture.server_close()
  subprocess.run(['docker','exec',CONTAINER,'sh','-c','dropdb -f -U "$POSTGRES_USER" "$1"','verify',name],check=True,capture_output=True)
if __name__=='__main__':main()
