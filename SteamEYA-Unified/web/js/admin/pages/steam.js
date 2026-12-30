/* 管理后台 · Steam 账号管理 */
(function () {
  'use strict';
  var A = window.Admin, $ = A.$;
  function esc(s) { return A.esc(s); }

  var ACCOUNTS = [];
  var USERS = {};
  var importTimer = null;
  var MODAL_IDS = ['stEditModal', 'stAddModal', 'stImportModal'];
  var STATUS = {
    available: ['可用', 'badge green'],
    in_use: ['使用中', 'badge teal'],
    expired: ['已过期', 'badge red']
  };

  /* created_at 可能是 ISO 字符串或毫秒时间戳 */
  function fmtAny(v) {
    if (!v) return '—';
    var d = new Date(v);
    if (isNaN(d.getTime())) return esc(v);
    var p = function (n) { return String(n).padStart(2, '0'); };
    return d.getFullYear() + '-' + p(d.getMonth() + 1) + '-' + p(d.getDate()) + ' ' +
      p(d.getHours()) + ':' + p(d.getMinutes()) + ':' + p(d.getSeconds());
  }

  function kpi(icon, tone, label, valueId, sub) {
    return '<div class="kpi">' +
      '<div class="k-top"><span class="k-icon' + (tone ? ' ' + tone : '') + '">' + A.icon(icon) + '</span>' +
      '<span class="k-label">' + label + '</span></div>' +
      '<div class="k-value" id="' + valueId + '">—</div>' +
      '<div class="k-sub">' + sub + '</div>' +
      '</div>';
  }

  var PAGE_HTML =
    '<section class="kpi-grid fixed-4">' +
      kpi('steam', '', '账号总数', 'stTotal', 'Steam 账号池') +
      kpi('check', 'green', '可用账号', 'stAvail', '可被用户领取') +
      kpi('clock', 'amber', '使用中', 'stUse', '已被领取 / 分配') +
      kpi('users', 'teal', '注册用户', 'stUsers', '已注册平台用户') +
    '</section>' +

    '<section class="panel">' +
      '<div class="panel-h">' +
        '<h2>账号列表</h2>' +
        '<span class="sub" id="stCount"></span>' +
        '<div class="grow"></div>' +
        '<input class="adm-input sm auto" id="stFilter" placeholder="搜索账号 / SteamID / 分配用户…" style="width:230px">' +
      '</div>' +
      '<div class="panel-b flush">' +
        '<div class="adm-table-wrap">' +
          '<table class="adm-table">' +
            '<thead><tr><th>账号名</th><th>SteamID</th><th>状态</th><th>分配用户</th><th>昵称</th><th>EYA 令牌</th><th>更新时间</th><th>操作</th></tr></thead>' +
            '<tbody id="stTbody"><tr><td colspan="8" class="empty">加载中…</td></tr></tbody>' +
          '</table>' +
        '</div>' +
      '</div>' +
    '</section>' +

    '<section class="panel">' +
      '<div class="panel-h">' +
        '<h2>操作日志</h2>' +
        '<span class="sub">账号领取与后台变更记录</span>' +
        '<div class="grow"></div>' +
        '<button class="admin-btn sm" id="stLogRefresh" type="button">' + A.icon('refresh') + '刷新</button>' +
      '</div>' +
      '<div class="panel-b flush">' +
        '<div class="adm-table-wrap">' +
          '<table class="adm-table">' +
            '<thead><tr><th>时间</th><th>用户</th><th>操作</th><th>详情</th><th>IP</th></tr></thead>' +
            '<tbody id="stLogBody"><tr><td colspan="5" class="empty">加载中…</td></tr></tbody>' +
          '</table>' +
        '</div>' +
      '</div>' +
    '</section>' +

    /* 编辑账号 */
    '<div class="adm-modal" id="stEditModal">' +
      '<div class="adm-modal-card">' +
        '<div class="adm-modal-h"><span>编辑账号</span><span class="grow"></span><button class="adm-x" type="button" data-close="stEditModal" aria-label="关闭">×</button></div>' +
        '<div class="adm-modal-b">' +
          '<input type="hidden" id="stEId">' +
          '<div class="adm-field"><label>账号名</label><input class="adm-input" id="stEName" placeholder="Steam 账户名"></div>' +
          '<div class="adm-field"><label>EYA 令牌</label><textarea class="adm-textarea" id="stEToken" placeholder="eyAi… 开头的 JWT"></textarea></div>' +
          '<div class="adm-field"><label>SteamID64</label><input class="adm-input" id="stESid" placeholder="选填"></div>' +
          '<div class="adm-field"><label>分配用户（选择已有用户）</label><select class="adm-select" id="stEAssigned"><option value="">（不分配，任何用户可取）</option></select></div>' +
          '<div class="adm-field"><label>状态</label>' +
            '<select class="adm-select" id="stEStatus">' +
              '<option value="available">可用（available）</option>' +
              '<option value="in_use">使用中（in_use）</option>' +
              '<option value="expired">已过期（expired）</option>' +
            '</select>' +
            '<div class="adm-hint" style="margin-top:6px">取号规则：只有「可用」的账号会被用户取到；「使用中」不会再被其他用户领取（已分配给某用户时，仅该用户可取到自己那个）。</div>' +
          '</div>' +
          '<div class="adm-form-msg err" id="stEMsg"></div>' +
        '</div>' +
        '<div class="adm-modal-f">' +
          '<button class="admin-btn" type="button" data-close="stEditModal">取消</button>' +
          '<button class="admin-btn primary" type="button" id="stESave">保存</button>' +
        '</div>' +
      '</div>' +
    '</div>' +

    /* 添加账号 */
    '<div class="adm-modal" id="stAddModal">' +
      '<div class="adm-modal-card">' +
        '<div class="adm-modal-h"><span>添加账号</span><span class="grow"></span><button class="adm-x" type="button" data-close="stAddModal" aria-label="关闭">×</button></div>' +
        '<div class="adm-modal-b">' +
          '<div class="adm-field"><label>账号名</label><input class="adm-input" id="stAName" placeholder="Steam 账户名"></div>' +
          '<div class="adm-field"><label>EYA 令牌</label><textarea class="adm-textarea" id="stAToken" placeholder="eyAi… 开头的 JWT"></textarea></div>' +
          '<div class="adm-field"><label>SteamID64</label><input class="adm-input" id="stASid" placeholder="选填"></div>' +
          '<div class="adm-field"><label>分配用户（可留空）</label>' +
            '<select class="adm-select" id="stAAssigned"><option value="">（不分配，任何用户可取）</option></select>' +
            '<div class="adm-hint" style="margin-top:6px">指定用户后该账号按「使用中」入库，只有该用户能取到；留空则为「可用」，任何用户可领取。</div>' +
          '</div>' +
          '<div class="adm-form-msg err" id="stAMsg"></div>' +
        '</div>' +
        '<div class="adm-modal-f">' +
          '<button class="admin-btn" type="button" data-close="stAddModal">取消</button>' +
          '<button class="admin-btn primary" type="button" id="stASave">添加</button>' +
        '</div>' +
      '</div>' +
    '</div>' +

    /* 批量导入 */
    '<div class="adm-modal" id="stImportModal">' +
      '<div class="adm-modal-card lg">' +
        '<div class="adm-modal-h"><span>批量导入账号</span><span class="grow"></span><button class="adm-x" type="button" data-close="stImportModal" aria-label="关闭">×</button></div>' +
        '<div class="adm-modal-b">' +
          '<div class="adm-field">' +
            '<label>每行一个账号，格式：账号名,EYA令牌,SteamID,分配用户（后三项可留空）</label>' +
            '<textarea class="adm-textarea" id="stIText" placeholder="account1,eyAi...,76561198000000000,user1&#10;account2,eyAi..."></textarea>' +
          '</div>' +
          '<div class="adm-field">' +
            '<label>或粘贴 JSON 数组：[{"account_name":"a","eya_token":"…","steam_id":"…","assigned_user":"…"}]</label>' +
            '<textarea class="adm-textarea" id="stIJson" placeholder="留空则以上面每行一个的格式导入"></textarea>' +
          '</div>' +
          '<div class="adm-form-msg err" id="stIMsg"></div>' +
        '</div>' +
        '<div class="adm-modal-f">' +
          '<button class="admin-btn" type="button" data-close="stImportModal">取消</button>' +
          '<button class="admin-btn primary" type="button" id="stIImport">导入</button>' +
        '</div>' +
      '</div>' +
    '</div>';

  /* ---------------- 数据加载 ---------------- */
  async function loadStats() {
    if (!$('stTotal')) return;
    try {
      var r = await fetch('/api/steam/admin/stats');
      if (!r.ok) return;
      var d = await r.json();
      $('stTotal').textContent = A.fmtNum(d.total_accounts);
      $('stAvail').textContent = A.fmtNum(d.available_accounts);
      $('stUse').textContent = A.fmtNum(d.in_use_accounts);
      $('stUsers').textContent = A.fmtNum(d.total_users);
    } catch (e) {}
  }

  async function loadUsers() {
    try {
      var r = await fetch('/api/steam/admin/users');
      if (!r.ok) return;
      var list = await r.json();
      USERS = {};
      if (Array.isArray(list)) {
        list.forEach(function (u) { if (u && u.username != null) USERS[u.username] = u.id; });
      }
    } catch (e) {}
  }

  async function loadAccounts() {
    if (!$('stTbody')) return;
    try {
      var r = await fetch('/api/steam/admin/accounts');
      var d = await r.json();
      ACCOUNTS = Array.isArray(d) ? d : [];
    } catch (e) {
      ACCOUNTS = [];
    }
    renderTable();
  }

  async function loadLogs() {
    var body = $('stLogBody');
    if (!body) return;
    try {
      var r = await fetch('/api/steam/admin/logs');
      if (!r.ok) return;
      var list = await r.json();
      if (!Array.isArray(list)) list = [];
      if (!list.length) {
        body.innerHTML = '<tr><td colspan="5" class="empty">暂无日志</td></tr>';
        return;
      }
      body.innerHTML = list.map(function (l) {
        return '<tr>' +
          '<td><span class="adm-mono">' + fmtAny(l.created_at) + '</span></td>' +
          '<td>' + esc(l.username || '—') + '</td>' +
          '<td>' + esc(l.action || '') + '</td>' +
          '<td>' + esc(l.detail || '') + '</td>' +
          '<td><span class="adm-mono">' + esc(l.ip_address || '—') + '</span></td>' +
          '</tr>';
      }).join('');
    } catch (e) {}
  }

  function loadAll() {
    if (!$('stTbody')) return;
    loadUsers();
    loadStats();
    loadAccounts();
    loadLogs();
  }

  /* ---------------- 账号表格 ---------------- */
  function renderTable() {
    var tbody = $('stTbody');
    if (!tbody) return;
    var filterEl = $('stFilter');
    var kw = ((filterEl && filterEl.value) || '').trim().toLowerCase();
    var list = ACCOUNTS.filter(function (a) {
      if (!kw) return true;
      return String(a.account_name || '').toLowerCase().indexOf(kw) >= 0 ||
        String(a.steam_id || '').toLowerCase().indexOf(kw) >= 0 ||
        String(a.assigned_to || '').toLowerCase().indexOf(kw) >= 0;
    });
    var countEl = $('stCount');
    if (countEl) {
      countEl.textContent = list.length === ACCOUNTS.length
        ? '共 ' + ACCOUNTS.length + ' 个'
        : '筛选 ' + list.length + ' / ' + ACCOUNTS.length;
    }
    if (!list.length) {
      tbody.innerHTML = '<tr><td colspan="8" class="empty">还没有账号，点右上角「批量导入」</td></tr>';
      return;
    }
    tbody.innerHTML = list.map(function (a) {
      var st = STATUS[a.status] || ['未知', 'badge gray'];
      var token = a.eya_token || '';
      var shortTok = token.slice(0, 24) + (token.length > 24 ? '…' : '');
      return '<tr>' +
        '<td><b>' + esc(a.account_name) + '</b></td>' +
        '<td><span class="adm-mono">' + esc(a.steam_id || '—') + '</span></td>' +
        '<td><span class="' + st[1] + '">' + st[0] + '</span></td>' +
        '<td>' + esc(a.assigned_to || '—') + '</td>' +
        '<td><span class="adm-mono">' + esc(a.persona_name || '—') + '</span></td>' +
        '<td><span class="adm-mono" title="' + esc(token) + '" style="display:inline-block;max-width:120px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;vertical-align:middle">' + esc(shortTok) + '</span></td>' +
        '<td><span class="adm-mono">' + fmtAny(a.updated_at || a.created_at) + '</span></td>' +
        '<td><div class="adm-toolbar" style="gap:6px">' +
          '<button class="admin-btn sm" type="button" data-act="copy" data-id="' + esc(a.id) + '">复制令牌</button>' +
          '<button class="admin-btn sm" type="button" data-act="edit" data-id="' + esc(a.id) + '">编辑</button>' +
          '<button class="admin-btn sm danger" type="button" data-act="del" data-id="' + esc(a.id) + '">删除</button>' +
        '</div></td>' +
        '</tr>';
    }).join('');
  }

  function findAccount(id) {
    for (var i = 0; i < ACCOUNTS.length; i++) {
      if (String(ACCOUNTS[i].id) === String(id)) return ACCOUNTS[i];
    }
    return null;
  }

  /* 编辑 / 添加 共用的用户下拉：数据来自统一账号库的全部用户（按需拉取） */
  function fillUserSelect(selId, current) {
    var sel = $(selId);
    if (!sel) return;
    var names = Object.keys(USERS).sort(function (a, b) { return a.localeCompare(b, 'zh'); });
    var html = '<option value="">（不分配，任何用户可取）</option>';
    names.forEach(function (n) {
      html += '<option value="' + esc(n) + '">' + esc(n) + '</option>';
    });
    if (current && !USERS[current]) html += '<option value="' + esc(current) + '">' + esc(current) + '（用户已删除）</option>';
    sel.innerHTML = html;
    sel.value = current || '';
  }

  /* ---------------- 弹窗 ---------------- */
  function openModal(id) {
    var el = $(id);
    if (!el) return;
    if (el.parentNode !== document.body) document.body.appendChild(el);
    el.classList.add('on');
  }
  function closeModal(id) {
    var el = $(id);
    if (el) el.classList.remove('on');
  }
  function setMsg(el, text, ok) {
    if (!el) return;
    el.textContent = text;
    el.className = 'adm-form-msg ' + (ok ? 'ok' : 'err');
  }

  async function openEdit(id) {
    var a = findAccount(id);
    if (!a) return;
    if (!Object.keys(USERS).length) await loadUsers();
    fillUserSelect('stEAssigned', a.assigned_to || '');
    $('stEId').value = a.id;
    $('stEName').value = a.account_name || '';
    $('stEToken').value = a.eya_token || '';
    $('stESid').value = a.steam_id || '';
    $('stEStatus').value = a.status || 'available';
    setMsg($('stEMsg'), '');
    openModal('stEditModal');
  }

  async function openAdd() {
    if (!Object.keys(USERS).length) await loadUsers();
    fillUserSelect('stAAssigned', '');
    $('stAName').value = '';
    $('stAToken').value = '';
    $('stASid').value = '';
    setMsg($('stAMsg'), '');
    openModal('stAddModal');
  }

  async function doAdd() {
    var msg = $('stAMsg');
    var body = {
      account_name: $('stAName').value.trim(),
      eya_token: $('stAToken').value.trim(),
      steam_id: $('stASid').value.trim(),
      assigned_user: $('stAAssigned').value
    };
    try {
      var r = await fetch('/api/steam/admin/accounts', {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body)
      });
      var d = {};
      try { d = await r.json(); } catch (e) {}
      if (!r.ok) { setMsg(msg, d.detail || '添加失败'); return; }
      A.toast('已添加账号', 'ok');
      closeModal('stAddModal');
      loadAll();
    } catch (e) {
      setMsg(msg, '网络错误，请稍后重试');
    }
  }

  async function saveEdit() {
    var msg = $('stEMsg');
    var body = {
      account_name: $('stEName').value.trim(),
      eya_token: $('stEToken').value.trim(),
      steam_id: $('stESid').value.trim(),
      assigned_to: $('stEAssigned').value.trim(),
      status: $('stEStatus').value
    };
    try {
      var r = await fetch('/api/steam/admin/accounts/' + $('stEId').value, {
        method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body)
      });
      var d = {};
      try { d = await r.json(); } catch (e) {}
      if (!r.ok) { setMsg(msg, d.detail || '保存失败'); return; }
      A.toast('已保存', 'ok');
      closeModal('stEditModal');
      loadAll();
    } catch (e) {
      setMsg(msg, '网络错误，请稍后重试');
    }
  }

  async function delAccount(id) {
    var a = findAccount(id);
    var name = a ? (a.account_name || '') : '';
    var yes = await A.confirm('确定删除账号 ' + name + ' ？', { title: '删除账号', okText: '删除', danger: true });
    if (!yes) return;
    try {
      var r = await fetch('/api/steam/admin/accounts/' + id, { method: 'DELETE' });
      if (!r.ok) { A.toast('删除失败', 'err'); return; }
      A.toast('已删除', 'ok');
      loadAll();
    } catch (e) {
      A.toast('删除失败', 'err');
    }
  }

  function copyToken(id) {
    var a = findAccount(id);
    if (!a) return;
    var done = function () { A.toast('已复制令牌', 'ok'); };
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) navigator.clipboard.writeText(a.eya_token || '').then(done, done);
      else done();
    } catch (e) { done(); }
  }

  /* ---------------- 批量导入 ---------------- */
  function openImport() {
    $('stIText').value = '';
    $('stIJson').value = '';
    setMsg($('stIMsg'), '');
    openModal('stImportModal');
  }

  async function doImport() {
    var msg = $('stIMsg');
    var accounts = [];
    var json = $('stIJson').value.trim();
    if (json) {
      try { accounts = JSON.parse(json); }
      catch (e) { setMsg(msg, 'JSON 解析失败：' + e.message); return; }
    } else {
      var lines = $('stIText').value.split('\n');
      for (var i = 0; i < lines.length; i++) {
        var t = lines[i].trim();
        if (!t) continue;
        var p = t.split(',');
        accounts.push({
          account_name: (p[0] || '').trim(),
          eya_token: (p[1] || '').trim(),
          steam_id: (p[2] || '').trim(),
          assigned_user: (p[3] || '').trim()
        });
      }
    }
    if (!accounts || !accounts.length) { setMsg(msg, '没有可导入的数据'); return; }
    try {
      var r = await fetch('/api/steam/admin/accounts/import', {
        method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ accounts: accounts })
      });
      var d = {};
      try { d = await r.json(); } catch (e) {}
      if (!r.ok) { setMsg(msg, d.detail || '导入失败'); return; }
      setMsg(msg, d.message || ('已导入 ' + d.imported + ' 条'), true);
      A.toast('导入完成', 'ok');
      importTimer = setTimeout(function () {
        importTimer = null;
        closeModal('stImportModal');
        loadAll();
      }, 500);
    } catch (e) {
      setMsg(msg, '网络错误，请稍后重试');
    }
  }

  /* ---------------- 注册页面 ---------------- */
  A.page('steam', {
    eyebrow: 'Operations',
    title: 'Steam 账号管理',
    sub: 'Steam 账号池、分配用户与操作日志',
    render: function (root) {
      root.innerHTML = PAGE_HTML;
      A.setHeader({
        actions: '<button class="admin-btn" id="stTopRefresh" type="button">' + A.icon('refresh') + '刷新</button>' +
          '<button class="admin-btn" id="stTopImport" type="button">' + A.icon('download') + '批量导入</button>' +
          '<button class="admin-btn primary" id="stTopAdd" type="button">' + A.icon('plus') + '添加账号</button>'
      });

      $('stTopRefresh').addEventListener('click', loadAll);
      $('stTopImport').addEventListener('click', openImport);
      $('stTopAdd').addEventListener('click', openAdd);
      $('stLogRefresh').addEventListener('click', loadLogs);
      $('stFilter').addEventListener('input', renderTable);
      $('stESave').addEventListener('click', saveEdit);
      $('stASave').addEventListener('click', doAdd);
      $('stIImport').addEventListener('click', doImport);

      $('stTbody').addEventListener('click', function (e) {
        var btn = e.target.closest('button[data-act]');
        if (!btn) return;
        var id = btn.getAttribute('data-id');
        var act = btn.getAttribute('data-act');
        if (act === 'copy') copyToken(id);
        else if (act === 'edit') openEdit(id);
        else if (act === 'del') delAccount(id);
      });

      MODAL_IDS.forEach(function (id) {
        var el = $(id);
        if (!el) return;
        el.addEventListener('click', function (e) {
          if (e.target === el) { el.classList.remove('on'); return; }
          var c = e.target.closest('[data-close]');
          if (c) closeModal(c.getAttribute('data-close'));
        });
      });

      function onKey(e) {
        if (e.key !== 'Escape') return;
        MODAL_IDS.forEach(function (id) {
          var el = $(id);
          if (el && el.classList.contains('on')) el.classList.remove('on');
        });
      }
      document.addEventListener('keydown', onKey);
      A.onCleanup(function () {
        document.removeEventListener('keydown', onKey);
        if (importTimer) { clearTimeout(importTimer); importTimer = null; }
        MODAL_IDS.forEach(function (id) {
          var el = $(id);
          if (el && el.parentNode === document.body) document.body.removeChild(el);
        });
      });

      (async function () {
        await loadUsers();
        loadAll();
      })();
    }
  });
})();
