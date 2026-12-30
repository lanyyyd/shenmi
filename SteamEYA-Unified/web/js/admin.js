/* ==========================================================================
   茶π管理后台 · 单页框架（原生 JS，无依赖）
   - 侧边栏 / 主题 / 路由（#/xxx）/ 通用工具（toast、confirm、prompt、api、格式化）
   - 各页面模块通过 Admin.page('id', {...}) 注册
   ========================================================================== */
(function () {
  'use strict';

  /* ---------------- 图标 ---------------- */
  var ICONS = {
    grid: '<rect x="3" y="3" width="7" height="7" rx="2"/><rect x="14" y="3" width="7" height="7" rx="2"/><rect x="3" y="14" width="7" height="7" rx="2"/><rect x="14" y="14" width="7" height="7" rx="2"/>',
    users: '<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/>',
    game: '<path d="M6 12h4M8 10v4"/><circle cx="16" cy="11" r="1"/><circle cx="18.5" cy="13.5" r="1"/><path d="M17.32 5H6.68a4 4 0 0 0-3.95 3.36L1.6 17.1a2.4 2.4 0 0 0 4.1 2.06L8 17h8l2.3 2.16a2.4 2.4 0 0 0 4.1-2.06L21.27 8.36A4 4 0 0 0 17.32 5Z"/>',
    save: '<path d="M19 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11l5 5v11a2 2 0 0 1-2 2Z"/><path d="M17 21v-8H7v8M7 3v5h8"/>',
    steam: '<path d="M12 2a10 10 0 0 0-9.9 8.6l5.2 2.2a3 3 0 0 1 1.7-.5h.3l2.3-3.3v-.1a4 4 0 1 1 4 4h-.1l-3.3 2.3v.3a3 3 0 0 1-5.9.7L2.5 14.3A10 10 0 1 0 12 2Z"/><circle cx="15.5" cy="8.5" r="2.5"/>',
    image: '<rect x="3" y="3" width="18" height="18" rx="2"/><circle cx="8.5" cy="8.5" r="1.5"/><path d="m21 15-5-5L5 21"/>',
    download: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 10 5 5 5-5"/><path d="M12 15V3"/>',
    book: '<path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20"/><path d="M6.5 2H20v20H6.5A2.5 2.5 0 0 1 4 19.5v-15A2.5 2.5 0 0 1 6.5 2Z"/>',
    star: '<path d="m12 2 3.1 6.3 6.9 1-5 4.9 1.2 6.8L12 17.8 5.8 21l1.2-6.8-5-4.9 6.9-1L12 2Z"/>',
    award: '<circle cx="12" cy="8" r="6"/><path d="M15.5 13 17 22l-5-3-5 3 1.5-9"/>',
    gift: '<rect x="3" y="8" width="18" height="4" rx="1"/><path d="M12 8v13M5 12v9h14v-9"/><path d="M12 8a3 3 0 1 0-3-3c0 2 3 3 3 3ZM12 8a3 3 0 1 1 3-3c0 2-3 3-3 3Z"/>',
    bot: '<rect x="4" y="8" width="16" height="12" rx="3"/><path d="M12 8V4M8 12h.01M16 12h.01M9 16h6"/>',
    sparkles: '<path d="m12 3 1.9 4.6L18.5 9.5 13.9 11.4 12 16l-1.9-4.6L5.5 9.5l4.6-1.9L12 3Z"/><path d="M19 15l.9 2.1L22 18l-2.1.9L19 21l-.9-2.1L16 18l2.1-.9L19 15Z"/>',
    message: '<path d="M21 15a2 2 0 0 1-2 2H8l-5 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v10Z"/>',
    logout: '<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><path d="m16 17 5-5-5-5M21 12H9"/>',
    sun: '<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/>',
    moon: '<path d="M21 12.8A9 9 0 1 1 11.2 3a7 7 0 0 0 9.8 9.8Z"/>',
    auto: '<circle cx="12" cy="12" r="9"/><path d="M12 3a9 9 0 0 1 0 18Z"/>',
    refresh: '<path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/>',
    plus: '<path d="M12 5v14M5 12h14"/>',
    search: '<circle cx="11" cy="11" r="7"/><path d="m21 21-4.3-4.3"/>',
    trash: '<path d="M3 6h18M8 6V4a1 1 0 0 1 1-1h6a1 1 0 0 1 1 1v2M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/>',
    edit: '<path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z"/>',
    check: '<path d="m20 6-11 11-5-5"/>',
    x: '<path d="M18 6 6 18M6 6l12 12"/>',
    chevron: '<path d="m9 18 6-6-6-6"/>',
    external: '<path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/><path d="M15 3h6v6M10 14 21 3"/>',
    clock: '<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>',
    alert: '<path d="M12 9v4M12 17h.01"/><path d="M10.3 3.9 2 18a2 2 0 0 0 1.7 3h16.6a2 2 0 0 0 1.7-3L13.7 3.9a2 2 0 0 0-3.4 0Z"/>',
    info: '<circle cx="12" cy="12" r="9"/><path d="M12 11v5M12 8h.01"/>'
  };

  function icon(name, cls) {
    return '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"' +
      (cls ? ' class="' + cls + '"' : '') + '>' + (ICONS[name] || '') + '</svg>';
  }

  /* ---------------- 导航 ---------------- */
  var NAV = [
    { group: '概览', items: [
      { id: 'overview', label: '运行总览', icon: 'grid', title: '今日运行状态与数据总览' }
    ]},
    { group: '运营', items: [
      { id: 'users', label: '用户管理', icon: 'users', title: '用户、封禁、邀请码、推送配置' },
      { id: 'cloud', label: '云游戏', icon: 'game', title: '云游戏账号与检测' },
      { id: 'saves', label: '云存档', icon: 'save', title: '云存档管理' },
      { id: 'steam', label: 'Steam', icon: 'steam', title: 'Steam 账号分发' }
    ]},
    { group: '内容', items: [
      { id: 'wallpapers', label: '壁纸库', icon: 'image', title: '客户端壁纸库' },
      { id: 'update', label: '客户端更新', icon: 'download', title: '版本与安装包' },
      { id: 'qa', label: '题库', icon: 'book', title: '搜题题库' },
      { id: 'tips', label: '导航 Tips', icon: 'sparkles', title: '导航气泡文案' }
    ]},
    { group: '社区', items: [
      { id: 'points', label: '积分', icon: 'star', title: '积分、商品与订单' },
      { id: 'level', label: '等级', icon: 'award', title: '经验与等级' },
      { id: 'gacha', label: '抽卡', icon: 'gift', title: '卡池与奖品' },
      { id: 'ai', label: 'AI 助手', icon: 'bot', title: '小火人设置' },
      { id: 'ai-image', label: 'AI 生图', icon: 'sparkles', title: 'AI 配图设置' }
    ]}
  ];

  /* ---------------- 基础工具 ---------------- */
  function $(id) { return document.getElementById(id); }

  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  var toastTimer = null;
  function toast(msg, type) {
    var t = $('admToast');
    if (!t) {
      t = document.createElement('div');
      t.id = 'admToast';
      document.body.appendChild(t);
    }
    t.textContent = msg;
    t.className = 'on' + (type === 'err' ? ' err' : type === 'ok' ? ' ok' : '');
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { t.className = ''; }, 2400);
  }

  function fmtNum(n) { return Number(n || 0).toLocaleString('zh-CN'); }
  function pad2(n) { return String(n).padStart(2, '0'); }
  function fmtTime(ts) {
    if (!ts) return '—';
    var d = new Date(Number(ts));
    if (isNaN(d.getTime())) return '—';
    return d.getFullYear() + '-' + pad2(d.getMonth() + 1) + '-' + pad2(d.getDate()) + ' ' + pad2(d.getHours()) + ':' + pad2(d.getMinutes());
  }
  function fmtTimeSec(ts) {
    if (!ts) return '—';
    var d = new Date(Number(ts));
    if (isNaN(d.getTime())) return '—';
    return fmtTime(ts) + ':' + pad2(d.getSeconds());
  }
  function fmtRel(ts) {
    if (!ts) return '—';
    var s = Math.floor((Date.now() - Number(ts)) / 1000);
    if (s < 0) return '刚刚';
    if (s < 60) return '刚刚';
    if (s < 3600) return Math.floor(s / 60) + ' 分钟前';
    if (s < 86400) return Math.floor(s / 3600) + ' 小时前';
    if (s < 2592000) return Math.floor(s / 86400) + ' 天前';
    return fmtTime(ts).slice(0, 10);
  }
  function fmtSize(b) {
    b = Number(b || 0);
    if (!b) return '0 B';
    if (b >= 1024 * 1024 * 1024) return (b / 1024 / 1024 / 1024).toFixed(1) + ' GB';
    if (b >= 1024 * 1024) return (b / 1024 / 1024).toFixed(1) + ' MB';
    if (b >= 1024) return Math.round(b / 1024) + ' KB';
    return b + ' B';
  }

  /* API 请求：非 2xx 或 ok===false 时抛出带可读消息的 Error */
  async function api(url, opts) {
    var r;
    var method = String(opts && opts.method || 'GET').toUpperCase();
    // A cancelled read cannot complete on a different route. Never cancel a submitted mutation.
    if (method === 'GET' && activeRoute && !(opts && opts.signal)) {
      opts = Object.assign({}, opts || {}, { signal: activeRoute.signal });
    }
    try { r = await fetch(url, opts); }
    catch (e) {
      if (e && e.name === 'AbortError') throw e;
      throw new Error('网络连接失败，请检查网络后重试');
    }
    var d = {};
    try { d = await r.json(); }
    catch (e) {
      if (e && e.name === 'AbortError') throw e;
      if (r.ok) throw new Error('服务器返回了无法识别的响应，请刷新后重试');
    }
    if (!r.ok || d.ok === false) {
      var msg = r.status === 401 ? '登录已过期，请重新登录' :
        r.status === 403 ? '权限不足，请使用有权限的管理员账号' :
        (d.detail || d.error || d.message || ('请求失败（' + r.status + '）'));
      var error = new Error(typeof msg === 'string' ? msg : JSON.stringify(msg));
      error.status = r.status;
      throw error;
    }
    return d;
  }

  function jsonBody(data) {
    return { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data || {}) };
  }

  /* ---------------- 弹窗：确认 / 输入 ---------------- */
  function modalRoot() {
    var r = $('admModalRoot');
    if (!r) { r = document.createElement('div'); r.id = 'admModalRoot'; document.body.appendChild(r); }
    return r;
  }

  function confirmDialog(msg, opts) {
    opts = opts || {};
    return new Promise(function (resolve) {
      var el = document.createElement('div');
      el.className = 'adm-modal on';
      el.innerHTML =
        '<div class="adm-modal-card sm" role="dialog" aria-modal="true">' +
          '<div class="adm-modal-h"><span>' + esc(opts.title || '请确认') + '</span><span class="grow"></span></div>' +
          '<div class="adm-modal-b">' + esc(msg).replace(/\n/g, '<br>') + '</div>' +
          '<div class="adm-modal-f">' +
            '<button type="button" class="admin-btn" data-act="cancel">' + esc(opts.cancelText || '取消') + '</button>' +
            '<button type="button" class="admin-btn ' + (opts.danger ? 'danger solid' : 'primary') + '" data-act="ok">' + esc(opts.okText || '确定') + '</button>' +
          '</div>' +
        '</div>';
      modalRoot().appendChild(el);
      var origin = document.activeElement;
      var dismiss = function () { done(false); };
      dismissDialogs.add(dismiss);
      var done = function (v) {
        if (!dismissDialogs.delete(dismiss)) return;
        document.removeEventListener('keydown', onKey); el.remove();
        if (origin && origin.isConnected && typeof origin.focus === 'function') origin.focus();
        resolve(v);
      };
      function onKey(e) { if (e.key === 'Escape') { e.stopPropagation(); done(false); } }
      el.addEventListener('click', function (e) {
        if (e.target === el) return done(false);
        var b = e.target.closest('button[data-act]');
        if (b) done(b.dataset.act === 'ok');
      });
      document.addEventListener('keydown', onKey);
      var ok = el.querySelector(opts.danger ? '[data-act="cancel"]' : '[data-act="ok"]');
      if (ok) ok.focus();
    });
  }

  function promptDialog(opts) {
    opts = opts || {};
    return new Promise(function (resolve) {
      var el = document.createElement('div');
      el.className = 'adm-modal on';
      var multi = opts.type === 'textarea';
      el.innerHTML =
        '<div class="adm-modal-card" role="dialog" aria-modal="true">' +
          '<div class="adm-modal-h"><span>' + esc(opts.title || '请输入') + '</span><span class="grow"></span></div>' +
          '<div class="adm-modal-b">' +
            (opts.label ? '<div class="adm-label">' + esc(opts.label) + '</div>' : '') +
            (multi
              ? '<textarea class="adm-textarea" id="admPromptInput" placeholder="' + esc(opts.placeholder || '') + '">' + esc(opts.value || '') + '</textarea>'
              : '<input class="adm-input" id="admPromptInput" type="' + esc(opts.inputType || 'text') + '" placeholder="' + esc(opts.placeholder || '') + '" value="' + esc(opts.value || '') + '">') +
            (opts.hint ? '<div class="adm-hint" style="margin-top:7px">' + esc(opts.hint) + '</div>' : '') +
            '<div class="adm-form-msg err" id="admPromptErr"></div>' +
          '</div>' +
          '<div class="adm-modal-f">' +
            '<button type="button" class="admin-btn" data-act="cancel">' + esc(opts.cancelText || '取消') + '</button>' +
            '<button type="button" class="admin-btn primary" data-act="ok">' + esc(opts.okText || '确定') + '</button>' +
          '</div>' +
        '</div>';
      modalRoot().appendChild(el);
      var inp = el.querySelector('#admPromptInput');
      var origin = document.activeElement;
      var dismiss = function () { done(null); };
      dismissDialogs.add(dismiss);
      var done = function (v) {
        if (!dismissDialogs.delete(dismiss)) return;
        document.removeEventListener('keydown', onKey); el.remove();
        if (origin && origin.isConnected && typeof origin.focus === 'function') origin.focus();
        resolve(v);
      };
      function onKey(e) {
        if (e.key === 'Escape') { e.stopPropagation(); done(null); }
        else if (e.key === 'Enter' && !multi && !e.isComposing) { e.preventDefault(); submit(); }
      }
      function submit() {
        var v = inp.value;
        if (opts.required && !String(v).trim()) {
          el.querySelector('#admPromptErr').textContent = '内容不能为空';
          inp.focus();
          return;
        }
        done(v);
      }
      el.addEventListener('click', function (e) {
        if (e.target === el) return done(null);
        var b = e.target.closest('button[data-act]');
        if (b) b.dataset.act === 'ok' ? submit() : done(null);
      });
      document.addEventListener('keydown', onKey);
      inp.focus();
      if (!multi && inp.select) inp.select();
    });
  }

  /* ---------------- 主题 ---------------- */
  var THEME_KEY = 'chat_theme_mode';
  var MODES = ['auto', 'light', 'dark'];
  function resolveTheme(mode) {
    if (mode === 'light') return 'light';
    if (mode === 'dark') return 'dark';
    var h = new Date().getHours();
    return (h >= 6 && h < 18) ? 'light' : 'dark';
  }
  function readMode() {
    var m = 'auto';
    try { m = localStorage.getItem(THEME_KEY) || 'auto'; } catch (e) {}
    return MODES.indexOf(m) >= 0 ? m : 'auto';
  }
  function applyTheme(mode) {
    document.documentElement.dataset.mode = mode;
    document.documentElement.dataset.theme = resolveTheme(mode);
    try { localStorage.setItem(THEME_KEY, mode); } catch (e) {}
    var btn = $('admThemeBtn');
    if (btn) btn.innerHTML = icon(mode === 'light' ? 'sun' : mode === 'dark' ? 'moon' : 'auto') +
      '<span>主题：' + (mode === 'light' ? '浅色' : mode === 'dark' ? '深色' : '自动') + '</span>';
  }
  function cycleTheme() {
    var cur = document.documentElement.dataset.mode || readMode();
    var idx = MODES.indexOf(cur);
    if (idx < 0) idx = 0;
    applyTheme(MODES[(idx + 1) % MODES.length]);
  }

  /* ---------------- 路由 / 页面注册 ---------------- */
  var pages = {};
  var currentId = null;
  var currentCleanup = null;
  var me = null, bootError = null, activeRoute = null;
  var guards = [], dismissDialogs = new Set(), pendingActions = new Set();

  function watchDraft(check) { guards.push(check); }
  function hasDraft() { return guards.some(function (check) { return check(); }); }
  // Lock by resource/action, not just by element: periodic table refreshes replace buttons.
  async function once(key, button, run) {
    if (pendingActions.has(key)) return;
    pendingActions.add(key);
    if (button) { button.disabled = true; button.setAttribute('aria-busy', 'true'); }
    try { return await run(); }
    finally {
      pendingActions.delete(key);
      if (button) { button.disabled = false; button.removeAttribute('aria-busy'); }
    }
  }
  function closeSidebar() {
    var side = $('adminSidebar'), toggle = $('admSideToggle');
    if (side) side.classList.remove('open');
    document.body.classList.remove('side-open');
    if (toggle) toggle.setAttribute('aria-expanded', 'false');
  }

  function page(id, def) {
    def.id = id;
    pages[id] = def;
  }

  function pageIdFromHash() {
    var h = String(location.hash || '').replace(/^#\/?/, '').split('?')[0].trim();
    return h || 'overview';
  }

  function onCleanup(fn) {
    if (typeof fn === 'function') {
      var prev = currentCleanup;
      currentCleanup = function () { try { prev && prev(); } catch (e) {} try { fn(); } catch (e) {} };
    }
  }

  function setHeader(o) {
    if (!o) return;
    if (o.eyebrow !== undefined && $('adminPageEyebrow')) $('adminPageEyebrow').textContent = o.eyebrow;
    if (o.title !== undefined && $('adminPageTitle')) $('adminPageTitle').textContent = o.title;
    if (o.sub !== undefined && $('adminPageSub')) $('adminPageSub').textContent = o.sub;
    if (o.actions !== undefined && $('adminTopActions')) $('adminTopActions').innerHTML = o.actions;
  }

  function denyHTML() {
    return '<div class="adm-deny">' +
      '<h2>需要管理员权限</h2>' +
      '<p>请使用管理员账号登录后访问后台。</p>' +
      '<a class="admin-btn primary" href="/">去登录</a>' +
      '</div>';
  }

  function renderRoute() {
    var id = pageIdFromHash();
    var def = pages[id];
    if (!def) { id = 'overview'; def = pages[id]; }
    if (!def) return;

    if (currentId && hasDraft() && !window.confirm('还有未保存的修改。要放弃修改并离开当前页面吗？')) {
      if (pageIdFromHash() !== currentId) history.replaceState(history.state, '', '#/' + currentId);
      return;
    }
    closeSidebar();
    dismissDialogs.forEach(function (dismiss) { dismiss(); });
    if (activeRoute) activeRoute.abort();
    activeRoute = new AbortController();
    guards = [];
    if (typeof currentCleanup === 'function') { try { currentCleanup(); } catch (e) {} }
    currentCleanup = null;
    currentId = id;

    // 侧边栏高亮
    var items = document.querySelectorAll('.admin-sidebar .admin-nav-item[data-page]');
    for (var i = 0; i < items.length; i++) items[i].classList.toggle('on', items[i].dataset.page === id);

    var top = $('adminTopbar'), view = $('adminView');
    if (!top || !view) return;
    top.innerHTML =
      '<div>' +
        '<div class="eyebrow" id="adminPageEyebrow">' + esc(def.eyebrow || '') + '</div>' +
        '<h1 id="adminPageTitle">' + esc(def.title || '') + '</h1>' +
        '<div class="sub" id="adminPageSub">' + esc(def.sub || '') + '</div>' +
      '</div>' +
      '<div class="grow"></div>' +
      '<div class="admin-top-actions" id="adminTopActions"></div>';
    // Render into a fresh element. Closures holding an old root can only update a detached node.
    var fresh = view.cloneNode(false); view.replaceWith(fresh); view = fresh;
    view.className = 'admin-page admin-view-enter';
    document.title = (def.title || '管理后台') + ' · 茶π管理后台';

    if (!me || !me.isAdmin) {
      if (bootError) {
        view.innerHTML = '<div class="adm-deny"><h2>无法打开管理后台</h2><p>' +
          esc(bootError.message) + '</p>' + (bootError.status === 401 || bootError.status === 403
          ? '<a class="admin-btn primary" href="/">去登录</a>'
          : '<button class="admin-btn" data-reload>重新加载</button>') + '</div>';
        var retry = view.querySelector('[data-reload]');
        if (retry) retry.onclick = function () { location.reload(); };
      } else view.innerHTML = denyHTML();
      return;
    }
    try {
      def.render(view, activeRoute.signal);
    } catch (e) {
      view.innerHTML = '<div class="empty-state">页面加载出错：' + esc(e && e.message || e) + '</div>';
    }
  }

  function go(id) {
    if (pageIdFromHash() === id) { renderRoute(); return; }
    location.hash = '#/' + id;
  }

  function refresh() { renderRoute(); }

  /* ---------------- 侧边栏 ---------------- */
  function buildSidebar() {
    var side = $('adminSidebar');
    if (!side) return;
    var html = '<a class="admin-brand" href="#/overview">' +
      '<div class="admin-brand-mark">茶</div>' +
      '<div class="admin-brand-txt"><b>茶π · 管理后台</b><span>STEAMEYA CONSOLE</span></div>' +
      '</a><div class="admin-nav-scroll">';
    NAV.forEach(function (group) {
      html += '<div class="admin-nav-group">' + group.group + '</div>';
      group.items.forEach(function (item) {
        html += '<a class="admin-nav-item" data-page="' + item.id + '" href="#/' + item.id + '"' +
          (item.title ? ' title="' + esc(item.title) + '"' : '') + '>' + icon(item.icon) +
          '<span>' + item.label + '</span></a>';
      });
    });
    html += '</div><div class="admin-side-foot">' +
      '<button class="admin-side-btn" id="admThemeBtn" type="button"></button>' +
      '<a class="admin-side-btn" href="/">' + icon('message') + '<span>返回聊天室</span></a>' +
      '<button class="admin-side-btn danger" id="admLogoutBtn" type="button">' + icon('logout') + '<span>退出登录</span></button>' +
      '</div>';
    side.innerHTML = html;

    side.addEventListener('click', function (event) {
      if (event.target.closest('a[href^="#/"]')) closeSidebar();
    });
    $('admThemeBtn').addEventListener('click', cycleTheme);
    $('admLogoutBtn').addEventListener('click', async function () {
      if(this.disabled)return;
      this.disabled=true;
      try{var r=await fetch('/api/logout',{method:'POST'});if(r.status!==401){if(!r.ok)throw Error();var d=await r.json();if(!d.ok)throw Error();}}
      catch(e){this.disabled=false;toast('未能退出登录，请检查网络后重试','err');return;}
      location.href='/';
    });

    var toggle = $('admSideToggle');
    var mask = $('admSideMask');
    if (toggle) toggle.addEventListener('click', function () {
      side.classList.toggle('open');
      var open = side.classList.contains('open');
      document.body.classList.toggle('side-open', open);
      toggle.setAttribute('aria-expanded', String(open));
    });
    if (mask) mask.addEventListener('click', closeSidebar);
  }

  /* ---------------- 启动 ---------------- */
  async function boot() {
    document.body.classList.add('admin-body');
    buildSidebar();
    applyTheme(readMode());
    try {
      var d = await api('/api/me');
      me = d.user || null;
    } catch (e) { me = null; bootError = e; }
    window.addEventListener('hashchange', renderRoute);
    window.addEventListener('beforeunload', function (e) {
      if (hasDraft()) { e.preventDefault(); e.returnValue = ''; }
    });
    renderRoute();
    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape' && document.body.classList.contains('side-open')) {
        closeSidebar();
      }
    });
  }

  /* ---------------- 导出 ---------------- */
  window.Admin = {
    $: $, esc: esc, toast: toast, icon: icon,
    fmtNum: fmtNum, fmtTime: fmtTime, fmtTimeSec: fmtTimeSec, fmtRel: fmtRel, fmtSize: fmtSize,
    api: api, jsonBody: jsonBody,
    confirm: confirmDialog, prompt: promptDialog,
    page: page, go: go, refresh: refresh, setHeader: setHeader, onCleanup: onCleanup, watchDraft: watchDraft, once: once,
    get me() { return me; },
    get current() { return currentId; },
    NAV: NAV,
    // 常用小工具
    qs: function (sel, root) { return (root || document).querySelector(sel); },
    qsa: function (sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); },
    debounce: function (fn, ms) {
      var t; return function () { var a = arguments, self = this; clearTimeout(t); t = setTimeout(function () { fn.apply(self, a); }, ms || 200); };
    }
  };

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', boot);
  else boot();
})();
