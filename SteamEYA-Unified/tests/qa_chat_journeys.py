"""Run real isolated localhost Chromium journeys. GATEWAY CHROMIUM required; WEB_ROOT overrides ../web, BASELINE=1 for historical repro."""
import asyncio, sqlite3, base64, json, os, socket, subprocess, tempfile, time, threading, uuid
from pathlib import Path
from http.server import ThreadingHTTPServer, BaseHTTPRequestHandler
from urllib.parse import urlparse
from urllib.request import urlopen
from playwright.async_api import async_playwright, expect

OLD=os.environ.get('BASELINE')=='1'
LOG=[]
def ok(s, details=''):
    LOG.append(s); print('PASS',s,details,flush=True)
class Fake(BaseHTTPRequestHandler):
    calls=0
    def log_message(self,*_): pass
    def do_POST(self):
        assert self.path.rstrip('/').endswith('/chat/completions'),self.path
        body=json.loads(self.rfile.read(int(self.headers['content-length'])))
        Fake.calls+=1
        msg='本地模型正常回复'
        if body.get('stream'):
            self.send_response(200);self.send_header('Content-Type','text/event-stream');self.end_headers()
            for t in ['本地','模型','正常回复']:
                self.wfile.write(('data: '+ json.dumps({'choices':[{'delta':{'content':t}}]})+'\n\n').encode());self.wfile.flush();time.sleep(.09)
            self.wfile.write(b'data: [DONE]\n\n')
        else:
            answer=json.dumps({'type':'choice','answer_letter':'A','answer_text':'太阳','explain':'在太阳系中地球绕太阳公转。','confidence':0.98},ensure_ascii=False)
            content=json.dumps({'choices':[{'message':{'role':'assistant','content':answer}}]}).encode()
            self.send_response(200);self.send_header('Content-Type','application/json');self.send_header('Content-Length',str(len(content)));self.end_headers();self.wfile.write(content)
