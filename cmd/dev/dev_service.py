#!/usr/bin/env python3
"""Manage one checkout's background dev environment independently of the terminal."""
import hashlib,json,os,plistlib,subprocess,sys,time
from pathlib import Path
from urllib.request import urlopen

ROOT=Path(__file__).resolve().parents[2]
LABEL='com.gohst.dev.'+hashlib.sha256(str(ROOT).encode()).hexdigest()[:12]
DOMAIN='gui/'+str(os.getuid())
SERVICE=DOMAIN+'/'+LABEL
PLIST=ROOT/'tmp/dev-service.plist'

def run(args,**kwargs):
 return subprocess.run(args,text=True,capture_output=True,**kwargs)

def loaded():
 return run(['launchctl','print',SERVICE]).returncode==0

def settings():
 script='import "dotenv/config"; console.log(JSON.stringify({app:process.env.APP_URL||`http://localhost:${process.env.APP_PORT||3030}`,vite:process.env.VITE_ORIGIN||`http://localhost:${process.env.VITE_PORT||5173}`}))'
 result=run(['node','--input-type=module','-e',script],cwd=ROOT)
 if result.returncode:raise RuntimeError('Unable to read development settings; check Node and .env.')
 return json.loads(result.stdout)

def reachable(url):
 try:
  with urlopen(url,timeout=2) as response:return response.status==200
 except OSError:return False

def start():
 if not loaded():
  PLIST.parent.mkdir(exist_ok=True)
  job={'Label':LABEL,'ProgramArguments':['/bin/bash',str(ROOT/'cmd/dev/dev_service_run')],
   'WorkingDirectory':str(ROOT),'EnvironmentVariables':{'PATH':os.environ.get('PATH','/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin')},
   'RunAtLoad':True,'KeepAlive':True,'ThrottleInterval':5,
   'StandardOutPath':str(ROOT/'tmp/dev-service.log'),'StandardErrorPath':str(ROOT/'tmp/dev-service.log')}
  with PLIST.open('wb') as output:plistlib.dump(job,output)
  PLIST.chmod(0o600)
  result=run(['launchctl','bootstrap',DOMAIN,str(PLIST)])
  if result.returncode:raise RuntimeError('Could not start the local launchd service: '+result.stderr.strip())
 config=settings()
 for _ in range(100):
  if reachable(config['app']+'/auth/login') and reachable(config['vite']+'/@vite/client'):
   print('Development service ready; it continues running after Codex or the terminal closes.')
   status();return
  time.sleep(.2)
 raise RuntimeError('Service started but is not ready. Run ./gohst dev:logs to inspect build/startup errors.')

def status():
 config=settings()
 print('Service: '+('loaded' if loaded() else 'stopped'))
 for label,url,path in [('Go',config['app'],'/auth/login'),('Vite',config['vite'],'/@vite/client')]:
  print(label+': '+url+' — '+('ready' if reachable(url+path) else 'not reachable'))
 print('Logs: '+str(ROOT/'tmp/dev-service.log'))

def stop():
 if loaded():
  result=run(['launchctl','bootout',SERVICE])
  if result.returncode:raise RuntimeError('Could not stop this checkout’s service: '+result.stderr.strip())
 print('Development service stopped. Database services were left running.')

def main():
 if sys.platform!='darwin':raise RuntimeError('Background service commands currently require macOS. Use ./gohst dev in your terminal on other platforms.')
 command=sys.argv[1] if len(sys.argv)>1 else 'status'
 if command=='running':sys.exit(0 if loaded() else 1)
 if command=='start':start()
 elif command=='status':status()
 elif command=='stop':stop()
 elif command=='logs':
  paths=[ROOT/'tmp/dev-service.log',ROOT/'tmp/gohst.log',ROOT/'tmp/vite.log']
  for path in paths:path.parent.mkdir(exist_ok=True);path.touch(exist_ok=True)
  os.execvp('tail',['tail','-n','50','-F']+[str(p) for p in paths])
 else:raise RuntimeError('Usage: dev_service.py start|status|stop|logs')

if __name__=='__main__':
 try:main()
 except (RuntimeError,OSError) as error:print(str(error),file=sys.stderr);sys.exit(1)
