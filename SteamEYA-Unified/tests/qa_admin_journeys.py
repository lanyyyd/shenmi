"""Standalone browser journeys for the admin interface. Local disposable DB only.
GATEWAY=/path/to/gateway CHROMIUM=/path/to/chromium python tests/qa_admin_journeys.py
QA_EXPECT_BASELINE=1 is reserved for reproducing the original defects (not acceptance).
"""
import asyncio,base64,os,socket,sqlite3,subprocess,tempfile,time,uuid
from pathlib import Path
from urllib.parse import urlparse,parse_qs
from urllib.request import urlopen
from playwright.async_api import async_playwright,expect
root=Path(os.getenv('QA_SRC',Path(__file__).resolve().parents[1])).resolve()
baseline=os.getenv('QA_EXPECT_BASELINE')=='1'
evid=os.getenv('QA_EVIDENCE'); count=0
def check(s):
 global count
 count+=1;print(f'PASS {count:02}: {s}',flush=True)
async def run(base,user,pw,db):
 async with async_playwright() as w:
  b=await w.chromium.launch(executable_path=os.getenv('CHROMIUM'),args=['--disable-background-networking'])
  c=await b.new_context(viewport={'width':1366,'height':850},reduced_motion='reduce');p=await c.new_page();p.set_default_timeout(6000)
  seen=set();errors=[];p.on('pageerror',lambda e:errors.append(str(e)))
  p.on('response',lambda r:seen.add((r.request.method,urlparse(r.url).path)) if '/api/' in r.url else None)
  async def guard(r):
   if urlparse(r.request.url).netloc==urlparse(base).netloc:await r.continue_()
   else:await r.abort()
  await c.route('**/*',guard)
  async def page(s):await p.goto(base+'/admin.html#/'+s);await expect(p.locator('#adminSidebar [data-page='+s+']')).to_have_class(__import__('re').compile(r'\bon\b'));await p.wait_for_load_state('networkidle')
  async def screenshot(key):
   if evid:await p.screenshot(path=str(Path(evid)/('qa_admin_'+('base_' if baseline else 'fixed_')+key+'.png')))
  async def api(path):return await (await c.request.get(base+path)).json()
  async def act(k):await p.locator('[data-act="'+k+'"]:visible').first.click()
  async def login(pg,name,password):
   await pg.goto(base+'/');await pg.locator('#loginUser').fill(name);await pg.locator('#loginPass').fill(password);await pg.locator('#authBtn').click();await pg.wait_for_function("typeof transportReady==='function' && transportReady()")
  await login(p,user,pw);await page('users');await act('open-create')
  nu='admin_ux_member';mp=uuid.uuid4().hex
  await p.locator('#cUser').fill(nu);await p.locator('#cPass').fill(mp);await act('create-user')
  row=p.locator('#tbody tr').filter(has_text=nu);await expect(row).to_be_visible();await expect(p.locator('#mCreate')).not_to_be_visible()
  async def op(which):await row.locator('[data-act=u-manage]').click();await p.locator('#mUserSheet [data-act=u-'+which+']').click()
  await op('nick');await p.locator('#nNick').fill('合成试用员');await act('save-nick');await expect(row).to_contain_text('合成试用员')
  await op('points');await p.locator('#pDelta').fill('0');await act('save-points');await expect(p.locator('#pMsg')).to_contain_text('非 0')
  await p.locator('#pDelta').fill('23');await act('save-points');await expect(row.locator('[data-label=积分]')).to_have_text('23')
  await op('exp');await p.locator('#eDelta').fill('7');await act('save-exp');await expect(row.locator('[data-label=等级]')).to_contain_text('(7)')
  check('管理员界面创建普通用户、改昵称、拒绝零积分调整、实际发放23积分和7经验')
  c2=await b.new_context();await c2.route('**/*',guard);m=await c2.new_page();await login(m,nu,mp)
  await m.goto(base+'/admin.html#/users');await expect(m.locator('.adm-deny')).to_be_visible()
  assert (await c2.request.get(base+'/api/admin/users')).status==403
  check('单独浏览器会话普通用户不能打开后台，用户管理 API 拒绝')
  await op('ban');await act('cancel');assert not '已封禁' in await row.inner_text()
  await op('ban');await act('ok');await expect(row).to_contain_text('已封禁')
  assert (await (await c2.request.get(base+'/api/me')).json())['user'] is None
  await op('ban');await expect(row).not_to_contain_text('已封禁');await login(m,nu,mp)
  check('取消封禁不写入；确认封禁令另一账号会话失效；解封后重新登录')
  await p.locator('#ivCode').fill('SMALLCAP');await p.locator('#ivMax').fill('3');await act('create-invite')
  iv=p.locator('#ivList .list-row').filter(has_text='SMALLCAP');await expect(iv).to_contain_text(' / 3')
  field=iv.locator('input');await field.fill('-2');await field.press('Tab')
  await p.wait_for_function("document.getElementById('ivMsg').textContent.includes('整数')||document.getElementById('ivList').textContent.includes('不限')")
  cap=(await api('/api/admin/invite-codes'))['codes'][0]['maxUses']
  assert cap==(0 if baseline else 3),cap
  await screenshot('invite');check(('复现：-2 被永久写成不限' if baseline else '非法 -2 不写入、原限次3保留'))
  if not baseline:
   for val in ('', '1.5','100001'):
    await field.fill(val);await field.press('Tab');await expect(field).to_have_value('3')
   for val in (-2,1.5,100001,None,''):
    resp=await c.request.post(base+'/api/admin/invite-codes/update',data={'id':int(await field.get_attribute('data-id')),'active':True,'maxUses':val});assert resp.status==400,(val,resp.status)
   await field.fill('0');await field.press('Tab');await expect(iv).to_contain_text('不限');check('空/小数/超限界面拦截；服务端拒绝5种无效，主动填0仍支持不限')
  await iv.locator('[data-act=toggle-invite]').click();await expect(iv).to_contain_text('已停用')
  await iv.locator('[data-act=del-invite]').click();await act('cancel');await expect(iv).to_be_visible()
  await iv.locator('[data-act=del-invite]').click();await act('ok');await expect(iv).to_have_count(0);check('邀请码新增、限次、停用、取消删除、确认删除')
  await page('points');await p.locator('#itemAddBtn').click();await p.locator('#itemName').fill('回归商品');await p.locator('#itemPrice').fill('5');await p.locator('#itemStock').fill('3');await p.locator('#itemSaveBtn').click()
  item=p.locator('#itemBody tr').filter(has_text='回归商品');await expect(item).to_be_visible();iid=int(await item.locator('[data-act=edit-item]').get_attribute('data-id'))
  resp=await c2.request.post(base+'/api/points/redeem',data={'itemId':iid});assert resp.ok,await resp.text()
  await p.locator('#ordersReloadBtn').click();ordrow=p.locator('#oBody tr').filter(has_text='回归商品');await ordrow.locator('[data-act=fulfill]').click();await p.locator('#fText').fill('本地兑现回执');await p.locator('#fSaveBtn').click();await expect(ordrow).to_contain_text('本地兑现回执')
  await item.locator('[data-act=del-item]').click();await act('ok');await expect(item).to_contain_text('已下架');await item.locator('[data-act=edit-item]').click()
  if baseline:
   assert not await p.locator('#mItem input[type=checkbox],#mItem select').count();await p.locator('#itemSaveBtn').click();await expect(item).to_contain_text('已下架');await screenshot('shelf')
  else:
   await p.locator('#itemActive').check();await p.locator('#itemSaveBtn').click();await expect(item).not_to_contain_text('已下架');assert iid==int(await item.locator('[data-act=edit-item]').get_attribute('data-id'));assert any(x['id']==iid for x in (await api('/api/admin/point-items'))['items'] if x['active'])
  check('积分商品上架→双账号实际兑换→后台兑现→下架；'+('复现：编辑保存也无法重新上架' if baseline else '可用原ID重新上架'))
  await page('gacha');pools=[]
  for idx in ('A','B'):
   await p.locator('#poolAddBtn').click();await p.locator('#poolName').fill('回归池'+idx);await p.locator('#poolC1').fill('1');await p.locator('#poolC10').fill('10');await p.locator('#poolSaveBtn').click()
   pool=p.locator('#poolBody tr').filter(has_text='回归池'+idx);await expect(pool).to_be_visible()
   pid=await pool.locator('[data-act=edit-pool]').get_attribute('data-id');pools.append(pid);await p.locator('#pPool').select_option(pid);await p.wait_for_load_state('networkidle')
   await p.locator('#prizeAddBtn').click();await p.locator('#prKind').select_option('physical');await p.locator('#prName').fill('回归奖'+idx);await p.locator('#prStock').fill('5');await p.locator('#prizeSaveBtn').click();await expect(p.locator('#prizeBody')).to_contain_text('回归奖'+idx)
  async def late(r):
   data=await r.fetch()
   if parse_qs(urlparse(r.request.url).query).get('poolId')==[pools[0]]:await asyncio.sleep(.65)
   await r.fulfill(response=data)
  await p.route('**/api/admin/gacha-prizes?*',late);await p.locator('#pPool').select_option(pools[0]);await p.locator('#pPool').select_option(pools[1]);await expect(p.locator('#prizeBody')).to_contain_text('回归奖B');await p.wait_for_timeout(850)
  await expect(p.locator('#prizeBody')).to_contain_text('回归奖'+('A' if baseline else 'B'));await expect(p.locator('#pPool')).to_have_value(pools[1]);await p.locator('#prizeBody').scroll_into_view_if_needed();await screenshot('gacha');await p.unroute('**/api/admin/gacha-prizes?*')
  check('实际建两卡池与实物奖；延迟 A→B 快切，'+('复现：选中B却展示A的可编辑奖品' if baseline else 'B只展示B奖品，不被迟到的A覆盖'))
  await p.locator('#prizeRefreshBtn').click();z=p.locator('#prizeBody tr').filter(has_text='回归奖B');await z.locator('[data-act=del-prize]').click();await act('ok');await expect(z).to_contain_text('已下架');await z.locator('[data-act=edit-prize]').click()
  if baseline:
   assert not await p.locator('#mPrize input[type=checkbox]').count();await p.locator('#prizeSaveBtn').click();await expect(z).to_contain_text('已下架')
  else:
   await p.locator('#prActive').check();await p.locator('#prizeSaveBtn').click();await expect(z).not_to_contain_text('已下架')
  check('奖品下架后'+('原版编辑器也不能重新上架' if baseline else '编辑器原ID恢复上架'))
  await page('qa');await p.locator('#qaTabs [data-pane=courses]').click();await p.locator('#c-id').fill('admin_qa');await p.locator('#c-name').fill('合成课程');await p.locator('#saveCourseBtn').click();await expect(p.locator('#course-list')).to_contain_text('合成课程')
  await p.locator('[data-act=edit-course][data-id=admin_qa]').click();await expect(p.locator('#c-name')).to_be_focused();await p.locator('#c-name').fill('课程已更名');await p.locator('#saveCourseBtn').click();await expect(p.locator('#course-list')).to_contain_text('课程已更名')
  await p.locator('#newCourseBtn').click();await p.locator('#c-id').fill('empty_course');await p.locator('#c-name').fill('待删空课');await p.locator('#saveCourseBtn').click();rm=p.locator('[data-act=del-course][data-id=empty_course]');await rm.click();await act('ok');await expect(rm).to_have_count(0);check('真实课程新建、编辑聚焦、改名持久化、删除无题课程')
  # Only the question content is seeded, to avoid running external AI or filling the user's real bank.
  with sqlite3.connect(db) as con:
   for st in ['pending','verified']:
    name='本地题目 '+st
    qid=con.execute('INSERT INTO qa_questions_v2(course_id,stem,stem_norm,fingerprint,status,created_at,updated_at) VALUES(?,?,?,?,?,?,?)',('admin_qa',name,name,st,st,1,1)).lastrowid
    for k in ('A','B'):con.execute('INSERT INTO qa_options_v2(question_id,option_id,label,text,norm,sort) VALUES(?,?,?,?,?,?)',(qid,k,k,'选项'+k,k,ord(k)))
    rid=con.execute("INSERT INTO qa_answer_revisions(question_id,answer_option_ids,answer_texts,created_at) VALUES(?,?,?,1)",(qid,'["A"]','["选项A"]')).lastrowid;con.execute('UPDATE qa_questions_v2 SET current_revision_id=? WHERE id=?',(rid,qid))
  await p.locator('#qaTabs [data-pane=review]').click()
  async def qlate(r):
   resp=await r.fetch()
   if parse_qs(urlparse(r.request.url).query).get('status')==['pending']:await asyncio.sleep(.68)
   await r.fulfill(response=resp)
  await p.route('**/api/v2/qa/admin/questions?*',qlate);await p.locator('#q-status').select_option('pending');await p.locator('#q-status').select_option('verified');await expect(p.locator('#q-list')).to_contain_text('本地题目 verified');await p.wait_for_timeout(850)
  await expect(p.locator('#q-list')).to_contain_text('本地题目 '+('pending' if baseline else 'verified'));await p.locator('#q-list').scroll_into_view_if_needed();await screenshot('review');await p.unroute('**/api/v2/qa/admin/questions?*');check('题库延迟待核验→已核验筛选；'+('复现：条件与待审核题错位' if baseline else '只保留已核验结果'))
  await p.route('**/api/v2/qa/admin/questions?*',lambda r:r.fulfill(status=503,json={'detail':'测试断开'}))
  await p.locator('#q-status').select_option('conflict');await p.wait_for_timeout(300)
  if baseline:await expect(p.locator('#q-list')).to_contain_text('本地题目 pending')
  else:await expect(p.locator('#q-list')).to_contain_text('加载失败');await expect(p.locator('#q-list [data-act=review]')).to_have_count(0)
  await p.unroute('**/api/v2/qa/admin/questions?*')
  if not baseline:
   await p.locator('#q-list [data-act=retry-review]').click();await expect(p.locator('#q-list')).to_contain_text('这个条件下还没有题目')
  await p.locator('#q-status').select_option('pending');qr=p.locator('#q-list tr').filter(has_text='本地题目 pending');await expect(qr).to_be_visible();await qr.locator('input[value=A]').uncheck();await qr.locator('input[value=B]').check();await qr.locator('[data-status=verified]').click();await expect(qr).to_have_count(0)
  await p.locator('#q-status').select_option('verified');qr=p.locator('#q-list tr').filter(has_text='本地题目 pending');await expect(qr.locator('input[value=B]')).to_be_checked();await qr.locator('[data-status=rejected]').click();await expect(qr).to_have_count(0);check('题库503状态、重试；两道合成题中勾选通过、验证答案B、剔除')
  await page('tips');await p.locator('#tpNewContent').fill('后台回归 Tips');await p.locator('#tpAddBtn').click();await expect(p.locator('#tpTbody')).to_contain_text('后台回归 Tips');check('Tips 界面新增实际入库')
  await page('wallpapers');await p.locator('#wFile').set_input_files({'name':'synthetic.png','mimeType':'image/png','buffer':base64.b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+ckwAAAABJRU5ErkJggg==')})
  await p.locator('#wUploadBtn').click();await expect(p.locator('#wGrid img')).to_have_count(1);await p.locator('#wGrid [data-act=del]').click();await act('ok');await expect(p.locator('#wGrid img')).to_have_count(0);check('壁纸本地PNG上传、显示、删除')
  await page('update');await p.locator('#platSeg [data-p=android]').click();await p.locator('#upVersion').fill('0.0.1-qa');await p.locator('#upFile').set_input_files({'name':'local.txt','mimeType':'text/plain','buffer':b'local fixture'});await p.locator('#upBtn').click();await expect(p.locator('#upStatus')).to_contain_text('.apk');check('更新管理按平台验证文件类型；未接触外部仓库/生产包')
  # No package is ever executed: deliberately inert bytes, disposable gateway only.
  public='/api/update/public/latest?platform='
  member='/api/update/latest?platform='
  async def member_latest(platform):
   return await (await c2.request.get(base+member+platform)).json()
  pubs=[]
  p.on('request',lambda r: pubs.append(urlparse(r.url).path) if r.method=='POST' and '/api/admin/releases' in r.url else None)
  if not baseline:
   await expect(p.locator('#upBtn')).to_have_text('上传并发布');await expect(p.locator('#upHint')).to_contain_text('上传成功即设为当前下发版本')
  payload=b'LOCAL TEST FIXTURE - NOT AN INSTALLER'
  for ver in ('0.0.1-qa','0.0.2-qa'):
   await p.locator('#upVersion').fill(ver);await p.locator('#upFile').set_input_files({'name':'synthetic.apk','mimeType':'application/octet-stream','buffer':payload})
   await p.locator('#upBtn').click();rr=p.locator('#releaseBody tr').filter(has_text=ver);await expect(rr).to_contain_text('当前版本')
   # No extra activation click: both ordinary and authenticated clients immediately see this version.
   curr=await api(public+'android');priv=await member_latest('android')
   assert curr['version']==priv['version']==ver and priv['active'],(curr,priv)
   assert await rr.locator('[data-act=activate]').count()==0
   downloaded=await c2.request.get(base+curr['url']);assert downloaded.ok and await downloaded.body()==payload
   if not baseline:await expect(p.locator('#upStatus')).to_contain_text('上传并发布成功')
  assert pubs==['/api/admin/releases']*2,pubs
  assert not (await api(public+'windows'))['available']
  await expect(p.locator('#releaseBody tr').filter(has_text='0.0.1-qa')).to_contain_text('历史版本')
  await p.locator('#releaseBody').scroll_into_view_if_needed();await screenshot('release')
  await rr.locator('[data-act=notes]').click();await p.locator('#notesText').fill('合成公告');await p.locator('#notesSave').click();await expect(rr).to_contain_text('合成公告')
  check(('原版已实证：只上传即发布，属用户有意设计' if baseline else '连续两次上传即发布，零激活动作；会员及公开 latest 立即更新、真实下载字节一致、旧版转历史、公告保存'))
  if not baseline:
   # Replace only Android standard; Windows remains independent. Ordinary browser input rejects a mismatched file.
   await p.locator('#platSeg [data-p=windows]').click();await p.locator('#upVersion').fill('0.1.0-qa');await p.locator('#upFile').set_input_files({'name':'synthetic.exe','mimeType':'application/octet-stream','buffer':payload+b'-win'})
   await p.locator('#upBtn').click();await expect(p.locator('#releaseBody tr').filter(has_text='0.1.0-qa')).to_contain_text('当前版本')
   assert (await api(public+'windows'))['version']=='0.1.0-qa' and (await api(public+'android'))['version']=='0.0.2-qa'
   await p.locator('#platSeg [data-p=android]').click();await expect(p.locator('#releaseBody')).to_contain_text('0.0.2-qa')
   rels=db.parent/'uploads'/'releases';before=set(x.name for x in rels.iterdir())
   async def upload_bad(version,filename,buff):
    await p.locator('#upVersion').fill(version);await p.locator('#upFile').set_input_files({'name':filename,'mimeType':'application/octet-stream','buffer':buff});await p.locator('#upBtn').click();await expect(p.locator('#upStatus')).to_contain_text('上传失败')
    await expect(p.locator('#upVersion')).to_have_value(version)
    assert (await api(public+'android'))['version']=='0.0.2-qa'
    assert (await member_latest('windows'))['version']=='0.1.0-qa'
    assert before==set(x.name for x in rels.iterdir())
   await upload_bad('0.0.3-empty','empty.apk',b'')
   with sqlite3.connect(db) as con:con.execute("CREATE TRIGGER reject_upload_test BEFORE INSERT ON app_releases WHEN NEW.version='0.0.3-fail' BEGIN SELECT RAISE(ABORT,'synthetic storage fault'); END")
   await upload_bad('0.0.3-fail','fault.apk',payload)
   with sqlite3.connect(db) as con:
    con.execute("DROP TRIGGER reject_upload_test")
    assert con.execute("SELECT version FROM app_releases WHERE platform='android' AND active=1").fetchall()==[('0.0.2-qa',)]
   check('电脑端单独上传即发布，手机端不串；空文件、真实数据库 INSERT 失败均不替换当前版、不残留新文件，保留表单')
  await page('level');await p.locator('#initPreviewBtn').click();await expect(p.locator('#initList')).not_to_be_empty();await p.locator('#uFilter').fill(nu);lr=p.locator('#uBody tr').filter(has_text=nu);await lr.locator('[data-act=edit-exp]').click();await p.locator('#eDelta').fill('2');await p.locator('#eSaveBtn').click();await expect(lr).to_contain_text('9');check('等级后台筛选、初始化只读预览、修改经验并读取结果')
  await page('steam');await p.locator('#stTopAdd').click();await p.locator('#stAName').fill('local-fixture-account');await p.locator('#stAToken').fill('LOCAL_PLACEHOLDER_NOT_A_CREDENTIAL');await p.locator('#stASave').click();sr=p.locator('#stTbody tr').filter(has_text='local-fixture-account');await expect(sr).to_be_visible()
  await sr.locator('[data-act=edit]').click();await p.locator('#stEName').fill('local-qa-new-name');await p.locator('#stESave').click();sr=p.locator('#stTbody tr').filter(has_text='local-qa-new-name');await expect(sr).to_be_visible();await sr.locator('[data-act=del]').click();await act('ok');await expect(sr).to_have_count(0);check('Steam账号本地合成占位记录新增、改名、删除，未登录Steam')
  await page('cloud');await p.locator('#dcEnabled').uncheck();await p.locator('#dcAt').fill('07:12');await p.locator('#saveScheduleBtn').click();await p.reload();await expect(p.locator('#dcAt')).to_have_value('07:12');check('云管理定时检测保持关闭且保存时间、刷新核验，无外部检测')
  import io,zipfile
  zz=io.BytesIO()
  with zipfile.ZipFile(zz,'w') as zf:zf.writestr('state.txt','synthetic only')
  response=await c2.request.post(base+'/api/save/upload',multipart={'game':'minecraft','name':'回归合成存档','file':{'name':'state.zip','mimeType':'application/zip','buffer':zz.getvalue()}})
  assert (await response.json())['ok'],await response.text()
  await page('saves');await p.locator('#fQ').fill('回归合成存档');await p.locator('#queryBtn').click();save=p.locator('#tbody tr').filter(has_text='回归合成存档');await save.locator('[data-act=del]').click();await act('cancel');await expect(save).to_be_visible();await save.locator('[data-act=del]').click();await act('ok');await expect(save).to_have_count(0);check('会员真实ZIP上传、后台按名查找、取消删除保留、确认删除')
  await page('ai');await p.locator('#quizTestText').fill('哪项属于本地测试？ A. 合成 B. 外部');await p.locator('#quizTestBtn').click();await expect(p.locator('#quizTestResult')).to_contain_text('解析题目');check('后台搜题测试匹配入口无需外部模型可返回解析和本地匹配状态')
  for width in [320,390]:
   await p.set_viewport_size({'width':width,'height':800});await page('users');await row.locator('[data-act=u-manage]').click();await expect(p.locator('#mUserSheet')).to_be_visible();await p.locator('#mUserSheet [data-close]').first.click()
  check('320px、390px 实际打开用户详情并关闭，桌面宽1366px完成上述流程')
  assert not errors,errors
  print(f'RESULT: {count} journey groups; {len(seen)} unique method/path; Chromium {b.version}; no uncaught JS errors; no external services',flush=True)
  await b.close()
async def main():
 exe=Path(os.environ['GATEWAY']).resolve();user='qa_admin';pw=uuid.uuid4().hex
 with tempfile.TemporaryDirectory(prefix='admin-local-') as data:
  db=Path(data)/'admin.db'
  with socket.socket() as sk:sk.bind(('127.0.0.1',0));port=sk.getsockname()[1]
  addr=f'127.0.0.1:{port}';base='http://'+addr
  env=dict(os.environ,EYA_DATA_DIR=data,EYA_DB_PATH=str(db),EYA_WEB_DIR=str(root/'web'),EYA_SECRET_KEY=uuid.uuid4().hex,EYA_ADMIN_USERNAME=user,EYA_ADMIN_PASSWORD=pw,EYA_INVITE_REQUIRED='0',EYA_ALLOW_LOCAL_AUTH='0',HTTP_PROXY='http://127.0.0.1:1',HTTPS_PROXY='http://127.0.0.1:1',NO_PROXY='127.0.0.1,localhost')
  with subprocess.Popen([str(exe),'-addr',addr],cwd=root,env=env,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL) as srv:
   try:
    for _ in range(100):
     try:
      if urlopen(base+'/health',timeout=.25).status==200:break
     except OSError: await asyncio.sleep(.08)
    await run(base,user,pw,db)
   finally:srv.terminate()
async def mixed(base,user,pw,db):
 async with async_playwright() as w:
  b=await w.chromium.launch(executable_path=os.getenv('CHROMIUM'),args=['--disable-background-networking'])
  c=await b.new_context();p=await c.new_page();p.set_default_timeout(6000);posts=[]
  async def guard(r):
   if urlparse(r.request.url).netloc!=urlparse(base).netloc:return await r.abort()
   if r.request.method=='POST' and '/api/admin/releases' in r.request.url:posts.append(urlparse(r.request.url).path)
   await r.continue_()
  await c.route('**/*',guard);await p.goto(base+'/');await p.locator('#loginUser').fill(user);await p.locator('#loginPass').fill(pw);await p.locator('#authBtn').click();await p.wait_for_function("typeof transportReady==='function' && transportReady()")
  await p.goto(base+'/admin.html#/update');await p.locator('#platSeg [data-p=android]').click();await p.locator('#upVersion').fill('old-gateway-direct-publish');await p.locator('#upFile').set_input_files({'name':'synthetic.apk','mimeType':'application/octet-stream','buffer':b'NOT AN INSTALLER'});await p.locator('#upBtn').click();await expect(p.locator('#upStatus')).to_contain_text('上传并发布成功')
  assert posts==['/api/admin/releases'],posts
  assert (await (await c.request.get(base+'/api/update/public/latest?platform=android')).json())['version']=='old-gateway-direct-publish'
  print('PASS 新网页配真实旧 Go 程序：正常上传沿用旧发布接口，无二次激活；客户端 latest 即新版本（旧 Go 不具备本版事务/完整校验，请成套部署）。')
  await b.close()
if __name__=='__main__':
 if os.getenv('QA_EXPECT_OLD_GATEWAY')=='1':run=mixed
 asyncio.run(main())
