"""Real loopback gateway regressions for the six user-approved follow-up UX issues."""
import asyncio,os,runpy
from pathlib import Path
from urllib.parse import urlparse,parse_qs
from playwright.async_api import async_playwright,expect
MOD=runpy.run_path(str(Path(__file__).with_name('gateway_browser_smoke.py')))
async def run(base,user,pw):
 async with async_playwright() as play:
  b=await play.chromium.launch(executable_path=os.getenv('CHROMIUM'),args=['--disable-background-networking'])
  c=await b.new_context(viewport={'width':1280,'height':860},reduced_motion='reduce');p=await c.new_page();p.set_default_timeout(6000)
  errors=[];queries=[];p.on('pageerror',lambda e:errors.append(str(e)))
  async def route(r):
   u=urlparse(r.request.url)
   if u.netloc!=urlparse(base).netloc:return await r.abort()
   if u.path=='/api/search':queries.append(parse_qs(u.query))
   await r.continue_()
  await c.route('**/*',route)
  await p.goto(base+'/');await p.locator('#loginUser').fill(user);await p.locator('#loginPass').fill(pw);await p.locator('#authBtn').click();await p.wait_for_function('transportReady()')
  await p.locator('#input').fill('可检索的本地消息');await p.locator('.send-btn').click();await expect(p.locator('#msgs')).to_contain_text('可检索的本地消息')
  await p.locator('[title=搜索聊天记录]').click();await p.locator('#searchKw').fill('可检索');await expect(p.locator('#searchResults')).to_contain_text('可检索的本地消息')
  await p.locator('#fDate').click();await p.locator('#dateFrom').fill('2000-01-01');await p.locator('#dateTo').fill('2000-01-02')
  await expect(p.locator('#searchResults')).to_contain_text('没有找到');await p.locator('#fDate').click()
  await expect(p.locator('#fDate')).to_have_class(__import__('re').compile(r'\bon\b'));await expect(p.locator('#fDate')).to_have_attribute('aria-expanded','false')
  await expect(p.locator('#searchAppliedText')).to_contain_text('2000-01-01')
  assert 'frm' in queries[-1]
  await p.locator('#searchClearFilters').click();await expect(p.locator('#searchApplied')).to_be_hidden();await expect(p.locator('#searchResults')).to_contain_text('可检索的本地消息')
  assert 'frm' not in queries[-1] and queries[-1]['q']==['可检索']
  await p.locator('#fMedia').click();await expect(p.locator('#searchKw')).to_have_value('可检索');await expect(p.locator('#searchKw')).to_be_disabled()
  await expect(p.locator('#searchAppliedText')).to_contain_text('暂不使用关键词')
  await p.locator('#fMedia').click();await expect(p.locator('#searchKw')).to_be_enabled();await expect(p.locator('#searchResults')).to_contain_text('可检索的本地消息')
  print('PASS hidden date retains active indicator, one-click reset keeps keyword, media toggle restores keyword',flush=True)
  await p.locator('#searchModal [title=关闭]').click()
  async def logoutfail(r):await r.abort()
  await p.route('**/api/logout',logoutfail);await p.locator('.logout-btn').click()
  await expect(p.get_by_text('未能退出登录，请检查网络后重试',exact=True)).to_be_visible();await expect(p.locator('.logout-btn')).to_be_enabled();assert await p.locator('#app').is_visible()
  await p.unroute('**/api/logout');await p.locator('.logout-btn').click();await expect(p.locator('#loginUser')).to_be_visible()
  assert (await (await c.request.get(base+'/api/me')).json())['user'] is None
  print('PASS logout failure retains session and clearly offers retry; success actually expires session',flush=True)
  await p.locator('#loginUser').fill(user);await p.locator('#loginPass').fill(pw);await p.locator('#authBtn').click();await p.wait_for_function('transportReady()')
  await p.goto(base+'/admin.html#/qa');await p.locator('#qaTabs [data-pane=courses]').click()
  await p.locator('#c-id').fill('ux_course');await p.locator('#c-name').fill('测试课程');await p.locator('#saveCourseBtn').click();await expect(p.locator('#course-list')).to_contain_text('测试课程')
  await p.locator('[data-act=edit-course][data-id=ux_course]').click();await expect(p.locator('#c-name')).to_be_focused()
  assert await p.locator('#c-name').evaluate('e=>{let r=e.getBoundingClientRect();return r.top>=0&&r.bottom<=innerHeight}')
  await p.locator('#c-name').fill('课程未保存草稿')
  async with p.expect_event('dialog') as ev:
   clicked=asyncio.create_task(p.locator('[data-page=tips]').click());await (await ev.value).dismiss();await clicked
  await expect(p.locator('#c-name')).to_have_value('课程未保存草稿')
  await p.locator('#saveCourseBtn').click();await expect(p.locator('#course-list')).to_contain_text('课程未保存草稿')
  await p.locator('[data-page=tips]').click();await expect(p.locator('#tpCfgBtn')).to_be_visible()
  await p.locator('[data-page=qa]').click();await p.locator('#qaTabs [data-pane=prompts]').click()
  await p.locator('#p-template').fill('只在测试中保留的草稿')
  async with p.expect_event('dialog') as ev:
   clicked=asyncio.create_task(p.locator('[data-page=tips]').click());await (await ev.value).dismiss();await clicked
  await expect(p.locator('#p-template')).to_have_value('只在测试中保留的草稿')
  async with p.expect_event('dialog') as ev:
   clicked=asyncio.create_task(p.locator('[data-page=tips]').click());await (await ev.value).accept();await clicked
  await expect(p.locator('#tpCfgBtn')).to_be_visible()
  print('PASS course editor scroll/focus, unsaved route protection for course and prompt; saving releases guard',flush=True)
  await p.locator('#tpNewContent').fill('本地行内设置');await p.locator('#tpAddBtn').click()
  t=p.locator('#tpTbody textarea[data-role=content]').filter(has_text='本地行内设置');await t.wait_for();tid=await t.get_attribute('data-id')
  x=p.locator('#tpTbody input[data-role=weight][data-id="'+tid+'"]');old=await x.input_value()
  async def fail(r):
   if r.request.method=='PUT':await r.fulfill(status=503,json={'ok':False,'detail':'模拟失败'})
   else:await r.continue_()
  await p.route('**/api/admin/tips/'+tid,fail);await x.fill('31');await x.press('Tab')
  row=x.locator('xpath=ancestor::tr');await expect(row.locator('[data-row-status]')).to_contain_text('未保存');await expect(x).to_have_value(old)
  sw=row.locator('[data-role=active]');v=await sw.get_attribute('aria-checked');await sw.click();await expect(sw).to_have_attribute('aria-checked',v)
  await expect(row.locator('[data-row-status]')).to_contain_text('未保存');await p.unroute('**/api/admin/tips/'+tid)
  await x.fill('31');await x.press('Tab');await expect(row.locator('[data-row-status]')).to_have_text('已保存');await p.reload();await expect(p.locator('#tpTbody input[data-id="'+tid+'"]')).to_have_value('31')
  print('PASS failed Tips weight/switch revert visibly; successful retry persists',flush=True)
  assert not errors,errors
  await b.close()
if __name__=='__main__':MOD['main'].__globals__['run']=run;asyncio.run(MOD['main']())
