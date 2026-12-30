/* =========================================================
   「今天吃点啥」前端逻辑
   - 纯原生 JS，无任何外部库 / CDN
   - 全部接口走相对路径（同源，自动带 cookie）
   - 渲染一律 esc 转义文本；图片仅放行 /uploads/ 或 https://
   ========================================================= */
'use strict';

/* ============================ 基础工具 ============================ */
var $ = function (s) { return document.querySelector(s); };
var $$ = function (s) { return Array.prototype.slice.call(document.querySelectorAll(s)); };

function esc(v) {
  return String(v == null ? '' : v).replace(/[&<>"']/g, function (c) {
    return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
  });
}

/* 安全过滤：只允许同源 /uploads/ 或 https:// 开头的图片地址 */
function safeUrl(u) {
  u = String(u || '');
  return (u.indexOf('/uploads/') === 0 || u.indexOf('https://') === 0) ? u : '';
}

function imgTag(url, alt, cls, status) {
  var s = safeUrl(url);
  if (!s) {
    var pending = (status === 'queued' || status === 'running');
    return '<div class="img-ph' + (pending ? ' img-pending' : '') + ' ' + (cls || '') + '"' +
      (pending ? ' data-ai-pending="1"' : '') + '>' +
      (pending ? '<span class="img-pending-txt">AI 配图中…</span>' : '') + '</div>';
  }
  return '<img src="' + esc(s) + '" alt="' + esc(alt || '') + '" loading="lazy" class="' + (cls || '') + '">';
}

function initials(name) {
  var n = String(name || '?').trim();
  return (n.charAt(0) || '?').toUpperCase();
}
var AV_COLORS = ['#FFB020', '#FF8A00', '#FFC53D', '#E06A00', '#FFA726', '#F0A34A'];
function avColor(id) {
  var s = String(id || ''), h = 0;
  for (var i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) >>> 0;
  return AV_COLORS[h % AV_COLORS.length];
}
function avatarHtml(u) {
  u = u || {};
  var url = safeUrl(u.avatar);
  if (url) return '<img class="rv-av" src="' + esc(url) + '" alt="" loading="lazy">';
  return '<div class="rv-av rv-av-txt" style="background:' + avColor(u.id) + '">' + esc(initials(u.nickname || u.username)) + '</div>';
}

function starsHtml(n) {
  var s = '';
  for (var i = 1; i <= 5; i++) s += (i <= n ? '★' : '☆');
  return s;
}
function storeRatingHtml(r) {
  if (r === null || r === undefined || r === '') return '<span class="rating-none">暂无评分</span>';
  var v = Number(r);
  if (isNaN(v)) return '<span class="rating-none">暂无评分</span>';
  return '<span class="stars">' + starsHtml(Math.round(v)) + ' ' + v.toFixed(1) + '</span>';
}
function reviewStars(r) {
  if (r === null || r === undefined || r === '') return '';
  return '<span class="stars">' + starsHtml(Math.round(Number(r))) + '</span>';
}
function ratingText(r) {
  if (r === null || r === undefined || r === '') return '暂无评分';
  var v = Number(r);
  return isNaN(v) ? '暂无评分' : v.toFixed(1);
}
function money(v) {
  var n = Number(v || 0);
  return isNaN(n) ? '0' : (Math.round(n * 100) / 100);
}

function fmtTime(ms) {
  var n = Number(ms);
  if (!n) return '';
  var d = new Date(n), now = new Date(), diff = (now - d) / 1000;
  if (diff < 60) return '刚刚';
  if (diff < 3600) return Math.floor(diff / 60) + '分钟前';
  if (diff < 86400) return Math.floor(diff / 3600) + '小时前';
  if (diff < 86400 * 7) return Math.floor(diff / 86400) + '天前';
  return d.toLocaleDateString('zh-CN');
}

function toast(msg) {
  var t = $('#toast');
  t.textContent = msg;
  t.classList.add('show');
  clearTimeout(t._timer);
  t._timer = setTimeout(function () { t.classList.remove('show'); }, 1900);
}

/* ============================ 请求层 ============================ */
async function API(path, opt) {
  opt = opt || {};
  var init = { method: opt.method || 'GET', credentials: 'same-origin', headers: {} };
  if (opt.signal) init.signal = opt.signal;
  if (opt.json !== undefined) {
    init.body = JSON.stringify(opt.json);
    init.headers['Content-Type'] = 'application/json';
  } else if (opt.body !== undefined) {
    init.body = opt.body;
  }
  if (opt.headers) {
    for (var k in opt.headers) init.headers[k] = opt.headers[k];
  }
  var res = await fetch(path, init);
  var data = {};
  var txt = '';
  try { txt = await res.text(); } catch (e) { txt = ''; }
  if (txt) { try { data = JSON.parse(txt); } catch (e) { data = {}; } }
  if (data && data.ok === false) {
    var e1 = new Error(data.error || '操作失败');
    e1.status = res.status;
    throw e1;
  }
  if (!res.ok) {
    var m = (data && (data.error || data.detail)) || ('请求失败 (' + res.status + ')');
    var e2 = new Error(typeof m === 'string' ? m : '请求失败');
    e2.status = res.status;
    throw e2;
  }
  return data;
}

