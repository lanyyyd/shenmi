"""Local real Chromium + temporary SQLite only; failures/observations rechecked after patch.
Usage: GATEWAY=/... CHROMIUM=/... python tests/eat_review_journeys.py
QA_SOURCE and QA_BASELINE optional for replay against the unchanged original.
"""
import asyncio, os, runpy, uuid, base64
from pathlib import Path
from urllib.parse import urlparse
from playwright.async_api import async_playwright, expect
ROOT=Path(os.environ['QA_SOURCE']).resolve() if os.getenv('QA_SOURCE') else Path(__file__).resolve().parents[1]
MOD=runpy.run_path(str(ROOT/'tests/gateway_browser_smoke.py'))
OLD=os.getenv('QA_BASELINE')=='1'
async def run(base,_u,_p):
 async with async_playwright() as play:
  b=await play.chromium.launch(executable_path=os.getenv('CHROMIUM'),args=['--disable-background-networking'])
  errors=[]
  async def member(name,width=1280):
   ctx=await b.new_context(viewport={'width':width,'height':800},reduced_motion='reduce')
   async def route(r):
    if urlparse(r.request.url).netloc==urlparse(base).netloc:await r.continue_()
    else:await r.abort()
   await ctx.route('**/*',route);p=await ctx.new_page();p.on('pageerror',lambda e:errors.append(str(e)));p.set_default_timeout(6500)
   await p.goto(base+'/');await p.locator('#tabReg').click();await p.locator('#regUser').fill(name);await p.locator('#regPass').fill(uuid.uuid4().hex)
   await p.locator('#authBtn').click();await p.wait_for_function('transportReady()');await p.goto(base+'/eat.html');await p.locator('#page-home.active').wait_for();return p
  a=await member('eat_owner');bpage=await member('eat_friend',320);c=await member('eat_third',390)
  async def tab(p,s):await p.locator('[data-tab='+s+']').click()
  async def confirm_form(p):await p.locator('#formSave').click();await expect(p.locator('#formMask')).to_be_hidden()
  async def api(p,path):return await (await p.request.get(base+'/api/eat/'+path)).json()
  async def detail(p,d):
   await p.locator('.dish').filter(has_text=d).locator('.d-name').click();await expect(p.locator('#dishMask')).to_be_visible()
  async def attach_task(p,d,scope,positive=True):
   await detail(p,d);await p.locator('#eatThisDishBtn').click();await expect(p.locator('#infoMask')).to_be_visible()
   await p.locator('#modalScope').select_option(scope)
   await p.locator('#infoPrimary' if positive else '#infoSecondary').click();await expect(p.locator('#infoMask')).to_be_hidden()
  async def loadstore(p):
   await p.reload();await p.locator('#storeList .store-card').first.wait_for()
   await p.wait_for_function('!!state.me && !document.getElementById("loginScreen").offsetWidth')
   if (await api(p,'task'))['task']:
    await p.locator('#knowBtn').click()
   await p.locator('#storeList .store-card').first.click();await expect(p.locator('#page-store')).to_have_class('page active')
  async def newreview(p,dishid,msg):
   await tab(p,'review');await p.locator('#newReviewBtn').click();await p.locator('#rvDish').select_option(str(dishid));await p.locator('#rvComment').fill(msg)
  async def postreview(p):
   async with p.expect_response(lambda r:'/api/eat/reviews' in r.url and r.request.method=='POST') as f:await p.locator('#rvSubmit').click()
   r=await f.value;return r.status,await r.json()
  await tab(a,'mine');await a.locator('#addStoreBtn').click();await a.locator('[data-k=name]').fill('社区午餐');await a.locator('[data-k=location]').fill('一楼');await confirm_form(a)
  for dish in ['豆腐','青菜']:
   await a.locator('#addDishBtn').click();await a.locator('[data-k=name]').fill(dish);await a.locator('[data-k=price]').fill('10.50');await confirm_form(a)
  ds={d['name']:d['id'] for d in (await api(a,'dishes'))['dishes']};st=(await api(a,'stores'))['stores'][0]['id']
  await loadstore(a);await loadstore(bpage);await loadstore(c)
  await expect(bpage.locator('#storeActions')).to_be_hidden();await expect(bpage.locator('[data-edit-dish]')).to_have_count(0)
  assert await bpage.evaluate('document.documentElement.scrollWidth<=innerWidth')
  await a.locator('[data-edit-store]').click();await a.locator('[data-k=location]').fill('二楼');await confirm_form(a);await expect(a.locator('#storeHero')).to_contain_text('二楼')
  await attach_task(c,'豆腐','shared',False);assert (await api(a,'task'))['task'] is None
  await attach_task(c,'豆腐','shared');shared=(await api(a,'task'))['task'];assert shared['dishName']=='豆腐'
  await attach_task(bpage,'青菜','personal');assert (await api(bpage,'task'))['task']['dishName']=='青菜'
  await tab(bpage,'wheel');await bpage.locator('#againBtn').click();await expect(bpage.locator('#resultArea')).to_contain_text('当前共享任务：豆腐')
  print('PASS 3 real accounts; owner store edit, readonly controls, 320px; cancel/no write, shared/personal/rejoin',flush=True)
  await newreview(bpage,ds['青菜'],'午餐记录 青菜');await bpage.locator('#rvStars [data-v="5"]').click()
  status,res=await postreview(bpage);assert status==200
  await expect(bpage.locator('#reviewMask')).to_be_hidden();await expect(bpage.locator('#reviewFeed')).to_contain_text('午餐记录 青菜')
  cur=(await api(bpage,'task'))['task'];assert res['taskCompleted']==OLD;assert (cur is None) if OLD else (cur and cur['id']==shared['id'])
  print(('REPRO' if OLD else 'PASS')+' A: shared 豆腐, B records unrelated 青菜 -> taskCompleted='+str(res['taskCompleted'])+', B task='+str(cur and cur['dishName']),flush=True)
  # Like, follow-up, edit, and retain actual user-entered comment after rejected upload.
  rid=res['review']['id'];await tab(a,'review');await a.locator('[data-like="'+str(rid)+'"]').click();await expect(a.locator('[data-like="'+str(rid)+'"]')).to_contain_text('1')
  await a.locator('[data-same="'+str(rid)+'"]').click();await a.locator('#rvComment').fill('店主跟评');xx,same=await postreview(a);assert xx==200
  sid=same['review']['id'];await a.locator('[data-edit-review="'+str(sid)+'"]').click();await a.locator('#rvComment').fill('更新后的跟评');await a.locator('#rvSubmit').click();await expect(a.locator('#reviewFeed')).to_contain_text('更新后的跟评')
  await bpage.locator('[data-edit-review="'+str(rid)+'"]').click();await bpage.locator('#rvComment').fill('主评未丢')
  await bpage.locator('#rvFile').set_input_files({'name':'unreadable.png','mimeType':'image/png','buffer':b'incomplete synthetic camera file'})
  await expect(bpage.locator('#rvUploadStatus')).to_contain_text('已上传 1 张' if OLD else '失败');print(('REPRO' if OLD else 'PASS')+' E: unreadable photo -> '+await bpage.locator('#rvUploadStatus').inner_text(),flush=True);await expect(bpage.locator('#rvComment')).to_have_value('主评未丢');await bpage.locator('#rvSubmit').click();await expect(bpage.locator('#reviewFeed')).to_contain_text('主评未丢')
  await bpage.locator('[data-edit-review="'+str(rid)+'"]').click()
  png=base64.b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+jRZkAAAAASUVORK5CYII=')
  await bpage.locator('#rvFile').set_input_files({'name':'meal.png','mimeType':'image/png','buffer':png})
  await expect(bpage.locator('#rvUploadStatus')).to_contain_text('已上传 1 张')
  await bpage.locator('#rvSubmit').click();await expect(bpage.locator('#reviewMask')).to_be_hidden()
  print('PASS valid photo upload and review save; real publish/edit/like/follow-up roundtrip',flush=True)
  await loadstore(a);await a.locator('[data-edit-dish="'+str(ds['青菜'])+'"]').click();await a.locator('[data-k=price]').fill('-5');await a.locator('#formSave').click()
  if OLD:await expect(a.locator('#formMask')).to_be_hidden()
  else:await expect(a.locator('#toast')).to_contain_text('价格');await expect(a.locator('#formMask')).to_be_visible();await a.locator('#formCancel').click()
  pr=next(d['price'] for d in (await api(a,'dishes'))['dishes'] if d['id']==ds['青菜']);assert pr==(-5 if OLD else 10.5)
  print(('REPRO' if OLD else 'PASS')+' B: edit dish 10.50 to -5 -> stored price='+str(pr),flush=True)
  # The existing summary API estimates historical check-ins at the current menu price.
  await a.locator('[data-edit-dish="'+str(ds['青菜'])+'"]').click();await a.locator('[data-k=price]').fill('12.50');await confirm_form(a)
  await tab(bpage,'mine');await expect(bpage.locator('#statSpend')).to_have_text('¥12.5');await expect(bpage.locator('#statSpend').locator('..')).to_contain_text('花掉的银子' if OLD else '按当前菜价')
  print('PASS current-price cost estimate is displayed with '+('legacy actual-spend label' if OLD else 'explicit estimate label'),flush=True)
  # Let B keep an open review of 豆腐 while A deletes its dish. C still follows the global task.
  await newreview(bpage,ds['豆腐'],'正打到一半的评价');await a.locator('[data-del-dish="'+str(ds['豆腐'])+'"]').click();await a.locator('#infoSecondary').click();assert any(d['name']=='豆腐' for d in (await api(a,'dishes'))['dishes'])
  await a.locator('[data-del-dish="'+str(ds['豆腐'])+'"]').click();await a.locator('#infoPrimary').click();await expect(a.locator('.d-name').filter(has_text='豆腐')).to_have_count(0)
  await c.reload();await c.locator('#page-home.active').wait_for();now=(await api(c,'task'))['task']
  if OLD:await expect(c.locator('#taskMask')).to_be_visible();assert now and now['dishName']=='';await c.locator('#knowBtn').click()
  else:assert now is None;await expect(c.locator('#taskMask')).to_be_hidden()
  print(('REPRO' if OLD else 'PASS')+' C: removed selected dish while global task active -> C reload task='+str(None if now is None else (now['dishId'],now['dishName'])),flush=True)
  status,res=await postreview(bpage)
  if OLD:await expect(bpage.locator('#reviewMask')).to_be_hidden();assert status==200 and res['review']['dishName']==''
  else:assert status in (404,409);await expect(bpage.locator('#reviewMask')).to_be_visible();await expect(bpage.locator('#rvComment')).to_have_value('正打到一半的评价');await expect(bpage.locator('#rvStore')).to_have_value('');await bpage.locator('#rvStore').select_option(str(st));await bpage.locator('#rvDish').select_option(str(ds['青菜']));assert (await postreview(bpage))[0]==200;await expect(bpage.locator('#reviewMask')).to_be_hidden()
  print(('REPRO' if OLD else 'PASS')+' D: B drafted 豆腐 before A deleted it -> stale submit HTTP '+str(status)+', persisted='+str('review' in res),flush=True)
  # Real persisted history and pagination; seed through the normal local member API.
  for n in range(51):
   assert (await a.request.post(base+'/api/eat/reviews',data={'dishId':ds['青菜'],'comment':'页样本'+str(n)})).status==200
  await tab(bpage,'review');await expect(bpage.locator('#reviewFeed > .review-card')).to_have_count(50);await bpage.locator('#reviewMore').click();await expect(bpage.locator('#reviewMore')).to_be_hidden();await expect(bpage.locator('#reviewFeed')).to_contain_text('主评未丢')
  await tab(bpage,'mine');await bpage.locator('#mineMore').click();await expect(bpage.locator('#mineRecords')).to_contain_text('主评未丢')
  print('PASS 50+ real reviews across pages, mine older entry and guest-facing feed',flush=True)
  await loadstore(a);await a.locator('[data-del-store]').click();await a.locator('#infoPrimary').click();await expect(a.locator('#storeList')).to_contain_text('还没有店铺')
  assert not (await api(a,'dishes'))['dishes'];assert not errors,errors
  print('PASS store delete cascades reviews/dishes; 0 uncaught page errors',flush=True)
  await b.close()
if __name__=='__main__':MOD['main'].__globals__['run']=run;asyncio.run(MOD['main']())
