"""Real Chromium, loopback-only service and throwaway DB. GATEWAY, WEBROOT, CHROMIUM are required; Defaults to fixed-mode regression assertions; EXPECT_FIXED=0 is only for the original baseline."""
import asyncio, hashlib, io, json, os, pathlib, socket, sqlite3, subprocess, tempfile, uuid, zipfile
from urllib.parse import urlsplit
from urllib.request import urlopen
from playwright.async_api import async_playwright, expect
P=pathlib.Path
async def run(base,db):
 fixed=os.environ.get('EXPECT_FIXED','1')=='1'
 evidence=[]
 def mark(x,**y):
  evidence.append((x,y)); print('PASS',x,json.dumps(y,ensure_ascii=False),flush=True)
 async with async_playwright() as play:
  browser=await play.chromium.launch(executable_path=os.environ['CHROMIUM'],args=['--disable-background-networking'])
  print('Chromium',browser.version,flush=True)
  cs=[];ps=[];errors=[];ext=[]
  for name,nick in [('wallet_sender','初始昵称'),('member_one','同名会员'),('member_two','同名会员')]:
   c=await browser.new_context(viewport={'width':1280,'height':890});cs.append(c);p=await c.new_page();ps.append(p)
   p.set_default_timeout(5500)
   async def gate(r):
    if urlsplit(r.request.url).netloc!=urlsplit(base).netloc:
     ext.append(urlsplit(r.request.url).hostname); await r.abort()
    else: await r.continue_()
   await c.route('**/*',gate);p.on('pageerror',lambda e:errors.append(str(e)))
   await p.goto(base);await p.locator('#tabReg').click();await p.locator('#regUser').fill(name);await p.locator('#regPass').fill(uuid.uuid4().hex);await p.locator('#regNick').fill(nick);await p.locator('#authBtn').click();await expect(p.locator('#app')).to_be_visible();await p.wait_for_function('transportReady()')
  a,b,cc=cs;p,pb,pc=ps
  async def obj(c,path,method='get',**kw):
   r=await getattr(c.request,method)(base+path,**kw);return await r.json()
  def rows(q,*args):
   with sqlite3.connect(db) as conn:return conn.execute(q,args).fetchall()
  uid=rows('select id from users where username=?','wallet_sender')[0][0]
  mark('三个独立浏览器会话注册并建立真实 WS')
  await p.locator('[title=个人中心]').click();await expect(p.locator('#pfUsername')).to_contain_text('wallet_sender');await p.locator('#pfNick').fill('已改昵称');await p.get_by_role('button',name='保存昵称').click();await expect(p.locator('#profileModal')).to_be_hidden();await p.reload();await p.locator('[title=个人中心]').click();await expect(p.locator('#pfNick')).to_have_value('已改昵称')
  await p.locator('#pfLevelCard').click();await p.locator('#lvTabBoard').click();await expect(p.locator('#lvBoard')).to_contain_text('已改昵称');await p.keyboard.press('Escape');mark('个人中心保存→刷新→等级排行')
  with sqlite3.connect(db) as conn:
   conn.execute("INSERT OR REPLACE INTO settings(key,value) VALUES ('signin_config',?)",('{"min":30,"max":30}',))
   conn.execute("INSERT INTO point_items(name,price,stock,created_at) VALUES ('仅一件纪念卡',3,1,1)")
  for i in range(2):
   await p.locator('#signinBtn').click();await expect(p.locator('#signinTitle')).to_have_text(['签到成功','今日已签到'][i]);await expect(p.locator('#signinPoints')).to_have_text('+30');await p.locator('#signinModal [title=关闭]').click()
  assert (await obj(a,'/api/points/me'))['balance']==30;mark('签到两次仅记账一次，已签显示当日实际所得')
  await p.locator('#walletBtn').click();await expect(p.locator('#walletItems')).to_contain_text('仅一件纪念卡')
  async def transfer(to,amount):
   await p.locator('#walletTo').fill(to);await p.locator('#walletAmount').fill(amount);await p.locator('[onclick="submitTransfer()"]').click()
  await transfer('同名会员','4');await expect(p.locator('#toast')).to_contain_text('用户名' if fixed else '已转账')
  balances=[(await obj(c,'/api/points/me'))['balance'] for c in cs]
  assert balances==([30,0,0] if fixed else [26,4,0]),balances;mark('同昵称转账',balances=balances)
  await transfer('member_two','2.8');await expect(p.locator('#toast')).to_contain_text('整数' if fixed else '已转账')
  balances=[(await obj(c,'/api/points/me'))['balance'] for c in cs];assert balances==([30,0,0] if fixed else [24,4,2]);mark('小数输入',balances=balances)
  if fixed:
   rr=await a.request.post(base+'/api/points/transfer',data={'to':'member_two','amount':1.9});assert rr.status==400
   await expect(p.locator('#walletAmount')).to_have_value('2.8');mark('API拒绝非整数、UI保留草稿')
  await transfer('member_two','3');await expect(p.locator('#toast')).to_contain_text('已转账');await expect(p.locator('#walletAmount')).to_have_value('')
  assert (await obj(cc,'/api/points/logs'))['logs'][0]['delta']==3;mark('明确用户名转账→对方查看流水')
  if fixed:
   # Hold one ordinary transfer long enough to repeat the click, then release: one request, one receipt.
   gate_started=asyncio.Event();release=asyncio.Event();n=[0]
   async def slow(route):
    n[0]+=1;gate_started.set();await release.wait();await route.continue_()
   await p.route('**/api/points/transfer',slow)
   v=(await obj(cc,'/api/points/me'))['balance'];await p.locator('#walletTo').fill('member_two');await p.locator('#walletAmount').fill('1');await p.locator('#walletTransferBtn').click();await gate_started.wait();assert await p.locator('#walletTransferBtn').is_disabled();await p.locator('#walletTransferBtn').evaluate('(btn)=>btn.click()');release.set()
   await expect(p.locator('#walletAmount')).to_have_value('');await p.unroute('**/api/points/transfer',slow);assert n[0]==1 and (await obj(cc,'/api/points/me'))['balance']==v+1;mark('慢响应时重复点击只发一笔')
  p.once('dialog',lambda d: d.dismiss());await p.locator('#walletItems button').click();assert not (await obj(a,'/api/points/orders'))['orders']
  p.once('dialog',lambda d: d.accept());await p.locator('#walletItems button').click();await expect(p.locator('#walletItems')).to_contain_text('已兑完');assert await p.locator('#walletItems button').is_disabled()==fixed
  await p.get_by_role('button',name='我的订单').click();await expect(p.locator('#ordersList')).to_contain_text('仅一件纪念卡');await p.keyboard.press('Escape')
  mark('兑换取消无订单、确认扣款建单、库存售罄按钮',disabled=fixed)
  await p.locator('#rpBtn').click();await p.locator('#rpModeFixed').click();await p.locator('#rpPer').fill('2');await p.locator('#rpCount').fill('1');await p.locator('#rpSendBtn').click();await expect(pb.locator('.rp-bubble').last).to_be_visible();await pb.locator('.rp-bubble').last.click()
  await pb.locator('#rpBody button').first.click();await expect(pb.locator('#rpPopNum')).to_have_text('+2');await expect(pc.locator('.rp-bubble').last).to_have_class(__import__('re').compile(r'\bdone\b'));mark('群红包：发出→另一会话领取→第三会话已领完')
  with sqlite3.connect(db) as conn:
   conn.execute("INSERT INTO gacha_prizes(pool_id,kind,rarity,name,value,stock,created_at) VALUES ((SELECT min(id) FROM gacha_pools),'points','normal','本地体验积分',1,-1,1)")
  assert (await obj(a,'/api/gacha/info'))['enabled']
  await p.locator('#gachaBtn').click();await expect(p.locator('#gachaPrizes')).to_contain_text('积分');await p.locator('#gachaOne').click();await expect(p.locator('#grCards')).to_contain_text('1 积分');await p.locator('#grCards').click();await p.get_by_role('button',name='我的记录').click();await expect(p.locator('#gachaLogs')).to_contain_text('1 积分');await p.keyboard.press('Escape');mark('抽卡一次与奖励记录，仅本地虚拟积分')
  # Inject one isolated local storage failure; database state before/after the ordinary checkout must agree.
  with sqlite3.connect(db) as conn:
   iid=conn.execute("INSERT INTO point_items(name,price,stock,created_at) VALUES ('测试兑换失败',3,1,1)").lastrowid
   conn.execute("CREATE TRIGGER test_order_fail BEFORE INSERT ON point_redemptions BEGIN SELECT RAISE(ABORT, 'fixture_write_error'); END")
  before=(await obj(a,'/api/points/me'))['balance']
  rr=await a.request.post(base+'/api/points/redeem',data={'itemId':iid});after=(await obj(a,'/api/points/me'))['balance'];stock=rows('SELECT stock FROM point_items WHERE id=?',iid)[0][0]
  assert (rr.status,after-before,stock)==((500,0,1) if fixed else (200,-3,0)),(rr.status,after-before,stock)
  with sqlite3.connect(db) as conn:conn.execute("DROP TRIGGER test_order_fail")
  mark('模拟一笔订单写入失败：HTTP、余额变化、剩余库存',status=rr.status,balanceDelta=after-before,stock=stock)
  for path in ['/api/cloud/games','/api/cloud/my','/api/cloud/playing?game=pvz','/api/cloud/expiry-push','/api/save/games','/api/lan/info','/api/lan/identity','/api/lan/peers','/api/update/public/latest','/api/update/latest','/api/gacha/info','/api/level/me','/api/wallpapers']:
   rr=await a.request.get(base+path);assert rr.status==200,(path,rr.status);j=await rr.json();assert isinstance(j,dict);mark('本地 GET '+path,keys=sorted(j)[:6])
  rr=await a.request.get(base+'/api/steam/account/get');assert rr.status==404 and '空闲' in (await rr.json())['detail'];mark('空 Steam 账号池不给假成功')
  with sqlite3.connect(db) as conn:
   conn.execute("INSERT INTO accounts(account_name,eya_token,status) VALUES('测试样例','fixture-only','available')")
  got=await obj(a,'/api/steam/account/get');repeat=await obj(a,'/api/steam/account/get');assert got['id']==repeat['id'];assert (await b.request.get(base+'/api/steam/account/get')).status==404;mark('单个模拟 Steam 账号由首名使用者领取、重复取回相同分配')
  payload={'game':'genshin','uid':'local-fixture-7'}
  assert (await obj(a,'/api/cloud/report_play','post',data=payload))['ok'];current=await obj(b,'/api/cloud/playing?game=genshin&uid=local-fixture-7');assert current['playing']['username']=='wallet_sender';assert (await obj(a,'/api/cloud/report_stop','post',data=payload))['ok'];assert (await obj(b,'/api/cloud/playing?game=genshin&uid=local-fixture-7'))['playing'] is None;mark('云游戏在玩上报、另一会员读取、停止后消失')
  st='/api/client-settings';assert (await obj(a,st,'put',data={'settings':{'theme':'dark'}}))['ok'];assert (await obj(a,st))['settings']['theme']=='dark' and ((await obj(b,st))['settings'] or {}).get('theme')!='dark';mark('个人设置保存重读及账户隔离')
  gf='/api/chat/group-files';data='会议备忘'.encode();init=await obj(a,gf+'/upload/init','post',data={'name':'备忘.txt','size':len(data)});up=gf+'/upload/'+init['uploadId'];assert (await a.request.put(base+up+'/0',data=data)).ok
  f=(await obj(a,up+'/complete','post'))['file'];ff=(await obj(b,gf+'?keyword=%E5%A4%87%E5%BF%98'))['files'][0];assert f['id']==ff['id'] and f['canDelete'] and not ff['canDelete'];assert (await (await b.request.get(base+ff['url'])).body())==data;assert (await a.request.delete(base+gf+'/'+str(f['id']))).ok;assert not (await obj(b,gf))['files'];mark('群文件 API 分片上传、搜索、成员下载、上传者删除')
  arc=io.BytesIO()
  with zipfile.ZipFile(arc,'w') as z:z.writestr('notes.txt','sample')
  save=(await obj(a,'/api/save/upload','post',multipart={'game':'pvz','name':'游戏进度','file':{'name':'save.zip','mimeType':'application/zip','buffer':arc.getvalue()}}));assert save['ok'],save
  sid=(await obj(a,'/api/save/list'))['saves'][0]['id'];assert not (await obj(b,'/api/save/shared'))['saves']
  for flag in [True,False]:
   assert (await obj(a,'/api/save/share','post',data={'ids':[sid],'shared':flag}))['changed']==1
   assert bool((await obj(b,'/api/save/shared'))['saves'])==flag
   if flag:
    info=await obj(b,'/api/save/download-url?id='+str(sid));download=await b.request.get(base+info['url']);assert (await download.body())==arc.getvalue()
  assert (await obj(a,'/api/save/delete','post',data={'ids':[sid]}))['removed']==1;mark('云存档 ZIP 上传、列表、公示、已授权下载字节一致、撤回、删除')
  # Normal native/offline-origin message, verified through actual web conversation.
  syncmsg={'client_msg_id':'device-local-1','room':'pm','to_username':'member_one','type':'text','content':'线下行程确认 '+uuid.uuid4().hex[:7]}
  if fixed:
   draft=dict(syncmsg,to_username='已重命名的联系人')
   result=await a.request.post(base+'/api/sync/push',data={'install_id':'test-device','messages':[draft]})
   rd=await result.json();assert result.status==409 and rd['accepted']==0 and rd['pending'][0]['client_msg_id']==draft['client_msg_id']
   mark('离线私聊：本地旧联系人名提示待处理')
  batch={'install_id':'test-device','messages':[syncmsg]};first=await obj(a,'/api/sync/push','post',data=batch);second=await obj(a,'/api/sync/push','post',data=batch);assert first['ok'] and first['accepted']==1 and second['skipped']==1
  await pb.reload();await pb.locator('[data-peer="'+str(uid)+'"]').first.click();await expect(pb.locator('#msgs')).to_contain_text(syncmsg['content'])
  assert all(m.get('content')!=syncmsg['content'] for m in (await obj(cc,'/api/sync/pull?limit=100'))['messages']);mark('离线消息：正确联系人网页私聊可见，重复同步只写一条，第三人拉取不见')
  assert not errors,errors;mark('浏览器脚本异常',count=len(errors),externalBlocked=sorted(set(ext)));await browser.close()
 print('TOTAL',len(evidence),flush=True)
