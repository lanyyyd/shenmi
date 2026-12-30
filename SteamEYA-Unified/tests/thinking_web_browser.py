"""Web public-summary regression in actual Chromium. No production service or model calls.
CHROMIUM=/path/to/chrome-headless-shell python tests/thinking_web_browser.py
Real gateway/multiuser coverage is in the cross-platform integration suite.
"""
import asyncio, json, os, shutil
from pathlib import Path
from urllib.parse import parse_qs, urlsplit
from playwright.async_api import async_playwright, expect

WEB=Path(__file__).resolve().parents[1]/'web'
ORIGIN='https://think.test'
USERS=[dict(id=11,username='Alice',nickname='Alice',devices=[],isAdmin=True),
       dict(id=20,username='fire',nickname='小火人',devices=[],isAi=True)]
PM='pm:11:20'
TEST_TEXT='公开摘要：分两步验证 <b>这是纯文本</b>。'
NUMS=('active_gap_sec active_daily_limit max_context max_tokens temperature cooldown_sec group_daily_limit '
      'compress_threshold compress_keep_tokens compress_summary_max_tokens model_context_window model_max_output '
      'quiz_threshold quiz_stem_min quiz_ambiguity_gap quiz_ocr_confidence_min quiz_answer_max_tokens').split()
async def main():
 async with async_playwright() as pw:
  b=await pw.chromium.launch(executable_path=os.getenv('CHROMIUM') or shutil.which('chromium'),args=['--no-sandbox'])
  ctx=await b.new_context(viewport={'width':1280,'height':900},reduced_motion='reduce')
  cfg={k:1 for k in NUMS}; cfg.update(model='alpha',models=[{'id':'alpha'},{'id':'beta'}],enabled_models=['beta'],
      enabled=True,thinking_display_enabled=True,thinking_group_enabled=True,thinking_model_modes={})
  history={'group':[],PM:[]}; saved=[]; errors=[]; unexpected=[]
  async def route(r):
   u=urlsplit(r.request.url)
   if u.hostname!='think.test':unexpected.append(u.hostname);return await r.abort()
   p=u.path
   if not p.startswith('/api/'):
    f=(WEB/('index.html' if p=='/' else p.lstrip('/'))).resolve()
    if not f.is_file() or WEB.resolve() not in f.parents:return await r.fulfill(status=404,body='')
    return await r.fulfill(path=f)
   q=parse_qs(u.query); result={'ok':True}
   if p=='/api/me':result.update(user=USERS[0])
   elif p=='/api/users':result.update(users=USERS)
   elif p=='/api/contacts':result.update(notes={},pinned=[],aiId=20)
   elif p=='/api/unread':result.update(unread={},mentionGroup=False)
   elif p=='/api/chat/conversations':result.update(messages=[],recallCursor=0)
   elif p=='/api/ai/private/settings':result.update(models=[{'id':'alpha'}],effectiveModel='alpha',efforts=[])
   elif p=='/api/history':
    room=q.get('room',['group'])[0];result.update(messages=history.get(room,[]),hasMore=False,hasNewer=False,nextAfterId=100)
    if 'around' in q:result['anchorId']=int(q['around'][0])
   elif p=='/api/search':
    room=q.get('room',['group'])[0];keyword=q.get('q',[''])[0]
    result.update(messages=[v for v in history.get(room,[]) if keyword in v['content']],hasMore=False,snapshot=100)
   elif p=='/api/admin/ai-config':
    if r.request.method=='POST':saved.append(r.request.post_data_json);cfg.update(saved[-1])
    result.update(config=cfg)
   return await r.fulfill(json=result)
  await ctx.route('**/*',route)
  await ctx.add_init_script("""{window.WebSocket=class{static OPEN=1;constructor(){window.sock=this;this.readyState=1;setTimeout(()=>{this.onopen?.({});this.event({type:'ready',userId:11,username:'Alice'});},50)} send(){} close(){this.onclose?.({code:1000})} event(x){this.onmessage?.({data:JSON.stringify(x)})}};localStorage.setItem('chat_notify_pref',JSON.stringify({on:false,mode:'summary'}))}""")
  p=await ctx.new_page();p.set_default_timeout(5000);p.on('pageerror',lambda e:errors.append(str(e)))
  async def go(room):
   await p.evaluate("room=>room==='group'?openRoom('group'):openRoom('pm',20,'小火人')",room)
   await p.wait_for_function('()=>!historyLoading')
  def start(id,room):return dict(type='ai_stream',phase='start',streamId=id,fromId=20,toId=None if room=='group' else 11,room=room,seq=1,createdAt=1000)
  def frame(id,phase,seq,**kw):return dict(type='ai_stream',phase=phase,seq=seq,streamId=id,**kw)
  async def emit(*items):await p.evaluate('xs=>xs.forEach(x=>sock.event(x))',list(items))
  def card(id):return p.locator(f'.streaming[data-stream-id="{id}"] .ai-thinking-card')
  await p.goto(ORIGIN);await p.wait_for_function('()=>wsReady && !historyLoading')
  async def collapsed(c):await expect(c.locator('button')).to_have_attribute('aria-expanded','false')
  async def expanded(c):await expect(c.locator('button')).to_have_attribute('aria-expanded','true')
  await go(PM);await emit(start('p',PM),frame('p','thinking',2,text=TEST_TEXT));c=card('p')
  await expanded(c);await expect(c.locator('.ai-thinking-panel')).to_be_visible();await expect(c.locator('.ai-thinking-text')).to_have_text(TEST_TEXT)
  assert not await c.locator('b').count()
  await emit(frame('p','thinking',2,text='重复'),dict(start('p',PM),phase='snapshot',seq=1,text='过时'))
  await c.locator('button').click();await collapsed(c);await c.locator('button').click();await expanded(c)
  await emit(frame('p','thinking_end',3,durationMs=12500),frame('p','delta',4,text='统一答案'))
  await expect(c).to_contain_text('12 秒');await expanded(c);await expect(p.locator('.ai-stream-answer')).to_have_text('统一答案')
  final=dict(type='chat',msgType='text',id=101,fromId=20,fromName='小火人',toId=11,room=PM,createdAt=2000,streamId='p',content='统一答案',
             thinking={'text':TEST_TEXT,'durationMs':12500,'status':'completed','truncated':False})
  history[PM]=[final];await emit(final,dict(start('p',PM),phase='snapshot',seq=4,text='过时'))
  fc=p.locator('[data-id="101"] .ai-thinking-card');await expanded(fc)
  assert await p.locator('.streaming').count()==0
  await p.reload();await p.wait_for_function('()=>wsReady && !historyLoading');await go(PM);await collapsed(fc)
  await fc.locator('button').click();await expect(fc.locator('.ai-thinking-text')).to_have_text(TEST_TEXT)
  print('PASS private streaming, literal text, repeated/out-of-order frames, pinned open across final, reload history',flush=True)
  await go('group');await emit(start('g','group'),frame('g','thinking',2,text='公开查证摘要'))
  gc=card('g');await collapsed(gc);await gc.locator('button').focus();await p.keyboard.press('Space');await expanded(gc)
  await go(PM);assert not await gc.count()
  await emit(start('s',PM),frame('s','thinking',2,text='摘要起点'),frame('g','thinking',3,text='追加'))
  await expanded(card('s'));await emit(frame('s','thinking_end',3,durationMs=3100));await collapsed(card('s'))
  await emit(frame('s','discard',4,text='存储失败'));await expect(card('s')).to_have_count(0)
  await go('group');await expanded(gc);await expect(gc.locator('.ai-thinking-text')).to_have_text('公开查证摘要追加')
  await emit(dict(start('g','group'),seq=6,phase='snapshot',text='',thinking={'text':'换成快照','durationMs':3900,'status':'streaming'}),frame('g','thinking',5,text='过期片段'))
  await expect(gc.locator('.ai-thinking-text')).to_have_text('换成快照')
  await emit(frame('g','delta',7,text='群回复正文'));await expanded(gc)
  for width in [320,390,1280]:
   await p.set_viewport_size({'width':width,'height':800})
   await expect(gc).to_be_visible()
   assert await gc.evaluate('(e)=>{const r=e.getBoundingClientRect();return r.left>=0 && r.right<=innerWidth}')
  await emit(start('plain','group'),frame('plain','delta',2,text='无摘要回复'))
  await expect(p.locator('[data-stream-id="plain"] .ai-stream-answer')).to_have_text('无摘要回复')
  assert await card('plain').count()==0
  await emit(start('wrong','pm:80:81'),frame('wrong','thinking',2,text='其他房间'));assert await p.evaluate("!aiStreams.has('wrong')")
  await emit(dict(start('bad',PM),toId=99),frame('bad','thinking',2,text='错误收件人'));assert await p.evaluate("!aiStreams.has('bad')")
  print('PASS group collapsed, keyboard toggle, room isolation, default auto-collapse, discard, snapshot replacement, old model, responsive widths',flush=True)
  # Search only by answer, locate the full historical bubble, then recall the message.
  await go(PM);await p.get_by_title('搜索聊天记录').first.click()
  await p.locator('#searchKw').fill('统一答案');await p.locator('#searchResults .sr-item').first.click()
  await expect(fc).to_be_visible();await expect(p.locator('#searchModal')).to_be_hidden()
  await emit({'type':'recall','id':101,'room':PM});await expect(fc).to_have_count(0)
  print('PASS historical search jump and recalled summary removal',flush=True)
  await go('group');before=await p.evaluate("unreadRevision")
  await emit(start('r','group'),frame('r','thinking',2,text='进度 A',durationMs=4700))
  rc=card('r');await collapsed(rc);await rc.locator('button').click();await expect(rc).to_contain_text('4 秒')
  await p.evaluate('markAiStreamsDisconnected()');await expect(rc).to_contain_text('连接中断')
  await emit(dict(start('r','group'),seq=2,phase='snapshot',text='',thinking={'text':'进度 A','status':'streaming','durationMs':5100}),
             frame('r','thinking',3,text=' 与 B',durationMs=5400))
  await expect(rc.locator('.ai-thinking-text')).to_have_text('进度 A 与 B')
  await expect(rc).to_contain_text('5 秒')
  await emit(frame('r','thinking',4,text='长' * 8192,truncated=True),frame('r','thinking_end',5,durationMs=6930,status='interrupted',truncated=True))
  await expect(rc).to_contain_text('思考已中断');await expect(rc.locator('.ai-thinking-note')).to_be_visible()
  assert await rc.locator('.ai-thinking-panel').evaluate('(e)=>e.clientHeight<260 && e.scrollHeight>e.clientHeight')
  assert await p.evaluate('unreadRevision')==before
  history['group']=[dict(type='text',id=1000+i,fromId=11,room='group',fromName='Alice',content=f'历史文字 {i}',createdAt=3000+i) for i in range(70)]
  await go('group');await p.wait_for_timeout(350)
  await p.locator('#msgs').evaluate('(e)=>e.scrollTop=450');await p.wait_for_function('()=>!autoStick')
  pos=await p.locator('#msgs').evaluate('(e)=>e.scrollTop')
  await emit(frame('plain','delta',3,text='继续正文'));await p.wait_for_timeout(240)
  assert abs(await p.locator('#msgs').evaluate('(e)=>e.scrollTop')-pos)<3
  print('PASS disconnected equal-sequence snapshot, elapsed time, truncation, no unread increment and reading position',flush=True)
  await p.goto(ORIGIN+'/admin.html#/ai');section=p.locator('#thinkingSection')
  await expect(section).to_be_visible()
  await expect(section.locator('[data-thinking-model="alpha"]')).to_have_value('public_summary')
  await section.locator('[data-thinking-model="beta"]').select_option('openrouter_summary')
  await section.locator('#thinking_group_enabled').click();await section.locator('#thinking_display_enabled').click()
  await expect(section.locator('[data-thinking-model="alpha"]')).to_be_disabled()
  await section.locator('#thinking_display_enabled').click();await p.locator('#saveBtn').click();await expect(p.locator('#msg')).to_contain_text('已保存')
  assert saved[-1]['thinking_model_modes']=={'beta':'openrouter_summary'} and not saved[-1]['thinking_group_enabled'] and saved[-1]['thinking_display_enabled']
  await p.reload();await expect(section.locator('[data-thinking-model="beta"]')).to_have_value('openrouter_summary')
  del cfg['thinking_display_enabled'];await p.reload();await p.locator('#model').wait_for();await expect(section).to_be_hidden()
  print('PASS admin model modes, switches, save/reload, old gateway hides unsupported controls',flush=True)
  assert not errors,errors;assert not unexpected,unexpected;await b.close()
if __name__=='__main__':asyncio.run(main())
