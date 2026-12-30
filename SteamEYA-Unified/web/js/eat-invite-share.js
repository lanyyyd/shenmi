/* Only the selected result leaves this page. Never send wheel IDs, viewers, weights or other choices. */
(() => {
  'use strict';
  const el = id => document.getElementById(id);
  const dialog = el('eatShareDialog');
  if (!dialog) return;
  let open = null;
  async function request(path,opts={}) {
    const ctl=new AbortController();
    const timer=setTimeout(()=>ctl.abort(),12000);
    try{return await API(path,{...opts,signal:ctl.signal});}finally{clearTimeout(timer);}
  }
  function key() {
    return globalThis.crypto?.randomUUID?.() || 'ei-' + Date.now().toString(36) + '-' + Math.random().toString(36).slice(2) + '-' + Math.random().toString(36).slice(2);
  }
  function alive(s) {
    return s && open === s && s.button.isConnected && Number(state.me?.id) === s.uid;
  }
  function close() {
    const s=open; open=null;
    if(dialog.open) dialog.close();
    if(s && s.button.isConnected) s.button.focus({preventScroll:true});
    el('eatSharePeers').replaceChildren(); el('eatShareQuery').value='';
    el('eatShareName').textContent=''; el('eatShareFeedback').textContent='';
  }
  // If polling withdraws a private wheel or replaces an obsolete result, discard its unopened share.
  new MutationObserver(() => { if(open && !alive(open)) close(); }).observe(el('resultArea'),{childList:true,subtree:true});
  dialog.addEventListener('cancel', e => { e.preventDefault(); if(!open?.busy) close(); });
  dialog.addEventListener('click', e => { if(e.target === dialog && !open?.busy) close(); });
  el('eatShareClose').onclick = () => {if(!open?.busy) close();};
  function kind(s) { return s.choice.kind || el('eatShareKind').value; }
  function destKey(s,id) { return kind(s)+':'+(id===null?'group':id); }
  function feedback(msg) { el('eatShareFeedback').textContent=msg; }
  function peers(s) {
    if(!alive(s)) return;
    const q=el('eatShareQuery').value.trim().toLocaleLowerCase();
    const group=el('eatShareGroup');group.hidden=!!q;group.disabled=!s.ready||s.busy||s.sent.has(destKey(s,null));
    group.textContent=s.sent.has(destKey(s,null))?'群聊大厅 · 已发送':'发到群聊大厅';
    el('eatShareClose').disabled=s.busy;el('eatShareQuery').disabled=s.busy;el('eatShareKind').disabled=s.busy;
    const box=el('eatSharePeers');box.replaceChildren();
    if(!s.users) {
      const msg=document.createElement('div');msg.className='invite-hint';msg.textContent=s.usersError?'成员列表未能加载。':'正在加载成员…';box.appendChild(msg);
      if(s.usersError){const b=document.createElement('button');b.type='button';b.textContent='重新加载成员';b.className='invite-dest';b.onclick=()=>loadUsers(s);box.appendChild(b);}
      return;
    }
    const rows=s.users.filter(u=>!q||[u.nickname,u.username].some(v=>String(v||'').toLocaleLowerCase().includes(q)));
    rows.slice(0,100).forEach(u => {
      const b=document.createElement('button');b.type='button';b.className='invite-dest';b.dataset.peer=String(u.id);
      const title=document.createElement('strong');title.textContent=u.nickname||u.username;
      const sub=document.createElement('small');sub.textContent='@'+u.username+(s.sent.has(destKey(s,u.id))?' · 已发送':'');
      b.append(title,sub);b.disabled=!s.ready||s.busy||s.sent.has(destKey(s,u.id));
      b.onclick=()=>send(s,u.id,(u.nickname||u.username)+' (@'+u.username+')');box.appendChild(b);
    });
    if(!rows.length||rows.length>100) {
      const msg=document.createElement('div');msg.className='invite-hint';
      msg.textContent=!rows.length?(q?'没有匹配的成员':'暂无可私发的成员'):'仅显示前 100 位，请输入用户名缩小范围';box.appendChild(msg);
    }
  }
  async function checkAvailability(s) {
    try {
      const caps=await request('/api/eat/invites/capabilities');
      if(!alive(s))return;
      if(!caps.ok || caps.version!==1 || caps.available!==true) {
        feedback(caps.ok && caps.available===false?'当前离线服务不支持同行邀请。':'当前服务端不支持同行邀请，请更新配套服务。');
        s.users=[];peers(s);return;
      }
      s.ready=true;feedback('');peers(s);loadUsers(s);
    } catch(e) {
      if(!alive(s))return;
      s.users=[];peers(s);
      feedback([404,405].includes(e.status)?'当前服务端不支持同行邀请，请更新配套服务。':e.status===401?'登录已过期，请重新登录。':'暂时无法连接邀请服务，请关闭后再试。');
    }
  }
  async function loadUsers(s) {
    if(!alive(s)) return;
    s.users=null;s.usersError=false;peers(s);
    try{
      const d=await request('/api/eat/wheel-members');
      if(!alive(s)) return;
      if(!d.ok || !Array.isArray(d.members)) throw Error('成员列表不可用');
      s.users=d.members.map(u=>({...u,id:Number(u.id)})).filter(u=>Number.isSafeInteger(u.id)&&u.id>0&&u.id!==s.uid&&u.username);
    }catch(e){if(!alive(s)) return;s.usersError=true;}
    peers(s);
  }
  async function send(s,toId,label) {
    if(!alive(s)||s.busy||!s.ready)return;
    if(toId!==null && (!Number.isSafeInteger(toId)||!s.users?.some(u=>u.id===toId))) {
      feedback('该成员已不可选，请重新搜索。');return;
    }
    const slot=destKey(s,toId);
    if(s.sent.has(slot)) return;
    s.busy=true;peers(s);feedback('正在发送到'+label+'…');
    if(!s.keys.has(slot)) s.keys.set(slot,key());
    const body={kind:kind(s),name:s.choice.name,toId,clientMessageId:s.keys.get(slot)};
    if(s.choice.dishId) body.dishId=s.choice.dishId;
    try {
      const d=await request('/api/eat/invites',{method:'POST',json:body});
      if(!d.ok || !Number.isSafeInteger(Number(d.invite?.id)) || Number(d.invite.id)<=0) throw Object.assign(Error('服务端不支持此功能'),{status:501});
      s.sent.add(slot);
      if(!alive(s))return;
      close();s.note.textContent=(toId===null?'已分享到':'已私发给')+label+'。';toast(s.note.textContent);
    } catch(e) {
      if(!alive(s))return;
      feedback(e.status===405||e.status===501||(e.status===404&&/请求失败|404|not found/i.test(e.message))?
        '当前服务端不支持同行邀请，请更新配套服务。未改为发送普通消息。':
        e.status===401?'登录已过期，请重新登录后再分享。':e.status?e.message:'未收到发送结果。重试同一会话不会重复发送。');
    } finally {s.busy=false;if(alive(s))peers(s);}
  }
  el('eatShareQuery').oninput=()=>{if(open) peers(open);};
  el('eatShareKind').onchange=()=>{if(open) peers(open);};
  el('eatShareGroup').onclick=()=>{if(open) send(open,null,'群聊大厅');};
  window.EatInviteShare={
    close,
    attach(choice) {
      const area=el('resultArea');if(!area || !choice?.name || !state.me) return;
      const parent=area.querySelector('.result-card')||area;
      if(parent.querySelector('[data-share-wheel]'))return;
      const button=document.createElement('button');button.type='button';button.className='btn btn-soft invite-share-trigger';button.dataset.shareWheel='';
      button.textContent='分享给群聊或好友';
      const note=document.createElement('p');note.className='invite-sent-note';note.setAttribute('role','status');
      parent.append(button,note);
      const keys=new Map(),sent=new Set();
      button.onclick=()=>{
        if(!state.me || !button.isConnected) return;
        const s={choice:{...choice},button,note,uid:Number(state.me.id),keys,sent,users:null,busy:false};
        open=s;el('eatShareName').textContent=choice.name;
        el('eatShareType').hidden=!!choice.kind;el('eatShareKind').value=choice.kind||'food';
        el('eatShareQuery').value='';feedback('');peers(s);
        dialog.showModal();el('eatShareTitle').focus({preventScroll:true});feedback('正在检查邀请服务…');checkAvailability(s);
      };
    }
  };
})();