async def main():
 with tempfile.TemporaryDirectory() as t:
  db=P(t)/'service-test.db'
  with socket.socket() as s:s.bind(('127.0.0.1',0));port=s.getsockname()[1]
  addr=f'127.0.0.1:{port}';base='http://'+addr;env={**os.environ,'EYA_DATA_DIR':t,'EYA_DB_PATH':str(db),'EYA_WEB_DIR':str(P(os.environ['WEBROOT']).resolve()),'EYA_ADMIN_USERNAME':'qa_local_admin','EYA_ADMIN_PASSWORD':uuid.uuid4().hex,'EYA_SECRET_KEY':uuid.uuid4().hex,'EYA_INVITE_REQUIRED':'0','EYA_ALLOW_LOCAL_AUTH':'0','HTTP_PROXY':'http://127.0.0.1:1','HTTPS_PROXY':'http://127.0.0.1:1','NO_PROXY':'127.0.0.1,localhost'}
  with subprocess.Popen([str(P(os.environ['GATEWAY']).resolve()),'-addr',addr],env=env,cwd=t,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL) as pr:
   try:
    for _ in range(100):
     try:
      with urlopen(base+'/health',timeout=.25):break
     except OSError:await asyncio.sleep(.1)
    await run(base,db)
   finally:pr.terminate()
if __name__=='__main__':asyncio.run(main())