async def journey(base,aiurl,apw,dbpath):
    async with async_playwright() as pw:
        b=await pw.chromium.launch(executable_path=os.environ['CHROMIUM'],args=['--disable-background-networking'])
        pages=[]; accounts=[]; ids=[]; errors=[]; paths=set()
        async def route(r):
            if urlparse(r.request.url).netloc==urlparse(base).netloc:await r.continue_()
            else:await r.abort()
        # Three separate browser cookie jars (never impersonate another user's live session).
        for i,n in enumerate(['Lin','Bo',"O'Neil"]):
            ctx=await b.new_context(viewport={'width':1280,'height':860},reduced_motion='reduce')
            await ctx.route('**/*',route); p=await ctx.new_page();p.set_default_timeout(5500)
            p.on('pageerror',lambda err:errors.append(str(err)))
            p.on('response',lambda r: paths.add(urlparse(r.url).path) if '/api/' in r.url else None)
            await p.goto(base);await p.locator('#tabReg').click();await p.locator('#regUser').fill('qa_chat_'+str(i));await p.locator('#regNick').fill(n)
            await p.locator('#regPass').fill(uuid.uuid4().hex);await p.locator('#authBtn').click();await expect(p.locator('#app')).to_be_visible()
            await p.wait_for_function("transportReady() && !historyLoading");ids.append(await p.evaluate("ME.id"))
            pages.append(p);accounts.append(ctx)
        A,B,C=pages
        async def room(p,id=None):
            row=p.locator('.user-item:not([data-peer])' if id is None else '.user-item[data-peer="'+str(id)+'"]').first
            await row.click(); await p.wait_for_function("!historyLoading")
        async def send(p,text):
            await p.locator('#input').fill(text);await p.locator('.send-btn').click()
            await p.locator('#msgs .msg[data-id]').filter(has_text=text).first.wait_for()
        def msg(p,txt):return p.locator('#msgs .msg[data-id]').filter(has_text=txt)
        ok('three normal registrations & independent WS connections',ids)
        await send(A,'群聊会议');await msg(B,'群聊会议').wait_for();await msg(C,'群聊会议').wait_for();ok('A group message → both B and C')
        await room(A,ids[1]);await room(B,ids[0]);await send(A,'私聊会面');await msg(B,'私聊会面').wait_for();assert await msg(C,'私聊会面').count()==0
        await send(B,'私聊收到');await msg(A,'私聊收到').wait_for();ok('bidirectional PM & group observer isolation')
        await A.locator('#input').fill('私信草稿 不应进群');await room(A)
        actual=await A.locator('#input').input_value()
        if OLD:
            assert actual=='私信草稿 不应进群';await A.locator('.send-btn').click();await msg(C,'私信草稿 不应进群').wait_for()
            ok('BASELINE reproduced: PM draft sent to group with ordinary click',actual)
        else:
            assert actual=='';await A.locator('.send-btn').click();assert await msg(C,'私信草稿 不应进群').count()==0
            await A.locator('#input').fill('群草稿');await room(A,ids[1]);assert await A.locator('#input').input_value()=='私信草稿 不应进群'
            await A.locator('.send-btn').click();await msg(B,'私信草稿 不应进群').wait_for()
            await room(A);assert await A.locator('#input').input_value()=='群草稿';await A.locator('#input').fill('')
            await room(A,ids[1]);assert await A.locator('#input').input_value()=='';await room(A)
            ok('FIX: PM/group drafts restore independently, sent draft removed; C never sees draft')
        await room(A,ids[2])
        if OLD:
            assert await A.locator('#chName').inner_text()=='群聊大厅' and len(errors)==1, (await A.locator('#chName').inner_text(),errors)
            ok('BASELINE reproduced: clicking a member named O\'Neil cannot open PM',errors[0])
            errors.clear()
        else:
            await expect(A.locator('#chName')).to_contain_text("O'Neil");await room(C,ids[0])
            await send(A,'正常昵称私信');await msg(C,'正常昵称私信').wait_for();await room(C)
            ok('FIX: member O\'Neil opens correct conversation and receives PM')
        await room(A,ids[1]); await room(B,ids[0])
        # Valid server upload; hold only its successful response while the actual chat socket is briefly closed.
        started=asyncio.Event();release=asyncio.Event()
        async def delayed_upload(r):
            u=await r.fetch();assert u.ok;started.set();await release.wait();await r.fulfill(response=u)
        await A.route('**/api/upload',delayed_upload)
        async with A.expect_file_chooser() as ev: await A.get_by_title('发送文件',exact=True).click()
        await (await ev.value).set_files({'name':'私聊资料.txt','mimeType':'text/plain','buffer':b'synthetic QA document'})
        await asyncio.wait_for(started.wait(),4);await room(A)
        await A.evaluate('WS.close()');await A.wait_for_function("!wsReady");release.set();await A.wait_for_function("upXHR===null")
        await A.wait_for_function("transportReady()");await A.unroute('**/api/upload',delayed_upload)
        if OLD:
            await B.wait_for_timeout(450); assert await msg(B,'私聊资料.txt').count()==0
            await room(A,ids[1]);await A.wait_for_timeout(150);assert await msg(A,'私聊资料.txt').count()==0
            ok('BASELINE reproduced: successful upload lost during WS outage (no PM, no resend record)')
        else:
            await msg(B,'私聊资料.txt').wait_for();await room(A,ids[1]); await msg(A,'私聊资料.txt').wait_for()
            assert await msg(B,'私聊资料.txt').count()==1 and await msg(C,'私聊资料.txt').count()==0
            ok('FIX: offline upload resumes once, only to original PM')
        # Search keyword → current room match → date and media → reset → jump to original message.
        await B.get_by_title('搜索聊天记录').click();await B.locator('#searchKw').fill('私聊会面')
        await B.locator('#searchResults .sr-item').filter(has_text='私聊会面').wait_for()
        await B.locator('#fMedia').click();assert await B.locator('#searchKw').is_disabled();await B.locator('#fMedia').click()
        assert await B.locator('#searchKw').input_value()=='私聊会面'
        await B.locator('#fDate').click();today=await B.evaluate("new Date().getFullYear()+'-'+String(new Date().getMonth()+1).padStart(2,'0')+'-'+String(new Date().getDate()).padStart(2,'0')")
        await B.locator('#dateFrom').fill(today);await expect(B.locator('#searchApplied')).to_be_visible()
        await B.locator('#searchResults .sr-item').filter(has_text='私聊会面').click();await expect(B.locator('#searchModal')).to_be_hidden()
        await expect(msg(B,'私聊会面')).to_be_visible();ok('PM search, date & media filters, retained keyword, jump back to hit')
        await room(A);await room(B)
        await A.get_by_title('搜索聊天记录').click()
        # Start with zero server/local unread, wait until ordinary group view was read.
        await A.locator('#searchModal button[onclick="closeSearch()"]').first.click()
        await A.wait_for_timeout(450)
        # Make the group clean by a deliberate user gesture if an unread batch is pending.
        if await A.locator('#chatFloatBtn.show').count():await A.locator('#chatFloatBtn').click()
        await A.wait_for_timeout(400)
        await A.get_by_title('搜索聊天记录').click()
        before=await A.evaluate("unreadOf('group')")
        await send(B,'搜索窗口期间群新消息');await msg(A,'搜索窗口期间群新消息').wait_for(state='attached')
        ss=(await (await accounts[0].request.get(base+'/api/unread')).json())['unread'].get('group',0)
        nn=await A.evaluate("unreadOf('group')")
        print('OBSERVE covered chat unread before/local/server',before,nn,ss,flush=True)
        if OLD: assert before==nn==ss==0
        else: assert nn==ss and ss>=1
        ok('BASELINE covered chat incorrectly marked read on server' if OLD else 'FIX: covered chat remains unread on UI and server')
        await A.locator('#searchModal button[onclick="closeSearch()"]').first.click()
        if not OLD:
            await A.wait_for_function("unreadOf('group') === 0")
            assert (await (await accounts[0].request.get(base+'/api/unread')).json())['unread'].get('group',0)==0
            ok('closing modal acknowledges truly visible last message without manual scroll')
        # Fresh normal video-independent group file presentation, user search & file-name filter.
        async with B.expect_file_chooser() as ev:await B.get_by_title('发送文件',exact=True).click()
        await (await ev.value).set_files({'name':'小组日程.txt','mimeType':'text/plain','buffer':b'schedule'})
        await msg(A,'小组日程.txt').wait_for();await msg(C,'小组日程.txt').wait_for()
        await C.get_by_title('搜索聊天记录').click();await C.locator('#fFile').click();await C.locator('#searchKw').fill('小组日程')
        await expect(C.locator('.sr-item')).to_have_count(1);await C.locator('.sr-item').click()
        ok('group file roundtrip and file-name search')
        # Upload real valid 1x1 PNG via the media control; verify rendered image, media search and viewer.
        async with B.expect_file_chooser() as ev: await B.get_by_title('发送图片 / 视频').click()
        await (await ev.value).set_files({'name':'小组图.png','mimeType':'image/png','buffer':base64.b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+cFTsAAAAASUVORK5CYII=')})
        image=A.locator('#msgs .msg img').last;await image.wait_for()
        await A.get_by_title('搜索聊天记录').click();await A.locator('#fMedia').click();await expect(A.locator('.sr-item')).to_have_count(1)
        await A.locator('.sr-item').click();await image.click();await expect(A.locator('#lightbox')).to_have_class(__import__('re').compile(r'\bon\b'));await A.locator('#lightbox').click()
        ok('image upload, group media filter, viewer opener/closer')
        await send(C,'撤回演示');await msg(A,'撤回演示').wait_for()
        await msg(C,'撤回演示').locator('.bubble').click(button='right');await C.locator('#atMenu').get_by_text('撤回',exact=True).click()
        await expect(A.locator('#msgs')).to_contain_text('对方撤回了一条消息')
        await C.locator('.recall-edit').last.click();assert await C.locator('#input').input_value()=='撤回演示';await C.locator('#input').fill('')
        ok('sender recall delivered to observer and re-edit restores original text')
        # Open a PM whose history is deliberately slow. Switch back before it returns: no stale DOM replacement.
        requested=asyncio.Event(); resume=asyncio.Event()
        async def delayed_history(r):
            if 'room=pm' not in r.request.url: return await r.continue_()
            response=await r.fetch();requested.set();await resume.wait()
            try:await r.fulfill(response=response)
            except Exception:pass  # browser may have already cancelled the old navigation
        await A.route('**/api/history?**',delayed_history)
        await A.locator('.user-item[data-peer="'+str(ids[1])+'"]').first.click()
        await asyncio.wait_for(requested.wait(),4);await room(A);resume.set()
        await A.wait_for_timeout(200);await expect(A.locator('#chName')).to_contain_text('群聊大厅');assert await msg(A,'私聊会面').count()==0
        await A.unroute('**/api/history?**',delayed_history)
        ok('rapid PM → group switch ignores delayed previous history')
        # The websocket closes long enough for an actual group message to miss A, before HTTP catch-up fetch.
        await A.evaluate('WS.close()');await A.wait_for_function('!wsReady');await send(B,'短断线期间群消息')
        await msg(C,'短断线期间群消息').wait_for();await A.wait_for_function('transportReady()')
        await msg(A,'短断线期间群消息').wait_for();assert await msg(A,'短断线期间群消息').count()==1
        ok('missed group message caught up after reconnect exactly once')
        # QA-only admin fixture points Go at an in-process local SSE provider, never at a real external model.
        setup=await pw.request.new_context(base_url=base)
        assert (await (await setup.post('/api/login',data={'username':'chat_admin','password':apw})).json())['ok']
        r=await setup.post('/api/admin/ai-config',data={'enabled':True,'base_url':aiurl,'api_key':'test-local','model':'mock-local','cooldown_sec':0,'active_speak':False})
        assert (await r.json())['ok'];await setup.dispose()
        aid=(await (await accounts[0].request.get(base+'/api/ai/config')).json())['userId']
        if OLD:
            assert aid==0
            await A.reload();await A.wait_for_function('transportReady()');assert await A.locator('.user-item.ai-item').count()==0
            ok('BASELINE empty installation: saved enabled AI config, no bot identity / no chat entry')
            # Existing imported sites have an AI identity. Seed one ONLY in the original baseline temp DB to continue legacy feature coverage.
            with sqlite3.connect(dbpath) as cx:cx.execute("INSERT INTO users(username,password_hash,nickname,is_ai,created_at) VALUES('legacy_test_bot','','小火人',1,1)")
        else:
            assert aid>0
            ok('FIX: configuring real AI settings provisions the missing non-human identity for clean install')
        await A.reload();await A.wait_for_function('transportReady()')
        await A.locator('.user-item.ai-item').first.click();await A.wait_for_function("!historyLoading && isAiPrivateChat()")
        await send(A,'你好，请回复本地测试');await msg(A,'本地模型正常回复').wait_for(); assert Fake.calls>=1
        await A.reload();await A.wait_for_function("transportReady()");await A.locator('.user-item.ai-item').first.click()
        await msg(A,'本地模型正常回复').wait_for()
        await A.locator('#quizToggleBtn').click();await A.wait_for_function("!aiSettingBusy && AI_PRIVATE && AI_PRIVATE.quizMode")
        await A.reload();await A.wait_for_function("transportReady()");await A.locator('.user-item.ai-item').first.click()
        await A.wait_for_function("AI_PRIVATE && AI_PRIVATE.quizMode");assert await msg(C,'本地模型正常回复').count()==0
        ok('real Go → local SSE AI → WS, private final reply persisted; quiz toggle persists')
        await send(A,'地球在太阳系中围绕哪一颗恒星公转？ A. 太阳 B. 北极星 C. 织女星 D. 天狼星')
        await msg(A,'已收入题库').last.wait_for();assert Fake.calls>=2
        await send(A,'地球在太阳系中围绕哪一颗恒星公转？')
        hit=A.locator('#msgs .msg[data-id].other').filter(has_text='【题库答案】').last
        await expect(hit).to_contain_text('太阳');await expect(hit).to_contain_text('【AI 答案】')
        assert Fake.calls>=3
        ok('quiz text miss → mock answer saved as pending; stem-only requery → bank answer + independent mock review')
        await A.set_viewport_size({'width':320,'height':680});await A.locator('.back-btn').click();await expect(A.locator('#sidebar')).to_be_visible()
        await room(A,ids[1]);await expect(A.locator('#chName')).to_contain_text('Bo')
        dims=await A.evaluate("({doc:document.documentElement.scrollWidth,viewport:innerWidth})");assert dims['doc']<=dims['viewport']+1,dims
        ok('320px mobile member drawer and PM navigation',dims)
        assert not errors,errors
        print('TOTAL',len(LOG),'real-journey checks;',len(paths),'observed browser API paths; unexpected JS errors=0; local model calls',Fake.calls,flush=True)
        await b.close()
async def main():
    web=Path(os.environ.get('WEB_ROOT',Path(__file__).resolve().parents[1]/'web')).resolve();exe=Path(os.environ['GATEWAY']).resolve()
    with tempfile.TemporaryDirectory(prefix='chat-qa-') as td,ThreadingHTTPServer(('127.0.0.1',0),Fake) as fake:
        threading.Thread(target=fake.serve_forever,daemon=True).start()
        with socket.socket() as sock:sock.bind(('127.0.0.1',0));port=sock.getsockname()[1]
        addr='127.0.0.1:'+str(port);base='http://'+addr;pw=uuid.uuid4().hex
        env=dict(os.environ,EYA_DATA_DIR=td,EYA_DB_PATH=td+'/gateway.db',EYA_WEB_DIR=str(web),EYA_SECRET_KEY=uuid.uuid4().hex,EYA_ADMIN_USERNAME='chat_admin',EYA_ADMIN_PASSWORD=pw,EYA_INVITE_REQUIRED='0',EYA_ALLOW_LOCAL_AUTH='0',HTTP_PROXY='http://127.0.0.1:1',HTTPS_PROXY='http://127.0.0.1:1',NO_PROXY='127.0.0.1,localhost')
        with subprocess.Popen([str(exe),'-addr',addr],cwd=web.parent,env=env,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL) as pr:
            try:
                for _ in range(100):
                    if pr.poll() is not None:raise RuntimeError('gateway exited')
                    try:
                        with urlopen(base+'/health',timeout=.3) as resp:
                            if resp.status==200:break
                    except OSError:await asyncio.sleep(.07)
                await journey(base,'http://127.0.0.1:'+str(fake.server_port),pw,td+'/gateway.db')
            finally:pr.terminate();fake.shutdown()
if __name__=='__main__':asyncio.run(main())
