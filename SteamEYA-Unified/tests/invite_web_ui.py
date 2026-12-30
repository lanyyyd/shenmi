"""Web UI acceptance against real loopback gateway, temporary SQLite only.
GATEWAY=/... CHROMIUM=/... python3 tests/invite_web_ui.py
For an actual old gateway binary with current web: set EAT_INVITE_OLD_GATEWAY=1.
"""
import asyncio, os, socket, subprocess, tempfile, time, uuid, sqlite3
from urllib.request import urlopen
from pathlib import Path
from urllib.parse import urlparse
from playwright.async_api import async_playwright,expect
ROOT=Path(__file__).resolve().parents[1]
OLD=os.getenv('EAT_INVITE_OLD_GATEWAY')=='1'
async def run(base,db):
 async with async_playwright() as w:
  browser=await w.chromium.launch(executable_path=os.environ['CHROMIUM'],args=['--disable-background-networking'])
  errors=[]; creates=[]
  async def new(name,width):
   ctx=await browser.new_context(viewport={'width':width,'height':788},reduced_motion='reduce')
   async def local(r):
    if urlparse(r.request.url).netloc!=urlparse(base).netloc:return await r.abort()
    if urlparse(r.request.url).path=='/api/eat/invites' and r.request.method=='POST':creates.append(r.request.post_data_json)
    await r.continue_()
   await ctx.route('**/*',local)
   async def page():
    p=await ctx.new_page();p.set_default_timeout(7000);p.on('pageerror',lambda e:errors.append(str(e)));return p
   p=await page();await p.goto(base+'/');await p.locator('#tabReg').click();await p.locator('#regUser').fill(name);await p.locator('#regPass').fill(uuid.uuid4().hex);await p.locator('#authBtn').click();await p.wait_for_function('transportReady()')
   uid=await p.evaluate('Number(ME.id)');return ctx,p,page,uid
  ca,a,ap,aid=await new('invite_web_a',1280)
  e=await ap();await e.set_viewport_size({'width':320,'height':760});await e.goto(base+'/eat.html')
  await expect(e.locator('#app')).to_be_visible()
  async def wheel():await e.locator('[data-tab=wheel]').click();await expect(e.locator('#wheelSync')).to_contain_text('已同步')
  async def spin():await e.locator('#spinBtn').click();await expect(e.locator('[data-share-wheel]')).to_be_visible()
  async def opening():await e.locator('[data-share-wheel]').click();await expect(e.locator('#eatShareDialog')).to_be_visible()
  async def task(c):return (await (await c.request.get(base+'/api/eat/task')).json()).get('task')
  await wheel();await e.get_by_role('button',name='今天喝点啥').click();await spin();name=await e.locator('#drinkName').inner_text();await opening()
  if OLD:
   await expect(e.locator('#eatShareFeedback')).to_contain_text('当前服务端不支持');await expect(e.locator('#eatShareGroup')).to_be_disabled()
   await e.locator('#eatShareClose').click();await e.locator('#keepDrink').click();await expect(e.locator('#dailyDrink')).to_contain_text(name)
   assert not creates
   print('PASS actual old gateway: unsupported invitation explicitly explained, no POST or chat fallback; original drink result works');await browser.close();return
  cb,b,_,bid=await new('invite_web_b',320);cc,c,_,cid=await new('invite_web_c',1100)
  await expect(e.locator('#eatShareGroup')).to_be_enabled()
  assert await e.evaluate("document.getElementById('eatShareDialog').scrollWidth<=document.getElementById('eatShareDialog').clientWidth+1 && document.documentElement.scrollWidth<=innerWidth")
  await e.keyboard.press('Escape');await expect(e.locator('#eatShareDialog')).to_be_hidden();assert not creates
  await opening();await e.locator('#eatShareGroup').click();await expect(e.locator('.invite-sent-note')).to_contain_text('群聊大厅')
  async def checkcard(p,label,summary):
   x=p.locator('#msgs .eat-invite-card').filter(has_text=label)
   await expect(x).to_have_count(1);await expect(x).to_contain_text(summary);return x
  xa=await checkcard(a,name,'1 人参与');xb=await checkcard(b,name,'1 人参与');xc=await checkcard(c,name,'1 人参与')
  gid=int(await xa.locator('..').locator('..').get_attribute('data-id'))
  assert (await task(ca),await task(cb),await task(cc))==(None,None,None)
  await xb.click();await expect(b.locator('#eatInviteDialog')).to_be_visible();await b.get_by_role('button',name='接受邀请 · 一起喝').click()
  await expect(b.locator('#eatInviteDialog')).to_contain_text('2 人参与');await checkcard(a,name,'2 人参与');await checkcard(c,name,'2 人参与')
  await b.get_by_role('button',name='退出同行').click();await expect(b.locator('#eatInviteDialog')).to_contain_text('1 人参与');await checkcard(a,name,'1 人参与')
  await c.reload();await c.wait_for_function('transportReady()');await checkcard(c,name,'1 人参与')
  await xa.click();await a.get_by_role('button',name='结束邀请').click();await expect(a.locator('#eatInviteState')).to_contain_text('已结束')
  await expect(b.locator('#eatInviteDialog')).to_contain_text('已结束');await expect(b.locator('#eatInviteBody button[data-action]')).to_have_count(0)
  await a.locator('#eatInviteClose').click();await b.keyboard.press('Escape')
  assert len(creates)==1 and creates[0]['toId'] is None and 'dishId' not in creates[0]
  print('PASS 320px drink→share/cancel (zero writes)→group; three real WebSocket users receive exactly one card; join/leave/end sync without chat spam; reload preserves card; no task writes',flush=True)
  # Linked restaurant dish; explicit task confirmation still separate. Share remains accessible after keeping.
  await e.locator('[data-tab=mine]').click();await e.locator('#addStoreBtn').click();await e.locator('[data-k=name]').fill('同行饭馆');await e.locator('#formSave').click();await expect(e.locator('#formMask')).to_be_hidden()
  await e.locator('#addDishBtn').click();await e.locator('[data-k=name]').fill('香菇饭');await e.locator('[data-k=price]').fill('15');await e.locator('#formSave').click();await expect(e.locator('#formMask')).to_be_hidden()
  await wheel();await e.get_by_role('button',name='今天吃点啥').click();await spin()
  assert await task(ca) is None
  await e.locator('#resultEatBtn').click();await expect(e.locator('#resultArea')).to_contain_text('已确认：香菇饭');oldtask=await task(ca)
  assert oldtask and oldtask['dishName']=='香菇饭'
  async def pm(p,id):
   trigger=p.get_by_role('button',name='打开会话和成员列表')
   if await trigger.is_visible():await trigger.click()
   await p.locator(f'#userList [data-peer="{id}"]').first.click()
  await pm(a,bid);await pm(b,aid)
  await opening();await e.locator('#eatShareQuery').fill('nonexistentperson');await expect(e.locator('#eatShareGroup')).to_be_hidden();await expect(e.locator('#eatSharePeers')).to_contain_text('没有匹配')
  await e.locator('#eatShareQuery').fill('invite_web_b');peer=e.locator(f'#eatSharePeers [data-peer="{bid}"]');await expect(peer).to_be_enabled()
  # First click really reaches the gateway, only its response is lost. Allow explicit retry of same intent.
  captured=[]
  async def lose(r):
   captured.append(r.request.post_data_json)
   if len(captured)==1:
    resp=await r.fetch();assert resp.ok;await r.abort('failed')
   else:await r.continue_()
  await e.route('**/api/eat/invites',lose)
  await peer.click();await expect(e.locator('#eatShareFeedback')).to_contain_text('重试同一会话');await peer.click()
  await expect(e.locator('.invite-sent-note')).to_contain_text('已私发给')
  await e.unroute('**/api/eat/invites',lose)
  assert len(captured)==2 and captured[0]==captured[1] and captured[0]['dishId']>0 and captured[0]['toId']==bid,captured
  xa=await checkcard(a,'香菇饭','1 人参与');xb=await checkcard(b,'香菇饭','1 人参与');await expect(xb).to_contain_text('同行饭馆')
  mid=int(await xa.locator('..').locator('..').get_attribute('data-id'))
  assert (await cc.request.get(base+'/api/eat/invites/'+str(mid))).status==404
  await expect(c.locator('.eat-invite-card').filter(has_text='香菇饭')).to_have_count(0)
  await xb.click();await b.get_by_role('button',name='接受邀请 · 一起吃').click();await checkcard(a,'香菇饭','2 人参与')
  assert await task(cb) is None and (await task(ca))['id']==oldtask['id']
  await b.locator('#eatInviteClose').click();await b.reload();await b.wait_for_function('transportReady()');await pm(b,aid);await checkcard(b,'香菇饭','已加入')
  print('PASS actual restaurant result, share after confirming personal meal, searchable named PM, no group fallback; lost response retry uses same ID and yields one card, second user joins without changing either task; outsider excluded',flush=True)
  # Private weighted/custom result: link is never shared, just chosen title + invitation kind.
  await e.locator('#wheelNew').click();await e.locator('#wheelName').fill('不可泄露的私盘');await e.locator('#wheelItemsEdit').fill('桂花乌龙\n保密候选');await e.locator('[data-weight-index="1"]').fill('0');await e.locator('#wheelSave').click();await expect(e.locator('#wheelEditMask')).to_be_hidden();await spin()
  await expect(e.locator('#plainWheelName')).to_have_text('桂花乌龙');await opening();await e.locator('#eatShareKind').select_option('drink');await e.locator('#eatShareGroup').click();await expect(e.locator('.invite-sent-note')).to_contain_text('群聊大厅')
  custom=creates[-1]
  assert set(custom)=={'kind','name','toId','clientMessageId'} and custom['kind']=='drink' and custom['name']=='桂花乌龙',custom
  card=await checkcard(c,'桂花乌龙','1 人参与');await card.click();await expect(c.locator('#eatInviteDialog')).to_contain_text('一起喝');await expect(c.locator('#eatInviteDialog')).not_to_contain_text('保密候选')
  print('PASS private custom wheel shares only selected name and selected food/drink kind; no wheel name, other options, IDs, weights or viewers',flush=True)
  custom_id=int(await card.locator('..').locator('..').get_attribute('data-id'))
  # Real GET arrives late while a different user joins. On a cache miss after a WS invalidation
  # the old response is discarded and only the latest revision can reach the current dialog.
  started=asyncio.Event();release=asyncio.Event();seen=[]
  async def late(r):
   resp=await r.fetch();snapshot=await resp.json();seen.append(snapshot['invite']['revision'])
   if len(seen)==1:started.set();await release.wait()
   await r.fulfill(response=resp)
  route='**/api/eat/invites/'+str(custom_id)
  await c.route(route,late);await c.evaluate("window.dispatchEvent(new Event('focus'))");await asyncio.wait_for(started.wait(),4)
  await b.reload();await b.wait_for_function('transportReady()');x=await checkcard(b,'桂花乌龙','1 人参与');await x.click();await b.get_by_role('button',name='接受邀请 · 一起喝').click();await expect(b.locator('#eatInviteDialog')).to_contain_text('2 人参与')
  release.set();await expect(c.locator('#eatInviteDialog')).to_contain_text('2 人参与');await c.unroute(route,late);assert max(seen)>min(seen),seen
  # Shorten ONLY this temporary fixture's deadline, then watch the open card expire itself.
  with sqlite3.connect(db) as conn:conn.execute('UPDATE eat_invites SET expires_at=? WHERE message_id=?',(int(time.time()*1000)+2000,custom_id))
  await c.evaluate("window.dispatchEvent(new Event('focus'))");await expect(c.locator('#eatInviteState')).to_contain_text('已过期',timeout=6000)
  await expect(c.locator('#eatInviteBody button[data-action]')).to_have_count(0);await expect(card).to_contain_text('已过期')
  assert (await cc.request.post(base+'/api/eat/invites/'+str(custom_id)+'/join')).status==409
  await c.keyboard.press('Escape');await expect(c.locator('#eatInviteDialog')).to_be_hidden()
  # Text alone is never a typed card, including when it mimics a legacy fallback.
  fake='🥤 邀请你一起喝：仅文本假卡片（新版客户端可加入）'
  await c.locator('#input').fill(fake);await c.locator('.send-btn').click()
  await expect(c.locator('#msgs .msg:not(.pending-msg)').filter(has_text='仅文本假卡片')).to_have_count(1)
  assert await c.locator('#msgs .eat-invite-card').filter(has_text='仅文本假卡片').count()==0
  assert not errors,errors
  print('PASS delayed real GET vs newer WebSocket revision, visible dialog automatic expiry / join rejected, ESC closes, ordinary text is not an interactive card; no JS exceptions',flush=True)
  await browser.close()
