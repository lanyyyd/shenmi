"""Usage: GATEWAY=/path/to/newly-built/gateway CHROMIUM=/path/to/chrome python3 tests/gateway_browser_smoke.py
Runs only on a temporary local SQLite gateway; creates disposable test data. No production URL option."""
import asyncio,os,socket,subprocess,tempfile,uuid,sys
from pathlib import Path
from urllib.parse import urlparse
from urllib.request import urlopen
from playwright.async_api import async_playwright,expect
ROOT=Path(__file__).resolve().parents[1]
PAGES=['overview','users','cloud','saves','steam','wallpapers','update','qa','tips','points','level','gacha','ai','ai-image']
async def run(base,user,pw):
 async with async_playwright() as play:
  b=await play.chromium.launch(executable_path=os.getenv('CHROMIUM'),args=['--disable-background-networking'])
  c=await b.new_context(viewport={'width':1280,'height':860},reduced_motion='reduce');p=await c.new_page();p.set_default_timeout(6000)
  errors=[];bad=[];responses=[];external=[];p.on('pageerror',lambda e:errors.append(str(e)))
  def resp(r):
   if '/api/' in r.url:
    responses.append((r.status,urlparse(r.url).path))
    if r.status>=400:bad.append(responses[-1])
  p.on('response',resp)
  async def route(r):
   if urlparse(r.request.url).netloc!=urlparse(base).netloc:external.append(urlparse(r.request.url).hostname);await r.abort()
   else:await r.continue_()
  await c.route('**/*',route)
  # Anonymous → real interactive login with a synthetic local admin; then actual WebSocket and history search.
  await p.goto(base+'/');await p.locator('#loginUser').fill(user);await p.locator('#loginPass').fill(pw);await p.locator('#authBtn').click()
  await expect(p.locator('#app')).to_be_visible();await p.wait_for_function("window.WebSocket && typeof transportReady==='function' && transportReady()")
  await p.locator('#input').fill('本地端到端校验消息');await p.locator('.send-btn').click()
  await p.locator('#msgs .msg[data-id]:not(.pending-msg)').filter(has_text='本地端到端校验消息').wait_for()
  await p.reload();await p.locator('#msgs .msg[data-id]').filter(has_text='本地端到端校验消息').wait_for()
  print('PASS gateway login, real WebSocket send/ACK and persisted history',flush=True)
  bad.clear()
  for page in PAGES:
   await p.goto(base+'/admin.html#/'+page)
   await p.locator('#adminSidebar [data-page="'+page+'"].on').wait_for()
   await p.wait_for_load_state('networkidle')
   assert await p.locator('#adminView').inner_text(),page
   assert not await p.locator('#adminView .adm-deny').count(),page
   assert '页面加载出错' not in await p.locator('#adminView').inner_text(),page
   print('PASS admin',page,flush=True)
  assert not bad,bad
  # Actual add-store/add-dish -> draw -> confirm -> drink. No AI endpoint or production service.
  await p.goto(base+'/eat.html');await expect(p.locator('#app')).to_be_visible()
  await p.locator('[data-tab=mine]').click();await p.locator('#addStoreBtn').click()
  await p.locator('[data-k=name]').fill('本地测试店');await p.locator('[data-k=location]').fill('本地测试地点');await p.locator('#formSave').click();await expect(p.locator('#formMask')).to_be_hidden()
  await p.locator('#addDishBtn').click();await p.locator('[data-k=name]').fill('本地测试菜');await p.locator('[data-k=price]').fill('9.50')
  await p.locator('#formSave').click();await expect(p.locator('#formMask')).to_be_hidden()
  await p.locator('[data-tab=wheel]').click();await p.locator('#spinBtn').click();await p.locator('#resultEatBtn').click()
  await expect(p.locator('#resultArea')).to_contain_text('已确认：本地测试菜')
  task0=await (await c.request.get(base+'/api/eat/task')).json()
  await p.get_by_role('button',name='今天喝点啥').click();await p.get_by_role('button',name='果味',exact=True).click()
  await p.locator('#spinBtn').click();await p.locator('#keepDrink').click();await expect(p.locator('#dailyDrink')).to_contain_text('今天已选')
  task1=await (await c.request.get(base+'/api/eat/task')).json()
  assert task0['task']['id']==task1['task']['id'] and task1['task']['dishName']=='本地测试菜'
  await p.locator('[data-tab=review]').click();await p.locator('#newReviewBtn').click()
  await p.locator('#rvComment').fill('本地回归记录');await p.locator('#rvSubmit').click()
  await expect(p.locator('#reviewFeed')).to_contain_text('本地回归记录')
  print('PASS real food store, dish, candidate, personal task, independent drink and review write/read',flush=True)
  await p.locator('[data-tab=mine]').click();await p.locator('#logoutBtn').click();await expect(p.locator('#loginScreen')).to_be_visible()
  assert (await (await c.request.get(base+'/api/me')).json())['user'] is None
  # Fresh ordinary member: registration, daily sign-in, wallet/order list and level board.
  await p.goto(base+'/');await p.locator('#tabReg').click();await p.locator('#regUser').fill('member_fixture');await p.locator('#regPass').fill(uuid.uuid4().hex)
  await p.locator('#authBtn').click();await expect(p.locator('#app')).to_be_visible()
  await p.locator('#signinBtn').click();await expect(p.locator('#signinModal')).to_be_visible();await p.locator('#signinModal [title=关闭]').click()
  await expect(p.locator('#signinBtn')).to_have_attribute('title','今日已签到')
  await p.locator('#walletBtn').click();await expect(p.locator('#walletModal')).to_be_visible()
  await p.get_by_role('button',name='我的订单').click();await expect(p.locator('#ordersModal')).to_be_visible()
  await p.locator('#ordersModal [title=关闭]').click();await p.locator('#walletModal [title=关闭]').click()
  await p.locator('[title=个人中心]').click();await p.locator('#pfLevelCard').click();await p.locator('#lvTabBoard').click()
  await expect(p.locator('#lvBoard')).to_contain_text('member_fixture')
  await p.goto(base+'/admin.html#/users');await expect(p.locator('#adminView .adm-deny')).to_be_visible()
  print('PASS logout confirmed on server, member registration, sign-in, wallet/orders, levels and non-admin gate',flush=True)
  assert not errors,errors
  assert not bad,bad
  print('PASS',len(set(path for status,path in responses)),'distinct API paths observed; external browser requests blocked:',sorted(set(external)),flush=True)
  await b.close()
