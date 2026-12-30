"""End-to-end public-summary acceptance: actual Web UI, 3 auth/WS sessions and Go/SQLite.
Requires CHROMIUM and GATEWAY. Optional LEGACY_WEB: path to the 1.0.74 web/ tree
for the third browser account. The upstream is a deterministic synthetic loopback
fixture; no live model, private prompts, real users, or production data are used.
"""
import asyncio, json, os, re, socket, sqlite3, subprocess, tempfile, threading, time, uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import urlparse
from urllib.request import urlopen
from playwright.async_api import async_playwright, expect

ROOT = Path(__file__).resolve().parents[1]
MARK = "NON_DISPLAY_FIXTURE"
def note(s): print("PASS", s, flush=True)

class Case:
    def __init__(self, name, mode="public", hold=False):
        self.name, self.mode = name, mode
        self.entered, self.next, self.done = threading.Event(), threading.Event(), threading.Event()
        if not hold: self.next.set(); self.done.set()
        self.answer = "正式答复-" + name
        self.summary = "可展示摘要-" + name + "：已核对样例条件。<b>纯文本</b>"
        self.request = None

class Provider(BaseHTTPRequestHandler):
    cases = {}
    def log_message(self, *_): pass
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        last_user = next((x["content"] for x in reversed(body["messages"]) if x["role"] == "user"), "")
        hits = re.findall(r"QA_CASE_([A-Z0-9]+)", json.dumps(last_user, ensure_ascii=False))
        if not hits or hits[-1] not in self.cases:
            self.send_error(400, "unrecognized test case"); return
        c = self.cases[hits[-1]]; c.request = body
        if c.mode == "http_error": c.entered.set(); self.send_error(503, "planned fixture failure"); return
        extra = {"reasoning": MARK, "reasoning_content": MARK, "reasoning_details":[
            {"type":"reasoning.text","text":MARK},{"type":"reasoning.encrypted","data":MARK}]}
        if c.mode == "typed":
            extra["reasoning_details"].append({"type":"reasoning.summary","summary":c.summary})
        elif c.mode == "long":
            extra["reasoning_summary"] = "果" * 8200 + "尾"
        elif c.mode not in ("plain","late"):
            extra["reasoning_summary"] = c.summary
        if c.mode == "json":
            data = json.dumps({"choices":[{"message":dict(extra, content=c.answer)}]}, ensure_ascii=False).encode()
            self.send_response(200); self.send_header("Content-Type","application/json")
            self.send_header("Content-Length",str(len(data))); self.end_headers()
            self.wfile.write(data); c.entered.set(); return
        self.send_response(200); self.send_header("Content-Type","text/event-stream"); self.end_headers()
        def part(value):
            self.wfile.write(("data: "+json.dumps(value, ensure_ascii=False)+"\n\n").encode())
            self.wfile.flush()
        try:
            time.sleep(.13)
            part({"choices":[{"index":0,"delta":extra}]}); c.entered.set()
            if not c.next.wait(45): return
            if c.mode == "cut":
                part({"error":{"message":"Fixture stream failed"}}); return
            part({"choices":[{"index":0,"delta":{"content":c.answer[:-1]}}]})
            if c.mode == "late":
                part({"choices":[{"index":0,"delta":{"reasoning_summary":c.summary}}]})
            if not c.done.wait(45): return
            time.sleep(.08)
            part({"choices":[{"index":0,"delta":{"content":c.answer[-1:]}}]})
            self.wfile.write(b"data: [DONE]\n\n"); self.wfile.flush()
        except (BrokenPipeError, ConnectionResetError): pass