async def main():
 with tempfile.TemporaryDirectory(prefix='invite-web-qa-') as tmp:
  db=Path(tmp)/'qa.db'
  with socket.socket() as sk:sk.bind(('127.0.0.1',0));port=sk.getsockname()[1]
  addr='127.0.0.1:'+str(port);base='http://'+addr
  env=dict(os.environ,EYA_DATA_DIR=tmp,EYA_DB_PATH=str(db),EYA_WEB_DIR=str(ROOT/'web'),EYA_SECRET_KEY=uuid.uuid4().hex,EYA_ADMIN_USERNAME='inviteqa',EYA_ADMIN_PASSWORD=uuid.uuid4().hex,EYA_INVITE_REQUIRED='0',EYA_ALLOW_LOCAL_AUTH='0',HTTP_PROXY='http://127.0.0.1:1',HTTPS_PROXY='http://127.0.0.1:1',NO_PROXY='127.0.0.1,localhost')
  with subprocess.Popen([os.environ['GATEWAY'],'-addr',addr],cwd=ROOT,env=env,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL) as process:
   try:
    for _ in range(100):
     if process.poll() is not None:raise RuntimeError('local gateway startup failed')
     try:
      with urlopen(base+'/health',timeout=.2) as h:
       if h.status==200:break
     except OSError:await asyncio.sleep(.08)
    await run(base,db)
   finally:process.terminate()
if __name__=='__main__':asyncio.run(main())
