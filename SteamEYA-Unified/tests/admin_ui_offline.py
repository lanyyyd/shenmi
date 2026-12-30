"""Offline, synthetic Playwright checks for the admin SPA. Requires Playwright + Chromium."""
import asyncio, json, os, shutil
from pathlib import Path
from urllib.parse import urlparse, parse_qs
from playwright.async_api import async_playwright, expect

WEB = Path(__file__).resolve().parents[1] / "web"
HOST = "https://admin-ui.test"
async def main():
    async with async_playwright() as p:
        browser = await p.chromium.launch(executable_path=os.getenv("CHROMIUM") or (None if os.getenv("PLAYWRIGHT_BROWSERS_PATH") else shutil.which("chromium")), args=["--no-sandbox"])
        page = await browser.new_page(viewport={"width":320, "height":820})
        page.set_default_timeout(4500)
        errors=[]; page.on("pageerror",lambda e: errors.append(str(e)))
        save_started, release_save, q_started, release_q = [asyncio.Event() for _ in range(4)]
        ban_started, release_ban = asyncio.Event(), asyncio.Event()
        allow_pages={"admin.js","overview.js","users.js","saves.js","tips.js"}
        # Synthetic delayed responses deliberately ignore AbortSignal to exercise stale-result checks too.
        await page.add_init_script("""{ const f=window.fetch; window.fetch=(url,opts)=>f(url, opts ? {...opts,signal:undefined}:opts); }""")
        state={"me":200,"lists":0,"bans":0,"deletes":0}
        async def handle(route):
            u=urlparse(route.request.url); path=u.path
            assert u.netloc=="admin-ui.test", "unexpected host"
            if path.startswith("/api/"):
                data={"ok":True}; code=200
                if path=="/api/me":
                    code=state["me"]
                    if code==0: return await route.abort()
                    data={"ok":code==200,"user":{"isAdmin":True}}
                elif path=="/api/save/games":
                    data["games"]=[{"key":"sample","name":"示例游戏"}]
                elif path=="/api/save/admin/list":
                    state["lists"]+=1
                    q=parse_qs(u.query).get("q",[""])[0]
                    if state["lists"]==1: save_started.set(); await release_save.wait()
                    if q=="old": q_started.set(); await release_q.wait()
                    data.update(total=1,saves=[dict(id=9,saveName=q or "示例存档",owner="合成测试员",gameName="合成游戏",size=42)])
                elif path=="/api/save/admin/delete": state["deletes"]+=1
                elif path=="/api/admin/users": data.update(total=1,users=[dict(id=2,username="测试用户",nickname="小雨",online=True)])
                elif path=="/api/admin/ban":
                    state["bans"]+=1
                    assert route.request.post_data_json=={"userId":2,"banned":True}
                    ban_started.set(); await release_ban.wait()
                elif path=="/api/admin/tips": data.update(tips=[],config={"api":"https://example.invalid/tip","hitokotoWeight":1})
                return await route.fulfill(status=code,json=data)
            if path=="/admin": path="/admin.html"
            if path.endswith(".js") and Path(path).name not in allow_pages:
                return await route.fulfill(body="",content_type="text/javascript")
            f=(WEB/path.lstrip("/")).resolve()
            if WEB.resolve() in f.parents and f.is_file():
                return await route.fulfill(path=str(f))
            return await route.fulfill(status=404,body="")
        await page.route("**/*",handle)
        async def nav(id):
            await page.locator("#admSideToggle").click()
            await expect(page.locator("#adminSidebar")).to_have_class(__import__('re').compile("open"))
            await page.locator(f'.admin-nav-item[data-page="{id}"]').click()
            await expect(page.locator("#admSideToggle")).to_have_attribute("aria-expanded","false")
        await page.goto(HOST+"/admin#/saves"); await asyncio.wait_for(save_started.wait(),4)
        await nav("users"); await expect(page.locator("#tbody")).to_contain_text("测试用户")
        release_save.set()
        await page.wait_for_function("()=>document.querySelector('#tbody [data-act=u-manage]')")
        assert "示例存档" not in await page.locator("#tbody").inner_text()
        print("PASS pending save list cannot render into users on navigation")
        await page.locator("[data-act=u-manage]").click()
        await expect(page.locator("#mUserSheet")).to_be_visible()
        await page.locator("[data-act=u-ban]").click()
        dialog=page.locator("#admModalRoot [role=dialog]")
        await expect(dialog).to_contain_text("测试用户"); await expect(dialog).to_contain_text("登录会话")
        await expect(dialog.locator('[data-act=cancel]')).to_be_focused()
        await page.keyboard.press("Enter"); assert state["bans"]==0
        await page.locator("[data-act=u-manage]").click(); await page.locator("[data-act=u-ban]").click()
        await dialog.locator('[data-act=ok]').click(); await asyncio.wait_for(ban_started.wait(),4)
        await page.locator("[data-act=u-manage]").click(); await page.locator("[data-act=u-ban]").click()
        assert await dialog.count()==0 and state["bans"]==1
        release_ban.set(); print("PASS ban names target, safe default, same-user request locked")
        await page.locator("[data-act=u-manage]").click(); await page.locator("[data-act=u-nick]").click()
        await page.locator("#nNick").fill("未保存的昵称")
        async with page.expect_event("dialog") as ev:
            await page.evaluate("location.hash='#/saves'")
        dlg=await ev.value; assert "未保存" in dlg.message; await dlg.dismiss()
        await expect(page.locator("#nNick")).to_have_value("未保存的昵称")
        assert await page.evaluate("location.hash")=="#/users"
        await page.locator("#mNick [data-close]").first.click()
        print("PASS route cancellation keeps user editor and original URL")
        await nav("saves"); await expect(page.locator("#tbody")).to_contain_text("示例存档")
        await page.locator("#fQ").fill("old"); await page.locator("#queryBtn").click()
        await asyncio.wait_for(q_started.wait(),4)
        await page.locator("#fQ").fill("new"); await page.locator("#queryBtn").click()
        await expect(page.locator("#tbody")).to_contain_text("new")
        release_q.set(); await page.wait_for_timeout(60); await expect(page.locator("#tbody")).to_contain_text("new")
        assert await page.locator("#tbody tr").first.evaluate("(e)=>e.getBoundingClientRect().right<=window.innerWidth")
        await page.locator("#tbody [data-act=del]").click()
        await expect(dialog).to_contain_text("合成测试员"); await expect(dialog).to_contain_text("new"); await expect(dialog).to_contain_text("无法恢复")
        await expect(dialog.locator('[data-act=cancel]')).to_be_focused(); await page.keyboard.press("Escape")
        assert state["deletes"]==0
        print("PASS latest query wins, mobile cards fit 320 px, named deletion cancels without mutation")
        await nav("tips"); await expect(page.locator("#tpCfgApi")).to_have_value("https://example.invalid/tip")
        await page.locator("#tpCfgWeight").fill("9")
        async with page.expect_event("dialog") as ev: await page.evaluate("location.hash='#/saves'")
        dlg=await ev.value; await dlg.dismiss(); await expect(page.locator("#tpCfgWeight")).to_have_value("9")
        await page.locator("#tpCfgBtn").click(); await expect(page.locator("#admToast")).to_contain_text("配置已保存")
        await nav("saves"); await expect(page.locator("#tbody")).to_contain_text("示例存档")
        print("PASS ordinary settings protect drafts and release guard after save")
        for code,msg in [(401,"登录已过期"),(403,"权限不足"),(0,"网络连接失败")]:
            state["me"]=code; await page.reload(); await expect(page.locator(".adm-deny")).to_contain_text(msg)
        state["me"]=200; await page.get_by_role("button",name="重新加载").click(); await expect(page.locator("#tbody")).to_contain_text("示例存档")
        print("PASS expired login vs permission denied vs network and retry")
        assert not errors,errors; await browser.close()
if __name__=="__main__": asyncio.run(main())