/* 上传前压缩：转 webp、质量 0.7、最长边限制 1600px（等比）。失败/不支持则返回 null，回退原图。 */
function compressImage(file, maxSide, quality) {
  return new Promise(function (resolve) {
    try {
      if (!file || !/^image\//.test(file.type || '')) { resolve(null); return; }
      var reader = new FileReader();
      reader.onload = function () {
        var im = new Image();
        im.onload = function () {
          try {
            var w = im.naturalWidth || im.width;
            var h = im.naturalHeight || im.height;
            if (!w || !h) { resolve(null); return; }
            var scale = Math.min(1, maxSide / Math.max(w, h));
            var dw = Math.max(1, Math.round(w * scale));
            var dh = Math.max(1, Math.round(h * scale));
            var c = document.createElement('canvas');
            c.width = dw; c.height = dh;
            var g = c.getContext('2d');
            g.drawImage(im, 0, 0, dw, dh);
            c.toBlob(function (blob) {
              resolve((blob && /webp/.test(blob.type)) ? blob : null);
            }, 'image/webp', quality);
          } catch (e) { resolve(null); }
        };
        im.onerror = function () { resolve(null); };
        im.src = reader.result;
      };
      reader.onerror = function () { resolve(null); };
      reader.readAsDataURL(file);
    } catch (e) { resolve(null); }
  });
}

async function uploadImage(file) {
  var name = 'eat-' + Date.now() + '.webp';
  var blob = await compressImage(file, 1600, 0.7);
  var up = file;
  if (blob) {
    try { up = new File([blob], name, { type: 'image/webp' }); }
    catch (e) { up = blob; }
  } else {
    name = file.name || ('eat-' + Date.now());
  }
  var fd = new FormData();
  fd.append('file', up, name);
  var r = await API('/api/eat/upload', { method: 'POST', body: fd });
  return r.url || '';
}

/* ============================ 状态 ============================ */
var state = { me: null, users: [], stores: [], dishes: [], reviews: [], wall: [], task: null, overridden: false, period: 'month' };
var currentTab = 'home';
var currentStore = null;
var currentStoreDishes = [];
var spinning = false, savingTask = false, pickingStore = false;
var wheelMode = 'food', drinkGroup = '全部', lastDrink = '', spinSerial = 0, spinAnim = null, spinFace = null;
var storeNavSeq = 0, summarySeq = 0, formSession = null;
var reviewSeq=0, reviewOffset=0, reviewMore=false, reviewLoading=false;
var drinkMemory = Object.create(null);
var wheelDefs=[], wheelDishes=[], wheelReady=false, wheelFetchSeq=0, wheelBusy=false, wheelTimer=null, wheelDraft=null, wheelMembers=[], memberSeq=0;
var wheelRotation = -Math.PI / 2;
var reviewDraft = { parentId: null, storeId: null, dishId: null, rating: 0, image: '', images: [] };
var RV_MAX_IMGS = 9;
var formSave = null;
var formData = {};
var infoPrimaryFn = null;
var infoSecondaryFn = null, infoWaitForPrimary = false;

/* ============================ 登录 / 会话 ============================ */
function deviceId() {
  var d = null;
  try { d = localStorage.getItem('eat.device'); } catch (e) { d = null; }
  if (!d) {
    d = 'web-' + Math.random().toString(36).slice(2) + Date.now().toString(36);
    try { localStorage.setItem('eat.device', d); } catch (e) {}
  }
  return d;
}

function needLogin() {
  if(window.EatInviteShare) window.EatInviteShare.close();
  stopWheelPolling(); wheelFetchSeq++;wheelBusy=false;wheelReady=false;wheelDefs=[];wheelDishes=[];wheelDraft=null;memberSeq++;wheelMembers=[];clearWheelEditorFields();stopSpin(); storeNavSeq++; summarySeq++; reviewSeq++;reviewLoading=false;reviewMore=false;reviewOffset=0; formSession = null;
  state.me = null; wheelMode = 'food'; drinkGroup = '全部'; lastDrink = '';
  currentStore = null; currentStoreDishes = []; state.stores = []; state.dishes = [];
  state.task = null; state.overridden = false; state.reviews = []; state.wall = []; state.users = [];
  $$('.mask.show,.viewer-mask.show').forEach(function(el){el.classList.remove('show');});
  reviewDraft = null;
  $('#reviewMask').classList.remove('show');
  $('#infoMask').classList.remove('show');
  $('#resultArea').innerHTML = '';
  if (typeof stopImgPolling === 'function') stopImgPolling();
  $('#loginScreen').style.display = 'flex';
  $('#app').style.display = 'none';
}

function fail(e) {
  if (e && e.status === 401) { needLogin(); toast('登录已失效，请重新登录'); return; }
  toast((e && e.message) ? e.message : '操作失败');
}

function updateHeaderUser() {
  var el = $('#hdAvatar');
  if (state.me) {
    var url = safeUrl(state.me.avatar);
    el.innerHTML = url ? '<img src="' + esc(url) + '" alt="">' : esc(initials(state.me.nickname || state.me.username));
    el.title = state.me.nickname || '';
  } else {
    el.textContent = '🍜';
  }
}

async function init() {
  try {
    var r = await API('/api/me');
    state.me = (r && r.user) ? r.user : null;
  } catch (e) { state.me = null; }
  if (state.me) enterApp(); else needLogin();
}

function enterApp() {
  $('#loginScreen').style.display = 'none';
  $('#app').style.display = 'block';
  updateHeaderUser();
  var previous=drinkRead("mode");wheelMode=previous==="drink" || /^custom:\d+$/.test(previous)?previous:"food";
  renderWheelControls();
  boot();
}

async function doLogin() {
  var username = $('#loginUser').value.trim();
  var password = $('#loginPass').value;
  var errEl = $('#loginErr');
  errEl.textContent = '';
  if (!username || !password) { errEl.textContent = '请填写用户名和密码'; return; }
  var btn = $('#loginBtn');
  btn.disabled = true;
  try {
    var r = await API('/api/login', { method: 'POST', json: { username: username, password: password, deviceId: deviceId() } });
    state.me = r.user;
    $('#loginPass').value = '';
    enterApp();
  } catch (e) {
    errEl.textContent = (e && e.message) ? e.message : '登录失败';
  } finally {
    btn.disabled = false;
  }
}

$('#loginBtn').addEventListener('click', doLogin);
$('#loginPass').addEventListener('keydown', function (e) { if (e.key === 'Enter') doLogin(); });

$('#logoutBtn').addEventListener('click', async function () {
  try { await API('/api/logout', { method: 'POST' }); } catch (e) { if (e.status !== 401) { fail(e); return; } }
  needLogin();
  toast('已退出登录');
});

/* ============================ 启动 / 数据加载 ============================ */
async function boot() {
  try {
    await loadStores();
    await loadDishes();
  } catch (e) { fail(e); }
  loadUsers().catch(function () {});
  showTab('home');
  await popTaskOnLoad();
}

async function loadUsers() {
  try {
    var r = await API('/api/eat/users');
    state.users = r.users || [];
  } catch (e) {
    state.users = [];
  }
}

async function popTaskOnLoad() {
  try {
    var r = await API('/api/eat/task');
    state.task = r.task || null;
    state.overridden = !!r.overridden;
    syncTaskMode();
    if (state.task) showTaskModal();
  } catch (e) { /* 未登录等情况忽略 */ }
}

async function loadStores() {
  var r = await API('/api/eat/stores');
  state.stores = r.stores || [];
  renderHome();
  if (hasPendingImages()) startImgPolling();
}
async function loadDishes() {
  var r = await API('/api/eat/dishes');
  state.dishes = r.dishes || [];
  drawWheel();
  if (hasPendingImages()) startImgPolling();
}

/* ---------- AI 配图：排队/生成中时轮询刷新 ---------- */
var imgPollTimer = null;
var imgPollTicks = 0;

function isImgPending(x) {
  return !!x && (x.imageStatus === 'queued' || x.imageStatus === 'running');
}
function hasPendingImages() {
  var i;
  for (i = 0; i < (state.stores || []).length; i++) if (isImgPending(state.stores[i])) return true;
  for (i = 0; i < (state.dishes || []).length; i++) if (isImgPending(state.dishes[i])) return true;
  if (isImgPending(currentStore)) return true;
  for (i = 0; i < (currentStoreDishes || []).length; i++) if (isImgPending(currentStoreDishes[i])) return true;
  return false;
}
function startImgPolling() {
  if (imgPollTimer) return;
  imgPollTicks = 0;
  imgPollTimer = setInterval(async function () {
    imgPollTicks++;
    try {
      await loadStores();
      await loadDishes();
      if (currentStore && $('#page-store').classList.contains('active')) await refreshStore();
    } catch (e) { /* 忽略：下一轮再试 */ }
    if (imgPollTicks >= 40 || !hasPendingImages()) stopImgPolling();
  }, 3000);
}
function stopImgPolling() {
  if (imgPollTimer) { clearInterval(imgPollTimer); imgPollTimer = null; }
}
async function refreshStore() {
  if (!currentStore) return;
  try {
    var seq = storeNavSeq, id = currentStore.id;
    var r = await API('/api/eat/stores/' + encodeURIComponent(id) + '/dishes');
    if (seq !== storeNavSeq || !currentStore || String(id) !== String(currentStore.id) || !$('#page-store').classList.contains('active')) return;
    currentStore = r.store;
    currentStoreDishes = r.dishes || [];
    renderStore();
  } catch (e) { /* 忽略 */ }
}
function syncReviewMore(){
  ['#reviewMore','#mineMore'].forEach(function(id){
    var el=$(id);el.hidden=!reviewMore;el.disabled=reviewLoading;
    el.textContent=reviewLoading?'加载中…':(id==='#mineMore'?'继续查找更早的记录':'加载更早的评价');
  });
}
async function loadReviews(append) {
  if(append && (reviewLoading || !reviewMore)) return;
  var owner=state.me, seq=++reviewSeq, offset=append?reviewOffset:0;
  reviewLoading=true;syncReviewMore();
  try{
    var r=await API('/api/eat/reviews?limit=50&offset='+offset);
    if(seq!==reviewSeq || owner!==state.me)return;
    var rows=r.reviews || [], items=append?state.reviews.slice():[], ids=new Set(items.map(function(x){return String(x.id);}));
    rows.forEach(function(x){var id=String(x.id);if(!ids.has(id)){items.push(x);ids.add(id);}});
    state.reviews=items;reviewOffset=offset+rows.length;reviewMore=!!r.hasMore && rows.length>0;
    renderReviews();renderMyReviews();
  }finally{if(seq===reviewSeq){reviewLoading=false;syncReviewMore();}}
}
['#reviewMore','#mineMore'].forEach(function(id){$(id).addEventListener('click',function(){loadReviews(true).catch(fail);});});

/* ============================ 页面切换 ============================ */
/* 手机返回键：把「首页 → 店铺 → 菜品」的层级写进浏览器历史，返回时逐级回退 */
function navState() { return window.history.state || {}; }
function pushPage(st) { try { window.history.pushState(st, ''); } catch (e) {} }
function replacePage(st) { try { window.history.replaceState(st, ''); } catch (e) {} }
replacePage({ page: 'home' });   // 记录首页这一层，店铺/菜品再往上叠

function activatePage(name) {
  $$('.page').forEach(function (p) { p.classList.remove('active'); });
  var el = $('#page-' + name);
  if (el) el.classList.add('active');
  window.scrollTo(0, 0);
}

function showTab(name, fromPop) {
  storeNavSeq++;
  if (currentTab === 'wheel' && name !== 'wheel') {stopSpin();stopWheelPolling();}
  currentTab = name;
  activatePage(name);
  $$('#tabbar .tab').forEach(function (t) { t.classList.toggle('active', t.dataset.tab === name); });
  $('#storeAction').style.display = 'none';
  if (name === 'wheel') { renderWheelControls(); drawWheel();startWheelPolling(); }
  if (name === 'review') loadReviews().catch(fail);
  if (name === 'mine') loadMine().catch(fail);
  if (!fromPop) replacePage({ page: name });
}

$$('#tabbar .tab').forEach(function (t) {
  t.addEventListener('click', function () { showTab(t.dataset.tab); });
});

/* ============================ 首页：店铺卡片流 ============================ */
function renderHome() {
  var box = $('#storeList');
  if (!state.stores.length) {
    box.innerHTML = '<div class="empty">还没有店铺，去「我的」页添加一家吧～</div>';
    return;
  }
  box.innerHTML = state.stores.map(function (s) {
    var rec = s.recommend || [];
    var recText = rec.length
      ? rec.map(function (d) { return esc(d.name) + ' ¥' + money(d.price); }).join(' · ')
      : '暂无推荐';
    return '<div class="card store-card" data-store="' + s.id + '">' +
      imgTag(s.image, s.name, 'store-thumb', s.imageStatus) +
      '<div class="body">' +
        '<div class="row1"><div class="name">' + esc(s.name) + '</div><div>' + storeRatingHtml(s.rating) + '</div></div>' +
        '<div class="loc">📍 ' + esc(s.location || '') + '</div>' +
        '<div class="rec">🍴 推荐：' + recText + '</div>' +
      '</div>' +
    '</div>';
  }).join('');
}

$('#storeList').addEventListener('click', function (e) {
  var c = e.target.closest('.store-card');
  if (c) openStore(c.dataset.store);
});

/* ============================ 店铺详情 ============================ */
function canEditStore(s) { return !!(state.me && (state.me.isAdmin || s.ownerId === state.me.id)); }
function canEditDish(d) { return !!(state.me && (state.me.isAdmin || d.ownerId === state.me.id)); }

async function openStore(id, fromPop) {
  var seq = ++storeNavSeq;
  try {
    var r = await API('/api/eat/stores/' + encodeURIComponent(id) + '/dishes');
    if (seq !== storeNavSeq || !state.me) return false;
    if(currentTab==='wheel'){stopSpin();stopWheelPolling();}
    currentStore = r.store;
    currentStoreDishes = r.dishes || [];
    renderStore();
    activatePage('store');
    $$('#tabbar .tab').forEach(function (t) { t.classList.toggle('active', t.dataset.tab === 'home'); });
    $('#storeAction').style.display = 'block';
    var st = navState();
    if (!fromPop && !(st.page === 'store' && String(st.storeId) === String(id))) {
      pushPage({ page: 'store', storeId: String(id) });
    }
    if (hasPendingImages()) startImgPolling();
    return true;
  } catch (e) { if (seq === storeNavSeq) fail(e); return false; }
}

function renderStore() {
  var s = currentStore;
  if (!s) return;
  $('#storeHero').innerHTML =
    imgTag(s.image, s.name, 'hero-img', s.imageStatus) +
    '<div class="hero-info"><h2>' + esc(s.name) + '</h2>' +
    '<p>' + storeRatingHtml(s.rating) + (s.ratingCount ? '（' + s.ratingCount + ' 条）' : '') + ' · 📍 ' + esc(s.location || '') + '</p></div>';

  var acts = $('#storeActions');
  if (canEditStore(s)) {
    acts.style.display = 'flex';
    acts.innerHTML =
      '<button class="btn btn-soft btn-sm" data-edit-store>✏️ 编辑店铺</button>' +
      '<button class="btn btn-soft btn-sm" data-del-store>🗑️ 删除店铺</button>';
  } else {
    acts.style.display = 'none';
    acts.innerHTML = '';
  }

  var list = $('#dishList');
  var dishesHtml = currentStoreDishes.length
    ? currentStoreDishes.map(function (d) {
        var editable = canEditDish(d);
        return '<div class="dish" data-dish="' + d.id + '">' + imgTag(d.image, d.name, 'dish-img', d.imageStatus) +
          '<div class="d-info"><div class="d-name">' + esc(d.name) + '</div>' +
          '<div class="d-price">¥' + money(d.price) + ' <small>· 吃过 ' + Number(d.eatCount || 0) + ' 次</small></div></div>' +
          (editable
            ? '<div class="d-acts"><button class="icon-btn" data-edit-dish="' + d.id + '" title="编辑">✏️</button>' +
              '<button class="icon-btn" data-del-dish="' + d.id + '" title="删除">🗑️</button></div>'
            : '') +
        '</div>';
      }).join('')
    : '<div class="empty">这家店还没有菜品，点下面按钮添加吧～</div>';
  // 最后一个菜品下面：添加菜品按钮，且自动选中本店
  list.innerHTML = dishesHtml +
    '<button class="btn btn-soft store-add-dish" id="storeAddDishBtn">＋ 添加菜品</button>';
}

$('#backToList').addEventListener('click', function () {
  var st = navState();
  if (st.page === 'store' || st.page === 'dish') { window.history.back(); return; }
  showTab('home');
});

$('#storeActions').addEventListener('click', function (e) {
  if (e.target.closest('[data-edit-store]')) editStore();
  else if (e.target.closest('[data-del-store]')) deleteStore();
});
$('#dishList').addEventListener('click', function (e) {
  var ed = e.target.closest('[data-edit-dish]');
  if (ed) { editDish(ed.dataset.editDish); return; }
  var dl = e.target.closest('[data-del-dish]');
  if (dl) { deleteDish(dl.dataset.delDish); return; }
  if (e.target.closest('#storeAddDishBtn')) { openDishForm(currentStore ? currentStore.id : null); return; }
  var dish = e.target.closest('[data-dish]');
  if (dish) { openDishDetail(dish.dataset.dish); return; }
});

/* ---------- 餐品详情（点开查看 + 「就吃这个了！」） ---------- */
var dishDetail = null;

function openDishDetail(id, fromPop) {
  var d = null;
  for (var i = 0; i < currentStoreDishes.length; i++) {
    if (String(currentStoreDishes[i].id) === String(id)) { d = currentStoreDishes[i]; break; }
  }
  if (!d) { toast('菜品不存在'); return; }
  dishDetail = d;
  var s = currentStore || {};
  $('#dishDetail').innerHTML =
    imgTag(d.image, d.name, 'dd-img', d.imageStatus) +
    '<div class="dd-name">' + esc(d.name) + '</div>' +
    '<div class="dd-meta">' +
      '🍽️ ' + esc(s.name || '') + '<br>' +
      '📍 ' + esc(s.location || '') + '<br>' +
      '价格 ¥' + money(d.price) + '<br>' +
      '⭐ ' + ratingText(s.rating) + (s.ratingCount ? '（' + Number(s.ratingCount) + ' 条评价）' : '') + '<br>' +
      '被吃过 ' + Number(d.eatCount || 0) + ' 次' +
    '</div>';
  $('#dishMask').classList.add('show');
  if (!fromPop) pushPage({ page: 'dish', dishId: String(id), storeId: String(s.id) });
}

function closeDishDetail(noHistory) {
  if (!noHistory) {
    var st = navState();
    if (st.page === 'dish') { window.history.back(); return; }
  }
  $('#dishMask').classList.remove('show');
}

window.addEventListener('popstate', function (e) {
  var st = e.state || { page: 'home' };
  if (st.page === 'dish') {
    if (currentStore && String(st.storeId || currentStore.id) === String(currentStore.id)) openDishDetail(st.dishId,true);
    else if (st.storeId) openStore(st.storeId,true).then(function(ok){ if (ok && navState().page === 'dish') openDishDetail(st.dishId,true); });
    return;
  }
  $('#dishMask').classList.remove('show');
  if (st.page === 'store') {
    if (!currentStore || String(currentStore.id) !== String(st.storeId)) {
      openStore(st.storeId, true);
    } else {
      activatePage('store');
      $$('#tabbar .tab').forEach(function (t) { t.classList.toggle('active', t.dataset.tab === 'home'); });
      $('#storeAction').style.display = 'block';
    }
    return;
  }
  showTab(st.page || 'home', true);
});

function eatThisDish() {
  if (!state.me || !dishDetail || savingTask) return;
  var d = dishDetail;
  var t = {dishId:d.id, dishName:d.name, storeName:(currentStore || {}).name, location:(currentStore || {}).location,
    rating:(currentStore || {}).rating, price:d.price};
  closeDishDetail();
  showConfirmTask(t);
}
$('#eatThisDishBtn').addEventListener('click', eatThisDish);
$('#dishCancel').addEventListener('click', function () { closeDishDetail(); });
$('#dishMask').addEventListener('click', function (e) { if (e.target === this) closeDishDetail(); });

/* 「就吃这家了！」 */
$('#storeAction').addEventListener('click', pickFromStore);

async function pickFromStore() {
  if (!state.me) { needLogin(); toast('请先登录'); return; }
  if (!currentStore) return;
  if (pickingStore || savingTask) return;
  if (!currentStoreDishes.length) { toast('这家店还没有菜品哦～'); return; }
  try {
    var store = currentStore;
    pickingStore = true;
    $('#eatHereBtn').disabled = true;
    var r = await API('/api/eat/candidate?storeId=' + encodeURIComponent(store.id));
    if (!r.candidate) throw Error('服务端未返回候选菜品，请核实网关版本');
    if (currentStore && String(currentStore.id) === String(store.id) && $('#page-store').classList.contains('active')) showConfirmTask(r.candidate);
  } catch (e) { fail(e); }
  finally { pickingStore = false; $('#eatHereBtn').disabled = false; }
}

/* ============================ 通用信息 / 确认弹窗 ============================ */
function showInfo(opts) {
  opts = opts || {};
  $('#infoTitle').textContent = opts.title || '';
  $('#infoSub').textContent = opts.sub || '';
  $('#infoSub').style.display = opts.sub ? 'block' : 'none';
  $('#infoBody').innerHTML = opts.body || '';
  $('#infoPrimary').textContent = opts.primaryText || '确定';
  $('#infoPrimary').style.display = (opts.primaryText === null) ? 'none' : 'inline-flex';
  $('#infoSecondary').style.display = (opts.secondaryText === null) ? 'none' : 'inline-flex';
  $('#infoSecondary').textContent = opts.secondaryText || (opts.primaryText === null ? '关闭' : '取消');
  infoWaitForPrimary = !!opts.waitForPrimary;
  $('#infoPrimary').disabled = false;
  $('#infoSecondary').disabled = false;
  infoPrimaryFn = opts.onPrimary || null;
  infoSecondaryFn = opts.onSecondary || null;
  $('#infoMask').classList.add('show');
}
$('#infoPrimary').addEventListener('click', async function () {
  if (infoWaitForPrimary && infoPrimaryFn) {
    var fn = infoPrimaryFn;
    this.disabled = true;
    $('#infoSecondary').disabled = true;
    var done = false;
    try { done = await fn(); }
    finally {
      if (fn === infoPrimaryFn) {
        this.disabled = false;
        $('#infoSecondary').disabled = false;
        if (done) $('#infoMask').classList.remove('show');
      }
    }
    return;
  }
  $('#infoMask').classList.remove('show');
  if (infoPrimaryFn) infoPrimaryFn();
});
$('#infoSecondary').addEventListener('click', function () {
  $('#infoMask').classList.remove('show');
  if (infoSecondaryFn) infoSecondaryFn();
});

function taskBoxHtml(task) {
  return '<div class="task-dish-box">' +
    '<div class="tname">' + esc(task.dishName) + '</div>' +
    '<div class="tmeta">🍽️ ' + esc(task.storeName) + '<br>📍 ' + esc(task.location || '') +
    '<br>价格 ¥' + money(task.price) + '<br>⭐ ' + ratingText(task.rating) + '</div></div>';
}
function scopePicker(id) {
  return '<label class="eat-scope">任务范围<select id="' + id + '"><option value="personal">仅我自己</option>' +
    '<option value="shared">全员共享（替换当前共享任务）</option></select></label>';
}
function syncTaskMode() { $('#againBtn').hidden = wheelMode !== 'food' || !state.overridden; }
async function confirmCandidate(task, scope, btn) {
  if (!task || !state.me || savingTask || (scope !== 'personal' && scope !== 'shared')) return false;
  var owner = state.me;
  var picker = btn ? $('#wheelScope') : $('#modalScope');
  savingTask = true;
  if (picker) picker.disabled = true;
  if (btn) btn.disabled = true;
  try {
    var r = await API('/api/eat/task/confirm', {method:'POST', json:{dishId:Number(task.dishId),scope:scope}});
    if (state.me !== owner) return false;
    if (!r.ok || !r.task) throw Error('服务端未确认保存，请刷新后核实');
    state.task = r.task;
    state.overridden = !r.global;
    syncTaskMode();
    toast(r.global ? '已更新今天的共享任务' : '已保存今天的个人任务');
    return true;
  } catch (e) { fail(e); return false; }
  finally { savingTask = false; if (btn) btn.disabled = false; if (picker) picker.disabled = false; }
}
function showConfirmTask(task) {
  if (!task) return;
  showInfo({
    title: '确认今天的菜品', sub:'这是候选结果，取消不会改变任何任务。',
    body: taskBoxHtml(task) + scopePicker('modalScope'),
    primaryText: '确认任务', waitForPrimary: true,
    onPrimary: function () { return confirmCandidate(task, $('#modalScope').value); },
    secondaryText: '再想想'
  });
}

/* ============================ 转盘 ============================ */
var WHEEL_COLORS = ['#FFB020', '#FF8A00', '#FFC53D', '#FFD97A', '#FF9E2C', '#FFB84D'];

function drinkKey(key){return 'eat.wheel.v1.'+String(state.me && state.me.id)+'.'+key;}
function drinkRead(key){
  var k=drinkKey(key); if (Object.prototype.hasOwnProperty.call(drinkMemory,k)) return drinkMemory[k];
  try{return localStorage.getItem(k)||'';}catch(e){return '';}
}
function drinkWrite(key,value){var k=drinkKey(key);drinkMemory[k]=value;try{localStorage.setItem(k,value);return true;}catch(e){return false;}}
function localDay(){var d=new Date();return [d.getFullYear(),d.getMonth()+1,d.getDate()].join('-');}
function drinkToday(){
  try{var v=JSON.parse(drinkRead('pick')||'null');return v && v.day===localDay() && typeof v.name==='string' ? v.name : '';}catch(e){return '';}
}
function activeWheel(){return wheelDefs.find(function(w){return w.kind==='custom'?'custom:'+w.id===wheelMode:w.kind===wheelMode;})||null;}
function getDrinkGroups(){
  var w=activeWheel(),groups=[];
  if(w && w.kind==='drink') (w.items||[]).forEach(function(it){if(groups.indexOf(it.group)<0)groups.push(it.group);});
  return ['全部'].concat(groups);
}
function wheelLabel(w){return w.name+(w.kind==='custom'?' · '+(w.editable?'我创建的':(w.ownerName||'其他成员')):'');}
function setWheelSync(text){var el=$('#wheelSync');if(el.textContent!==text)el.textContent=text;}
var WHEEL_TAU=Math.PI*2;
function wheelWeightUnits(value){
  if(value===undefined||value===null)value=1;
  if(typeof value==='string'&&!value.trim())return null;
  var n=Number(value),u=Math.round(n*100);
  return (Number.isFinite(n)&&n>=0&&n<=10000&&Math.abs(n*100-u)<=1e-7)?u:null;
}
function wheelSegments(items){
  var weights=items.map(function(it){return wheelWeightUnits(it.weight)||0;});
  var total=weights.reduce(function(a,b){return a+b;},0),start=0,out=[];
  if(!total)return out;
  weights.forEach(function(u,index){
    if(u<=0)return;
    var end=start+u;
    out.push({index:index,units:u,total:total,start:start,end:end,
      a0:start/total*WHEEL_TAU,a1:end/total*WHEEL_TAU,mid:(start+end)/2/total*WHEEL_TAU});
    start=end;
  });
  return out;
}
function pickWeightedIndex(items,random){
  var segs=wheelSegments(items);if(!segs.length)return -1;
  var r=Math.max(0,Math.min(1-Number.EPSILON,Number(random)));
  if(!Number.isFinite(r))return -1;
  var at=r*segs[0].total;
  var hit=segs.find(function(x){return at<x.end;});
  return (hit||segs[segs.length-1]).index;
}
function percentLabel(units,total){
  if(units===null||total<=0)return '—';
  if(!units)return '0%';
  if(units===total)return '100%';
  var pct=units/total*100;
  if(pct<0.01)return '<0.01%';
  if(pct>99.99)return '>99.99%';
  return String(Math.round(pct*100)/100)+'%';
}
function renderWheelControls(){
  var w=activeWheel(), drink=wheelMode==='drink', food=wheelMode==='food';
  $('#page-wheel').dataset.mode=wheelMode;
  $$('[data-wheel-mode]').forEach(function(b){b.setAttribute('aria-pressed',String(b.dataset.wheelMode===wheelMode));b.disabled=savingTask;});
  $('#customWheelSelect').innerHTML='<option value="">选择可见转盘…</option>'+wheelDefs.filter(function(x){return x.kind==='custom';}).map(function(x){return '<option value="custom:'+x.id+'">'+esc(wheelLabel(x))+'</option>';}).join('');
  $('#customWheelSelect').value=food||drink?'':wheelMode;$('#customWheelSelect').disabled=savingTask||!wheelReady;
  $('#wheelEdit').hidden=!(w&&w.editable);$('#wheelEdit').disabled=savingTask||!wheelReady;
  $('#wheelNew').disabled=!wheelReady;
  var groups=getDrinkGroups();if(groups.indexOf(drinkGroup)<0)drinkGroup='全部';
  $('#drinkFilters').hidden=!drink;
  $('#drinkOptions').hidden=!w;
  var opts=wheelItems(), custom=!!(w&&w.kind==='custom'), slices=wheelSegments(opts), total=slices.length?slices[0].total:0;
  $('#drinkOptionList').innerHTML=opts.map(function(it){
    var title=it.name+(it.storeName?' · '+it.storeName:'');
    if(custom){var u=wheelWeightUnits(it.weight);title+=' · '+percentLabel(u,total)+(u===0?'（不参与）':'');}
    return '<li>'+esc(title)+'</li>';
  }).join('');
  $('#drinkFilters').innerHTML=groups.map(function(g){
    return '<button type="button" data-drink-group="'+esc(g)+'" aria-pressed="'+String(g===drinkGroup)+'">'+esc(g)+'</button>';
  }).join('');
  $('#wheelNotice').textContent=food?'全员共用菜品转盘，抽到的真实店铺菜可确认任务。':drink?'全员共用饮料转盘，可先选分类再抽一杯。':(w?wheelLabel(w)+' · '+(w.visibility==='public'?'全员可见':w.visibility==='selected'?'指定成员可见':'仅自己可见'):'请选择可见的自定义转盘。');
  $('#wheelTip').textContent=food?'💡 只有真实店铺菜品并明确确认后，才会更新个人或共享用餐任务。普通候选仅供参考。':drink?'饮料选择仍只记录在本机当前账号，不替换用餐任务或计入餐费。':'抽取结果仅供参考，不会更新任何人的用餐任务。';
  var chosen=drink ? drinkToday() : '';
  $('#dailyDrink').hidden=!chosen;$('#dailyDrink').textContent=chosen ? '今天已选：'+chosen : '';
  syncTaskMode(); syncWheelButton();
}
function syncWheelButton(){
  var items=wheelItems(), n=items.length, active=wheelSegments(items).length, drink=wheelMode==='drink';
  $('#spinBtn').disabled=!wheelReady||!active||spinning||savingTask;
  $('#spinBtn').textContent=spinning?'转盘挑选中…':(drink?'抽一杯饮料':wheelMode==='food'?'🎯 抽一道菜':'🎯 开始抽取');
  $('#wheelCount').textContent=(drink?drinkGroup:'候选')+' · '+n+' 项'+(wheelMode.indexOf('custom:')===0?'（'+active+' 项可抽）':'');
}
function stopSpin(){
  spinSerial++;spinning=false;
  if(spinAnim){spinAnim.cancel();spinAnim=null;}spinFace=null;
  var c=$('#wheelCanvas');if(c)c.style.transform='';
}
function selectWheel(next){
  if(savingTask||next===wheelMode)return;
  stopSpin();wheelMode=next;drinkGroup='全部';lastDrink='';drinkWrite('mode',next);wheelRotation=-Math.PI/2;
  $('#resultArea').innerHTML='';renderWheelControls();drawWheel();
}
$$('[data-wheel-mode]').forEach(function(b){b.addEventListener('click',function(){selectWheel(b.dataset.wheelMode);});});
$('#customWheelSelect').addEventListener('change',function(){if(this.value)selectWheel(this.value);else if(wheelMode.indexOf('custom:')===0)selectWheel('food');});
$('#drinkFilters').addEventListener('click',function(e){
  var b=e.target.closest('[data-drink-group]');if(!b||b.dataset.drinkGroup===drinkGroup)return;
  stopSpin();drinkGroup=b.dataset.drinkGroup;wheelRotation=-Math.PI/2;
  $('#resultArea').innerHTML='';renderWheelControls();drawWheel();
});
function wheelItems(){
  var w=activeWheel();if(!w)return [];
  var items=(w.items||[]).map(function(x,i){
    var item={id:'manual:'+i,name:x.name,group:x.group||''};
    if(w.kind==='custom')item.weight=x.weight==null?1:x.weight;
    return item;
  });
  if(w.kind==='drink') return items.filter(function(x){return drinkGroup==='全部'||x.group===drinkGroup;});
  if(w.kind==='food'&&w.autoDishes){
    var excluded=new Set((w.excludedDishIds||[]).map(String));
    items=wheelDishes.filter(function(d){return !excluded.has(String(d.id));}).map(function(d){
      return {id:'dish:'+d.id,dishId:d.id,name:d.name,price:d.price,storeId:d.storeId,storeName:d.storeName||'',location:d.location||''};
    }).concat(items);
  }
  return items;
}
function wheelSignature(){var w=activeWheel();return JSON.stringify([w&&w.id,w&&w.revision,wheelItems()]);}
function acceptWheelList(r){
  var old=wheelSignature(), before=activeWheel();
  var defs=r.wheels||[];
  var catalog=r.dishes||[];
  var change=JSON.stringify([wheelDefs,wheelDishes])!==JSON.stringify([defs,catalog]);
  wheelDefs=defs;wheelDishes=catalog;wheelReady=true;
  if(!activeWheel()) {wheelMode='food';drinkGroup='全部';drinkWrite('mode','food');}
  var after=wheelSignature();
  if(old!==after){
    var during=spinning;stopSpin();wheelRotation=-Math.PI/2;$('#resultArea').innerHTML='';
    if(during&&before)toast('转盘内容已更新，请重新抽取');
  }
  if(change||old!==after){renderWheelControls();drawWheel();}
  else syncWheelButton();
  if(wheelDraft){
    var remote=wheelDefs.find(function(x){return x.id===wheelDraft.id;});
    if(wheelDraft.id&&(!remote||remote.revision!==wheelDraft.revision)){
      $('#wheelEditStatus').textContent='服务器转盘已更新；你的未保存内容仍保留，请先加载最新版再合并。';
      $('#wheelReloadDraft').hidden=false;
    }
  }
  var w=activeWheel();
  setWheelSync(w?(w.kind==='custom'?(w.editable?'我的转盘':'共享 · 只可查看'):'全员共享 · 每人可编辑')+' · 已同步':'无可见转盘');
}
async function loadWheels(force){
  if(!state.me)return false;
  if(wheelBusy&&!force)return false;
  var seq=++wheelFetchSeq,owner=state.me;
  wheelBusy=true;
  try{
    var r=await API('/api/eat/wheels');
    if(seq!==wheelFetchSeq||owner!==state.me)return false;
    if(!Array.isArray(r.wheels))throw Error('请先升级服务端，无法加载共享转盘');
    acceptWheelList(r);return true;
  }catch(e){
    if(seq!==wheelFetchSeq||owner!==state.me)return false;
    if(e.status===401){needLogin();return false;}
    setWheelSync('同步失败 · 请检查连接或服务端版本');
    return false;
  }finally{if(seq===wheelFetchSeq)wheelBusy=false;}
}
function startWheelPolling(){
  if(!state.me||currentTab!=='wheel'||document.hidden)return;
  loadWheels(true);if(!wheelTimer)wheelTimer=setInterval(function(){if(!document.hidden&&currentTab==='wheel')loadWheels(false);},5000);
}
function stopWheelPolling(){if(wheelTimer){clearInterval(wheelTimer);wheelTimer=null;}}
if(document.addEventListener)document.addEventListener('visibilitychange',function(){if(document.hidden)stopWheelPolling();else if(state.me&&currentTab==='wheel')startWheelPolling();});
window.addEventListener('focus',function(){if(state.me&&currentTab==='wheel'&&!document.hidden)loadWheels(false);});

/* Wheel editor: separate draft prevents live sync from replacing unsaved edits. */
function draftError(message){$('#wheelEditStatus').textContent=message||'';}
function renderWheelMembers(){
  if(!wheelDraft)return;
  var q=$('#wheelMemberSearch').value.trim().toLowerCase();
  var selected=wheelDraft.viewerSet;
  // Display saved IDs that no longer resolve so the user can explicitly remove them.
  var rows=wheelMembers.slice(),ids=new Set(rows.map(function(x){return Number(x.id);}));
  selected.forEach(function(id){if(!ids.has(id))rows.push({id:id,username:'不可用成员 #'+id,nickname:''});});
  rows=rows.filter(function(m){return !q||(m.username+' '+(m.nickname||'')).toLowerCase().indexOf(q)>=0;});
  $('#wheelViewerCount').textContent='已选 '+selected.size+' 人（自己始终可见）';
  $('#wheelMembers').innerHTML=rows.map(function(m){return '<label><input type="checkbox" data-viewer-id="'+Number(m.id)+'" '+(selected.has(Number(m.id))?'checked':'')+'>'+esc(m.username+(m.nickname&&m.nickname!==m.username?' · '+m.nickname:''))+'</label>';}).join('')||'<div class="empty">没有匹配的成员</div>';
}
function renderWheelDishes(){
  if(!wheelDraft)return;
  var on=$('#wheelAutoDishes').checked,q=$('#wheelDishSearch').value.trim().toLowerCase();
  $('#wheelDishFields').hidden=!on;
  var excluded=wheelDraft.excludedSet;
  var num=wheelDishes.filter(function(d){return !excluded.has(Number(d.id));}).length;
  $('#wheelDishCount').textContent='已纳入 '+num+' / '+wheelDishes.length+' 道店铺菜';
  $('#wheelDishList').innerHTML=wheelDishes.filter(function(d){return !q||(d.name+' '+d.storeName).toLowerCase().indexOf(q)>=0;}).map(function(d){
    return '<label><input type="checkbox" data-wheel-dish="'+Number(d.id)+'" '+(!excluded.has(Number(d.id))?'checked':'')+'>'+esc(d.name+' · '+d.storeName)+'</label>';
  }).join('')||'<div class="empty">没有匹配的菜品</div>';
}
function syncDraftVisibility(){
  $('#wheelViewerFields').hidden=$('#wheelVisibility').value!=='selected';
  if($('#wheelVisibility').value==='selected')renderWheelMembers();
}
async function fetchWheelMembers(draft){
  var seq=++memberSeq;
  try{var r=await API('/api/eat/wheel-members');if(seq!==memberSeq||draft!==wheelDraft)return;
    wheelMembers=r.members||[];renderWheelMembers();
  }catch(e){if(seq===memberSeq&&draft===wheelDraft)draftError('成员列表加载失败，可以关闭后重试。');}
}
function weightNameKey(name){return name.toLowerCase();}
function customOptionNames(){return $('#wheelItemsEdit').value.split(/\r?\n/).map(function(n){return n.trim();}).filter(Boolean);}
function weightDraftRows(d){
  var names=customOptionNames(),old=d.weightNames||[],newKeys=new Set(names.map(weightNameKey));
  var prevMap=d.weights;
  names.forEach(function(name,i){
    var key=weightNameKey(name);
    if(!prevMap.has(key)){
      var oldKey=old[i]!==undefined?weightNameKey(old[i]):null;
      if(old.length===names.length&&oldKey!==null&&!newKeys.has(oldKey)&&prevMap.has(oldKey))prevMap.set(key,prevMap.get(oldKey));
      else prevMap.set(key,'1');
    }
  });
  d.weightNames=names;
  return names.map(function(name){return {name:name,value:prevMap.get(weightNameKey(name))};});
}
function updateWeightTotal(d){
  if(!d||d.kind!=='custom')return;
  var rows=weightDraftRows(d), units=rows.map(function(x){return wheelWeightUnits(x.value);});
  var valid=units.every(function(x){return x!==null;}),total=units.reduce(function(a,b){return a+(b||0);},0);
  var labels=$$('#wheelWeightRows [data-weight-pct]');
  labels.forEach(function(out,i){
    var u=units[i],input=out.parentNode.querySelector('input');
    out.textContent=valid?percentLabel(u,total):u===0?'0%':'—';
    out.parentNode.classList.toggle('zero',u===0);
    input.setAttribute('aria-invalid',String(u===null));
  });
  var box=$('#wheelWeightTotal'),dup=new Set(rows.map(function(x){return weightNameKey(x.name);})).size!==rows.length;
  var error=!rows.length?'请先添加候选':rows.length>120?'最多 120 个候选':dup?'候选名称不能重复':!valid?'请输入 0–10000 的数字，最多两位小数':total===0?'至少一个候选的权重必须大于 0':'';
  box.classList.toggle('invalid',!!error);
  box.textContent=error||( '权重合计 '+String(total/100)+' · 实际总占比 100%（逐项显示最多两位小数）');
  if(d.validationError&&$('#wheelEditStatus').textContent===d.validationError){
    d.validationError=error;draftError(error);
  }
  return {error:error,total:total,rows:rows,units:units};
}
function renderWeightRows(d){
  if(!d||d.kind!=='custom')return;
  var list=weightDraftRows(d);
  $('#wheelWeightRows').innerHTML=list.slice(0,120).map(function(x,i){
    return '<label class="wheel-weight-row"><span class="weight-name">'+esc(x.name)+'</span>'+
      '<input type="number" min="0" max="10000" step="0.01" inputmode="decimal" data-weight-index="'+i+'" aria-label="'+esc(x.name+' 的权重')+'" value="'+esc(x.value)+'">'+
      '<output data-weight-pct aria-label="'+esc(x.name+' 的实际占比')+'"></output></label>';
  }).join('')||'<div class="empty">先在上面添加候选名称</div>';
  updateWeightTotal(d);
}
$('#wheelItemsEdit').addEventListener('input',function(){var d=wheelDraft;if(d&&d.kind==='custom'&&!d.saving)renderWeightRows(d);});
$('#wheelWeightRows').addEventListener('input',function(e){
  var d=wheelDraft;if(!d||d.kind!=='custom'||d.saving||e.target.dataset.weightIndex==null)return;
  var name=d.weightNames[Number(e.target.dataset.weightIndex)];if(name===undefined)return;
  d.weights.set(weightNameKey(name),e.target.value);updateWeightTotal(d);
});
$('#wheelEqualWeights').addEventListener('click',function(){
  var d=wheelDraft;if(!d||d.kind!=='custom'||d.saving)return;
  weightDraftRows(d).forEach(function(x){d.weights.set(weightNameKey(x.name),'1');});renderWeightRows(d);
});
function openWheelEditor(w){
  if(w&&!w.editable)return;
  var kind=w?w.kind:'custom',custom=kind==='custom';
  wheelDraft={id:w?w.id:0,kind:kind,revision:w?w.revision:0,viewerSet:new Set((w&&w.viewers||[]).map(Number)),excludedSet:new Set((w&&w.excludedDishIds||[]).map(Number)),saving:false};
  var d=wheelDraft;
  d.weights=new Map();d.weightNames=[];
  if(custom)(w&&w.items||[]).forEach(function(x){d.weights.set(weightNameKey(x.name),String(x.weight==null?1:x.weight));});
  $('#wheelWeightFields').hidden=!custom;
  $('#wheelEditTitle').textContent=w?'编辑'+w.name:'新建自定义转盘';
  $('#wheelEditHint').textContent=custom?'创建者可以编辑，选择谁能够看到并抽取。':'所有登录成员都可以修改此预设；保存后同步给大家。';
  $('#wheelCustomFields').hidden=!custom;$('#wheelFoodFields').hidden=kind!=='food';
  $('#wheelName').value=w?w.name:'';$('#wheelVisibility').value=custom?(w?w.visibility:'private'):'public';
  $('#wheelMemberSearch').value='';$('#wheelDishSearch').value='';$('#wheelAutoDishes').checked=!!(w&&w.autoDishes);
  $('#wheelItemsLabel').textContent=kind==='food'?'手动候选（不含店铺菜品）':'转盘候选';
  $('#wheelItemsTip').textContent=kind==='drink'?'每行一个，可写「分类 | 名称」，不写分类则归入其他。最多 120 个候选。':'每行一个名称，最多 120 个。'+(kind==='food'?'手动候选只抽名称，不产生用餐任务。':'');
  $('#wheelItemsEdit').value=(w&&w.items||[]).map(function(i){return kind==='drink'?(i.group||'其他')+' | '+i.name:i.name;}).join('\n');
  if(custom)renderWeightRows(d);
  $('#wheelEqualWeights').disabled=false;
  $('#wheelDelete').hidden=!(custom&&w);$('#wheelReloadDraft').hidden=true;
  $('#wheelSave').disabled=false;$('#wheelCancel').disabled=false;$('#wheelDelete').disabled=false;
  draftError('');renderWheelDishes();syncDraftVisibility();$('#wheelEditMask').classList.add('show');
  if(custom){wheelMembers=[];fetchWheelMembers(d);$('#wheelName').focus();}
  else $('#wheelItemsEdit').focus();
}
function clearWheelEditorFields(){
  ['#wheelName','#wheelItemsEdit','#wheelMemberSearch','#wheelDishSearch'].forEach(function(id){$(id).value='';});
  ['#wheelWeightRows','#wheelMembers','#wheelDishList'].forEach(function(id){$(id).innerHTML='';});
  ['#wheelWeightTotal','#wheelEditTitle','#wheelEditHint','#wheelEditStatus','#wheelViewerCount','#wheelDishCount'].forEach(function(id){$(id).textContent='';});
}
function closeWheelEditor(){if(wheelDraft&&wheelDraft.saving)return;wheelDraft=null;memberSeq++;$('#wheelEditMask').classList.remove('show');clearWheelEditorFields();}
function draftPayload(d){
  var weights=d.kind==='custom'?updateWeightTotal(d):null;
  if(weights&&weights.error)throw Error(weights.error);
  var rows=$('#wheelItemsEdit').value.split(/\r?\n/).map(function(x){return x.trim();}).filter(Boolean);
  return {name:$('#wheelName').value.trim(),visibility:$('#wheelVisibility').value,revision:d.revision,items:rows.map(function(row){
    if(d.kind==='drink'){var i=row.indexOf('|');return {name:i<0?row:row.slice(i+1).trim(),group:i<0?'其他':row.slice(0,i).trim()};}
    return d.kind==='custom'?{name:row,weight:wheelWeightUnits(d.weights.get(weightNameKey(row)))/100}:{name:row};
  }),viewers:Array.from(d.viewerSet),autoDishes:$('#wheelAutoDishes').checked,excludedDishIds:Array.from(d.excludedSet)};
}
$('#wheelNew').addEventListener('click',function(){openWheelEditor(null);});
$('#wheelEdit').addEventListener('click',function(){openWheelEditor(activeWheel());});
$('#wheelCancel').addEventListener('click',closeWheelEditor);
$('#wheelVisibility').addEventListener('change',syncDraftVisibility);
$('#wheelMemberSearch').addEventListener('input',renderWheelMembers);
$('#wheelDishSearch').addEventListener('input',renderWheelDishes);
$('#wheelAutoDishes').addEventListener('change',renderWheelDishes);
$('#wheelMembers').addEventListener('change',function(e){if(!wheelDraft||!e.target.dataset.viewerId)return;var id=Number(e.target.dataset.viewerId);if(e.target.checked)wheelDraft.viewerSet.add(id);else wheelDraft.viewerSet.delete(id);$('#wheelViewerCount').textContent='已选 '+wheelDraft.viewerSet.size+' 人（自己始终可见）';});
$('#wheelDishList').addEventListener('change',function(e){if(!wheelDraft||!e.target.dataset.wheelDish)return;var id=Number(e.target.dataset.wheelDish);if(e.target.checked)wheelDraft.excludedSet.delete(id);else wheelDraft.excludedSet.add(id);var num=wheelDishes.filter(function(x){return !wheelDraft.excludedSet.has(Number(x.id));}).length;$('#wheelDishCount').textContent='已纳入 '+num+' / '+wheelDishes.length+' 道店铺菜';});
$('#wheelReloadDraft').addEventListener('click',async function(){
  if(!wheelDraft||wheelDraft.saving||!window.confirm('加载最新版会丢弃未保存编辑。确定？'))return;
  var id=wheelDraft.id;if(await loadWheels(true)){var w=wheelDefs.find(function(x){return x.id===id;});if(w&&w.editable)openWheelEditor(w);else{closeWheelEditor();toast('转盘已不可编辑');}}
});
function lockWheelDraft(d,lock){d.saving=lock;$('#wheelSave').disabled=lock;$('#wheelCancel').disabled=lock;$('#wheelDelete').disabled=lock;$('#wheelEqualWeights').disabled=lock;$$('#wheelEditMask input,#wheelEditMask textarea,#wheelEditMask select').forEach(function(el){el.disabled=lock;});}
$('#wheelSave').addEventListener('click',async function(){
  var d=wheelDraft;if(!d||d.saving)return;
  var body;try{body=draftPayload(d);d.validationError='';}catch(e){d.validationError=e.message;draftError(e.message);return;}
  lockWheelDraft(d,true);draftError('正在保存…');var ok=false;
  try{
    var r=await API('/api/eat/wheels'+(d.id?'/'+d.id:''),{method:d.id?'PUT':'POST',json:body});
    if(wheelDraft!==d)return;
    if(!r.wheel)throw Error('保存响应不完整');
    ok=true;
    // Invalidate any older in-flight poll. Show the acknowledged definition immediately.
    wheelFetchSeq++;wheelBusy=false;
    var defs=wheelDefs.filter(function(x){return x.id!==r.wheel.id;}).concat([r.wheel]);
    acceptWheelList({wheels:defs,dishes:wheelDishes});
    lockWheelDraft(d,false);closeWheelEditor();selectWheel(r.wheel.kind==='custom'?'custom:'+r.wheel.id:r.wheel.kind);
    toast('转盘已保存并同步');loadWheels(true);
  }catch(e){if(wheelDraft!==d)return;draftError(e.message||'保存失败，请重试');if(e.status===409){$('#wheelReloadDraft').hidden=false;loadWheels(true);}else if(e.status===401)needLogin();}
  finally{if(!ok&&wheelDraft===d)lockWheelDraft(d,false);}
});
$('#wheelDelete').addEventListener('click',async function(){
  var d=wheelDraft;if(!d||d.kind!=='custom'||!d.id||d.saving||!window.confirm('删除此转盘？已共享的成员也将不能再查看。'))return;
  lockWheelDraft(d,true);
  try{await API('/api/eat/wheels/'+d.id+'?revision='+d.revision,{method:'DELETE'});if(wheelDraft!==d)return;
    wheelFetchSeq++;wheelBusy=false;acceptWheelList({wheels:wheelDefs.filter(function(x){return x.id!==d.id;}),dishes:wheelDishes});
    lockWheelDraft(d,false);closeWheelEditor();toast('转盘已删除');loadWheels(true);
  }catch(e){if(wheelDraft===d){draftError(e.message||'删除失败');if(e.status===409)$('#wheelReloadDraft').hidden=false;lockWheelDraft(d,false);}}
});

function drawWheel() {
  var c=$('#wheelCanvas');if(!c)return;
  var ctx=c.getContext('2d'),items=spinFace||wheelItems(),slices=wheelSegments(items),R=c.width/2;
  var custom=wheelMode.indexOf('custom:')===0;
  if(!spinning)syncWheelButton();
  ctx.clearRect(0,0,c.width,c.height);
  var emptyEl=$('#wheelEmpty');
  emptyEl.textContent=custom&&items.length?'暂无可抽候选，至少一个权重需大于 0。':'暂无候选，可编辑转盘添加。';
  emptyEl.style.display=slices.length?'none':'block';
  for(var n=0;n<slices.length;n++){
    var slice=slices[n],i=slice.index,item=items[i],span=slice.a1-slice.a0,a0=slice.a0+wheelRotation;
    ctx.beginPath();ctx.moveTo(R,R);ctx.arc(R,R,R-16,a0,a0+span);ctx.closePath();
    ctx.fillStyle=wheelMode==='drink'?['#277b70','#407c8b','#34705d','#576c95'][i%4]:WHEEL_COLORS[i%WHEEL_COLORS.length];ctx.fill();
    // Do not obscure very small probability slices with a fixed 3px stroke.
    if(!custom||span>0.005){ctx.strokeStyle='#FFFFFF';ctx.lineWidth=custom?Math.min(3,span*(R-16)/4):3;ctx.stroke();}
    var label=item.name+(item.storeName?'·'+item.storeName:'');
    if(label.length>10)label=label.slice(0,10)+'…';
    ctx.save();ctx.translate(R,R);ctx.rotate(a0+span/2);
    ctx.textAlign='right';ctx.textBaseline='middle';ctx.fillStyle='#FFFFFF';ctx.font='700 22px system-ui,"PingFang SC",sans-serif';
    if(custom){
      // Keep radial lettering out of the adjacent wedge. The complete list shows all names/percentages.
      var room=R-30-Math.max(88,25/Math.max(span,0.000001));
      if(room<30){ctx.restore();continue;}
      var rawChars=Array.from(item.name),chars=rawChars.slice(0,10);
      function display(){return chars.join('')+(chars.length<rawChars.length?'…':'');}
      while(chars.length&&ctx.measureText(display()).width>room)chars.pop();
      if(!chars.length){ctx.restore();continue;}
      label=display();
    }
    ctx.fillText(label,R-30,0);ctx.restore();
  }
}

async function doSpin() {
  if(spinning||savingTask||!wheelReady)return;
  if(!state.me){needLogin();return;}
  var items=wheelItems();if(!wheelSegments(items).length)return;
  var token=++spinSerial, signature=wheelSignature(), mode=wheelMode;
  try{
    spinning=true;syncWheelButton();$('#resultArea').innerHTML='';
    if(!await loadWheels(true)){if(token===spinSerial)throw Error('同步失败，请联网后再抽');return;}
    if(token!==spinSerial||signature!==wheelSignature())return;
    items=wheelItems();
    var pool=mode==='drink'?items.filter(function(it){return items.length===1||it.name!==lastDrink;}):items;
    var pick=mode.indexOf('custom:')===0?pickWeightedIndex(items,Math.random()):-1;
    var chosen=mode.indexOf('custom:')===0?items[pick]:pool[Math.floor(Math.random()*pool.length)],idx=items.indexOf(chosen),candidate=null;
    if(!chosen)throw Error('没有可抽取的候选');
    if(chosen.dishId){
      var r=await API('/api/eat/candidate?dishId='+encodeURIComponent(chosen.dishId));
      if(token!==spinSerial)return;
      candidate=r.candidate;if(!candidate||String(candidate.dishId)!==String(chosen.dishId))throw Error('菜品已变动，请重新抽取');
    }
    spinFace=items;
    spinToIndex(idx,items.length,function(){
      if(token!==spinSerial)return;
      if(mode==='drink'){lastDrink=chosen.name;showDrinkResult(chosen);}
      else if(candidate)showResult(candidate);
      else {
        var segs=wheelSegments(items), pct=mode.indexOf('custom:')===0&&segs.length?'本项占比 '+percentLabel(wheelWeightUnits(chosen.weight),segs[0].total)+' · ':'';
        $('#resultArea').innerHTML='<div class="result-card"><div class="big">🎉 抽到了：<em id="plainWheelName">'+esc(chosen.name)+'</em></div><div class="line">'+esc(pct)+'普通候选，不创建用餐任务。可以再抽。</div></div>';
        if(window.EatInviteShare) window.EatInviteShare.attach({kind:mode==='food'?'food':null,name:chosen.name});
      }
    });
  }catch(e){if(token===spinSerial){stopSpin();syncWheelButton();fail(e);}}
}
function spinToIndex(idx,total,done) {
  var token=spinSerial,tau=WHEEL_TAU;
  var slice=wheelSegments(spinFace||wheelItems()).find(function(x){return x.index===idx;});
  if(!slice){stopSpin();syncWheelButton();toast('候选不可抽取，请重试');return;}
  var target=-slice.mid;
  var delta=((target-wheelRotation)%tau+tau)%tau+tau*4, c=$('#wheelCanvas');
  drawWheel();
  function finish(){
    if(token!==spinSerial)return;
    if(spinAnim){spinAnim.cancel();spinAnim=null;}
    wheelRotation=target;spinning=false;drawWheel();spinFace=null;syncWheelButton();done();
  }
  if(!c.animate || (window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches)){finish();return;}
  spinAnim=c.animate([{transform:'rotate(0rad)'},{transform:'rotate('+delta+'rad)'}],
      {duration:2800,easing:'cubic-bezier(.14,.65,.15,1)',fill:'forwards'});
  spinAnim.onfinish=finish;
}
function showDrinkResult(item){
  $('#resultArea').innerHTML='<div class="result-card"><div class="big">今天来杯 <em id="drinkName">'+esc(item.name)+'</em></div>'+
    '<div class="line">'+esc(item.group)+' · 不喜欢可以再抽一杯</div><button type="button" class="btn btn-primary" id="keepDrink">今天就喝这个</button></div>';
  if(window.EatInviteShare) window.EatInviteShare.attach({kind:'drink',name:item.name});
  $('#keepDrink').addEventListener('click',function(){
    var saved=drinkWrite('pick',JSON.stringify({day:localDay(),name:item.name}));
    renderWheelControls();this.disabled=true;this.textContent=saved?'已记下今天的选择':'本页已记下（浏览器不允许保存）';
  });
}

function showResult(task) {
  if (!task) return;
  $('#resultArea').innerHTML = '<div class="result-card">' +
    '<div class="big">🎉 抽到了：<em>' + esc(task.dishName) + '</em></div>' +
    '<div class="line">🍽️ ' + esc(task.storeName) + ' · ¥' + money(task.price) + '</div>' +
    '<div class="line">📍 ' + esc(task.location || '') + '</div>' +
    '<div class="line">⭐ ' + ratingText(task.rating) + '</div>' +
    scopePicker('wheelScope') +
    '<button class="btn btn-primary" id="resultEatBtn" style="margin-top:14px;">确认任务</button>' +
  '</div>';
  if(window.EatInviteShare) window.EatInviteShare.attach({kind:'food',name:task.dishName,dishId:Number(task.dishId)});
  $('#resultEatBtn').addEventListener('click', async function () {
    var btn = this;
    if (await confirmCandidate(task, $('#wheelScope').value, btn)) {
      $('#resultArea').textContent = '已确认：' + task.dishName + (state.overridden ? '（仅我自己）' : '（全员共享）');
      if(window.EatInviteShare) window.EatInviteShare.attach({kind:'food',name:task.dishName,dishId:Number(task.dishId)});
    }
  });
}

$('#spinBtn').addEventListener('click', doSpin);
$('#againBtn').addEventListener('click', async function () {
  if (!state.me || savingTask || spinning || !state.overridden) return;
  savingTask = true;
  this.disabled = true;
  try {
    var r = await API('/api/eat/task/rejoin', {method:'POST'});
    if (!r.ok) throw Error('恢复失败');
    state.task = r.task || null;
    state.overridden = false;
    syncTaskMode();
    $('#resultArea').textContent = state.task ? ('当前共享任务：' + state.task.dishName) : '当前尚无共享任务';
    toast('已恢复今天的共享任务');
  } catch (e) { fail(e); }
  finally { savingTask = false; this.disabled = false; }
});

/* ============================ 评价 feed ============================ */
function reviewCardHtml(r, isSame) {
  var u = r.user || {};
  var imgs = (r.images && r.images.length) ? r.images : (r.image ? [r.image] : []);
  var imgsHtml = imgs.length
    ? '<div class="review-imgs' + (imgs.length === 1 ? ' one' : '') + '">' + imgs.map(function (url) {
        var s = safeUrl(url);
        if (!s) return '';
        return '<img class="rv-img-cell" data-view="' + esc(s) + '" src="' + esc(s) + '" loading="lazy" alt="">';
      }).join('') + '</div>'
    : '';
  var sames = (!isSame && r.sames && r.sames.length)
    ? '<div class="same-list">' + r.sames.map(function (k) { return reviewCardHtml(k, true); }).join('') + '</div>'
    : '';
  return '<div class="review-card' + (isSame ? ' same' : '') + '" data-rid="' + r.id + '">' +
    '<div class="rv-head">' + avatarHtml(u) +
      '<div class="rv-author"><div class="rv-name">' + esc(u.nickname || '匿名用户') + '</div>' +
      '<div class="rv-sub">' + esc(r.storeName || '') + (r.dishName ? ' · ' + esc(r.dishName) : '') + '</div></div>' +
      '<div class="rv-time">' + fmtTime(r.createdAt) + '</div>' +
    '</div>' +
    (r.rating ? '<div class="rv-stars">' + reviewStars(r.rating) + '</div>' : '') +
    (r.comment ? '<div class="rv-comment">' + esc(r.comment) + '</div>' : '') +
    (r.guests && r.guests.length
      ? '<div class="rv-guests">🍽️ 一起吃：' + r.guests.map(function (g) { return esc(g.nickname || g.username || ''); }).join('、') + '</div>'
      : '') +
    imgsHtml +
    '<div class="rv-actions">' +
      '<button class="rv-act like' + (r.liked ? ' on' : '') + '" data-like="' + r.id + '">' + (r.liked ? '♥' : '♡') + ' <span>' + Number(r.likeCount || 0) + '</span></button>' +
      (isSame ? '' : '<button class="rv-act same-btn" data-same="' + r.id + '">💬 同评 <span>' + Number(r.sameCount || 0) + '</span></button>') +
      (canEditReview(r) ? '<button class="rv-act edit" data-edit-review="' + r.id + '" title="编辑评价">✏️</button>' : '') +
      (canDelReview(r) ? '<button class="rv-act del" data-del-review="' + r.id + '" title="删除评价">🗑️</button>' : '') +
    '</div>' +
    sames +
  '</div>';
}

function renderReviews() {
  var box = $('#reviewFeed');
  if (!state.reviews.length) {
    box.innerHTML = '<div class="empty">还没有评价，快来发第一条吧～</div>';
    return;
  }
  box.innerHTML = state.reviews.map(function (r) { return reviewCardHtml(r, false); }).join('');
}

function findReview(id) {
  id = String(id);
  for (var i = 0; i < state.reviews.length; i++) {
    var r = state.reviews[i];
    if (String(r.id) === id) return r;
    if (r.sames) {
      for (var j = 0; j < r.sames.length; j++) {
        if (String(r.sames[j].id) === id) return r.sames[j];
      }
    }
  }
  return null;
}

async function toggleLike(btn) {
  if (!state.me) { needLogin(); toast('请先登录'); return; }
  var id = btn.dataset.like;
  try {
    var r = await API('/api/eat/reviews/' + encodeURIComponent(id) + '/like', { method: 'POST' });
    btn.classList.toggle('on', r.liked);
    btn.innerHTML = (r.liked ? '♥' : '♡') + ' <span>' + Number(r.likeCount || 0) + '</span>';
    var rec = findReview(id);
    if (rec) { rec.liked = r.liked; rec.likeCount = r.likeCount; }
  } catch (e) { fail(e); }
}

function canDelReview(r) {
  return !!(state.me && r && r.user && (state.me.isAdmin || String(r.user.id) === String(state.me.id)));
}

function canEditReview(r) {
  return !!(state.me && r && r.user && String(r.user.id) === String(state.me.id));
}

function editReview(id) {
  var r = findReview(id);
  if (!r) { toast('评价不存在'); return; }
  if (!canEditReview(r)) { toast('只能编辑自己发布的评价'); return; }
  openReviewEditor({
    editId: r.id,
    parentId: r.parentId || null,
    storeId: r.storeId, dishId: r.dishId,
    storeName: r.storeName, dishName: r.dishName,
    rating: r.rating, comment: r.comment, image: r.image, images: r.images,
    guestIds: (r.guests || []).map(function (g) { return g.id; })
  });
}

async function deleteReview(id) {
  if (!state.me) { needLogin(); toast('请先登录'); return; }
  var r = findReview(id);
  var sameN = (r && r.sames && r.sames.length) ? r.sames.length : 0;
  showInfo({
    title: '删除评价',
    sub: sameN
      ? '这条评价下有 ' + sameN + ' 条同评：删除后第一条同评会自动升为主评，其余同评跟随过来。'
      : '删除后，这条消费记录会从店铺评分、我的评价、月度/年度总结和图片墙中一并去掉。',
    body: r ? '<div class="target-box"><b>' + esc(r.dishName || '评价') + '</b><span>' + esc(r.comment || '（没有写评语）') + '</span></div>' : '',
    primaryText: '确认删除',
    onPrimary: async function () {
      try {
        await API('/api/eat/reviews/' + encodeURIComponent(id), { method: 'DELETE' });
        toast('评价已删除');
        await loadReviews();
        loadStores().catch(function () {});
        if (currentTab === 'mine') loadMine().catch(fail);
      } catch (e) { fail(e); }
    },
    secondaryText: '取消'
  });
}

$('#reviewFeed').addEventListener('click', function (e) {
  var del = e.target.closest('[data-del-review]');
  if (del) { deleteReview(del.dataset.delReview); return; }
  var ed = e.target.closest('[data-edit-review]');
  if (ed) { editReview(ed.dataset.editReview); return; }
  var like = e.target.closest('[data-like]');
  if (like) { toggleLike(like); return; }
  var same = e.target.closest('[data-same]');
  if (same) { openSameEditor(same.dataset.same); return; }
  var img = e.target.closest('[data-view]');
  if (img) { openViewer(img.dataset.view); return; }
});

function openSameEditor(pid) {
  var r = findReview(pid);
  if (!r) { toast('评价不存在'); return; }
  openReviewEditor({
    parentId: r.id, storeId: r.storeId, dishId: r.dishId,
    storeName: r.storeName, dishName: r.dishName
  });
}

$('#newReviewBtn').addEventListener('click', function () {
  if (!state.me) { needLogin(); toast('请先登录'); return; }
  openReviewEditor({});
});

/* ============================ 评价 / 同评编辑器 ============================ */
function fillDishSelect(storeId) {
  var list = state.dishes.filter(function (d) { return String(d.storeId) === String(storeId); });
  $('#rvDish').innerHTML = list.length
    ? list.map(function (d) { return '<option value="' + d.id + '">' + esc(d.name) + '（¥' + money(d.price) + '）</option>'; }).join('')
    : '<option value="">（该店暂无菜品）</option>';
}

function renderGuestPicker(selected) {
  var box = $('#rvGuests');
  if (!box) return;
  var sel = {};
  (selected || []).forEach(function (x) { sel[String(x)] = 1; });
  var list = (state.users || []).filter(function (u) {
    return !state.me || String(u.id) !== String(state.me.id);
  });
  box.innerHTML = list.length
    ? list.map(function (u) {
        var nick = u.nickname || u.username || ('用户' + u.id);
        return '<label class="guest-chip"><input type="checkbox" value="' + esc(u.id) + '"' +
          (sel[String(u.id)] ? ' checked' : '') + '><span>' + esc(nick) + '</span></label>';
      }).join('')
    : '<div class="guest-empty">暂无其他用户</div>';
}

function openReviewEditor(opts) {
  opts = opts || {};
  var editing = opts.editId != null;
  var imgs = [];
  if (opts.images && opts.images.length) imgs = opts.images.slice(0, RV_MAX_IMGS);
  else if (opts.image) imgs = [opts.image];
  reviewDraft = {
    editId: editing ? opts.editId : null,
    parentId: opts.parentId || null,
    storeId: opts.storeId != null ? opts.storeId : null,
    dishId: opts.dishId != null ? opts.dishId : null,
    rating: Number(opts.rating || 0),
    image: imgs[0] || '',
    images: imgs, uploading:false, submitting:false, uploadStatus:''
  };

  $('#reviewTitle').textContent = editing
    ? (opts.parentId ? '✏️ 编辑同评' : '✏️ 编辑评价')
    : (opts.parentId ? '💬 同评' : '✍️ 发评价');

  var hasTarget = (reviewDraft.storeId != null || reviewDraft.dishId != null);
  if (hasTarget) {
    var st = null, dh = null;
    for (var i = 0; i < state.stores.length; i++) if (String(state.stores[i].id) === String(reviewDraft.storeId)) st = state.stores[i];
    for (var j = 0; j < state.dishes.length; j++) if (String(state.dishes[j].id) === String(reviewDraft.dishId)) dh = state.dishes[j];
    var sName = (st && st.name) || opts.storeName || '';
    var dName = (dh && dh.name) || opts.dishName || '';
    $('#reviewTarget').style.display = 'block';
    $('#reviewTarget').innerHTML = '<b>' + esc(dName || '菜品') + '</b><span>🍽️ ' + esc(sName || '') + (dh ? ' · ¥' + money(dh.price) : '') + '</span>';
    $('#reviewPick').style.display = 'none';
  } else {
    $('#reviewTarget').style.display = 'none';
    $('#reviewPick').style.display = 'block';
    $('#rvStore').innerHTML = state.stores.map(function (s) { return '<option value="' + s.id + '">' + esc(s.name) + '</option>'; }).join('');
    fillDishSelect($('#rvStore').value);
  }

  $('#reviewSub').textContent = editing
    ? '修改评分、评语或图片后保存'
    : (opts.parentId
      ? '同意这道菜？说说你的看法～打分、评语、图片都可留空'
      : '说说这一顿吃得怎么样～打分、评语、图片都可以留空');

  // 同评没有「一起吃」，只有主评（新建或编辑）才显示
  $('#reviewGuestsField').style.display = opts.parentId ? 'none' : 'block';

  updateReviewStars();
  renderGuestPicker(editing ? opts.guestIds : []);
  $('#rvComment').value = opts.comment || '';
  $('#rvFile').value = '';
  renderReviewImgs();
  syncReviewControls(reviewDraft);
  $('#reviewMask').classList.add('show');
}

function updateReviewStars() {
  $$('#rvStars span').forEach(function (s) {
    s.classList.toggle('on', Number(s.dataset.v) <= reviewDraft.rating);
  });
}
$$('#rvStars span').forEach(function (s) {
  s.addEventListener('click', function () {
    if (!reviewDraft || reviewDraft.submitting) return;
    reviewDraft.rating = Number(s.dataset.v);
    updateReviewStars();
  });
});

$('#rvStore').addEventListener('change', function () { fillDishSelect($('#rvStore').value); });

function renderReviewImgs() {
  var box = $('#rvPreview');
  if (!box) return;
  var list = reviewDraft.images || [];
  box.innerHTML = list.map(function (url, i) {
    return '<div class="rv-thumb">' + imgTag(safeUrl(url), '', 'rv-thumb-img') +
      '<button type="button" class="rm" data-rm-thumb="' + i + '" title="移除">×</button></div>';
  }).join('');
}

$('#rvPreview').addEventListener('click', function (e) {
  var rm = e.target.closest('[data-rm-thumb]');
  if (rm) {
    if (!reviewDraft || reviewDraft.submitting) return;
    reviewDraft.images.splice(Number(rm.dataset.rmThumb), 1);
    reviewDraft.image = reviewDraft.images[0] || '';
    renderReviewImgs();
    return;
  }
  var im = e.target.closest('.rv-thumb-img');
  if (im && safeUrl(im.getAttribute('src'))) openViewer(im.getAttribute('src'));
});

function syncReviewControls(d) {
  if (!d || d !== reviewDraft) return;
  $('#rvSubmit').disabled = d.uploading || d.submitting;
  $('#rvFile').disabled = d.uploading || d.submitting;
  $('#rvCancel').disabled = d.submitting;
  $('#rvComment').disabled = d.submitting;
  $('#rvStore').disabled = d.submitting;
  $('#rvDish').disabled = d.submitting;
  $$('#rvGuests input, #rvPreview button').forEach(function(el) { el.disabled = d.submitting; });
  $('#rvSubmit').textContent = d.uploading ? '正在上传图片…' : d.submitting ? '保存中…' : d.editId != null ? '保存修改' : '提交';
  $('#rvUploadStatus').textContent = d.uploadStatus || '';
}
function closeReview() {
  reviewDraft = null; // All pending uploads belong to the old draft and can no longer change the UI.
  $('#reviewMask').classList.remove('show');
}
$('#rvFile').addEventListener('change', async function (e) {
  var files = e.target.files ? Array.prototype.slice.call(e.target.files) : [];
  e.target.value = '';
  var d = reviewDraft;
  if (!files.length || !d || d.uploading || d.submitting) return;
  var num = Math.min(files.length, RV_MAX_IMGS - d.images.length);
  d.uploading = true;
  var failed = [], uploaded = 0;
  try {
    for (var i = 0; i < num && d === reviewDraft; i++) {
      d.uploadStatus = '正在上传图片 ' + (i + 1) + '/' + num;
      syncReviewControls(d);
      try {
        var url = await uploadImage(files[i]);
        if (d !== reviewDraft) return;
        if (!url) throw Error('上传没有返回图片');
        if (d.images.indexOf(url) < 0) d.images.push(url);
        d.image = d.images[0] || '';
        uploaded++;
        renderReviewImgs();
      } catch (err) {
        if (d !== reviewDraft) return;
        if (err.status === 401) { fail(err); return; }
        failed.push(files[i].name || ('图片 ' + (i + 1)));
      }
    }
    d.uploadStatus = '已上传 ' + uploaded + ' 张。' + (failed.length ? '失败：' + failed.join('、') + '。可重新选择上传。' : '') +
      (num < files.length ? '最多可附 9 张。' : '');
  } finally {
    d.uploading = false;
    syncReviewControls(d);
  }
});

async function submitReview() {
  var d = reviewDraft;
  if (!d || d.uploading || d.submitting) return;
  var storeId = reviewDraft.storeId, dishId = reviewDraft.dishId;
  if (!reviewDraft.parentId && reviewDraft.dishId == null) {
    storeId = $('#rvStore').value ? Number($('#rvStore').value) : null;
    dishId = $('#rvDish').value ? Number($('#rvDish').value) : null;
    if (!dishId) { toast('请选择菜品'); return; }
  }
  var editing = reviewDraft.editId != null;
  var guestIds = $$('#rvGuests input:checked').map(function (x) { return Number(x.value); })
    .filter(function (x) { return !!x; });
  var images = reviewDraft.images || [];
  var payload = {
    rating: reviewDraft.rating || null,
    comment: $('#rvComment').value.trim(),
    image: images[0] || '',
    images: images
  };
  if (editing) {
    // 同评没有「一起吃」，只有主评才提交成员
    if (!reviewDraft.parentId) payload.guestIds = guestIds;
  } else {
    payload.parentId = reviewDraft.parentId;
    payload.storeId = storeId;
    payload.dishId = dishId;
    payload.guestIds = guestIds;
  }
  d.submitting = true;
  syncReviewControls(d);
  try {
    var r = editing
      ? await API('/api/eat/reviews/' + encodeURIComponent(d.editId), { method: 'PUT', json: payload })
      : await API('/api/eat/reviews', { method: 'POST', json: payload });
    if (d !== reviewDraft) return;
    if (!r.ok) throw Error('服务端未确认保存，请重试');
    closeReview();
    if (editing) toast('评价已更新');
    else toast(d.parentId ? (r.taskCompleted ? '跟评已发布，任务完成 ✅' : '跟评已发布') : '评价已发布');
    await loadReviews();
    if (currentTab === 'mine') loadMine().catch(fail);
   } catch (e) {
    if (d === reviewDraft) {
      if ((e.status === 404 || e.status === 409) && !editing && !d.parentId) {
        try {
          var fresh=await Promise.all([API('/api/eat/stores'),API('/api/eat/dishes')]);
          if(d!==reviewDraft)return;
          state.stores=fresh[0].stores||[];state.dishes=fresh[1].dishes||[];
          d.storeId=null;d.dishId=null;$('#reviewTarget').style.display='none';$('#reviewPick').style.display='block';
          $('#reviewSub').textContent='原菜品已变更，评语、图片和评分已保留。请选择新菜品再提交。';
          $('#rvStore').innerHTML='<option value="">重新选择店铺</option>'+state.stores.map(function(s){return '<option value="'+esc(s.id)+'">'+esc(s.name)+'</option>';}).join('');
          $('#rvDish').innerHTML='<option value="">请先重新选择店铺</option>';
        } catch(refreshError){ /* Keep the draft if refresh is temporarily unavailable. */ }
      }
      if(d===reviewDraft)fail(e);
    }
  }
  finally { d.submitting = false; syncReviewControls(d); }
}
$('#rvSubmit').addEventListener('click', submitReview);
$('#rvCancel').addEventListener('click', function () { if (reviewDraft && !reviewDraft.submitting) closeReview(); });

/* ============================ 我的 ============================ */
async function loadMine() {
  try {
    var t = await API('/api/eat/task');
    state.task = t.task || null;
    state.overridden = !!t.overridden;
    syncTaskMode();
  } catch (e) { if (e.status !== 401) fail(e); }
  renderMineTask();
  await Promise.all([
    loadSummary().catch(function (e) { if (e.status !== 401) fail(e); }),
    loadWall().catch(function (e) { if (e.status !== 401) fail(e); }),
    loadReviews().catch(function (e) { if (e.status !== 401) fail(e); })
  ]);
}

function renderMineTask() {
  var box = $('#mineTask');
  var t = state.task;
  if (!t) {
    box.innerHTML = '<div class="card" style="padding:18px;"><div class="empty" style="padding:0;">还没有任务，去「转盘」抽一个吧～</div></div>';
    return;
  }
  box.innerHTML = '<div class="task-card">' +
    '<h3>🎯 当前任务' + (t.global ? '（全局共享）' : '（我的）') + '</h3>' +
    '<div class="tk-dish">' + esc(t.dishName) + '</div>' +
    '<div class="tk-meta">🍽️ ' + esc(t.storeName) + '<br>📍 ' + esc(t.location || '') + ' · ¥' + money(t.price) + ' · ⭐ ' + ratingText(t.rating) + '</div>' +
    '<button class="btn btn-soft" id="mineReviewBtn" style="margin-top:14px;width:100%;">✍️ 我要评价</button>' +
  '</div>';
  $('#mineReviewBtn').addEventListener('click', function () {
    openReviewEditor({ storeId: t.storeId, dishId: t.dishId, storeName: t.storeName, dishName: t.dishName });
  });
}

async function loadSummary() {
  var period=state.period, seq=++summarySeq;
  var r = await API('/api/eat/summary?period=' + period);
  if (seq !== summarySeq || period !== state.period || !state.me) return;
  $('#statCount').textContent = r.count || 0;
  $('#statSpend').textContent = '¥' + money(r.spend);
  $('#statTop').textContent = r.topDish || r.topStore || '—';
  $('#statTopLbl').textContent = r.topDish ? '最常吃的菜' : '最常吃的店';
  $('#statPeriod').textContent = state.period === 'year' ? '今年' : '本月';
}

$$('.seg-btn').forEach(function (b) {
  b.addEventListener('click', function () {
    state.period = b.dataset.period;
    $$('.seg-btn').forEach(function (x) { x.classList.toggle('on', x === b); });
    loadSummary().catch(function (e) { if (e.status !== 401) fail(e); });
  });
});

function renderMyReviews() {
  var box = $('#mineRecords');
  if (!state.me) { box.innerHTML = ''; return; }
  var records=[];state.reviews.forEach(function(r){records.push(r);(r.sames||[]).forEach(function(child){records.push(child);});});
  var mine = records.filter(function (r) {
    if (r.user && String(r.user.id) === String(state.me.id)) return true;
    return (r.guests || []).some(function (g) { return String(g.id) === String(state.me.id); });
  });
  if (!mine.length) { box.innerHTML = '<div class="empty">'+(reviewMore?'这批记录里还没有你的评价，可继续向前查找。':'还没有评价，快去抽一个任务吧～')+'</div>'; return; }
  box.innerHTML = mine.map(function (r) {
    return '<div class="rec-item">' + imgTag(r.dishImage, r.dishName, 'rec-img') +
      '<div class="r-body"><div class="r-top"><div>' +
        '<div class="r-name">' + esc(r.dishName || '菜品') + '</div>' +
        '<div class="r-store">🍽️ ' + esc(r.storeName || '') + '</div>' +
      '</div><div>' + reviewStars(r.rating) + '</div></div>' +
      (r.comment ? '<div class="r-note">' + esc(r.comment) + '</div>' : '') +
      '<div class="r-time">' + fmtTime(r.createdAt) + '</div>' +
    '</div></div>';
  }).join('');
}

async function loadWall() {
  var r = await API('/api/eat/wall');
  state.wall = r.images || [];
  renderWall();
}
function renderWall() {
  var box = $('#imgWall');
  var items = state.wall.filter(function (it) { return !!safeUrl(it.image); });
  if (!items.length) {
    box.innerHTML = '<div class="empty" style="grid-column:1/-1;">暂无打卡图片</div>';
    return;
  }
  box.innerHTML = items.map(function (it) {
    var u = safeUrl(it.image);
    return '<img class="wall-img" data-view="' + esc(u) + '" src="' + esc(u) + '" loading="lazy" alt="">';
  }).join('');
}
$('#imgWall').addEventListener('click', function (e) {
  var img = e.target.closest('[data-view]');
  if (img) openViewer(img.dataset.view);
});

/* ---- 导出大图：仅拼接同源 /uploads/ 图片（跨域图跳过，避免污染 canvas） ---- */
function loadImage(url) {
  return new Promise(function (resolve, reject) {
    var im = new Image();
    im.onload = function () { resolve(im); };
    im.onerror = function () { reject(new Error('load fail')); };
    im.src = url;
  });
}
async function exportWall() {
  var list = state.wall.map(function (x) { return x.image; })
    .filter(function (u) { return safeUrl(u).indexOf('/uploads/') === 0; });
  if (!list.length) { toast('没有可导出的图片（仅支持本地上传图）'); return; }
  toast('正在合成大图…');
  var loaded = await Promise.all(list.map(function (u) { return loadImage(u).catch(function () { return null; }); }));
  var imgs = loaded.filter(function (x) { return !!x; });
  if (!imgs.length) { toast('图片加载失败'); return; }

  var cols = 3, cell = 400, gap = 8;
  var rows = Math.ceil(imgs.length / cols);
  var W = cols * cell + (cols + 1) * gap;
  var H = rows * cell + (rows + 1) * gap;
  var c = document.createElement('canvas');
  c.width = W; c.height = H;
  var g = c.getContext('2d');
  g.fillStyle = '#FFFFFF';
  g.fillRect(0, 0, W, H);

  imgs.forEach(function (im, i) {
    var r = Math.floor(i / cols), col = i % cols;
    var x = gap + col * (cell + gap);
    var y = gap + r * (cell + gap);
    var sw = im.width, sh = im.height;
    var scale = Math.max(cell / sw, cell / sh);
    var dw = sw * scale, dh = sh * scale;
    var sx = x + (cell - dw) / 2, sy = y + (cell - dh) / 2;
    g.save();
    g.beginPath();
    g.rect(x, y, cell, cell);
    g.clip();
    g.drawImage(im, sx, sy, dw, dh);
    g.restore();
  });

  c.toBlob(function (blob) {
    if (!blob) { toast('导出失败'); return; }
    var url = URL.createObjectURL(blob);
    var a = document.createElement('a');
    a.href = url;
    a.download = 'eat-wall-' + Date.now() + '.png';
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    setTimeout(function () { URL.revokeObjectURL(url); }, 2000);
    toast('大图已导出');
  }, 'image/png');
}
$('#exportWallBtn').addEventListener('click', function () { exportWall().catch(fail); });

/* ============================ 通用表单弹窗 ============================ */
function openForm(title, sub, fields, onSave, ai) {
  formSave = onSave;
  formData = {};
  formSession = {uploading:false,saving:false};
  $('#formSave').disabled=false;$('#formCancel').disabled=false;
  $('#formTitle').textContent = title;
  $('#formSub').textContent = sub || '';
  $('#formSub').style.display = sub ? 'block' : 'none';
  var html = fields.map(function (f) {
    if (f.type === 'select') {
      var opts = (f.options || []).map(function (o) {
        return '<option value="' + esc(o.value) + '"' + (String(o.value) === String(f.value) ? ' selected' : '') + '>' + esc(o.label) + '</option>';
      }).join('');
      return '<div class="field"><label>' + esc(f.label) + '</label><select data-k="' + f.key + '">' + opts + '</select></div>';
    }
    if (f.type === 'file') {
      return '<div class="field"><label>' + esc(f.label) + '</label>' +
        '<input type="file" accept="image/*" data-fk="' + f.key + '">' +
        '<img class="preview" data-pv="' + f.key + '" alt=""></div>';
    }
    if (f.type === 'number') {
      return '<div class="field"><label>' + esc(f.label) + '</label>' +
        '<input type="number" step="any" min="0" data-k="' + f.key + '" value="' + esc(f.value == null ? '' : f.value) + '" placeholder="' + esc(f.placeholder || '') + '"></div>';
    }
    return '<div class="field"><label>' + esc(f.label) + '</label>' +
      '<input type="text" data-k="' + f.key + '" value="' + esc(f.value == null ? '' : f.value) + '" placeholder="' + esc(f.placeholder || '') + '"></div>';
  }).join('');
  if (ai && ai.id != null) html += aiImageBoxHtml(ai);
  $('#formFields').innerHTML = html;
  fields.forEach(function (f) { formData[f.key] = f.value == null ? '' : f.value; });
  $('#formMask').classList.add('show');
}

/* ---------- AI 重新生图：原有提示词 + 用户补充词 ---------- */
function aiImageBoxHtml(ai) {
  var img = safeUrl(ai.image);
  return '<div class="ai-img-box" data-ai-kind="' + esc(ai.kind) + '" data-ai-id="' + esc(ai.id) + '">' +
    '<div class="ai-img-title">🖼️ AI 重新生图</div>' +
    '<div class="ai-img-hint">补充提示词会追加到原有提示词后面，点「重新生图」后台生成，完成后自动替换并删除旧图。</div>' +
    '<div class="ai-img-body">' +
      (img
        ? '<img class="ai-img-preview" src="' + esc(img) + '" alt="">'
        : '<div class="ai-img-preview ai-img-empty">暂无图片</div>') +
      '<div class="ai-img-side">' +
        '<textarea class="ai-img-prompt" rows="3" maxlength="300" placeholder="例如：加一杯冰可乐、背景换成木质餐桌、暖色调"></textarea>' +
        '<div class="ai-img-row"><button type="button" class="btn btn-soft btn-sm" data-ai-regen>重新生图</button>' +
        '<span class="ai-img-status"></span></div>' +
      '</div>' +
    '</div>' +
  '</div>';
}

async function pollAiImage(kind, id, box, btn, st) {
  var tries = 0;
  var timer = setInterval(async function () {
    tries++;
    try {
      var r = await API('/api/eat/image-status?kind=' + encodeURIComponent(kind) + '&id=' + encodeURIComponent(id));
      if (r.status === 'ok') {
        clearInterval(timer);
        btn.disabled = false;
        st.textContent = '✅ 已生成';
        var img = box.querySelector('.ai-img-preview');
        if (r.image) {
          if (img && img.tagName === 'IMG') {
            img.src = r.image + '?t=' + Date.now();
          } else if (img) {
            var ni = document.createElement('img');
            ni.className = 'ai-img-preview';
            ni.src = r.image + '?t=' + Date.now();
            img.replaceWith(ni);
          }
        }
        loadStores().catch(function () {});
        loadDishes().catch(function () {});
        if (kind === 'dish' && currentStore) refreshStore().catch(function () {});
        return;
      }
      if (r.status === 'failed') {
        clearInterval(timer);
        btn.disabled = false;
        st.textContent = '生成失败：' + (r.error || '未知错误');
        return;
      }
      if (tries >= 40) {
        clearInterval(timer);
        btn.disabled = false;
        st.textContent = '仍在生成，可关闭窗口稍后查看';
      }
    } catch (e) { /* 网络抖动继续轮询 */ }
  }, 3000);
}

async function regenImage(btn) {
  var box = btn.closest('.ai-img-box');
  if (!box) return;
  var kind = box.getAttribute('data-ai-kind');
  var id = box.getAttribute('data-ai-id');
  var extra = (box.querySelector('.ai-img-prompt').value || '').trim();
  var st = box.querySelector('.ai-img-status');
  btn.disabled = true;
  st.textContent = '提交中…';
  try {
    await API('/api/eat/' + (kind === 'store' ? 'stores' : 'dishes') + '/' +
      encodeURIComponent(id) + '/regen-image', { method: 'POST', json: { extraPrompt: extra } });
    st.textContent = 'AI 生成中…（约 30–60 秒）';
    pollAiImage(kind, id, box, btn, st);
  } catch (e) {
    st.textContent = (e && e.message) ? e.message : '提交失败';
    btn.disabled = false;
  }
}

$('#formFields').addEventListener('click', function (e) {
  var btn = e.target.closest('[data-ai-regen]');
  if (btn) regenImage(btn);
});

$('#formFields').addEventListener('change', async function (e) {
  var fk = e.target.getAttribute('data-fk');
  if (fk && e.target.files && e.target.files[0]) {
    var session=formSession, data=formData, input=e.target;
    if(!session || session.uploading || session.saving)return;
    session.uploading=true;input.disabled=true;$('#formSave').disabled=true;
    try {
      toast('图片上传中…');var url=await uploadImage(input.files[0]);
      if(session!==formSession)return;if(!url)throw Error('未收到图片地址，请重试');
      data[fk]=url;
      var pv=$('[data-pv="'+fk+'"]');if(pv){pv.src=url;pv.style.display='block';}toast('图片已上传');
    }catch(err){if(session===formSession){input.value='';fail(err);}}
    finally{if(session===formSession){session.uploading=false;input.disabled=false;$('#formSave').disabled=false;}}
    return;
  }
  var k = e.target.getAttribute('data-k');
  if (k) formData[k] = e.target.value;
});

$('#formSave').addEventListener('click', async function () {
  $$('#formFields [data-k]').forEach(function (el) { formData[el.getAttribute('data-k')] = el.value; });
  var session=formSession;
  if (!formSave || !session || session.uploading || session.saving) return;
  session.saving=true;$('#formCancel').disabled=true;$('#formSave').disabled = true;
  try {
    await formSave(formData);
    if(session===formSession){$('#formMask').classList.remove('show');formSession=null;}
  } catch (e) { if(session===formSession) fail(e); }
  finally { if(session===formSession){session.saving=false;$('#formCancel').disabled=false;$('#formSave').disabled=false;} }
});
$('#formCancel').addEventListener('click', function () { if(formSession && formSession.saving)return;formSession=null;$('#formMask').classList.remove('show'); });

/* ---- 添加店铺 ---- */
function openAddStore() {
  if (!state.me) { needLogin(); toast('请先登录'); return; }
  openForm('＋ 添加店铺', '填写店铺信息，把它加入附近好店', [
    { key: 'name', label: '店铺名称', type: 'text', placeholder: '比如：巷口小笼包' },
    { key: 'location', label: '位置', type: 'text', placeholder: '比如：新餐厅 2楼' },
    { key: 'image', label: '图片（可选，可留空）', type: 'file' }
  ], async function (fd) {
    if (!String(fd.name || '').trim()) throw new Error('请填写店铺名称');
    await API('/api/eat/stores', {
      method: 'POST',
      json: { name: String(fd.name).trim(), location: String(fd.location || '').trim(), image: fd.image || '' }
    });
    toast('✅ 店铺已添加');
    await loadStores().catch(function(){toast('店铺已保存，列表未刷新，请刷新页面');});
  });
}
$('#addStoreBtn').addEventListener('click', openAddStore);
var uploadTip = $('#storeUploadTip');
if (uploadTip) uploadTip.addEventListener('click', openAddStore);

/* ---- 添加菜品（支持预选店铺：店铺详情页最后一个菜品下面的按钮会带上该店） ---- */
function openDishForm(presetStoreId) {
  if (!state.me) { needLogin(); toast('请先登录'); return; }
  if (!state.stores.length) { toast('先添加一家店铺吧～'); return; }
  var sid = (presetStoreId != null) ? presetStoreId : state.stores[0].id;
  openForm('＋ 添加菜品', '给店里加一道菜，它会出现在转盘上', [
    { key: 'storeId', label: '所属店铺', type: 'select', value: sid, options: state.stores.map(function (s) { return { value: s.id, label: s.name }; }) },
    { key: 'name', label: '菜品名称', type: 'text', placeholder: '比如：鲜肉小笼' },
    { key: 'price', label: '价格（元，免费填 0）', type: 'number', placeholder: '比如：18' },
    { key: 'image', label: '图片（可选，可留空）', type: 'file' }
  ], async function (fd) {
    if (!String(fd.name || '').trim()) throw new Error('请填写菜品名称');
    if (!String(fd.price == null ? '' : fd.price).trim() || !Number.isFinite(Number(fd.price)) || Number(fd.price) < 0) throw new Error('价格须为非负数，免费请填 0');
    await API('/api/eat/dishes', {
      method: 'POST',
      json: { storeId: Number(fd.storeId), name: String(fd.name).trim(), price: Number(fd.price), image: fd.image || '' }
    });
    toast('✅ 菜品已添加');
    await loadDishes().catch(function(){toast('菜品已保存，列表未刷新，请刷新页面');});
    if ($('#page-store').classList.contains('active') && currentStore && String(currentStore.id) === String(fd.storeId)) await refreshStore();
  });
}
$('#addDishBtn').addEventListener('click', function () { openDishForm(null); });

/* ---- 编辑 / 删除店铺 ---- */
function editStore() {
  var s = currentStore;
  if (!s) return;
  openForm('编辑店铺', '修改店铺信息', [
    { key: 'name', label: '店铺名称', type: 'text', value: s.name },
    { key: 'location', label: '位置', type: 'text', value: s.location },
    { key: 'image', label: '更换图片（可选，留空不变）', type: 'file' }
  ], async function (fd) {
    if (!String(fd.name || '').trim()) throw new Error('请填写店铺名称');
    var payload = { name: String(fd.name).trim(), location: String(fd.location || '').trim() };
    if (fd.image) payload.image = fd.image;
    await API('/api/eat/stores/' + s.id, { method: 'PUT', json: payload });
    toast('已保存');
    await loadStores();
    await openStore(s.id);
  }, { kind: 'store', id: s.id, image: s.image });
}
function deleteStore() {
  var s = currentStore;
  if (!s) return;
  showInfo({
    title: '删除店铺',
    sub: '会一并删除该店所有菜品与评价，确定吗？',
    body: '<div class="target-box"><b>' + esc(s.name) + '</b></div>',
    primaryText: '确认删除',
    onPrimary: async function () {
      try {
        await API('/api/eat/stores/' + s.id, { method: 'DELETE' });
        toast('店铺已删除');
        await loadStores();
        await loadDishes();
        showTab('home');
      } catch (e) { fail(e); }
    },
    secondaryText: '取消'
  });
}

/* ---- 编辑 / 删除菜品 ---- */
function editDish(id) {
  var d = null;
  for (var i = 0; i < currentStoreDishes.length; i++) if (String(currentStoreDishes[i].id) === String(id)) d = currentStoreDishes[i];
  if (!d) return;
  openForm('编辑菜品', '修改菜品信息', [
    { key: 'name', label: '菜品名称', type: 'text', value: d.name },
    { key: 'price', label: '价格（元，免费填 0）', type: 'number', value: d.price },
    { key: 'image', label: '更换图片（可选，留空不变）', type: 'file' }
  ], async function (fd) {
    if (!String(fd.name || '').trim()) throw new Error('请填写菜品名称');
    if (!String(fd.price == null ? '' : fd.price).trim() || !Number.isFinite(Number(fd.price)) || Number(fd.price) < 0) throw new Error('价格须为非负数，免费请填 0');
    var payload = { name: String(fd.name).trim(), price: Number(fd.price) };
    if (fd.image) payload.image = fd.image;
    await API('/api/eat/dishes/' + d.id, { method: 'PUT', json: payload });
    toast('已保存');
    await openStore(currentStore.id);
    await loadDishes();
  }, { kind: 'dish', id: d.id, image: d.image });
}
function deleteDish(id) {
  var d = null;
  for (var i = 0; i < currentStoreDishes.length; i++) if (String(currentStoreDishes[i].id) === String(id)) d = currentStoreDishes[i];
  if (!d) return;
  showInfo({
    title: '删除菜品',
    sub: '会同时删除该菜的评价，确定吗？',
    body: '<div class="target-box"><b>' + esc(d.name) + '</b></div>',
    primaryText: '确认删除',
    onPrimary: async function () {
      try {
        await API('/api/eat/dishes/' + d.id, { method: 'DELETE' });
        toast('菜品已删除');
        await loadDishes();
        await loadStores();
        await openStore(currentStore.id);
      } catch (e) { fail(e); }
    },
    secondaryText: '取消'
  });
}

/* ============================ 打开页面时的任务弹窗 ============================ */
function showTaskModal() {
  var t = state.task;
  if (!t) return;
  $('#taskBox').innerHTML =
    '<div class="tname">' + esc(t.dishName) + '</div>' +
    '<div class="tmeta">你要吃的是 ' + esc(t.dishName) +
    '<br>位置在 ' + esc(t.location || '') +
    '<br>价格是 ' + money(t.price) + ' 元' +
    '<br>评分 ' + ratingText(t.rating) + '</div>';
  $('#taskMask').classList.add('show');
}
$('#knowBtn').addEventListener('click', function () { $('#taskMask').classList.remove('show'); });
$('#goReviewBtn').addEventListener('click', function () {
  $('#taskMask').classList.remove('show');
  var t = state.task;
  if (t) openReviewEditor({ storeId: t.storeId, dishId: t.dishId, storeName: t.storeName, dishName: t.dishName });
  else openReviewEditor({});
});

/* ============================ 图片查看器 ============================ */
function openViewer(url) {
  url = safeUrl(url);
  if (!url) return;
  $('#viewerImg').src = url;
  $('#viewerMask').classList.add('show');
}
$('#viewerMask').addEventListener('click', function () { $('#viewerMask').classList.remove('show'); });

/* ============================ 启动 ============================ */
function setupCanvas() {
  var c = $('#wheelCanvas');
  if (c) { c.width = 600; c.height = 600; }
}

setupCanvas();
init();
