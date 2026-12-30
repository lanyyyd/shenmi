/* ==========================================================================
   在线聊天室 · 前端逻辑
   ========================================================================== */

/* ---------------- 主题：按时间自动 + 手动三态 ---------------- */
const LIGHT_FROM = 6, LIGHT_TO = 18;   // 06:00–18:00 浅色（风格A），其余深色（风格B）
const ICONS = {
  auto: '<path d="M12 2a10 10 0 1 0 0 20V2z"/><path d="M12 2a10 10 0 0 1 0 20" opacity=".35"/>',
  light: '<path d="M12 7a5 5 0 1 0 0 10 5 5 0 0 0 0-10zm0-5v3m0 14v3M4.2 4.2l2.1 2.1m11.4 11.4l2.1 2.1M2 12h3m14 0h3M4.2 19.8l2.1-2.1M17.7 6.3l2.1-2.1"/>',
  dark: '<path d="M12.3 3a9 9 0 1 0 8.7 11.4A7.5 7.5 0 0 1 12.3 3z"/>'
};
function resolveTheme(mode) {
  if (mode === 'light') return 'light';
  if (mode === 'dark') return 'dark';
  const h = new Date().getHours();
  return (h >= LIGHT_FROM && h < LIGHT_TO) ? 'light' : 'dark';
}
function applyTheme(mode) {
  const theme = resolveTheme(mode);
  document.documentElement.dataset.mode = mode;
  document.documentElement.dataset.theme = theme;
  try { localStorage.setItem('chat_theme_mode', mode); } catch (e) {}
  const nameEl = document.getElementById('themeName');
  if (!nameEl) return;
  const descEl = document.getElementById('themeDesc'), iconEl = document.getElementById('themeIcon');
  if (mode === 'auto') { nameEl.textContent = '自动'; descEl.textContent = '按时间 · 当前' + (theme === 'light' ? '浅色' : '深色'); }
  else if (mode === 'light') { nameEl.textContent = '浅色'; descEl.textContent = '手动锁定（风格A）'; }
  else { nameEl.textContent = '深色'; descEl.textContent = '手动锁定（风格B）'; }
  iconEl.innerHTML = ICONS[mode];
}
function cycleTheme() {
  const order = ['auto', 'light', 'dark'];
  const cur = document.documentElement.dataset.mode || 'auto';
  const next = order[(order.indexOf(cur) + 1) % order.length];
  applyTheme(next);
  toast({ auto: '🌗 已切回自动模式', light: '☀️ 已锁定浅色模式', dark: '🌙 已锁定深色模式' }[next]);
}
(function initTheme() {
  let saved = 'auto';
  try { saved = localStorage.getItem('chat_theme_mode') || 'auto'; } catch (e) {}
  applyTheme(saved);
  setInterval(() => {
    if ((document.documentElement.dataset.mode || 'auto') === 'auto') {
      const t = resolveTheme('auto');
      if (document.documentElement.dataset.theme !== t) applyTheme('auto');
    }
  }, 60000);
})();

/* ---------------- 状态 ---------------- */
const COLORS = ['#10B981','#3B82F6','#F59E0B','#EF4444','#8B5CF6','#EC4899','#06B6D4','#84CC16','#F97316','#14B8A6'];
const PAGE_SIZE = 30;        // 每页消息数（首屏 30 条，上滑到顶再加载更早的 30 条）
let ME = null;
let WS = null;
let onlineUsers = [];
let allUsers = [];          // 全部用户（含离线）
let AI_INFO = null;         // 小火人配置：{ id, name, avatar, enabled }
let AI_PRIVATE = null;      // 小火人私聊设置：{ globalPrompt, model, reasoningEffort, models, context… }
let aiModelMenuView = 'root';
let CONTACTS = { notes: {}, pinned: [], aiId: 0 };   // 联系人：备注 / 置顶缓存
let CUR_LV = {};            // 当前列表渲染用的等级表（供 contactRowHTML 复用）
let currentRoom = 'group';
let currentPeer = null;
let unread = {};             // { group: 3, 'pm:1:2': 1 }
let readState = {};          // { userId: { username, lastReadId } } —— 当前房间的已读状态
let oldestId = null, oldestTs = 0, hasMore = false, loadingMore = false, autoStick = true;
let reconnectTimer = null, pingTimer = null;
let wsReady = false, wsEverReady = false, wsAuthExpired = false;
let roomEpoch = 0, historyLoading = false, historyMode = false, hasNewer = false, loadingNewer = false;
let historyAbort = null, pageAbort = null, liveDuringHistory = new Map();
let newestId = 0, newestTs = 0;
const highByRoom = new Map();
let resumeHigh = new Map(), recallCursor = null, syncingRecalls = false, failedSyncRoom = '';
const recentRecalls = new Set(), seenIncoming = new Set();
let unreadRevision = 0, unreadSeq = 0, markReadTimer = null;
const ownReadByRoom = new Map(), readFlights = new Set();

const aiStreams = new Map(); // 流式回复按 streamId 保留，不随会话切换丢失
const aiCompressions = new Map();
const pendingSends = new Map();
let sendCounter = 0;
let aiSettingBusy = false, aiSettingsVersion = 0, aiSettingsReadSeq = 0, aiPromptDirty = false;
let mentionGroup = false;                    // 群聊是否有未读的 @我
let mentionPick = new Map();                 // 已选中的 @对象：显示名 -> id | 'all'
let mentionItems = [], mentionIdx = -1;      // @选择框当前候选与高亮下标

function deviceId() {
  try {
    let d = localStorage.getItem('chat_device_id');
    if (!d) { d = 'dev-' + Math.random().toString(36).slice(2, 10) + Date.now().toString(36); localStorage.setItem('chat_device_id', d); }
    return d;
  } catch (e) { return 'dev-' + Math.random().toString(36).slice(2, 10); }
}
const DEVICE = deviceId();
const $ = (id) => document.getElementById(id);
function colorOf(n) { let h = 0; for (let i = 0; i < n.length; i++) h = n.charCodeAt(i) + ((h << 5) - h); return COLORS[Math.abs(h) % COLORS.length]; }
function initial(n) { return (n || '?').slice(-2); }
/* 头像 URL 白名单：仅允许本站 /uploads/ 下的路径，避免注入 */
function avUrlOf(v) { const s = String(v || ''); return /^\/uploads\/[A-Za-z0-9._\/-]+$/.test(s) ? s : ''; }
function avatarHTML(name, avatar, withStatus) {
  const u = avUrlOf(avatar);
  const st = withStatus ? '<span class="status"></span>' : '';
  return u
    ? `<div class="avatar avatar-pic" style="background-image:url('${u}')">${st}</div>`
    : `<div class="avatar" style="background:${colorOf(name || '?')}">${st}${initial(name)}</div>`;
}
function esc(s) { return String(s ?? '').replace(/[&<>"']/g, c => ({ '&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;' }[c])); }
function dn(u) { return (u && (u.displayName || u.nickname || u.username)) || ''; }

/* ---------------- 等级 / 经验 ---------------- */
const LV_ASSET_MAX = 6;                 // 现有徽章图 lv0.svg … lv6.svg
const LV_DEFAULT_TH = [0, 10, 20, 150, 450, 1080, 2880];
let LVINFO = null;                      // 缓存 /api/level/me 的规则（阈值 / 来源）
function lvImg(level) {
  const n = Math.max(0, Math.min(LV_ASSET_MAX, Number(level) || 0));
  return '/img/level/lv' + n + '.svg';
}
function levelBadge(level) {
  const n = Math.max(0, Math.min(LV_ASSET_MAX, Number(level) || 0));
  return `<img class="lv-badge" src="${lvImg(n)}" alt="Lv${n}" title="Lv${n}">`;
}
/* ---------------- 群头衔（浅色用 A 实心渐变 / 深色用 C 暗夜霓虹，样式见 style.css） ---------------- */
const TITLE_COLORS = ['purple', 'blue', 'pink', 'green', 'amber', 'red'];
function titleColorOf(u) {
  const c = u && u.titleColor ? String(u.titleColor) : '';
  return TITLE_COLORS.indexOf(c) >= 0 ? c : 'purple';
}
function titleTag(u) {
  const t = u && u.title ? String(u.title).trim() : '';
  if (!t) return '';
  return `<span class="qtitle c-${titleColorOf(u)}" title="群头衔">${esc(t)}</span>`;
}
function titleTagOfId(id) {
  if (id == null) return '';
  const hit = (allUsers || []).find(x => Number(x.id) === Number(id)) ||
              (onlineUsers || []).find(x => Number(x.id) === Number(id));
  return hit ? titleTag(hit) : '';
}
function lvThresholds() {
  const th = (LVINFO && Array.isArray(LVINFO.thresholds)) ? LVINFO.thresholds : LV_DEFAULT_TH;
  return (th && th.length > 1) ? th : LV_DEFAULT_TH;
}
function nextTh(lv) { const th = lvThresholds(); return (lv + 1 < th.length) ? th[lv + 1] : null; }
function fmtSize(b) { if (!b) return ''; const u = ['B','KB','MB','GB']; let i = 0, n = b; while (n >= 1024 && i < 3) { n /= 1024; i++; } return n.toFixed(n < 10 && i > 0 ? 1 : 0) + ' ' + u[i]; }
function fmtTime(ts) {
  const d = new Date(ts);
  const hm = d.getHours().toString().padStart(2, '0') + ':' + d.getMinutes().toString().padStart(2, '0');
  const now = new Date();
  const today0 = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  const yesterday0 = today0 - 86400000;
  if (ts >= today0) return hm;
  if (ts >= yesterday0) return '昨天' + hm;
  return (d.getMonth() + 1) + '月' + d.getDate() + '日 ' + hm;
}
function pmRoom(a, b) { const x = Math.min(a, b), y = Math.max(a, b); return `pm:${x}:${y}`; }
let tTimer; function toast(m) { const t = $('toast'); t.textContent = m; t.classList.add('on'); clearTimeout(tTimer); tTimer = setTimeout(() => t.classList.remove('on'), 2200); }

/* ---------------- 登录 / 注册 ---------------- */
function switchTab(m) {
  const isReg = m === 'reg';
  document.body.classList.toggle('register', isReg);
  $('tabLogin').classList.toggle('on', !isReg);
  $('tabReg').classList.toggle('on', isReg);
  $('formMsg').textContent = '';
}
function setMsg(text, isErr) { const el = $('formMsg'); el.textContent = text; el.className = 'form-msg ' + (isErr ? 'err' : 'ok'); }

/* ---------------- 邀请码：是否需要 + 是否还有可用码 ---------------- */
let inviteRequired = false;
async function loadInviteInfo() {
  try {
    const r = await fetch('/api/invite-info'); const d = await r.json();
    if (!d.ok) return;
    inviteRequired = !!d.required;
    const wrap = $('regInviteWrap'); if (wrap) wrap.style.display = inviteRequired ? '' : 'none';
    const tip = $('inviteTip');
    if (tip) {
      if (inviteRequired && !d.available) { tip.textContent = '管理员尚未配置可用的邀请码，请联系管理员'; tip.style.display = ''; }
      else tip.style.display = 'none';
    }
  } catch (e) {}
}

async function doAuth() {
  if ($('authBtn').disabled) return;
  const isReg = document.body.classList.contains('register');
  const username = (isReg ? $('regUser').value : $('loginUser').value).trim();
  const password = isReg ? $('regPass').value : $('loginPass').value;
  const email = isReg ? $('regMail').value.trim() : '';
  const nickname = isReg ? $('regNick').value.trim() : '';
  const inviteCode = isReg ? ($('regInvite').value || '').trim() : '';
  if (!username || !password) return setMsg('请填写用户名和密码', true);
  if (isReg && inviteRequired && !inviteCode) return setMsg('请填写邀请码', true);
  $('authBtn').disabled = true;
  try {
    const r = await fetch(isReg ? '/api/register' : '/api/login', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username, password, email, nickname, deviceId: DEVICE, inviteCode }),
    });
    const d = await r.json();
    if (!d.ok) { setMsg(d.error || '操作失败', true); return; }
    ME = d.user;
    enterApp();
  } catch (e) { setMsg('网络错误，请重试', true); }
  finally { $('authBtn').disabled = false; }
}
let logoutBusy=false;
async function logout() {
  if(logoutBusy)return;
  logoutBusy=true;const btn=document.querySelector('.logout-btn');if(btn)btn.disabled=true;
  try {
    const r=await fetch('/api/logout',{method:'POST'});
    if(r.status!==401){if(!r.ok)throw Error('退出请求失败');const d=await r.json();if(!d.ok)throw Error(d.error||'退出请求失败');}
  }catch(e){logoutBusy=false;if(btn)btn.disabled=false;toast('未能退出登录，请检查网络后重试');return;}
  if(WS){try{WS.close();}catch(e){}}
  location.reload();
}

/* ---------------- 个人中心：昵称 / 密码 ---------------- */
function openProfile() {
  if (!ME) return;
  $('pfUsername').textContent = ME.username;
  $('pfNick').value = ME.nickname || '';
  $('pfOld').value = '';
  $('pfNew').value = '';
  renderPfAvatar();
  renderNotifyUI();
  renderPfLevel();
  refreshMyLevel();
  $('profileModal').classList.add('on');
}
function renderPfAvatar() {
  const el = $('pfAvatar'); if (!el) return;
  const u = avUrlOf(ME && ME.avatar);
  if (u) { el.style.backgroundImage = `url('${u}')`; el.textContent = ''; }
  else { el.style.backgroundImage = ''; el.textContent = '点击上传'; }
}
async function uploadAvatar(file) {
  if (!file) return;
  if (file.size > 2 * 1024 * 1024) return toast('头像需 2MB 以内');
  toast('🖼 正在上传头像…');
  try {
    const fd = new FormData(); fd.append('file', file);
    const r = await fetch('/api/profile/avatar', { method: 'POST', body: fd });
    const d = await r.json();
    if (!d.ok) return toast('❌ ' + (d.error || '上传失败'));
    ME.avatar = d.avatar;
    renderPfAvatar();
    toast('✅ 头像已更新');
    loadUsers();
  } catch (e) { toast('❌ 上传失败'); }
}
function closeProfile() {
  $('profileModal').classList.remove('on');
}
async function saveNickname() {
  const nick = $('pfNick').value.trim();
  if (!nick) return toast('请输入昵称');
  try {
    const r = await fetch('/api/profile', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ nickname: nick }),
    });
    const d = await r.json();
    if (!d.ok) return toast(d.error || '保存失败');
    ME.nickname = nick;
    toast('昵称已更新');
    closeProfile();
    loadUsers();
  } catch (e) { toast('网络错误'); }
}
async function savePassword() {
  const oldP = $('pfOld').value, newP = $('pfNew').value;
  if (!oldP || !newP) return toast('请填写原密码和新密码');
  if (newP.length < 6) return toast('新密码至少 6 位');
  try {
    const r = await fetch('/api/profile', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ oldPassword: oldP, newPassword: newP }),
    });
    const d = await r.json();
    if (!d.ok) return toast(d.error || '修改失败');
    toast('密码已修改，请重新登录');
    setTimeout(() => location.reload(), 1300);
  } catch (e) { toast('网络错误'); }
}

/* ---------------- 搜索聊天记录 ---------------- */
let searchState = { q: '', type: '', senderId: '', from: 0, to: 0 };
let searchTimer = null, searchSeq = 0, searchController = null;
let searchRoom = '', searchMessages = [], searchOffset = 0, searchSnapshot = null, searchHasMore = false, searchBusy = false;

function cancelSearchRequest() {
  clearTimeout(searchTimer);
  searchSeq++;
  if (searchController) searchController.abort();
  searchController = null;
  searchBusy = false;
}
function resetSearchPage() {
  cancelSearchRequest();
  searchMessages = []; searchOffset = 0; searchSnapshot = null; searchHasMore = false;
}
function searchIsOpen() { return $('searchModal').classList.contains('on') && searchRoom === currentRoom; }
function openSearch() {
  resetSearchPage();
  searchRoom = currentRoom;
  searchState = { q: '', type: '', senderId: '', from: 0, to: 0 };
  const kw = $('searchKw');
  kw.value = ''; kw.disabled = false;
  kw.placeholder = '搜索文本消息关键词…';
  $('fileTag').classList.remove('on');
  $('fMedia').classList.remove('on');
  $('fFile').classList.remove('on');
  $('fSender').classList.remove('on');
  $('fDate').classList.remove('on');
  $('senderPicker').classList.add('hidden');
  $('datePicker').classList.add('hidden');
  $('dateFrom').value = '';
  $('dateTo').value = '';
  // 私聊会话：隐藏“群成员”筛选（此时搜索范围=当前私聊）
  const inPm = currentRoom !== 'group';
  $('fSender').style.display = inPm ? 'none' : '';
  $('searchResults').innerHTML = '<div class="search-empty">输入关键词或点筛选按钮开始搜索</div>';
  $('searchModal').classList.add('on');
  updateSearchApplied();
  setTimeout(() => kw.focus(), 60);
}
function closeSearch() { cancelSearchRequest(); $('searchModal').classList.remove('on'); }

function setType(t) {
  searchState.type = (searchState.type === t) ? '' : t;
  $('fMedia').classList.toggle('on', searchState.type === 'media');
  $('fFile').classList.toggle('on', searchState.type === 'file');
  $('fileTag').classList.toggle('on', searchState.type === 'file');
  $('searchKw').placeholder = searchState.type === 'file' ? '输入文件名关键词…' : searchState.type === 'media' ? '图片与视频（不按关键词过滤）' : '搜索消息关键词…';
  $('searchKw').disabled = searchState.type === 'media';
  // Keep the typed keyword as a draft; media search intentionally ignores it.
  runSearch();
}

function toggleSender() {
  const pk = $('senderPicker');
  pk.classList.toggle('hidden');
  updateSearchApplied();
  if (!pk.classList.contains('hidden')) renderSenderPicker();
}
function renderSenderPicker() {
  const map = new Map();
  allUsers.concat(onlineUsers).forEach(u => { if (u && u.id && dn(u)) map.set(String(u.id), u); });
  const picker = $('senderPicker');
  picker.innerHTML = '';
  const row = (id, label) => {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'p-chip' + (searchState.senderId === id ? ' on' : '');
    btn.dataset.sender = id;
    btn.textContent = label;
    picker.appendChild(btn);
  };
  row('', '全部');
  map.forEach((u, id) => row(id, dn(u) + (u.username && u.username !== dn(u) ? ' · ' + u.username : '')));
}
function pickSender(id) {
  searchState.senderId = String(id || '');
  updateSearchApplied();
  renderSenderPicker();
  runSearch();
}
function toggleDate() {
  const dp = $('datePicker');
  dp.classList.toggle('hidden');
  updateSearchApplied();
}

function updateSearchApplied(){
  const bits=[];
  $('fSender').classList.toggle('on',!!searchState.senderId);
  $('fDate').classList.toggle('on',!!(searchState.from||searchState.to));
  $('fSender').setAttribute('aria-expanded',String(!$('senderPicker').classList.contains('hidden')));
  $('fDate').setAttribute('aria-expanded',String(!$('datePicker').classList.contains('hidden')));
  if(searchState.senderId){const u=allUsers.concat(onlineUsers).find(v=>String(v.id)===searchState.senderId);bits.push('成员：'+(u?dn(u):'指定成员'));}
  if(searchState.from||searchState.to)bits.push('日期：'+($('dateFrom').value||'不限')+' 至 '+($('dateTo').value||'不限'));
  if(searchState.type==='media')bits.push('图片与视频（暂不使用关键词）');
  if(searchState.type==='file')bits.push('文件');
  $('searchApplied').hidden=!bits.length;$('searchAppliedText').textContent=bits.join(' · ');
}
$('searchClearFilters').addEventListener('click',()=>{
  searchState.from=0;searchState.to=0;searchState.senderId='';
  $('dateFrom').value='';$('dateTo').value='';$('senderPicker').classList.add('hidden');$('datePicker').classList.add('hidden');
  if(searchState.type)setType(searchState.type);else runSearch();
});
async function runSearch(append = false) {
  if (!searchIsOpen()) return;
  updateSearchApplied();
  if (append && (searchBusy || !searchHasMore)) return;
  if (!append) resetSearchPage();
  const res = $('searchResults');
  const st = { ...searchState };
  if (st.from && st.to && st.from > st.to) {
    res.innerHTML = '<div class="search-empty">开始日期不能晚于结束日期</div>';
    return;
  }
  const p = new URLSearchParams();
  if (st.q && st.type !== 'media') p.set('q', st.q);
  if (st.type) p.set('type', st.type);
  if (st.senderId) p.set('sender_id', st.senderId);
  if (st.from) p.set('frm', st.from);
  if (st.to) p.set('to', st.to);
  p.set('room', searchRoom);
  p.set('limit', '50');
  if (searchOffset) p.set('offset', String(searchOffset));
  if (searchSnapshot != null) p.set('snapshot', String(searchSnapshot));
  const seq = ++searchSeq;
  const controller = new AbortController();
  searchController = controller;
  searchBusy = true;
  if (!append) res.innerHTML = '<div class="search-empty">搜索中…</div>';
  else {
    const btn = res.querySelector('.search-more');
    if (btn) { btn.disabled = true; btn.textContent = '加载中…'; }
  }
  const valid = () => seq === searchSeq && searchIsOpen();
  try {
    const r = await fetch('/api/search?' + p.toString(), { signal: controller.signal });
    const d = await r.json();
    if (!valid()) return;
    if (!r.ok || !d.ok) throw new Error(d.error || d.detail || '搜索失败');
    const ids = new Set(searchMessages.map(x => String(x.id)));
    (d.messages || []).forEach(m => { if (!ids.has(String(m.id))) { ids.add(String(m.id)); searchMessages.push(m); } });
    const next = Number(d.nextOffset) || 0;
    searchHasMore = !!d.hasMore && next > searchOffset;
    searchOffset = next;
    if (d.snapshot != null) searchSnapshot = Number(d.snapshot);
    renderSearchResults(searchMessages, append);
  } catch (e) {
    if (!valid() || e.name === 'AbortError') return;
    if (append) renderSearchResults(searchMessages, true, e.message || '网络错误，请重试');
    else res.textContent = '', res.appendChild(searchMessage(e.message || '网络错误，请重试', true));
  } finally {
    if (seq === searchSeq) { searchBusy = false; searchController = null; }
  }
}
function searchMessage(message, retry) {
  const el = document.createElement('div');
  el.className = 'search-empty';
  el.textContent = message;
  if (retry) {
    const btn = document.createElement('button');
    btn.type = 'button'; btn.className = 'f-btn search-retry'; btn.textContent = '重新搜索';
    btn.onclick = () => runSearch();
    el.appendChild(btn);
  }
  return el;
}
function renderSearchResults(list, append, error) {
  const res = $('searchResults');
  const scroll = append ? res.scrollTop : 0;
  res.innerHTML = '';
  if (!list.length) { res.appendChild(searchMessage('没有找到相关记录', false)); return; }
  list.forEach(m => {
    const el = document.createElement('button');
    el.type = 'button';
    el.className = 'sr-item';
    const preview = m.type === 'text' ? m.content
      : isPlayableVideo(m) || m.type === 'video' ? '🎬 ' + (m.fileName || '视频')
      : m.type === 'file' ? '📎 ' + (m.fileName || '文件')
      : m.type === 'redpacket' ? '🧧 红包' : m.type === 'sticker' ? '表情包' : '🖼 图片';
    const top = document.createElement('div');
    top.className = 'sr-top';
    [['sr-name', m.fromName], ['sr-room', m.roomName], ['sr-time', fmtTime(m.createdAt)]].forEach(([cls, label]) => {
      const span = document.createElement('span'); span.className = cls; span.textContent = label || ''; top.appendChild(span);
    });
    const content = document.createElement('div');
    content.className = 'sr-content'; content.textContent = preview || '';
    el.appendChild(top); el.appendChild(content);
    el.onclick = () => { closeSearch(); jumpToMessage(m); };
    res.appendChild(el);
  });
  if (error) res.appendChild(searchMessage(error, false));
  if (searchHasMore || error) {
    const btn = document.createElement('button');
    btn.type = 'button'; btn.className = 'f-btn search-more'; btn.textContent = error ? '重试加载' : '加载更多';
    btn.onclick = () => runSearch(true);
    res.appendChild(btn);
  } else res.appendChild(searchMessage('共 ' + list.length + ' 条结果', false));
  res.scrollTop = scroll;
}
/* 搜索结果点击：切到对应会话并定位到那条消息 */
function roomPeerOf(m) {
  if (!m || !m.room || m.room === 'group') return null;
  const parts = String(m.room).split(':');
  if (parts.length !== 3) return null;
  const a = Number(parts[1]), b = Number(parts[2]);
  if (!ME || !a || !b) return null;
  return a === ME.id ? b : a;
}
function jumpToMessage(m) {
  if (!m || !m.id) return;
  const peerId = roomPeerOf(m);
  if (m.room !== currentRoom) {
    if (m.room === 'group') openRoom('group', null, null, m.id);
    else openRoom('pm', peerId, m.fromName || '私聊', m.id);
    return;
  }
  // 已在当前会话：能直接找到就定位，否则按这条消息为锚点重新加载附近的一页
  autoStick = false;
  if (!focusMessage(m.id)) loadHistory(currentRoom, m.id);
  else renderChatJumps();
}

$('searchKw').addEventListener('input', e => {
  searchState.q = e.target.value.trim();
  resetSearchPage();
  searchTimer = setTimeout(() => runSearch(), 300);
});
$('dateFrom').addEventListener('change', e => { searchState.from = e.target.value ? new Date(e.target.value + 'T00:00:00').getTime() : 0; runSearch(); });
$('dateTo').addEventListener('change', e => { searchState.to = e.target.value ? new Date(e.target.value + 'T23:59:59.999').getTime() : 0; runSearch(); });
$('senderPicker').addEventListener('click', e => {
  const b = e.target.closest('.p-chip');
  if (b) pickSender(b.dataset.sender || '');
});

