/* 小火人：只呈现网关明确标记为可展示的摘要。网关不会把它混进消息正文。 */
window.AiThinking = (() => {
  'use strict';
  // Upper bound in UTF-16 units (server's separate byte cap usually comes first).
  const LIMIT = 16384, preferences = new Map();
  let uid = 0;
  const views = new WeakMap();
  function bounded(s) {
    if (typeof s !== 'string') return '';
    if (s.length <= LIMIT) return s;
    let n = LIMIT;
    if (/[\uD800-\uDBFF]/.test(s[n - 1])) n--;
    return s.slice(0,n);
  }
  function normalize(raw) {
    if (!raw || typeof raw.text !== 'string' || !raw.text.length) return null;
    return { text: bounded(raw.text), durationMs: Math.max(0, Number(raw.durationMs) || 0),
      truncated: !!raw.truncated || raw.text.length > LIMIT,
      status: raw.status === 'streaming' || raw.status === 'interrupted' ? raw.status : 'completed' };
  }
  function append(prev, chunk) {
    if (typeof chunk !== 'string' || !chunk.length) return prev;
    const t = prev || {text:'',durationMs:0,status:'streaming',truncated:false};
    if (t.truncated) return t;
    const remaining = LIMIT - t.text.length;
    let piece = chunk.slice(0,remaining);
    if (piece.length < chunk.length && /[\uD800-\uDBFF]/.test(piece.slice(-1))) piece=piece.slice(0,-1);
    t.text += piece;
    if (piece.length < chunk.length) t.truncated = true;
    return t;
  }
  function remember(key, value) {
    if (!key) return;
    preferences.delete(key);
    preferences.set(key,value);
    if (preferences.size > 300) preferences.delete(preferences.keys().next().value);
  }
  const streamKey = (owner,room,sid) => JSON.stringify([owner,room,'s',sid]);
  const messageKey = (owner,room,id) => JSON.stringify([owner,room,'m',id]);
  function transfer(owner, room, sid, id) {
    const a=streamKey(owner,room,sid);
    if (preferences.has(a)) remember(messageKey(owner,room,id), preferences.get(a));
  }
  function make(bubble) {
    const card=document.createElement('section'); card.className='ai-thinking-card';
    const button=document.createElement('button'); button.className='ai-thinking-toggle'; button.type='button';
    const caret=document.createElement('span'); caret.className='ai-thinking-caret'; caret.textContent='›'; caret.ariaHidden='true';
    const title=document.createElement('span'); title.className='ai-thinking-title';
    const meta=document.createElement('span'); meta.className='ai-thinking-time';
    button.append(caret,title,meta);
    const panel=document.createElement('div'); panel.className='ai-thinking-panel'; panel.id='ai-public-summary-'+(++uid); panel.hidden=true;
    button.setAttribute('aria-controls',panel.id); button.title='模型接口提供的公开思考摘要';
    const pre=document.createElement('div'); pre.className='ai-thinking-text';
    const note=document.createElement('div'); note.className='ai-thinking-note'; note.textContent='摘要较长，仅显示已保留的部分。';
    const caption=document.createElement('div');caption.className='ai-thinking-caption';caption.textContent='模型提供的公开摘要';
    panel.append(caption,pre,note); card.append(button,panel); bubble.prepend(card);
    const v={card,button,title,meta,panel,pre,note,textNode:document.createTextNode(''),rendered:'',data:null};
    pre.append(v.textNode); views.set(bubble,v);
    button.addEventListener('click',ev=>{
      ev.stopPropagation();
      const top=button.getBoundingClientRect().top;
      remember(v.data.key, panel.hidden);
      paint(v);
      // Keep the header under the finger when toggling a tall summary.
      const list=card.closest('.msgs');
      if (list) list.scrollTop += button.getBoundingClientRect().top - top;
    });
    return v;
  }
  function paint(v) {
    const {thinking:t,key,live,room,elapsedMs,disconnected}=v.data;
    const running=live && t.status==='streaming' && !disconnected;
    const title=disconnected?'思考摘要 · 连接中断':(running?'深度思考中':(t.status==='interrupted'?'思考已中断':'已思考'));
    const seconds=Math.max(0,Math.floor((running?elapsedMs:t.durationMs)/1000));
    const duration=disconnected?'':(seconds<1?'不足 1 秒':seconds+' 秒');
    if(v.title.textContent!==title)v.title.textContent=title;
    if(v.meta.textContent!==duration)v.meta.textContent=duration;
    const open=preferences.has(key)?preferences.get(key):(running && room!=='group');
    if(v.button.getAttribute('aria-expanded')!==String(open))v.button.setAttribute('aria-expanded',String(open));
    if(v.panel.hidden===open)v.panel.hidden=!open;
    if (!open) return; // Folded rows do not continually update their hidden text.
    const wasFollowing=v.panel.scrollHeight-v.panel.clientHeight-v.panel.scrollTop<16;
    if(v.rendered!==t.text){
      if(t.text.startsWith(v.rendered))v.textNode.appendData(t.text.slice(v.rendered.length));
      else v.textNode.data=t.text;
      v.rendered=t.text;
    }
    v.note.hidden=!t.truncated;
    if(wasFollowing && running && v.panel.scrollHeight>v.panel.clientHeight)v.panel.scrollTop=v.panel.scrollHeight;
  }
  function render(bubble,data) {
    if(!bubble) return;
    let v=views.get(bubble);
    if(!data?.thinking?.text) { if(v){v.card.remove();views.delete(bubble);} return; }
    if(!v) v=make(bubble);
    v.data=data; paint(v);
  }
  return {normalize, append, render, streamKey, messageKey, transfer, reset:()=>preferences.clear()};
})();