async def tests(base, upstream, password, db, web_link):
    async with async_playwright() as pw:
        browser = await pw.chromium.launch(executable_path=os.environ["CHROMIUM"], args=["--disable-background-networking"])
        admin = await pw.request.new_context(base_url=base)
        assert (await (await admin.post("/api/login",data={"username":"summary_admin","password":password})).json())["ok"]
        async def config(**delta):
            assert (await (await admin.post("/api/admin/ai-config",data=delta)).json())["ok"]
        await config(enabled=True, base_url=upstream, api_key="loopback-fixture", model="summary-test",
                     cooldown_sec=0, active_speak=False, thinking_display_enabled=True,
                     thinking_group_enabled=True, thinking_model_modes={"summary-test":"public_summary"})
        errors, sockets = [], {}
        async def user(name, old=False):
            ctx = await browser.new_context(viewport={"width":1024,"height":760}, reduced_motion="reduce")
            async def route(r):
                u = urlparse(r.request.url)
                if u.netloc != urlparse(base).netloc: return await r.abort()
                await r.continue_()
            await ctx.route("**/*", route)
            p = await ctx.new_page(); p.set_default_timeout(10000)
            sockets[name] = []; frames = sockets[name]
            def ws(sock):
                def append(payload):
                    try: frames.append(json.loads(payload))
                    except (ValueError,TypeError): pass
                sock.on("framereceived", append)
            p.on("websocket",ws); p.on("pageerror",lambda e:errors.append(str(e)))
            await p.goto(base); await p.locator("#tabReg").click()
            await p.locator("#regUser").fill("summary_"+name); await p.locator("#regPass").fill(uuid.uuid4().hex)
            await p.locator("#authBtn").click()
            try: await p.wait_for_function("transportReady() && !historyLoading")
            except Exception:
                print("Registration failed", name, await p.locator("body").inner_text(), errors, flush=True)
                raise
            return ctx,p,frames
        ca,a,af = await user("A"); cb,b,bf = await user("B")
        # Serve the previous complete static Web client to C from this same local gateway.
        # Leave A/B open; only this disposable test's static-root symlink is changed.
        legacy=os.getenv("LEGACY_WEB")
        if legacy:
            web_link.unlink(); web_link.symlink_to(Path(legacy).resolve(),target_is_directory=True)
        try: cc,c,cf = await user("C",True)
        finally:
            if legacy:
                web_link.unlink(); web_link.symlink_to(ROOT/"web",target_is_directory=True)

        async def room(p, pm):
            mobile = p.get_by_role("button",name="打开会话和成员列表")
            if await mobile.is_visible(): await mobile.click()
            row = ".user-item.ai-item" if pm else ".user-item:not([data-peer])"
            await p.locator("#userList "+row).first.click()
            await p.wait_for_function("!historyLoading && " + ("isAiPrivateChat()" if pm else "currentRoom==='group'"))
        async def send(p, name, group=False, mode="public", hold=False):
            case = Case(name,mode,hold); Provider.cases[name] = case
            field = p.locator("#input")
            if group:
                await field.fill("@"); await p.locator("#mentionPop .mp-item").filter(has_text=await p.evaluate("getAiName()")).click()
                await field.press("End"); await field.press_sequentially("QA_CASE_"+name)
            else: await field.fill("QA_CASE_"+name)
            await p.locator(".send-btn").click()
            assert await asyncio.to_thread(case.entered.wait, 8), name + " upstream not reached"
            return case
        def card(p): return p.locator("#msgs .ai-thinking-card").last
        def toggle(node): return node.locator("button.ai-thinking-toggle")
        async def final(frames,case):
            for _ in range(180):
                hit=[f for f in frames if f.get("type")=="chat" and f.get("content")==case.answer]
                if hit: assert len(hit)==1; return hit[0]
                await asyncio.sleep(.05)
            raise AssertionError("Missing final "+case.name)
        async def textmsg(p,case):
            msg=p.locator("#msgs .msg:not(.streaming)").filter(has_text=case.answer).last
            await expect(msg).to_be_visible(); return msg
        async def unread(ctx):
            return (await (await ctx.request.get(base+"/api/unread")).json())["unread"].get("group",0)
        await room(a,True); apriv=await a.evaluate("currentRoom")
        one=await send(a,"PRIVATE",hold=True)
        await expect(card(a).locator(".ai-thinking-text")).to_have_text(one.summary)
        await expect(toggle(card(a))).to_have_attribute("aria-expanded","true")
        assert await card(a).locator("b").count()==0  # <b> shown literally
        assert not any(one.summary in json.dumps(f,ensure_ascii=False) for f in bf+cf)
        await room(a,False); await expect(a.locator("#msgs .ai-thinking-card")).to_have_count(0)
        await room(a,True); await expect(card(a).locator(".ai-thinking-text")).to_have_text(one.summary)
        note("private stream is expandable plain text; switching rooms restores it; no summary sent to other sessions")
        # A new 320px rendering while reconnecting to a still-open upstream call.
        await a.set_viewport_size({"width":320,"height":720})
        await a.evaluate("WS.close()"); await a.wait_for_function("!wsReady"); await a.wait_for_function("transportReady()")
        assert any(f.get("phase")=="snapshot" and (f.get("thinking") or {}).get("text")==one.summary for f in af)
        await expect(card(a).locator(".ai-thinking-text")).to_have_text(one.summary)
        assert await a.evaluate("document.documentElement.scrollWidth<=innerWidth+1")
        note("320px live reconnect restores authorized snapshot without repeated summary characters")
        # Group mention runs concurrently with private call, in the actual group composer.
        await room(c,True)
        two=await send(b,"GROUP",group=True,hold=True)
        await expect(toggle(card(b))).to_have_attribute("aria-expanded","false")
        await toggle(card(b)).click(); await expect(card(b).locator(".ai-thinking-text")).to_have_text(two.summary)
        await expect(card(a).locator(".ai-thinking-text")).to_have_text(one.summary)
        await asyncio.sleep(.18)
        assert await unread(cc)==1, await unread(cc)   # only B's @ message, not intermediate frames
        assert len([f for f in cf if f.get("type")=="chat" and f.get("content")==two.answer])==0
        # Test answer-start before final; B explicitly chose open, A left default.
        two.next.set(); one.next.set()
        await expect(b.locator(".ai-stream-answer").last).to_contain_text(two.answer[:-1])
        await expect(toggle(card(b))).to_have_attribute("aria-expanded","true")
        await expect(toggle(card(a))).to_have_attribute("aria-expanded","false")
        two.done.set(); one.done.set()
        f1,f2=await asyncio.gather(final(af,one),final(bf,two))
        assert f1["room"]==apriv and f2["room"]=="group" and f1["streamId"]!=f2["streamId"]
        for f,case in ((f1,one),(f2,two)):
            assert f["thinking"]["text"]==case.summary and f["thinking"]["durationMs"]>=0
            assert f["thinking"]["status"]=="completed" and MARK not in str(f)
        await expect(toggle((await textmsg(b,two)).locator(".ai-thinking-card"))).to_have_attribute("aria-expanded","true")
        await expect(toggle((await textmsg(a,one)).locator(".ai-thinking-card"))).to_have_attribute("aria-expanded","false")
        assert await unread(cc)==2, await unread(cc)
        await room(c,False); await textmsg(c,two)
        if os.getenv("LEGACY_WEB"):
            await expect(c.locator("#msgs .ai-thinking-card")).to_have_count(0)
            assert two.summary not in await c.locator("#msgs").inner_text()
            note("1.0.74 Web client renders new Go reply as one ordinary message")
        note("concurrent PM/group, group default closed, manual expand persists through answer/final, and only final increments unread")
        # Verify actual reload, history navigation and scope of server search.
        await a.reload(); await a.wait_for_function("transportReady()"); await room(a,True)
        row=(await textmsg(a,one)).locator(".ai-thinking-card"); await toggle(row).click()
        await expect(row.locator(".ai-thinking-text")).to_have_text(one.summary)
        async def get(ctx,url,params):
            res=await ctx.request.get(base+url,params=params)
            assert res.ok, (url,res.status); return await res.json()
        for params in ({"room":apriv}, {"room":apriv,"around":f1["id"]}, {"room":apriv,"after_id":f1["id"]-1}):
            h=await get(ca,"/api/history",params)
            target=[m for m in h["messages"] if m["id"]==f1["id"]]
            assert len(target)==1 and target[0]["thinking"]["text"]==one.summary
        found=await get(ca,"/api/search",{"room":apriv,"q":one.summary})
        assert not found["messages"]
        await a.get_by_title("搜索聊天记录").click(); await a.locator("#searchKw").fill(one.answer)
        result=a.locator("#searchResults .sr-item").filter(has_text=one.answer)
        await result.click()
        row=(await textmsg(a,one)).locator(".ai-thinking-card")
        if await toggle(row).get_attribute("aria-expanded")=="false":await toggle(row).click()
        await expect(row.locator(".ai-thinking-text")).to_have_text(one.summary)
        with sqlite3.connect(db) as conn:
            assert conn.execute("SELECT count(*) FROM messages WHERE content LIKE ?",("%可展示摘要-%",)).fetchone()[0]==0
        note("refresh/history/around/catch-up preserve summary; navigation from search works; body and search are clean")

        # New conversation send from normal current view.
        await a.reload(); await a.wait_for_function("transportReady()"); await room(a,True)
        async def simple(name,mode,expected):
            case=await send(a,name,mode=mode); f=await final(af,case)
            assert MARK not in json.dumps(f)
            if expected is None:
                assert not f.get("thinking"),f
                assert await (await textmsg(a,case)).locator(".ai-thinking-card").count()==0
            elif expected=="long":
                assert f["thinking"]["truncated"] and f["thinking"]["text"]=="果"*8192
            else: assert f["thinking"]["text"]==case.summary
            return case,f
        case,_=await simple("PLAIN","plain",None)
        prior=json.dumps(case.request["messages"],ensure_ascii=False)
        assert one.answer in prior and one.summary not in prior
        await simple("JSON","json","yes")
        late,late_msg=await simple("LATE","late","yes")
        assert late_msg["thinking"]["status"]=="completed"
        await expect(toggle((await textmsg(a,late)).locator(".ai-thinking-card"))).to_have_attribute("aria-expanded","false")
        await simple("CLIPPED","long","long")
        # Admin GUI (different authenticated browser context), not a mocked form.
        ac=await browser.new_context(viewport={"width":1080,"height":780},storage_state=await admin.storage_state())
        ap=await ac.new_page()
        async def local_admin(r):
            if urlparse(r.request.url).netloc!=urlparse(base).netloc:await r.abort()
            else: await r.continue_()
        await ac.route("**/*",local_admin)
        await ap.goto(base+"/admin.html#/ai")
        model_mode=ap.locator('select[data-thinking-model="summary-test"]')
        await expect(model_mode).to_be_visible()
        await model_mode.select_option("openrouter_summary")
        await ap.locator("#saveBtn").click()
        await expect(ap.locator("#msg")).to_contain_text("已保存")
        await ap.reload(); await expect(model_mode).to_have_value("openrouter_summary")
        await ac.close()
        case,_=await simple("TYPED","typed","yes"); assert case.request["reasoning"]["summary"]=="auto"
        await config(thinking_model_modes={"summary-test":"off"})
        await simple("MODEOFF","public",None)
        await config(thinking_model_modes={"summary-test":"public_summary"},thinking_display_enabled=False)
        await simple("OFF","public",None)
        await config(thinking_display_enabled=True,thinking_group_enabled=False)
        muted=await send(b,"GROUPOFF",group=True); assert not (await final(bf,muted)).get("thinking")
        note("SSE + JSON, typed public summary opt-in, model/global/group disable, raw-field-only fallback, length limit and clean next-turn context")
        # An upstream error before any public content must not leave an empty card.
        await send(a,"ERROR",mode="http_error"); await expect(a.locator("#msgs .msg:not(.streaming)").filter(has_text="HTTP 503").last).to_be_visible()
        assert await a.locator("#msgs .streaming .ai-thinking-card").count()==0
        cut=await send(a,"CUT",mode="cut")
        for _ in range(100):
            interrupted=next((f for f in af if f.get("type")=="chat" and (f.get("thinking") or {}).get("text")==cut.summary),None)
            if interrupted: break
            await asyncio.sleep(.05)
        assert interrupted and interrupted["thinking"]["status"]=="interrupted"
        cutrow=a.locator('#msgs .msg[data-id="'+str(interrupted["id"])+'"]')
        await expect(cutrow.locator(".ai-thinking-card")).to_contain_text("中断")
        # A fault fixture scoped to this one temporary database and this one awaited AI reply.
        with sqlite3.connect(db) as conn:
            conn.execute("CREATE TRIGGER thinking_fixture_failed_insert BEFORE INSERT ON messages "
                         "WHEN NEW.ai_stream_id<>'' AND NEW.content='正式答复-DISCARD' "
                         "BEGIN SELECT RAISE(ABORT,'fixture write failure'); END")
        lost=await send(a,"DISCARD",hold=True)
        await expect(card(a).locator(".ai-thinking-text")).to_have_text(lost.summary)
        sid=next(f["streamId"] for f in reversed(af) if f.get("phase")=="thinking" and f.get("text")==lost.summary)
        lost.next.set(); lost.done.set()
        for _ in range(100):
            if any(f.get("phase")=="discard" and f.get("streamId")==sid for f in af):break
            await asyncio.sleep(.05)
        else: raise AssertionError("missing final discard")
        await expect(a.locator('#msgs .streaming[data-stream-id="'+sid+'"]')).to_have_count(0)
        with sqlite3.connect(db) as conn:
            assert not conn.execute("SELECT id FROM messages WHERE ai_stream_id=?",(sid,)).fetchall()
            conn.execute("DROP TRIGGER thinking_fixture_failed_insert")
        note("partial public summary marked interrupted; failed final write discards live card and does not create a bogus history record")
        for frames in (af,bf,cf):
            assert all(MARK not in json.dumps(f,ensure_ascii=False) for f in frames)
        assert all(one.summary not in json.dumps(f,ensure_ascii=False) for f in cf+bf)
        assert not errors,errors
        note("upstream failure cleans up; no non-display sentinel in received frames, no uncaught browser errors")
        await browser.close(); await admin.dispose()

