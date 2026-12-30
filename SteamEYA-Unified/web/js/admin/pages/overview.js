/* 管理后台 · 运行总览 */
(function () {
  'use strict';
  var A = window.Admin, $ = A.$;
  var nf = new Intl.NumberFormat('zh-CN');
  function num(v) { return nf.format(Number(v || 0)); }
  function esc(s) { return A.esc(s); }
  function rel(ts) {
    if (!ts) return '—';
    var s = Math.floor((Date.now() - Number(ts)) / 1000);
    if (s < 60) return '刚刚';
    if (s < 3600) return Math.floor(s / 60) + ' 分钟前';
    if (s < 86400) return Math.floor(s / 3600) + ' 小时前';
    return Math.floor(s / 86400) + ' 天前';
  }
  function clock(ts) {
    if (!ts) return '—';
    var d = new Date(Number(ts)), p = function (n) { return String(n).padStart(2, '0'); };
    return p(d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' + p(d.getHours()) + ':' + p(d.getMinutes());
  }
  function avatar(u) {
    if (u && u.avatar) return '<span class="avatar"><img src="' + esc(u.avatar) + '" alt=""></span>';
    var name = (u && (u.nickname || u.username)) || '?';
    return '<span class="avatar">' + esc(String(name).slice(0, 1)) + '</span>';
  }

  function renderTrend(t) {
    var labels = t.labels || [], msgs = t.messages || [], logins = t.cloudLogins || [], users = t.newUsers || [];
    var svg = $('trendChart'), W = 760, H = 260, L = 38, R = 14, T = 18, B = 30;
    var max = 1;
    [msgs, logins, users].forEach(function (arr) { arr.forEach(function (v) { if (v > max) max = v; }); });
    var n = labels.length;
    var x = function (i) { return n <= 1 ? L : L + i * (W - L - R) / (n - 1); };
    var y = function (v) { return H - B - (v / max) * (H - T - B); };

    function smooth(vals) {
      if (!vals.length) return '';
      var d = 'M' + x(0) + ',' + y(vals[0]);
      for (var i = 1; i < vals.length; i++) {
        var x0 = x(i - 1), y0 = y(vals[i - 1]), x1 = x(i), y1 = y(vals[i]);
        var cx = (x0 + x1) / 2;
        d += ' C' + cx + ',' + y0 + ' ' + cx + ',' + y1 + ' ' + x1 + ',' + y1;
      }
      return d;
    }

    var html = '<defs><linearGradient id="gradMsg" x1="0" y1="0" x2="0" y2="1">' +
      '<stop offset="0%" stop-color="#4f46e5" stop-opacity=".22"/>' +
      '<stop offset="100%" stop-color="#4f46e5" stop-opacity="0"/></linearGradient></defs>';

    for (var g = 0; g <= 4; g++) {
      var gy = T + g * (H - T - B) / 4;
      var val = Math.round(max * (1 - g / 4));
      html += '<line x1="' + L + '" y1="' + gy + '" x2="' + (W - R) + '" y2="' + gy + '" stroke="currentColor" stroke-opacity=".08"/>';
      html += '<text x="' + (L - 8) + '" y="' + (gy + 3.5) + '" text-anchor="end" font-size="10" fill="currentColor" fill-opacity=".45">' + val + '</text>';
    }

    var area = smooth(msgs) + ' L' + x(n - 1) + ',' + (H - B) + ' L' + x(0) + ',' + (H - B) + ' Z';
    if (n > 1) html += '<path d="' + area + '" fill="url(#gradMsg)"/>';
    html += '<path d="' + smooth(msgs) + '" fill="none" stroke="#4f46e5" stroke-width="2.4" stroke-linecap="round"/>';
    html += '<path d="' + smooth(logins) + '" fill="none" stroke="#0ea5a4" stroke-width="2" stroke-linecap="round" stroke-opacity=".9"/>';
    html += '<path d="' + smooth(users) + '" fill="none" stroke="#f59e0b" stroke-width="2" stroke-linecap="round" stroke-opacity=".9"/>';

    labels.forEach(function (lab, i) {
      html += '<text x="' + x(i) + '" y="' + (H - 8) + '" text-anchor="middle" font-size="10" fill="currentColor" fill-opacity=".5">' + esc(lab) + '</text>';
      html += '<circle cx="' + x(i) + '" cy="' + y(msgs[i] || 0) + '" r="3" fill="#fff" stroke="#4f46e5" stroke-width="2"/>';
      html += '<rect class="trend-hit" data-i="' + i + '" x="' + (x(i) - 18) + '" y="' + T + '" width="36" height="' + (H - T - B) + '" fill="transparent" style="cursor:pointer"/>';
    });

    svg.innerHTML = html;

    var tip = $('trendTip');
    Array.prototype.forEach.call(svg.querySelectorAll('.trend-hit'), function (hit) {
      hit.addEventListener('mouseenter', function () {
        var i = Number(hit.getAttribute('data-i'));
        var rect = svg.getBoundingClientRect();
        var px = x(i) / W * rect.width;
        tip.innerHTML = '<b>' + esc(labels[i]) + '</b><br>消息 ' + num(msgs[i]) + ' · 上号 ' + num(logins[i]) + ' · 新增 ' + num(users[i]);
        tip.style.opacity = '1';
        tip.style.left = Math.min(Math.max(px - 60, 4), rect.width - 150) + 'px';
        tip.style.top = '8px';
      });
      hit.addEventListener('mouseleave', function () { tip.style.opacity = '0'; });
    });
  }

  function renderFeatures(today) {
    var rows = [
      { name: '消息', value: today.messages },
      { name: '云游戏上号', value: today.cloudLogins },
      { name: '云存档上传', value: today.saveUploads },
      { name: '红包', value: today.redPackets },
      { name: '积分发放', value: today.pointsIssued }
    ];
    var max = 1;
    rows.forEach(function (r) { if (Number(r.value) > max) max = Number(r.value); });
    var colors = ['linear-gradient(90deg,#4f46e5,#7c6cf6)', 'linear-gradient(90deg,#0ea5a4,#2dd4bf)', 'linear-gradient(90deg,#f59e0b,#fbbf24)', 'linear-gradient(90deg,#ef4444,#f87171)', 'linear-gradient(90deg,#12b76a,#34d399)'];
    $('featureBars').innerHTML = rows.map(function (r, i) {
      var pct = Math.max(2, Math.round(Number(r.value) / max * 100));
      return '<div class="fb-row"><span class="name">' + r.name + '</span>' +
        '<span class="fb-track"><span class="fb-fill" style="width:' + pct + '%;background:' + colors[i] + '"></span></span>' +
        '<span class="num">' + num(r.value) + '</span></div>';
    }).join('');
  }

  function renderDonut(types) {
    var svg = $('typeDonut'), legend = $('typeLegend');
    var total = types.reduce(function (n, t) { return n + Number(t.value || 0); }, 0);
    var colors = ['#4f46e5', '#0ea5a4', '#f59e0b', '#ef4444', '#12b76a', '#8b5cf6'];
    if (!total) {
      svg.innerHTML = '<circle cx="100" cy="100" r="70" fill="none" stroke="currentColor" stroke-opacity=".1" stroke-width="24"/>' +
        '<text x="100" y="106" text-anchor="middle" font-size="13" fill="currentColor" fill-opacity=".55">今日暂无消息</text>';
      legend.innerHTML = '<div class="empty-state" style="padding:10px 0">暂无数据</div>';
      return;
    }
    var C = 2 * Math.PI * 70, off = 0, html = '';
    types.forEach(function (t, i) {
      var frac = Number(t.value || 0) / total;
      var len = frac * C;
      html += '<circle cx="100" cy="100" r="70" fill="none" stroke="' + colors[i % colors.length] + '" stroke-width="24" ' +
        'stroke-dasharray="' + len + ' ' + (C - len) + '" stroke-dashoffset="' + (-off) + '" transform="rotate(-90 100 100)"/>';
      off += len;
    });
    html += '<text x="100" y="96" text-anchor="middle" font-size="24" font-weight="800" fill="currentColor">' + num(total) + '</text>' +
      '<text x="100" y="116" text-anchor="middle" font-size="11" fill="currentColor" fill-opacity=".55">今日消息</text>';
    svg.innerHTML = html;
    legend.innerHTML = types.map(function (t, i) {
      var pct = Math.round(Number(t.value || 0) / total * 100);
      return '<div style="display:flex;align-items:center;gap:8px;padding:6px 0;font-size:12px">' +
        '<i style="width:9px;height:9px;border-radius:3px;background:' + colors[i % colors.length] + '"></i>' +
        '<span style="flex:1;color:var(--adm-muted)">' + esc(t.name) + '</span>' +
        '<b style="font-variant-numeric:tabular-nums">' + num(t.value) + '</b>' +
        '<span style="color:var(--adm-hint);width:34px;text-align:right">' + pct + '%</span></div>';
    }).join('');
  }

  function renderOnline(users) {
    var box = $('onlineList');
    users = users || [];
    $('onlineBadge').textContent = users.length + ' 人';
    if (!users.length) { box.innerHTML = '<div class="empty-state">当前没有在线用户</div>'; return; }
    box.innerHTML = users.slice(0, 6).map(function (u) {
      var dev = (u.devices || []).length;
      return '<div class="list-row">' + avatar(u) + '<div class="list-main"><b>' + esc(u.displayName || u.nickname || u.username) + '</b>' +
        '<span>' + (u.activity ? esc(u.activity) : '在线 · ' + dev + ' 台设备') + '</span></div>' +
        '<span class="badge green">在线</span></div>';
    }).join('');
  }

  function typeName(t) {
    return ({ text: '文字', image: '图片', file: '文件', video: '视频', sticker: '表情' })[t] || (t || '消息');
  }

  function renderMessages(list) {
    var box = $('recentMessages');
    if (!list.length) { box.innerHTML = '<div class="empty-state">今天还没有消息</div>'; return; }
    box.innerHTML = list.map(function (m) {
      var name = m.nickname || m.username || '未知用户';
      var body = m.type === 'text' ? m.content : '[' + typeName(m.type) + '] ' + (m.content || '');
      return '<div class="list-row">' + avatar(m) + '<div class="list-main"><b>' + esc(name) +
        ' <span class="badge gray" style="margin-left:4px">' + typeName(m.type) + '</span></b><span>' + esc(body || '—') + '</span></div>' +
        '<span class="list-side">' + rel(m.createdAt) + '</span></div>';
    }).join('');
  }

  function renderLogins(list) {
    var box = $('recentLogins');
    if (!list.length) { box.innerHTML = '<div class="empty-state">暂无上号记录</div>'; return; }
    var icons = { genshin: '原神', starrail: '星穹铁道', yihuan: '异环', bilibili: '哔哩哔哩' };
    box.innerHTML = list.map(function (l) {
      var name = l.nickname || l.username || '未知用户';
      return '<div class="list-row"><span class="avatar" style="background:linear-gradient(135deg,#0ea5a4,#2dd4bf)">' + esc(String(name).slice(0, 1)) + '</span>' +
        '<div class="list-main"><b>' + esc(name) + '</b><span>' + esc(icons[l.game] || l.game || '云游戏') + (l.ip ? ' · ' + esc(l.ip) : '') + '</span></div>' +
        '<span class="list-side">' + clock(l.at) + '</span></div>';
    }).join('');
  }

  function renderTop(users) {
    var box = $('topUsers');
    if (!users.length) { box.innerHTML = '<div class="empty-state">今天还没有人发言</div>'; return; }
    box.innerHTML = users.map(function (u, i) {
      var medal = ['#f59e0b', '#94a3b8', '#b45309'][i] || 'var(--adm-hint)';
      return '<div class="list-row"><span style="width:18px;text-align:center;font-size:11px;font-weight:800;color:' + medal + '">' + (i + 1) + '</span>' +
        avatar(u) + '<div class="list-main"><b>' + esc(u.nickname || u.username) + '</b><span>@' + esc(u.username) + '</span></div>' +
        '<span class="badge">' + num(u.messages) + ' 条</span></div>';
    }).join('');
  }

  function fmtUptime(sec) {
    sec = Number(sec || 0);
    var d = Math.floor(sec / 86400), h = Math.floor(sec % 86400 / 3600), m = Math.floor(sec % 3600 / 60);
    return '服务已运行 ' + (d ? d + ' 天 ' : '') + h + ' 小时 ' + m + ' 分';
  }

  function setToday() {
    var d = new Date();
    var week = ['日', '一', '二', '三', '四', '五', '六'][d.getDay()];
    A.setHeader({ sub: d.getFullYear() + ' 年 ' + (d.getMonth() + 1) + ' 月 ' + d.getDate() + ' 日 · 星期' + week + ' · 实时运行状态' });
  }

  var PAGE_HTML = `<section class="kpi-grid fixed-6">
    <div class="kpi">
      <div class="k-top"><span class="k-icon"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15a2 2 0 0 1-2 2H8l-5 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v10Z"/></svg></span><span class="k-label">今日消息量</span></div>
      <div class="k-value" id="kMessages">—</div>
      <div class="k-sub" id="kMessagesSub">群聊 — · 私聊 —</div>
    </div>
    <div class="kpi">
      <div class="k-top"><span class="k-icon teal"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M6 12h4M8 10v4"/><circle cx="16" cy="11" r="1"/><circle cx="18.5" cy="13.5" r="1"/><path d="M17.32 5H6.68a4 4 0 0 0-3.95 3.36L1.6 17.1a2.4 2.4 0 0 0 4.1 2.06L8 17h8l2.3 2.16a2.4 2.4 0 0 0 4.1-2.06L21.27 8.36A4 4 0 0 0 17.32 5Z"/></svg></span><span class="k-label">今日云游戏上号</span></div>
      <div class="k-value" id="kLogins">—</div>
      <div class="k-sub" id="kLoginsSub">累计上号 — 次</div>
    </div>
    <div class="kpi">
      <div class="k-top"><span class="k-icon green"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/></svg></span><span class="k-label">今日新增用户</span></div>
      <div class="k-value" id="kNewUsers">—</div>
      <div class="k-sub" id="kNewUsersSub">注册用户 — 人</div>
    </div>
    <div class="kpi">
      <div class="k-top"><span class="k-icon amber"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M12 2v20M17 5H9.5a3.5 3.5 0 0 0 0 7h5a3.5 3.5 0 0 1 0 7H6"/></svg></span><span class="k-label">今日活跃用户</span></div>
      <div class="k-value" id="kActive">—</div>
      <div class="k-sub" id="kActiveSub">有发言或在线</div>
    </div>
    <div class="kpi">
      <div class="k-top"><span class="k-icon"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M19 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11l5 5v11a2 2 0 0 1-2 2Z"/><path d="M17 21v-8H7v8M7 3v5h8"/></svg></span><span class="k-label">今日云存档上传</span></div>
      <div class="k-value" id="kSaves">—</div>
      <div class="k-sub" id="kSavesSub">累计存档 — 份</div>
    </div>
    <div class="kpi">
      <div class="k-top"><span class="k-icon teal"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M2 12h3M19 12h3M12 2v3M12 19v3"/></svg></span><span class="k-label">当前在线</span></div>
      <div class="k-value" id="kOnline">—</div>
      <div class="k-sub" id="kOnlineSub">在线设备 — 台</div>
    </div>
  </section>

  <section class="dash-grid two">
    <div class="panel">
      <div class="panel-h">
        <h2>消息趋势</h2><span class="sub">最近 7 天</span>
        <div class="grow"></div>
        <div class="legend">
          <span><i style="background:#4f46e5"></i>消息</span>
          <span><i style="background:#0ea5a4"></i>上号</span>
          <span><i style="background:#f59e0b"></i>新增用户</span>
        </div>
      </div>
      <div class="panel-b">
        <div class="chart-wrap" id="trendWrap">
          <div class="chart-tip" id="trendTip"></div>
          <svg id="trendChart" viewBox="0 0 760 260" role="img" aria-label="消息趋势折线图"></svg>
        </div>
      </div>
    </div>
    <div class="panel">
      <div class="panel-h"><h2>今日功能分布</h2><span class="sub">按使用次数</span></div>
      <div class="panel-b" id="featureBars"><div class="empty-state">加载中…</div></div>
    </div>
  </section>

  <section class="dash-grid two-eq">
    <div class="panel">
      <div class="panel-h"><h2>消息类型</h2><span class="sub">今日</span></div>
      <div class="panel-b" style="display:flex;align-items:center;gap:22px;flex-wrap:wrap">
        <svg id="typeDonut" viewBox="0 0 200 200" style="width:168px;height:168px;flex-shrink:0"></svg>
        <div id="typeLegend" style="flex:1;min-width:160px"></div>
      </div>
    </div>
    <div class="panel">
      <div class="panel-h"><h2>在线用户</h2><div class="grow"></div><span class="badge green" id="onlineBadge">0 人</span></div>
      <div class="panel-b tight" id="onlineList"><div class="empty-state">加载中…</div></div>
    </div>
  </section>

  <section class="dash-grid two-eq">
    <div class="panel">
      <div class="panel-h"><h2>最近消息</h2><div class="grow"></div><a class="admin-btn" href="/">进入聊天室</a></div>
      <div class="panel-b tight" id="recentMessages"><div class="empty-state">加载中…</div></div>
    </div>
    <div class="panel">
      <div class="panel-h"><h2>最近云游戏上号</h2><div class="grow"></div><a class="admin-btn" href="#/cloud">账号管理</a></div>
      <div class="panel-b tight" id="recentLogins"><div class="empty-state">加载中…</div></div>
    </div>
  </section>

  <section class="dash-grid two-eq">
    <div class="panel">
      <div class="panel-h"><h2>今日发言榜</h2><span class="sub">按消息数</span></div>
      <div class="panel-b tight" id="topUsers"><div class="empty-state">加载中…</div></div>
    </div>
    <div class="panel">
      <div class="panel-h"><h2>快捷操作</h2><div class="grow"></div><span class="sub" id="uptimeText"></span></div>
      <div class="quick-grid">
        <a class="quick-link" href="#/users"><span class="qi"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/></svg></span><span><b>用户管理</b><span>封禁 / 邀请码 / 推送</span></span></a>
        <a class="quick-link" href="#/cloud"><span class="qi"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M6 12h4M8 10v4"/><circle cx="16" cy="11" r="1"/><circle cx="18.5" cy="13.5" r="1"/><path d="M17.32 5H6.68a4 4 0 0 0-3.95 3.36L1.6 17.1a2.4 2.4 0 0 0 4.1 2.06L8 17h8l2.3 2.16a2.4 2.4 0 0 0 4.1-2.06L21.27 8.36A4 4 0 0 0 17.32 5Z"/></svg></span><span><b>云游戏账号</b><span>检测 / 有效期提醒</span></span></a>
        <a class="quick-link" href="#/saves"><span class="qi"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M19 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h11l5 5v11a2 2 0 0 1-2 2Z"/><path d="M17 21v-8H7v8M7 3v5h8"/></svg></span><span><b>云存档</b><span>查看与清理</span></span></a>
        <a class="quick-link" href="#/update"><span class="qi"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><path d="m7 10 5 5 5-5"/><path d="M12 15V3"/></svg></span><span><b>客户端更新</b><span>发布新版本</span></span></a>
      </div>
    </div>
  </section>`;

  A.page('overview', {
    eyebrow: 'Overview',
    title: '运行总览',
    sub: '正在加载今日数据…',
    render: function (root, signal) {
      root.innerHTML = PAGE_HTML;
      A.setHeader({
        actions: '<span class="admin-live"><i></i>每 30 秒自动刷新</span>' +
          '<button class="admin-btn" id="refreshBtn" type="button">' + A.icon('refresh') + '刷新</button>'
      });
      setToday();

      var loading = false;
      async function load() {
        if (loading) return;
        loading = true;
        try {
          var d = await A.api('/api/admin/dashboard', { cache: 'no-store', signal: signal });
          if (signal.aborted) return;

          var t = d.today || {}, total = d.total || {};
          $('kMessages').textContent = num(t.messages);
          $('kMessagesSub').textContent = '群聊 ' + num(t.groupMessages) + ' · 私聊 ' + num(t.privateMessages);
          $('kLogins').textContent = num(t.cloudLogins);
          $('kLoginsSub').textContent = '累计账号 ' + num(total.cloudCookies) + ' 个';
          $('kNewUsers').textContent = num(t.newUsers);
          $('kNewUsersSub').textContent = '注册用户 ' + num(total.users) + ' 人';
          $('kActive').textContent = num(t.activeUsers);
          $('kActiveSub').textContent = '在线 ' + num(total.onlineUsers) + ' 人 · 设备 ' + num(total.onlineDevices) + ' 台';
          $('kSaves').textContent = num(t.saveUploads);
          $('kSavesSub').textContent = '累计存档 ' + num(total.saves) + ' 份';
          $('kOnline').textContent = num(total.onlineUsers);
          $('kOnlineSub').textContent = '在线设备 ' + num(total.onlineDevices) + ' 台';

          renderTrend(d.trend || {});
          renderFeatures(t);
          renderDonut(d.messageTypes || []);
          renderOnline(d.onlineUsers || []);
          renderMessages(d.recentMessages || []);
          renderLogins(d.recentLogins || []);
          renderTop(d.topUsers || []);
          $('uptimeText').textContent = fmtUptime(d.uptimeSec);
        } catch (e) {
          if (signal.aborted) return;
          A.setHeader({ sub: '加载失败：' + (e && e.message || e) });
        } finally {
          loading = false;
        }
      }

      $('refreshBtn').addEventListener('click', load);
      load();
      var timer = setInterval(function () { if (!document.hidden) load(); }, 30000);
      A.onCleanup(function () { clearInterval(timer); });
    }
  });
})();