/* ---------------- 表情包共享库 ---------------- */
/* 面板是浮层而不是遮罩：选一个发出去后不关，方便连续发多个。
   再点一次表情按钮、或点面板外任意位置才收起。 */
let stickerSort = 'hot';
function openStickers() {
  const m = $('stickerModal');
  if (m.classList.contains('on')) { closeStickers(); return; }
  m.classList.add('on');
  placeStickers();
  if (!$('stickerGrid').dataset.loaded) loadStickers();
}
function closeStickers() { $('stickerModal').classList.remove('on'); }
/* 让面板贴在输入区上方，左右不超出视口 */
function placeStickers() {
  const m = $('stickerModal'), btn = $('stkBtn'), comp = document.querySelector('.composer');
  if (!m || !btn || !comp) return;
  const br = btn.getBoundingClientRect(), cr = comp.getBoundingClientRect();
  const w = Math.min(480, window.innerWidth - 24);
  m.style.width = w + 'px';
  m.style.left = Math.max(12, Math.min(br.left, window.innerWidth - 12 - w)) + 'px';
  m.style.bottom = Math.round(window.innerHeight - cr.top + 6) + 'px';
}
document.addEventListener('click', (e) => {
  const m = $('stickerModal');
  if (!m.classList.contains('on')) return;
  if (e.target.closest('#stickerModal') || e.target.closest('#stkBtn')) return;
  closeStickers();
});
window.addEventListener('resize', () => {
  if ($('stickerModal').classList.contains('on')) placeStickers();
});
function setStickerSort(s) {
  stickerSort = s;
  $('stkHot').classList.toggle('on', s === 'hot');
  $('stkNew').classList.toggle('on', s === 'time');
  loadStickers();
}
async function loadStickers() {
  const g = $('stickerGrid');
  g.innerHTML = '<div class="search-empty">加载中…</div>';
  try {
    const r = await fetch('/api/stickers?sort=' + stickerSort + '&limit=120');
    const d = await r.json();
    if (!d.ok) { g.innerHTML = `<div class="search-empty">${esc(d.error || '加载失败')}</div>`; return; }
    g.dataset.loaded = '1';
    renderStickers(d.stickers || [], d.isAdmin);
  } catch (e) { g.innerHTML = '<div class="search-empty">网络错误</div>'; }
}
function renderStickers(list, isAdmin) {
  const g = $('stickerGrid');
  if (!list.length) { g.innerHTML = '<div class="search-empty">还没有表情包，点上方「＋ 上传」添加</div>'; return; }
  g.innerHTML = '';
  list.forEach(s => {
    const el = document.createElement('div');
    el.className = 'stk-item';
    el.title = `已发送 ${s.sendCount} 次`;
    el.innerHTML = `<img src="${esc(s.url)}" alt="" loading="lazy"><span class="stk-count">${s.sendCount}</span>`;
    el.querySelector('img').onclick = () => sendSticker(s);
    if (isAdmin) {
      const del = document.createElement('button');
      del.className = 'stk-del'; del.textContent = '×'; del.title = '删除表情';
      del.onclick = (e) => { e.stopPropagation(); deleteSticker(s); };
      el.appendChild(del);
    }
    g.appendChild(el);
  });
}
function sendSticker(s) {
  const payload = { type: 'chat', msgType: 'sticker', stickerId: s.id };
  if (currentRoom !== 'group' && currentPeer) payload.to = currentPeer.id;
  queueChatMessage(payload, currentRoom);
}
async function uploadSticker(file) {
  if (file.size > 2 * 1024 * 1024) return toast('❌ 表情包需 2MB 以内');
  toast('⏳ 正在上传表情…');
  const fd = new FormData(); fd.append('file', file);
  try {
    const r = await fetch('/api/stickers', { method: 'POST', body: fd });
    const d = await r.json();
    if (!d.ok) return toast('❌ ' + (d.error || '上传失败'));
    toast(d.dedup ? '该表情已存在，已加入库' : '✅ 表情已上传');
    loadStickers();
  } catch (e) { toast('❌ 上传失败'); }
}
async function deleteSticker(s) {
  if (!confirm('确定删除该表情？将从表情库移除（已发的历史消息不受影响）。')) return;
  try {
    const r = await fetch('/api/stickers/' + s.id, { method: 'DELETE' });
    const d = await r.json();
    if (!d.ok) return toast('❌ ' + (d.error || '删除失败'));
    toast('已删除');
    loadStickers();
  } catch (e) { toast('❌ 删除失败'); }
}
$('stkInput').addEventListener('change', e => {
  const f = e.target.files[0]; e.target.value = '';
  if (f) uploadSticker(f);
});

/* ---------------- 标题提醒：后台收到消息时闪烁 ---------------- */
const BASE_TITLE = document.title;
let titleTimer = null, titleOn = false, bgUnread = 0;
function renderTitle() {
  if (bgUnread > 0 && document.hidden) {
    if (!titleTimer) {
      titleTimer = setInterval(() => {
        titleOn = !titleOn;
        document.title = titleOn ? `【你有 ${bgUnread > 99 ? '99+' : bgUnread} 条新消息】` : BASE_TITLE;
      }, 1000);
    }
  } else {
    if (titleTimer) { clearInterval(titleTimer); titleTimer = null; }
    titleOn = false;
    document.title = BASE_TITLE;
  }
}
function bgBump() { bgUnread++; renderTitle(); }
function bgClear() { if (bgUnread === 0) return; bgUnread = 0; renderTitle(); }
document.addEventListener('visibilitychange', () => { if (document.hidden) renderTitle(); else bgClear(); });
window.addEventListener('focus', bgClear);

/* ================= 页面级系统通知（Windows 横幅） =================
   标签页开着（含最小化、切到别的软件）时，用浏览器原生通知弹 Windows 横幅：
   标题=发送人，正文=消息内容（图片/文件显示 [图片]/[文件]）；3 秒后由页面 close() 收起；
   silent 静音。个人中心可开关与切换「具体内容 / 你有X条新消息」。 */
const NOTIFY_KEY = 'chat_notify_pref';
const NOTIFY_MS = 3000;
let notifyNewCount = 0;                 // 「你有 X 条新消息」计数
let notifySnooze = false;               // 本次会话已选「以后再说」
let naOkFn = null, naNoFn = null;

function notifySupported() { return typeof Notification !== 'undefined'; }
function notifyPerm() { return notifySupported() ? Notification.permission : 'unsupported'; }
function isDesktopUA() { return !/Android|iPhone|iPad|iPod|Windows Phone|Mobile/i.test(navigator.userAgent || ''); }
function notifyPref() {
  try {
    const o = JSON.parse(localStorage.getItem(NOTIFY_KEY) || '{}') || {};
    return { on: o.on !== false, mode: o.mode === 'summary' ? 'summary' : 'detail' };
  } catch (e) { return { on: true, mode: 'detail' }; }
}
function saveNotifyPref(p) { try { localStorage.setItem(NOTIFY_KEY, JSON.stringify(p)); } catch (e) {} }

/* 弹一条系统通知：静音、3 秒后自动收起、点击跳到对应房间 */
function showNotify(title, body, opt) {
  const o = opt || {};
  if (!notifySupported() || Notification.permission !== 'granted') return null;
  if (!notifyPref().on) return null;
  if (!isDesktopUA()) return null;        // 手机浏览器多数不支持 new Notification()
  let n = null;
  try {
    n = new Notification(title, {
      body: body || '', silent: true, requireInteraction: false,
      tag: o.tag || 'chat', data: { url: o.url || '/' },
    });
  } catch (e) { return null; }
  const closeIt = () => { try { n.close(); } catch (e) {} };
  setTimeout(closeIt, NOTIFY_MS);
  if (o.onclick) n.onclick = () => { try { window.focus(); } catch (e) {} try { o.onclick(); } catch (e) {} closeIt(); };
  n.onerror = () => {};
  return n;
}
/* 点通知 → 跳到对应房间 */
function openNotifyTarget(m) {
  if (!m) return;
  if (m.room === 'group') { openRoom('group'); return; }
  const peerId = (ME && m.fromId === ME.id) ? m.toId : m.fromId;
  const u = (onlineUsers || []).find(x => x.id === peerId) || (allUsers || []).find(x => x.id === peerId);
  openRoom('pm', peerId, dn(u) || m.fromName || '');
}
/* 收到新消息时弹通知：自己发的、正在看该房间的不弹 */
function notifyIncoming(m) {
  if (!m || (ME && m.fromId === ME.id)) return;
  if (!notifySupported() || Notification.permission !== 'granted') return;
  const p = notifyPref();
  if (!p.on) return;
  if (m.room === currentRoom && !document.hidden) return;
  notifyNewCount++;
  if (p.mode === 'summary') {
    showNotify('聊天室有新消息', `你有 ${notifyNewCount} 条新消息`, { tag: 'chat-summary', onclick: () => openNotifyTarget(m) });
    return;
  }
  const group = m.room === 'group';
  const atMe = group && mentionHitsMe(m);
  const title = group ? (atMe ? `${m.fromName} 在群聊 @了你` : `${m.fromName} · 群聊`) : `${m.fromName} · 私聊`;
  showNotify(title, previewOf(m, 60), { tag: 'room:' + m.room, onclick: () => openNotifyTarget(m) });
}

/* ---- 权限申请弹窗 ---- */
const NA_GUIDE = '点击浏览器地址右方的铃铛图标按钮，再点击「允许此网站发送通知」以打开通知权限';
function hideNotifyAsk() { const el = $('notifyAsk'); if (el) el.classList.remove('on'); }
/* 提示图：只在真正要显示卡片时才加载（图片较大，避免每次打开页面都下载） */
function ensureNotifyImg() {
  const img = $('naImg'); if (!img) return;
  if (!img.getAttribute('src')) { const s = img.getAttribute('data-src'); if (s) img.setAttribute('src', s); }
}
/* 点提示图 → 用大图查看器放大 */
function enlargeNotifyImg(el) {
  const s = el && (el.getAttribute('src') || el.getAttribute('data-src'));
  if (s) showImg(s);
}
function showNotifyAsk(title, sub, okText, okFn, noText, noFn) {
  const el = $('notifyAsk'); if (!el) return;
  $('naTitle').textContent = title;
  $('naSub').textContent = sub || '';
  ensureNotifyImg();
  naOkFn = okFn || null; naNoFn = noFn || null;
  const ok = $('naOk'), no = $('naNo');
  ok.textContent = okText || '允许通知'; ok.style.display = naOkFn ? '' : 'none';
  if (noText) { no.textContent = noText; no.style.display = ''; } else { no.style.display = 'none'; }
  el.classList.add('on');
}
function requestNotifyPermission() {
  return new Promise(resolve => {
    try {
      const r = Notification.requestPermission(p => resolve(p || Notification.permission));
      if (r && typeof r.then === 'function') r.then(x => resolve(x || Notification.permission)).catch(() => resolve(Notification.permission));
    } catch (e) { resolve(Notification.permission); }
  });
}
function notifyTest() {
  notifyNewCount = 0;
  showNotify('✅ 系统通知已开启', '以后有新消息会像这样提醒（3 秒自动收起 · 无提示音）', { tag: 'chat-test' });
}
/* 打开页面 / 手动开启时申请权限 */
async function askNotifyPermission() {
  if (!notifySupported() || !isDesktopUA()) return hideNotifyAsk();
  if (Notification.permission === 'denied') {
    showNotifyAsk('通知权限已被拒绝', '请点地址栏左侧的 🔒 图标 → 网站设置 → 通知，改为「允许」后刷新页面', '知道了', hideNotifyAsk, '');
    return;
  }
  if (Notification.permission === 'granted') { hideNotifyAsk(); renderNotifyUI(); notifyTest(); return; }
  showNotifyAsk('🔔 打开通知权限', NA_GUIDE, '允许通知', () => askNotifyPermission(), '以后再说');
  const p = await requestNotifyPermission();
  if (notifySnooze) return;                 // 期间点了「以后再说」→ 不再打扰
  renderNotifyUI();
  if (p === 'granted') { hideNotifyAsk(); notifyTest(); }
  else if (p === 'denied') showNotifyAsk('通知权限已被拒绝', '请点地址栏左侧的 🔒 图标 → 网站设置 → 通知，改为「允许」后刷新页面', '知道了', hideNotifyAsk, '');
  else showNotifyAsk('还没有拿到通知权限', NA_GUIDE, '重新申请', () => askNotifyPermission(), '以后再说');
}
function initNotify() {                     // 进app时调用
  renderNotifyUI();
  const p = notifyPref();
  if (!p.on || notifySnooze) return;
  if (!notifySupported() || !isDesktopUA()) return;
  if (Notification.permission === 'default') askNotifyPermission();   // 默认开启：打开页面就申请
}
/* ---- 个人中心里的开关与文案 ---- */
function notifyStateText() {
  if (!notifySupported()) return '当前浏览器不支持系统通知';
  if (!isDesktopUA()) return '手机浏览器多数不支持页面通知，建议用电脑版浏览器';
  const p = notifyPerm();
  if (p === 'granted') return '已授权 · 新消息弹 Windows 横幅，3 秒自动收起，无提示音';
  if (p === 'denied') return '已被浏览器拒绝，请到地址栏左侧站点设置里改为「允许」';
  return '尚未授权，打开右侧开关即可申请权限';
}
function renderNotifyUI() {
  const sw = $('pfNotifySw'); if (!sw) return;
  const p = notifyPref();
  sw.classList.toggle('on', !!p.on);
  const d = $('nfDetail'), s = $('nfSummary');
  if (d && s) { d.classList.toggle('on', p.mode === 'detail'); s.classList.toggle('on', p.mode === 'summary'); }
  const st = $('notifyState'); if (st) st.textContent = notifyStateText();
}
function toggleNotifyPref() {
  const p = notifyPref();
  p.on = !p.on; saveNotifyPref(p); renderNotifyUI();
  notifyNewCount = 0;
  if (!p.on) { hideNotifyAsk(); return toast('已关闭系统通知提醒'); }
  if (!isDesktopUA()) return toast('手机浏览器多数不支持，请在电脑上使用');
  if (notifySupported() && Notification.permission === 'granted') return notifyTest();
  askNotifyPermission();
}
function setNotifyMode(mode) {
  const p = notifyPref();
  p.mode = mode === 'summary' ? 'summary' : 'detail';
  saveNotifyPref(p); renderNotifyUI();
  toast(p.mode === 'summary' ? '通知只显示「你有 X 条新消息」' : '通知显示发送人和消息内容');
}
(function bindNotifyAsk() {
  const ok = $('naOk'), no = $('naNo');
  if (ok) ok.addEventListener('click', () => { const f = naOkFn || hideNotifyAsk; f(); });
  if (no) no.addEventListener('click', () => { notifySnooze = true; const f = naNoFn || hideNotifyAsk; f(); });
})();
window.addEventListener('focus', () => { notifyNewCount = 0; });
document.addEventListener('visibilitychange', () => { if (!document.hidden) notifyNewCount = 0; });

/* ---------------- @提及 ---------------- */
function renderContent(m) {
  let s = esc(m.content || '');
  const ms = Array.isArray(m.mentions) ? m.mentions : [];
  if (ms.length) {
    const names = [];
    ms.forEach(x => {
      if (x === 'all') { names.push('所有人'); return; }
      const u = (onlineUsers || []).find(v => v.id === x) || (allUsers || []).find(v => v.id === x);
      if (u) names.push(dn(u));
    });
    [...new Set(names)].forEach(n => {
      const en = esc('@' + n);
      if (s.indexOf(en) >= 0) s = s.split(en).join(`<span class="mention">${en}</span>`);
    });
  }
  return s.replace(/\n/g, '<br>');
}
function mentionPopOpen() { const p = $('mentionPop'); return !!(p && p.classList.contains('on')); }
function hideMentionPop() { const p = $('mentionPop'); if (p) p.classList.remove('on'); mentionIdx = -1; }
function mentionMembers() {
  const out = [], seen = new Set();
  const add = (u, online) => {
    if (!u || (ME && u.id === ME.id) || seen.has(u.id)) return;
    seen.add(u.id); out.push({ id: u.id, name: dn(u), avatar: u.avatar || '', online: !!online });
  };
  (onlineUsers || []).forEach(u => add(u, true));
  (allUsers || []).forEach(u => add(u, false));
  // 小火人不在 allUsers 时（接口异常）也补进候选，保证群聊里能 @ 到它
  const aiId = getAiId();
  if (aiId && !seen.has(aiId) && !(ME && ME.id === aiId)) out.push({ id: aiId, name: getAiName(), avatar: (AI_INFO && AI_INFO.avatar) || '', online: true });
  out.sort((a, b) => (b.online ? 1 : 0) - (a.online ? 1 : 0) || a.name.localeCompare(b.name, 'zh'));
  return out;
}
function mpRow(name, id, avatar) {
  const el = document.createElement('div');
  el.className = 'mp-item';
  const av = document.createElement('div');
  av.className = 'mp-avwrap';
  av.innerHTML = (id === 'all') ? '<div class="avatar mp-av">@</div>' : avatarHTML(name, avatar, false);
  const nm = document.createElement('div'); nm.className = 'mp-name'; nm.textContent = name;
  el.appendChild(av); el.appendChild(nm);
  el.addEventListener('click', () => insertMention(name, id));
  return el;
}
function showMentionPop(query) {
  const pop = $('mentionPop'); if (!pop) return;
  const q = String(query || '').toLowerCase();
  const members = mentionMembers().filter(u => !q || u.name.toLowerCase().includes(q));
  const allHit = !q || '所有人'.includes(q);
  pop.innerHTML = ''; mentionItems = [];
  if (allHit) { pop.appendChild(mpRow('所有人', 'all', '')); mentionItems.push({ name: '所有人', id: 'all' }); }
  if (members.length) {
    const h = document.createElement('div'); h.className = 'mp-head'; h.textContent = '群成员';
    pop.appendChild(h);
    members.slice(0, 60).forEach(u => { pop.appendChild(mpRow(u.name, u.id, u.avatar)); mentionItems.push({ name: u.name, id: u.id }); });
  } else if (q && !allHit) {
    const e = document.createElement('div'); e.className = 'mp-empty'; e.textContent = '没有匹配的成员';
    pop.appendChild(e);
  }
  mentionIdx = mentionItems.length ? 0 : -1;
  markMentionIdx();
  pop.classList.add('on');
}
function markMentionIdx() {
  const pop = $('mentionPop'); if (!pop) return;
  [...pop.querySelectorAll('.mp-item')].forEach((el, i) => el.classList.toggle('on', i === mentionIdx));
  const cur = pop.querySelector('.mp-item.on');
  if (cur && cur.scrollIntoView) { try { cur.scrollIntoView({ block: 'nearest' }); } catch (e) {} }
}
function moveMention(d) {
  if (!mentionItems.length) return;
  mentionIdx = (mentionIdx + d + mentionItems.length) % mentionItems.length;
  markMentionIdx();
}
function pickMentionAt(i) { const it = mentionItems[i]; if (it) insertMention(it.name, it.id); }
function checkMentionTrigger() {
  const inp = $('input'); if (!inp) return;
  const pos = inp.selectionStart ?? 0;
  const m = /@([^\s@]{0,20})$/.exec(inp.value.slice(0, pos));
  if (!m) return hideMentionPop();
  showMentionPop(m[1]);
}
function insertMention(name, id) {
  const inp = $('input'); if (!inp) return;
  const v = inp.value, pos = inp.selectionStart ?? v.length;
  const m = /@([^\s@]*)$/.exec(v.slice(0, pos));
  const start = m ? pos - m[0].length : pos;
  const text = '@' + name + ' ';
  inp.value = v.slice(0, start) + text + v.slice(pos);
  const caret = start + text.length;
  try { inp.setSelectionRange(caret, caret); } catch (e) {}
  mentionPick.set(name, id);
  hideMentionPop();
  inp.focus();
  inp.style.height = 'auto'; inp.style.height = Math.min(inp.scrollHeight, 110) + 'px';
}
/* 浮动菜单（目前仅用于「撤回」；@某人 改为长按/右键头像直接插入） */
let atMenuShownAt = 0;
const RECALL_MS = 120000;                     // 撤回时限：2 分钟
function showFloatMenu(x, y, actions) {
  const m = $('atMenu'); if (!m || !actions || !actions.length) return;
  m.innerHTML = '';
  actions.forEach(a => {
    const b = document.createElement('button');
    b.className = 'at-menu-btn' + (a.cls ? ' ' + a.cls : '');
    b.textContent = a.label;
    b.addEventListener('click', () => { hideAtMenu(); a.fn(); });
    m.appendChild(b);
  });
  m.style.left = Math.max(6, Math.min(x, window.innerWidth - 160)) + 'px';
  m.style.top = Math.max(6, y - 46) + 'px';
  m.classList.add('on'); atMenuShownAt = Date.now();
}
function hideAtMenu() { const m = $('atMenu'); if (m) m.classList.remove('on'); }

/* ---------------- 撤回消息 ---------------- */
function recallSelfHTML() { return '<div class="recall-line"><span class="recall-tip">你撤回了一条消息</span><span class="recall-edit">重新编辑</span></div>'; }
function recallAdminNote() { return '<div class="recall-tip">用户撤回了以上信息</div>'; }
function recallOtherHTML() { return '<div class="recall-tip">对方撤回了一条消息</div>'; }
function recallMsg(id) {
  if (!WS || WS.readyState !== 1) return toast('连接断开，正在重连…');
  WS.send(JSON.stringify({ type: 'recall', id }));
}
/* 收到撤回事件：就地更新已渲染的那条消息 */
function applyRecall(m) {
  const el = document.querySelector(`#msgs .msg[data-id="${m.id}"]`);
  if (!el || el.dataset.recalled === '1') return;
  el.dataset.recalled = '1';
  const isSelf = ME && Number(el.dataset.fromId) === ME.id;
  const body = el.querySelector('.msg-body'); if (!body) return;
  body.querySelector('.ai-thinking-card')?.remove();
  const inviteCard=body.querySelector('.eat-invite-card');
  if(inviteCard){window.EatInviteCards?.recalled(m.id);inviteCard.replaceWith(document.createTextNode('同行邀请已撤回'));}
  const timeEl = body.querySelector('.msg-time');
  const put = (html) => { if (timeEl) timeEl.insertAdjacentHTML('beforebegin', html); else body.insertAdjacentHTML('afterbegin', html); };
  if (isSelf) {
    [...body.children].forEach(c => { if (c !== timeEl) c.remove(); });
    put(recallSelfHTML());
  } else if (ME && ME.isAdmin) {
    put(recallAdminNote());                        // 管理员：保留原文，仅追加灰字
  } else {
    [...body.children].forEach(c => { if (c !== timeEl) c.remove(); });
    put(recallOtherHTML());
  }
}
/* 点「重新编辑」→ 把撤回的文本放回输入框 */
function insertRecalledText(text) {
  if (!text) return toast('原消息内容不可用');
  const inp = $('input');
  const v = inp.value.replace(/\s*$/, '');
  inp.value = v ? (v + ' ' + text) : text;
  try { inp.setSelectionRange(inp.value.length, inp.value.length); } catch (e) {}
  inp.focus();
  inp.style.height = 'auto'; inp.style.height = Math.min(inp.scrollHeight, 110) + 'px';
}

function enterApp() {
  $('login').style.display = 'none';
  $('app').classList.add('on');
  if (ME.isAdmin) $('adminEntry').style.display = 'flex';
  connectWS();
  loadUnread();
  initNotify();                        // 默认开启：打开页面就申请系统通知权限
  loadUsers();                         // 用户列表（含 isAi）
  initContacts();                      // 小火人配置 + 联系人缓存（备注/置顶），随后刷新列表
  setInterval(loadUsers, 60000);      // 定期刷新用户列表（新注册/离线变化）
  openRoom('group');
  initPoints();                        // 每日签到 + 显示钱包入口（离线模式自动跳过）
  initGacha();                         // 抽卡入口（离线模式自动跳过）
  initRedPacket();                     // 群红包入口（离线模式自动跳过）
}

