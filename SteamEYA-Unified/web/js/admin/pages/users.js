/* 管理后台 · 用户管理 */
(function () {
  'use strict';
  var A = window.Admin, $ = A.$;
  function esc(s) { return A.esc(s); }

  var gen = 0, userRead = 0, editor = null, editorStart = null;
  var USERS = [], CONVS = [], PUSH_USERS = [], PRESET = [], INVITES = [];
  var resetTarget = null, nickTarget = null, unameTarget = null, pointsTarget = null, expTarget = null, titleTarget = null;
  var ivMsgTimer = null;

  function stale(g) { return g !== gen || !$('sUsers'); }
  function errMsg(e, fallback) {
    var m = e && e.message ? String(e.message) : '';
    if (!m || m.indexOf('请求失败（') === 0) return fallback || '操作失败';
    return m;
  }
  function findUser(id) {
    for (var i = 0; i < USERS.length; i++) {
      if (String(USERS[i].id) === String(id)) return USERS[i];
    }
    return null;
  }
  function findInvite(id) {
    for (var i = 0; i < INVITES.length; i++) {
      if (String(INVITES[i].id) === String(id)) return INVITES[i];
    }
    return null;
  }
  function fields(el) {
    return JSON.stringify(Array.from(el.querySelectorAll('input:not([readonly]),textarea,select'), function (f) {
      return f.type === 'checkbox' ? f.checked : f.value;
    }));
  }
  function openModal(id) {
    var el = $(id); if (!el) return;
    el.classList.add('on'); editor = el; editorStart = fields(el);
  }
  function closeModal(id) { var el = $(id); if (el) el.classList.remove('on'); }

  /* ---------------- 用户列表 ---------------- */
  async function loadUsers() {
    var g = gen, n = ++userRead;
    try {
      var d = await A.api('/api/admin/users');
      if (stale(g) || n !== userRead) return;
      USERS = d.users || [];
      var online = 0, dev = 0;
      for (var i = 0; i < USERS.length; i++) {
        if (USERS[i].online) online++;
        dev += Number(USERS[i].deviceCount || 0);
      }
      $('sUsers').textContent = A.fmtNum(d.total);
      $('sMsgs').textContent = A.fmtNum(d.msgTotal);
      $('sOnline').textContent = A.fmtNum(online);
      $('sDev').textContent = A.fmtNum(dev);
      renderTable();
    } catch (e) {
      if (stale(g) || n !== userRead) return;
      A.toast(errMsg(e, '加载失败'), 'err');
    }
  }

  function renderTable() {
    if (!$('tbody')) return;
    var kw = String($('filter').value || '').trim().toLowerCase();
    var list = [];
    for (var i = 0; i < USERS.length; i++) {
      var u = USERS[i];
      var hit = !kw ||
        String(u.username || '').toLowerCase().indexOf(kw) >= 0 ||
        String(u.nickname || '').toLowerCase().indexOf(kw) >= 0 ||
        String(u.title || '').toLowerCase().indexOf(kw) >= 0 ||
        String(u.regIp || '').toLowerCase().indexOf(kw) >= 0 ||
        String(u.loginIp || '').toLowerCase().indexOf(kw) >= 0;
      if (hit) list.push(u);
    }
    $('userCount').textContent = list.length === USERS.length
      ? ('共 ' + USERS.length + ' 人')
      : ('匹配 ' + list.length + ' / ' + USERS.length + ' 人');

    var tbody = $('tbody');
    if (!list.length) {
      tbody.innerHTML = '<tr><td colspan="8" class="empty">没有匹配的用户</td></tr>';
      return;
    }
    tbody.innerHTML = list.map(function (u) {
      var lv = Math.max(0, Math.min(6, Number(u.level) || 0));
      var exp = Number(u.exp || 0);
      var points = (u.points == null ? 0 : u.points);
      var online = !!u.online;
      var dev = Number(u.deviceCount || 0);
      var uid = esc(u.id);
      return '<tr>' +
        '<td data-label="用户名"><div style="display:flex;align-items:center;gap:7px;flex-wrap:wrap">' +
          '<span style="width:8px;height:8px;border-radius:50%;flex-shrink:0;background:' + (online ? 'var(--adm-green)' : 'var(--adm-hint)') + '"></span>' +
          '<b>' + esc(u.username) + '</b>' +
          (u.isAdmin ? '<span class="badge">管理员</span>' : '') +
          (u.banned ? '<span class="badge red">已封禁</span>' : '') +
        '</div></td>' +
        '<td data-label="昵称" style="white-space:nowrap">' + (u.nickname ? esc(u.nickname) : '<span style="color:var(--adm-hint)">—</span>') + (u.title ? ' <span class="badge">' + esc(u.title) + '</span>' : '') + '</td>' +
        '<td data-label="状态" style="white-space:nowrap">' + (online
          ? '<span class="badge green">在线</span> <span class="adm-hint">' + dev + ' 设备</span>'
          : '<span class="badge gray">离线</span>') + '</td>' +
        '<td data-label="时间" style="white-space:nowrap"><div class="adm-mono" style="line-height:1.7">注册 ' + A.fmtTime(u.createdAt) + '</div>' +
          '<div class="adm-hint" style="line-height:1.7">活跃 ' + esc(A.fmtRel(u.lastSeen)) + '</div></td>' +
        '<td data-label="IP 地址" style="white-space:nowrap"><div class="adm-mono" style="line-height:1.7">注册 ' + esc(u.regIp || '—') + '</div>' +
          '<div class="adm-mono" style="line-height:1.7" title="' + (u.loginIpOnline ? '当前在线 IP' : '上次登录 IP') + '">登录 ' + esc(u.loginIp || '—') + '</div></td>' +
        '<td data-label="积分"><b style="color:var(--adm-amber);font-variant-numeric:tabular-nums">' + esc(points) + '</b></td>' +
        '<td data-label="等级"><span style="display:inline-flex;align-items:center;gap:4px;white-space:nowrap">' +
          '<img src="/img/level/lv' + lv + '.svg" alt="" style="height:16px;width:auto"><span>Lv' + lv + '</span>' +
          '<span class="adm-hint">(' + esc(exp) + ')</span></span></td>' +
        '<td data-label="操作"><button class="admin-btn sm" type="button" data-act="u-manage" data-id="' + uid + '">详情与操作</button></td>' +
      '</tr>';
    }).join('');
  }

  function userSheet(u) {
    var uid = esc(u.id);
      var acts = '<div style="display:flex;gap:6px;flex-wrap:wrap;max-width:230px">' +
        '<button class="admin-btn sm" type="button" data-act="u-nick" data-id="' + uid + '">改昵称</button>' +
        '<button class="admin-btn sm" type="button" data-act="u-title" data-id="' + uid + '">改头衔</button>' +
        '<button class="admin-btn sm" type="button" data-act="u-reset" data-id="' + uid + '">改密码</button>' +
        '<button class="admin-btn sm" type="button" data-act="u-uname" data-id="' + uid + '">改用户名</button>' +
        '<button class="admin-btn sm" type="button" data-act="u-points" data-id="' + uid + '">改积分</button>' +
        '<button class="admin-btn sm" type="button" data-act="u-exp" data-id="' + uid + '">改经验</button>';
      if (!u.isAdmin) {
        acts += '<button class="admin-btn sm' + (u.banned ? '' : ' danger') + '" type="button" data-act="u-ban" data-id="' + uid + '">' + (u.banned ? '解封' : '封禁') + '</button>' +
          '<button class="admin-btn sm danger" type="button" data-act="u-del" data-id="' + uid + '">删除账号</button>';
      }
      acts += '</div>';
    $('userSheetBody').innerHTML = '<p><strong>' + esc(u.username) + '</strong> · ID ' + uid +
      '</p><p>昵称：' + esc(u.nickname || '—') + ' · 头衔：' + esc(u.title || '—') + ' · ' + (u.banned ? '已封禁' : '未封禁') +
      '</p><p>积分：' + esc(u.points || 0) + ' · 等级：Lv' + esc(u.level || 0) +
      '</p><p>注册：' + esc(A.fmtTime(u.createdAt)) + ' · 最近活跃：' + esc(A.fmtRel(u.lastSeen)) + '</p>' + acts;
    openModal('mUserSheet');
    $('mUserSheet').querySelector('[data-close]').focus();
  }

  async function toggleBan(id, banned) {
    var g = gen;
    if (banned) {
      var ok = await A.confirm('封禁「' + (findUser(id) || {}).username + '」（ID：' + id + '）？该用户的所有登录会话将被清除，解封前不能重新登录。', {
        title: '封禁用户', okText: '确认封禁', danger: true
      });
      if (!ok || stale(g)) return;
    }
    try {
      await A.api('/api/admin/ban', A.jsonBody({ userId: id, banned: !!banned }));
      if (stale(g)) return;
      A.toast(banned ? '已封禁' : '已解封', 'ok');
      loadUsers();
    } catch (e) {
      if (stale(g)) return;
      A.toast(errMsg(e, '操作失败'), 'err');
    }
  }

  function openCreate() {
    $('cUser').value = '';
    $('cPass').value = '';
    $('cMail').value = '';
    $('cAdmin').checked = false;
    $('cMsg').textContent = '';
    $('cMsg').className = 'adm-form-msg err';
    openModal('mCreate');
    $('cUser').focus();
  }

  async function createUser() {
    var g = gen;
    var msg = $('cMsg');
    var body = {
      username: $('cUser').value.trim(),
      password: $('cPass').value,
      email: $('cMail').value.trim(),
      isAdmin: $('cAdmin').checked
    };
    try {
      await A.api('/api/admin/create-user', A.jsonBody(body));
      if (stale(g)) return;
      msg.textContent = '创建成功';
      msg.className = 'adm-form-msg ok';
      A.toast('已创建用户', 'ok');
      setTimeout(function () { closeModal('mCreate'); loadUsers(); }, 500);
    } catch (e) {
      if (stale(g)) return;
      msg.textContent = errMsg(e, '创建失败');
      msg.className = 'adm-form-msg err';
    }
  }

  function openReset(id) {
    var u = findUser(id);
    if (!u) return;
    resetTarget = u.id;
    $('rUser').value = u.username;
    $('rPass').value = '';
    $('rMsg').textContent = '';
    $('rMsg').className = 'adm-form-msg err';
    openModal('mReset');
    $('rPass').focus();
  }

  async function resetPwd() {
    var g = gen;
    var msg = $('rMsg');
    try {
      await A.api('/api/admin/reset-password', A.jsonBody({ userId: resetTarget, password: $('rPass').value }));
      if (stale(g)) return;
      A.toast('密码已重置，该用户需重新登录', 'ok');
      closeModal('mReset');
      loadUsers();
    } catch (e) {
      if (stale(g)) return;
      msg.textContent = errMsg(e, '失败');
      msg.className = 'adm-form-msg err';
    }
  }

  function openNick(id) {
    var u = findUser(id);
    if (!u) return;
    nickTarget = u.id;
    $('nUser').value = u.username;
    $('nNick').value = u.nickname || '';
    $('nMsg').textContent = '';
    $('nMsg').className = 'adm-form-msg err';
    openModal('mNick');
    $('nNick').focus();
  }

  async function saveNick() {
    var g = gen;
    var msg = $('nMsg');
    var v = $('nNick').value.trim();
    if (!v) {
      msg.textContent = '昵称不能为空';
      msg.className = 'adm-form-msg err';
      return;
    }
    try {
      await A.api('/api/admin/set-nickname', A.jsonBody({ userId: nickTarget, nickname: v }));
      if (stale(g)) return;
      A.toast('昵称已更新', 'ok');
      closeModal('mNick');
      loadUsers();
    } catch (e) {
      if (stale(g)) return;
      msg.textContent = errMsg(e, '失败');
      msg.className = 'adm-form-msg err';
    }
  }

  /* 改头衔（QQ 群头衔样式，浅色 A / 深色 C 自动切） */
  function openTitle(id) {
    var u = findUser(id);
    if (!u) return;
    titleTarget = u.id;
    $('tUser').value = u.username;
    $('tTitle').value = u.title || '';
    $('tColor').value = u.titleColor || 'purple';
    $('tMsg').textContent = '';
    $('tMsg').className = 'adm-form-msg err';
    openModal('mTitle');
    $('tTitle').focus();
  }

  async function saveTitle() {
    var g = gen;
    var msg = $('tMsg');
    var v = $('tTitle').value.trim();
    if (v.length > 8) {
      msg.textContent = '头衔最多 8 个字';
      msg.className = 'adm-form-msg err';
      return;
    }
    try {
      await A.api('/api/admin/set-title', A.jsonBody({ userId: titleTarget, title: v, titleColor: $('tColor').value }));
      if (stale(g)) return;
      A.toast(v ? '头衔已更新' : '头衔已清除', 'ok');
      closeModal('mTitle');
      loadUsers();
    } catch (e) {
      if (stale(g)) return;
      msg.textContent = errMsg(e, '保存失败');
      msg.className = 'adm-form-msg err';
    }
  }

  /* 改用户名（用户名是 Steam 分配与推送规则的键，改名时后端会同步） */
  function openUname(id) {
    var u = findUser(id);
    if (!u) return;
    unameTarget = u.id;
    $('uuUser').value = u.username;
    $('uuName').value = u.username;
    $('uuMsg').textContent = '';
    $('uuMsg').className = 'adm-form-msg err';
    openModal('mUname');
    $('uuName').focus();
  }

  async function saveUname() {
    var g = gen;
    var msg = $('uuMsg');
    var v = $('uuName').value.trim();
    if (!v) {
      msg.textContent = '用户名不能为空';
      msg.className = 'adm-form-msg err';
      return;
    }
    try {
      await A.api('/api/admin/set-username', A.jsonBody({ userId: unameTarget, username: v }));
      if (stale(g)) return;
      A.toast('用户名已修改', 'ok');
      closeModal('mUname');
      loadUsers();
      loadPush();
      loadInvites();
    } catch (e) {
      if (stale(g)) return;
      msg.textContent = errMsg(e, '保存失败');
      msg.className = 'adm-form-msg err';
    }
  }

  /* 删除账号（全系统账号管理） */
  async function delUser(id, name) {
    var g = gen;
    var ok = await A.confirm('确定删除账号「' + name + '」？\n\n· 其登录会话会被清除\n· 其占用的 Steam 账号将释放回「可用」池\n· 聊天历史保留（显示为「已注销用户」）', {
      title: '删除账号', okText: '确认删除', danger: true
    });
    if (!ok || stale(g)) return;
    try {
      var d = await A.api('/api/admin/delete-user', A.jsonBody({ userId: id }));
      if (stale(g)) return;
      A.toast('已删除账号' + (d.releasedAccounts ? '，释放 ' + d.releasedAccounts + ' 个 Steam 账号' : ''), 'ok');
      loadUsers();
      loadPush();
      loadInvites();
    } catch (e) {
      if (stale(g)) return;
      A.toast(errMsg(e, '删除失败'), 'err');
    }
  }

  /* 改积分（正数增加 / 负数扣减，写入该用户的积分明细） */
  function openPoints(id) {
    var u = findUser(id);
    if (!u) return;
    pointsTarget = u.id;
    $('pUser').value = u.username + (u.nickname ? '（' + u.nickname + '）' : '');
    $('pNow').value = (u.points == null ? 0 : u.points);
    $('pDelta').value = '';
    $('pRemark').value = '';
    $('pMsg').textContent = '';
    $('pMsg').className = 'adm-form-msg err';
    openModal('mPoints');
    $('pDelta').focus();
  }

  async function savePoints() {
    var g = gen;
    var msg = $('pMsg');
    var v = $('pDelta').value.trim();
    var delta = Number(v);
    if (!v || !Number.isInteger(delta) || delta === 0) {
      msg.textContent = '请填写非 0 整数（正数增加、负数扣减）';
      msg.className = 'adm-form-msg err';
      return;
    }
    var btn = $('pSaveBtn');
    btn.disabled = true;
    try {
      var d = await A.api('/api/admin/points/adjust', A.jsonBody({
        userId: pointsTarget, delta: delta, remark: $('pRemark').value.trim()
      }));
      if (stale(g)) return;
      A.toast('已调整 ' + (delta > 0 ? '+' : '') + delta + '，当前 ' + (d.balance == null ? '—' : d.balance) + ' 积分', 'ok');
      closeModal('mPoints');
      loadUsers();
    } catch (e) {
      if (stale(g)) return;
      var m = errMsg(e, '保存失败');
      if (e && e.message === '网络错误，请稍后重试') m = '保存失败：' + m;
      msg.textContent = m;
      msg.className = 'adm-form-msg err';
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  /* 改经验（正数增加 / 负数扣减，写入该用户的经验明细） */
  function openExp(id) {
    var u = findUser(id);
    if (!u) return;
    expTarget = u.id;
    $('eUser').value = u.username + (u.nickname ? '（' + u.nickname + '）' : '');
    $('eNow').value = '经验 ' + (u.exp == null ? 0 : u.exp) + ' · Lv' + (u.level == null ? 0 : u.level);
    $('eDelta').value = '';
    $('eRemark').value = '';
    $('eMsg').textContent = '';
    $('eMsg').className = 'adm-form-msg err';
    openModal('mExp');
    $('eDelta').focus();
  }

  async function saveExp() {
    var g = gen;
    var msg = $('eMsg');
    var v = $('eDelta').value.trim();
    var delta = Number(v);
    if (!v || !Number.isInteger(delta) || delta === 0) {
      msg.textContent = '请填写非 0 整数（正数增加、负数扣减）';
      msg.className = 'adm-form-msg err';
      return;
    }
    var btn = $('eSaveBtn');
    btn.disabled = true;
    try {
      var d = await A.api('/api/admin/level-exp', A.jsonBody({
        userId: expTarget, delta: delta, remark: $('eRemark').value.trim()
      }));
      if (stale(g)) return;
      A.toast('已调整 ' + (delta > 0 ? '+' : '') + delta + '，当前经验 ' + (d.exp == null ? '—' : d.exp) + '（Lv' + (d.level == null ? '—' : d.level) + '）', 'ok');
      closeModal('mExp');
      loadUsers();
    } catch (e) {
      if (stale(g)) return;
      var m = errMsg(e, '保存失败');
      if (e && e.message === '网络错误，请稍后重试') m = '保存失败：' + m;
      msg.textContent = m;
      msg.className = 'adm-form-msg err';
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  /* ---------------- PushPlus 推送配置 ---------------- */
  function pushUserChecks(list, checkedMap) {
    if (!list.length) return '<span class="adm-hint">暂无用户</span>';
    return list.map(function (u) {
      return '<label class="adm-check" style="padding:6px 11px;border:1px solid var(--adm-line);border-radius:9px;background:var(--adm-card-2)">' +
        '<input type="checkbox" value="' + esc(u) + '"' + (checkedMap[u] ? ' checked' : '') + '> ' + esc(u) + '</label>';
    }).join('');
  }

  async function loadPush() {
    var g = gen;
    try {
      var d = await A.api('/api/admin/push-config');
      if (stale(g)) return;
      PUSH_USERS = d.users || [];
      var c = d.config || {};
      $('pEnabled').checked = !!c.enabled;
      $('pToken').value = c.token || '';
      $('pSecret').value = c.secretKey || '';
      $('pCallback').value = location.origin + '/api/cloud/pushplus/callback';
      $('pTopic').value = c.topic || '';
      $('pThrottle').value = (c.throttleSeconds == null ? 60 : c.throttleSeconds);
      $('pGroup').checked = !!c.watchGroup;
      var sel = {}, excl = {};
      (c.watchUsers || []).forEach(function (u) { sel[u] = true; });
      (c.excludeUsers || []).forEach(function (u) { excl[u] = true; });
      $('pUsers').innerHTML = pushUserChecks(PUSH_USERS, sel);
      $('pExclude').innerHTML = pushUserChecks(PUSH_USERS, excl);
    } catch (e) { /* 与原页面一致：加载失败时静默 */ }
  }

  async function savePush() {
    var g = gen;
    var m = $('pushMsg');
    var watchUsers = [], excludeUsers = [];
    A.qsa('#pUsers input:checked').forEach(function (i) { watchUsers.push(i.value); });
    A.qsa('#pExclude input:checked').forEach(function (i) { excludeUsers.push(i.value); });
    var body = {
      enabled: $('pEnabled').checked,
      token: $('pToken').value.trim(),
      secretKey: $('pSecret').value.trim(),
      topic: $('pTopic').value.trim(),
      throttleSeconds: Number($('pThrottle').value) || 0,
      watchGroup: $('pGroup').checked,
      watchUsers: watchUsers,
      excludeUsers: excludeUsers,
      template: 'markdown'
    };
    try {
      await A.api('/api/admin/push-config', A.jsonBody(body));
      if (stale(g)) return;
      m.textContent = '✅ 已保存' +
        (watchUsers.length ? '，私聊监听 ' + watchUsers.length + ' 人' : '') +
        (excludeUsers.length ? '，排除 ' + excludeUsers.length + ' 人' : '') +
        (body.watchGroup ? '，含群聊' : '');
      m.className = 'adm-form-msg ok';
      A.toast('推送配置已保存', 'ok');
    } catch (e) {
      if (stale(g)) return;
      m.textContent = '❌ ' + errMsg(e, '保存失败');
      m.className = 'adm-form-msg err';
    }
  }

  async function copyCallback() {
    var el = $('pCallback');
    try {
      await navigator.clipboard.writeText(el.value);
      A.toast('回调地址已复制', 'ok');
    } catch (e) {
      try { el.select(); document.execCommand('copy'); } catch (e2) {}
      A.toast('回调地址已复制', 'ok');
    }
  }

  async function testPush() {
    var g = gen;
    var m = $('pushMsg');
    m.textContent = '发送中…';
    m.className = 'adm-form-msg';
    try {
      var d = await A.api('/api/admin/push-test', { method: 'POST' });
      if (stale(g)) return;
      m.textContent = '✅ ' + (d.msg || '已发送测试推送');
      m.className = 'adm-form-msg ok';
    } catch (e) {
      if (stale(g)) return;
      m.textContent = '❌ ' + errMsg(e, '失败');
      m.className = 'adm-form-msg err';
    }
  }

  /* ---------------- 公开面板预设内容 ---------------- */
  async function loadPreset() {
    var g = gen;
    try {
      var d = await A.api('/api/admin/panel-preset');
      if (stale(g)) return;
      PRESET = d.items || [];
      $('presetMsg').textContent = '';
      $('presetMsg').className = 'adm-form-msg';
      renderPreset();
    } catch (e) { /* 与原页面一致：加载失败时静默 */ }
  }

  function renderPreset() {
    var box = $('presetList');
    if (!box) return;
    if (!PRESET.length) {
      box.innerHTML = '<div class="empty-state" style="padding:8px 0">还没有预设内容，点右上角「＋ 添加一条」</div>';
      return;
    }
    box.innerHTML = PRESET.map(function (it, i) {
      return '<div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap">' +
        '<input class="adm-input sm" data-field="name" data-i="' + i + '" value="' + esc(it.name || '') + '" placeholder="显示名（可留空）" style="width:150px">' +
        '<input class="adm-input sm" data-field="content" data-i="' + i + '" value="' + esc(it.content || '') + '" placeholder="显示的文本内容" style="flex:1;min-width:200px;width:auto">' +
        '<button class="admin-btn sm danger" type="button" data-act="del-preset" data-i="' + i + '">删除</button>' +
      '</div>';
    }).join('');
  }

  function addPresetRow() {
    PRESET.push({ name: '', content: '' });
    renderPreset();
  }

  function delPresetRow(i) {
    if (i >= 0 && i < PRESET.length) {
      PRESET.splice(i, 1);
      renderPreset();
    }
  }

  async function savePreset() {
    var g = gen;
    var m = $('presetMsg');
    var items = PRESET.map(function (x) {
      return { name: String(x.name || '').trim().slice(0, 40), content: String(x.content || '').trim().slice(0, 300) };
    }).filter(function (x) { return x.content; });
    try {
      var d = await A.api('/api/admin/panel-preset', A.jsonBody({ items: items }));
      if (stale(g)) return;
      PRESET = d.items || [];
      renderPreset();
      m.textContent = '✅ 已保存 ' + PRESET.length + ' 条';
      m.className = 'adm-form-msg ok';
      A.toast('预设内容已保存', 'ok');
    } catch (e) {
      if (stale(g)) return;
      m.textContent = '❌ ' + errMsg(e, '保存失败');
      m.className = 'adm-form-msg err';
    }
  }

  /* ---------------- 私聊记录 ---------------- */
  async function loadConvs() {
    var g = gen;
    try {
      var d = await A.api('/api/admin/conversations');
      if (stale(g)) return;
      CONVS = d.conversations || [];
      $('convCount').textContent = CONVS.length + ' 个会话';
      if (!CONVS.length) {
        $('convList').innerHTML = '<span class="adm-hint" style="padding:6px 0">暂无私聊记录</span>';
        $('convMsgs').innerHTML = '';
        return;
      }
      $('convList').innerHTML = CONVS.map(function (c, i) {
        var users = c.users || [];
        return '<button class="admin-btn sm" type="button" data-act="open-conv" data-i="' + i + '">' +
          esc(users[0] || '?') + ' ↔ ' + esc(users[1] || '?') +
          ' <span class="badge gray">' + esc(c.count == null ? 0 : c.count) + ' 条</span></button>';
      }).join('');
    } catch (e) {
      if (stale(g)) return;
      A.toast(errMsg(e, '加载失败'), 'err');
    }
  }

  async function openConv(room) {
    var g = gen;
    var box = $('convMsgs');
    box.innerHTML = '<div class="adm-loading">加载中…</div>';
    try {
      var d = await A.api('/api/admin/room-messages?room=' + encodeURIComponent(room));
      if (stale(g)) return;
      var msgs = d.messages || [];
      if (!msgs.length) {
        box.innerHTML = '<div class="empty-state">没有消息</div>';
        return;
      }
      box.innerHTML = msgs.map(function (m) {
        var link = ' style="color:var(--adm-primary)" target="_blank" rel="noopener"';
        var body;
        if (m.type === 'image') body = '<a href="' + esc(m.filePath) + '"' + link + '>[图片]</a>';
        else if (m.type === 'video') body = '<a href="' + esc(m.filePath) + '"' + link + '>[视频] ' + esc(m.fileName || '') + '</a>';
        else if (m.type === 'sticker') body = m.filePath ? '<a href="' + esc(m.filePath) + '"' + link + '>[表情]</a>' : '[表情]';
        else if (m.type === 'file') body = '<a href="' + esc(m.filePath) + '"' + link + '>[文件] ' + esc(m.fileName || '') + '</a>';
        else body = esc(m.content);
        return '<div class="list-row" style="align-items:flex-start;gap:12px">' +
          '<span class="adm-mono" style="width:142px;flex-shrink:0;color:var(--adm-hint)">' + A.fmtTimeSec(m.createdAt) + '</span>' +
          '<span style="width:86px;flex-shrink:0;font-weight:600;font-size:12.5px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis">' + esc(m.fromName) + '</span>' +
          '<span style="flex:1;font-size:13px;word-break:break-word">' + body + '</span>' +
        '</div>';
      }).join('');
    } catch (e) {
      if (stale(g)) return;
      box.innerHTML = '<div class="empty-state">' + esc(errMsg(e, '加载失败')) + '</div>';
    }
  }

  /* ---------------- 注册邀请码 ---------------- */
  function ivMsg(t, err) {
    var el = $('ivMsg');
    if (!el) return;
    el.textContent = t || '';
    el.className = 'adm-form-msg ' + (err ? 'err' : 'ok');
    clearTimeout(ivMsgTimer);
    if (t) {
      ivMsgTimer = setTimeout(function () {
        var cur = $('ivMsg');
        if (cur && cur.textContent === t) cur.textContent = '';
      }, 3000);
    }
  }

  function renderInvites(d) {
    var warn = $('ivWarn');
    if (!warn) return;
    if (d.required && !d.available) {
      warn.style.display = '';
      warn.textContent = '⚠️ 已开启「注册必须填写邀请码」，但当前没有可用的邀请码 → 现在新用户无法注册。请先添加邀请码，或临时关闭该开关。';
    } else {
      warn.style.display = 'none';
    }
    INVITES = d.codes || [];
    if (!INVITES.length) {
      $('ivList').innerHTML = '<div class="empty-state">还没有邀请码</div>';
      return;
    }
    $('ivList').innerHTML = INVITES.map(function (c) {
      var unlimited = c.maxUses === 0;
      var used = (c.usedCount == null ? 0 : c.usedCount);
      var exhausted = !unlimited && used >= c.maxUses;
      return '<div class="list-row" style="flex-wrap:wrap;gap:10px' + (c.active ? '' : ';opacity:.55') + '">' +
        '<span class="adm-mono" style="font-weight:700;min-width:130px">' + esc(c.code) + '</span>' +
        '<span style="min-width:140px;font-size:12.5px">已用 ' + esc(used) + ' / ' + (unlimited ? '不限' : esc(c.maxUses)) +
          (exhausted ? ' <span style="color:var(--adm-red)">（已用尽）</span>' : '') +
          (c.active ? '' : ' <span style="color:var(--adm-hint)">（已停用）</span>') + '</span>' +
        '<span style="flex:1;font-size:12px;color:var(--adm-muted);min-width:110px">' + esc(c.note || '') + (c.createdBy ? ' · ' + esc(c.createdBy) : '') + '</span>' +
        '<input class="adm-input sm" data-iv="max" data-id="' + esc(c.id) + '" type="number" min="0" max="100000" value="' + esc(c.maxUses) + '" style="width:96px" title="最大使用次数（0=不限）">' +
        '<button class="admin-btn sm" type="button" data-act="toggle-invite" data-id="' + esc(c.id) + '">' + (c.active ? '停用' : '启用') + '</button>' +
        '<button class="admin-btn sm" type="button" data-act="copy-invite" data-id="' + esc(c.id) + '">复制</button>' +
        '<button class="admin-btn sm danger" type="button" data-act="del-invite" data-id="' + esc(c.id) + '">删除</button>' +
      '</div>';
    }).join('');
  }

  async function loadInvites() {
    var g = gen;
    try {
      var d = await A.api('/api/admin/invite-codes');
      if (stale(g)) return;
      $('ivRequired').checked = !!d.required;
      renderInvites(d);
    } catch (e) {
      if (stale(g)) return;
      ivMsg(errMsg(e, '加载失败'), true);
    }
  }

  async function saveInviteRequired() {
    var g = gen;
    try {
      var d = await A.api('/api/admin/invite-config', A.jsonBody({ required: $('ivRequired').checked }));
      if (stale(g)) return;
      $('ivRequired').checked = !!d.required;
      renderInvites(d);
      ivMsg('已保存：注册' + (d.required ? '需要' : '不需要') + '邀请码');
    } catch (e) {
      if (stale(g)) return;
      ivMsg(errMsg(e, '保存失败'), true);
    }
  }

  function readInviteCap(input) {
    var v = input.valueAsNumber;
    if (input.value.trim() === '' || !Number.isInteger(v) || v < 0 || v > 100000) {
      ivMsg('使用次数必须是 0 至 100000 的整数；只有输入 0 才表示不限。', true);
      return null;
    }
    return v;
  }

  async function createInvite() {
    var g = gen, cap = readInviteCap($('ivMax'));
    if (cap === null) { $('ivMax').focus(); return; }
    try {
      var d = await A.api('/api/admin/invite-codes', A.jsonBody({
        code: $('ivCode').value.trim(),
        maxUses: cap,
        note: $('ivNote').value.trim()
      }));
      if (stale(g)) return;
      $('ivCode').value = '';
      $('ivNote').value = '';
      renderInvites(d);
      ivMsg('已添加邀请码' + (d.created ? ' ' + d.created : ''));
    } catch (e) {
      if (stale(g)) return;
      ivMsg(errMsg(e, '添加失败'), true);
    }
  }

  function randomInviteCode() {
    var AB = 'ABCDEFGHJKLMNPQRSTUVWXYZ23456789', s = '';
    for (var i = 0; i < 8; i++) s += AB.charAt(Math.floor(Math.random() * AB.length));
    $('ivCode').value = s;
  }

  async function updateInvite(id, maxUses, active, input) {
    var g = gen;
    try {
      if (input) input.disabled = true;
      var d = await A.api('/api/admin/invite-codes/update', A.jsonBody({
        id: Number(id), maxUses: Number(maxUses), active: !!active
      }));
      if (stale(g)) return;
      renderInvites(d);
      ivMsg('已更新');
    } catch (e) {
      if (stale(g)) return;
      var saved = findInvite(id);
      if (input && saved) input.value = String(saved.maxUses);
      ivMsg(errMsg(e, '更新失败'), true);
    } finally { if (input) input.disabled = false; }
  }

  async function deleteInvite(id, code) {
    var g = gen;
    var ok = await A.confirm('确定删除邀请码 ' + code + ' ？删除后已用它注册的账号不受影响。', {
      title: '删除邀请码', okText: '确认删除', danger: true
    });
    if (!ok) return;
    try {
      var d = await A.api('/api/admin/invite-codes/delete', A.jsonBody({ id: Number(id) }));
      if (stale(g)) return;
      renderInvites(d);
      ivMsg('已删除 ' + code);
    } catch (e) {
      if (stale(g)) return;
      ivMsg(errMsg(e, '删除失败'), true);
    }
  }

  function copyInviteCode(code) {
    var done = function () { ivMsg('已复制 ' + code); };
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(code).then(done, done);
      } else {
        done();
      }
    } catch (e) { done(); }
  }

  /* ---------------- 事件委托 ---------------- */
  function onClick(e) {
    var t = e.target;
    if (!t || !t.closest) return;
    if (t.classList && t.classList.contains('adm-modal')) {
      t.classList.remove('on');
      return;
    }
    var closeEl = t.closest('[data-close]');
    if (closeEl) {
      var m = closeEl.closest('.adm-modal');
      if (m) m.classList.remove('on');
      return;
    }
    var btn = t.closest('[data-act]');
    if (!btn) return;
    var act = btn.getAttribute('data-act');
    var id = btn.getAttribute('data-id');
    var i = Number(btn.getAttribute('data-i'));
    var u;
    if (btn.closest('#mUserSheet')) closeModal('mUserSheet');
    function run(fn) { return A.once('users:' + act + ':' + (id || ''), btn, fn); }
    switch (act) {
      case 'u-manage': u = findUser(id); if (u) userSheet(u); break;
      case 'open-create': openCreate(); break;
      case 'create-user': run(createUser); break;
      case 'reset-pwd': run(resetPwd); break;
      case 'save-nick': run(saveNick); break;
      case 'save-title': run(saveTitle); break;
      case 'save-uname': run(saveUname); break;
      case 'save-points': run(savePoints); break;
      case 'save-exp': run(saveExp); break;
      case 'u-nick': openNick(id); break;
      case 'u-title': openTitle(id); break;
      case 'u-reset': openReset(id); break;
      case 'u-uname': openUname(id); break;
      case 'u-points': openPoints(id); break;
      case 'u-exp': openExp(id); break;
      case 'u-ban':
        u = findUser(id);
        if (u) run(function () { return toggleBan(u.id, u.banned ? 0 : 1); });
        break;
      case 'u-del':
        u = findUser(id);
        if (u) run(function () { return delUser(u.id, u.username); });
        break;
      case 'load-convs': loadConvs(); break;
      case 'open-conv':
        if (CONVS[i]) openConv(CONVS[i].room);
        break;
      case 'copy-callback': copyCallback(); break;
      case 'save-push': savePush(); break;
      case 'test-push': testPush(); break;
      case 'load-push': loadPush(); break;
      case 'add-preset': addPresetRow(); break;
      case 'save-preset': savePreset(); break;
      case 'load-preset': loadPreset(); break;
      case 'del-preset': delPresetRow(i); break;
      case 'save-invite-required': run(saveInviteRequired); break;
      case 'load-invites': loadInvites(); break;
      case 'random-invite': randomInviteCode(); break;
      case 'create-invite': run(createInvite); break;
      case 'toggle-invite':
        var c = findInvite(id);
        if (c) updateInvite(c.id, c.maxUses, c.active ? 0 : 1);
        break;
      case 'copy-invite':
        var c2 = findInvite(id);
        if (c2) copyInviteCode(c2.code);
        break;
      case 'del-invite':
        var c3 = findInvite(id);
        if (c3) run(function () { return deleteInvite(c3.id, c3.code); });
        break;
    }
  }

  function onInput(e) {
    var el = e.target;
    if (!el || !el.getAttribute) return;
    var field = el.getAttribute('data-field');
    if (!field) return;
    var i = Number(el.getAttribute('data-i'));
    if (PRESET[i]) PRESET[i][field] = el.value;
  }

  function onChange(e) {
    var el = e.target;
    if (!el || !el.getAttribute) return;
    if (el.getAttribute('data-iv') === 'max') {
      var c = findInvite(el.getAttribute('data-id'));
      if (!c) return;
      var cap = readInviteCap(el);
      if (cap === null) { el.value = String(c.maxUses); return; }
      if (cap !== c.maxUses) updateInvite(c.id, cap, c.active, el);
    }
  }

  /* ---------------- 页面模板 ---------------- */
  var PAGE_HTML =
    '<div id="usersPage">' +
      '<section class="kpi-grid fixed-4">' +
        '<div class="kpi"><div class="k-top"><span class="k-icon">' + A.icon('users') + '</span><span class="k-label">注册用户</span></div><div class="k-value" id="sUsers">0</div><div class="k-sub">全部注册账号</div></div>' +
        '<div class="kpi"><div class="k-top"><span class="k-icon green">' + A.icon('clock') + '</span><span class="k-label">当前在线</span></div><div class="k-value" id="sOnline">0</div><div class="k-sub">当前在线用户</div></div>' +
        '<div class="kpi"><div class="k-top"><span class="k-icon teal">' + A.icon('message') + '</span><span class="k-label">消息总数</span></div><div class="k-value" id="sMsgs">0</div><div class="k-sub">群聊 + 私聊</div></div>' +
        '<div class="kpi"><div class="k-top"><span class="k-icon amber">' + A.icon('grid') + '</span><span class="k-label">在线设备</span></div><div class="k-value" id="sDev">0</div><div class="k-sub">在线用户登录设备</div></div>' +
      '</section>' +

      '<div class="panel">' +
        '<div class="panel-h">' +
          '<h2>用户列表</h2><span class="sub" id="userCount"></span>' +
          '<div class="grow"></div>' +
          '<input class="adm-input auto sm" id="filter" placeholder="搜索用户名/IP…" style="width:200px">' +
          '<button class="admin-btn primary" type="button" data-act="open-create">' + A.icon('plus') + '新建用户</button>' +
        '</div>' +
        '<div class="adm-table-wrap">' +
          '<table class="adm-table adm-record-cards adm-member-cards">' +
            '<thead><tr><th>用户名</th><th>昵称</th><th>状态</th><th>时间</th><th>IP 地址</th><th>积分</th><th>等级</th><th>操作</th></tr></thead>' +
            '<tbody id="tbody"><tr><td colspan="8" class="empty">加载中…</td></tr></tbody>' +
          '</table>' +
        '</div>' +
      '</div>' +

      '<div class="panel">' +
        '<div class="panel-h">' +
          '<h2>私聊记录</h2><span class="sub" id="convCount"></span>' +
          '<div class="grow"></div>' +
          '<button class="admin-btn sm" type="button" data-act="load-convs">' + A.icon('refresh') + '刷新</button>' +
        '</div>' +
        '<div class="panel-b tight" id="convList" style="display:flex;flex-wrap:wrap;gap:8px;border-bottom:1px solid var(--adm-line)"><span class="adm-hint" style="padding:6px 0">加载中…</span></div>' +
        '<div class="panel-b" id="convMsgs" style="max-height:540px;overflow-y:auto"><div class="empty-state">选择上方会话查看消息</div></div>' +
      '</div>' +

      '<div class="panel">' +
        '<div class="panel-h">' +
          '<h2>消息推送提醒（PushPlus）</h2>' +
          '<div class="grow"></div>' +
          '<label class="adm-check"><input type="checkbox" id="pEnabled"> 启用推送</label>' +
        '</div>' +
        '<div class="panel-b">' +
          '<div class="adm-form-grid">' +
            '<div class="adm-field"><label for="pToken">PushPlus Token</label><input class="adm-input" id="pToken" placeholder="在 pushplus.plus 个人中心 → 一对一推送 获取"></div>' +
            '<div class="adm-field"><label for="pSecret">PushPlus SecretKey（云游戏过期提醒扫码绑定用）</label><input class="adm-input" id="pSecret" type="password" placeholder="pushplus 后台 → 开发设置 → secretKey；已配置会显示 ******"><div class="adm-hint" style="margin-top:6px">需要在 pushplus 后台开启「开放接口」，并把本服务器出口 IP 加入安全 IP 列表，否则生成二维码会失败。</div></div>' +
          '</div>' +
          '<div class="adm-field">' +
            '<label for="pCallback">回调地址（填到 pushplus 后台 → 功能设置 → 回调地址）</label>' +
            '<div class="adm-toolbar">' +
              '<input class="adm-input adm-grow" id="pCallback" readonly style="background:var(--adm-card-2);color:var(--adm-muted)">' +
              '<button class="admin-btn" type="button" data-act="copy-callback">复制</button>' +
            '</div>' +
            '<div class="adm-hint" style="margin-top:6px">扫码绑定、群组加入等事件都会回调到这里；客户端扫码后会自动完成绑定。</div>' +
          '</div>' +
          '<div class="adm-form-grid">' +
            '<div class="adm-field"><label for="pTopic">群组编码 topic（可选，不填仅推给自己）</label><input class="adm-input" id="pTopic" placeholder="留空即可"></div>' +
            '<div class="adm-field"><label for="pThrottle">节流秒数 —— 上次推送后该秒数内的新消息不再提醒（0 为每条都推）</label><input class="adm-input" id="pThrottle" type="number" min="0" max="86400" value="60" style="max-width:150px"></div>' +
            '<div class="adm-field"><label>监听范围</label><label class="adm-check"><input type="checkbox" id="pGroup"> 群聊消息</label></div>' +
          '</div>' +
          '<div class="adm-field">' +
            '<label>私聊监听用户（可多选）—— 勾选后，只要有人给 TA 发私聊，就会推送提醒</label>' +
            '<div id="pUsers" style="display:flex;flex-wrap:wrap;gap:8px"></div>' +
          '</div>' +
          '<div class="adm-field">' +
            '<label>排除用户（可多选）—— 勾选后，TA 发的消息不推送（建议勾上自己，避免自己发言也提醒）</label>' +
            '<div id="pExclude" style="display:flex;flex-wrap:wrap;gap:8px"></div>' +
          '</div>' +
          '<div class="adm-toolbar">' +
            '<button class="admin-btn primary" type="button" data-act="save-push">保存配置</button>' +
            '<button class="admin-btn" type="button" data-act="test-push">发送测试推送</button>' +
            '<button class="admin-btn" type="button" data-act="load-push">' + A.icon('refresh') + '重新加载</button>' +
          '</div>' +
          '<div class="adm-form-msg" id="pushMsg" style="margin-top:8px"></div>' +
          '<div class="adm-hint" style="margin-top:10px;line-height:1.8">逻辑：命中监听条件的消息会立即推送；上次推送后节流秒数内的新消息会被忽略、不再重复提醒；被「排除用户」勾选的账号自己发的消息一律不推送；节流秒数设为 0 表示不节流、每条都推。</div>' +
        '</div>' +
      '</div>' +

      '<div class="panel">' +
        '<div class="panel-h">' +
          '<h2>公开面板预设内容（t.teatt.top 左侧面板）</h2>' +
          '<div class="grow"></div>' +
          '<button class="admin-btn primary" type="button" data-act="add-preset">' + A.icon('plus') + '添加一条</button>' +
          '<button class="admin-btn" type="button" data-act="save-preset">保存</button>' +
          '<button class="admin-btn" type="button" data-act="load-preset">重新加载</button>' +
        '</div>' +
        '<div class="panel-b">' +
          '<div id="presetList" style="display:flex;flex-direction:column;gap:10px"></div>' +
          '<div class="adm-form-msg" id="presetMsg" style="margin-top:8px"></div>' +
          '<div class="adm-hint" style="margin-top:8px;line-height:1.8">说明：该面板不再展示实时群聊，这里设置的条目按顺序显示（页面最多显示 12 条）；内容为空的条目不保存。未设置任何条目时，面板显示「点击注册后查看详细消息吧」。</div>' +
        '</div>' +
      '</div>' +

      '<div class="panel">' +
        '<div class="panel-h">' +
          '<h2>注册邀请码</h2>' +
          '<div class="grow"></div>' +
          '<label class="adm-check"><input type="checkbox" id="ivRequired"> 注册必须填写邀请码</label>' +
          '<button class="admin-btn primary" type="button" data-act="save-invite-required">保存开关</button>' +
          '<button class="admin-btn" type="button" data-act="load-invites">重新加载</button>' +
        '</div>' +
        '<div class="panel-b">' +
          '<div class="adm-toolbar" style="margin-bottom:10px">' +
            '<span style="font-size:12px;font-weight:600;color:var(--adm-muted)">新建邀请码</span>' +
            '<input class="adm-input sm auto" id="ivCode" placeholder="留空自动生成" style="width:180px">' +
            '<input class="adm-input sm auto" id="ivMax" type="number" min="0" max="100000" value="1" style="width:100px" title="最大使用次数">' +
            '<span class="adm-hint">次（0 = 不限）</span>' +
            '<input class="adm-input sm auto" id="ivNote" placeholder="备注（选填）" style="width:180px">' +
            '<button class="admin-btn sm" type="button" data-act="random-invite">随机</button>' +
            '<button class="admin-btn primary sm" type="button" data-act="create-invite">添加</button>' +
          '</div>' +
          '<div class="adm-form-msg err" id="ivWarn" style="display:none"></div>' +
          '<div id="ivList"></div>' +
          '<div class="adm-form-msg" id="ivMsg" role="status" aria-live="polite"></div>' +
          '<div class="adm-hint" style="margin-top:8px;line-height:1.8">说明：开启「注册必须填写邀请码」后，新用户注册时必须填写一个「未停用且未用尽」的邀请码；已登录用户不受影响。邀请码不区分大小写；最大使用次数填 0 表示不限次数。用完或停用后，该码立即失效（已用它注册的账号不受影响）。</div>' +
        '</div>' +
      '</div>' +
    '</div>';

  /* 弹窗挂在 body 下（.admin-page 带动画 transform，会改变 fixed 定位基准） */
  var MODALS_HTML =
    '<div class="adm-modal adm-as-sheet" id="mUserSheet"><div class="adm-modal-card" role="dialog" aria-modal="true" aria-label="用户详情与操作">' +
      '<div class="adm-modal-h">用户详情与操作<span class="grow"></span><button class="adm-x" type="button" data-close aria-label="关闭">×</button></div>' +
      '<div class="adm-modal-b" id="userSheetBody"></div></div></div>' +

      /* 新建用户 */
      '<div class="adm-modal" id="mCreate">' +
        '<div class="adm-modal-card">' +
          '<div class="adm-modal-h"><span>新建用户</span><span class="grow"></span><button class="adm-x" type="button" data-close>×</button></div>' +
          '<div class="adm-modal-b">' +
            '<div class="adm-field"><label for="cUser">用户名</label><input class="adm-input" id="cUser" placeholder="2-20 位"></div>' +
            '<div class="adm-field"><label for="cPass">密码</label><input class="adm-input" id="cPass" placeholder="至少 6 位"></div>' +
            '<div class="adm-field"><label for="cMail">邮箱（选填）</label><input class="adm-input" id="cMail" placeholder="you@example.com"></div>' +
            '<div class="adm-field"><label class="adm-check"><input type="checkbox" id="cAdmin"> 设为管理员</label></div>' +
            '<div class="adm-form-msg err" id="cMsg"></div>' +
          '</div>' +
          '<div class="adm-modal-f">' +
            '<button class="admin-btn" type="button" data-close>取消</button>' +
            '<button class="admin-btn primary" type="button" data-act="create-user">创建</button>' +
          '</div>' +
        '</div>' +
      '</div>' +

      /* 重置密码 */
      '<div class="adm-modal" id="mReset">' +
        '<div class="adm-modal-card">' +
          '<div class="adm-modal-h"><span>重置密码</span><span class="grow"></span><button class="adm-x" type="button" data-close>×</button></div>' +
          '<div class="adm-modal-b">' +
            '<div class="adm-field"><label for="rUser">用户</label><input class="adm-input" id="rUser" readonly style="background:var(--adm-card-2);color:var(--adm-muted)"></div>' +
            '<div class="adm-field"><label for="rPass">新密码</label><input class="adm-input" id="rPass" placeholder="至少 6 位"></div>' +
            '<div class="adm-form-msg err" id="rMsg"></div>' +
          '</div>' +
          '<div class="adm-modal-f">' +
            '<button class="admin-btn" type="button" data-close>取消</button>' +
            '<button class="admin-btn primary" type="button" data-act="reset-pwd">确认重置</button>' +
          '</div>' +
        '</div>' +
      '</div>' +

      /* 修改昵称 */
      '<div class="adm-modal" id="mNick">' +
        '<div class="adm-modal-card">' +
          '<div class="adm-modal-h"><span>修改昵称</span><span class="grow"></span><button class="adm-x" type="button" data-close>×</button></div>' +
          '<div class="adm-modal-b">' +
            '<div class="adm-field"><label for="nUser">用户</label><input class="adm-input" id="nUser" readonly style="background:var(--adm-card-2);color:var(--adm-muted)"></div>' +
            '<div class="adm-field"><label for="nNick">昵称</label><input class="adm-input" id="nNick" placeholder="输入新昵称，最多 20 字" maxlength="20"></div>' +
            '<div class="adm-form-msg err" id="nMsg"></div>' +
          '</div>' +
          '<div class="adm-modal-f">' +
            '<button class="admin-btn" type="button" data-close>取消</button>' +
            '<button class="admin-btn primary" type="button" data-act="save-nick">保存</button>' +
          '</div>' +
        '</div>' +
      '</div>' +

      /* 修改头衔 */
      '<div class="adm-modal" id="mTitle">' +
        '<div class="adm-modal-card">' +
          '<div class="adm-modal-h"><span>修改头衔</span><span class="grow"></span><button class="adm-x" type="button" data-close>×</button></div>' +
          '<div class="adm-modal-b">' +
            '<div class="adm-field"><label for="tUser">用户</label><input class="adm-input" id="tUser" readonly style="background:var(--adm-card-2);color:var(--adm-muted)"></div>' +
            '<div class="adm-field"><label for="tTitle">头衔（最多 8 个字，留空清除）</label><input class="adm-input" id="tTitle" maxlength="8" placeholder="例如：摸鱼大王"></div>' +
            '<div class="adm-field"><label for="tColor">头衔颜色</label><select class="adm-select" id="tColor">' +
              '<option value="purple">紫</option><option value="blue">蓝</option><option value="pink">粉</option>' +
              '<option value="green">绿</option><option value="amber">橙</option><option value="red">红</option>' +
            '</select></div>' +
            '<div class="adm-form-msg err" id="tMsg"></div>' +
          '</div>' +
          '<div class="adm-modal-f">' +
            '<button class="admin-btn" type="button" data-close>取消</button>' +
            '<button class="admin-btn primary" type="button" data-act="save-title">保存</button>' +
          '</div>' +
        '</div>' +
      '</div>' +

      /* 修改用户名 */
      '<div class="adm-modal" id="mUname">' +
        '<div class="adm-modal-card">' +
          '<div class="adm-modal-h"><span>修改用户名</span><span class="grow"></span><button class="adm-x" type="button" data-close>×</button></div>' +
          '<div class="adm-modal-b">' +
            '<div class="adm-field"><label for="uuUser">当前用户名</label><input class="adm-input" id="uuUser" readonly style="background:var(--adm-card-2);color:var(--adm-muted)"></div>' +
            '<div class="adm-field"><label for="uuName">新用户名</label><input class="adm-input" id="uuName" placeholder="2-20 位（中文/字母/数字/下划线）" maxlength="20"></div>' +
            '<div class="adm-form-msg err" id="uuMsg"></div>' +
          '</div>' +
          '<div class="adm-modal-f">' +
            '<button class="admin-btn" type="button" data-close>取消</button>' +
            '<button class="admin-btn primary" type="button" data-act="save-uname">保存</button>' +
          '</div>' +
        '</div>' +
      '</div>' +

      /* 修改积分 */
      '<div class="adm-modal" id="mPoints">' +
        '<div class="adm-modal-card">' +
          '<div class="adm-modal-h"><span>修改积分</span><span class="grow"></span><button class="adm-x" type="button" data-close>×</button></div>' +
          '<div class="adm-modal-b">' +
            '<div class="adm-field"><label for="pUser">用户</label><input class="adm-input" id="pUser" readonly style="background:var(--adm-card-2);color:var(--adm-muted)"></div>' +
            '<div class="adm-field"><label for="pNow">当前积分</label><input class="adm-input" id="pNow" readonly style="background:var(--adm-card-2);color:var(--adm-muted)"></div>' +
            '<div class="adm-field"><label for="pDelta">变动数量（正数增加 / 负数扣减）</label><input class="adm-input" id="pDelta" type="number" step="1" placeholder="例如 100 或 -50"></div>' +
            '<div class="adm-field"><label for="pRemark">备注（可选，会写入该用户的积分明细）</label><input class="adm-input" id="pRemark" placeholder="例如 活动奖励 / 违规扣减" maxlength="50"></div>' +
            '<div class="adm-form-msg err" id="pMsg"></div>' +
          '</div>' +
          '<div class="adm-modal-f">' +
            '<button class="admin-btn" type="button" data-close>取消</button>' +
            '<button class="admin-btn primary" type="button" id="pSaveBtn" data-act="save-points">保存</button>' +
          '</div>' +
        '</div>' +
      '</div>' +

      /* 修改经验 */
      '<div class="adm-modal" id="mExp">' +
        '<div class="adm-modal-card">' +
          '<div class="adm-modal-h"><span>修改经验</span><span class="grow"></span><button class="adm-x" type="button" data-close>×</button></div>' +
          '<div class="adm-modal-b">' +
            '<div class="adm-field"><label for="eUser">用户</label><input class="adm-input" id="eUser" readonly style="background:var(--adm-card-2);color:var(--adm-muted)"></div>' +
            '<div class="adm-field"><label for="eNow">当前经验 / 等级</label><input class="adm-input" id="eNow" readonly style="background:var(--adm-card-2);color:var(--adm-muted)"></div>' +
            '<div class="adm-field"><label for="eDelta">变动数量（正数增加 / 负数扣减）</label><input class="adm-input" id="eDelta" type="number" step="1" placeholder="例如 100 或 -50"></div>' +
            '<div class="adm-field"><label for="eRemark">备注（可选，会写入该用户的经验明细）</label><input class="adm-input" id="eRemark" placeholder="例如 活动奖励 / 违规扣减" maxlength="50"></div>' +
            '<div class="adm-form-msg err" id="eMsg"></div>' +
          '</div>' +
          '<div class="adm-modal-f">' +
            '<button class="admin-btn" type="button" data-close>取消</button>' +
            '<button class="admin-btn primary" type="button" id="eSaveBtn" data-act="save-exp">保存</button>' +
          '</div>' +
        '</div>' +
      '</div>';

  /* ---------------- 页面注册 ---------------- */
  A.page('users', {
    eyebrow: 'Operations',
    title: '用户管理',
    sub: '管理注册用户、封禁、邀请码、推送配置与私聊记录',
    render: function (root) {
      gen++;
      editor = null; editorStart = null;
      A.watchDraft(function () {
        return editor && editor.isConnected && editor.classList.contains('on') && fields(editor) !== editorStart;
      });
      USERS = [];
      CONVS = [];
      PUSH_USERS = [];
      PRESET = [];
      INVITES = [];
      resetTarget = nickTarget = unameTarget = pointsTarget = expTarget = titleTarget = null;

      root.innerHTML = PAGE_HTML;
      var oldModals = document.getElementById('usersModals');
      if (oldModals && oldModals.parentNode) oldModals.parentNode.removeChild(oldModals);
      var modals = document.createElement('div');
      modals.id = 'usersModals';
      modals.innerHTML = MODALS_HTML;
      document.body.appendChild(modals);

      A.setHeader({
        actions: '<span class="admin-live"><i></i>每 15 秒自动刷新</span>' +
          '<button class="admin-btn" id="usersRefreshBtn" type="button">' + A.icon('refresh') + '刷新</button>'
      });

      var page = $('usersPage');
      page.addEventListener('click', onClick);
      page.addEventListener('input', onInput);
      page.addEventListener('change', onChange);
      modals.addEventListener('click', onClick);
      $('filter').addEventListener('input', renderTable);
      $('usersRefreshBtn').addEventListener('click', loadUsers);

      function onKey(e) {
        if (e.key !== 'Escape') return;
        if (document.querySelector('#admModalRoot .adm-modal.on')) return;
        var open = modals.querySelectorAll('.adm-modal.on');
        if (open.length) open[open.length - 1].classList.remove('on');
      }
      document.addEventListener('keydown', onKey);
      var timer = setInterval(function () {
        if (!document.hidden) loadUsers();
      }, 15000);
      A.onCleanup(function () {
        document.removeEventListener('keydown', onKey);
        clearInterval(timer);
        if (modals.parentNode) modals.parentNode.removeChild(modals);
      });

      loadUsers();
      loadConvs();
      loadPush();
      loadPreset();
      loadInvites();
    }
  });
})();
