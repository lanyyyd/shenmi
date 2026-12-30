"""Playwright regression against the actual eat page, synthetic HTTP only.
Run: python3 tests/eat_ui_test.py (Playwright and Chromium required).
"""
import asyncio
import os
from pathlib import Path
from wheel_fixture import fixture_wheels
from urllib.parse import urlsplit
from playwright.async_api import async_playwright, expect


async def main():
    root = Path(__file__).resolve().parents[1] / "web"
    app = "http://eat.fixture.test"
    store = {"id": 1, "name": "测试店", "recommend": []}
    dish = {"id": 2, "storeId": 1, "name": "豆腐", "storeName": "测试店", "price": 8}
    candidate = dict(dishId=2, dishName="豆腐", storeId=1, storeName="测试店", price=8)
    calls, posts, errors = [], [], []
    block_upload, upload_started = asyncio.Event(), asyncio.Event()
    fail_upload = False
    fail_review = False

    async def route(r):
        nonlocal fail_upload, fail_review
        req = r.request
        u = urlsplit(req.url)
        if u.netloc != 'eat.fixture.test':
            await r.abort(); return
        path = u.path
        if path in ["/eat.html", "/css/eat.css", "/js/eat.js", "/css/eat-invites.css", "/js/eat-invite-share.js"]:
            await r.fulfill(path=str(root / path[1:])); return
        result = {"ok":True}
        calls.append((req.method, path))
        if path == "/api/me":
            result["user"] = {"id":1, "nickname":"练习用户"}
        elif path == "/api/eat/stores": result["stores"]=[store]
        elif path == "/api/eat/dishes": result["dishes"]=[dish]
        elif path == "/api/eat/wheels": result.update(fixture_wheels([dish]))
        elif path == "/api/eat/stores/1/dishes": result.update(store=store,dishes=[dish])
        elif path == "/api/eat/candidate": result["candidate"]=candidate
        elif path == "/api/eat/task/confirm":
            props=req.post_data_json; posts.append((path, props))
            result.update(task=candidate, **{"global": props['scope']=='shared'})
        elif path == "/api/eat/upload":
            upload_started.set(); await block_upload.wait()
            if fail_upload:
                await r.fulfill(status=500,json={"ok":False,"error":"synthetic fail"});return
            result["url"]="/uploads/example.png"
        elif path == "/api/eat/reviews" and req.method=="POST":
            posts.append((path, req.post_data_json))
            if fail_review:
                await r.fulfill(status=500,json={"ok":False,"error":"synthetic save fail"});return
        elif path == "/api/eat/task/rejoin": result.update(task=None,overridden=False)
        elif path.startswith("/uploads/"):
            # Tiny fixture rendered only, no access to uploaded files.
            await r.fulfill(status=204);return
        await r.fulfill(json=result)

    async with async_playwright() as pw:
        browser = await pw.chromium.launch(executable_path=os.environ.get("CHROMIUM"),
                                            args=["--disable-background-networking"])
        page=await browser.new_page(viewport={"width":390,"height":844})
        await page.route("**/*",route)
        page.on("pageerror",lambda e: errors.append(str(e)))
        await page.goto(app+"/eat.html")
        await page.locator(".store-card").click()
        await page.locator("#storeAction").click()
        await expect(page.locator("#infoMask")).to_be_visible()
        assert not posts
        await page.locator("#infoSecondary").click()
        assert not posts
        await page.locator("#storeAction").click()
        await page.locator("#modalScope").select_option("shared")
        await page.locator("#infoPrimary").click()
        await expect(page.locator("#infoMask")).to_be_hidden()
        assert posts == [("/api/eat/task/confirm", {"dishId":2,"scope":"shared"})]

        await page.locator('#tabbar [data-tab="wheel"]').click()
        await page.locator("#spinBtn").click()
        await expect(page.locator("#spinBtn")).to_be_disabled()
        await page.locator("#resultEatBtn").wait_for(timeout=8000)
        assert len(posts)==1
        await page.locator("#spinBtn").click()  # discard first candidate
        await page.locator("#resultEatBtn").wait_for(timeout=8000)
        assert len(posts)==1 and not any(p in ("/api/eat/pick","/api/eat/spin","/api/eat/task/other") for m,p in calls)
        await page.locator("#resultEatBtn").click()
        await expect(page.locator("#againBtn")).to_be_visible()
        assert posts[-1] == ("/api/eat/task/confirm",{"dishId":2,"scope":"personal"})
        await page.locator("#againBtn").click()
        await expect(page.locator("#againBtn")).to_be_hidden()
        assert ("POST","/api/eat/task/rejoin") in calls

        await page.locator('#tabbar [data-tab="review"]').click()
        await page.locator("#newReviewBtn").click()
        file={"name":"sample.jpg","mimeType":"image/jpeg","buffer":b"synthetic"}
        await page.locator('#rvFile').set_input_files(file);await asyncio.wait_for(upload_started.wait(),5)
        await expect(page.locator('#rvSubmit')).to_be_disabled()
        await page.locator('#rvCancel').click()
        await page.locator('#newReviewBtn').click()
        await page.locator('#rvComment').fill("新的独立草稿")
        async with page.expect_response(lambda r:r.url.endswith('/api/eat/upload')):
            block_upload.set()
        await expect(page.locator('#rvPreview .rv-thumb')).to_have_count(0)
        assert not await page.locator('#rvSubmit').is_disabled()

        fail_upload=True;upload_started.clear();block_upload.clear()
        await page.locator('#rvFile').set_input_files(file);await asyncio.wait_for(upload_started.wait(),5)
        block_upload.set()
        await expect(page.locator("#rvUploadStatus")).to_contain_text("失败")
        await expect(page.locator("#rvComment")).to_have_value("新的独立草稿")
        await expect(page.locator("#rvSubmit")).to_be_enabled()

        fail_upload=False
        await page.locator('#rvFile').set_input_files(file)
        await expect(page.locator('#rvPreview .rv-thumb')).to_have_count(1)
        fail_review=True
        await page.locator('#rvSubmit').click()
        await expect(page.locator('#rvSubmit')).to_be_enabled()
        await expect(page.locator('#reviewMask')).to_be_visible()
        await expect(page.locator('#rvComment')).to_have_value('新的独立草稿')
        fail_review=False
        await page.locator('#rvSubmit').click()
        await expect(page.locator('#reviewMask')).to_be_hidden()
        assert posts[-1][1]["images"]==["/uploads/example.png"]
        assert posts[-1][1]["comment"]=="新的独立草稿"
        assert not errors, errors
        await browser.close()
        print("PASS: 390px Chromium UI — store cancel/confirm, wheel preview/reroll, personal/shared scope, rejoin, pending upload, cross-draft isolation, upload failure, submission retry.")

if __name__=="__main__":
    asyncio.run(main())
