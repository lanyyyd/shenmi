/* 管理后台 · 等级管理 */
(function () {
  'use strict';
  var A = window.Admin, $ = A.$;
  var CFG = null, SRC = [], LUSERS = [], expTarget = null, page = null, modals = [];

  function esc(s) { return A.esc(s); }
  function isInt(v) { return typeof v === 'number' && isFinite(v) && Math.floor(v) === v; }
  function errMsg(e, fallback) { return (e && e.message) ? e.message : (fallback || '操作失败'); }
  function findById(list, id) {
    for (var i = 0; i < list.length; i++) {
      if (String(list[i].id) === String(id)) return list[i];
    }
    return null;
  }
  function setMsg(id, t, err) {
    var el = $(id);
    if (!el) return;
    el.textContent = t || '';
    el.className = 'adm-form-msg' + (t ? (err ? ' err' : ' ok') : '');
  }
  function openModal(id) { var el = $(id); if (el) el.classList.add('on'); }
  function closeModal(id) { var el = $(id); if (el) el.classList.remove('on'); }
  function onKey(e) {
    if (e.key !== 'Escape') return;
    var mr = $('admModalRoot');
    if (mr) {
      var openList = mr.querySelectorAll('.adm-modal.on');
      for (var i = 0; i < openList.length; i++) {
        if (modals.indexOf(openList[i]) < 0) return; // 有 confirm / prompt 弹窗打开时交给它处理
      }
    }
    for (var j = modals.length - 1; j >= 0; j--) {
      if (modals[j].classList.contains('on')) { modals[j].classList.remove('on'); return; }
    }
  }

  function handleAct(btn) {
    if (btn.getAttribute('data-act') === 'edit-exp') openExp(btn.getAttribute('data-id'));
  }

  var PAGE_HTML = [
    '<div id="levelPage">',

      '<section class="kpi-grid fixed-4">',
        '<div class="kpi">',
          '<div class="k-top"><span class="k-icon">' + A.icon('award') + '</span><span class="k-label">等级系统</span></div>',
          '<div class="k-value" id="kEnabled">—</div>',
          '<div class="k-sub">等级与经验发放总开关</div>',
        '</div>',
        '<div class="kpi">',
          '<div class="k-top"><span class="k-icon teal">' + A.icon('users') + '</span><span class="k-label">已有经验用户</span></div>',
          '<div class="k-value" id="kUsers">—</div>',
          '<div class="k-sub" id="kUsersSub">当前显示 — 人</div>',
        '</div>',
        '<div class="kpi">',
          '<div class="k-top"><span class="k-icon amber">' + A.icon('star') + '</span><span class="k-label">最高等级</span></div>',
          '<div class="k-value" id="kMaxLv">—</div>',
          '<div class="k-sub">徽章支持 Lv0–Lv6</div>',
        '</div>',
        '<div class="kpi">',
          '<div class="k-top"><span class="k-icon green">' + A.icon('sparkles') + '</span><span class="k-label">平均经验</span></div>',
          '<div class="k-value" id="kAvgExp">—</div>',
          '<div class="k-sub">按已加载用户计算</div>',
        '</div>',
      '</section>',

      '<section class="panel">',
        '<div class="panel-h">',
          '<h2>等级配置</h2><span class="sub" id="cfgSub"></span>',
          '<div class="grow"></div>',
          '<label class="adm-check"><input type="checkbox" id="cEnabled">启用等级/经验</label>',
          '<button class="admin-btn" id="cReloadBtn" type="button">' + A.icon('refresh') + '重新加载</button>',
          '<button class="admin-btn primary" id="cSaveBtn" type="button">保存配置</button>',
        '</div>',
        '<div class="panel-b">',
          '<div class="adm-field">',
            '<label>等级阈值（升到该等级所需的累计经验；Lv0 固定为 0）</label>',
            '<div class="adm-form-grid" id="thBox" style="grid-template-columns:repeat(auto-fit,minmax(130px,1fr))"><div class="adm-loading">加载中…</div></div>',
            '<div class="adm-hint" style="margin-top:8px">阈值必须为递增的非负整数。现有徽章图支持 Lv0–Lv6 共 7 档，请保持 7 个阈值。</div>',
          '</div>',
          '<div class="adm-form-msg" id="cMsg"></div>',
        '</div>',
        '<div class="panel-h" style="border-top:1px solid var(--adm-line)"><h2>经验来源与每日上限</h2></div>',
        '<div class="panel-b flush">',
          '<div class="adm-table-wrap">',
            '<table class="adm-table">',
              '<thead><tr><th>来源</th><th>启用</th><th>单位经验</th><th>每日经验上限</th><th>每日次数上限</th><th>其他</th></tr></thead>',
              '<tbody id="srcBody"><tr><td colspan="6" class="empty">加载中…</td></tr></tbody>',
            '</table>',
          '</div>',
        '</div>',
        '<div class="panel-b" style="padding-top:12px">',
          '<div class="adm-hint">说明：每日上限填 0 表示不限。群聊/私聊按「每日经验上限」封顶；兑换默认按「每日次数上限」封顶（各平台可自行调整）。签到可设「连签 N 天 ×倍率」加成。</div>',
        '</div>',
      '</section>',

      '<section class="panel">',
        '<div class="panel-h">',
          '<h2>老用户经验折算初始化</h2>',
          '<span class="badge gray" id="initInfo">尚未执行过折算初始化</span>',
          '<div class="grow"></div>',
          '<button class="admin-btn" id="initPreviewBtn" type="button">预览</button>',
          '<button class="admin-btn primary" id="initRunBtn" type="button">执行折算</button>',
        '</div>',
        '<div class="panel-b">',
          '<div class="adm-hint">折算规则：注册天数×2（≤300）+ 发言数（≤800）+ 签到次数×10 + 现有积分×1。仅对「尚无经验记录」的用户发放，可重复执行且不会重复发放；执行后用户经验明细会记一条「老用户折算」。</div>',
          '<div id="initList" style="margin-top:12px"></div>',
        '</div>',
      '</section>',

      '<section class="panel">',
        '<div class="panel-h">',
          '<h2>用户经验 / 等级</h2><span class="sub" id="uCount"></span>',
          '<div class="grow"></div>',
          '<input class="adm-input auto" id="uFilter" placeholder="搜索用户名/昵称…" style="width:200px">',
          '<button class="admin-btn" id="uReloadBtn" type="button">' + A.icon('refresh') + '刷新</button>',
        '</div>',
        '<div class="panel-b flush">',
          '<div class="adm-table-wrap">',
            '<table class="adm-table">',
              '<thead><tr><th>用户名</th><th>昵称</th><th>经验</th><th>等级</th><th>操作</th></tr></thead>',
              '<tbody id="uBody"><tr><td colspan="5" class="empty">加载中…</td></tr></tbody>',
            '</table>',
          '</div>',
        '</div>',
      '</section>',

      /* 修改经验 */
      '<div class="adm-modal" id="mExp">',
        '<div class="adm-modal-card">',
          '<div class="adm-modal-h"><span>修改经验</span><span class="grow"></span><button class="adm-x" type="button" data-close>×</button></div>',
          '<div class="adm-modal-b">',
            '<div class="adm-field"><label for="eUser">用户</label><input class="adm-input" id="eUser" readonly></div>',
            '<div class="adm-field"><label for="eNow">当前经验 / 等级</label><input class="adm-input" id="eNow" readonly></div>',
            '<div class="adm-field"><label for="eDelta">变动数量（正数增加 / 负数扣减）</label>',
              '<input class="adm-input" id="eDelta" type="number" step="1" placeholder="例如 100 或 -50"></div>',
            '<div class="adm-field"><label for="eRemark">备注（可选，会写入该用户的经验明细）</label>',
              '<input class="adm-input" id="eRemark" placeholder="例如 活动奖励 / 违规扣减" maxlength="50"></div>',
            '<div class="adm-form-msg" id="eMsg"></div>',
          '</div>',
          '<div class="adm-modal-f">',
            '<button class="admin-btn" type="button" data-close>取消</button>',
            '<button class="admin-btn primary" id="eSaveBtn" type="button">保存</button>',
          '</div>',
        '</div>',
      '</div>',

    '</div>'
  ].join('');

  /* ---------- 配置 ---------- */
  async function loadConfig() {
    try {
      var d = await A.api('/api/admin/level-config');
      if (!$('thBox')) return;
      CFG = d.config || {};
      SRC = d.sources || [];
      $('cEnabled').checked = !!CFG.enabled;
      $('kEnabled').textContent = CFG.enabled ? '启用' : '未启用';
      renderThresholds(CFG.thresholds || []);
      renderSources(SRC);
      $('cfgSub').textContent = '阈值 ' + (CFG.thresholds || []).length + ' 档 · 来源 ' + SRC.length + ' 项';
      $('initInfo').textContent = d.initAt ? ('上次初始化：' + A.fmtTime(d.initAt)) : '尚未执行过折算初始化';
    } catch (e) {
      A.toast(errMsg(e, '加载失败'), 'err');
    }
  }

  function renderThresholds(th) {
    var box = $('thBox');
    if (!th.length) { box.innerHTML = '<div class="empty-state" style="grid-column:1/-1">暂无等级阈值配置</div>'; return; }
    box.innerHTML = th.map(function (v, i) {
      return '<div class="adm-field" style="margin-bottom:0">' +
        '<label>Lv' + i + ' 所需经验</label>' +
        '<input class="adm-input thv" type="number" min="0" step="1" value="' + esc(v) + '"' + (i === 0 ? ' readonly' : '') + '>' +
        '</div>';
    }).join('');
  }

  function extraFields(s) {
    if (s.key === 'daily_login') {
      return '<label class="adm-check"><input type="checkbox" class="s-once" data-k="' + esc(s.key) + '"' + (s.oncePerDay ? ' checked' : '') + '> 每天只发 1 次</label>';
    }
    if (s.key === 'signin') {
      return '<label class="adm-check" style="gap:5px;flex-wrap:wrap">连签≥' +
        '<input class="adm-input sm s-sd" type="number" min="0" step="1" data-k="' + esc(s.key) + '" value="' + esc(s.streakDays || 0) + '" style="width:58px"> 天 × ' +
        '<input class="adm-input sm s-sm" type="number" min="1" step="0.1" data-k="' + esc(s.key) + '" value="' + esc(s.streakMultiplier || 1) + '" style="width:66px">' +
        '</label>';
    }
    return '<span class="adm-hint">—</span>';
  }

  function renderSources(list) {
    var box = $('srcBody');
    if (!list.length) { box.innerHTML = '<tr><td colspan="6" class="empty">暂无经验来源配置</td></tr>'; return; }
    box.innerHTML = list.map(function (s) {
      return '<tr>' +
        '<td><b>' + esc(s.name) + '</b><div class="adm-mono" style="color:var(--adm-hint)">' + esc(s.key) + '</div></td>' +
        '<td><input type="checkbox" class="s-en" data-k="' + esc(s.key) + '"' + (s.enabled ? ' checked' : '') + ' style="width:16px;height:16px;accent-color:var(--adm-primary);cursor:pointer"></td>' +
        '<td><input class="adm-input sm s-exp" type="number" min="0" step="1" data-k="' + esc(s.key) + '" value="' + esc(s.exp == null ? '' : s.exp) + '" style="width:92px"></td>' +
        '<td><input class="adm-input sm s-cap" type="number" min="0" step="1" data-k="' + esc(s.key) + '" value="' + esc(s.dailyCap || 0) + '" style="width:92px" title="0 = 不限"></td>' +
        '<td><input class="adm-input sm s-ccap" type="number" min="0" step="1" data-k="' + esc(s.key) + '" value="' + esc(s.dailyCountCap || 0) + '" style="width:92px" title="0 = 不限"></td>' +
        '<td>' + extraFields(s) + '</td>' +
        '</tr>';
    }).join('');
  }

  async function saveConfig() {
    var th = A.qsa('.thv', page).map(function (i) { return Number(i.value); });
    var bad = th.length < 2 || th[0] !== 0;
    for (var i = 0; !bad && i < th.length; i++) {
      if (!isInt(th[i]) || th[i] < 0 || (i > 0 && th[i] <= th[i - 1])) bad = true;
    }
    if (bad) {
      setMsg('cMsg', '阈值需为不重复递增的非负整数，且第 1 档固定为 0', true);
      return;
    }

    var sources = {};
    SRC.forEach(function (s) {
      var q = function (sel) { return page.querySelector(sel + '[data-k="' + s.key + '"]'); };
      var en = q('.s-en'), ex = q('.s-exp'), cap = q('.s-cap'), ccap = q('.s-ccap');
      var once = q('.s-once'), sd = q('.s-sd'), sMul = q('.s-sm');
      var spec = {
        enabled: en ? en.checked : !!s.enabled,
        exp: ex ? (Number(ex.value) || 0) : s.exp,
        dailyCap: cap ? (Number(cap.value) || 0) : 0,
        dailyCountCap: ccap ? (Number(ccap.value) || 0) : 0
      };
      if (once) spec.oncePerDay = once.checked;
      if (sd) spec.streakDays = Number(sd.value) || 0;
      if (sMul) spec.streakMultiplier = Number(sMul.value) || 1;
      sources[s.key] = spec;
    });

    var body = { enabled: $('cEnabled').checked, thresholds: th, sources: sources };
    var btn = $('cSaveBtn');
    btn.disabled = true;
    try {
      await A.api('/api/admin/level-config', A.jsonBody(body));
      setMsg('cMsg', '✅ 已保存', false);
      A.toast('等级配置已保存', 'ok');
      loadConfig();
    } catch (e) {
      setMsg('cMsg', '保存失败：' + errMsg(e, '未知错误'), true);
    } finally {
      btn.disabled = false;
    }
  }

  /* ---------- 老用户折算 ---------- */
  async function previewInit() {
    try {
      var d = await A.api('/api/admin/level-init', A.jsonBody({ preview: true }));
      if (!$('initList')) return;
      renderInitPreview(d.users || [], d.count || 0, true);
    } catch (e) {
      A.toast(errMsg(e, '预览失败'), 'err');
    }
  }

  async function runInit() {
    var pre;
    try {
      pre = await A.api('/api/admin/level-init', A.jsonBody({ preview: true }));
    } catch (e) {
      A.toast(errMsg(e, '预览失败'), 'err');
      return;
    }
    var n = (pre && pre.count) || 0;
    if (!n) {
      A.toast('没有需要折算的用户（都已初始化）');
      return;
    }
    var ok = await A.confirm('将对 ' + n + ' 个尚未有经验记录的用户执行折算初始化，写入后不会重复发放。\n\n确定执行？',
      { title: '执行折算初始化', okText: '确定执行', danger: true });
    if (!ok) return;
    try {
      var d = await A.api('/api/admin/level-init', A.jsonBody({}));
      if (!$('uBody')) return;
      A.toast('已初始化 ' + (d.applied || 0) + ' 个用户', 'ok');
      renderInitPreview(d.users || [], d.applied || 0, false);
      loadConfig();
      loadLevelUsers();
    } catch (e) {
      A.toast(errMsg(e, '执行失败'), 'err');
    }
  }

  function renderInitPreview(users, count, isPreview) {
    var box = $('initList');
    if (!users.length) {
      box.innerHTML = '<div class="empty-state" style="padding:18px 0">没有需要折算的用户（都已初始化）</div>';
      return;
    }
    box.innerHTML = '<div class="adm-hint" style="margin-bottom:6px">' + (isPreview ? '预览' : '本次已初始化') + '：' + esc(count) + ' 人</div>' +
      users.slice(0, 300).map(function (u) {
        return '<div style="display:flex;gap:12px;padding:8px 0;border-bottom:1px solid var(--adm-line-2);font-size:12.5px;flex-wrap:wrap;align-items:center">' +
          '<div style="min-width:120px;font-weight:700">' + esc(u.username) + '</div>' +
          '<div class="adm-mono" style="color:var(--adm-muted)">注册' + esc(u.regDays) + '天(+' + esc(u.regExp) + ') · 发言' + esc(u.msgCount) + '(+' + esc(u.msgExp) + ') · 签到' + esc(u.signinCount) + '次(+' + esc(u.signinExp) + ') · 积分' + esc(u.points) + '(+' + esc(u.pointsExp) + ')</div>' +
          '<div style="margin-left:auto;font-weight:700;color:var(--adm-green)">= ' + esc(u.exp) + ' 经验 · Lv' + esc(u.level) + '</div>' +
          '</div>';
      }).join('');
  }

  /* ---------- 用户经验列表 ---------- */
  async function loadLevelUsers() {
    try {
      var d = await A.api('/api/admin/level-users?limit=500');
      if (!$('uBody')) return;
      LUSERS = d.users || [];
      renderLevelUsers();
    } catch (e) {
      A.toast(errMsg(e, '加载失败'), 'err');
      if ($('uBody') && !LUSERS.length) $('uBody').innerHTML = '<tr><td colspan="5" class="empty">加载失败</td></tr>';
    }
  }

  function renderLevelUsers() {
    var kw = ($('uFilter').value || '').trim().toLowerCase();
    var list = LUSERS.filter(function (u) {
      if (!kw) return true;
      return String(u.username || '').toLowerCase().indexOf(kw) >= 0 ||
        String(u.nickname || '').toLowerCase().indexOf(kw) >= 0;
    });

    var totalExp = 0, maxLv = 0;
    LUSERS.forEach(function (u) {
      totalExp += Number(u.exp) || 0;
      var l = Math.max(0, Math.min(6, Number(u.level) || 0));
      if (l > maxLv) maxLv = l;
    });
    $('kUsers').textContent = String(LUSERS.length);
    $('kUsersSub').textContent = '当前显示 ' + list.length + ' 人';
    $('kMaxLv').textContent = LUSERS.length ? ('Lv' + maxLv) : '—';
    $('kAvgExp').textContent = LUSERS.length ? String(Math.round(totalExp / LUSERS.length)) : '—';
    $('uCount').textContent = '共 ' + LUSERS.length + ' 人';

    var box = $('uBody');
    if (!list.length) {
      box.innerHTML = '<tr><td colspan="5" class="empty">没有匹配的用户</td></tr>';
      return;
    }
    box.innerHTML = list.map(function (u) {
      var lv = Math.max(0, Math.min(6, Number(u.level) || 0));
      return '<tr>' +
        '<td><b>' + esc(u.username) + '</b>' + (u.isAdmin ? ' <span class="badge">管理员</span>' : '') + (u.active ? '' : ' <span class="badge red">已停用</span>') + '</td>' +
        '<td><span class="adm-mono" style="color:var(--adm-muted)">' + esc(u.nickname || '—') + '</span></td>' +
        '<td><b style="color:var(--adm-green)">' + esc(u.exp) + '</b></td>' +
        '<td><img src="/img/level/lv' + lv + '.svg" alt="" style="height:16px;width:auto;vertical-align:middle;margin-right:5px">Lv' + lv + '</td>' +
        '<td><button class="admin-btn sm" type="button" data-act="edit-exp" data-id="' + esc(u.id) + '">改经验</button></td>' +
        '</tr>';
    }).join('');
  }

  /* ---------- 改经验 ---------- */
  function openExp(id) {
    var u = findById(LUSERS, id);
    if (!u) return;
    expTarget = u.id;
    $('eUser').value = u.username + (u.nickname ? '（' + u.nickname + '）' : '');
    $('eNow').value = '经验 ' + (u.exp == null ? 0 : u.exp) + ' · Lv' + (u.level == null ? 0 : u.level);
    $('eDelta').value = '';
    $('eRemark').value = '';
    setMsg('eMsg', '', false);
    openModal('mExp');
  }

  async function saveExp() {
    var v = $('eDelta').value.trim();
    var delta = Number(v);
    if (!v || !isInt(delta) || delta === 0) {
      setMsg('eMsg', '请填写非 0 整数（正数增加、负数扣减）', true);
      return;
    }
    var btn = $('eSaveBtn');
    btn.disabled = true;
    try {
      var d = await A.api('/api/admin/level-exp', A.jsonBody({ userId: expTarget, delta: delta, remark: $('eRemark').value.trim() }));
      A.toast('已调整 ' + (delta > 0 ? '+' : '') + delta + '，当前经验 ' + (d.exp == null ? '—' : d.exp) + '（Lv' + (d.level == null ? '—' : d.level) + '）', 'ok');
      closeModal('mExp');
      loadLevelUsers();
    } catch (e) {
      setMsg('eMsg', errMsg(e, '保存失败'), true);
    } finally {
      btn.disabled = false;
    }
  }

  /* ---------- 事件绑定 ---------- */
  function bind() {
    $('cSaveBtn').addEventListener('click', saveConfig);
    $('cReloadBtn').addEventListener('click', loadConfig);
    $('initPreviewBtn').addEventListener('click', previewInit);
    $('initRunBtn').addEventListener('click', runInit);
    $('uReloadBtn').addEventListener('click', loadLevelUsers);
    $('uFilter').addEventListener('input', renderLevelUsers);
    $('eSaveBtn').addEventListener('click', saveExp);
    $('levelRefreshBtn').addEventListener('click', function () {
      loadConfig();
      loadLevelUsers();
    });

    page.addEventListener('click', function (e) {
      var btn = e.target.closest('[data-act]');
      if (!btn || !page.contains(btn)) return;
      handleAct(btn);
    });

    modals.forEach(function (m) {
      m.addEventListener('click', function (e) {
        if (e.target === m || (e.target.closest && e.target.closest('[data-close]'))) { m.classList.remove('on'); return; }
        var btn = e.target.closest ? e.target.closest('[data-act]') : null;
        if (btn) handleAct(btn);
      });
    });

    document.addEventListener('keydown', onKey);
    A.onCleanup(function () {
      document.removeEventListener('keydown', onKey);
      for (var i = 0; i < modals.length; i++) {
        if (modals[i].parentNode) modals[i].parentNode.removeChild(modals[i]);
      }
      modals = [];
    });
  }

  A.page('level', {
    eyebrow: 'Community',
    title: '等级管理',
    sub: '等级阈值、经验来源、老用户折算与用户经验调整',
    render: function (root) {
      root.innerHTML = PAGE_HTML;
      page = $('levelPage');
      modals = A.qsa('.adm-modal', page);
      var mr = $('admModalRoot');
      if (mr) {
        for (var i = 0; i < modals.length; i++) mr.appendChild(modals[i]);
      }
      A.setHeader({
        actions: '<button class="admin-btn" id="levelRefreshBtn" type="button">' + A.icon('refresh') + '刷新全部</button>'
      });
      bind();
      loadConfig();
      loadLevelUsers();
    }
  });
})();
