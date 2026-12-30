"""Use --baseline on original or run against the patched web/. All HTTP is synthetic."""
import asyncio, os, sys
from pathlib import Path
from wheel_fixture import fixture_wheels
from urllib.parse import urlsplit, parse_qs
from playwright.async_api import async_playwright, expect
ROOT = Path(__file__).resolve().parents[1]/'web'
BASE = '--baseline' in sys.argv
async def main():
    async with async_playwright() as pw:
        browser=await pw.chromium.launch(executable_path=os.getenv('CHROMIUM'),args=['--disable-background-networking'])
        ctx=await browser.new_context(viewport={'width':360,'height':800},reduced_motion='reduce')
        p=await ctx.new_page(); errors=[]; p.on('pageerror',lambda e:errors.append(str(e)))
        fail_refresh=False;writes=[]; uploads=asyncio.Event(); uploaded=asyncio.Event(); oldsum=asyncio.Event(); release=asyncio.Event()
        holdsum=False; holdstore=False; oldstore=asyncio.Event(); storego=asyncio.Event()
        user=1; dishes=[dict(id=1,name='面',storeId=3,storeName='甲店',price=8),dict(id=2,name='饭',storeId=4,storeName='乙店',price=10)]
        stores=[dict(id=3,name='甲店'),dict(id=4,name='乙店')]; task=None; candidate=dishes[0]
        candidate_calls=[]; holdcand=False; candstart=asyncio.Event(); candgo=asyncio.Event()
        async def route(r):
            u=urlsplit(r.request.url); path=u.path; req=r.request
            if u.netloc!='test.invalid':return await r.abort()
            if path in ['/eat.html','/css/eat.css','/js/eat.js','/css/eat-invites.css','/js/eat-invite-share.js']:return await r.fulfill(path=str(ROOT/path[1:]))
            out={'ok':True}
            if req.method not in ['GET','HEAD']:writes.append((req.method,path))
            if path=='/api/me':out['user']={'id':user,'nickname':'本地成员'}
            elif path=='/api/eat/stores':
                if fail_refresh and req.method=='GET':return await r.fulfill(status=503,json={'error':'fixture unavailable'})
                out['stores']=stores
            elif path=='/api/eat/dishes':out['dishes']=dishes
            elif path=='/api/eat/wheels':out.update(fixture_wheels(dishes))
            elif path in ['/api/eat/stores/3/dishes','/api/eat/stores/4/dishes']:
                sid=int(path.split('/')[4])
                if holdstore and sid==3:oldstore.set();await storego.wait()
                out.update(store=stores[sid-3],dishes=[x for x in dishes if x['storeId']==sid])
            elif path=='/api/eat/task':out.update(task=task,overridden=False)
            elif path=='/api/eat/reviews' and req.method=='GET':
                off=int(parse_qs(u.query).get('offset',['0'])[0])
                if off==0:out.update(reviews=[dict(id=i,user={'id':98},dishName='他人评价') for i in range(55,5,-1)],hasMore=True)
                else:out.update(reviews=[dict(id=6,user={'id':98}),dict(id=5,user={'id':98},sames=[dict(id=60,user={'id':user},dishName='本人的跟评',comment='翻页找到')])],hasMore=False)
            elif path=='/api/eat/candidate':
                candidate_calls.append(1)
                if holdcand:candstart.set();await candgo.wait()
                chosen=next((x for x in dishes if str(x['id'])==parse_qs(u.query).get('dishId',[str(candidate['id'])])[0]),candidate)
                out['candidate']={'dishId':chosen['id'],'dishName':chosen['name'],'storeId':chosen['storeId'],'storeName':chosen['storeName']}
            elif path=='/api/eat/upload':uploads.set();await uploaded.wait();out['url']='/uploads/late.png'
            elif path=='/api/eat/summary':
                period=parse_qs(u.query)['period'][0]
                if holdsum and period=='month':oldsum.set();await release.wait()
                out.update(count=20 if period=='year' else 2)
            return await r.fulfill(json=out)
        await p.route('**/*',route); await p.goto('http://test.invalid/eat.html'); await p.locator('.store-card').first.wait_for()
        # A slow first store tap must not steal navigation from a later tap.
        holdstore=True; await p.locator('[data-store="3"]').click();await asyncio.wait_for(oldstore.wait(),3)
        await p.locator('[data-store="4"]').click();await expect(p.locator('#storeHero')).to_contain_text('乙店')
        async with p.expect_response(lambda r:r.url.endswith('/3/dishes')):storego.set()
        await p.wait_for_timeout(60);await expect(p.locator('#storeHero')).to_contain_text('甲店' if BASE else '乙店')
        holdstore=False; await p.locator('.dish[data-dish]').first.click();await expect(p.locator('#dishMask')).to_be_visible()
        await p.go_back();await expect(p.locator('#dishMask')).to_be_hidden()
        await p.go_forward();await (expect(p.locator('#dishMask')).to_be_hidden() if BASE else expect(p.locator('#dishMask')).to_be_visible())
        await p.go_back()
        # Slow month then fast year must not label the month value as year.
        holdsum=True;await p.locator('[data-tab=mine]').click();await asyncio.wait_for(oldsum.wait(),3)
        await p.locator('[data-period=year]').click();await expect(p.locator('#statCount')).to_have_text('20')
        async with p.expect_response(lambda r:'period=month' in r.url):release.set()
        await p.wait_for_timeout(60);await expect(p.locator('#statCount')).to_have_text('2' if BASE else '20')
        # Late store photo must not appear in a different dish form.
        await p.locator('#addStoreBtn').click();inp=p.locator('#formFields input[type=file]')
        await inp.set_input_files({'name':'fixture.png','mimeType':'image/png','buffer':b'synthetic only'})
        await asyncio.wait_for(uploads.wait(),3)
        assert await p.locator('#formSave').is_disabled() == (not BASE)
        await p.locator('#formCancel').click(); await p.locator('#addDishBtn').click()
        async with p.expect_response(lambda r:r.url.endswith('/eat/upload')):uploaded.set()
        await p.wait_for_timeout(70);src=await p.locator('#formFields img.preview').get_attribute('src')
        assert (src=='/uploads/late.png') == BASE,src
        await p.locator('#formCancel').click()
        if not BASE:
            await p.locator('#mineMore').click();await expect(p.locator('#mineRecords')).to_contain_text('翻页找到')
            await expect(p.locator('#mineMore')).to_be_hidden()
            assert await p.evaluate('state.reviews.length')==51
            # A successful mutation is not reported as a failed save when the following list GET fails.
            fail_refresh=True;await p.locator('#addStoreBtn').click();await p.locator('[data-k=name]').fill('已成功写入')
            await p.locator('#formSave').click();await expect(p.locator('#formMask')).to_be_hidden()
            assert writes.count(('POST','/api/eat/stores'))==1;fail_refresh=False
            await p.locator('[data-tab=wheel]').click();await p.locator('#spinBtn').click()
            await expect(p.locator('#resultEatBtn')).to_be_visible()
            await p.get_by_role('button',name='今天喝点啥').click()
            await expect(p.locator('#wheelCount')).to_contain_text('16')
            await p.get_by_role('button',name='咖啡',exact=True).click()
            await expect(p.locator('#wheelCount')).to_contain_text('4')
            await p.locator('#drinkOptions summary').click();await expect(p.locator('#drinkOptionList li')).to_have_count(4)
            await expect(p.locator('#drinkOptionList')).to_contain_text('美式咖啡');await p.locator('#drinkOptions summary').click()
            start=len(writes);calls=len(candidate_calls)
            await p.locator('#spinBtn').click();await expect(p.locator('#keepDrink')).to_be_visible()
            first=await p.locator('#drinkName').inner_text();await p.locator('#spinBtn').click()
            await expect(p.locator('#drinkName')).not_to_have_text(first)
            selected=await p.locator('#drinkName').inner_text();await p.locator('#keepDrink').click()
            await expect(p.locator('#dailyDrink')).to_contain_text(selected)
            assert len(writes)==start and len(candidate_calls)==calls
            await p.reload();await p.locator('[data-tab=wheel]').click()
            await expect(p.locator('#dailyDrink')).to_contain_text(selected)
            await p.get_by_role('button',name='今天吃点啥').click()
            holdcand=True;await p.locator('#spinBtn').click();await asyncio.wait_for(candstart.wait(),3)
            await p.get_by_role('button',name='今天喝点啥').click();candgo.set()
            await p.wait_for_timeout(140);await expect(p.locator('#resultEatBtn')).to_have_count(0)
            assert await p.locator('#spinBtn').is_enabled()
            # Drink works even with no foods, and a different account gets no prior choice.
            user=2;dishes.clear();await p.reload();await p.locator('[data-tab=wheel]').click()
            await expect(p.locator('#spinBtn')).to_be_disabled()
            await p.get_by_role('button',name='今天喝点啥').click();await p.locator('#spinBtn').click()
            await expect(p.locator('#keepDrink')).to_be_visible();await expect(p.locator('#dailyDrink')).to_be_hidden()
            assert await p.evaluate('document.documentElement.scrollWidth <= innerWidth')
            # Full-motion path: a real composited spin, correct right-hand pointer sector,
            # and cancellation when switching modes during animation.
            await p.emulate_media(reduced_motion='no-preference')
            await p.locator('#spinBtn').click()
            await p.wait_for_function('document.querySelector("#wheelCanvas").getAnimations().length===1')
            await p.locator('#keepDrink').wait_for()
            assert await p.evaluate('''()=>{const xs=wheelItems(),tau=2*Math.PI,idx=Math.floor((((-wheelRotation)%tau)+tau)%tau/(tau/xs.length));return xs[idx].name===document.querySelector("#drinkName").textContent}''')
            await p.locator('#spinBtn').click();await p.get_by_role('button',name='今天吃点啥').click()
            await p.wait_for_timeout(2900);await expect(p.locator('#keepDrink')).to_have_count(0)
            # Yesterday's saved pick must not return. Storage restrictions must not break a draw.
            await p.evaluate('''()=>{localStorage.setItem('eat.wheel.v1.2.pick',JSON.stringify({day:'1999-12-31',name:'旧饮料'}))}''')
            await p.reload();await p.locator('[data-tab=wheel]').click();await p.get_by_role('button',name='今天喝点啥').click()
            await expect(p.locator('#dailyDrink')).to_be_hidden()
            await p.emulate_media(reduced_motion='reduce');await p.evaluate('()=>{Storage.prototype.setItem=function(){throw Error("disabled in fixture")}}')
            await p.locator('#spinBtn').click();await p.locator('#keepDrink').click()
            await expect(p.locator('#keepDrink')).to_contain_text('浏览器不允许保存')
        assert not errors,errors
        await browser.close();print('PASS', 'original: reproduced four distinct bugs' if BASE else 'four fixes; food/drink isolation, categories, reroll, persistence, empty list, late HTTP, mobile and account separation')
if __name__=='__main__': asyncio.run(main())
