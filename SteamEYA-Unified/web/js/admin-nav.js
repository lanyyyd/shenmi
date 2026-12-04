/* 茶π管理后台 · 统一侧边栏 / 主题 / 退出（原生 JS，无依赖） */
(function () {
  'use strict';

  var NAV = [
    { group: '概览', items: [
      { label: '运行总览', href: '/admin.html', icon: 'grid', title: '今日运行状态与数据总览' }
    ]},
    { group: '运营', items: [
      { label: '用户管理', href: '/admin-users.html', icon: 'users', title: '用户、封禁、邀请码、推送配置' },
      { label: '云游戏', href: '/admin-cloud.html', icon: 'game', title: '云游戏账号与检测' },
      { label: '云存档', href: '/admin-saves.html', icon: 'save', title: '云存档管理' },
      { label: 'Steam', href: '/admin-steam.html', icon: 'steam', title: 'Steam 账号分发' }
    ]},
    { group: '内容', items: [
      { label: '壁纸库', href: '/admin-wallpapers.html', icon: 'image', title: '客户端壁纸库' },
      { label: '客户端更新', href: '/admin-update.html', icon: 'download', title: '版本与安装包' },
      { label: '题库', href: '/admin-qa.html', icon: 'book', title: '搜题题库' },
      { label: '导航 Tips', href: '/admin-tips.html', icon: 'sparkles', title: '导航气泡文案' }
    ]},
    { group: '社区', items: [
      { label: '积分', href: '/admin-points.html', icon: 'star', title: '积分、商品与订单' },
      { label: '等级', href: '/admin-level.html', icon: 'award', title: '经验与等级' },
      { label: '抽卡', href: '/admin-gacha.html', icon: 'gift', title: '卡池与奖品' },
      { label: 'AI 助手', href: '/admin-ai.html', icon: 'bot', title: '小火人设置' },
      { label: 'AI 生图', href: '/admin-ai-image.html', icon: 'sparkles', title: 'AI 配图设置' }
    ]}
  ];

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
    auto: '<circle cx="12" cy="12" r="9"/><path d="M12 3a9 9 0 0 1 0 18Z"/>'
  };

  function svg(name) {
    return '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">' + (ICONS[name] || '') + '</svg>';
  }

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
    var btn = document.getElementById('admThemeBtn');
    if (btn) btn.innerHTML = svg(mode === 'light' ? 'sun' : mode === 'dark' ? 'moon' : 'auto') +
      '<span>主题：' + (mode === 'light' ? '浅色' : mode === 'dark' ? '深色' : '自动') + '</span>';
  }

  function cycleTheme() {
    var cur = document.documentElement.dataset.mode || readMode();
    var idx = MODES.indexOf(cur);
    if (idx < 0) idx = 0;
    applyTheme(MODES[(idx + 1) % MODES.length]);
  }

  function norm(p) {
    p = String(p || '/').split('?')[0].split('#')[0].replace(/\/+$/, '');
    return p || '/';
  }

  function isOn(href) {
    var here = norm(location.pathname).replace(/\.html$/, '');
    var target = norm(href).replace(/\.html$/, '');
    return here === target;
  }

  function injectCSS() {
    if (document.getElementById('admin-ui-css')) return;
    var link = document.createElement('link');
    link.id = 'admin-ui-css';
    link.rel = 'stylesheet';
    link.href = '/css/admin.css';
    document.head.appendChild(link);
  }

  function buildSidebar() {
    if (document.querySelector('.admin-sidebar')) return;

    var side = document.createElement('aside');
    side.className = 'admin-sidebar';
    side.id = 'adminSidebar';

    var html = '<div class="admin-brand">' +
      '<div class="admin-brand-mark">茶</div>' +
      '<div class="admin-brand-txt"><b>茶π · 管理后台</b><span>STEAMEYA CONSOLE</span></div>' +
      '</div><div class="admin-nav-scroll">';

    NAV.forEach(function (group) {
      html += '<div class="admin-nav-group">' + group.group + '</div>';
      group.items.forEach(function (item) {
        html += '<a class="admin-nav-item' + (isOn(item.href) ? ' on' : '') + '" href="' + item.href + '"' +
          (item.title ? ' title="' + item.title + '"' : '') + '>' + svg(item.icon) +
          '<span>' + item.label + '</span></a>';
      });
    });

    html += '</div><div class="admin-side-foot">' +
      '<button class="admin-side-btn" id="admThemeBtn" type="button"></button>' +
      '<a class="admin-nav-item" href="/" style="margin-top:2px">' + svg('message') + '<span>返回聊天室</span></a>' +
      '<button class="admin-side-btn danger" id="admLogoutBtn" type="button">' + svg('logout') + '<span>退出登录</span></button>' +
      '</div>';

    side.innerHTML = html;
    document.body.appendChild(side);

    var toggle = document.createElement('button');
    toggle.className = 'admin-side-toggle';
    toggle.id = 'admSideToggle';
    toggle.type = 'button';
    toggle.setAttribute('aria-label', '打开导航');
    toggle.innerHTML = svg('grid');
    document.body.appendChild(toggle);

    var mask = document.createElement('div');
    mask.className = 'admin-side-mask';
    document.body.appendChild(mask);

    toggle.addEventListener('click', function () {
      side.classList.toggle('open');
      document.body.classList.toggle('side-open', side.classList.contains('open'));
    });
    mask.addEventListener('click', function () {
      side.classList.remove('open');
      document.body.classList.remove('side-open');
    });

    document.getElementById('admThemeBtn').addEventListener('click', cycleTheme);
    document.getElementById('admLogoutBtn').addEventListener('click', function () {
      if (typeof window.logout === 'function') { window.logout(); return; }
      fetch('/api/logout', { method: 'POST' }).then(function () {
        location.href = '/';
      }, function () {
        location.href = '/';
      });
    });

    applyTheme(readMode());
  }

  function init() {
    document.body.classList.add('admin-body');
    injectCSS();
    buildSidebar();
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', init);
  } else {
    init();
  }
})();