/* ---------------- WebSocket ---------------- */
function transportReady() { return !!WS && WS.readyState === 1 && wsReady; }
function renderTransportStatus() {
  if (wsAuthExpired) {
    const st = $('chStatus'); st.textContent = '登录已过期，请重新登录';
    return;
  }
  if (!transportReady()) $('chStatus').textContent = wsEverReady ? '连接断开，重连中…' : '连接中…';
}
function refreshRecallCursor() {
  if (recallCursor != null) return;
  // 此接口只用来取得撤回同步游标，不改变现有联系人列表与排序。
  fetch('/api/chat/conversations?limit=1').then(r => r.json()).then(d => {
    if (d.ok && recallCursor == null) recallCursor = Number(d.recallCursor) || 0;
  }).catch(() => {});
}
async function syncRecalls() {
  if (syncingRecalls) return;
  if (recallCursor == null) { refreshRecallCursor(); return; }
  syncingRecalls = true;
  try {
    // 按服务端顺序补拉撤回事件，重复事件通过 applyRecall 的状态保护去重。
    for (;;) {
      const r = await fetch('/api/chat/recalls?since=' + recallCursor + '&limit=200');
      const d = await r.json();
      if (!r.ok || !d.ok) break;
      (d.ids || []).forEach(id => rememberRecall({ id }));
      const next = Number(d.cursor) || 0;
      if (!d.hasMore || next <= recallCursor) { recallCursor = Math.max(next, recallCursor); break; }
      recallCursor = next;
    }
  } catch (_) {} finally { syncingRecalls = false; }
}
function rememberRecall(m) {
  const id = Number(m.id); if (!id) return;
  recentRecalls.add(id);
  if (recentRecalls.size > 2000) recentRecalls.delete(recentRecalls.values().next().value);
  if (!m.room || m.room === currentRoom) applyRecall(m);
}
function recordHigh(m) {
  const id = Number(m.id);
  if (Number.isSafeInteger(id) && id > 0 && m.room) highByRoom.set(m.room, Math.max(id, highByRoom.get(m.room) || 0));
}
async function catchUpRoom() {
  const room = currentRoom, epoch = roomEpoch, socket = WS;
  const valid = () => room === currentRoom && epoch === roomEpoch && socket === WS && wsReady;
  if (!valid()) return;
  // 初始历史加载和实时事件共存时先完成初始页，落库 ID 游标补足断线期间的消息。
  for (let i = 0; i < 50 && historyLoading && valid(); i++) await new Promise(r => setTimeout(r, 100));
  if (!valid()) return;
  if (historyLoading) return;
  let cursor = resumeHigh.get(room) || highByRoom.get(room) || 0;
  if (historyMode) { loadUnread(); return; }
  if (!cursor) { await loadHistory(room); return; }
  try {
    for (;;) {
      const r = await fetch('/api/history?room=' + encodeURIComponent(room) + '&after_id=' + cursor + '&limit=200');
      const d = await r.json();
      if (!valid()) return;
      if (!r.ok || !d.ok || !('nextAfterId' in d)) throw new Error('补收失败');
      const rows = d.messages || [];
      rows.slice().sort(compareChatMessages).forEach(m => {
        recordHigh(m);
        resolvePendingByMessage(m);
        reconcileAiStreams(m);
        insertLiveMessage(m);
      });
      const next = Number(d.nextAfterId) || cursor;
      if (autoStick && document.visibilityState !== 'hidden') scrollBottom();
      if (!d.hasNewer || next <= cursor) break;
      cursor = next;
    }
    if (failedSyncRoom === room) failedSyncRoom = '';
    renderChatJumps(); syncRecalls(); loadUnread();
  } catch (_) {
    if (valid()) { failedSyncRoom = room; renderChatJumps(); toast('消息同步暂未完成，点击重新同步可重试'); }
  }
}
function connectWS() {
  if (wsAuthExpired) return;
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  const socket = new WebSocket(proto + '//' + location.host + '/ws');
  WS = socket; wsReady = false;
  renderTransportStatus();
  socket.onopen = () => {
    if (WS !== socket) return;
    clearInterval(pingTimer);
    pingTimer = setInterval(() => { if (transportReady()) socket.send(JSON.stringify({ type: 'ping' })); }, 25000);
  };
  socket.onmessage = (ev) => {
    if (WS !== socket) return;
    let m; try { m = JSON.parse(ev.data); } catch (_) { return; }
    if (m.type === 'ready') {
      const reconnecting = wsEverReady;
      wsReady = true; wsEverReady = true;
      // Cookie may have changed in another tab. Never reuse a previous account's timeline or pending streams.
      if (ME?.id && Number(ME.id)!==Number(m.userId)) {
        clearAiState(); $('msgs').replaceChildren(); WS=null; socket.close(); location.reload(); return;
      }
      if(aiOwner!==Number(m.userId)){ clearAiState(); aiOwner=Number(m.userId); }
      ME = { ...ME, id: m.userId, username: m.username, nickname: m.nickname };
      updateHead(); loadUnread();
      retryUnconfirmedSends(); // uploads may even have finished before the first ready frame
      if (reconnecting) { catchUpRoom(); syncRecalls(); window.EatInviteCards?.refresh(); }
      else refreshRecallCursor();
      return;
    }
    if (m.type === 'online') { onlineUsers = m.users || []; renderOnline(m); renderTransportStatus(); return; }
    if (m.type === 'read') {
      if (m.room !== currentRoom) return;
      mergeReadState(m);
      if (ME && Number(m.userId) === Number(ME.id)) { recordOwnRead(m.room, m.lastReadId, m.lastReadAt); loadUnread(); }
      updateReadLabels(); return;
    }
    if (m.type === 'eat_invite_update') {
      const id=Number(m.inviteId);
      if(Number.isSafeInteger(id)&&id>0&&m.room===currentRoom) window.EatInviteCards?.refresh(id,m.room);
      return;
    }
    if (m.type === 'chat') { onIncoming(m); return; }
    if (m.type === 'chat_ack') { handleChatAck(m); return; }
    if (m.type === 'chat_error') { handleChatError(m); return; }
    if (m.type === 'ai_stream') { onAiStream(m); return; }
    if (m.type === 'redpacket') { patchRPCard(m.packetId, m.grabbedCount, m.status); return; }
    if (m.type === 'recall') { rememberRecall(m); return; }
    if (m.type === 'recall_fail') { toast(m.reason || '撤回失败'); return; }
  };
  socket.onclose = (ev) => {
    if (WS !== socket) return;
    resumeHigh = new Map(highByRoom);
    wsReady = false;
    clearInterval(pingTimer); clearTimeout(reconnectTimer);
    markSendsDisconnected();
    markAiStreamsDisconnected();
    if (ev && ev.code === 4001) {
      wsAuthExpired = true; renderTransportStatus();
      toast('登录已过期，请退出后重新登录'); return;
    }
    renderTransportStatus();
    reconnectTimer = setTimeout(connectWS, 2500);
  };
  socket.onerror = () => {};
}
/* ---------------- 未读 ---------------- */
function applyUnreadSnapshot(d) {
  if (d.unread) unread = d.unread;
  unreadLoaded = true;
  mentionGroup = !!d.mentionGroup;
  unreadRevision++;
  renderUsers();
  renderChatJumps();
}
async function loadUnread() {
  const seq = ++unreadSeq, revision = unreadRevision;
  try {
    const r = await fetch('/api/unread'); const d = await r.json();
    if (d.ok && seq === unreadSeq && revision === unreadRevision) applyUnreadSnapshot(d);
  } catch (_) {}
}
function unreadOf(room) { return unread[room] || 0; }
function dotHTML(n) { return n > 0 ? '<span class="unread-dot">' + (n > 99 ? '99+' : n) + '</span>' : ''; }

function compareChatMessages(a, b) {
  return (Number(a.createdAt) || 0) - (Number(b.createdAt) || 0) || Number(a.id) - Number(b.id);
}
function recordOwnRead(room, id, ts) {
  const v = { id: Number(id) || 0, createdAt: Number(ts) || 0 };
  const old = ownReadByRoom.get(room);
  if (!old || compareChatMessages(v, old) > 0) ownReadByRoom.set(room, v);
}
function realMessageNodes() {
  return Array.from($('msgs').querySelectorAll('.msg[data-id]')).filter(el => /^\d+$/.test(el.dataset.id));
}
function visibleLastMessage() {
  if (historyLoading || !chatViewUncovered()) return null;
  const box = $('msgs'), bounds = box.getBoundingClientRect();
  let last = null;
  realMessageNodes().forEach(el => {
    const r = el.getBoundingClientRect();
    if (r.bottom <= bounds.top + 1 || r.top >= bounds.bottom - 1) return;
    const v = { id: Number(el.dataset.id), createdAt: Number(el.dataset.createdAt) || 0 };
    if (!last || compareChatMessages(v, last) > 0) last = v;
  });
  return last;
}
function scheduleMarkVisibleRead() {
  clearTimeout(markReadTimer);
  if (unreadPending()) return;
  const room = currentRoom, epoch = roomEpoch;
  markReadTimer = setTimeout(() => {
    if (room !== currentRoom || epoch !== roomEpoch) return;
    const v = visibleLastMessage();
    if (v) markRead(room, v.id, v.createdAt);
  }, 180);
}
async function markRead(room, id, ts) {
  if (!id || readFlights.has(room)) return;
  const old = ownReadByRoom.get(room);
  if (old && compareChatMessages({ id, createdAt: ts }, old) <= 0) return;
  readFlights.add(room);
  const revision = unreadRevision;
  let saved = false;
  try {
    const r = await fetch('/api/read', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ room, lastVisibleMessageId: id }),
    });
    const d = await r.json();
    if (r.ok && d.ok) {
      saved = true;
      recordOwnRead(room, d.lastReadId || id, d.lastReadAt || ts);
      if (revision === unreadRevision) applyUnreadSnapshot(d); else loadUnread();
    }
  } catch (_) {} finally {
    readFlights.delete(room);
    if (saved && room === currentRoom) scheduleMarkVisibleRead();
  }
}
function mergeReadState(s) {
  const old = readState[s.userId];
  if (old && compareChatMessages({ id: old.lastReadId, createdAt: old.lastReadAt }, { id: s.lastReadId, createdAt: s.lastReadAt }) > 0) return;
  readState[s.userId] = { username: s.username, lastReadId: s.lastReadId, lastReadAt: s.lastReadAt || 0 };
}
async function loadReadState(room) {
  const epoch = roomEpoch;
  try {
    const r = await fetch('/api/read-state?room=' + encodeURIComponent(room));
    const d = await r.json();
    if (!r.ok || !d.ok || room !== currentRoom || epoch !== roomEpoch) return;
    (d.states || []).forEach(s => {
      mergeReadState(s);
      if (ME && Number(s.userId) === Number(ME.id)) recordOwnRead(room, s.lastReadId, s.lastReadAt);
    });
    updateReadLabels();
    renderChatJumps();
  } catch (_) {}
}
/* 计算某条消息的已读文案（仅自己发的消息需要）
   按发送时间比较：离线补传的消息 id 更小但时间更新，按 id 会误判已读 */
function readLabelFor(msgId, msgTs) {
  if (!ME) return '';
  const ts = Number(msgTs) || 0;
  const readers = Object.entries(readState)
    .filter(([uid, v]) => Number(uid) !== ME.id &&
      (ts ? compareChatMessages({id:v.lastReadId,createdAt:v.lastReadAt},{id:msgId,createdAt:ts}) >= 0 : (v.lastReadId || 0) >= msgId))
    .map(([, v]) => v.username);
  if (!readers.length) return '';
  return currentRoom === 'group' ? '已读：' + readers.join('，') : '已读';
}
/* 已读状态变化后，刷新当前屏内自己发的消息 */
function updateReadLabels() {
  document.querySelectorAll('#msgs .msg.self').forEach(el => {
    const id = Number(el.dataset.id);
    const span = el.querySelector('.msg-read');
    if (span) span.textContent = readLabelFor(id, Number(el.dataset.createdAt) || 0);
  });
}

/* 拉取全部用户（含离线） */
async function loadUsers() {
  try {
    const r = await fetch('/api/users', { cache: 'no-store' });
    const d = await r.json();
    if (d.ok) {
      allUsers = d.users || [];
      renderUsers();
    } else {
      // 刚通过 autologin 跳转时 cookie 可能还没就绪，3 秒后重试一次；
      // 否则内嵌 WebView2 会一直显示「暂无离线用户」直到 60 秒轮询。
      setTimeout(loadUsers, 3000);
    }
  } catch (e) {
    setTimeout(loadUsers, 3000);
  }
}
function fmtAgo(ts) {
  if (!ts) return '从未登录';
  const s = Math.floor((Date.now() - ts) / 1000);
  if (s < 60) return '刚刚活跃';
  if (s < 3600) return Math.floor(s / 60) + ' 分钟前活跃';
  if (s < 86400) return Math.floor(s / 3600) + ' 小时前活跃';
  if (s < 2592000) return Math.floor(s / 86400) + ' 天前活跃';
  return new Date(ts).toLocaleDateString('zh-CN');
}

/* ---------------- 小火人 / 联系人（备注 · 置顶） ---------------- */
async function loadAiConfig() {
  try {
    const r = await fetch('/api/ai/config'); const d = await r.json();
    if (d && d.ok) AI_INFO = {
      id: Number(d.userId) || 0, name: d.name || '小火人', avatar: d.avatar || '', enabled: !!d.enabled,
      model: d.model || '', modelContextWindow: Number(d.modelContextWindow) || 0, modelMaxOutput: Number(d.modelMaxOutput) || 0,
    };
  } catch (e) {}
}
async function loadContacts() {
  try {
    const r = await fetch('/api/contacts'); const d = await r.json();
    if (d && d.ok) {
      CONTACTS = {
        notes: d.notes || {},
        pinned: Array.isArray(d.pinned) ? d.pinned.map(Number) : [],
        aiId: Number(d.aiId) || 0,
      };
    }
  } catch (e) {}
}
/* 进入应用后：取小火人配置与联系人缓存（备注/置顶）后重绘列表 */
async function initContacts() {
  await Promise.all([loadAiConfig(), loadContacts()]);
  renderUsers();
}
function getAiId() {
  if (AI_INFO && AI_INFO.id) return Number(AI_INFO.id);
  if (CONTACTS && CONTACTS.aiId) return Number(CONTACTS.aiId);
  const u = (allUsers || []).find(x => x.isAi);
  return u ? u.id : 0;
}
function getAiName() {
  const id = getAiId();
  const u = id ? (allUsers || []).find(x => x.id === id) : null;
  return (AI_INFO && AI_INFO.name) || (u && dn(u)) || '小火人';
}
function isAiUser(u) { if (!u) return false; return !!u.isAi || (getAiId() && u.id === getAiId()); }
/* 联系人的原始昵称（不含备注）；用于头像、备注弹窗标题 */
function baseNameForId(id) {
  if (!id) return '该联系人';
  if (id === getAiId()) return getAiName();
  const u = (onlineUsers || []).find(x => x.id === id) || (allUsers || []).find(x => x.id === id);
  if (u && dn(u)) return dn(u);
  if (currentPeer && currentPeer.id === id && currentPeer.username) return currentPeer.username;
  return '该联系人';
}
const noteOf = (id) => (CONTACTS && CONTACTS.notes && CONTACTS.notes[id] != null) ? String(CONTACTS.notes[id]) : '';
/* 显示名：有备注优先显示备注，否则昵称（小火人用 AI_INFO.name） */
function contactName(u) {
  const id = u ? u.id : 0;
  return noteOf(id) || baseNameForId(id);
}
function displayNameForId(id, fallback) {
  const note = noteOf(id);
  if (note) return note;
  const base = baseNameForId(id);
  return base !== '该联系人' ? base : (fallback || '');
}
function aiBadge() { return '<span class="ai-badge">AI</span>'; }
/* 生成一条私聊联系人条目 HTML（在线/离线/小火人通用） */
function contactRowHTML(u, opt) {
  const o = opt || {};
  const isAi = !!o.ai;
  const isOnline = isAi ? true : !!o.online;
  const nm = contactName(u);
  const room = ME ? pmRoom(ME.id, u.id) : '';
  const on = currentPeer && currentPeer.id === u.id;
  const n = unreadOf(room);
  const self = !!o.self;
  let sub;
  const activity = isAi ? '' : (u.activity || '');
  if (isAi) sub = '在线';
  else if (isOnline && activity) sub = activity;
  else if (isOnline) {
    const d = u.devices || [];
    sub = d.length > 1 ? `${d.length} 台设备` : ((d[0] && d[0].ip) ? d[0].ip : '在线');
  } else sub = fmtAgo(u.lastSeen);
  let tail = '';
  if (n > 0) tail = dotHTML(n);
  else if (self) tail = '<span class="self-tag">我</span>';
  else if (!isOnline) tail = '<span class="u-badge gray">离线</span>';
  else if (o.sharedIp) tail = '<span class="u-badge">同IP</span>';
  const cls = 'user-item' + (isOnline ? '' : ' offline') + (on ? ' on' : '') + (isAi ? ' ai-item' : '');
  // Pass only numeric identity; nicknames/notes are data, never inline JavaScript.
  return `<div class="${cls}" data-peer="${Number(u.id)}" onclick="openRoom('pm', ${Number(u.id)}, baseNameForId(${Number(u.id)}))">
    ${avatarHTML(nm, u.avatar, isOnline)}
    <div class="u-meta"><div class="u-name">${isAi ? aiBadge() : ''}${esc(nm)}${isAi ? '' : titleTag(u)}${isAi ? '' : levelBadge(CUR_LV[u.id])}</div><div class="u-sub">${esc(sub)}</div></div>
    ${tail}
  </div>`;
}

/* ---------------- 在线列表 ---------------- */
function renderOnline(snap) {
  if (snap) {
    $('onlineNum').textContent = snap.onlineUsers ?? 0;
    $('deviceNum').textContent = snap.onlineDevices ?? 0;
  }
  if (currentRoom === 'group') {
    const n = (snap?.onlineUsers ?? onlineUsers.length) || 0;
    $('chStatus').innerHTML = `<span class="live">${n} 人在线</span> · 消息实时同步`;
  }
  renderUsers();
}
function renderUsers() {
  const kw = ($('searchInput').value || '').trim().toLowerCase();
  const ipCount = {};
  onlineUsers.forEach(u => u.devices.forEach(d => { if (d.ip) ipCount[d.ip] = (ipCount[d.ip] || 0) + 1; }));
  const onlineIds = new Set(onlineUsers.map(u => u.id));
  // 等级徽章：/api/users 与在线快照任一带 level 即可
  const lvMap = {};
  allUsers.forEach(u => { if (u.level != null) lvMap[u.id] = u.level; });
  onlineUsers.forEach(u => { if (u.level != null) lvMap[u.id] = u.level; });
  if (ME && ME.level != null) lvMap[ME.id] = ME.level;
  CUR_LV = lvMap;

  const aiId = getAiId();
  const pinIds = Array.isArray(CONTACTS.pinned) ? CONTACTS.pinned.map(Number) : [];
  const aiPinned = !!aiId && pinIds.indexOf(aiId) >= 0;
  // /api/users 一定会带 isAi 的那条；万一没有（接口异常）也用配置兜一条，保证小火人始终可见
  let aiUser = aiId ? (allUsers.find(u => u.id === aiId) || null) : null;
  if (aiId && !aiUser) aiUser = { id: aiId, username: getAiName(), nickname: getAiName(), avatar: (AI_INFO && AI_INFO.avatar) || '', isAi: true };

  // ---------- 置顶（排在「群聊大厅」之上）：小火人优先，其余按 pinned 顺序 ----------
  let html = '';
  const pinRows = [];
  if (aiPinned && aiUser) pinRows.push(aiUser);
  pinIds.forEach(id => {
    if (id === aiId) return;
    const u = allUsers.find(x => x.id === id);
    if (u && !pinRows.some(r => r.id === u.id)) pinRows.push(u);
  });
  if (pinRows.length) {
    html += `<div class="sb-group">置顶</div>`;
    pinRows.forEach(u => {
      const snap = onlineUsers.find(x => x.id === u.id);
      const rowUser = snap ? Object.assign({}, u, snap) : u;   // 在线时并入 devices 以显示设备/IP
      html += contactRowHTML(rowUser, { ai: u.id === aiId, online: !!snap });
    });
  }

  // ---------- 群聊大厅 ----------
  html += `<div class="user-item ${currentRoom === 'group' ? 'on' : ''}" onclick="openRoom('group')">
    <div class="avatar" style="background:linear-gradient(135deg,var(--primary),var(--primary-2))">群</div>
    <div class="u-meta"><div class="u-name">群聊大厅</div>
      <div class="u-sub">${mentionGroup ? '<span class="mention-me">[有人@我]</span>' : '所有在线用户'}</div></div>
    ${dotHTML(unreadOf('group')) || `<span class="u-badge">${onlineUsers.length}</span>`}</div>`;

  // ---------- 小火人未置顶：单独一条放在群聊大厅下方（可私聊） ----------
  if (aiUser && !aiPinned) html += contactRowHTML(aiUser, { ai: true, online: true });

  // ---------- 在线用户（排除小火人）----------
  const onlineReal = onlineUsers.filter(u => !isAiUser(u));
  const onlineList = onlineReal.filter(u => !kw || dn(u).toLowerCase().includes(kw) || contactName(u).toLowerCase().includes(kw));
  html += `<div class="sb-group">在线用户 · ${onlineReal.length}</div>`;
  if (!onlineList.length) html += `<div class="empty-tip" style="padding:14px 0;font-size:12.5px">${kw ? '没有匹配的在线用户' : '暂无其他人在线'}</div>`;
  onlineList.forEach(u => {
    const self = !!(ME && u.id === ME.id);
    const sharedIp = u.devices.some(d => d.ip && ipCount[d.ip] > 1);
    html += contactRowHTML(u, { online: true, self: self, sharedIp: sharedIp });
  });

  // ---------- 离线用户（排除小火人）----------
  const offlineList = allUsers.filter(u => !isAiUser(u) && !onlineIds.has(u.id) && (!kw || dn(u).toLowerCase().includes(kw) || contactName(u).toLowerCase().includes(kw)));
  const offlineTotal = allUsers.filter(u => !isAiUser(u) && !onlineIds.has(u.id)).length;
  html += `<div class="sb-group">离线用户 · ${offlineTotal}</div>`;
  if (!offlineList.length) html += `<div class="empty-tip" style="padding:14px 0;font-size:12.5px">${kw ? '没有匹配的离线用户' : '暂无离线用户'}</div>`;
  offlineList.forEach(u => {
    html += contactRowHTML(u, { online: false });
  });

  $('userList').innerHTML = html;
}

