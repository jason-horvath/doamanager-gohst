#!/usr/bin/env python3
"""Confirmation delivery acceptance on a fresh disposable database, never the working database."""
import json,os,secrets,signal,socket,subprocess,tempfile,time,ssl,socketserver,threading,hashlib
from pathlib import Path
from urllib.parse import quote
from urllib.request import urlopen
ROOT=Path(__file__).resolve().parents[1]
def main(proposal=False,rfp_archive=False,sendgrid_assets=False,mail_attachments=False,mail_coordination=False):
 os.chdir(ROOT);container='doamanager-gohst-postgres'
 settings=dict(v.split('=',1)for v in json.loads(subprocess.check_output(['docker','inspect',container,'--format','{{json .Config.Env}}'],text=True))if'='in v)
 port=subprocess.check_output(['docker','port',container,'5432/tcp'],text=True).splitlines()[0].rsplit(':',1)[1]
 name='doamanager_slice_test_'+secrets.token_hex(6);server=None;smtp_server=None;provider_server=None
 with tempfile.TemporaryDirectory(prefix='confirmations-',dir=ROOT/'tmp')as private:
  env=os.environ.copy();env.update(GOFLAGS='-buildvcs=false',DB_HOST='127.0.0.1',DB_PORT=port,DB_USER=settings['POSTGRES_USER'],DB_PASSWORD=settings['POSTGRES_PASSWORD'],DB_NAME=name,SESSION_STORE='file',SESSION_FILE_PATH=private+'/sessions',RATE_LIMIT_ENABLED='false',CONTRACT_ASSET_ROOT=private+'/files')
  env['DOA_CONFIRMATIONS_LARGE']='0'
  env['APP_SETTINGS_ENCRYPTION_KEY']='AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA='
  env['DOA_DELIVERY_EVIDENCE']=str(Path(private)/'confirmation-delivery-backend.json') if proposal else str(ROOT/'.ai/project/migration/evidence/confirmation-delivery-backend.json')
  env['DOA_MAIL_COORDINATION_EVIDENCE']=str(ROOT/'.ai/project/migration/evidence/staff-coordination-backend.json')
  env['DOA_MAIL_ATTACHMENTS_EVIDENCE']=str(ROOT/'.ai/project/migration/evidence/outgoing-mail-attachments-backend.json')
  env['DOA_SENDGRID_ASSETS_EVIDENCE']=str(ROOT/'.ai/project/migration/evidence/sendgrid-assets-backend.json')
  env['DOA_RFP_MAIL_EVIDENCE']=str(ROOT/'.ai/project/migration/evidence/rfp-mail-archive-backend.json')
  env['DOA_PROPOSAL_MAIL_EVIDENCE']=str(ROOT/'.ai/project/migration/evidence/proposal-email-queue-backend.json')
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
   run(['go','test','-race','./app/maildelivery','./app/integrations/confirmationsmtp','-count=1','-v'])
   run(['go','test','-race','./app/repositories/postgres','-run','^TestMailCoordination$' if mail_coordination else '^TestMailAttachments$' if mail_attachments else '^TestSendGridAssets$' if sendgrid_assets else '^TestRFPMailArchive$' if rfp_archive else '^TestProposalMailQueue$' if proposal else '^TestConfirmationDelivery$','-count=1','-v'])
   if sendgrid_assets:run(['go','test','-race','./app/integrations/sendgrid','./app/storage','-count=1'])
   if os.environ.get('DOA_DELIVERY_BACKEND_ONLY')=='1':return
   # A private trusted TLS relay receives mail locally; no real SMTP credentials are inherited.
   cert=private+'/smtp-cert.pem';key=private+'/smtp-key.pem'
   run(['openssl','req','-x509','-newkey','rsa:2048','-nodes','-keyout',key,'-out',cert,'-days','1','-subj','/CN=localhost','-addext','subjectAltName=IP:127.0.0.1'])
   os.chmod(key,0o600);observed=[];observed_lock=threading.Lock()
   tls=ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER);tls.load_cert_chain(cert,key)
   class Relay(socketserver.ThreadingTCPServer):
    allow_reuse_address=True;daemon_threads=True
    def get_request(self):
     connection,address=super().get_request()
     return tls.wrap_socket(connection,server_side=True),address
   class Handler(socketserver.StreamRequestHandler):
    def handle(self):
     self.wfile.write(b'220 fixture ESMTP\r\n');to=''
     while True:
      line=self.rfile.readline()
      if not line:return
      verb=line.split(b' ',1)[0].strip().upper()
      if verb==b'EHLO':self.wfile.write(b'250-fixture\r\n250 8BITMIME\r\n')
      elif verb in (b'HELO',b'MAIL',b'RSET'):self.wfile.write(b'250 OK\r\n')
      elif verb==b'RCPT':
       to=line.decode().strip();self.wfile.write(b'250 OK\r\n')
      elif verb==b'DATA':
       self.wfile.write(b'354 Send body\r\n');parts=[]
       while True:
        body=self.rfile.readline()
        if not body:return
        if body==b'.\r\n':break
        parts.append(body[1:]if body.startswith(b'..')else body)
       message=b''.join(parts)
       with observed_lock:observed.append({'envelope':to,'sha256':hashlib.sha256(message).hexdigest()})
       self.wfile.write(b'250 2.0.0 fixture accepted\r\n')
      elif verb==b'QUIT':self.wfile.write(b'221 Bye\r\n');return
      else:self.wfile.write(b'502 Unsupported fixture command\r\n')
   smtp_server=Relay(('127.0.0.1',0),Handler);threading.Thread(target=smtp_server.serve_forever,daemon=True).start()
   for setting in ('MAIL_SMTP_USER','MAIL_SMTP_PASSWORD','MAIL_REPLY_TO'):env[setting]=''
   env.update(MAIL_ENABLED='true',MAIL_SMTP_HOST='127.0.0.1',MAIL_SMTP_PORT=str(smtp_server.server_address[1]),MAIL_SMTP_SECURITY='tls',MAIL_SMTP_CA_FILE=cert,MAIL_FROM='sender@example.invalid',MAIL_FROM_NAME='DOA Manager',MAIL_PORTAL_URL='https://vendor.example.invalid')
   if sendgrid_assets:
    from http.server import ThreadingHTTPServer,BaseHTTPRequestHandler
    provider_observed=[]
    class Provider(BaseHTTPRequestHandler):
     def log_message(self,*args):pass
     def do_POST(self):
      raw=self.rfile.read(int(self.headers['Content-Length']));body=json.loads(raw)
      sandbox=body.get('mail_settings',{}).get('sandbox_mode',{}).get('enable',False)
      with observed_lock:provider_observed.append({'sha256':hashlib.sha256(raw).hexdigest(),'sandbox':sandbox})
      self.send_response(200 if sandbox else 202);self.send_header('X-Message-ID','fixture-browser-provider');self.end_headers()
    provider_server=ThreadingHTTPServer(('127.0.0.1',0),Provider);threading.Thread(target=provider_server.serve_forever,daemon=True).start()
    env.update(MAIL_PROVIDER='sendgrid',SENDGRID_API_KEY='SG.fixture-private-key',SENDGRID_FIXTURE_URL='http://127.0.0.1:'+str(provider_server.server_port),DOA_SENDGRID_FIXTURE='1',DOA_SENDGRID_ASSETS_BROWSER='1')
   else:env['MAIL_PROVIDER']='smtp'
   run(['npm','run','build'])
   env['DOA_MAIL_COORDINATION_BROWSER']='1' if mail_coordination else '0'
   env.update(DOA_BROWSER_STAFF_EMAIL='delivery-browser@example.invalid',DOA_BROWSER_STAFF_PASSWORD=secrets.token_urlsafe(24),DOA_CONFIRMATION_DELIVERY_BROWSER='1',DOA_PROPOSAL_MAIL_BROWSER='1' if proposal else '0',DOA_RFP_MAIL_ARCHIVE_BROWSER='1' if rfp_archive else '0',DOA_MAIL_ATTACHMENTS_BROWSER='1' if mail_attachments else '0')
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
    run(['npx','playwright','test','tests/browser/mail-coordination.spec.ts' if mail_coordination else 'tests/browser/mail-attachments.spec.ts' if mail_attachments else 'tests/browser/sendgrid-assets.spec.ts' if sendgrid_assets else 'tests/browser/rfp-mail-archive.spec.ts' if rfp_archive else 'tests/browser/proposal-email-queue.spec.ts' if proposal else 'tests/browser/confirmation-delivery.spec.ts'])
    browser_path=ROOT/('.ai/project/migration/evidence/staff-coordination-browser.json' if mail_coordination else '.ai/project/migration/evidence/outgoing-mail-attachments-browser.json' if mail_attachments else '.ai/project/migration/evidence/sendgrid-assets-browser.json' if sendgrid_assets else '.ai/project/migration/evidence/rfp-mail-archive-browser.json' if rfp_archive else '.ai/project/migration/evidence/proposal-email-queue-browser.json' if proposal else '.ai/project/migration/evidence/confirmation-delivery-browser.json')
    browser=json.loads(browser_path.read_text())
    with observed_lock:captured=list(observed)
    if sendgrid_assets:
     with observed_lock:provider_captured=list(provider_observed)
     delivered=[v for v in provider_captured if not v['sandbox']]
     if len(delivered)!=1 or delivered[0]['sha256']!=browser['retained_request_sha256']:raise RuntimeError('Exact retained local SendGrid request was not established')
     if not any(v['sandbox']for v in provider_captured):raise RuntimeError('Sandbox validation was not exercised')
     if captured:raise RuntimeError('SendGrid dispatched to SMTP unexpectedly')
     browser['exact_retained_request_received_by_local_provider']=True
    else:
     if len(captured)!=1 or captured[0]['sha256']!=browser['retained_mime_sha256']:raise RuntimeError('Exact retained TLS SMTP delivery was not established')
     browser['exact_retained_mime_received_by_trusted_tls_fixture']=True
    browser_path.write_text(json.dumps(browser,indent=2)+'\n')
  finally:
   if (sendgrid_assets or mail_attachments or mail_coordination) and Path(private+'/server.log').exists():
    (ROOT/'tmp/sendgrid-fixture-server.log').write_bytes(Path(private+'/server.log').read_bytes());os.chmod(ROOT/'tmp/sendgrid-fixture-server.log',0o600)
   if provider_server:provider_server.shutdown();provider_server.server_close()
   if smtp_server:smtp_server.shutdown();smtp_server.server_close()
   if server:
    try:os.killpg(server.pid,signal.SIGTERM);server.wait(timeout=10)
    except ProcessLookupError:pass
    except subprocess.TimeoutExpired:
     try:os.killpg(server.pid,signal.SIGKILL);server.wait(timeout=5)
     except ProcessLookupError:pass
   subprocess.run(['docker','exec',container,'sh','-c','dropdb -f -U "$POSTGRES_USER" "$1"','verify',name],check=True,capture_output=True)
if __name__=='__main__':main()