async def main():
 exe=Path(os.environ['GATEWAY']).resolve();user='smoke_admin';pw=uuid.uuid4().hex
 with tempfile.TemporaryDirectory(prefix='local-eat-smoke-') as data:
  with socket.socket() as sock:sock.bind(('127.0.0.1',0));port=sock.getsockname()[1]
  addr='127.0.0.1:'+str(port);base='http://'+addr
  env=dict(os.environ,EYA_DATA_DIR=data,EYA_DB_PATH=str(Path(data)/'test.db'),EYA_WEB_DIR=str(ROOT/'web'),EYA_SECRET_KEY=uuid.uuid4().hex,EYA_ADMIN_USERNAME=user,EYA_ADMIN_PASSWORD=pw,EYA_INVITE_REQUIRED='0',EYA_ALLOW_LOCAL_AUTH='0',HTTP_PROXY='http://127.0.0.1:1',HTTPS_PROXY='http://127.0.0.1:1',NO_PROXY='127.0.0.1,localhost')
  with subprocess.Popen([str(exe),'-addr',addr],cwd=ROOT,env=env,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL) as pr:
   try:
    for _ in range(100):
     if pr.poll() is not None:raise RuntimeError('local gateway failed to start')
     try:
      with urlopen(base+'/health',timeout=.25) as s:
       if s.status==200:break
     except OSError:await asyncio.sleep(.08)
    await run(base,user,pw)
   finally:pr.terminate()
if __name__=='__main__':asyncio.run(main())