/* ---------------- 房间 & 历史（含上滑加载） ---------------- */
// Keep unsent text and selected mentions in page memory, never in shared browser storage.
const roomDrafts = new Map();
function switchDraft(from, to) {
  if (from === to) return;
  const el = $('input');
  if (el.value) roomDrafts.set(from, { text: el.value, start: el.selectionStart, end: el.selectionEnd, mentions: new Map(mentionPick) });
  else roomDrafts.delete(from);
  const saved = roomDrafts.get(to);
  roomDrafts.delete(to); // the editor is the single source of truth for the active room
  el.value = saved ? saved.text : '';
  mentionPick = saved ? saved.mentions : new Map();
  hideMentionPop(); hideAtMenu();
  el.style.height = 'auto';
  if (saved) {
    el.style.height = Math.min(el.scrollHeight,110) + 'px';
    try { el.setSelectionRange(saved.start, saved.end); } catch (_) {}
  }
}
function openRoom(kind, peerId, peerName, anchorId) {
  const previous = currentRoom;
  if (kind === 'group') { currentRoom = 'group'; currentPeer = null; }
  else {
    if (ME && peerId === ME.id) { toast('不能和自己私聊'); return; }
    currentRoom = pmRoom(ME.id, peerId);
    currentPeer = { id: peerId, username: peerName };
  }
  if(previous!==currentRoom) window.EatInviteCards?.close();
  switchDraft(previous, currentRoom);
  if ($('searchModal').classList.contains('on')) closeSearch();
  closeHeadMore();
  readState = {};
  updateHead();
  loadHistory(currentRoom, anchorId);
  renderUsers();
  closeSidebar();
  if (isAiPrivateChat()) loadAiPrivateSettings(true);
}
/* 当前是否在「小火人私聊」界面 */
function isAiPrivateChat() {
  return currentRoom !== 'group' && !!currentPeer && isAiUser(currentPeer);
}
function updateHead() {
  const av = $('chAvatar'), nm = $('chName'), st = $('chStatus');
  if (currentRoom === 'group') {
    av.textContent = '群'; av.style.background = 'linear-gradient(135deg,var(--primary),var(--primary-2))';
    nm.textContent = '群聊大厅';
    st.innerHTML = `<span class="live">${onlineUsers.length} 人在线</span> · 消息实时同步`;
  } else {
    const onU = onlineUsers.find(x => x.id === currentPeer?.id);        // 在线项（含 devices）
    const anyU = onU || allUsers.find(x => x.id === currentPeer?.id);    // 离线项：仅用于取头像
    const uid = currentPeer?.id;
    const uName = (anyU && dn(anyU)) || currentPeer?.username || '?';     // 头像/配色用原始昵称
    const label = displayNameForId(uid, uName);                           // 显示名：备注优先
    const uAv = avUrlOf(anyU && anyU.avatar);
    if (uAv) { av.textContent = ''; av.style.background = ''; av.style.backgroundImage = `url('${uAv}')`; av.classList.add('avatar-pic'); }
    else { av.classList.remove('avatar-pic'); av.style.backgroundImage = ''; av.textContent = initial(uName); av.style.background = colorOf(uName); }
    const isAiPeer = !!uid && uid === getAiId();
    nm.innerHTML = esc(label) + (anyU ? titleTag(anyU) : '') + (anyU && anyU.level != null ? levelBadge(anyU.level) : '');
    st.innerHTML = isAiPeer ? '<span class="live">在线</span> · AI 助手'
      : (onU ? `<span class="live">${esc(onU.activity || '在线')}</span>${onU.activity ? '' : ` · ${esc(onU.devices[0]?.ip || '')}`}` : '对方已离线（消息仍会保存）');
  }
  const aiChat = isAiPrivateChat();
  const cfgBtn = $('aiCfgBtn'); if (cfgBtn) cfgBtn.style.display = aiChat ? 'flex' : 'none';
  const modelBar = $('aiModelBar'); if (modelBar) modelBar.style.display = aiChat ? '' : 'none';
  const quizBtn = $('quizToggleBtn'); if (quizBtn) quizBtn.style.display = aiChat ? '' : 'none';
  if (!aiChat) { closeAiModelMenu(); setInputPlaceholder(false); }
  else if (AI_PRIVATE) { renderAiModelBar(); renderQuizToggle(); }
  updateQuizMsgActions();
  renderTransportStatus();
}
/* anchorId：定位到某条消息（搜索结果点击），加载该消息前后的一页而不是最新一页 */
function updateHistoryBounds() {
  const nodes = realMessageNodes();
  const first = nodes[0], last = nodes[nodes.length - 1];
  oldestId = first ? Number(first.dataset.id) : null;
  oldestTs = first ? Number(first.dataset.createdAt) || 0 : 0;
  newestId = last ? Number(last.dataset.id) : 0;
  newestTs = last ? Number(last.dataset.createdAt) || 0 : 0;
}
function renderHistoryMessages(list) {
  const box = $('msgs');
  box.innerHTML = '';
  const unique = new Map();
  list.forEach(m => unique.set(Number(m.id), m));
  [...unique.values()].sort(compareChatMessages).forEach(m => {
    reconcileAiStreams(m);
    const el = buildMsgEl(m);
    box.appendChild(el);
    if (recentRecalls.has(Number(m.id)) && !m.recalled) applyRecall({ id: m.id });
  });
  if (!unique.size) box.innerHTML = '<div class="empty-tip">' + (currentRoom === 'group' ? '还没有消息，来说第一句吧 👋' : '还没有私聊记录') + '</div>';
  updateHistoryBounds();
  if (!historyMode) { renderPendingMessages(); renderAiStreams(); }
  updateQuizMsgActions();
}
async function loadHistory(room, anchorId) {
  if (room !== currentRoom) return;
  const epoch = ++roomEpoch;
  unreadBatchReset(room);
  if (historyAbort) historyAbort.abort();
  if (pageAbort) pageAbort.abort();
  if (anchorJob) anchorJob.alive = false;
  clearTimeout(markReadTimer);
  const controller = new AbortController(); historyAbort = controller;
  const anchor = Number(anchorId) || 0;
  historyMode = !!anchor; historyLoading = true; autoStick = !anchor;
  hasMore = false; hasNewer = false; loadingMore = false; loadingNewer = false;
  oldestId = null; newestId = 0; liveDuringHistory = new Map();
  $('msgs').innerHTML = '<div class="empty-tip">加载中…</div>';
  msgsPrevScrollTop = 0;
  renderChatJumps();
  const valid = () => room === currentRoom && epoch === roomEpoch;
  loadReadState(room);
  try {
    const url = '/api/history?room=' + encodeURIComponent(room) + '&limit=' + PAGE_SIZE + (anchor ? '&around=' + anchor : '');
    const r = await fetch(url, { signal: controller.signal });
    const d = await r.json();
    if (!valid()) return;
    if (!r.ok || !d.ok) throw new Error(d.error || d.detail || (anchor ? '未找到该消息' : '加载失败'));
    const map = new Map();
    (d.messages || []).forEach(m => { map.set(Number(m.id), m); recordHigh({ ...m, room }); resolvePendingByMessage(m); });
    if (!anchor) liveDuringHistory.forEach((m, id) => map.set(id, m));
    if (anchor) historyMode = true;
    const list = [...map.values()].sort(compareChatMessages);
    hasMore = !!d.hasMore; hasNewer = !!d.hasNewer;
    historyLoading = false;
    renderHistoryMessages(list);
    updateReadLabels();
    if (anchor) {
      autoStick = false;
      const target = Number(d.anchorId) || (anchor > 0 ? anchor : 0);
      if (target && !focusMessage(target)) toast('这条消息已不存在或已被删除');
    } else {
      autoStick = true; scrollBottom();
      setTimeout(() => { if (valid() && autoStick && !historyMode) scrollBottom(); }, 300);
    }
  } catch (e) {
    if (!valid() || e.name === 'AbortError') return;
    $('msgs').innerHTML = '';
    const tip = document.createElement('div'); tip.className = 'empty-tip';
    tip.textContent = e.message || '加载失败';
    const retry = document.createElement('button'); retry.type = 'button'; retry.className = 'f-btn'; retry.textContent = anchor ? '回到最新' : '重试加载';
    retry.onclick = () => loadHistory(room);
    tip.appendChild(retry); $('msgs').appendChild(tip);
  } finally {
    if (valid()) { historyLoading = false; historyAbort = null; renderChatJumps(); scheduleMarkVisibleRead(); }
  }
}
/* 把视口滚到指定消息并闪烁提示；消息不在当前 DOM 里返回 false */
function focusMessage(id) {
  const box = $('msgs');
  const el = box && box.querySelector(`.msg[data-id="${Number(id)}"]`);
  if (!el) return false;
  const epoch = roomEpoch;
  const center = () => {
    if (epoch !== roomEpoch || !el.isConnected) return;
    const r = el.getBoundingClientRect(), br = box.getBoundingClientRect();
    box.scrollTop += (r.top - br.top) - (box.clientHeight - r.height) / 2;
  };
  requestAnimationFrame(center);
  // 图片/视频高度就绪后再校正一次，避免定位偏掉
  setTimeout(center, 260);
  el.classList.remove('flash');
  void el.offsetWidth;
  el.classList.add('flash');
  setTimeout(() => el.classList.remove('flash'), 2200);
  return true;
}

/* 未读新消息批：进房时快照这一批的未读总数，只有往上滑看到的才扣数（往下滑不回退）。
   不用“当前视口可见条数”直接做减法：那会随滚动方向涨回去，还会在视口边界 1px 抖动。
   也不用 DOM 里所有 ownReadByRoom 之后的未读总数：loadMore 后会把上一批历史消息算进来。 */
let unreadLoaded = false;
let unreadBatchSeen = new Set();
let unreadBatchVisible = new Set();
let unreadBatchRoom = '';
let unreadBatchTotal = 0;
let unreadBatchCleared = false;
let msgsPrevScrollTop = 0;

function unreadBatchReset(room) {
  unreadBatchSeen = new Set();
  unreadBatchVisible = new Set();
  unreadBatchRoom = room;
  unreadBatchTotal = unreadOf(room) || 0;
  unreadBatchCleared = false;
  msgsPrevScrollTop = $('msgs') ? $('msgs').scrollTop : 0;
}
function unreadBatchSync() {
  if (unreadBatchRoom !== currentRoom) unreadBatchReset(currentRoom);
  // 这批已经全部看过且服务端也清零了：回收状态，下一条新消息重新算一批。
  if (unreadBatchTotal > 0 && (unreadBatchCleared || unreadBatchSeen.size >= unreadBatchTotal) && (unreadOf(currentRoom) || 0) <= 0) {
    unreadBatchSeen = new Set();
    unreadBatchTotal = 0;
    unreadBatchCleared = false;
    unreadBatchVisible = new Set();
  }
  const before = unreadBatchTotal;
  if (!unreadBatchCleared && unreadBatchTotal <= 0) unreadBatchTotal = unreadOf(currentRoom) || 0;
  if (!unreadBatchCleared && unreadOf(currentRoom) > unreadBatchTotal) unreadBatchTotal = unreadOf(currentRoom);
  if (unreadBatchTotal !== before) unreadBatchVisible = unreadBatchVisibleIds();
}
/* 这一批未读的候选消息（按 DOM 顺序）：只用读游标之后的，并封顶到这一批的 total，
   防止 loadMore 载入的旧消息 / 上一批消息被算进来。 */
function unreadBatchNodes() {
  const box = $('msgs'); if (!box) return [];
  const out = [];
  const rd = ownReadByRoom.get(currentRoom) || null;
  const nodes = box.querySelectorAll('.msg[data-id]');
  for (let i = 0; i < nodes.length; i++) {
    const el = nodes[i];
    if (!/^\d+$/.test(el.dataset.id)) continue;
    if (el.dataset.recalled === '1') continue;
    if (ME && Number(el.dataset.fromId) === Number(ME.id)) continue;
    const v = { id: Number(el.dataset.id), createdAt: Number(el.dataset.createdAt) || 0 };
    if (rd && compareChatMessages(v, rd) <= 0) continue;
    out.push(el);
  }
  if (unreadBatchTotal > 0 && out.length > unreadBatchTotal) return out.slice(out.length - unreadBatchTotal);
  return out;
}
function unreadRemaining() {
  unreadBatchSync();
  if (unreadBatchCleared) return 0;
  return Math.max(0, unreadBatchTotal - unreadBatchSeen.size);
}
function unreadViewStats() {
  const x = unreadRemaining();
  return { total: unreadBatchTotal, visible: unreadBatchSeen.size, x: x, firstVisible: unreadBatchCleared || x <= 0 };
}
function unreadPending() {
  if (!unreadLoaded) return true;
  return !unreadBatchCleared && unreadRemaining() > 0;
}
function chatViewUncovered() {
  return !document.hidden && document.hasFocus() && !document.querySelector('.modal.on, #mask.on, #lightbox.on, #eatInviteDialog[open]');
}
function unreadBatchVisibleIds() {
  const box = $('msgs'); const out = new Set();
  if (!box) return out;
  const br = box.getBoundingClientRect();
  const nodes = unreadBatchNodes();
  for (let i = 0; i < nodes.length; i++) {
    const r = nodes[i].getBoundingClientRect();
    if (r.bottom > br.top + 2 && r.top < br.bottom - 2) out.add(Number(nodes[i].dataset.id));
  }
  return out;
}
/* 只在往上滚时调用：新进入视口的未读消息加入已看集合（同一条只加一次）。 */
function unreadBatchOnScrollUp() {
  if (!chatViewUncovered()) return;
  unreadBatchSync();
  if (unreadBatchCleared || unreadBatchTotal <= 0) return;
  const box = $('msgs'); if (!box) return;
  const br = box.getBoundingClientRect();
  const nodes = unreadBatchNodes();
  if (!nodes.length) return;
  const visible = unreadBatchVisibleIds();
  let added = false;
  for (let i = 0; i < nodes.length; i++) {
    const el = nodes[i], id = Number(el.dataset.id);
    if (unreadBatchSeen.has(id) || !visible.has(id) || unreadBatchVisible.has(id)) continue;
    unreadBatchSeen.add(id); added = true;
  }
  unreadBatchVisible = visible;
  const first = nodes[0];
  if (first && unreadBatchSeen.has(Number(first.dataset.id))) {
    unreadBatchCleared = true;
    clearTimeout(markReadTimer);
    const last = nodes[nodes.length - 1];
    markRead(currentRoom, Number(last.dataset.id), Number(last.dataset.createdAt) || 0);
  }
  if (added) renderChatJumps();
}
/* 用户正贴在底部看到新消息时：这条直接算已看，不弹“1条新消息”，并触发已读上报。 */
function unreadBatchMarkSeen(id) {
  if (!chatViewUncovered()) return;
  unreadBatchSync();
  if (unreadBatchTotal <= 0 || unreadBatchCleared || unreadBatchSeen.has(id)) return;
  const nodes = unreadBatchNodes();
  if (!nodes.some(el => Number(el.dataset.id) === id)) return;
  unreadBatchSeen.add(id);
  const first = nodes[0];
  if (first && unreadBatchSeen.has(Number(first.dataset.id))) {
    unreadBatchCleared = true;
    clearTimeout(markReadTimer);
    const last = nodes[nodes.length - 1];
    markRead(currentRoom, Number(last.dataset.id), Number(last.dataset.createdAt) || 0);
  }
  renderChatJumps();
}
function firstUnreadEl() {
  const box = $('msgs'); if (!box) return null;
  const rd = ownReadByRoom.get(currentRoom) || null;
  const nodes = box.querySelectorAll('.msg[data-id]');
  for (let i = 0; i < nodes.length; i++) {
    const el = nodes[i];
    if (!/^\d+$/.test(el.dataset.id)) continue;
    if (el.dataset.recalled === '1') continue;
    if (ME && Number(el.dataset.fromId) === Number(ME.id)) continue;
    const v = { id: Number(el.dataset.id), createdAt: Number(el.dataset.createdAt) || 0 };
    if (rd && compareChatMessages(v, rd) <= 0) continue;
    return el;
  }
  return null;
}
/* 这一批第一条未读只要已经出现在屏幕里（包括刚进房就只有 1 条未读），整批算看完。 */
function unreadBatchCheckFirstVisible() {
  if (!chatViewUncovered()) return;
  unreadBatchSync();
  if (unreadBatchCleared || unreadBatchTotal <= 0) return;
  const box = $('msgs'); if (!box) return;
  const nodes = unreadBatchNodes();
  if (!nodes.length) return;
  const first = nodes[0];
  const r = first.getBoundingClientRect(), br = box.getBoundingClientRect();
  if (!(r.bottom > br.top + 2 && r.top < br.bottom - 2)) return;
  unreadBatchCleared = true;
  clearTimeout(markReadTimer);
  const last = nodes[nodes.length - 1];
  markRead(currentRoom, Number(last.dataset.id), Number(last.dataset.createdAt) || 0);
}
function renderChatJumps() {
  const btn = $('chatFloatBtn'), txt = $('chatFloatText');
  if (!btn || !txt) return;
  const retrySync = failedSyncRoom === currentRoom && !historyMode;
  let show = false, text = '';
  if (!historyLoading) {
    if (retrySync) { show = true; text = '重新同步消息'; }
    else if (historyMode) { show = true; text = '回到最新'; }
    else {
      unreadBatchCheckFirstVisible();
      const st = unreadViewStats();
      if (st.x > 0 && !st.firstVisible) { show = true; text = (st.x > 99 ? '99+' : st.x) + '条新消息'; }
    }
  }
  btn.classList.toggle('show', show);
  if (show) txt.textContent = text;
}
function jumpLatest() {
  if (!historyMode && failedSyncRoom === currentRoom && transportReady()) { catchUpRoom(); return; }
  if (historyMode || historyLoading) loadHistory(currentRoom);
  else { scrollBottom(); scheduleMarkVisibleRead(); }
}
function jumpFirstUnread() { loadHistory(currentRoom, -1); }
function chatFloatClick() {
  const retrySync = failedSyncRoom === currentRoom && !historyMode;
  if (historyMode || retrySync) { jumpLatest(); return; }
  const el = firstUnreadEl();
  if (el) {
    focusMessage(Number(el.dataset.id));
    renderChatJumps();
    scheduleMarkVisibleRead();
    return;
  }
  jumpFirstUnread();
}

/* 上滑和历史定位后的向下分页均采用 (时间,id) 组合游标。 */
async function loadMore() { return loadHistoryPage(false); }
async function loadNewer() { return loadHistoryPage(true); }
async function loadHistoryPage(forward) {
  if (historyLoading || loadingMore || loadingNewer || (forward ? !hasNewer || !newestId : !hasMore || !oldestId)) return;
  const room = currentRoom, epoch = roomEpoch;
  const valid = () => room === currentRoom && epoch === roomEpoch;
  if (forward) loadingNewer = true; else loadingMore = true;
  renderChatJumps();
  const box = $('msgs'), tip = document.createElement('div');
  tip.className = 'load-more-tip'; tip.textContent = forward ? '正在加载更新的消息…' : '正在加载更早的消息…';
  if (forward) box.appendChild(tip); else box.insertBefore(tip, box.firstChild);
  const dir = forward ? 'after' : 'before';
  const id = forward ? newestId : oldestId, ts = forward ? newestTs : oldestTs;
  const controller = new AbortController(); pageAbort = controller;
  try {
    const r = await fetch('/api/history?room=' + encodeURIComponent(room) + '&' + dir + '=' + id + '&' + dir + '_ts=' + ts + '&limit=' + PAGE_SIZE, { signal: controller.signal });
    const d = await r.json();
    if (!valid()) return;
    if (!r.ok || !d.ok) throw new Error(d.error || '加载失败');
    const anchor = pickAnchor(box);
    tip.remove();
    const seen = new Set(realMessageNodes().map(el => Number(el.dataset.id)));
    const frag = document.createDocumentFragment();
    const inserted = [];
    (d.messages || []).slice().sort(compareChatMessages).forEach(m => {
      recordHigh({ ...m, room }); resolvePendingByMessage(m);
      if (seen.has(Number(m.id))) return;
      seen.add(Number(m.id));
      const el = buildMsgEl(m); el.classList.add('msg-in');
      frag.appendChild(el); inserted.push(m);
    });
    if (forward) box.appendChild(frag); else box.insertBefore(frag, box.firstChild);
    if (anchor && !forward) holdAnchor(box, anchor, { querySelectorAll: () => inserted.flatMap(m => Array.from(box.querySelectorAll('.msg[data-id="' + Number(m.id) + '"] img,.msg[data-id="' + Number(m.id) + '"] video'))) });
    inserted.forEach(m => { if (recentRecalls.has(Number(m.id)) && !m.recalled) applyRecall({ id: m.id }); });
    updateHistoryBounds();
    if (forward) { hasNewer = !!d.hasNewer && (d.messages || []).length > 0; }
    else { hasMore = !!d.hasMore && (d.messages || []).length > 0; }
    updateReadLabels();
  } catch (e) {
    if (valid() && e.name !== 'AbortError') toast(e.message || '消息加载失败，请重试');
  } finally {
    tip.remove();
    if (valid()) { loadingMore = false; loadingNewer = false; pageAbort = null; renderChatJumps(); scheduleMarkVisibleRead(); }
  }
}
/* ---------------- 消息渲染 ---------------- */
/* 可直接内嵌播放的视频：按扩展名判断，兼容旧消息（以前视频存在 type=file 里） */
const VIDEO_EXT = ['.mp4', '.webm', '.ogv', '.ogg', '.m4v', '.mov'];
function isPlayableVideo(m) {
  if (!m || !m.filePath) return false;
  const t = m.msgType || m.type || '';
  if (t === 'sticker') return false;
  if (t === 'video') return true;
  const p = String(m.filePath).split('?')[0].toLowerCase();
  return VIDEO_EXT.some(x => p.endsWith(x));
}
function quizActionsHTML(m, isSelf, mtype) {
  if (isSelf || m.recalled || mtype !== 'text' || !m.content) return '';
  const id = Number(m.id) || 0;
  const aiId = getAiId();
  if (!id || !aiId || Number(m.fromId) !== aiId) return '';
  return `<div class="quiz-msg-actions" data-msg-id="${id}">
        <button type="button" class="quiz-msg-btn" title="简写这条回复" onclick="quizMsgAction(event, ${id}, 'shorten')">缩</button>
        <button type="button" class="quiz-msg-btn quiz-msg-refresh" title="让 AI 重新回答" aria-label="重新回答" onclick="quizMsgAction(event, ${id}, 'regenerate')"><svg viewBox="0 0 24 24" width="14" height="14" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><polyline points="21 3 21 9 15 9"/></svg></button>
      </div>`;
}
function updateQuizMsgActions() {
  const box = $('msgs');
  if (!box) return;
  box.classList.toggle('quiz-mode', !!(isAiPrivateChat() && AI_PRIVATE && AI_PRIVATE.quizMode));
}
async function quizMsgAction(ev, msgId, action) {
  if (ev) { ev.preventDefault(); ev.stopPropagation(); }
  const btn = ev && ev.currentTarget;
  if (btn && btn.disabled) return;
  if (btn) btn.disabled = true;
  try {
    const r = await fetch('/api/ai/quiz/action', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ action, messageId: Number(msgId) }),
    });
    const d = await r.json();
    if (!r.ok || !d.ok) {
      toast((action === 'shorten' ? '简写失败：' : '重新回答失败：') + (d.detail || d.error || '未知错误'));
    }
  } catch (e) { toast('请求失败'); }
  finally { if (btn) setTimeout(() => { btn.disabled = false; }, 800); }
}
function buildMsgEl(m) {
  const isSelf = ME && m.fromId === ME.id;
  const showName = currentRoom === 'group' && !isSelf;
  const time = fmtTime(m.createdAt || Date.now());
  // 兼容两种来源：历史消息用 m.type，WebSocket 实时推送用 m.msgType
  const mtype = m.msgType || m.type || 'text';
  const eid = Number(m.eatInviteId);
  const hasInvite = !m.recalled && !!window.EatInviteCards && Number.isSafeInteger(eid) && eid>0;
  let inner = '';
  if(hasInvite){
    inner='<button type="button" class="eat-invite-card"><span class="eat-invite-eyebrow">同行邀请</span><strong class="eat-invite-name">'+esc(m.content||'同行邀请')+'</strong><span class="eat-invite-info">查看邀请</span></button>';
  } else if (isPlayableVideo(m)) {
    // 只渲染封面卡：点击前不发任何视频请求，40MB 的视频不会拖慢首屏（见 loadVideo）
    const vname = esc(m.fileName || '视频'), vsize = fmtSize(m.fileSize);
    inner = `<div class="bubble video-card" data-src="${esc(m.filePath)}" role="button" tabindex="0"
      title="点击加载视频" onclick="loadVideo(this)"
      onkeydown="if(event.key==='Enter'||event.key===' '){event.preventDefault();loadVideo(this)}">
      <span class="video-play">▶</span>
      <span class="video-meta">${vname}${vsize ? ' · ' + vsize : ''}</span>
    </div>`;
  } else if (mtype === 'image' && m.filePath) {
    const preview = m.fileThumb || m.filePath;
    inner = `<div class="bubble" style="padding:6px"><img src="${esc(preview)}" alt="" loading="lazy"
      style="min-width:80px;min-height:80px;background:rgba(127,127,127,.12)"
      onload="onImgLoad()" onerror="if(this.dataset.full){this.onerror=null}else{this.dataset.full=1;this.src='${esc(m.filePath)}'}"
      onclick="showImg('${esc(m.filePath)}')"></div>`;
  } else if (mtype === 'sticker' && m.filePath) {
    inner = `<div class="sticker-bubble"><img src="${esc(m.filePath)}" alt="" loading="lazy" onload="onImgLoad()"></div>`;
  } else if (mtype === 'file' && m.filePath) {
    inner = `<a class="bubble file-bubble" href="${esc(m.filePath)}" download="${esc(m.fileName || '')}" target="_blank">
      <div class="file-ico"><svg viewBox="0 0 24 24"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8l-6-6zm-1 7V3.5L18.5 9H13z"/></svg></div>
      <div><div class="file-name">${esc(m.fileName || '文件')}</div><div class="file-size">${fmtSize(m.fileSize)}</div></div></a>`;
  } else if (mtype === 'redpacket') {
    inner = rpCardHTML(m);
  } else {
    inner = `<div class="bubble">${renderContent(m)}</div>`;
  }
  if (m.recalled) {                                  // 撤回后按角色渲染
    if (isSelf) inner = recallSelfHTML();
    else if (ME && ME.isAdmin) inner = inner + recallAdminNote();
    else inner = recallOtherHTML();
  }
  const el = document.createElement('div');
  el.className = 'msg ' + (isSelf ? 'self' : 'other');
  el.dataset.id = m.id;
  el.dataset.fromId = m.fromId;
  el.dataset.fromName = m.fromName || '';
  el.dataset.createdAt = m.createdAt || 0;
  if (m.recalled) el.dataset.recalled = '1';
  if (isSelf && m.content) el.dataset.content = m.content;   // 供「重新编辑」取用
  el.innerHTML = `
    ${avatarHTML(m.fromName || '?', m.fromAvatar)}
    <div class="msg-body">
      ${showName ? `<div class="msg-sender">${esc(m.fromName)}${titleTagOfId(m.fromId)}${levelBadge(m.fromLevel)}</div>` : ''}
      ${inner}
      ${quizActionsHTML(m, isSelf, mtype)}
      <div class="msg-time">${time}${isSelf ? `<span class="msg-read">${readLabelFor(m.id, m.createdAt)}</span>` : ''}</div>
    </div>`;
  if(!m.recalled && mtype==='text' && !hasInvite && window.AiThinking){
    const thinking=AiThinking.normalize(m.thinking),room=m.room||currentRoom;
    if(thinking)AiThinking.render(el.querySelector('.bubble'),{thinking,key:AiThinking.messageKey(ME?.id,room,m.id),room,live:false});
  }
  if(hasInvite) window.EatInviteCards.bind(el.querySelector('.eat-invite-card'),m);
  return el;
}
function scrollBottom() { const b = $('msgs'); b.scrollTop = b.scrollHeight; autoStick = true; if (unreadBatchRoom === currentRoom) unreadBatchVisible = unreadBatchVisibleIds(); renderChatJumps(); scheduleMarkVisibleRead(); }
function showImg(src) { $('lightboxImg').src = src; $('lightbox').classList.add('on'); }
/* 图片加载完高度变化：如果用户本来就贴在底部，跟着保持在底部 */
function onImgLoad() { if (autoStick && !historyMode) scrollBottom(); else scheduleMarkVisibleRead(); }

/* ---------------- 视频按需加载 ----------------
   进页面只渲染封面卡，点击后才把 src 挂到 <video> 上。
   40MB 的视频不会再在打开聊天室时被浏览器预取，首屏带宽留给头像和最近几条消息。 */
function loadVideo(card) {
  if (!card || card.dataset.loading === '1') return;
  card.dataset.loading = '1';
  const wrap = document.createElement('div');
  wrap.className = 'bubble';
  wrap.style.padding = '6px';
  const v = document.createElement('video');
  v.className = 'bubble-video';
  v.controls = true;
  v.playsInline = true;
  v.preload = 'auto';
  v.src = card.dataset.src || '';
  v.onloadedmetadata = onImgLoad;
  wrap.appendChild(v);
  card.replaceWith(wrap);
  v.play().catch(() => {});
}

/* ---------------- 上滑加载的锚点校正 ----------------
   只按 scrollHeight 差值补位置不够：插入的历史消息里图片/视频没有预留高度，
   等它们晚一步加载完，上方内容变高，正在看的那条就被推走了。
   这里记住「视口第一条消息」相对列表顶部的位置，插入后按它的实际屏幕位置还原；
   新插入的媒体每加载完一次再校一次，用户自己滚动就立即放手。 */
let anchorJob = null;
let programmaticScrollAt = 0;

function pickAnchor(box) {
  const boxTop = box.getBoundingClientRect().top;
  const el = Array.from(box.querySelectorAll('.msg'))
    .find(n => n.getBoundingClientRect().bottom > boxTop + 1);
  return el ? { el, top: el.getBoundingClientRect().top - boxTop } : null;
}

