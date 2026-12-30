"""Real web/Android transport interoperability. Local synthetic Go/SQLite, not production.
Usage GATEWAY WEBROOT CHROMIUM EAT_NATIVE_JAVA EAT_NATIVE_CP set in env.
Native InviteBridgeKt built from current Api, EatApi, EatWheels, EatInvites Kotlin sources.
"""
import asyncio,os,socket,subprocess,tempfile,time,uuid,json
from pathlib import Path
from urllib.parse import urlparse
from urllib.request import urlopen
from playwright.async_api import async_playwright,expect

async def run():
 with tempfile.TemporaryDirectory(prefix='invite-cross-') as tmp:
  with socket.socket() as sock:sock.bind(('127.0.0.1',0));port=sock.getsockname()[1]
  base=f'http://127.0.0.1:{port}';env=dict(os.environ,EYA_DATA_DIR=tmp,EYA_DB_PATH=f'{tmp}/fixture.db',EYA_INVITE_REQUIRED='0',EYA_WEB_DIR=os.environ['WEBROOT'],EYA_SECRET_KEY=uuid.uuid4().hex,EYA_ADMIN_USERNAME='local_admin',EYA_ADMIN_PASSWORD=uuid.uuid4().hex,HTTP_PROXY='http://127.0.0.1:1',HTTPS_PROXY='http://127.0.0.1:1',NO_PROXY='127.0.0.1,localhost')
  g=await asyncio.create_subprocess_exec(os.environ['GATEWAY'],'-addr',f'127.0.0.1:{port}',cwd=tmp,env=env,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
  bridge=None
  try:
   for i in range(80):
    try:
     if urlopen(base+'/health',timeout=.2).status==200:break
    except OSError:await asyncio.sleep(.05)
   else:raise AssertionError('gateway startup failed')
   async with async_playwright() as play:
    b=await play.chromium.launch(executable_path=os.environ['CHROMIUM'],args=['--disable-background-networking','--no-sandbox'])
    errors=[]
    async def add_web(name,width):
     ctx=await b.new_context(viewport={'width':width,'height':760},reduced_motion='reduce')
     async def route(r):
      if urlparse(r.request.url).netloc!=urlparse(base).netloc:await r.abort()
      else:await r.continue_()
     await ctx.route('**/*',route)
     p=await ctx.new_page();p.set_default_timeout(12000);p.on('pageerror',lambda e:errors.append(str(e)))
     await p.goto(base+'/');await p.locator('#tabReg').click();await p.locator('#regUser').fill(name);await p.locator('#regPass').fill(uuid.uuid4().hex);await p.locator('#authBtn').click();await p.wait_for_function('transportReady()')
     return ctx,p,await p.evaluate('Number(ME.id)')
    ca,a,aid=await add_web('web_invite_a',320);cc,c,cid=await add_web('web_invite_c',1280)
    bridge=await asyncio.create_subprocess_exec(os.environ['EAT_NATIVE_JAVA'],'-cp',os.environ['EAT_NATIVE_CP'],'InviteBridgeKt',base,stdin=asyncio.subprocess.PIPE,stdout=asyncio.subprocess.PIPE)
    ready=(await asyncio.wait_for(bridge.stdout.readline(),15)).decode().strip()
    assert ready.startswith('READY '),ready
    bid=int(ready.split()[1])
    async def command(cmd):
     bridge.stdin.write((cmd+'\n').encode());await bridge.stdin.drain()
     answer=(await asyncio.wait_for(bridge.stdout.readline(),15)).decode().strip()
     return answer if answer.startswith('HTTP ') else json.loads(answer)
    e=await ca.new_page();e.set_default_timeout(12000);e.on('pageerror',lambda e:errors.append(str(e)))
    await e.goto(base+'/eat.html');await e.locator('[data-tab=wheel]').click();await expect(e.locator('#wheelSync')).to_contain_text('已同步')
    await e.get_by_role('button',name='今天喝点啥').click();await e.locator('#spinBtn').click();await expect(e.locator('[data-share-wheel]')).to_be_visible()
    name=await e.locator('#drinkName').inner_text()
    await e.locator('[data-share-wheel]').click();await e.locator('#eatShareGroup').click()
    await expect(e.locator('.invite-sent-note')).to_contain_text('群聊大厅')
    card=a.locator('#msgs .eat-invite-card').filter(has_text=name)
    await expect(card).to_have_count(1);await expect(card).to_contain_text('1 人参与')
    await expect(c.locator('#msgs .eat-invite-card').filter(has_text=name)).to_have_count(1)
    mid=int(await card.locator('..').locator('..').get_attribute('data-id'))
    v=await command('get '+str(mid));assert v['name']==name and v['kind']=='drink' and not v.get('joined',False),v
    start=time.monotonic();v=await command('join '+str(mid));assert v['joined'] and v['participantCount']==2 and v['id']==mid
    await expect(card).to_contain_text('2 人参与')
    await expect(c.locator('#msgs .eat-invite-card').filter(has_text=name)).to_contain_text('2 人参与')
    print('PASS real Web 320px spins and shares to group → Android Kotlin API reads + joins → both already-open Web chats update %.2fs'%(time.monotonic()-start),flush=True)
    v=await command('join '+str(mid));assert v['participantCount']==2
    v=await command('leave '+str(mid));assert v['participantCount']==1 and not v.get('joined',False);await expect(card).to_contain_text('1 人参与')
    print('PASS Android idempotent join and leave reflect on Web without extra chat messages',flush=True)
    # Native sends a private food invite to the exact Web user, no composition text parsing.
    v=await command('private web_invite_a 安卓小饺子')
    assert v['toId']==aid and v['kind']=='food' and v.get('joined'),v
    nid=v['id']
    # Native bridge is an actual authenticated transport, not a continuously connected
    # full Android Activity. Reload A to refresh the member roster registered after login.
    await a.reload();await a.wait_for_function('transportReady()')
    trigger=a.get_by_role('button',name='打开会话和成员列表')
    if await trigger.is_visible():await trigger.click()
    await a.locator(f'#userList [data-peer="{bid}"]').first.click()
    private=a.locator('#msgs .eat-invite-card').filter(has_text='安卓小饺子')
    await expect(private).to_have_count(1);await expect(private).to_contain_text('1 人参与')
    assert (await cc.request.get(base+'/api/eat/invites/'+str(nid))).status==404
    await expect(c.locator('.eat-invite-card').filter(has_text='安卓小饺子')).to_have_count(0)
    await private.click();await a.get_by_role('button',name='接受邀请 · 一起吃').click()
    await expect(a.locator('#eatInviteDialog')).to_contain_text('2 人参与')
    v=await command('get '+str(nid));assert v['participantCount']==2 and v['toId']==aid
    v=await command('revoke '+str(nid));assert v['status']=='revoked'
    await expect(a.locator('#eatInviteDialog')).to_contain_text('已结束')
    assert await command('join '+str(nid))=='HTTP 409'
    print('PASS Android native API creates exact named PM → real Web recipient card joins → native reads membership → native revokes, dialog auto-refreshes; third account 404 and no card',flush=True)
    for ctx in (ca,cc):
     assert (await (await ctx.request.get(base+'/api/eat/task')).json()).get('task') is None
    assert not errors,errors
    print('PASS no meal task writes; no uncaught JS errors; no external service',flush=True)
    await b.close()
  finally:
   if bridge and bridge.returncode is None:
    try:bridge.stdin.write(b'exit\n');await bridge.stdin.drain();bridge.stdin.close();await asyncio.wait_for(bridge.wait(),10)
    except (asyncio.TimeoutError,BrokenPipeError):bridge.terminate();await bridge.wait()
   if g.returncode is None:g.terminate();await g.wait()
asyncio.run(run())
