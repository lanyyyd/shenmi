"""Real multi-user shared wheel acceptance; isolated loopback Go gateway."""
import asyncio,os,runpy,uuid
from urllib.parse import urlparse
from pathlib import Path
from playwright.async_api import async_playwright,expect
MOD=runpy.run_path(str(Path(__file__).with_name('gateway_browser_smoke.py')))
async def run(base,user,pw):
 async with async_playwright() as play:
  b=await play.chromium.launch(executable_path=os.getenv('CHROMIUM'),args=['--disable-background-networking'])
  errors=[]
  async def member(name):
   ctx=await b.new_context(viewport={'width':360,'height':800},reduced_motion='reduce')
   async def route(r):
    if urlparse(r.request.url).netloc!=urlparse(base).netloc:await r.abort()
    else:await r.continue_()
   await ctx.route('**/*',route);p=await ctx.new_page();p.set_default_timeout(7000);p.on('pageerror',lambda e:errors.append(str(e)))
   await p.goto(base+'/');await p.locator('#tabReg').click();await p.locator('#regUser').fill(name);await p.locator('#regPass').fill(uuid.uuid4().hex);await p.locator('#authBtn').click()
   await p.wait_for_function('transportReady()');await p.goto(base+'/eat.html');await expect(p.locator('#app')).to_be_visible()
   await p.locator('[data-tab=wheel]').click();await expect(p.locator('#wheelSync')).to_contain_text('已同步')
   return ctx,p
  ca,a=await member('wheel_owner');cb,p=await member('wheel_friend');cc,c=await member('wheel_other')
  async def drink(page):await page.get_by_role('button',name='今天喝点啥').click();await expect(page.locator('#spinBtn')).to_be_enabled()
  async def edit(page):await page.locator('#wheelEdit').click();await expect(page.locator('#wheelEditMask')).to_be_visible()
  async def save(page):await page.locator('#wheelSave').click();await expect(page.locator('#wheelEditMask')).to_be_hidden()
  async def contains(page,txt):await expect(page.locator('#drinkOptionList')).to_contain_text(txt,timeout=8000)
  for page in [a,p,c]:await drink(page);await expect(page.locator('#wheelCount')).to_contain_text('16')
  await edit(a);await a.locator('#wheelItemsEdit').fill('茶饮 | 青茶\n日常 | 牛奶');await save(a)
  await contains(p,'青茶');await contains(c,'青茶')
  await expect(p.locator('#wheelCount')).to_contain_text('2')
  print('PASS two other open ordinary accounts observe edited shared drink preset',flush=True)
  # The second member may edit. Holding an old editor draft cannot overwrite the other account.
  await edit(a);await edit(p)
  await a.locator('#wheelItemsEdit').fill('茶饮 | 红茶\n日常 | 牛奶');await p.locator('#wheelItemsEdit').fill('咖啡 | 陈旧草稿')
  await save(a);await contains(c,'红茶')
  await p.locator('#wheelSave').click()
  await expect(p.locator('#wheelEditStatus')).to_contain_text('已更新')
  await expect(p.locator('#wheelItemsEdit')).to_have_value('咖啡 | 陈旧草稿')
  async def accept_dialog(d):await d.accept()
  p.on('dialog',accept_dialog);await p.locator('#wheelReloadDraft').click()
  await expect(p.locator('#wheelItemsEdit')).to_have_value('茶饮 | 红茶\n日常 | 牛奶')
  await p.locator('#wheelItemsEdit').fill('咖啡 | 拿铁\n日常 | 纯水');await save(p);await contains(a,'拿铁')
  print('PASS both ordinary members edit, stale draft conflict preserved/reloaded/retried',flush=True)
  # Previously supported restaurant-backed food still behaves as an actual task and editor
  # removes candidates from the wheel only, not the dish table.
  await a.locator('[data-tab=mine]').click();await a.locator('#addStoreBtn').click()
  await a.locator('[data-k=name]').fill('测试餐馆');await a.locator('#formSave').click();await expect(a.locator('#formMask')).to_be_hidden()
  await a.locator('#addDishBtn').click();await a.locator('[data-k=name]').fill('真实菜品');await a.locator('[data-k=price]').fill('9');await a.locator('#formSave').click();await expect(a.locator('#formMask')).to_be_hidden()
  await a.locator('[data-tab=wheel]').click();await a.get_by_role('button',name='今天吃点啥').click()
  await p.get_by_role('button',name='今天吃点啥').click();await contains(p,'真实菜品')
  await edit(a);await a.locator('#wheelDishList input').first.uncheck();await a.locator('#wheelItemsEdit').fill('普通候选');await save(a)
  await contains(p,'普通候选');await expect(p.locator('#drinkOptionList')).not_to_contain_text('真实菜品')
  await p.locator('#spinBtn').click();await expect(p.locator('#plainWheelName')).to_have_text('普通候选')
  assert (await (await cb.request.get(base+'/api/eat/task')).json())['task'] is None
  assert len((await (await cb.request.get(base+'/api/eat/dishes')).json())['dishes'])==1
  await edit(p);await p.locator('#wheelDishList input').first.check();await p.locator('#wheelItemsEdit').fill('');await save(p)
  await contains(a,'真实菜品');await a.locator('#spinBtn').click();await a.locator('#resultEatBtn').click()
  await expect(a.locator('#resultArea')).to_contain_text('真实菜品')
  assert (await (await ca.request.get(base+'/api/eat/task')).json())['task']['dishName']=='真实菜品'
  assert (await (await cb.request.get(base+'/api/eat/task')).json())['task'] is None
  print('PASS shared food exclusions do not delete dishes; manual draw writes no task; linked dish confirmation remains personal',flush=True)
  # Custom privacy defaults to owner-only. Search actual usernames and share with just B.
  await a.locator('#wheelNew').click();await a.locator('#wheelName').fill('仅朋友的转盘');await a.locator('#wheelItemsEdit').fill('甲\n乙');await save(a)
  await expect(a.locator('#customWheelSelect')).not_to_have_value('')
  custom=await a.locator('#customWheelSelect').input_value();cid=custom.split(':')[1]
  await p.wait_for_timeout(5500)
  assert await p.locator('#customWheelSelect option[value="'+custom+'"]').count()==0
  assert await c.locator('#customWheelSelect option[value="'+custom+'"]').count()==0
  assert (await cb.request.get(base+'/api/eat/wheels/'+cid)).status==404
  await edit(a);await a.locator('#wheelVisibility').select_option('selected');await a.locator('#wheelMemberSearch').fill('wheel_friend')
  await expect(a.locator('#wheelMembers label')).to_have_count(1);await expect(a.locator('#wheelMembers')).to_contain_text('wheel_friend')
  await a.locator('#wheelMembers input').check();await save(a)
  await p.locator('#customWheelSelect option[value="'+custom+'"]').wait_for(state='attached',timeout=8500)
  await p.locator('#customWheelSelect').select_option(custom);await expect(p.locator('#wheelEdit')).to_be_hidden()
  await p.locator('#spinBtn').click();await expect(p.locator('#plainWheelName')).to_be_visible()
  assert await c.locator('#customWheelSelect option[value="'+custom+'"]').count()==0
  assert (await cb.request.put(base+'/api/eat/wheels/'+cid,data={'revision':2})).status==403
  # Change to public and then private; viewers lose access and late animation/results.
  await edit(a);await a.locator('#wheelVisibility').select_option('public');await save(a)
  await c.locator('#customWheelSelect option[value="'+custom+'"]').wait_for(state='attached',timeout=8500);await c.locator('#customWheelSelect').select_option(custom)
  await p.emulate_media(reduced_motion='no-preference');await p.locator('#spinBtn').click()
  await edit(a);await a.locator('#wheelVisibility').select_option('private');await save(a)
  await p.evaluate('window.dispatchEvent(new Event("focus"))')
  await expect(p.locator('#customWheelSelect option[value="'+custom+'"]')).to_have_count(0,timeout=8500)
  await expect(c.locator('#customWheelSelect option[value="'+custom+'"]')).to_have_count(0,timeout=8500)
  await p.wait_for_timeout(3100);await expect(p.locator('#plainWheelName')).to_have_count(0)
  assert (await cb.request.get(base+'/api/eat/wheels/'+cid)).status==404
  print('PASS private/default, selected by actual username, read-only recipient, public, revocation in open clients and old animation canceled',flush=True)
  # Mobile editor use and failed write keeps rather than erases draft.
  await a.set_viewport_size({'width':320,'height':730});await edit(a)
  assert await a.evaluate('document.documentElement.scrollWidth<=innerWidth')
  await a.locator('#wheelItemsEdit').fill('失败保留')
  async def fail_put(r):
   if r.request.method=='PUT':await r.fulfill(status=503,json={'detail':'本地模拟失败'})
   else:await r.continue_()
  await a.route('**/api/eat/wheels/'+cid,fail_put)
  await a.locator('#wheelSave').click();await expect(a.locator('#wheelEditStatus')).to_contain_text('本地模拟失败')
  await expect(a.locator('#wheelItemsEdit')).to_have_value('失败保留');await expect(a.locator('#wheelSave')).to_be_enabled()
  await a.unroute('**/api/eat/wheels/'+cid)
  await a.locator('#wheelCancel').click();await edit(a);a.on('dialog',accept_dialog);await a.locator('#wheelDelete').click()
  await expect(a.locator('#wheelEditMask')).to_be_hidden();await expect(a.locator('#customWheelSelect option[value="'+custom+'"]')).to_have_count(0)
  assert not errors,errors;print('PASS 320px mobile editor, failed save keeps input, confirmed owner delete',flush=True)
  await b.close()
if __name__=='__main__':MOD['main'].__globals__['run']=run;asyncio.run(MOD['main']())