function holdAnchor(box, anchor, frag) {
  if (anchorJob) { anchorJob.alive = false; clearTimeout(anchorJob.timer); }
  const job = { box, el: anchor.el, top: anchor.top, alive: true, timer: 0 };
  anchorJob = job;
  const apply = () => {
    if (!job.alive || !job.el.isConnected) return;
    const delta = (job.el.getBoundingClientRect().top - box.getBoundingClientRect().top) - job.top;
    if (!delta) return;
    programmaticScrollAt = performance.now();
    box.scrollTop += delta;
  };
  apply();
  frag.querySelectorAll('img, video').forEach(x => {
    x.addEventListener('load', apply, { once: true });
    x.addEventListener('loadedmetadata', apply, { once: true });
  });
  /* 媒体一般在几百毫秒内就绪；窗口过后不再干预，避免影响后续正常浏览 */
  job.timer = setTimeout(() => { job.alive = false; }, 1500);
}

/* 实时消息预览文案：历史消息用 type，WS 推送用 msgType（原来只看 type 导致一律显示「[文件]」）
   max：文本截断长度，默认 18（toast 用），系统通知传 60 */
function previewOf(m, max) {
  const t = m.msgType || m.type || 'text';
  const n = Number(max) > 0 ? Number(max) : 18;
  if (t === 'image') return '[图片]';
  if (t === 'video') return '[视频]';
  if (t === 'sticker') return '[表情]';
  if (t === 'file') return isPlayableVideo(m) ? '[视频]' : '[文件]';   // 旧消息：视频存在 file 里
  if (t === 'redpacket') return '[红包]';
  return String(m.content || '').slice(0, n);
}
/* 这条群消息是否 @了我（含 @所有人） */
function mentionHitsMe(m) {
  const ms = Array.isArray(m.mentions) ? m.mentions : [];
  return ms.some(x => x === 'all' || (ME && Number(x) === ME.id));
}
/* ---------------- 小火人流式回复 ---------------- */
function removeAiStream(id) {
  const rec=aiStreams.get(id);
  if(rec?.el)rec.el.remove();
  aiStreams.delete(id);
}
const finishedAiStreams=new Set();
let aiPaintTimer=0, aiPaintTime=0, aiOwner=0;
function clearAiState() {
  aiStreams.forEach((_,sid)=>removeAiStream(sid));
  aiCompressions.forEach(r=>r.el?.remove()); aiCompressions.clear();
  finishedAiStreams.clear(); window.AiThinking?.reset();
  clearTimeout(aiPaintTimer); aiPaintTimer=0;
}
function markAiStreamsDisconnected() {
  aiStreams.forEach(rec=>{rec.interrupted=true;});
  aiCompressions.clear();
  $('msgs').querySelectorAll('.ai-compress-hint').forEach(el=>el.remove());
  if(!historyMode&&!historyLoading)renderAiStreams();
}
function reconcileAiStreams(m) {
  const room=m.room || currentRoom;
  if(m.streamId){
    window.AiThinking?.transfer(ME?.id,room,m.streamId,m.id);
    removeAiStream(m.streamId);
    finishedAiStreams.add(m.streamId);
    if(finishedAiStreams.size>1000)finishedAiStreams.delete(finishedAiStreams.values().next().value);
    return;
  }
  // 旧网关的历史没有 streamId，只用兼容路径处理旧的纯正文流，不能靠相同前缀猜测摘要所属消息。
  aiStreams.forEach((rec,sid)=>{
    if(!rec.thinking && rec.interrupted && rec.room===room && Number(rec.start.fromId)===Number(m.fromId)
        && Number(m.createdAt)>=Number(rec.start.createdAt) && rec.text && String(m.content||'').startsWith(rec.text)) removeAiStream(sid);
  });
}
function scheduleAiPaint(timer=false) {
  if(document.hidden || historyMode || historyLoading) return;
  const delay=timer?1000:Math.max(0,90-(performance.now()-aiPaintTime));
  // A new frame must not wait for the idle 1-second elapsed-time tick.
  if(aiPaintTimer && performance.now()+delay>=aiPaintTimerDue) return;
  clearTimeout(aiPaintTimer);
  aiPaintTimerDue=performance.now()+delay;
  aiPaintTimer=setTimeout(()=>{
    aiPaintTimer=0;
    if(document.hidden || historyMode || historyLoading)return;
    aiPaintTime=performance.now();
    const stick=autoStick;
    const box=$('msgs');
    // Only run an anchor lookup while reading older messages with an active visible stream.
    let anchor=null;
    if(!stick&&!timer&&box && box.querySelector('.streaming'))anchor=pickAnchor(box);
    const painted=renderAiStreams();
    if(painted&&stick&&!timer)scrollBottom();
    else if(anchor?.el.isConnected){
      const offset=anchor.el.getBoundingClientRect().top-box.getBoundingClientRect().top-anchor.top;
      if(Math.abs(offset)>1){programmaticScrollAt=performance.now();box.scrollTop+=offset;}
    }
  },delay);
}
let aiPaintTimerDue=0;
document.addEventListener('visibilitychange',()=>{if(!document.hidden)scheduleAiPaint();});
function renderAiStreams() {
  if(historyMode||historyLoading||document.hidden)return false;
  const box=$('msgs');
  let visible=false,running=false;
  aiCompressions.forEach(rec=>{
    if(rec.room!==currentRoom)return;
    if(!rec.el||!rec.el.isConnected){
      rec.el=document.createElement('div'); rec.el.className='ai-compress-hint';
      rec.el.textContent='（小火人正在整理上下文…）'; box.appendChild(rec.el); visible=true;
    }
  });
  aiStreams.forEach((rec,sid)=>{
    if(rec.room!==currentRoom || Number(ME?.id)!==rec.owner)return;
    visible=true;
    if(!rec.el||!rec.el.isConnected){
      box.querySelector('.empty-tip')?.remove();
      const m=rec.start;
      rec.el=buildMsgEl({id:'stream-'+sid,fromId:m.fromId,fromName:m.fromName||getAiName(),
        fromAvatar:m.fromAvatar||(AI_INFO&&AI_INFO.avatar)||'',msgType:'text',content:'',createdAt:m.createdAt||Date.now()});
      rec.el.classList.add('streaming');rec.el.dataset.streamId=sid;
      const b=rec.el.querySelector('.bubble');
      rec.answer=document.createElement('div');rec.answer.className='ai-stream-answer';
      rec.answerNode=document.createTextNode('');rec.answer.append(rec.answerNode);b.append(rec.answer);
      rec.statusEl=document.createElement('div');rec.statusEl.className='stream-status';b.append(rec.statusEl);
      box.appendChild(rec.el); rec.prevAnswer=null;
    }
    const t=rec.thinking;
    const bodyText=rec.text||rec.error||(t?.text?'':'正在思考…');
    if(rec.prevAnswer!==bodyText){
      if(rec.prevAnswer && bodyText.startsWith(rec.prevAnswer))rec.answerNode.appendData(bodyText.slice(rec.prevAnswer.length));
      else rec.answerNode.data=bodyText;
      rec.prevAnswer=bodyText;rec.answer.hidden=!bodyText;
      rec.answer.classList.toggle('stream-thinking',!rec.text&&!rec.error);
    }
    const stateText=rec.interrupted?'连接中断，最终回复待同步':(rec.error?'回复异常，等待服务器结果':'');
    if(rec.statusEl.textContent!==stateText)rec.statusEl.textContent=stateText;
    rec.statusEl.hidden=!stateText;
    if(t?.text){
      window.AiThinking?.render(rec.el.querySelector('.bubble'),{thinking:t,key:window.AiThinking.streamKey(rec.owner,rec.room,sid),
        live:true,room:rec.room,disconnected:rec.interrupted,elapsedMs:rec.baseMs+Math.max(0,performance.now()-rec.clock)});
      if(t.status==='streaming'&&!rec.interrupted)running=true;
    }else window.AiThinking?.render(rec.el.querySelector('.bubble'),null);
  });
  if(running)scheduleAiPaint(true);
  return visible;
}
function onAiStream(m) {
  const sid=m.streamId, owner=Number(ME?.id);
  if(!owner || typeof sid!=='string' || !sid || sid.length>160) return;
  if(aiOwner!==owner){clearAiState();aiOwner=owner;}
  if(finishedAiStreams.has(sid))return;
  const visibleRoom=room=>room==='group'||(/^pm:\d+:\d+$/.test(room||'') && room.split(':').slice(1).some(v=>Number(v)===owner));
  if(m.phase==='compress'){
    if(!visibleRoom(m.room))return;
    if(m.stage==='start')aiCompressions.set(sid,{room:m.room,el:null});
    else{aiCompressions.get(sid)?.el?.remove();aiCompressions.delete(sid);}
    if(m.room===currentRoom)scheduleAiPaint();
    return;
  }
  let rec=aiStreams.get(sid);
  const seq=Number(m.seq)||0;
  if(rec && seq && seq<=rec.seq && !(m.phase==='snapshot' && seq===rec.seq && rec.interrupted))return;
  if(m.phase==='start' || m.phase==='snapshot'){
    if(!visibleRoom(m.room)||!Number(m.fromId)||(rec&&rec.room!==m.room))return;
    if(m.room!=='group' && (m.room!==pmRoom(owner,Number(m.fromId)) || (m.toId!=null && Number(m.toId)!==owner)))return;
    if(m.room==='group' && m.toId!=null)return;
    if(!rec){
      rec={room:m.room,owner,start:m,text:'',error:'',thinking:null,el:null,interrupted:false,clock:performance.now(),baseMs:0,seq:0};
      aiStreams.set(sid,rec);
      if(aiStreams.size>100)removeAiStream(aiStreams.keys().next().value);
    }else if(m.phase==='start') return;
    if(m.phase==='snapshot'){
      rec.text=typeof m.text==='string'?m.text:'';
      rec.thinking=window.AiThinking?.normalize(m.thinking);
      rec.clock=performance.now();rec.baseMs=rec.thinking?.durationMs||0;rec.interrupted=false;
      rec.error=typeof m.error==='string'?m.error:'';
    }
  }else{
    if(!rec||rec.owner!==owner||(m.room && rec.room!==m.room))return;
    const elapsed=()=>rec.baseMs+Math.max(0,performance.now()-rec.clock);
    if(m.phase==='thinking'){
      rec.thinking=window.AiThinking?.append(rec.thinking,m.text);
      if(rec.thinking&&m.truncated)rec.thinking.truncated=true;
      if(Number.isFinite(m.durationMs)&&m.durationMs>=0){rec.baseMs=m.durationMs;rec.clock=performance.now();}
      rec.interrupted=false;
    }else if(m.phase==='thinking_end'){
      if(rec.thinking){
        rec.thinking.status=m.status==='interrupted'?'interrupted':'completed';
        rec.thinking.durationMs=Number.isFinite(m.durationMs)?Math.max(0,m.durationMs):elapsed();
        rec.thinking.truncated ||= !!m.truncated;
      }
    }else if(m.phase==='delta' || m.phase==='error'){
      if(rec.thinking?.status==='streaming'){
        rec.thinking.status=m.phase==='error'?'interrupted':'completed';rec.thinking.durationMs=elapsed();
      }
      if(m.phase==='delta'){rec.text+=typeof m.text==='string'?m.text:'';rec.interrupted=false;}
      else rec.error=typeof m.text==='string'?m.text:'回复失败';
    }else if(m.phase==='discard'){
      removeAiStream(sid);finishedAiStreams.add(sid);
      if(finishedAiStreams.size>1000)finishedAiStreams.delete(finishedAiStreams.values().next().value);
      if(rec.room===currentRoom)toast('这条回复未能保存，请重试');
      return;
    }else return;
  }
  if(seq>rec.seq)rec.seq=seq;
  if(rec.room===currentRoom)scheduleAiPaint();
}
/* ---------------- 小火人私聊：设置 / 模型与推理等级 ---------------- */
function fmtNum(n) { return Number(n || 0).toLocaleString('en-US'); }
function fmtWhen(ts) {
  if (!ts) return '';
  const d = new Date(Number(ts)), p = x => String(x).padStart(2, '0');
  return `${d.getMonth() + 1}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}
function aiEffortLabel(v) {
  const list = (AI_PRIVATE && AI_PRIVATE.efforts) || [];
  const hit = list.find(x => (x.value || '') === (v || ''));
  return hit ? hit.label : (v || '默认');
}
/* ---------------- 推理等级滑块样式（来自 HanaAyane/dsh-reasoning-effort） ---------------- */
const EFFORT_STYLE_LABELS = {
  deepseek: '大肥鱼', 'deepseek-winter': '大肥鱼·冬装', openai: 'GPT龙娘', claude: 'Claude娘',
  gemini: 'Gemini哈基咪', grok: 'Grok大小姐', kimi: 'Kimi娘', glm: 'GLM小Z狐', qwen: 'Qwen娘', minimax: 'MiniMax海螺娘'
};
const EFFORT_STYLE_IDS = ['deepseek', 'deepseek-winter', 'openai', 'claude', 'gemini', 'grok', 'kimi', 'glm', 'qwen', 'minimax'];
function effortFamilyForModel(model) {
  const tokens = String(model || '').toLowerCase().match(/[a-z0-9]+|[\u4e00-\u9fff]+/g) || [];
  for (let i = 0; i < tokens.length; i++) {
    const t = tokens[i];
    if (/^deepseek\d*$/.test(t) || t === '深度求索') return 'deepseek';
    if (/^(?:openai|chatgpt|gpt\d*|codex|o[134])$/.test(t)) return 'openai';
    if (/^(?:anthropic|claude\d*)$/.test(t)) return 'claude';
    if (/^(?:gemini\d*|gemma\d*)$/.test(t)) return 'gemini';
    if (/^(?:grok\d*|xai)$/.test(t)) return 'grok';
    if (/^(?:kimi\d*|moonshot(?:ai)?)$/.test(t)) return 'kimi';
    if (/^(?:glm\d*|chatglm\d*|zhipu(?:ai)?)$/.test(t) || t === '智谱') return 'glm';
    if (/^(?:qwen\d*|qwq|tongyi)$/.test(t) || t === '通义千问' || t === '千问') return 'qwen';
    if (/^(?:minimax|hailuo|abab\d*)$/.test(t) || t === '海螺') return 'minimax';
  }
  return '';
}
function effortStyleForModel(model) {
  const map = (AI_PRIVATE && AI_PRIVATE.effortStyles) || {};
  let pick = map[model];
  if (pick == null) {
    const low = String(model || '').toLowerCase();
    for (const k in map) if (String(k).toLowerCase() === low) { pick = map[k]; break; }
  }
  if (pick === 'off') return { runner: 'off', family: 'deepseek' };
  if (pick && EFFORT_STYLE_IDS.indexOf(pick) >= 0) {
    return { runner: pick, family: pick === 'deepseek-winter' ? 'deepseek' : pick };
  }
  const fam = effortFamilyForModel(model);
  if (!fam) return { runner: 'deepseek-winter', family: 'deepseek' };
  if (fam === 'deepseek') return { runner: 'deepseek', family: 'deepseek' };
  return { runner: fam, family: fam };
}
function hexToRgb(hex) {
  hex = String(hex || '').trim();
  if (hex.charAt(0) === '#') hex = hex.slice(1);
  if (hex.length === 3) hex = hex[0] + hex[0] + hex[1] + hex[1] + hex[2] + hex[2];
  if (!/^[0-9a-f]{6}$/i.test(hex)) return null;
  return [parseInt(hex.slice(0, 2), 16), parseInt(hex.slice(2, 4), 16), parseInt(hex.slice(4, 6), 16)];
}
function setAiSettingBusy(on) {
  aiSettingBusy = on;
  const btn = $('aiModelBtn'); if (btn) btn.disabled = on;
  const save = $('aiSaveCfgBtn'); if (save) save.disabled = on;
  const compress = $('aiCompressBtn'); if (compress) compress.disabled = on;
  const clear = $('aiClearBtn'); if (clear) clear.disabled = on;
  renderAiModelBar();
}
async function loadAiPrivateSettings(silent) {
  if (aiSettingBusy) return AI_PRIVATE;
  const seq = ++aiSettingsReadSeq, version = aiSettingsVersion;
  try {
    const r = await fetch('/api/ai/private/settings');
    const d = await r.json();
    if (seq !== aiSettingsReadSeq || version !== aiSettingsVersion || aiSettingBusy) return null;
    if (!r.ok || !d.ok) { if (!silent) toast('加载小火人设置失败'); return null; }
    AI_PRIVATE = d;
    renderAiModelBar(); renderQuizToggle();
    if ($('aiCfgModal').classList.contains('on')) renderAiCfg();
    return d;
  } catch (_) { if (!silent) toast('加载小火人设置失败'); return null; }
}
function renderAiModelBar() {
  const label = $('aiModelLabel'), ef = $('aiEffortLabel');
  if (!label || !ef) return;
  if (aiSettingBusy) { label.textContent = '应用设置中…'; ef.style.display = 'none'; return; }
  if (!AI_PRIVATE) { label.textContent = '小火人'; ef.style.display = 'none'; return; }
  const model = AI_PRIVATE.effectiveModel || AI_PRIVATE.defaultModel || '未选择模型';
  const effort = AI_PRIVATE.effectiveEffort || '';
  label.textContent = model;
  ef.textContent = effort ? aiEffortLabel(effort) : '';
  ef.style.display = effort ? '' : 'none';
}
const DEFAULT_INPUT_PH = '输入消息…（输入 @ 可提醒他人 · Ctrl+V 粘贴图片）';
function setInputPlaceholder(quizOn) {
  const inp = $('input'); if (!inp) return;
  inp.placeholder = quizOn ? '发题目或截图，自动查题库…（刷题模式已开启）' : DEFAULT_INPUT_PH;
}
function renderQuizToggle() {
  const btn = $('quizToggleBtn'); if (!btn) return;
  const on = !!(AI_PRIVATE && AI_PRIVATE.quizMode);
  const enabled = !!(AI_PRIVATE && AI_PRIVATE.quizEnabled);
  btn.classList.toggle('on', on);
  btn.setAttribute('aria-pressed', on ? 'true' : 'false');
  btn.textContent = on ? '📝 刷题 · 开' : '📝 刷题';
  btn.disabled = !enabled;
  btn.title = enabled ? '刷题模式' : '管理员未开启刷题模式';
  if (isAiPrivateChat()) setInputPlaceholder(on);
  updateQuizMsgActions();
}
async function toggleQuizMode() {
  if (!AI_PRIVATE) { await loadAiPrivateSettings(true); if (!AI_PRIVATE) return; }
  if (!AI_PRIVATE.quizEnabled) return toast('管理员未开启刷题模式');
  const next = !AI_PRIVATE.quizMode;
  const d = await saveAiPrivateSetting({ quizMode: next });
  if (d) toast(next ? '刷题模式已开启' : '刷题模式已关闭');
}
function closeAiModelMenu() {
  const m = $('aiModelMenu'); if (!m) return;
  m.classList.remove('on'); m.innerHTML = '';
  const b = $('aiModelBtn'); if (b) b.classList.remove('open');
  aiModelMenuView = 'root';
}
function openAiModelMenu() {
  const m = $('aiModelMenu'); if (!m || !AI_PRIVATE || aiSettingBusy || !isAiPrivateChat()) return;
  aiModelMenuView = 'root'; renderAiModelMenu();
  m.classList.add('on');
  const b = $('aiModelBtn'); if (b) b.classList.add('open');
}
function toggleAiModelMenu(e) {
  if (e) e.stopPropagation();
  if (aiSettingBusy) return;
  const m = $('aiModelMenu'); if (!m) return;
  if (m.classList.contains('on')) { closeAiModelMenu(); return; }
  if (!AI_PRIVATE) { loadAiPrivateSettings(true).then(() => openAiModelMenu()); return; }
  openAiModelMenu();
}
function renderAiModelMenu() {
  const m = $('aiModelMenu'); if (!m || !AI_PRIVATE) return;
  m.classList.toggle('efforts-view', aiModelMenuView === 'efforts');
  if (aiModelMenuView === 'models') {
    const models = AI_PRIVATE.models || [];
    const cur = AI_PRIVATE.effectiveModel || '';
    m.innerHTML = '<div class="ai-mm-head"><button type="button" class="ai-mm-back" data-back="1">‹</button><span>模型</span></div>' +
      (models.length
        ? models.map(x => `<button type="button" class="ai-mm-item${x.id === cur ? ' on' : ''}" data-model="${esc(x.id)}"><span class="ai-mm-name">${esc(x.id)}</span>${x.id === cur ? '<span class="ai-mm-check">✓</span>' : ''}</button>`).join('')
        : '<div class="ai-mm-empty">暂无可用模型</div>');
    return;
  }
  if (aiModelMenuView === 'efforts') {
    const list = AI_PRIVATE.efforts || [];
    if (!list.length) {
      m.innerHTML = '<div class="ai-mm-head"><button type="button" class="ai-mm-back" data-back="1">‹</button><span>推理等级</span></div><div class="ai-mm-empty">暂无可选档位</div>';
      return;
    }
    const cur = AI_PRIVATE.effectiveEffort || '';
    const count = list.length;
    let idx = 0;
    for (let i = 0; i < count; i++) if ((list[i].value || '') === cur) { idx = i; break; }
    const pct = count > 1 ? (idx / (count - 1)) * 100 : 0;
    const ticks = list.map((x, i) => `<span class="re-effort-tick${i === idx ? ' is-selected' : ''}" style="left:${count > 1 ? (i / (count - 1)) * 100 : 0}%" title="${esc(x.label)}">·</span>`).join('');
    const st = effortStyleForModel(AI_PRIVATE.effectiveModel || AI_PRIVATE.model || '');
    const chibi = st.runner !== 'off';
    m.innerHTML = '<div class="ai-mm-head"><button type="button" class="ai-mm-back" data-back="1">‹</button><span>推理等级</span></div>' +
      `<div class="re-effort${chibi ? ' is-chibi' : ''}" data-re-theme="${st.family}"${chibi ? ` data-re-runner="${st.runner}"` : ''}>` +
        `<div class="re-effort-slider" id="reEffortSlider" style="--re-progress:${pct}%"${idx === count - 1 ? ' data-top="true"' : ''}>` +
          '<div class="re-effort-track" aria-hidden="true"></div>' +
          '<div class="re-effort-fx" aria-hidden="true"><canvas class="re-effort-canvas"></canvas><span class="re-effort-flare"></span></div>' +
          `<input class="re-effort-input" id="reEffortInput" type="range" min="0" max="${count - 1}" step="0.01" value="${idx}" aria-label="推理等级" aria-valuetext="${esc(list[idx].label)}">` +
          '<span class="re-effort-knob" aria-hidden="true"></span>' +
        '</div>' +
        `<div class="re-effort-ticks" aria-hidden="true">${ticks}</div>` +
        `<div class="re-effort-name" id="reEffortName">${esc(list[idx].label)}</div>` +
      '</div>';
    bindEffortSlider(list);
    return;
  }
  const model = AI_PRIVATE.effectiveModel || AI_PRIVATE.defaultModel || '未选择模型';
  const eff = AI_PRIVATE.effectiveEffort ? aiEffortLabel(AI_PRIVATE.effectiveEffort) : '默认';
  m.innerHTML =
    `<button type="button" class="ai-mm-row" data-view="models"><span class="ai-mm-label">模型</span><span class="ai-mm-val">${esc(model)}</span><span class="ai-mm-arrow">›</span></button>` +
    `<button type="button" class="ai-mm-row" data-view="efforts"><span class="ai-mm-label">推理等级</span><span class="ai-mm-val">${esc(eff)}</span><span class="ai-mm-arrow">›</span></button>`;
}
/* 推理等级滑块：样式移植自 HanaAyane/dsh-reasoning-effort（大肥鱼跑步） */
function bindEffortSlider(list) {
  const slider = $('reEffortSlider'), input = $('reEffortInput'), nameEl = $('reEffortName');
  if (!slider || !input || !nameEl) return;
  const count = list.length;
  const tickEls = slider.parentNode.querySelectorAll('.re-effort-tick');
  let dragging = false;
  const setVisual = (v) => {
    const idx = Math.max(0, Math.min(count - 1, Math.round(v)));
    const pct = count > 1 ? Math.max(0, Math.min(1, v / (count - 1))) * 100 : 0;
    slider.style.setProperty('--re-progress', pct + '%');
    if (idx >= count - 1) slider.setAttribute('data-top', 'true'); else slider.removeAttribute('data-top');
    for (let i = 0; i < tickEls.length; i++) tickEls[i].classList.toggle('is-selected', i === idx);
    nameEl.textContent = list[idx].label;
    input.setAttribute('aria-valuetext', list[idx].label);
  };
  input.addEventListener('input', () => {
    if (!dragging) { dragging = true; slider.classList.add('is-dragging'); }
    setVisual(Number(input.value));
  });
  input.addEventListener('change', () => {
    dragging = false; slider.classList.remove('is-dragging');
    const idx = Math.max(0, Math.min(count - 1, Math.round(Number(input.value))));
    input.value = idx;
    setVisual(idx);
    const v = list[idx].value || '';
    if (v === (AI_PRIVATE.effectiveEffort || '')) return;
    pickAiEffort(v);
  });
  input.addEventListener('keydown', (e) => {
    const cur = Math.round(Number(input.value));
    let next = null;
    if (e.key === 'ArrowLeft' || e.key === 'ArrowDown') next = Math.max(0, cur - 1);
    else if (e.key === 'ArrowRight' || e.key === 'ArrowUp') next = Math.min(count - 1, cur + 1);
    else if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = count - 1;
    if (next === null) return;
    e.preventDefault();
    input.value = next;
    input.dispatchEvent(new Event('change', { bubbles: true }));
  });
  startEffortFx(slider);
}
function startEffortFx(slider) {
  const cv = slider.querySelector('.re-effort-canvas');
  if (!cv || !cv.getContext) return;
  const ctx = cv.getContext('2d');
  if (!ctx) return;
  const t0 = performance.now();
  const draw = () => {
    if (!cv.isConnected) return;
    const w = cv.clientWidth, h = cv.clientHeight;
    if (w > 0 && h > 0) {
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      if (cv.width !== Math.round(w * dpr) || cv.height !== Math.round(h * dpr)) {
        cv.width = Math.round(w * dpr); cv.height = Math.round(h * dpr);
      }
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      ctx.clearRect(0, 0, w, h);
      const pct = parseFloat(slider.style.getPropertyValue('--re-progress')) || 0;
      const origin = pct / 100 * w;
      const isDark = document.documentElement.dataset.theme !== 'light';
      const acc = hexToRgb(getComputedStyle(slider).getPropertyValue('--re-track-accent')) || [126, 192, 255];
      if (origin > 0) {
        const t = (performance.now() - t0) / 1000;
        ctx.save(); ctx.beginPath(); ctx.rect(0, 0, origin, h); ctx.clip();
        const cell = 4;
        for (let x = 0; x < origin; x += cell) {
          const delta = x + cell * 0.5 - origin, distance = Math.abs(delta);
          const sinA = Math.max(0, Math.sin(distance / 10 - t * 7.4));
          const sinB = Math.max(0, Math.sin(distance / 23 - t * 4.1 + 1.7));
          const sinC = Math.max(0, Math.sin(distance / 40 - t * 2.2 + 3.4));
          const waveA = Math.pow(sinA, 2.6), waveB = Math.pow(sinB, 3.2), waveC = Math.pow(sinC, 4);
          const crest = Math.pow(sinA, 15) + Math.pow(sinB, 18) * 0.78;
          const wave = Math.min(1, waveA * 0.76 + waveB * 0.58 + waveC * 0.32);
          const trail = 0.38 + 0.62 * Math.exp(-distance / Math.max(55, w * 0.72));
          const pillar = Math.pow(Math.max(0, Math.sin(x / 20 + t * 1.6)), 3) * 0.27;
          const energy = trail * (wave * 1.04 + pillar + crest * 0.32);
          if (energy > 0.012) {
            const near = Math.max(0, 1 - distance / Math.max(1, w * 0.78));
            const lit = Math.min(1, near * 0.55 + wave * 0.22 + crest * 0.12);
            const r = isDark ? Math.round(acc[0] + (255 - acc[0]) * lit) : Math.round(acc[0] * (0.72 + 0.28 * near));
            const g = isDark ? Math.round(acc[1] + (255 - acc[1]) * lit) : Math.round(acc[1] * (0.72 + 0.28 * near));
            const b = isDark ? Math.round(acc[2] + (255 - acc[2]) * lit) : Math.round(acc[2] * (0.72 + 0.28 * near));
            const a = isDark ? Math.min(0.88, energy * 0.72) : Math.min(0.62, energy * 0.54);
            ctx.fillStyle = 'rgba(' + r + ',' + g + ',' + b + ',' + a.toFixed(3) + ')';
            ctx.fillRect(x, 0, cell - 1, h);
          }
        }
        ctx.restore();
        const glow = ctx.createRadialGradient(origin, h / 2, 0, origin, h / 2, 24);
        glow.addColorStop(0, isDark ? 'rgba(255,255,255,.86)' : 'rgba(255,255,255,.88)');
        glow.addColorStop(0.14, 'rgba(' + Math.round(acc[0] * 0.75 + 64) + ',' + Math.round(acc[1] * 0.75 + 64) + ',' + Math.round(acc[2] * 0.75 + 64) + ',.54)');
        glow.addColorStop(0.44, 'rgba(' + acc[0] + ',' + acc[1] + ',' + acc[2] + ',.28)');
        glow.addColorStop(1, 'rgba(0,0,0,0)');
        ctx.fillStyle = glow;
        ctx.fillRect(origin - 26, 0, 52, h);
      }
    }
    requestAnimationFrame(draw);
  };
  requestAnimationFrame(draw);
}

function onAiModelMenuClick(e) {
  const back = e.target.closest('.ai-mm-back');
  if (back) { e.stopPropagation(); aiModelMenuView = 'root'; renderAiModelMenu(); return; }
  const row = e.target.closest('.ai-mm-row');
  if (row) { e.stopPropagation(); aiModelMenuView = row.dataset.view || 'root'; renderAiModelMenu(); return; }
  const item = e.target.closest('.ai-mm-item');
  if (!item) return;
  e.stopPropagation();
  if (item.dataset.model !== undefined) pickAiModel(item.dataset.model);
  else if (item.dataset.effort !== undefined) pickAiEffort(item.dataset.effort);
}
async function pickAiModel(id) {
  closeAiModelMenu();
  const d = await saveAiPrivateSetting({ model: id });
  if (d) toast('已切换模型：' + (d.effectiveModel || id));
}
async function pickAiEffort(v) {
  const d = await saveAiPrivateSetting({ reasoningEffort: v });
  if (d) toast('推理等级：' + (d.effectiveEffort ? aiEffortLabel(d.effectiveEffort) : '默认'));
}
async function saveAiPrivateSetting(patch) {
  if (aiSettingBusy) { toast('设置正在保存，请稍候'); return null; }
  aiSettingsVersion++; setAiSettingBusy(true);
  try {
    const r = await fetch('/api/ai/private/settings', {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(patch),
    });
    const d = await r.json();
    if (!r.ok || !d.ok) { toast('保存失败：' + (d.detail || d.error || '未知错误')); return null; }
    AI_PRIVATE = d;
    renderQuizToggle();
    if ($('aiCfgModal').classList.contains('on')) renderAiCfg();
    return d;
  } catch (_) { toast('保存失败'); return null; }
  finally { setAiSettingBusy(false); }
}
function openAiCfg() {
  if (!isAiPrivateChat()) return;
  $('aiCfgModal').classList.add('on');
  renderAiCfg(); loadAiPrivateSettings().then(() => renderAiCfg());
}
function closeAiCfg() { $('aiCfgModal').classList.remove('on'); scheduleMarkVisibleRead(); }
function renderAiCfg() {
  if (!AI_PRIVATE) return;
  const ctx = AI_PRIVATE.context || {};
  $('aiCfgTokens').textContent = fmtNum(ctx.tokens);
  $('aiCfgLimit').textContent = fmtNum(ctx.limit || AI_PRIVATE.threshold);
  const sub = [String(ctx.msgCount || 0) + ' 条消息', '模型窗口 ' + fmtNum(ctx.modelWindow), '最大输出 ' + fmtNum(ctx.modelMaxOutput)];
  if (ctx.hasSummary) sub.push('已压缩 · 摘要 ' + fmtNum(ctx.summaryLength) + ' 字' + (ctx.compressedAt ? ' · ' + fmtWhen(ctx.compressedAt) : ''));
  $('aiCfgSub').textContent = sub.join(' · ');
  const ta = $('aiGlobalPrompt');
  if (!aiPromptDirty && document.activeElement !== ta) ta.value = AI_PRIVATE.globalPrompt || '';
  const hint = $('aiPromptState'); if (hint) hint.textContent = aiPromptDirty ? '有尚未保存的提示词修改' : '';
  setAiSettingBusy(aiSettingBusy);
}
$('aiGlobalPrompt').addEventListener('input', () => {
  aiPromptDirty = true;
  if ($('aiPromptState')) $('aiPromptState').textContent = '有尚未保存的提示词修改';
});
async function saveAiCfg() {
  const ta = $('aiGlobalPrompt'), raw = ta.value;
  const d = await saveAiPrivateSetting({ globalPrompt: (raw || '').trim() });
  if (d) {
    if (ta.value === raw) { aiPromptDirty = false; ta.value = d.globalPrompt || ''; renderAiCfg(); }
    toast('已保存全局提示词');
  }
}
async function compressAiCtx() {
  if (aiSettingBusy) return;
  const btn = $('aiCompressBtn');
  aiSettingsVersion++; setAiSettingBusy(true); btn.textContent = '压缩中…';
  try {
    const r = await fetch('/api/ai/private/compress', { method: 'POST' });
    const d = await r.json();
    if (!r.ok || !d.ok) { toast('压缩失败：' + (d.detail || d.error || '未知错误')); return; }
    AI_PRIVATE = d; renderAiCfg();
    if (d.nothing) toast(d.message || '对话太短，无需压缩');
    else toast('已压缩：' + fmtNum(d.beforeTokens) + ' → ' + fmtNum(d.afterTokens) + ' tokens');
  } catch (_) { toast('压缩失败'); }
  finally { setAiSettingBusy(false); btn.textContent = '立即压缩'; }
}
async function clearAiCtx() {
  if (aiSettingBusy) return;
  if (!confirm('确定开启新的 AI 对话吗？小火人将忘记之前的上下文，已保存的聊天记录仍然保留。')) return;
  aiSettingsVersion++; setAiSettingBusy(true);
  try {
    const r = await fetch('/api/ai/private/clear', { method: 'POST' });
    const d = await r.json();
    if (!r.ok || !d.ok) { toast('清除失败：' + (d.detail || d.error || '未知错误')); return; }
    AI_PRIVATE = d; renderAiCfg();
    toast('已清除上下文，开启新对话（记录保留）');
  } catch (_) { toast('清除失败'); }
  finally { setAiSettingBusy(false); }
}
(function bindAiModelMenu() {
  const menu = $('aiModelMenu'); if (menu) menu.addEventListener('click', onAiModelMenuClick);
  document.addEventListener('click', e => {
    const bar = $('aiModelBar'), m = $('aiModelMenu');
    if (m && m.classList.contains('on') && bar && !bar.contains(e.target)) closeAiModelMenu();
  });
  document.addEventListener('keydown', e => { if (e.key === 'Escape') closeAiModelMenu(); });
})();

function insertLiveMessage(m, markSeen = false) {
  const box = $('msgs'), id = Number(m.id);
  if (!id || realMessageNodes().some(el => Number(el.dataset.id) === id)) return false;
  // 旧时戳补传若落在未加载的历史区间，不能提前插入并移动最早分页游标；
  // 上滑查询自然包含它。若已经载入全部旧消息，则可直接按时间插入。
  if (hasMore && oldestId && compareChatMessages(m, { id: oldestId, createdAt: oldestTs }) < 0) { loadUnread(); return false; }
  const keep = autoStick && !historyMode && !document.hidden && (box.scrollHeight - box.scrollTop - box.clientHeight < 120);
  const anchor = keep ? null : pickAnchor(box);
  const empty = box.querySelector('.empty-tip'); if (empty) empty.remove();
  const el = buildMsgEl(m);
  const ref = realMessageNodes().find(node => compareChatMessages({ id: node.dataset.id, createdAt: node.dataset.createdAt }, m) > 0);
  const trailing = box.querySelector('.pending-msg, .streaming');
  box.insertBefore(el, ref || trailing || null);
  if (recentRecalls.has(id) && !m.recalled) applyRecall({ id });
  updateHistoryBounds();
  if (keep) {
    scrollBottom();
    if (markSeen && chatViewUncovered()) {
      unreadBatchMarkSeen(id);
      // 本来没有未读、人又贴底：直接记已读，切房间也不会再冒红点。
      if (unreadLoaded && unreadOf(currentRoom) <= 0) markRead(currentRoom, id, Number(m.createdAt) || 0);
    }
  }
  else if (anchor && ref) holdAnchor(box, anchor, el);
  renderChatJumps();
  scheduleMarkVisibleRead();
  return true;
}
function onIncoming(m, replay = false) {
  if (!m || !m.room || !m.id) return;
  recordHigh(m);
  resolvePendingByMessage(m);
  // 正式回复 / 历史游标补拉都由持久化的 streamId 精确替换临时气泡。
  reconcileAiStreams(m);
  const id = String(m.id);
  const already = seenIncoming.has(id);
  if (!already) {
    seenIncoming.add(id);
    if (seenIncoming.size > 4000) seenIncoming.delete(seenIncoming.values().next().value);
  }
  const mine = ME && Number(m.fromId) === Number(ME.id);
  const box = $('msgs');
  const liveAtBottom = m.room === currentRoom && !historyMode && chatViewUncovered() && autoStick && box &&
    (box.scrollHeight - box.scrollTop - box.clientHeight < 120);
  if (!mine && !already && !replay) {
    // 已经贴底看着这个房间时，新消息直接算已看，不涨未读、不冒红点/胶囊。
    if (!(liveAtBottom && unreadLoaded && unreadOf(m.room) <= 0)) {
      unread[m.room] = (unread[m.room] || 0) + 1;
      if (m.room === 'group' && mentionHitsMe(m)) mentionGroup = true;
      unreadRevision++; renderUsers();
      if (document.hidden) bgBump();
    }
    notifyIncoming(m);
  }
  if (m.room === currentRoom) {
    if (historyLoading) liveDuringHistory.set(Number(m.id), m);
    else if (!historyMode) insertLiveMessage(m, !mine && !already && !replay);
    else { hasNewer = true; renderChatJumps(); }
    renderChatJumps(); scheduleMarkVisibleRead();
    return;
  }
  if (!already && !replay && m.room === 'group') toast('💬 ' + m.fromName + '：' + previewOf(m));
  else if (!mine && !already && !replay) {
    const u = onlineUsers.find(x => x.id === m.fromId);
    toast('✉️ ' + (u ? (u.displayName || u.username) : '有人') + ' 给你发了私聊');
  }
}
/* ---------------- 发送 ---------------- */
function onKey(e) {
  if (mentionPopOpen()) {                    // @选择框打开时优先处理导航/选择
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); moveMention(e.key === 'ArrowDown' ? 1 : -1); return; }
    if (e.key === 'Escape') { e.preventDefault(); hideMentionPop(); return; }
    if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); pickMentionAt(mentionIdx >= 0 ? mentionIdx : 0); return; }
  }
  if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); send(); }
  const t = e.target; t.style.height = 'auto'; t.style.height = Math.min(t.scrollHeight, 110) + 'px';
}
function createChatKey() {
  // 后端支持 1–80 个字母数字、短横线与下划线，重试始终使用同一个 key。
  if (window.crypto && typeof window.crypto.randomUUID === 'function') return window.crypto.randomUUID();
  return 'web-' + Date.now().toString(36) + '-' + (++sendCounter).toString(36) + '-' + Math.random().toString(36).slice(2, 12);
}
function isAiRoom(room) {
  const aid = getAiId();
  return !!(aid && ME && room === pmRoom(ME.id, aid));
}
function queueChatMessage(payload, room, uploadedFor) {
  // A completed HTTP upload must survive a brief WS outage. Keep only its reference and original target.
  if (uploadedFor && wsAuthExpired) { toast('附件未发送：登录已过期，请重新登录后再选文件'); return false; }
  if (!uploadedFor && !transportReady()) { toast(wsAuthExpired ? '登录已过期，请重新登录' : '连接断开，正在重连…'); return false; }
  if (!uploadedFor && isAiRoom(room) && aiSettingBusy) { toast('小火人设置正在应用，请稍候再发送'); return false; }
  const key = createChatKey();
  const rec = { key, room, payload: { ...payload, clientMessageId: key }, state: 'sending', timer: null, reason: '', label: uploadedFor || $('chName').textContent };
  pendingSends.set(key, rec);
  if (uploadedFor && isAiRoom(room) && aiSettingBusy) {
    rec.state = 'failed'; rec.reason = '附件已上传，设置应用后请点重试'; renderPendingMessages();
  } else transmitPending(rec);
  if (uploadedFor && room !== currentRoom && rec.state !== 'sending') toast('附件已上传，待发至 ' + rec.label);
  // 从历史定位页主动发送时回到最新，避免待确认气泡被隐藏。
  if (historyMode && room === currentRoom) loadHistory(room);
  return true;
}
function transmitPending(rec) {
  if (isAiRoom(rec.room) && aiSettingBusy) { rec.state = 'failed'; rec.reason = '设置应用后请点重试'; renderPendingMessages(); return; }
  if (!transportReady()) { rec.state = 'waiting'; rec.reason = '等待重新连接'; renderPendingMessages(); return; }
  clearTimeout(rec.timer);
  rec.state = 'sending'; rec.reason = '';
  renderPendingMessages();
  try {
    WS.send(JSON.stringify(rec.payload));
    rec.timer = setTimeout(() => {
      if (!pendingSends.has(rec.key) || rec.state !== 'sending') return;
      rec.state = 'failed'; rec.reason = '尚未收到服务器确认';
      renderPendingMessages();
    }, 12000);
  } catch (_) {
    rec.state = 'waiting'; rec.reason = '连接断开，待确认'; renderPendingMessages();
  }
}
function renderPendingMessages() {
  const box = $('msgs');
  if (!box) return;
  box.querySelectorAll('.pending-msg').forEach(el => el.remove());
  if (historyLoading || historyMode) return;
  pendingSends.forEach(rec => {
    if (rec.room !== currentRoom) return;
    const el = document.createElement('div'); el.className = 'msg self pending-msg';
    el.dataset.key = rec.key;
    const body = document.createElement('div'); body.className = 'msg-body';
    const bubble = document.createElement('div'); bubble.className = 'bubble';
    bubble.textContent = rec.payload.msgType === 'text' ? rec.payload.content : rec.payload.msgType === 'sticker' ? '[表情包]' : '[附件] ' + (rec.payload.file?.name || '');
    const status = document.createElement('div'); status.className = 'msg-time pending-state';
    status.textContent = rec.state === 'sending' ? '发送中…' : (rec.reason || '发送未确认');
    if (rec.state !== 'sending') {
      const retry = document.createElement('button'); retry.type = 'button'; retry.className = 'f-btn'; retry.textContent = '重试';
      retry.onclick = () => {
        if (isAiRoom(rec.room) && aiSettingBusy) return toast('小火人设置正在应用，请稍候');
        transmitPending(rec);
      };
      const dismiss = document.createElement('button'); dismiss.type = 'button'; dismiss.className = 'f-btn'; dismiss.textContent = '移除';
      dismiss.onclick = () => {
        // 未确认的发送可能已经落库，移除只清理本地状态，不谎称撤回。
        clearTimeout(rec.timer); pendingSends.delete(rec.key); renderPendingMessages();
        toast('已移除本地待确认记录，已送达的消息不会被撤回');
      };
      status.appendChild(retry); status.appendChild(dismiss);
    }
    body.appendChild(bubble); body.appendChild(status); el.appendChild(body);
    const empty = box.querySelector('.empty-tip'); if (empty) empty.remove();
    box.appendChild(el);
  });
}
function resolvePendingByMessage(m) {
  const key = m && m.clientMessageId;
  if (!key || !pendingSends.has(key) || (ME && Number(m.fromId) !== Number(ME.id))) return;
  const rec = pendingSends.get(key);
  clearTimeout(rec.timer); pendingSends.delete(key);
  if (rec.room === currentRoom) renderPendingMessages();
}
function handleChatAck(m) {
  const rec = pendingSends.get(m.clientMessageId);
  if (rec) { clearTimeout(rec.timer); pendingSends.delete(rec.key); if (rec.room === currentRoom) renderPendingMessages(); }
  if (m.message) onIncoming(m.message, true);
}
function handleChatError(m) {
  const rec = pendingSends.get(m.clientMessageId); if (!rec) return;
  clearTimeout(rec.timer); rec.state = 'failed'; rec.reason = m.reason || '发送失败';
  if (rec.room === currentRoom) renderPendingMessages();
  else toast('发送失败，请返回 ' + rec.label + ' 查看');
}
function markSendsDisconnected() {
  pendingSends.forEach(rec => {
    if (rec.state === 'sending') {
      clearTimeout(rec.timer); rec.state = 'waiting'; rec.reason = '连接断开，待确认';
    }
  });
  renderPendingMessages();
}
function retryUnconfirmedSends() {
  pendingSends.forEach(rec => { if (rec.state === 'waiting') transmitPending(rec); });
}

function send() {
  const inp = $('input'); const v = inp.value.trim();
  if (!v) return;
  if (Array.from(v).length > 4000) return toast('消息超过 4000 字，请分段发送');
  const payload = { type: 'chat', msgType: 'text', content: v };
  if (currentRoom !== 'group' && currentPeer) payload.to = currentPeer.id;
  if (currentRoom === 'group' && mentionPick.size) {
    const ms = [];
    mentionPick.forEach((id, name) => { if (v.indexOf('@' + name) >= 0) ms.push(id); });
    if (ms.length) payload.mentions = ms;
  }
  if (!queueChatMessage(payload, currentRoom)) return;
  inp.value = ''; inp.style.height = 'auto';
  mentionPick.clear();
  hideMentionPop();
  if (!historyMode) scrollBottom();
}

/* 附件直接发送：选图 / 粘贴 → 上传 → 发送（恢复 v2 行为，不做二次确认） */
let upXHR = null, selectedFileTarget = null;
function pickChatFile(inputId) {
  selectedFileTarget = { room: currentRoom, peerId: currentPeer?.id || null, label: $('chName').textContent };
  $(inputId).click();
}
function uploadAndSend(file, target) {
  if (!file || !ME) return;
  if (file.size > 50 * 1024 * 1024) return toast('文件超过 50MB 限制');
  if (upXHR) return toast('上一个文件还在上传，请稍候');
  const t = target || { room: currentRoom, peerId: currentPeer?.id || null };
  const room = t.room || currentRoom;
  const targetLabel = t.label || (room === 'group' ? '群聊大厅' : displayNameForId(t.peerId, '原私聊'));
  const tip = $('upTip');
  tip.innerHTML = '上传中 <b>0%</b> · <button type="button" class="up-cancel">取消</button>';
  const pctEl = tip.querySelector('b');
  const xhr = new XMLHttpRequest();
  upXHR = xhr;
  const finish = () => { if (upXHR === xhr) upXHR = null; tip.textContent = ''; };
  tip.querySelector('.up-cancel').onclick = () => { if (upXHR === xhr) xhr.abort(); };
  xhr.upload.onprogress = e => {
    if (pctEl && e.lengthComputable) pctEl.textContent = Math.round(e.loaded / e.total * 100) + '%';
  };
  xhr.onload = () => {
    let d = {};
    try { d = JSON.parse(xhr.responseText || '{}'); } catch (_) {}
    if (xhr.status < 200 || xhr.status >= 300 || !d.ok || !d.url) { finish(); return toast(d.error || '上传失败'); }
    finish();
    const payload = { type: 'chat', msgType: d.isVideo ? 'video' : (d.isImage ? 'image' : 'file'), content: '', file: { url: d.url, name: d.name, size: d.size } };
    if (room !== 'group' && t.peerId != null) payload.to = t.peerId;
    queueChatMessage(payload, room, targetLabel);
  };
  xhr.onerror = () => { finish(); toast('上传失败'); };
  xhr.onabort = () => { finish(); toast('已取消上传'); };
  const fd = new FormData(); fd.append('file', file);
  xhr.open('POST', '/api/upload'); xhr.send(fd);
}
['fileInput', 'anyInput'].forEach(id => $(id).addEventListener('change', e => {
  const f = e.target.files[0], target = selectedFileTarget;
  selectedFileTarget = null; e.target.value = '';
  if (f) uploadAndSend(f, target);
}));
$('avatarInput').addEventListener('change', e => { const f = e.target.files[0]; e.target.value = ''; if (f) uploadAvatar(f); });

/* ---- @提及：输入框触发 ---- */
$('input').addEventListener('input', checkMentionTrigger);
$('input').addEventListener('click', checkMentionTrigger);
document.addEventListener('click', e => {
  if (!mentionPopOpen()) return;
  if (e.target.closest('#mentionPop') || e.target === $('input')) return;
  hideMentionPop();
});
document.addEventListener('click', e => {
  const m = $('atMenu'); if (!m || !m.classList.contains('on')) return;
  if (e.target.closest('#atMenu')) return;
  if (Date.now() - atMenuShownAt < 400) return;      // 长按后紧跟的 click 忽略
  hideAtMenu();
});
/* ---- 长按/右键他人头像 → 直接把 @对方 插入输入框（仅群聊） ---- */
let avMentionAt = 0, avMentionId = 0;
function mentionByAvatar(fromId, fromName) {
  if (currentRoom !== 'group') return false;                 // 只在群聊里 @
  const name = String(fromName || '').trim();
  if (!fromId || !name || (ME && fromId === ME.id)) return false;
  const now = Date.now();
  // 安卓长按会同时触发 touchstart 计时器与 contextmenu：同一次长按只插入一次
  if (fromId === avMentionId && now - avMentionAt < 900) return true;
  avMentionAt = now; avMentionId = fromId;
  insertMention(name, fromId);
  return true;
}
/* ---- 头像右键 / 自己的消息右键：@ 或 撤回 ---- */
$('msgs').addEventListener('contextmenu', e => {
  const msg = e.target.closest('.msg'); if (!msg || msg.dataset.recalled === '1') return;
  const id = Number(msg.dataset.id), fromId = Number(msg.dataset.fromId);
  if (ME && fromId === ME.id) {                       // 自己的消息 → 撤回
    if (Date.now() - Number(msg.dataset.createdAt || 0) > RECALL_MS) return;
    e.preventDefault();
    showFloatMenu(e.clientX, e.clientY, [{ label: '撤回', cls: 'danger', fn: () => recallMsg(id) }]);
    return;
  }
  if (!e.target.closest('.msg .avatar')) return;      // 仅他人头像
  if (!mentionByAvatar(fromId, msg.dataset.fromName)) return;
  e.preventDefault();
  hideAtMenu();
});
/* ---- 手机：长按 ---- */
let atLpTimer = null;
$('msgs').addEventListener('touchstart', e => {
  const msg = e.target.closest('.msg'); if (!msg || msg.dataset.recalled === '1') return;
  const id = Number(msg.dataset.id), fromId = Number(msg.dataset.fromId);
  const mine = !!(ME && fromId === ME.id);
  if (mine) { if (Date.now() - Number(msg.dataset.createdAt || 0) > RECALL_MS) return; }
  else if (!e.target.closest('.msg .avatar') || !msg.dataset.fromName) return;
  clearTimeout(atLpTimer);
  atLpTimer = setTimeout(() => {
    const t = e.touches[0] || {};
    if (mine) showFloatMenu(t.clientX || 0, t.clientY || 0, [{ label: '撤回', cls: 'danger', fn: () => recallMsg(id) }]);
    else mentionByAvatar(fromId, msg.dataset.fromName);        // 直接 @，不弹菜单
    try { if (navigator.vibrate) navigator.vibrate(15); } catch (er) {}
  }, 500);
}, { passive: true });
$('msgs').addEventListener('touchmove', () => clearTimeout(atLpTimer), { passive: true });
$('msgs').addEventListener('touchend', () => clearTimeout(atLpTimer));
$('msgs').addEventListener('touchcancel', () => clearTimeout(atLpTimer));

/* ---------------- 联系人条目：右键 / 长按 → 备注 · 置顶 ---------------- */
let userCtxAt = 0, userLpTimer = null;
function showUserMenu(x, y, peerId) {
  const m = $('userMenu'); if (!m || !peerId) return;
  const pins = Array.isArray(CONTACTS.pinned) ? CONTACTS.pinned.map(Number) : [];
  const isPinned = pins.indexOf(Number(peerId)) >= 0;
  m.innerHTML = '';
  const add = (label, fn, cls) => {
    const b = document.createElement('button');
    b.className = 'ctx-item' + (cls ? ' ' + cls : '');
    b.textContent = label;
    b.addEventListener('click', () => { hideUserMenu(); fn(); });
    m.appendChild(b);
  };
  add('备注', () => openNoteModal(peerId));
  add(isPinned ? '取消置顶' : '置顶', () => togglePin(peerId, !isPinned), isPinned ? 'danger' : 'primary');
  m.style.left = Math.max(6, Math.min(x, window.innerWidth - 150)) + 'px';
  m.style.top = Math.max(6, Math.min(y, window.innerHeight - 108)) + 'px';
  m.classList.add('on');
  userCtxAt = Date.now();
}
function hideUserMenu() { const m = $('userMenu'); if (m) m.classList.remove('on'); }

$('userList').addEventListener('contextmenu', e => {
  const item = e.target.closest('.user-item');
  if (!item || !item.dataset.peer) return;          // 群聊大厅无 data-peer
  e.preventDefault();
  showUserMenu(e.clientX, e.clientY, Number(item.dataset.peer));
});
/* 移动端长按 */
$('userList').addEventListener('touchstart', e => {
  const item = e.target.closest('.user-item');
  if (!item || !item.dataset.peer) return;
  const t = e.touches[0] || {};
  clearTimeout(userLpTimer);
  userLpTimer = setTimeout(() => {
    showUserMenu(t.clientX || 0, t.clientY || 0, Number(item.dataset.peer));
    try { if (navigator.vibrate) navigator.vibrate(15); } catch (er) {}
  }, 500);
}, { passive: true });
$('userList').addEventListener('touchmove', () => clearTimeout(userLpTimer), { passive: true });
$('userList').addEventListener('touchend', () => clearTimeout(userLpTimer));
$('userList').addEventListener('touchcancel', () => clearTimeout(userLpTimer));
/* 长按后紧跟的 click 吞掉，避免顺带打开会话 */
$('userList').addEventListener('click', e => {
  if (Date.now() - userCtxAt < 600) { e.preventDefault(); e.stopPropagation(); }
}, true);
/* 点击其它地方 / 空白处右键 → 自动关闭菜单 */
document.addEventListener('click', e => {
  const m = $('userMenu'); if (!m || !m.classList.contains('on')) return;
  if (e.target.closest('#userMenu')) return;
  if (Date.now() - userCtxAt < 400) return;
  hideUserMenu();
});
document.addEventListener('contextmenu', e => {
  const m = $('userMenu'); if (!m || !m.classList.contains('on')) return;
  if (!e.target.closest('#userList')) hideUserMenu();
});

/* ---- 备注弹窗 ---- */
let notePeerId = 0;
function openNoteModal(peerId) {
  notePeerId = Number(peerId) || 0;
  const inp = $('noteInput');
  if (inp) inp.value = noteOf(notePeerId);
  const t = $('noteTarget');
  if (t) t.textContent = '给「' + baseNameForId(notePeerId) + '」设置备注；留空并保存即清除备注';
  const mo = $('noteModal'); if (mo) mo.classList.add('on');
  setTimeout(() => { if (inp) { try { inp.focus(); inp.select(); } catch (e) {} } }, 40);
}
function closeNoteModal() { const mo = $('noteModal'); if (mo) mo.classList.remove('on'); }
async function saveNote() {
  const inp = $('noteInput'); if (!inp) return;
  const note = (inp.value || '').trim().slice(0, 30);
  try {
    const r = await fetch('/api/contacts/note', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ peerId: notePeerId, note }),
    });
    const d = await r.json();
    if (!d.ok) return toast(d.error || '保存失败');
    CONTACTS.notes = CONTACTS.notes || {};
    if (note) CONTACTS.notes[notePeerId] = note; else delete CONTACTS.notes[notePeerId];
    closeNoteModal();
    renderUsers();
    if (currentPeer && currentPeer.id === notePeerId) updateHead();
    toast('✅ 备注已保存');
  } catch (e) { toast('❌ 网络错误'); }
}
/* ---- 置顶 / 取消置顶 ---- */
async function togglePin(peerId, pinned) {
  const id = Number(peerId);
  try {
    const r = await fetch('/api/contacts/pin', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ peerId: id, pinned: !!pinned }),
    });
    const d = await r.json();
    if (!d.ok) return toast(d.error || '操作失败');
    const pins = Array.isArray(CONTACTS.pinned) ? CONTACTS.pinned.map(Number) : [];
    const i = pins.indexOf(id);
    if (pinned && i < 0) pins.push(id);
    if (!pinned && i >= 0) pins.splice(i, 1);
    CONTACTS.pinned = pins;
    renderUsers();
    toast(pinned ? '📌 已置顶' : '已取消置顶');
  } catch (e) { toast('❌ 网络错误'); }
}
/* 备注输入框回车即保存 */
(function bindNoteInput() {
  const inp = $('noteInput'); if (!inp) return;
  inp.addEventListener('keydown', e => { if (e.key === 'Enter') { e.preventDefault(); saveNote(); } });
})();
/* 登录 / 注册：输入框里按回车直接提交（密码框回车即登录） */
(function bindAuthEnter() {
  const box = $('login'); if (!box) return;
  box.addEventListener('keydown', e => {
    if (e.key !== 'Enter' || e.isComposing) return;
    const t = e.target;
    if (!t || t.tagName !== 'INPUT') return;
    e.preventDefault();
    doAuth();
  });
})();
/* ---- 「重新编辑」---- */
$('msgs').addEventListener('click', e => {
  const b = e.target.closest('.recall-edit'); if (!b) return;
  const msg = b.closest('.msg'); if (!msg) return;
  insertRecalledText(msg.dataset.content || '');
});

document.addEventListener('paste', e => {
  if (!ME) return;
  const inProfile = $('profileModal').classList.contains('on');
  // 非聊天输入框或其他弹窗内粘贴文件时不得触发聊天附件。
  if (!inProfile && (e.target !== $('input') || document.querySelector('.modal.on'))) return;
  const items = e.clipboardData?.items || [];
  for (const it of items) {
    if (it.kind !== 'file') continue;
    const file = it.getAsFile();
    if (!file) continue;
    e.preventDefault();
    if (inProfile) {
      if (file.type.startsWith('image/')) uploadAvatar(file);
      else toast('头像仅支持图片');
    } else uploadAndSend(file);
    break;
  }
});
/* 滚动：更新“是否贴底”状态；滑到顶部附近则加载更早的消息 */
$('msgs').addEventListener('scroll', () => {
  const box = $('msgs');
  const st = box.scrollTop;
  if (st < msgsPrevScrollTop - 1 && performance.now() - programmaticScrollAt > 120) unreadBatchOnScrollUp();
  else if (unreadBatchRoom === currentRoom) unreadBatchVisible = unreadBatchVisibleIds();
  msgsPrevScrollTop = st;
  autoStick = (box.scrollHeight - box.scrollTop - box.clientHeight) < 120;
  // 用户自己滚动（排除上面补位置引起的那次）→ 结束锚点校正，不跟用户抢滚动条
  if (anchorJob && performance.now() - programmaticScrollAt > 120) anchorJob.alive = false;
  renderChatJumps();
  scheduleMarkVisibleRead();
  if (box.scrollTop < 80 && hasMore && !loadingMore) loadMore();
});

function resumeVisibleRead() {
  if (ME && chatViewUncovered()) { renderChatJumps(); scheduleMarkVisibleRead(); }
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) { loadUnread(); resumeVisibleRead(); } });
window.addEventListener('focus', resumeVisibleRead);
// Re-evaluate after a dialog, lightbox or mobile drawer closes (no scroll is required).
const readOverlayWatch = new MutationObserver(resumeVisibleRead);
document.querySelectorAll('.modal, #mask, #lightbox').forEach(el => readOverlayWatch.observe(el,{ attributes:true, attributeFilter:['class'] }));

function closeHeadMore() {
  const extra = $('headExtra'), btn = $('headMore');
  if (extra) extra.classList.remove('on');
  if (btn) btn.setAttribute('aria-expanded', 'false');
}
function toggleHeadMore() {
  const extra = $('headExtra'), btn = $('headMore');
  const open = extra.classList.toggle('on');
  btn.setAttribute('aria-expanded', open ? 'true' : 'false');
}
document.addEventListener('click', e => {
  if (e.target.closest('#headMore')) return;
  if (e.target.closest('#headExtra button') || !e.target.closest('#headExtra')) closeHeadMore();
  if (!document.querySelector('.modal.on')) scheduleMarkVisibleRead();
});
/* 侧栏 */
function openSidebar() { $('sidebar').classList.add('open'); $('mask').classList.add('on'); }
function closeSidebar() { $('sidebar').classList.remove('open'); $('mask').classList.remove('on'); scheduleMarkVisibleRead(); }

/* ---------------- 积分：每日签到 + 积分商城 + 转账 ---------------- */
let POINTS = { enabled: false, balance: 0, signedToday: false, days: [] };
let WALLET_ITEMS = [];

// 进入聊天室时：离线（局域网）模式下积分只在在线服务器生效 → 隐藏钱包、不签到。
// 签到由顶部「每日签到」图标按钮（积分商城图标左边）手动触发，initPoints 只读状态。
async function initPoints() {
  try {
    const info = await (await fetch('/api/lan/info')).json();
    if (info && info.lan_mode) return;
  } catch (e) { /* 老网关无此接口，继续尝试 */ }

  try {
    const r = await fetch('/api/points/me');
    if (!r.ok) return;                       // 服务端未部署积分功能
    const d = await r.json();
    if (!d.ok) return;
    POINTS.enabled = true;
    POINTS.balance = d.balance;
    POINTS.signedToday = !!d.signedToday;
    POINTS.days = d.days || [];
    const btn = $('walletBtn'); if (btn) btn.style.display = 'flex';
    const sbtn = $('signinBtn'); if (sbtn) sbtn.style.display = 'flex';
    updateSigninBtn();
  } catch (e) { /* 服务端不可用则静默跳过 */ }
}

/* 顶部「每日签到」图标按钮（在积分商城图标左边）：签过当天图标变金色 */
function updateSigninBtn(){
  const b = $('signinBtn'); if (!b) return;
  b.title = POINTS.signedToday ? '今日已签到' : '每日签到';
  b.classList.toggle('done', !!POINTS.signedToday);
}

async function doSignin(){
  const b = $('signinBtn');
  if (b) b.disabled = true;
  try {
    const r = await fetch('/api/points/signin', { method: 'POST' });
    const d = await r.json();
    if (!r.ok || !d.ok) return toast('❌ ' + (d.error || d.detail || '签到失败'));
    POINTS.enabled = true;
    POINTS.balance = d.balance;
    POINTS.signedToday = true;
    POINTS.days = d.days || [];
    if ($('walletBalance')) $('walletBalance').textContent = d.balance;
    updateSigninBtn();
    showSignin(d);
    if ($('walletModal').classList.contains('on')) refreshWallet();
    refreshMyLevel();                                   // 签到也涨经验 → 刷新等级卡
    if ($('levelModal').classList.contains('on')) loadLevelMe();
  } catch (e) { toast('❌ 签到失败'); }
  finally { if (b) b.disabled = false; }
}

function showSignin(d){
  const already = !!d.already;
  const days = d.days || [];
  const today = days.length ? days[days.length - 1] : null;
  // 今天已签过时不再显示 +0，而是显示「今天实际拿到的积分」
  const got = already ? ((today && today.status === 'signed') ? today.points : 0) : (d.points || 0);
  $('signinTitle').textContent = already ? '今日已签到' : '签到成功';
  if ($('signinPointsLabel')) $('signinPointsLabel').textContent = already ? '今日已获得' : '本次签到获得';
  let tip = already ? '今天已经签过啦，明天记得再来～' : '每日签到随机积分奖励已到账';
  if (d.streak > 0) tip += `（已连续签到 ${d.streak} 天）`;
  $('signinTip').textContent = tip;
  $('signinPoints').textContent = '+' + got;
  $('signinBalance').textContent = d.balance;
  renderSigninSteps(days);
  $('signinModal').classList.add('on');
}

/* 最近 7 天签到步骤条：已签到=实心（显示当日积分）、断签=灰底、未签=空心 */
function renderSigninSteps(days){
  const box = $('signinSteps');
  if (!box) return;
  if (!days.length) { box.innerHTML = '<div class="search-empty">暂无签到数据</div>'; return; }
  box.innerHTML = days.map(x => {
    const txt = x.status === 'signed' ? '+' + x.points : (x.status === 'missed' ? '断' : '');
    return `<div class="step${x.today ? ' is-today' : ''}" data-status="${esc(x.status)}">
      <div class="step-dot">${esc(txt)}</div>
      <div class="step-label">${esc(x.label)}<br>${esc(x.weekday)}</div>
    </div>`;
  }).join('');
}
function closeSignin() { $('signinModal').classList.remove('on'); }

function openWallet() {
  if (!POINTS.enabled) return;
  $('walletModal').classList.add('on');
  refreshWallet();
}
function closeWallet() { $('walletModal').classList.remove('on'); }

async function refreshWallet() {
  try {
    const [itemsR, logsR] = await Promise.all([
      fetch('/api/points/items'),
      fetch('/api/points/logs?limit=30'),
    ]);
    const items = await itemsR.json();
    const logs = await logsR.json();
    if (items.ok) {
      POINTS.balance = items.balance;
      $('walletBalance').textContent = items.balance;
      renderWalletItems(items.items || []);
    }
    if (logs.ok) renderWalletLogs(logs.logs || []);
  } catch (e) { toast('❌ 加载积分失败'); }
}

function renderWalletItems(items) {
  WALLET_ITEMS = items;
  const box = $('walletItems');
  if (!items.length) { box.innerHTML = '<div class="search-empty">还没有可兑换的商品</div>'; return; }
  box.innerHTML = items.map(it => {
    const img = avUrlOf(it.image) ? `<img src="${esc(avUrlOf(it.image))}" alt="">` : `<div class="ph">🎁</div>`;
    const price = Number(it.price) || 0;
    const stock = (it.stock === undefined || it.stock < 0) ? '' : (it.stock > 0 ? ` · 剩 ${it.stock} 件` : ' · 已兑完');
    return `<div class="wallet-item">${img}
      <div class="nm">${esc(it.name || '商品')}</div>
      <div class="ds">${esc(it.description || '')}</div>
      <div class="pr">${price} 积分${stock}</div>
      <button class="wallet-btn" onclick="redeemItem(${Number(it.id) || 0})" ${it.stock === 0 ? 'disabled aria-label="已兑完"' : ''}>${it.stock === 0 ? '已兑完' : '兑换'}</button>
    </div>`;
  }).join('');
}

function renderWalletLogs(logs) {
  const box = $('walletLogs');
  if (!logs.length) { box.innerHTML = '<div class="search-empty">暂无积分明细（签到、兑换、转账、系统调整都会记录在这里）</div>'; return; }
  const typeName = { signin: '每日签到', redeem: '兑换商品', transfer_in: '收到转账', transfer_out: '转出积分', admin: '系统调整' };
  box.innerHTML = logs.map(l => {
    const plus = l.delta > 0;
    const label = l.title || typeName[l.type] || '积分变动';
    const main = esc(label + (l.ref ? '（' + l.ref + '）' : '') + (l.remark && l.remark !== label ? ' · ' + l.remark : ''));
    const t = new Date(l.createdAt);
    const time = `${String(t.getMonth() + 1).padStart(2, '0')}-${String(t.getDate()).padStart(2, '0')} ${String(t.getHours()).padStart(2, '0')}:${String(t.getMinutes()).padStart(2, '0')}`;
    return `<div class="wallet-log">
      <span class="wl-main">${main}</span>
      <span class="wl-time">${esc(time)}</span>
      <span class="wl-d ${plus ? 'd-plus' : 'd-minus'}">${plus ? '+' : ''}${l.delta}</span>
    </div>`;
  }).join('');
}

const walletRedeeming = new Set();
async function redeemItem(id) {
  if (walletRedeeming.has(id)) return;
  const it = WALLET_ITEMS.find(x => x.id === id);
  const name = it ? it.name : '该商品';
  const price = it ? it.price : 0;
  if (it && it.stock === 0) return;
  if (!confirm(`确认用 ${price} 积分兑换「${name}」？`)) return;
  walletRedeeming.add(id);
  try {
    const r = await fetch('/api/points/redeem', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ itemId: id }),
    });
    const d = await r.json();
    if (!r.ok || !d.ok) return toast('❌ ' + (d.error || d.detail || '兑换失败'));
    toast('✅ 兑换成功');
    await refreshWallet();
  } catch (e) { toast('❌ 无法确认兑换结果，请先查看我的订单'); }
  finally { walletRedeeming.delete(id); }
}

let walletTransferBusy = false;
async function submitTransfer() {
  if (walletTransferBusy) return;
  const to = $('walletTo').value.trim();
  const rawAmount = $('walletAmount').value.trim();
  const amount = Number(rawAmount);
  const remark = $('walletRemark').value.trim();
  if (!to) return toast('请输入对方用户名或昵称');
  if (!/^\d+$/.test(rawAmount) || !Number.isSafeInteger(amount) || amount <= 0) return toast('转账积分必须是正整数');
  walletTransferBusy = true;
  const btn = $('walletTransferBtn'); if (btn) btn.disabled = true;
  try {
    const r = await fetch('/api/points/transfer', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ to, amount, remark }),
    });
    const d = await r.json();
    if (!r.ok || !d.ok) return toast('❌ ' + (d.error || d.detail || '转账失败'));
    toast(`✅ 已转账 ${amount} 积分给 ${d.toUsername || to}`);
    $('walletAmount').value = '';
    $('walletRemark').value = '';
    refreshWallet();
  } catch (e) { toast('❌ 无法确认转账结果，请先核对积分明细'); }
  finally { walletTransferBusy = false; if (btn) btn.disabled = false; }
}

/* ---------------- 我的订单（兑换记录 + 管理员兑现内容） ---------------- */
let MY_ORDERS = [];

function openMyOrders() {
  $('ordersModal').classList.add('on');
  refreshOrders();
}
function closeOrders() { $('ordersModal').classList.remove('on'); }

function fmtDT(ts) {
  if (!ts) return '—';
  const d = new Date(ts);
  const p = n => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}

async function refreshOrders() {
  const box = $('ordersList');
  box.innerHTML = '<div class="search-empty">加载中…</div>';
  try {
    const r = await fetch('/api/points/orders?limit=100');
    const d = await r.json();
    if (!r.ok || !d.ok) { box.innerHTML = '<div class="search-empty">加载失败，请稍后重试</div>'; return; }
    MY_ORDERS = d.orders || [];
    renderOrders();
  } catch (e) { box.innerHTML = '<div class="search-empty">加载失败，请稍后重试</div>'; }
}

function renderOrders() {
  const box = $('ordersList');
  if (!MY_ORDERS.length) { box.innerHTML = '<div class="search-empty">还没有兑换记录，去积分商城兑换试试～</div>'; return; }
  box.innerHTML = MY_ORDERS.map(o => {
    const reply = o.reply || {};
    const files = reply.files || [];
    const text = reply.text || '';
    const media = files.map(f => f.kind === 'video'
      ? `<video class="order-media" src="${esc(f.url)}" controls preload="metadata"></video>`
      : `<img class="order-media" src="${esc(f.url)}" alt="${esc(f.name || '')}" onclick="window.open(this.src)">`).join('');
    const body = (text || files.length)
      ? `<div class="order-reply">
           ${text ? `<div class="order-text">${esc(text).replace(/\n/g, '<br>')}</div>` : ''}
           ${media ? `<div class="order-media-box">${media}</div>` : ''}
           <div class="order-hint">兑现内容更新于 ${esc(fmtDT(reply.updatedAt))}</div>
         </div>`
      : '<div class="order-hint">管理员尚未兑现，请耐心等待</div>';
    return `<div class="order-card">
      <div class="order-head">
        <span class="order-name">${esc(o.itemName || '商品')}</span>
        <span class="order-status${o.status === 'issued' ? ' ok' : ''}">${esc(o.statusText || '待兑现')}</span>
      </div>
      <div class="order-sub">订单号 #${o.id} · 花费 ${esc(o.price)} 积分 · ${esc(fmtDT(o.createdAt))}</div>
      ${body}
    </div>`;
  }).join('');
}

/* ---------------- 我的等级 / 等级排行 ---------------- */
let LV_BOARD_LOADED = false;
let LV_LOGS_CACHE = false;

/* 个人中心顶部的等级入口卡 */
function renderPfLevel() {
  const badge = $('pfLevelBadge'); if (!badge) return;
  const lv = Number((ME && ME.level) || 0);
  const exp = Number((ME && ME.exp) || 0);
  const nxt = nextTh(lv);
  badge.src = lvImg(lv);
  $('pfLevelTitle').textContent = 'Lv' + lv;
  $('pfLevelSub').textContent = (nxt == null) ? ('经验 ' + exp + ' · 已满级') : ('经验 ' + exp + ' / ' + nxt);
}
async function refreshMyLevel() {
  try {
    const d = await (await fetch('/api/level/me')).json();
    if (!d.ok) return;
    LVINFO = d;
    if (ME) { ME.level = d.level; ME.exp = d.exp; }
    renderPfLevel();
  } catch (e) {}
}

function openLevel() {
  if (!ME) return;
  $('levelModal').classList.add('on');
  switchLevelTab('me');
}
function closeLevel() { $('levelModal').classList.remove('on'); }
function switchLevelTab(tab) {
  const isMe = tab !== 'board';
  $('lvTabMe').classList.toggle('on', isMe);
  $('lvTabBoard').classList.toggle('on', !isMe);
  $('lvBodyMe').classList.toggle('hidden', !isMe);
  $('lvBodyBoard').classList.toggle('hidden', isMe);
  if (isMe) loadLevelMe(); else loadLevelBoard();
}

async function loadLevelMe() {
  const logs = $('lvLogs');
  if (!LV_LOGS_CACHE) logs.innerHTML = '<div class="search-empty">加载中…</div>';
  try {
    const [meR, logsR] = await Promise.all([
      fetch('/api/level/me'),
      fetch('/api/level/logs?limit=50'),
    ]);
    const d = await meR.json();
    if (d.ok) {
      LVINFO = d;
      if (ME) { ME.level = d.level; ME.exp = d.exp; }
      renderLevelHero(d);
      renderLevelRules(d.sources || []);
      renderPfLevel();
      renderUsers();
    }
    const lg = await logsR.json();
    if (lg.ok) { renderLevelLogs(lg.logs || []); LV_LOGS_CACHE = true; }
  } catch (e) {
    logs.innerHTML = '<div class="search-empty">加载失败，请稍后重试</div>';
  }
}

function renderLevelHero(d) {
  $('lvHeroBadge').src = lvImg(d.level);
  $('lvHeroTitle').textContent = 'Lv' + d.level;
  const nxt = d.nextThreshold;
  $('lvHeroSub').textContent = d.isMax
    ? ('经验 ' + d.exp + ' · 已满级')
    : ('经验 ' + d.exp + ' / ' + nxt + '（再攒 ' + d.remain + ' 升级）');
  $('lvBar').style.width = Math.round((Number(d.ratio) || 0) * 100) + '%';
  $('lvBarCur').textContent = d.curThreshold;
  $('lvBarNext').textContent = (nxt == null) ? 'MAX' : nxt;
}

function capText(s) {
  const parts = [];
  if (s.oncePerDay) parts.push('每天 1 次');
  else if (s.dailyCountCap > 0) parts.push('每天最多 ' + s.dailyCountCap + ' 次');
  if (s.dailyCap > 0) parts.push('每天最多 ' + s.dailyCap + ' 经验');
  if (s.streakDays > 0 && s.streakMultiplier > 1) parts.push('连签 ' + s.streakDays + ' 天 ×' + s.streakMultiplier);
  return parts.join(' · ');
}
function renderLevelRules(sources) {
  const box = $('lvRules');
  if (!sources.length) { box.innerHTML = '<div class="search-empty">暂无规则</div>'; return; }
  box.innerHTML = sources.map(s => {
    const cap = capText(s);
    return `<div class="level-rule${s.enabled ? '' : ' off'}">
      <span class="lr-name">${esc(s.name)}${cap ? `<span class="lr-cap">${esc(cap)}</span>` : ''}</span>
      <span class="lr-exp">${s.enabled ? '+' + s.exp : '已关闭'}</span>
    </div>`;
  }).join('');
}

function renderLevelLogs(logs) {
  const box = $('lvLogs');
  if (!logs.length) { box.innerHTML = '<div class="search-empty">还没有经验记录，去签到 / 聊天赚经验吧～</div>'; return; }
  box.innerHTML = logs.map(l => {
    const plus = l.delta > 0;
    const main = l.title + (l.ref ? '（' + l.ref + '）' : '') + (l.remark && l.remark !== l.title ? ' · ' + l.remark : '');
    const d = new Date(l.createdAt);
    const p = n => String(n).padStart(2, '0');
    const time = `${p(d.getMonth() + 1)}-${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
    return `<div class="level-log">
      <span class="ll-main">${esc(main)}</span>
      <span class="ll-time">${esc(time)}</span>
      <span class="ll-d ${plus ? 'd-plus' : 'd-minus'}">${plus ? '+' : ''}${l.delta}</span>
    </div>`;
  }).join('');
}

