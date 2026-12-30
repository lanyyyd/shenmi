"""Normal browser account activity write-pressure observation, local SQLite only."""
import os,sys,socket,subprocess,tempfile,time,uuid,sqlite3
from pathlib import Path
from urllib.request import urlopen
from urllib.parse import urlparse
from playwright.sync_api import sync_playwright,expect
if len(sys.argv)==5: mode,exe,root,chrome=sys.argv[1:]
else: mode='fixed';exe=os.environ['GATEWAY'];root=Path(__file__).resolve().parents[1];chrome=os.environ['CHROMIUM']
assert mode in ('baseline','fixed')
with tempfile.TemporaryDirectory(prefix='qa-session-') as d:
 with socket.socket() as s:s.bind(('127.0.0.1',0));port=s.getsockname()[1]
 base='http://127.0.0.1:'+str(port);db=Path(d)/'qa.db'
 env=dict(os.environ,EYA_DATA_DIR=d,EYA_DB_PATH=str(db),EYA_WEB_DIR=str(Path(root)/'web'),EYA_SECRET_KEY=uuid.uuid4().hex,EYA_ADMIN_USERNAME='qa_poll_admin',EYA_ADMIN_PASSWORD=uuid.uuid4().hex,EYA_INVITE_REQUIRED='0',HTTP_PROXY='http://127.0.0.1:1',HTTPS_PROXY='http://127.0.0.1:1',ALL_PROXY='http://127.0.0.1:1',NO_PROXY='127.0.0.1,localhost',http_proxy='http://127.0.0.1:1',https_proxy='http://127.0.0.1:1',all_proxy='http://127.0.0.1:1',no_proxy='127.0.0.1,localhost')
 proc=subprocess.Popen([exe,'-addr','127.0.0.1:'+str(port)],env=env,cwd=root,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
 try:
  for _ in range(120):
   try:
    with urlopen(base+'/health',timeout=.2) as r:
     if r.status==200:break
   except OSError:time.sleep(.07)
  else:raise RuntimeError('health timeout')
  with sync_playwright() as play:
   b=play.chromium.launch(executable_path=chrome,args=['--disable-background-networking','--no-sandbox']);c=b.new_context();c.route('**/*',lambda r:r.continue_() if urlparse(r.request.url).netloc==urlparse(base).netloc else r.abort());p=c.new_page()
   p.goto(base+'/');p.locator('#tabReg').click();p.locator('#regUser').fill('qa_poll_member');p.locator('#regPass').fill(uuid.uuid4().hex);p.locator('#authBtn').click();expect(p.locator('#app')).to_be_visible();p.wait_for_function('transportReady()')
   # Move the same signed-in browser to a real service API page to avoid unrelated UI polling.
   p.goto(base+'/api/me'); assert 'qa_poll_member' in p.locator('body').inner_text()
   with sqlite3.connect(db, timeout=5) as con:
    uid=con.execute("SELECT id FROM users WHERE username='qa_poll_member'").fetchone()[0]
    con.execute('UPDATE sessions SET last_seen=? WHERE user_id=?',(int(time.time()*1000)-60000,uid))
    con.execute('CREATE TABLE qa_activity_write(n INTEGER)');con.execute('INSERT INTO qa_activity_write VALUES(0)')
    con.execute('CREATE TRIGGER qa_activity_count AFTER UPDATE OF last_seen ON sessions BEGIN UPDATE qa_activity_write SET n=n+1; END;')
   status=p.evaluate("async()=>{const r=[];for(let i=0;i<30;i++){let x=await fetch('/api/me',{cache:'no-store'}); let d=await x.json();r.push([x.status,d.user?.username]);}return r}")
   assert all(x==[200,'qa_poll_member'] for x in status),status
   with sqlite3.connect(db,timeout=5) as con: n=con.execute('SELECT n FROM qa_activity_write').fetchone()[0];seen=con.execute('SELECT max(last_seen) FROM sessions WHERE user_id=?',(uid,)).fetchone()[0]
   assert int(time.time()*1000)-seen<5000
   if mode=='baseline':assert n==30,n
   else:assert n==1,n
   print(f'PASS {mode}: 30 actual authenticated /api/me responses, session last_seen writes={n}, last activity remains fresh',flush=True)
   b.close()
 finally:proc.terminate();proc.wait(timeout=10)
