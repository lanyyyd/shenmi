// Synthetic browser regression for the ordinary web chat.
// All HTTP calls are intercepted; the WebSocket is an in-memory fixture.
// Run: CHAT_CHROMIUM=/path/to/chrome-headless-shell node tests/web-chat-regression.cjs
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { chromium } = require('playwright');
const root = path.resolve(__dirname, '..', 'web');
const delay = ms => new Promise(r => setTimeout(r, ms));
const current = new Date('2026-12-27T12:00:00Z').getTime();
const USERS = [
  {id:11, username:'fixture-self', nickname:'测试本人', devices:[], level:0},
  {id:12, username:'fixture-a', nickname:'测试甲', devices:[], level:0},
  {id:13, username:'fixture-b', nickname:'测试乙', devices:[], level:0},
  {id:99, username:'fixture-ai', nickname:'合成助手', devices:[], level:0, isAi:true}
];
const SELF = USERS[0], A='pm:11:12', B='pm:11:13', AI='pm:11:99';
const row = (id, room, text, createdAt=current+id, type='text', fromId=12, fileName='') => ({
  id,room,content:text,createdAt,type,msgType:type,fromId,
  fromName:(USERS.find(u=>u.id===fromId)||USERS[1]).nickname,fromAvatar:'',
  toId:room==='group'?null:(fromId===11?Number(room.split(':').pop()):11),
  fileName,filePath:fileName?'/uploads/test/'+fileName:'',fileSize:fileName?3:0
});
const group = Array.from({length:65},(_,i)=>row(i+1,'group','会话记录'+(i+1)));
const MEDIA=[
  row(901,'group','',current+901,'image',12,'fixture.png'),
  row(902,'group','',current+902,'video',13,'fixture.mp4')
];
const MANY=Array.from({length:52},(_,i)=>row(1000+i,'group','分页关键字 '+i,current+1000+i));
const SEARCH=group.concat(MEDIA,MANY,[row(801,'group','慢请求结果'),row(802,'group','快请求结果')]);
const sortAsc=(a,b)=>a.createdAt-b.createdAt||a.id-b.id;
const entries = new Map([
  ['group',group], [A,[row(2001,A,'仅测试甲消息')]], [B,[row(2002,B,'仅测试乙消息')]], [AI,[]]
]);
const events = { search:[], history:[], reads:[], uploads:0, external:[], errors:[] };
let slowRoom=false, slowUpload=false, searchDelay=true, aiSetting={effectiveModel:'fixture-base',defaultModel:'fixture-base',effectiveEffort:'low',models:[{id:'fixture-base'},{id:'fixture-next'}],efforts:[{value:'low',label:'低'},{value:'high',label:'高'}],globalPrompt:'初始提示词',context:{tokens:50,limit:1000,msgCount:2},quizEnabled:false,quizMode:false};
let unread={};
function searchMock(q) {
  const room=q.get('room'), term=q.get('q')||'', type=q.get('type'), from=Number(q.get('frm')||0), to=Number(q.get('to')||0), sender=Number(q.get('sender_id')||0);
  let list=SEARCH.filter(m=>(!room||m.room===room)&&(!from||m.createdAt>=from)&&(!to||m.createdAt<=to)&&(!sender||m.fromId===sender));
  if(type==='media')list=list.filter(m=>['image','video'].includes(m.type));
  else if(type)list=list.filter(m=>m.type===type);
  if(term)list=list.filter(m=>String(m.content).includes(term)||String(m.fileName).includes(term));
  list.sort((a,b)=>sortAsc(b,a));
  const snapshot=q.has('snapshot')?Number(q.get('snapshot')):Math.max(...SEARCH.map(m=>m.id));
  list=list.filter(m=>m.id<=snapshot);
  const offset=Number(q.get('offset')||0), limit=Number(q.get('limit')||50), page=list.slice(offset,offset+limit);
  return {ok:true,messages:page,count:page.length,nextOffset:offset+page.length,hasMore:offset+page.length<list.length,snapshot};
}
function historyMock(q) {
  const room=q.get('room')||'group', limit=Number(q.get('limit')||30);
  let list=(entries.get(room)||[]).slice().sort(sortAsc);
  if(q.has('after_id')){
    list=list.filter(m=>m.id>Number(q.get('after_id'))).sort((a,b)=>a.id-b.id);
    const batch=list.slice(0,limit);
    return {ok:true,messages:batch,hasNewer:list.length>batch.length,nextAfterId:batch.at(-1)?.id||Number(q.get('after_id'))};
  }
  if(q.has('around')){
    const id=Number(q.get('around'));
    const target=id===-1?list[0]:(list.find(m=>m.id===id)||SEARCH.find(m=>m.id===id&&m.room===room));
    if(!target)return {ok:false,error:'未找到该消息'};
    if(!list.some(m=>m.id===target.id))list.push(target),list.sort(sortAsc);
    const ix=list.findIndex(m=>m.id===target.id), start=Math.max(0,ix-Math.floor(limit/2)), slice=list.slice(start,start+limit);
    return {ok:true,messages:slice,anchorId:target.id,hasMore:start>0,hasNewer:start+slice.length<list.length};
  }
  if(q.has('after_ts')){
    const c={createdAt:Number(q.get('after_ts')),id:Number(q.get('after'))};
    list=list.filter(m=>sortAsc(m,c)>0);
    return {ok:true,messages:list.slice(0,limit),hasNewer:list.length>limit};
  }
  if(q.has('before')){
    const c={createdAt:Number(q.get('before_ts')),id:Number(q.get('before'))};
    list=list.filter(m=>q.has('before_ts')?sortAsc(m,c)<0:m.id<c.id);
  }
  return {ok:true,messages:list.slice(-limit),hasMore:list.length>limit};
}
const typeFor=p=>({'.html':'text/html; charset=utf-8','.css':'text/css; charset=utf-8','.js':'text/javascript; charset=utf-8','.svg':'image/svg+xml','.jpg':'image/jpeg','.png':'image/png'}[path.extname(p)]||'application/octet-stream');
(async()=>{
  const opt={headless:true,args:['--no-sandbox']};
  if(process.env.CHAT_CHROMIUM)opt.executablePath=process.env.CHAT_CHROMIUM;
  const browser=await chromium.launch(opt);
  try {
    const context=await browser.newContext({viewport:{width:1000,height:760},timezoneId:'UTC'});
    const page=await context.newPage();
    page.on('pageerror',e=>events.errors.push(String(e)));
    await context.addInitScript(({self,users})=>{
      localStorage.setItem('chat_notify_pref',JSON.stringify({on:false,mode:'summary'}));
      // Keep synthetic read visibility deterministic in headless Chromium.
      Object.defineProperty(document,'hasFocus',{value:()=>true});
      window.__sent=[]; window.__sockets=[];
      class FixtureSocket{
        constructor(url){
          this.url=url;this.readyState=0;window.__sockets.push(this);
          setTimeout(()=>{
            this.readyState=1;
            this.onopen?.({});
            this.onmessage?.({data:JSON.stringify({type:'ready',userId:self.id,username:self.username,nickname:self.nickname,chatV2:true})});
            this.onmessage?.({data:JSON.stringify({type:'online',users:users.filter(u=>u.id!==99),onlineUsers:3,onlineDevices:3})});
          },10);
        }
        send(text){if(this.readyState!==1)throw Error('closed fixture socket');window.__sent.push(JSON.parse(text));}
        close(){this.readyState=3;this.onclose?.({code:1000});}
      }
      window.WebSocket=FixtureSocket;
      window.__frame=m=>window.__sockets.at(-1)?.onmessage?.({data:JSON.stringify(m)});
    },{self:SELF,users:USERS});
    await context.route('**/*',async route=>{
      const u=new URL(route.request().url());
      if(u.hostname!=='chat.test') {events.external.push(u.origin);return route.abort();}
      const p=u.pathname,m=route.request().method(),q=u.searchParams;
      let data;
      if(p==='/api/me')data={ok:true,user:SELF};
      else if(p==='/api/invite-info')data={ok:true,required:false};
      else if(p==='/api/users')data={ok:true,users:USERS};
      else if(p==='/api/contacts')data={ok:true,notes:{},pinned:[],aiId:99};
      else if(p==='/api/unread')data={ok:true,unread,mentionGroup:false};
      else if(p==='/api/read-state')data={ok:true,states:[]};
      else if(p==='/api/read'&&m==='POST'){
        const b=route.request().postDataJSON();events.reads.push(b);
        const target=(entries.get(b.room)||[]).find(x=>x.id===b.lastVisibleMessageId)||SEARCH.find(x=>x.id===b.lastVisibleMessageId);
        data={ok:true,lastReadId:b.lastVisibleMessageId,lastReadAt:target?.createdAt||current,unread,mentionGroup:false};
      } else if(p==='/api/chat/conversations')data={ok:true,messages:[],recallCursor:0};
      else if(p==='/api/chat/recalls')data={ok:true,ids:[],cursor:0,hasMore:false};
      else if(p==='/api/history'){
        events.history.push(Object.fromEntries(q));
        if(slowRoom&&q.get('room')===A&&!q.has('around'))await delay(550);
        data=historyMock(q);
      }else if(p==='/api/search'){
        events.search.push(Object.fromEntries(q));
        if(searchDelay&&q.get('q')==='慢请求')await delay(600);
        data=searchMock(q);
      }else if(p==='/api/upload'&&m==='POST'){
        events.uploads++;
        if(slowUpload)await delay(650);
        data={ok:true,url:'/uploads/test/fixture.txt',name:'fixture.txt',size:3,isImage:false,isVideo:false};
      }else if(p==='/api/ai/private/settings'){
        if(m==='POST'){
          const patch=route.request().postDataJSON();await delay(350);
          if(patch.model)aiSetting.effectiveModel=patch.model;
          if(patch.reasoningEffort)aiSetting.effectiveEffort=patch.reasoningEffort;
          if(patch.globalPrompt!==undefined)aiSetting.globalPrompt=patch.globalPrompt;
        }
        data={ok:true,...aiSetting};
      }else if(p.startsWith('/api/')){
        // No real external model, account, payment, or other module.
        data={ok:false,error:'fixture: disabled'};
      }else{
        const target=path.resolve(root,p==='/'?'index.html':'.'+p);
        if(target.startsWith(root+path.sep)&&fs.existsSync(target)&&fs.statSync(target).isFile()){
          return route.fulfill({status:200,contentType:typeFor(target),body:fs.readFileSync(target)});
        }
        return route.fulfill({status:404,body:''});
      }
      try{return await route.fulfill({status:data.ok===false?400:200,json:data});}
      catch(e){if(!String(e).match(/aborted|intercept|cancel|closed/i))throw e;}
    });
    const searchOpen=()=>page.locator('[title="搜索聊天记录"]').click();
    const switchPeer=id=>page.locator('.user-item[data-peer="'+id+'"]').first().click();
    const waitText=t=>page.locator('#msgs').getByText(t,{exact:true}).waitFor({state:'visible'});
    const chatFrames=()=>page.evaluate(()=>window.__sent.filter(m=>m.type==='chat'));
    const frame=m=>page.evaluate(x=>window.__frame(x),m);
    const assertSearch=async f=>{for(let i=0;i<30&&!events.search.some(f);i++)await delay(100);assert(events.search.some(f),'expected search request');};
    const assertHistory=async f=>{for(let i=0;i<30&&!events.history.some(f);i++)await delay(100);assert(events.history.some(f),'expected history request');};
    await page.goto('http://chat.test/');
    await page.locator('#app.on').waitFor();
    await waitText('会话记录65');

    // Search dates and media are tested through the actual controls (Go separately verifies filter semantics).
    await searchOpen();
    await page.locator('#fDate').click();
    await page.locator('#dateFrom').fill('2026-12-27');
    await page.locator('#fMedia').click();
    await assertSearch(x=>x.type==='media'&&Number(x.frm)>0&&!x.from);
    await page.locator('#searchResults').getByText('🎬 fixture.mp4').waitFor();
    await page.locator('#searchResults').getByText('🖼 图片').waitFor();
    await page.locator('#searchModal [title="关闭"]').click();

    // Pagination and snapshot continuity.
    await searchOpen();
    await page.locator('#searchKw').fill('分页关键字');
    await page.locator('#searchResults .search-more').waitFor();
    assert.equal(await page.locator('#searchResults .sr-item').count(),50);
    await page.locator('#searchResults .search-more').click();
    await page.getByText('共 52 条结果',{exact:true}).waitFor();
    assert.equal(await page.locator('#searchResults .sr-item').count(),52);
    assert(events.search.some(x=>x.offset==='50'&&x.snapshot),'second page must reuse snapshot');
    await page.locator('#searchModal [title="关闭"]').click();

    // Old, slow responses must not overwrite new search results; click result uses around.
    await searchOpen();
    await page.locator('#searchKw').fill('慢请求');
    await assertSearch(x=>x.q==='慢请求');
    await page.locator('#searchKw').fill('快请求');
    await page.locator('#searchResults').getByText('快请求结果',{exact:true}).waitFor();
    await delay(650);
    assert.equal(await page.locator('#searchResults').getByText('慢请求结果',{exact:true}).count(),0);
    await page.locator('#searchResults').getByText('快请求结果',{exact:true}).click();
    await assertHistory(x=>x.around==='802');
    await waitText('快请求结果');
    await page.locator('#chatFloatBtn').click();
    await waitText('会话记录65');

    // A delayed history request may not overwrite B after rapid switching.
    slowRoom=true;
    await switchPeer(12);
    await assertHistory(x=>x.room===A);
    await switchPeer(13);
    await waitText('仅测试乙消息'); await delay(650);
    assert.equal(await page.locator('#msgs').getByText('仅测试甲消息',{exact:true}).count(),0);
    slowRoom=false;

    // This version uploads directly; the recipient is bound before switching rooms.
    await switchPeer(12);
    await waitText('仅测试甲消息');
    slowUpload=true;
    await page.locator('#anyInput').setInputFiles({name:'fixture.txt',mimeType:'text/plain',buffer:Buffer.from('abc')});
    for(let i=0;i<20&&!events.uploads;i++)await delay(50);
    await switchPeer(13);
    await delay(750);
    let records=await chatFrames();
    assert.equal(records.length,1);assert.equal(records[0].to,12);
    assert(records[0].clientMessageId);
    const attachment=row(5001,A,'',current+5001,'file',11,'fixture.txt');
    attachment.clientMessageId=records[0].clientMessageId;
    await frame({...attachment,type:'chat',msgType:'file'});
    await frame({type:'chat_ack',clientMessageId:records[0].clientMessageId,id:5001,message:attachment});
    assert.equal(await page.locator('#msgs .msg[data-id="5001"]').count(),0,'A attachment must not appear in B');
    entries.get(A).push(attachment); await switchPeer(12);
    await page.locator('#msgs .msg[data-id="5001"]').waitFor();
    assert.equal(await page.locator('#msgs .msg[data-id="5001"]').count(),1);

    // Failed text send is visible and retry keeps the same idempotency key.
    await page.locator('#input').fill('可靠发送测试');
    await page.locator('.send-btn').click();
    records=await chatFrames();const sent=records.at(-1);
    await frame({type:'chat_error',clientMessageId:sent.clientMessageId,reason:'合成错误'});
    await page.locator('#msgs .pending-msg').getByText('合成错误',{exact:false}).waitFor();
    await page.locator('#msgs .pending-msg').getByRole('button',{name:'重试'}).click();
    records=await chatFrames();assert.equal(records.at(-1).clientMessageId,sent.clientMessageId);
    const text=row(5002,A,'可靠发送测试',current+5002,'text',11);text.clientMessageId=sent.clientMessageId;
    await frame({type:'chat_ack',clientMessageId:sent.clientMessageId,id:5002,message:text});
    await frame({...text,type:'chat',msgType:'text'});
    await waitText('可靠发送测试');
    assert.equal(await page.locator('#msgs .msg[data-id="5002"]').count(),1);
    assert.equal(await page.locator('#msgs .pending-msg').count(),0);

    // Realtime events while viewing older history must not drag the user down.
    await page.locator('.user-item').filter({hasText:'群聊大厅'}).first().click();
    await waitText('会话记录65');
    await page.locator('#msgs').evaluate(el=>{el.scrollTop=120;el.dispatchEvent(new Event('scroll'));});
    await delay(250);
    const before=await page.locator('#msgs').evaluate(el=>el.scrollTop);
    unread.group=1;
    const fresh=row(5010,'group','新的合成群消息',current+5010);
    entries.get('group').push(fresh);
    await frame({...fresh,type:'chat',msgType:'text'});
    await page.locator('#chatFloatBtn').waitFor({state:'visible'});
    const after=await page.locator('#msgs').evaluate(el=>el.scrollTop);
    assert(Math.abs(after-before)<35,'reading older messages must preserve scroll position');
    assert(events.reads.every(x=>x.lastVisibleMessageId>0),'all read writes must include visible cursor');
    await page.locator('#chatFloatBtn').click();
    await waitText('新的合成群消息');

    // Reconnect asks for messages by arrival ID; synthetic old timestamp is still received.
    const gap=row(5011,'group','断线补收旧时间消息',current+5009);
    entries.get('group').push(gap);
    await page.evaluate(()=>window.__sockets.at(-1).close());
    await assertHistory(x=>Boolean(x.after_id));
    await waitText('断线补收旧时间消息');

    // AI stream persistence is simulated through in-memory events; no model is contacted.
    await page.evaluate(()=>{
      AI_INFO={id:99,enabled:true,name:'合成助手'};
      CONTACTS.aiId=99;renderUsers();
    });
    await switchPeer(99);
    await page.locator('#aiModelLabel').getByText('fixture-base',{exact:true}).waitFor();
    await frame({type:'ai_stream',phase:'start',room:AI,streamId:'synthetic-stream',fromId:99,fromName:'合成助手',createdAt:current+6000});
    await frame({type:'ai_stream',phase:'delta',streamId:'synthetic-stream',text:'第一段'});
    await page.locator('.streaming .bubble').getByText('第一段',{exact:true}).waitFor();
    await switchPeer(13);
    await frame({type:'ai_stream',phase:'delta',streamId:'synthetic-stream',text:'第二段'});
    await switchPeer(99);
    await page.locator('.streaming .bubble').getByText('第一段第二段',{exact:true}).waitFor();
    await frame({...row(6001,AI,'第一段第二段',current+6001,'text',99),type:'chat',msgType:'text',streamId:'synthetic-stream'});
    await waitText('第一段第二段');
    assert.equal(await page.locator('.streaming').count(),0);

    // Model switching applies asynchronously and blocks sends with stale settings.
    await page.locator('#aiModelBtn').click();
    await page.locator('[data-view="models"]').click();
    await page.locator('[data-model="fixture-next"]').click();
    await page.locator('#aiModelLabel').getByText('应用设置中…',{exact:true}).waitFor();
    await page.locator('#input').fill('不应发出');
    const count=(await chatFrames()).length;
    await page.locator('.send-btn').click();
    assert.equal((await chatFrames()).length,count);
    await page.locator('#aiModelLabel').getByText('fixture-next',{exact:true}).waitFor();
    await page.locator('#input').fill('');
    await page.locator('#aiCfgBtn').click();
    await page.locator('#aiGlobalPrompt').fill('合成未保存提示词');
    await page.locator('#aiCfgModal .profile-head').click();
    await page.evaluate(()=>loadAiPrivateSettings(true));
    assert.equal(await page.locator('#aiGlobalPrompt').inputValue(),'合成未保存提示词');
    await page.locator('#aiCfgModal [title="关闭"]').click();

    // Mobile group/AI title and toolbar touch targets are visible, no text overlap from jump bar.
    for(const width of [320,360,390]){
      await page.setViewportSize({width,height:720});
      const d=await page.evaluate(()=>{
        const name=document.querySelector('#chName').getBoundingClientRect(), more=document.querySelector('#headMore').getBoundingClientRect();
        const search=document.querySelector('[title="搜索聊天记录"]').getBoundingClientRect();
        return {name:name.width,more:more.width,right:more.right,search:search.width};
      });
      assert(d.name>=64&&d.more>=44&&d.search>=44&&d.right<=width,'narrow title/action layout '+width+': '+JSON.stringify(d));
      await page.locator('#headMore').click();
      await page.locator('#headExtra [title="个人中心"]').waitFor({state:'visible'});
      await page.locator('#headMore').click();
    }
    assert.deepEqual(events.external,[],'external requests are forbidden');
    assert.deepEqual(events.errors,[],'unexpected browser errors');
    console.log('PASS: date/media search, 52-result pagination/snapshot, stale search, around, stale room, original attachment recipient/ack, idempotent retry, scroll/read cursor, reconnect, AI stream/model/draft, 320/360/390px toolbar');
    console.log(JSON.stringify({searchRequests:events.search.length,historyRequests:events.history.length,readWrites:events.reads.length,uploads:events.uploads},null,2));
  } finally {await browser.close();}
})().catch(err=>{console.error(err);process.exitCode=1;});