async function loadLevelBoard() {
  const box = $('lvBoard');
  if (!LV_BOARD_LOADED) box.innerHTML = '<div class="search-empty">加载中…</div>';
  try {
    const d = await (await fetch('/api/level/board?limit=20')).json();
    if (!d.ok) { box.innerHTML = '<div class="search-empty">加载失败</div>'; return; }
    const list = d.board || [];
    if (!list.length) { box.innerHTML = '<div class="search-empty">还没有排行数据</div>'; return; }
    LV_BOARD_LOADED = true;
    box.innerHTML = list.map(b => {
      const nm = b.nickname || b.username || '?';
      const u = avUrlOf(b.avatar);
      const av = u
        ? `<div class="board-av" style="background-image:url('${u}')"></div>`
        : `<div class="board-av" style="background:${colorOf(nm)}">${esc(initial(nm))}</div>`;
      return `<div class="board-row${b.isMe ? ' me' : ''}${b.rank <= 3 ? ' top' + b.rank : ''}">
        <div class="board-rank">${b.rank}</div>
        ${av}
        <div class="board-name">${esc(nm)}${b.isMe ? ' <span class="self-tag">我</span>' : ''}</div>
        ${levelBadge(b.level)}
        <div class="board-exp">${b.exp}</div>
      </div>`;
    }).join('');
  } catch (e) { box.innerHTML = '<div class="search-empty">加载失败</div>'; }
}

