/* 管理后台 · 云游戏账号管理 */
(function () {
  'use strict';
  var A = window.Admin, $ = A.$;
  function esc(s) { return A.esc(s); }

  var GAME = { genshin: '原神', starrail: '星穹铁道', yihuan: '异环', bilibili: '哔哩哔哩' };
  var ACCOUNTS = [], USERS = [];
  var CHECKING = {};
  var CHECKING_ALL = false;

  function secToTime(ts) {
    if (!ts) return '—';
    return A.fmtTime(Number(ts) * 1000);
  }

  /* 把 valid 归一为 1 / 0 / null（未检测），避免 Number(null) 被当成 0 */
  function validNum(v) {
    if (v === null || v === undefined || v === '') return null;
    var n = Number(v);
    if (n === 1) return 1;
    if (n === 0) return 0;
    return null;
  }

  function validChip(v) {
    var n = validNum(v);
    if (n === 1) return '<span class="badge green">有效</span>';
    if (n === 0) return '<span class="badge red">失效</span>';
    return '<span class="badge gray">未检测</span>';
  }

  function findAccount(id) {
    for (var i = 0; i < ACCOUNTS.length; i++) {
      if (Number(ACCOUNTS[i].id) === Number(id)) return ACCOUNTS[i];
    }
    return null;
  }

  /* ---------- 数据加载 ---------- */
  async function loadStats() {
    try {
      var d = await A.api('/api/cloud/admin/stats');
      if (!$('sTotal')) return;
      $('sTotal').textContent = A.fmtNum(d.total);
      $('sValid').textContent = A.fmtNum(d.valid);
      $('sUsers').textContent = A.fmtNum(d.users);
      $('sLogs').textContent = A.fmtNum(d.logs);
    } catch (e) {}
  }

  async function loadAccounts() {
    try {
      var d = await A.api('/api/cloud/admin/accounts');
      ACCOUNTS = (d && d.accounts) || [];
      renderTable();
    } catch (e) {
      if ($('tbody')) A.toast((e && e.message) || '账号列表加载失败', 'err');
    }
  }

  async function loadLogs() {
    var tbody = $('logBody');
    if (!tbody) return;
    try {
      var d = await A.api('/api/cloud/admin/logs');
      var list = (d && d.logs) || [];
      var cnt = $('logCount');
      if (cnt) cnt.textContent = list.length + ' 条';
      if (!list.length) {
        tbody.innerHTML = '<tr><td colspan="4" class="empty">暂无日志</td></tr>';
        return;
      }
      tbody.innerHTML = list.map(function (l) {
        return '<tr>' +
          '<td><span class="adm-mono">' + secToTime(l.login_at) + '</span></td>' +
          '<td>' + esc(l.user_name || l.username || '—') + '</td>' +
          '<td>' + esc(GAME[l.game] || l.game || '—') + '</td>' +
          '<td><span class="adm-mono">' + esc(l.client_ip || '—') + '</span></td>' +
        '</tr>';
      }).join('');
    } catch (e) {
      tbody.innerHTML = '<tr><td colspan="4" class="empty">暂无日志</td></tr>';
    }
  }

  async function loadGames() {
    var tbody = $('gameBody');
    if (!tbody) return;
    try {
      var d = await A.api('/api/cloud/admin/games');
      var list = (d && d.games) || [];
      var cnt = $('gameCount');
      if (cnt) cnt.textContent = list.length + ' 个';
      if (!list.length) {
        tbody.innerHTML = '<tr><td colspan="7" class="empty">暂无游戏</td></tr>';
        return;
      }
      tbody.innerHTML = list.map(function (g) {
        var name = g.name || '';
        var key = g.game_key || '';
        var cookieCount = Number(g.cookie_count || 0);
        return '<tr>' +
          '<td><b>' + esc(name || '—') + '</b></td>' +
          '<td><span class="adm-mono">' + esc(key) + '</span></td>' +
          '<td>' + (g.builtin ? '<span class="badge">内置</span>' : '<span class="badge gray">自定义</span>') + '</td>' +
          '<td><span class="adm-mono">' + esc(g.creator || '—') + '</span></td>' +
          '<td>' + (g.visible ? '<span class="badge teal">公开</span>' : '<span class="badge gray">仅创建者</span>') + '</td>' +
          '<td class="num">' + esc(cookieCount) + ' 条</td>' +
          '<td>' + (g.builtin
            ? '<span class="adm-hint">内置不可删</span>'
            : '<button class="admin-btn sm danger" type="button" data-act="del-game" data-key="' + esc(key) + '" data-name="' + esc(name) + '" data-count="' + cookieCount + '">删除</button>') + '</td>' +
        '</tr>';
      }).join('');
    } catch (e) {
      tbody.innerHTML = '<tr><td colspan="7" class="empty">暂无游戏</td></tr>';
    }
  }

  async function loadSchedule() {
    try {
      var d = await A.api('/api/cloud/admin/settings');
      var en = $('dcEnabled'), at = $('dcAt'), last = $('dcLast');
      if (!en || !at || !last) return;
      en.checked = !!d.daily_check_enabled;
      at.value = d.daily_check_at || '04:30';
      last.textContent = d.last_run ? '上次：' + d.last_run : '尚未执行';
    } catch (e) {}
  }

  async function loadUsers() {
    try {
      var d = await A.api('/api/cloud/admin/users');
      USERS = (d && d.users) || [];
    } catch (e) {}
  }

  function loadAll() {
    loadUsers();
    loadStats();
    loadAccounts();
    loadLogs();
    loadGames();
    loadSchedule();
  }

  /* ---------- 账号列表 ---------- */
  function filteredAccounts() {
    var kw = ($('filter').value || '').trim().toLowerCase();
    var game = $('gameFilter').value;
    var vf = $('validFilter').value;
    return ACCOUNTS.filter(function (a) {
      if (game && a.game !== game) return false;
      if (vf) {
        var vn = validNum(a.valid);
        if (vf === 'unknown') {
          if (vn !== null) return false;
        } else if (vn !== Number(vf)) {
          return false;
        }
      }
      if (kw) {
        var hay = [a.username || '', a.user_name || '', a.nickname || '', a.game_uid || ''].join('\n').toLowerCase();
        if (hay.indexOf(kw) < 0) return false;
      }
      return true;
    });
  }

  function renderTable() {
    var tbody = $('tbody');
    if (!tbody) return;
    var list = filteredAccounts();
    var sub = $('accCount');
    if (sub) {
      sub.textContent = list.length === ACCOUNTS.length
        ? ('共 ' + ACCOUNTS.length + ' 条')
        : ('筛选出 ' + list.length + ' / ' + ACCOUNTS.length + ' 条');
    }
    if (!list.length) {
      tbody.innerHTML = '<tr><td colspan="9" class="empty">暂无云端 Cookie 记录</td></tr>';
      return;
    }
    tbody.innerHTML = list.map(function (a) {
      var busy = !!CHECKING[a.id];
      var freeText = (a.game === 'bilibili' || a.free_duration == null)
        ? '—'
        : esc(a.free_duration) + ' 分钟';
      return '<tr>' +
        '<td>' +
          '<div>' + esc(a.user_name || a.username || '—') + '</div>' +
          '<div class="adm-mono">@' + esc(a.username || '') + '</div>' +
        '</td>' +
        '<td><span class="badge gray">' + esc(a.game_name || GAME[a.game] || a.game) + '</span></td>' +
        '<td><span class="adm-mono">' + esc(a.nickname || '—') + '</span></td>' +
        '<td><span class="adm-mono">' + esc(a.game_uid || '—') + '</span></td>' +
        '<td>' + validChip(a.valid) + '</td>' +
        '<td class="num">' + freeText + '</td>' +
        '<td><span class="adm-mono">' + secToTime(a.updated_at) + '</span></td>' +
        '<td><span class="adm-mono">' + secToTime(a.checked_at) + '</span></td>' +
        '<td>' +
          '<div class="adm-toolbar" style="gap:6px;flex-wrap:nowrap">' +
            '<button class="admin-btn sm" type="button" data-act="edit" data-id="' + esc(a.id) + '">编辑</button>' +
            '<button class="admin-btn sm" type="button" data-act="check" data-id="' + esc(a.id) + '" data-check-id="' + esc(a.id) + '"' + (busy ? ' disabled' : '') + '>' + (busy ? '检测中…' : '检测有效性') + '</button>' +
            '<button class="admin-btn sm danger" type="button" data-act="del" data-id="' + esc(a.id) + '">删除</button>' +
          '</div>' +
        '</td>' +
      '</tr>';
    }).join('');
  }

  function markChecking(id, on) {
    if (on) CHECKING[id] = true; else delete CHECKING[id];
    var tbody = $('tbody');
    if (!tbody) return;
    var b = tbody.querySelector('button[data-check-id="' + String(id) + '"]');
    if (b) {
      b.disabled = !!on;
      b.textContent = on ? '检测中…' : '检测有效性';
    }
  }

  /* ---------- 单个检测 / 批量检测 ---------- */
  async function checkOne(id) {
    if (CHECKING[id]) return;
    markChecking(id, true);
    A.toast('检测中…');
    try {
      var r = await fetch('/api/cloud/admin/check', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ id: id })
      });
      var d = await r.json().catch(function () { return {}; });
      if (!r.ok) {
        A.toast(d.detail || d.error || '检测失败', 'err');
        return;
      }
      A.toast(d.msg || '检测完成', 'ok');
    } catch (e) {
      A.toast('检测失败', 'err');
      return;
    } finally {
      markChecking(id, false);
    }
    loadAll();
  }

  async function checkAll() {
    if (CHECKING_ALL) return;
    var list = filteredAccounts();
    if (!list.length) { A.toast('当前筛选下没有可检测的账号'); return; }
    CHECKING_ALL = true;
    var btn = $('checkAllBtn');
    if (btn) btn.disabled = true;
    var total = list.length;
    var done = 0, ok = 0, bad = 0, unknown = 0;
    function progress() {
      if (btn) btn.innerHTML = A.icon('check') + '检测中 ' + done + '/' + total;
    }
    progress();

    async function runOne(id) {
      markChecking(id, true);
      try {
        var r = await fetch('/api/cloud/admin/check', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ id: id })
        });
        var d = await r.json().catch(function () { return {}; });
        if (!r.ok) unknown++;
        else if (d.valid === true || d.valid === 1) ok++;
        else if (d.valid === false || d.valid === 0) bad++;
        else unknown++;
      } catch (e) {
        unknown++;
      }
      markChecking(id, false);
      done++;
      progress();
    }

    // B 站 nav 接口对并发很敏感，串行 + 间隔；其他游戏并发 2 提速。
    var bili = [], other = [];
    list.forEach(function (a) {
      if (a.game === 'bilibili') bili.push(a); else other.push(a);
    });
    var cursor = 0;
    async function worker() {
      while (cursor < other.length) {
        await runOne(other[cursor++].id);
      }
    }
    await Promise.all([worker(), worker()]);
    for (var i = 0; i < bili.length; i++) {
      if (i > 0) await new Promise(function (r) { setTimeout(r, 1200); });
      await runOne(bili[i].id);
    }

    CHECKING_ALL = false;
    if (btn) {
      btn.disabled = false;
      btn.innerHTML = A.icon('check') + '检测全部';
    }
    A.toast('已检测 ' + total + ' 个：有效 ' + ok + ' / 失效 ' + bad + ' / 未知 ' + unknown);
    loadAll();
  }

  /* ---------- 删除账号 / 游戏名 ---------- */
  async function delOne(id) {
    var a = findAccount(id);
    if (!a) return;
    var user = a.user_name || a.username || '';
    var game = a.game_name || GAME[a.game] || a.game || '';
    var yes = await A.confirm('确定删除「' + user + '」的「' + game + '」云端 Cookie ？', {
      title: '删除云端 Cookie',
      okText: '删除',
      danger: true
    });
    if (!yes) return;
    try {
      var r = await fetch('/api/cloud/admin/accounts/' + encodeURIComponent(a.id), { method: 'DELETE' });
      var d = await r.json().catch(function () { return {}; });
      if (!r.ok || !d.ok) { A.toast(d.detail || d.error || '删除失败', 'err'); return; }
      A.toast('已删除 ' + game + ' 账号', 'ok');
      loadAll();
    } catch (e) {
      A.toast('删除失败', 'err');
    }
  }

  async function delGame(key, name, cookieCount) {
    var msg = '确定删除游戏名「' + name + '」？\n删除后客户端的游戏列表里不会再出现它。';
    if (cookieCount > 0) msg += '\n\n该游戏下还有 ' + cookieCount + ' 条云端 Cookie，会一并删除。';
    var yes = await A.confirm(msg, { title: '删除游戏名', okText: '删除', danger: true });
    if (!yes) return;
    try {
      var r = await fetch('/api/cloud/admin/games/' + encodeURIComponent(key), { method: 'DELETE' });
      var d = await r.json().catch(function () { return {}; });
      if (!r.ok || !d.ok) { A.toast(d.detail || d.error || '删除失败', 'err'); return; }
      A.toast('已删除「' + name + '」' + (d.deleted_cookies ? '，连带删除 ' + d.deleted_cookies + ' 条 Cookie' : ''), 'ok');
      loadAll();
    } catch (e) {
      A.toast('删除失败', 'err');
    }
  }

  /* ---------- 定时检测设置 ---------- */
  async function saveSchedule() {
    try {
      var r = await fetch('/api/cloud/admin/settings', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          daily_check_enabled: $('dcEnabled').checked,
          daily_check_at: $('dcAt').value || '04:30'
        })
      });
      var d = await r.json().catch(function () { return {}; });
      if (!r.ok || d.ok === false) {
        A.toast(d.detail || d.error || '保存失败', 'err');
        return;
      }
      A.toast('已保存', 'ok');
      loadSchedule();
    } catch (e) {
      A.toast('保存失败', 'err');
    }
  }

  /* ---------- 编辑：分配给用户 ---------- */
  function fillUserOptions(currentId) {
    var sel = $('asUser');
    if (!sel) return;
    sel.innerHTML = '<option value="">请选择用户</option>' + USERS.map(function (u) {
      var label = (u.nickname && u.nickname !== u.username) ? u.username + '（' + u.nickname + '）' : u.username;
      return '<option value="' + esc(u.id) + '"' + (Number(u.id) === Number(currentId) ? ' selected' : '') + '>' +
        esc(label) + (u.is_active ? '' : '（已封禁）') + '</option>';
    }).join('');
  }

  async function openEdit(id) {
    var a = findAccount(id);
    if (!a) return;
    if (!USERS.length) await loadUsers();
    $('asId').value = a.id;
    $('asInfo').value = (a.game_name || GAME[a.game] || a.game) + ' · ' + (a.user_name || a.username || '') +
      (a.nickname ? '（' + a.nickname + '）' : '');
    fillUserOptions(a.user_id);
    var msg = $('asMsg');
    if (msg) { msg.textContent = ''; msg.className = 'adm-form-msg err'; }
    $('mAssign').classList.add('on');
  }

  async function saveAssign() {
    var uid = Number($('asUser').value || 0);
    var msg = $('asMsg');
    if (!uid) {
      msg.textContent = '请选择要分配的用户';
      msg.className = 'adm-form-msg err';
      return;
    }
    try {
      var r = await fetch('/api/cloud/admin/accounts/' + encodeURIComponent($('asId').value), {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ user_id: uid })
      });
      var d = await r.json().catch(function () { return {}; });
      if (!r.ok || !d.ok) {
        msg.textContent = d.detail || d.error || '分配失败';
        msg.className = 'adm-form-msg err';
        return;
      }
      A.toast('已分配给 ' + (d.username || '该用户'), 'ok');
      closeModal('mAssign');
      loadAll();
    } catch (e) {
      msg.textContent = '分配失败';
      msg.className = 'adm-form-msg err';
    }
  }

  function closeModal(id) {
    var m = $(id);
    if (m) m.classList.remove('on');
  }

  /* ---------- 页面结构 ---------- */
  var PAGE_HTML =
    '<section class="kpi-grid fixed-4">' +
      '<div class="kpi">' +
        '<div class="k-top"><span class="k-icon">' + A.icon('game') + '</span><span class="k-label">Cookie 记录</span></div>' +
        '<div class="k-value" id="sTotal">0</div>' +
        '<div class="k-sub">云端保存的账号总数</div>' +
      '</div>' +
      '<div class="kpi" title="最近一次检测为有效的账号数">' +
        '<div class="k-top"><span class="k-icon green">' + A.icon('check') + '</span><span class="k-label">有效记录</span></div>' +
        '<div class="k-value" id="sValid">0</div>' +
        '<div class="k-sub">最近一次检测为有效</div>' +
      '</div>' +
      '<div class="kpi">' +
        '<div class="k-top"><span class="k-icon teal">' + A.icon('users') + '</span><span class="k-label">上传用户</span></div>' +
        '<div class="k-value" id="sUsers">0</div>' +
        '<div class="k-sub">有云端账号的用户数</div>' +
      '</div>' +
      '<div class="kpi">' +
        '<div class="k-top"><span class="k-icon amber">' + A.icon('clock') + '</span><span class="k-label">上号次数</span></div>' +
        '<div class="k-value" id="sLogs">0</div>' +
        '<div class="k-sub">累计上号记录</div>' +
      '</div>' +
    '</section>' +

    '<div class="panel">' +
      '<div class="panel-h">' +
        '<h2>云端 Cookie / 账号列表</h2>' +
        '<span class="sub" id="accCount"></span>' +
        '<div class="grow"></div>' +
        '<select class="adm-select auto sm" id="gameFilter" aria-label="按游戏筛选">' +
          '<option value="">全部游戏</option>' +
          '<option value="genshin">原神</option>' +
          '<option value="starrail">星穹铁道</option>' +
          '<option value="yihuan">异环</option>' +
          '<option value="bilibili">哔哩哔哩</option>' +
        '</select>' +
        '<input class="adm-input auto sm" id="filter" placeholder="搜索用户 / 昵称 / UID…" style="width:200px">' +
        '<select class="adm-select auto sm" id="validFilter" aria-label="按有效性筛选">' +
          '<option value="">全部有效性</option>' +
          '<option value="1">有效</option>' +
          '<option value="0">失效</option>' +
          '<option value="unknown">未检测</option>' +
        '</select>' +
      '</div>' +
      '<div class="panel-b flush">' +
        '<div class="adm-table-wrap">' +
          '<table class="adm-table">' +
            '<thead><tr><th>用户</th><th>游戏</th><th>账号昵称</th><th>UID</th><th>Cookie 状态</th><th>剩余免费时长</th><th>更新时间</th><th>检测时间</th><th>操作</th></tr></thead>' +
            '<tbody id="tbody"></tbody>' +
          '</table>' +
        '</div>' +
      '</div>' +
    '</div>' +

    '<div class="panel">' +
      '<div class="panel-h">' +
        '<h2>定时有效性检测</h2>' +
        '<span class="sub">每天自动检测全部账号</span>' +
        '<div class="grow"></div>' +
        '<span class="adm-hint adm-mono" id="dcLast">尚未执行</span>' +
        '<button class="admin-btn primary" id="saveScheduleBtn" type="button">保存</button>' +
      '</div>' +
      '<div class="panel-b">' +
        '<div class="adm-toolbar">' +
          '<label class="adm-check"><input type="checkbox" id="dcEnabled"> 每天定时检测全部账号</label>' +
          '<label class="adm-check" style="margin-left:10px">执行时间' +
            '<input class="adm-input auto sm" type="time" id="dcAt" value="04:30" style="width:112px">' +
          '</label>' +
        '</div>' +
        '<div class="adm-note" style="margin-top:10px">到点后逐条检测全部云端账号（与「检测有效性」逻辑一致），每条间隔 1 秒，避免触发风控。</div>' +
      '</div>' +
    '</div>' +

    '<div class="panel">' +
      '<div class="panel-h">' +
        '<h2>游戏名管理</h2>' +
        '<span class="sub">删除后该游戏名不再出现在客户端游戏列表</span>' +
        '<div class="grow"></div>' +
        '<span class="badge gray" id="gameCount">0 个</span>' +
      '</div>' +
      '<div class="panel-b flush">' +
        '<div class="adm-table-wrap">' +
          '<table class="adm-table">' +
            '<thead><tr><th>游戏名</th><th>Key</th><th>类型</th><th>创建者</th><th>可见性</th><th>云端 Cookie</th><th>操作</th></tr></thead>' +
            '<tbody id="gameBody"></tbody>' +
          '</table>' +
        '</div>' +
      '</div>' +
    '</div>' +

    '<div class="panel">' +
      '<div class="panel-h">' +
        '<h2>上号日志</h2>' +
        '<div class="grow"></div>' +
        '<span class="badge gray" id="logCount">0 条</span>' +
      '</div>' +
      '<div class="panel-b flush">' +
        '<div class="adm-table-wrap">' +
          '<table class="adm-table">' +
            '<thead><tr><th>时间</th><th>用户</th><th>游戏</th><th>IP</th></tr></thead>' +
            '<tbody id="logBody"></tbody>' +
          '</table>' +
        '</div>' +
      '</div>' +
    '</div>' +

    /* 编辑：分配给用户 */
    '<div class="adm-modal" id="mAssign">' +
      '<div class="adm-modal-card" role="dialog" aria-modal="true">' +
        '<div class="adm-modal-h"><span>编辑云端账号</span><span class="grow"></span><button class="adm-x" type="button" data-close aria-label="关闭">×</button></div>' +
        '<div class="adm-modal-b">' +
          '<input type="hidden" id="asId">' +
          '<div class="adm-field">' +
            '<label>游戏 / 账号</label>' +
            '<input class="adm-input" id="asInfo" readonly>' +
          '</div>' +
          '<div class="adm-field">' +
            '<label>分配给用户（选择已有用户）</label>' +
            '<select class="adm-select" id="asUser"><option value="">请选择用户</option></select>' +
            '<div class="adm-hint" style="margin-top:7px;line-height:1.7">说明：云端账号按「用户 + 游戏」唯一。分配给某用户后，该账号即归属该用户（原用户不再拥有）。若目标用户已有同一游戏的云端账号，需先删除或调整后再分配。</div>' +
          '</div>' +
          '<div class="adm-form-msg err" id="asMsg"></div>' +
        '</div>' +
        '<div class="adm-modal-f">' +
          '<button class="admin-btn" type="button" data-close>取消</button>' +
          '<button class="admin-btn primary" type="button" id="asSaveBtn">保存</button>' +
        '</div>' +
      '</div>' +
    '</div>';

  A.page('cloud', {
    eyebrow: 'Operations',
    title: '云游戏账号管理',
    sub: '云端 Cookie 账号、定时检测与上号日志',
    render: function (root) {
      root.innerHTML = PAGE_HTML;

      A.setHeader({
        actions: '<button class="admin-btn primary" id="checkAllBtn" type="button">' + A.icon('check') + '检测全部</button>' +
          '<button class="admin-btn" id="refreshAllBtn" type="button">' + A.icon('refresh') + '刷新全部</button>'
      });

      $('filter').addEventListener('input', renderTable);
      $('gameFilter').addEventListener('change', renderTable);
      $('validFilter').addEventListener('change', renderTable);
      $('checkAllBtn').addEventListener('click', checkAll);
      $('refreshAllBtn').addEventListener('click', loadAll);
      $('saveScheduleBtn').addEventListener('click', saveSchedule);
      $('asSaveBtn').addEventListener('click', saveAssign);

      $('tbody').addEventListener('click', function (e) {
        var b = e.target.closest('button[data-act]');
        if (!b) return;
        var act = b.getAttribute('data-act');
        var id = Number(b.getAttribute('data-id'));
        if (act === 'edit') openEdit(id);
        else if (act === 'check') checkOne(id);
        else if (act === 'del') delOne(id);
      });

      $('gameBody').addEventListener('click', function (e) {
        var b = e.target.closest('button[data-act="del-game"]');
        if (!b) return;
        delGame(b.getAttribute('data-key') || '', b.getAttribute('data-name') || '', Number(b.getAttribute('data-count') || 0));
      });

      var modal = $('mAssign');
      if (modal) {
        var modalRoot = $('admModalRoot') || document.body;
        modalRoot.appendChild(modal);
      }
      modal.addEventListener('click', function (e) {
        if (e.target === modal) { closeModal('mAssign'); return; }
        var c = e.target.closest ? e.target.closest('[data-close]') : null;
        if (c) closeModal('mAssign');
      });

      function onKey(e) {
        if (e.key === 'Escape' && modal.classList.contains('on')) closeModal('mAssign');
      }
      document.addEventListener('keydown', onKey);
      A.onCleanup(function () {
        document.removeEventListener('keydown', onKey);
        if (modal && modal.parentNode) modal.parentNode.removeChild(modal);
      });

      loadAll();
    }
  });
})();
