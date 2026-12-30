"""QA 2026-12-29: actual browser + actual gateway + anonymous third context. Local synthetic data only.
Usage: qa_static_browser.py baseline|fixed GATEWAY SOURCE EVIDENCE_DIR CHROMIUM
"""
import base64, hashlib, os, socket, subprocess, sys, tempfile, time, uuid
from pathlib import Path
from urllib.parse import urlparse
from urllib.request import urlopen
from playwright.sync_api import sync_playwright, expect, Error
if len(sys.argv)==6:
 mode,exe,source,evidence,chrome=sys.argv[1:]
else:
 mode='fixed'; exe=os.environ['GATEWAY']; source=Path(__file__).resolve().parents[1]; chrome=os.environ['CHROMIUM']; evidence=os.getenv('QA_EVIDENCE_DIR',tempfile.mkdtemp(prefix='qa-static-evidence-'))
source,evidence=Path(source),Path(evidence); evidence.mkdir(parents=True,exist_ok=True)
assert mode in ('baseline','fixed')
marker='QA-PRIVATE-ATTACHMENT-'+uuid.uuid4().hex
raw=marker.encode()
html=b'<!doctype html><title>QA local attachment</title><p>Local harmless HTML fixture.</p><script>document.documentElement.dataset.qaUpload="executed"</script>'
png=base64.b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=')
with socket.socket() as s: s.bind(('127.0.0.1',0)); port=s.getsockname()[1]
base='http://127.0.0.1:'+str(port)
with tempfile.TemporaryDirectory(prefix='qa-static-') as td:
 env=dict(os.environ,EYA_DATA_DIR=td,EYA_DB_PATH=td+'/qa.db',EYA_WEB_DIR=str(source/'web'),EYA_SECRET_KEY=uuid.uuid4().hex,EYA_ADMIN_USERNAME='qa_fixture_admin',EYA_ADMIN_PASSWORD=uuid.uuid4().hex,EYA_INVITE_REQUIRED='0',EYA_ALLOW_LOCAL_AUTH='0',HTTP_PROXY='http://127.0.0.1:1',HTTPS_PROXY='http://127.0.0.1:1',ALL_PROXY='http://127.0.0.1:1',NO_PROXY='127.0.0.1,localhost',http_proxy='http://127.0.0.1:1',https_proxy='http://127.0.0.1:1',all_proxy='http://127.0.0.1:1',no_proxy='127.0.0.1,localhost')
 with open(evidence/(mode+'-gateway.log'),'w') as logfile:
  pr=subprocess.Popen([exe,'-addr','127.0.0.1:'+str(port)],env=env,cwd=source,stdout=logfile,stderr=logfile)
  try:
   for _ in range(120):
    if pr.poll() is not None: raise RuntimeError('Gateway failed startup')
    try:
     with urlopen(base+'/health',timeout=.2) as r:
      if r.status==200:break
    except OSError:time.sleep(.07)
   else: raise RuntimeError('Gateway health timeout')
   with sync_playwright() as play:
    browser=play.chromium.launch(executable_path=chrome,args=['--disable-background-networking','--no-sandbox'])
    contexts=[];errors=[]; responses=[]
    def context(vp):
     c=browser.new_context(viewport=vp,accept_downloads=True,reduced_motion='reduce'); contexts.append(c)
     c.route('**/*',lambda route:route.continue_() if urlparse(route.request.url).netloc==urlparse(base).netloc else route.abort())
     p=c.new_page();p.set_default_timeout(10000);p.on('pageerror',lambda err:errors.append(str(err)))
     p.on('response',lambda r:responses.append((r.status,urlparse(r.url).path)) if '/api/' in r.url else None)
     return c,p
    def member(name):
     c,p=context({'width':1280,'height':850})
     p.goto(base+'/');p.locator('#tabReg').click();p.locator('#regUser').fill(name);password=uuid.uuid4().hex;p.locator('#regPass').fill(password);p.locator('#authBtn').click()
     expect(p.locator('#app')).to_be_visible();p.wait_for_function('typeof transportReady === "function" && transportReady()');return c,p,password
    a,pa,apw=member('qa_static_a');b,pb,bpw=member('qa_static_b');anon,pc=context({'width':390,'height':844})
    pa.locator('#userList .user-item').filter(has_text='qa_static_b').click()
    pb.locator('#userList .user-item').filter(has_text='qa_static_a').click()
    def send_file(name,ctype,body,input_id='anyInput'):
     with pa.expect_response(lambda r:r.request.method=='POST' and urlparse(r.url).path=='/api/upload') as event:
      pa.locator('#'+input_id).set_input_files({'name':name,'mimeType':ctype,'buffer':body})
     r=event.value; d=r.json(); assert r.status==200 and d['ok'],d
     # Wait for persisted message in peer history over actual socket (not API injection).
     pb.wait_for_function('(url) => [...document.querySelectorAll("#msgs .msg[data-id]:not(.pending-msg) a, #msgs .msg[data-id]:not(.pending-msg) img")].some(n=>n.getAttribute("href")===url || n.getAttribute("src")===url || (n.getAttribute("onclick")||"").includes(url))',arg=d['url'])
     return d
    d=send_file('qa-private.txt','text/plain',raw); url=d['url']; p=pc.goto(base+'/uploads/files/')
    listed=pc.locator('a').filter(has_text=url.split('/')[-1]).count()>0
    if mode=='baseline':
     assert p.status==200 and listed; pc.screenshot(path=str(evidence/'baseline-anonymous-index.png'))
     pc.locator('a').filter(has_text=url.split('/')[-1]).click(); assert marker in pc.locator('body').inner_text()
     print('FAIL baseline: anonymous Chromium discovered and read private attachment via public directory index',flush=True)
    else:
     assert p.status==404 and not listed; pc.screenshot(path=str(evidence/'fixed-anonymous-index.png'))
     print('PASS fixed: anonymous directory listing 404; no attachment enumeration',flush=True)
    # Existing direct legacy attachment link still works; member download is preserved.
    rr=b.request.get(base+url);assert rr.status==200 and rr.body()==raw
    if mode=='fixed': assert rr.headers.get('content-disposition','').startswith('attachment') and rr.headers.get('x-content-type-options')=='nosniff'
    # Android 1.0.73 and old clients may fetch the exact known URL without or with JWT.
    native=play.request.new_context();login=native.post(base+'/api/auth/login',data={'username':'qa_static_b','password':bpw});assert login.status==200
    bearer=login.json()['access_token'];assert native.get(base+url,headers={'Authorization':'Bearer '+bearer}).body()==raw
    assert native.get(base+url).body()==raw
    native.dispose()
    print('PASS: existing member direct file download bytes exact, Android-style authenticated and legacy known-link GET',flush=True)
    d=send_file('qa-local.html','text/html',html); url=d['url']; rr=anon.request.get(base+url)
    if mode=='baseline':
     pc.goto(base+url);assert pc.evaluate('document.documentElement.dataset.qaUpload')=='executed';pc.screenshot(path=str(evidence/'baseline-active-html.png'))
     print('FAIL baseline: uploaded HTML runs a harmless JS marker as same-origin document',flush=True)
    else:
     assert rr.body()==html and rr.headers.get('content-type','').startswith('application/octet-stream') and rr.headers.get('content-disposition','').startswith('attachment')
     with pc.expect_download() as download:
      try:pc.goto(base+url)
      except Error as e: assert 'ERR_ABORTED' in str(e) or 'Download' in str(e),str(e)
     f=download.value;assert Path(f.path()).read_bytes()==html
     print('PASS fixed: HTML direct navigation is a download, not executed document; original bytes retained',flush=True)
    # Real image upload/inline display and range response are unchanged.
    d=send_file('qa-small.png','image/png',png,'fileInput');r=b.request.get(base+d['url']);assert r.status==200 and r.body()==png and r.headers.get('content-type','').startswith('image/png')
    ranged=b.request.get(base+d['url'],headers={'Range':'bytes=0-7'});assert ranged.status==206 and ranged.body()==png[:8]
    print('PASS real inline image transfer, exact bytes and range 206',flush=True)
    # Real group-file temporary part via existing authenticated API. Published download is bearing share key by design.
    body=b'qa-chunk-fixture';init=a.request.post(base+'/api/chat/group-files/upload/init',data={'name':'qa-chunk.txt','size':len(body)});assert init.status==200;upload=init.json()['uploadId']
    wr=a.request.put(base+f'/api/chat/group-files/upload/{upload}/0',data=body,headers={'Content-Type':'application/octet-stream'});assert wr.status==200
    r=anon.request.get(base+f'/uploads/group-uploads/{upload}/0.part');meta=anon.request.get(base+f'/uploads/group-uploads/{upload}/meta.json')
    if mode=='baseline': assert r.status==200 and r.body()==body and meta.status==200;print('FAIL baseline: anonymous read of unpublished chunk and upload metadata',flush=True)
    else: assert (r.status,meta.status)==(404,404);print('PASS fixed: unpublished chunk and metadata return 404',flush=True)
    complete=a.request.post(base+f'/api/chat/group-files/upload/{upload}/complete');assert complete.status==200;row=complete.json()['file'];dl=b.request.get(base+row['url']);assert dl.status==200 and dl.body()==body
    disk=hashlib.sha256(body).hexdigest()[:32]+'.txt';direct=anon.request.get(base+'/uploads/groupfiles/'+disk)
    if mode=='baseline': assert direct.status==200 and direct.body()==body;print('FAIL baseline: static path bypasses group file share link/download count',flush=True)
    else: assert direct.status==404;print('PASS fixed: physical group-file URL denied; existing share-key download works',flush=True)
    # Existing web asset and directory UX, no accidental backup/resource serving.
    rr=anon.request.get(base+'/js/app.js');assert rr.status==200
    if mode=='fixed':
     assert anon.request.get(base+'/js/').status==404
     assert anon.request.get(base+'/js/app.js.bak-unread').status==404
    print('PASS normal application JS loads, and synthetic local tests never contact external services',flush=True)
    assert not errors,errors
    print('SUMMARY',len(responses),'actual API responses;',len(set(p for _,p in responses)),'distinct paths; three isolated browser contexts; baseline/fixed='+mode,flush=True)
    browser.close()
  finally:
   pr.terminate();pr.wait(timeout=10)