/* ---------------- 抽卡 ---------------- */
const RARITY_CN = { normal: '普通', premium: '精品', rare: '稀有', limited: '限定五星' };
const RARITY_RANK = { normal: 0, premium: 1, rare: 2, limited: 3 };
let GACHA = { enabled: false, pools: [], curId: 0, balance: 0, rates: null, tab: 'pool' };

async function initGacha() {
  try {
    const info = await (await fetch('/api/lan/info')).json();
    if (info && info.lan_mode) return;              // 离线模式下积分不生效，抽卡同理
  } catch (e) {}
  try {
    const d = await (await fetch('/api/gacha/info')).json();
    if (!d.ok || !d.enabled || !(d.pools || []).length) return;
    GACHA.enabled = true;
    GACHA.pools = d.pools; GACHA.balance = d.balance; GACHA.rates = d.rates;
    if (!GACHA.curId) GACHA.curId = d.pools[0].id;
    const b = $('gachaBtn'); if (b) b.style.display = 'flex';
  } catch (e) {}
}

function curPool() { return GACHA.pools.find(p => p.id === GACHA.curId) || GACHA.pools[0] || null; }
function limitedPct() { const r = GACHA.rates && GACHA.rates.limitedRate; return Math.round((r == null ? 0.5 : r) * 100); }