async def main():
    with tempfile.TemporaryDirectory(prefix="thinking-qa-") as td, ThreadingHTTPServer(("127.0.0.1",0),Provider) as http:
        threading.Thread(target=http.serve_forever,daemon=True).start()
        with socket.socket() as s:s.bind(("127.0.0.1",0));port=s.getsockname()[1]
        base=f"http://127.0.0.1:{port}"; password=uuid.uuid4().hex; db=td+"/qa.db"
        web_link=Path(td)/"www"; web_link.symlink_to(ROOT/"web",target_is_directory=True)
        env=dict(os.environ,EYA_WEB_DIR=str(web_link),EYA_DB_PATH=db,EYA_DATA_DIR=td,
                 EYA_ADMIN_USERNAME="summary_admin",EYA_ADMIN_PASSWORD=password,EYA_SECRET_KEY=uuid.uuid4().hex,
                 EYA_INVITE_REQUIRED="0",HTTP_PROXY="http://127.0.0.1:1",HTTPS_PROXY="http://127.0.0.1:1",NO_PROXY="127.0.0.1,localhost")
        with subprocess.Popen([os.environ["GATEWAY"],"-addr",f"127.0.0.1:{port}"],cwd=td,env=env,
                              stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL) as gateway:
            try:
                for _ in range(100):
                    try:
                        if urlopen(base+"/health",timeout=.3).status==200:break
                    except OSError: await asyncio.sleep(.05)
                else: raise RuntimeError("gateway did not start")
                await tests(base,f"http://127.0.0.1:{http.server_port}",password,db,web_link)
            finally:
                for case in Provider.cases.values():case.next.set();case.done.set()
                gateway.terminate(); http.shutdown()
if __name__=="__main__": asyncio.run(main())
