/* Server-assigned membership snapshot + typed message metadata. Never parse chat text as an invitation. */
(() => {
  'use strict';
  const by=id=>document.getElementById(id), msgs=by('msgs'), dialog=by('eatInviteDialog');
  if(!msgs || !dialog) return;
  const records=new WeakMap(), work=new Set();
  let active=null, inFlight=0, tick=null, expiryTimer=null, hasCards=false;
  function alive(r){
    return !!(r && r.el.isConnected && !r.el.closest('.msg[data-recalled="1"]') && r.room===currentRoom && Number(ME?.id)===r.uid);
  }
  function visible(r) {
    if(!alive(r)||document.hidden) return false;
    if(active===r) return true;
    const a=r.el.getBoundingClientRect(),b=msgs.getBoundingClientRect();
    return a.bottom>b.top-24 && a.top<b.bottom+24 && a.width>0 && a.height>0;
  }
  function child(tag,cls,value){
    const n=document.createElement(tag);if(cls)n.className=cls;if(value!=null)n.textContent=String(value);return n;
  }
  function close(){
    if(!active && !dialog.open)return;
    const was=active;active=null;
    if(dialog.open)dialog.close();
    by('eatInviteBody').replaceChildren();by('eatInviteState').textContent='';
    if(was && alive(was))was.el.focus({preventScroll:true});
    if(typeof resumeVisibleRead==='function')resumeVisibleRead();
  }
  dialog.addEventListener('cancel',e=>{e.preventDefault();close();});
  dialog.addEventListener('click',e=>{if(e.target===dialog)close();});
  by('eatInviteClose').onclick=close;
  function expireAt(r){return Number(r.data?.expiresAt) - (Date.now()+(r.clockOffset||0));}
  function effective(r){return r.data.status==='open' && expireAt(r)<=0 ?'expired':r.data.status;}
  function statusText(s){return s==='expired'?'已过期':s==='revoked'?'已结束':'';}
  function timeLabel(ts){
    const t=new Date(Number(ts));
    if(!Number.isFinite(t.getTime())) return '';
    return (t.getMonth()+1)+'月'+t.getDate()+'日 '+String(t.getHours()).padStart(2,'0')+':'+String(t.getMinutes()).padStart(2,'0');
  }
  function paint(r) {
    if(!alive(r))return;
    const v=r.data,c=r.el;
    const state=v?effective(r):null,drink=v?.kind==='drink';
    if(v)c.dataset.kind=v.kind;
    c.replaceChildren(child('span','eat-invite-eyebrow',drink?'🥤 一起喝 · 同行邀请':v?'🍽 一起吃 · 同行邀请':'同行邀请'));
    c.append(child('strong','eat-invite-name',v?v.name:r.fallback));
    if(v?.restaurant)c.append(child('span','eat-invite-place',v.restaurant));
    const label=v? v.participantCount+' 人参与 · '+(statusText(state)|| (v.canRevoke?'我发起的':v.joined?'已加入':'查看邀请')) : r.error?'详情暂不可用 · 点击查看':'查看邀请';
    c.append(child('span','eat-invite-info',label));
    if(active===r)renderDetail(r);
  }
  function renderDetail(r) {
    if(active!==r||!dialog.open)return;
    const box=by('eatInviteBody'),stat=by('eatInviteState'),v=r.data;
    const focus=box.contains(document.activeElement) && document.activeElement.dataset.action;
    box.replaceChildren();
    if(!v) {
      box.append(child('p','invite-choice',r.fallback));
      stat.textContent=r.error||'正在读取邀请…';
      if(r.error){const retry=child('button','invite-action','重试加载');retry.type='button';retry.onclick=()=>invalidate(r);box.append(retry);}
      return;
    }
    const state=effective(r),drink=v.kind==='drink';
    box.append(child('div','invite-hint',v.inviterName+' 邀请你一起'+(drink?'喝':'吃')),
      child('h3','invite-choice',v.name));
    if(v.restaurant)box.append(child('p','invite-hint','店铺：'+v.restaurant));
    const ps=child('div','invite-people');ps.append(child('b','',v.participantCount+' 人参与'));
    const names=v.participants.map(x=>String(x.displayName||'成员'));
    if(names.length)ps.append(child('span','',names.join('、')+(v.participantCount>names.length?' 等':'')));
    box.append(ps,child('p','invite-hint','有效至 '+timeLabel(v.expiresAt)+'。加入仅登记同行，不会更改用餐任务。'));
    if(state==='open') {
      const action=v.canRevoke?'revoke':v.joined?'leave':'join';
      const b=child('button','invite-action',r.busy?'处理中…':action==='join'?(drink?'接受邀请 · 一起喝':'接受邀请 · 一起吃'):action==='leave'?'退出同行':'结束邀请');
      b.type='button';b.dataset.action=action;b.disabled=r.busy||!!r.error;b.onclick=()=>act(r,action);box.append(b);
    }
    if(r.error) {
      const b=child('button','invite-action','重新核对状态');b.type='button';b.onclick=()=>invalidate(r);box.append(b);
    }
    stat.textContent=r.error||r.notice||statusText(state)||(v.canRevoke?'你是发起人':v.joined?'你已加入':'尚未加入');
    if(focus){const b=box.querySelector('button[data-action]:not(:disabled)'); if(b)b.focus({preventScroll:true});}
  }
  function validate(r,v){
    if(!v || Number(v.id)!==r.id || Number(v.messageId)!==r.mid || v.room!==r.room || !['food','drink'].includes(v.kind) ||
      !['open','revoked','expired'].includes(v.status) || typeof v.name!=='string' || !Array.isArray(v.participants)) throw Error('邀请信息不完整，请重试。');
  }
  async function call(r,action){
    const ctl=new AbortController(),timer=setTimeout(()=>ctl.abort(),12000);
    let res,d;
    try {
      res=await fetch('/api/eat/invites/'+r.id+(action?'/'+action:''),{method:action?'POST':'GET',credentials:'same-origin',cache:'no-store',signal:ctl.signal});
      d=await res.json().catch(()=>null);
    }finally{clearTimeout(timer);}
    if(!res.ok || !d?.ok) throw Object.assign(Error(res.status===404?'邀请已不存在或对此会话不可见。':res.status===401?'登录已过期，请重新登录。':d?.error||d?.detail||'读取邀请失败，请重试。'),{status:res.status});
    validate(r,d.invite);
    const serverAt=Date.parse(res.headers.get('Date')||'');
    return {v:d.invite,clockOffset:Number.isFinite(serverAt)?serverAt-Date.now():0};
  }
  function accept(r,{v,clockOffset}) {
    // Never roll back a newer event response, including locally elapsed or closed states.
    if(r.data && (Number(v.revision)<Number(r.data.revision) ||
      (Number(v.revision)===Number(r.data.revision) && r.data.status!=='open' && v.status==='open'))) return;
    r.data=v;r.clockOffset=clockOffset;r.error='';
  }
  async function act(r,action){
    if(!alive(r)||active!==r||r.busy||!r.data||r.error||effective(r)!=='open')return;
    r.busy=true;r.notice='';r.seq++;paint(r);
    try {
      const data=await call(r,action);if(!alive(r))return;
      accept(r,data);r.notice=({join:'已加入同行',leave:'已退出同行',revoke:'邀请已结束'})[action];
    }catch(e){
      if(!alive(r))return;
      r.notice=e.status?e.message:'未收到操作结果，请核对当前参与状态。';
      if([401,403,404].includes(e.status))r.data=null;
      r.dirty=true;
    }finally{r.busy=false;if(alive(r)){paint(r);schedule();}}
  }
  function invalidate(r) {
    if(!r)return;
    r.seq++;r.dirty=true;r.notice=''; schedule();
  }
  function schedule(delay=25) {
    if(tick!==null)return;
    tick=setTimeout(()=>{tick=null;scan();},delay);
  }
  function scan(){
    if(active&&!alive(active))close();
    clearTimeout(expiryTimer);expiryTimer=null;
    if(document.hidden)return;
    let soon=Infinity;
    const cards=msgs.querySelectorAll('.eat-invite-card');hasCards=cards.length>0;
    for(const c of cards) {
      const r=records.get(c);if(!r||!visible(r))continue;
      if(r.data?.status==='open'){
        const left=expireAt(r);
        if(left>0)soon=Math.min(soon,left);
        else if(!r.elapsed){r.elapsed=true;r.dirty=true;paint(r);}
      }
      if(r.dirty && !r.busy && !r.flight)work.add(r);
    }
    if(Number.isFinite(soon))expiryTimer=setTimeout(()=>scan(),Math.min(2147483000,Math.max(80,soon+80)));
    while(inFlight<3 && work.size){
      const r=work.values().next().value;work.delete(r);
      if(visible(r)&&r.dirty&&!r.busy&&!r.flight)read(r);
    }
  }
  async function read(r){
    const seq=r.seq;r.dirty=false;r.flight=true;inFlight++;
    try {
      const data=await call(r,'');
      if(alive(r)&&!r.busy&&r.seq===seq)accept(r,data);
    }catch(e) {
      if(alive(r)&&!r.busy&&r.seq===seq){
        if([401,403,404].includes(e.status))r.data=null;
        r.error=e.message || '连接失败';r.notice='';
      }
    }finally{r.flight=false;inFlight--;if(alive(r))paint(r);schedule();}
  }
  function refresh(id,room){
    if(!hasCards || (room && room!==currentRoom))return;
    for(const c of msgs.querySelectorAll('.eat-invite-card')){
      const r=records.get(c);if(r && (!id||r.id===id)){r.seq++;r.dirty=true;r.notice='';}
    }
    schedule();
  }
  msgs.addEventListener('scroll',()=>{if(hasCards)schedule(90);},{passive:true});
  document.addEventListener('visibilitychange',()=>{if(!document.hidden)refresh();else{clearTimeout(expiryTimer);expiryTimer=null;}});
  window.addEventListener('focus',()=>refresh());
  window.EatInviteCards={
    close, refresh,
    recalled(mid){if(active?.mid===Number(mid))close();},
    bind(c,m){
      const r={el:c,mid:Number(m.id),id:Number(m.eatInviteId),room:m.room||currentRoom,uid:Number(ME?.id),
        fallback:m.content||'同行邀请',seq:0,dirty:true,busy:false,flight:false,elapsed:false,error:'',notice:''};
      records.set(c,r);hasCards=true;
      c.onclick=()=>{if(!alive(r)) return;active=r;dialog.showModal();by('eatInviteTitle').focus({preventScroll:true});renderDetail(r);invalidate(r);};
      schedule();
    }
  };
})();