async function openGacha() {
  if (!GACHA.enabled) return;
  $('gachaModal').classList.add('on');
  await refreshGacha();
  selectGachaTab(GACHA.tab);
}
function closeGacha() { $('gachaModal').classList.remove('on'); }

async function refreshGacha() {
  try {
    const d = await (await fetch('/api/gacha/info')).json();
    if (!d.ok) return;
    GACHA.pools = d.pools || []; GACHA.balance = d.balance; GACHA.rates = d.rates;
    if (!GACHA.pools.some(p => p.id === GACHA.curId)) GACHA.curId = GACHA.pools[0] ? GACHA.pools[0].id : 0;
    $('gachaBalance').textContent = d.balance;
    renderGachaTabs();
  } catch (e) {}
}

function renderGachaTabs() {
  const poolTabs = GACHA.pools.map(p =>
    `<button class="${GACHA.tab !== 'logs' && p.id === GACHA.curId ? 'on' : ''}" onclick="pickPool(${p.id})">${esc(p.name)}</button>`).join('');
  $('gachaTabs').innerHTML = poolTabs +
    `<button class="${GACHA.tab === 'logs' ? 'on' : ''}" onclick="selectGachaTab('logs')">我的记录</button>`;
}
function pickPool(id) { GACHA.curId = id; GACHA.tab = 'pool'; selectGachaTab('pool'); }

function selectGachaTab(tab) {
  GACHA.tab = tab === 'logs' ? 'logs' : 'pool';
  renderGachaTabs();
  const isLogs = GACHA.tab === 'logs';
  $('gachaPoolPanel').classList.toggle('hidden', isLogs);
  $('gachaLogPanel').classList.toggle('hidden', !isLogs);
  $('gachaFoot').classList.toggle('hidden', isLogs);
  if (isLogs) loadGachaLogs(); else renderGachaPool();
}

function gachaPrizeHTML(p) {
  const u = avUrlOf(p.image);
  const img = u ? `<img src="${esc(u)}" alt="" loading="lazy">`
    : `<div class="gp-ph">${p.kind === 'exp' ? '✨' : (p.kind === 'points' ? '💎' : '🎁')}</div>`;
  const label = p.kind === 'physical' ? esc(p.name || '实物奖品')
    : (p.kind === 'points' ? (p.value + ' 积分') : (p.value + ' 经验'));
  const stock = (p.kind === 'physical' && p.stock >= 0)
    ? `<span class="gp-stock">${p.stock > 0 ? ('剩 ' + p.stock) : '已兑完'}</span>` : '';
  return `<div class="gp-item r-${p.rarity}">${img}<div class="gp-name">${label}</div>${stock}</div>`;
}

function renderGachaPool() {
  const p = curPool();
  if (!p) {
    $('gachaPity').innerHTML = '<div class="search-empty">暂无可用卡池</div>';
    $('gachaPrizes').innerHTML = '';
    return;
  }
  const st = p.state || {};
  const hard = st.hard || 90, soft = st.softStart || 74, pn = st.pity5 || 0;
  const pct = Math.max(0, Math.min(100, Math.round((pn / hard) * 100)));
  $('gachaPity').innerHTML = `
    <div class="gp-row"><span>距离稀有保底</span><b>${st.toPity != null ? st.toPity : Math.max(hard - pn, 0)} 抽</b></div>
    <div class="gp-bar"><i style="width:${pct}%"></i></div>
    <div class="gp-sub">已累计 ${pn} / ${hard} 抽未出稀有；精品保底 ${Math.max(10 - (st.pity4 || 0), 0)} 抽内必出精品以上</div>
    <div class="gp-sub">稀有基础概率 0.6%，第 ${soft} 抽起递增，第 ${hard} 抽必出；五星有 ${limitedPct()}% 为限定${st.guaranteed ? ' · <span class="gp-guard">大保底：下次稀有必为限定</span>' : ''}</div>`;
  const groups = {};
  (p.prizes || []).forEach(x => { (groups[x.rarity] = groups[x.rarity] || []).push(x); });
  const order = ['limited', 'rare', 'premium', 'normal'];
  const html = order.filter(r => groups[r]).map(r =>
    `<div class="gp-group"><div class="gp-gtitle r-${r}">${RARITY_CN[r]} · ${groups[r].length}</div>
      <div class="gp-items">${groups[r].map(gachaPrizeHTML).join('')}</div></div>`).join('');
  $('gachaPrizes').innerHTML = html || '<div class="search-empty">该卡池还没有配置奖品</div>';
  $('gachaOneCost').textContent = (p.cost1 || 0) + ' 积分';
  $('gachaTenCost').textContent = (p.cost10 || 0) + ' 积分';
}

async function drawGacha(times) {
  const p = curPool(); if (!p) return;
  const cost = times === 10 ? (p.cost10 || 0) : (p.cost1 || 0);
  if (cost > 0 && GACHA.balance < cost) return toast('积分不足，需要 ' + cost + ' 积分');
  const btns = [$('gachaOne'), $('gachaTen')];
  btns.forEach(b => b && (b.disabled = true));
  try {
    const r = await fetch('/api/gacha/draw', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ poolId: p.id, times }),
    });
    const d = await r.json();
    if (!r.ok || !d.ok) return toast('❌ ' + (d.error || d.detail || '抽卡失败'));
    GACHA.balance = d.balance;
    $('gachaBalance').textContent = d.balance;
    const cp = GACHA.pools.find(x => x.id === p.id); if (cp) cp.state = d.state;
    if (POINTS.enabled) { POINTS.balance = d.balance; if ($('walletBalance')) $('walletBalance').textContent = d.balance; }
    if (GACHA.tab === 'pool') renderGachaPool();
    if ($('walletModal').classList.contains('on')) refreshWallet();
    refreshMyLevel();                                 // 抽到经验奖品会涨经验
    showGachaResult(d.results || []);
  } catch (e) { toast('❌ 抽卡失败'); }
  finally { btns.forEach(b => b && (b.disabled = false)); }
}

function showGachaResult(results) {
  if (!results.length) return;
  const best = results.reduce((a, b) => (RARITY_RANK[b.rarity] > RARITY_RANK[a.rarity] ? b : a), results[0]);
  const box = $('grCards');
  box.className = 'gr-cards ' + (results.length > 1 ? 'ten' : 'one');
  box.innerHTML = results.map((r, i) => {
    const u = avUrlOf(r.image);
    const img = u ? `<img src="${esc(u)}" alt="">`
      : `<div class="gr-ph">${r.kind === 'exp' ? '✨' : (r.kind === 'points' ? '💎' : '🎁')}</div>`;
    const label = r.kind === 'physical' ? esc(r.name || '实物奖品') : esc(r.label || '');
    const lim = r.isLimited ? '<div class="gr-lim">限定</div>' : '';
    return `<div class="gr-card r-${r.rarity}" style="animation-delay:${i * 55}ms">
      <div class="gr-rar">${esc(r.rarityName || RARITY_CN[r.rarity] || '')}</div>
      ${img}<div class="gr-name">${label}</div>${lim}</div>`;
  }).join('');
  $('gachaResult').classList.add('on');
  if (RARITY_RANK[best.rarity] >= 2) toast(best.isLimited ? '🎉 恭喜抽到【限定五星】！' : '✨ 出稀有啦！');
}
function closeGachaResult() { $('gachaResult').classList.remove('on'); }

async function loadGachaLogs() {
  const box = $('gachaLogs');
  box.innerHTML = '<div class="search-empty">加载中…</div>';
  try {
    const d = await (await fetch('/api/gacha/logs?limit=60')).json();
    if (!d.ok) { box.innerHTML = '<div class="search-empty">加载失败</div>'; return; }
    const logs = d.logs || [];
    if (!logs.length) { box.innerHTML = '<div class="search-empty">还没有抽卡记录</div>'; return; }
    box.innerHTML = logs.map(l => {
      const t = new Date(l.createdAt); const p = n => String(n).padStart(2, '0');
      const time = `${p(t.getMonth() + 1)}-${p(t.getDate())} ${p(t.getHours())}:${p(t.getMinutes())}`;
      const main = (l.kind === 'physical' ? (l.name || '实物奖品')
        : (l.kind === 'points' ? (l.value + ' 积分') : (l.value + ' 经验')))
        + (l.isLimited ? ' · 限定' : '') + (l.pullNo ? '（第 ' + l.pullNo + ' 抽）' : '');
      return `<div class="gacha-log">
        <span class="gl-rar r-${l.rarity}">${esc(l.rarityName || '')}</span>
        <span class="gl-main">${esc(l.poolName || '')} · ${esc(main)}</span>
        <span class="gl-time">${esc(time)}</span>
      </div>`;
    }).join('');
  } catch (e) { box.innerHTML = '<div class="search-empty">加载失败</div>'; }
}

/* ---------------- 群红包 ---------------- */
let RP = { asset: 'points', mode: 'random', curId: 0, timer: 0 };
const RP_UNIT = { points: '积分', exp: '经验' };

/* 入口按钮：离线（局域网）模式下积分/经验红包都依赖在线服务器，故隐藏 */
async function initRedPacket() {
  try {
    const info = await (await fetch('/api/lan/info')).json();
    if (info && info.lan_mode) return;
  } catch (e) {}
  const b = $('rpBtn'); if (b) b.style.display = 'flex';
}

/* 消息气泡里的红包卡片 */
function rpCardHTML(m) {
  const id = Number(m.redpacketId || (m.redpacket && m.redpacket.id) || 0);
  const info = (m.redpacket && typeof m.redpacket === 'object') ? m.redpacket : null;
  const st = (info && info.status) ? info.status : 'active';
  const title = info ? (info.remark || '恭喜发财，大吉大利') : '群红包';
  const sub = info ? (info.assetName + '红包 · ' + info.count + '个') : '点击查看详情';
  const label = st === 'done' ? '已领完' : (st === 'expired' ? '已过期' : '领取');
  return `<div class="rp-bubble ${st}" data-rpid="${id}" onclick="openRP(${id})">
    <div class="rp-ico">🧧</div>
    <div class="rp-txt"><div class="rp-title">${esc(title)}</div><div class="rp-sub">${esc(sub)}</div></div>
    <div class="rp-go">${esc(label)}</div>
  </div>`;
}

/* 用完整红包信息回填气泡（详情加载后 / 领到后） */
function updateRPCardDom(p) {
  if (!p || !p.id) return;
  document.querySelectorAll('.rp-bubble[data-rpid="' + p.id + '"]').forEach(el => {
    el.classList.remove('active', 'done', 'expired');
    el.classList.add(p.status || 'active');
    const t = el.querySelector('.rp-title'); if (t) t.textContent = p.remark || '恭喜发财，大吉大利';
    const s = el.querySelector('.rp-sub'); if (s) s.textContent = p.assetName + '红包 · ' + p.count + '个';
    const g = el.querySelector('.rp-go');
    if (g) g.textContent = p.status === 'done' ? '已领完'
      : p.status === 'expired' ? '已过期'
      : (p.canGrab ? '领取' : (p.myAmount != null ? '已领取' : '查看'));
  });
}

/* 有人领取的红包广播：状态变化时更新所有气泡；详情弹窗打开中则实时刷新 */
function patchRPCard(packetId, grabbedCount, status) {
  const id = Number(packetId || 0); if (!id) return;
  const st = status || 'active';
  document.querySelectorAll('.rp-bubble[data-rpid="' + id + '"]').forEach(el => {
    el.classList.remove('active', 'done', 'expired');
    el.classList.add(st);
    const g = el.querySelector('.rp-go');
    if (g) g.textContent = st === 'done' ? '已领完' : (st === 'expired' ? '已过期' : '领取');
  });
  if (RP.curId === id && $('rpModal') && $('rpModal').classList.contains('on')) loadRP(id, true);
}

/* ---- 发红包 ---- */
function openSendRP() {
  if (currentRoom && currentRoom !== 'group') openRoom('group');   // 红包只发群聊
  RP.asset = 'points'; RP.mode = 'random';
  ['rpTotal', 'rpPer', 'rpCount', 'rpRemark'].forEach(id => { const el = $(id); if (el) el.value = ''; });
  $('rpSendModal').classList.add('on');
  syncRPSendUI();
}
function closeRpSend() { $('rpSendModal').classList.remove('on'); }
function setRPKind(a) { RP.asset = (a === 'exp' ? 'exp' : 'points'); syncRPSendUI(); }
function setRPMode(m) { RP.mode = (m === 'fixed' ? 'fixed' : 'random'); syncRPSendUI(); }

function syncRPSendUI() {
  const admin = !!(ME && ME.isAdmin);
  if (RP.asset === 'exp' && !admin) RP.asset = 'points';           // 非管理员回退到积分红包
  $('rpKindPoints').classList.toggle('on', RP.asset === 'points');
  const expBtn = $('rpKindExp');
  if (expBtn) { expBtn.classList.toggle('on', RP.asset === 'exp'); expBtn.disabled = !admin; }
  $('rpModeRandom').classList.toggle('on', RP.mode === 'random');
  $('rpModeFixed').classList.toggle('on', RP.mode === 'fixed');
  const fixed = RP.mode === 'fixed';
  $('rpTotalWrap').style.display = fixed ? 'none' : '';
  $('rpPerWrap').style.display = fixed ? '' : 'none';
  const u = RP_UNIT[RP.asset];
  $('rpUnit1').textContent = u; $('rpUnit2').textContent = u;
  const cnt = Math.max(0, Math.floor(Number($('rpCount').value) || 0));
  const total = fixed
    ? Math.max(0, Math.floor(Number($('rpPer').value) || 0)) * cnt
    : Math.max(0, Math.floor(Number($('rpTotal').value) || 0));
  const hint = $('rpCostHint');
  if (RP.asset === 'exp') {
    hint.textContent = '管理员发放经验红包不扣除任何余额';
  } else if (admin) {
    hint.textContent = '管理员发放积分红包不扣除自身余额' + (total ? '（本次发放 ' + total + ' 积分）' : '');
  } else if (total > 0) {
    hint.textContent = '将从你的余额扣除 ' + total + ' 积分（当前余额 ' + (POINTS.balance || 0) + '）';
  } else {
    hint.textContent = '当前积分余额 ' + (POINTS.balance || 0);
  }
}

async function submitRP() {
  const cnt = Math.floor(Number($('rpCount').value) || 0);
  const fixed = RP.mode === 'fixed';
  const total = fixed ? 0 : Math.floor(Number($('rpTotal').value) || 0);
  const per = fixed ? Math.floor(Number($('rpPer').value) || 0) : 0;
  const remark = ($('rpRemark').value || '').trim();
  if (cnt < 1) return toast('请填写红包个数');
  if (fixed) { if (per < 1) return toast('请填写单个数量'); }
  else if (total < cnt) return toast('随机红包总额不能小于个数（每人至少 1）');
  const btn = $('rpSendBtn'); if (btn) btn.disabled = true;
  try {
    const r = await fetch('/api/redpacket/send', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ asset: RP.asset, mode: RP.mode, total, per, count: cnt, remark }),
    });
    const d = await r.json();
    if (!r.ok || !d.ok) return toast('❌ ' + (d.error || d.detail || '发送失败'));
    if (typeof d.balance === 'number') {
      POINTS.balance = d.balance;
      if ($('walletBalance')) $('walletBalance').textContent = d.balance;
    }
    closeRpSend();
    toast('🧧 红包已发出，快抢！');
    if ($('walletModal').classList.contains('on')) refreshWallet();
    RP.asset = 'points'; RP.mode = 'random';
  } catch (e) { toast('❌ 发送失败'); }
  finally { if (btn) btn.disabled = false; }
}

/* ---- 红包详情 / 领取 ---- */
function openRP(id) {
  id = Number(id || 0); if (!id) return;
  RP.curId = id;
  $('rpModal').classList.add('on');
  $('rpBody').innerHTML = '<div class="search-empty">加载中…</div>';
  loadRP(id);
}
function closeRP() { $('rpModal').classList.remove('on'); }

async function loadRP(id, silent) {
  try {
    const r = await fetch('/api/redpacket/' + id);
    const d = await r.json();
    if (!r.ok || !d.ok) {
      if (!silent) $('rpBody').innerHTML = '<div class="search-empty">' + esc(d.error || d.detail || '红包不存在') + '</div>';
      return;
    }
    renderRP(d.packet);
  } catch (e) { if (!silent) $('rpBody').innerHTML = '<div class="search-empty">网络错误</div>'; }
}

function renderRP(p) {
  const best = (p.grabs || []).reduce((m, g) => Math.max(m, g.amount), 0);
  let luckyShown = false;
  const rows = (p.grabs || []).map(g => {
    let tag = '';
    if (g.amount === best && best > 0 && !luckyShown) { luckyShown = true; tag = ' 🍀'; }
    return `<div class="rp-grab"><span class="rp-gn">${esc(g.name)}${tag}</span><span class="rp-ga">${g.amount} ${esc(p.assetName)}</span></div>`;
  }).join('');
  const statusTxt = p.status === 'done' ? ' · 已领完' : (p.status === 'expired' ? ' · 已过期' : '');
  const head = `<div class="rp-head">
      <div class="rp-from">来自 ${esc(p.senderName)}${p.isAdminFree ? ' · 管理员红包' : ''}</div>
      <div class="rp-remark">${esc(p.remark || '恭喜发财，大吉大利')}</div>
      <div class="rp-big">${esc(p.assetName)}红包${p.mode === 'fixed' ? '（固定 ' + p.per + '/个）' : '（拼手气）'} · 共 ${p.count} 个${statusTxt}</div>
    </div>`;
  let act = '';
  if (p.canGrab) act = `<button class="rp-open-btn" onclick="doGrabRP(${p.id})">开</button>`;
  else if (p.myAmount != null) act = `<div class="rp-mine">你抢到了 <b>${p.myAmount}</b> ${esc(p.assetName)}</div>`;
  else if (p.isMine) act = `<div class="rp-hint">这是你发出的红包</div>`;
  else if (p.status === 'done') act = `<div class="rp-hint">来晚了，红包已被抢光</div>`;
  else if (p.status === 'expired') act = `<div class="rp-hint">这个红包已经过期</div>`;
  $('rpBody').innerHTML = head + act +
    `<div class="rp-list-title">领取记录 ${p.grabbedCount}/${p.count}${p.grabbedAmount ? ' · 已领 ' + p.grabbedAmount + ' ' + esc(p.assetName) : ''}</div>
     <div class="rp-list">${rows || '<div class="rp-grab"><span class="rp-gn">还没有人领取</span></div>'}</div>
     <div class="rp-hint">每人限领 1 次 · 24 小时未领完自动退回发包者</div>`;
  updateRPCardDom(p);
}

async function doGrabRP(id) {
  id = Number(id || 0); if (!id) return;
  const btns = document.querySelectorAll('#rpBody .rp-open-btn');
  btns.forEach(b => b.disabled = true);
  try {
    const r = await fetch('/api/redpacket/' + id + '/grab', { method: 'POST' });
    const d = await r.json();
    if (!r.ok || !d.ok) { toast('❌ ' + (d.error || d.detail || '领取失败')); await loadRP(id, true); return; }
    if (typeof d.balance === 'number') {
      POINTS.balance = d.balance;
      if ($('walletBalance')) $('walletBalance').textContent = d.balance;
    }
    const pk = d.packet || {};
    const amt = (d.amount != null ? d.amount : pk.myAmount) || 0;
    if (d.already) toast('你已经领过这个红包了');
    else showRpPop(amt, pk.assetName || '积分', pk.asset);
    if (pk.asset === 'exp') refreshMyLevel();
    else if ($('walletModal').classList.contains('on')) refreshWallet();
    await loadRP(id, true);
  } catch (e) { toast('❌ 领取失败'); }
  finally { btns.forEach(b => b.disabled = false); }
}

function showRpPop(amount, assetName, asset) {
  const pop = $('rpGrabPop'); if (!pop) return;
  $('rpPopNum').textContent = '+' + amount;
  $('rpPopTxt').textContent = asset === 'exp' ? ('经验 +' + amount + ' 已到账') : ('已存入 ' + amount + ' ' + assetName);
  pop.classList.add('on');
  clearTimeout(RP.timer);
  RP.timer = setTimeout(hideRpPop, 1700);
}
function hideRpPop() { const pop = $('rpGrabPop'); if (pop) pop.classList.remove('on'); }

['rpTotal', 'rpPer', 'rpCount'].forEach(id => { const el = $(id); if (el) el.addEventListener('input', syncRPSendUI); });

/* ---------------- 全局：Esc 关闭当前打开的弹窗 / 浮层 ---------------- */
(function bindGlobalEsc() {
  document.addEventListener('keydown', function (e) {
    if (e.key !== 'Escape') return;
    var closed = false;
    if ($('headExtra').classList.contains('on')) { closeHeadMore(); closed = true; }
    if ($('searchModal').classList.contains('on')) { closeSearch(); closed = true; }
    document.querySelectorAll('.modal.on').forEach(function (m) { m.classList.remove('on'); closed = true; });
    var gr = $('gachaResult'); if (gr && gr.classList.contains('on')) { gr.classList.remove('on'); closed = true; }
    var sp = $('stickerModal'); if (sp && sp.classList.contains('on')) { sp.classList.remove('on'); closed = true; }
    if (closed) { e.preventDefault(); scheduleMarkVisibleRead(); }
  });
})();

/* ---------------- 启动 ---------------- */
(async function boot() {
  try {
    loadInviteInfo();                    // 登录页也要知道是否需要邀请码
    const r = await fetch('/api/me');
    const d = await r.json();
    if (d.ok && d.user) { ME = d.user; enterApp(); }
  } catch (e) {}
})();
