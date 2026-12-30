/* 管理后台 · 抽卡管理 */
(function () {
  'use strict';
  var A = window.Admin, $ = A.$;
  function esc(s) { return A.esc(s); }

  var RARITY_CN = { normal: '普通', premium: '精品', rare: '稀有', limited: '限定五星' };
  var KIND_CN = { points: '积分', exp: '经验', physical: '实物' };

  var POOLS = [], PRIZES = [], CURPOOL = 0, EDITPRIZE = null;
  var kwTimer = null, prizeRead = 0, editPool = 0;

  function msg(id, t, err) {
    var el = $(id);
    if (!el) return;
    el.textContent = t || '';
    el.className = 'adm-form-msg ' + (err ? 'err' : 'ok');
  }
  function cMsg(t, err) { msg('cMsg', t, err); }

  function imgUrl(v) {
    var s = String(v || '');
    return /^\/uploads\/[A-Za-z0-9._\/-]+$/.test(s) ? s : '';
  }
  function pct(v) { return Math.round(v * 100 * 1000) / 1000; }

  function setSwitch(id, on) {
    var el = $(id);
    if (!el) return;
    el.classList.toggle('on', !!on);
    el.setAttribute('aria-checked', on ? 'true' : 'false');
  }
  function isSwitchOn(id) {
    var el = $(id);
    return !!(el && el.classList.contains('on'));
  }
  function openModal(id) { $(id).classList.add('on'); }
  function closeModal(id) { $(id).classList.remove('on'); }

  function findById(arr, id) {
    for (var i = 0; i < arr.length; i++) {
      if (arr[i].id === id) return arr[i];
    }
    return null;
  }

  function rarityBadge(rarity, label) {
    var map = { normal: 'gray', premium: '', rare: 'amber', limited: 'red' };
    var cls = Object.prototype.hasOwnProperty.call(map, rarity) ? map[rarity] : 'gray';
    return '<span class="badge ' + cls + '">' + esc(label || RARITY_CN[rarity] || rarity || '') + '</span>';
  }

  /* ---------- 概率配置 ---------- */
  async function loadConfig() {
    try {
      var d = await A.api('/api/admin/gacha-config');
      var c = d.config || {}, f5 = c.fiveStar || {}, f4 = c.fourStar || {};
      setSwitch('cEnabled', !!c.enabled);
      $('f5base').value = (f5.base != null ? pct(f5.base) : 0.6);
      $('f5soft').value = f5.softStart || 74;
      $('f5step').value = (f5.step != null ? pct(f5.step) : 6);
      $('f5hard').value = f5.hard || 90;
      $('f4base').value = (f4.base != null ? pct(f4.base) : 5.1);
      $('f4hard').value = f4.hard || 10;
      $('limRate').value = Math.round((c.limitedRate != null ? c.limitedRate : 0.5) * 100);
    } catch (e) {
      A.toast((e && e.message) || '加载失败', 'err');
    }
  }

  async function saveConfig() {
    var body = {
      enabled: isSwitchOn('cEnabled'),
      fiveStar: {
        base: Number($('f5base').value) / 100,
        softStart: Number($('f5soft').value),
        step: Number($('f5step').value) / 100,
        hard: Number($('f5hard').value)
      },
      fourStar: {
        base: Number($('f4base').value) / 100,
        hard: Number($('f4hard').value)
      },
      limitedRate: Number($('limRate').value) / 100
    };
    if (body.fiveStar.softStart > body.fiveStar.hard) {
      cMsg('软保底起始抽数不能大于硬保底抽数', true);
      return;
    }
    var btn = $('cSaveBtn');
    btn.disabled = true;
    try {
      await A.api('/api/admin/gacha-config', A.jsonBody(body));
      cMsg('✅ 已保存');
      A.toast('概率配置已保存', 'ok');
      loadConfig();
    } catch (e) {
      cMsg('保存失败：' + ((e && e.message) || '未知错误'), true);
    } finally {
      btn.disabled = false;
    }
  }

  /* ---------- 卡池 ---------- */
  async function loadPools() {
    try {
      var d = await A.api('/api/admin/gacha-pools');
      POOLS = d.pools || [];
      renderPools();
      var opts = POOLS.map(function (p) {
        return '<option value="' + esc(p.id) + '">' + esc(p.name) + '</option>';
      }).join('');
      $('pPool').innerHTML = opts || '<option value="">（暂无卡池）</option>';
      $('lPool').innerHTML = '<option value="">全部卡池</option>' + opts;
      var exists = POOLS.some(function (p) { return p.id === CURPOOL; });
      if (!CURPOOL || !exists) CURPOOL = POOLS[0] ? POOLS[0].id : 0;
      $('pPool').value = String(CURPOOL);
      loadPrizes();
    } catch (e) {
      A.toast((e && e.message) || '加载失败', 'err');
    }
  }

  function renderPools() {
    var body = $('poolBody');
    if (!POOLS.length) {
      body.innerHTML = '<tr><td colspan="6" class="empty">还没有卡池</td></tr>';
      return;
    }
    body.innerHTML = POOLS.map(function (p) {
      return '<tr>' +
        '<td><b>' + esc(p.name) + '</b></td>' +
        '<td class="num"><b style="color:var(--adm-amber)">' + esc(p.cost1) + '</b></td>' +
        '<td class="num"><b style="color:var(--adm-amber)">' + esc(p.cost10) + '</b></td>' +
        '<td class="num">' + esc(p.prizeCount != null ? p.prizeCount : 0) + '</td>' +
        '<td>' + (p.active ? '<span class="badge green">启用</span>' : '<span class="badge gray">停用</span>') + '</td>' +
        '<td><div class="adm-toolbar" style="gap:6px">' +
          '<button type="button" class="admin-btn sm" data-act="edit-pool" data-id="' + esc(p.id) + '">编辑</button>' +
          '<button type="button" class="admin-btn sm" data-act="toggle-pool" data-id="' + esc(p.id) + '">' + (p.active ? '停用' : '启用') + '</button>' +
        '</div></td>' +
      '</tr>';
    }).join('');
  }

  function openPool(id) {
    var p = id ? findById(POOLS, id) : null;
    $('poolTitle').textContent = p ? '编辑卡池' : '新增卡池';
    $('poolId').value = p ? p.id : '';
    $('poolName').value = p ? p.name : '';
    $('poolC1').value = p ? p.cost1 : '';
    $('poolC10').value = p ? p.cost10 : '';
    $('poolActiveWrap').style.display = p ? '' : 'none';
    setSwitch('poolActive', p ? !!p.active : true);
    $('poolMsg').textContent = '';
    $('poolMsg').className = 'adm-form-msg';
    openModal('mPool');
  }

  async function savePool() {
    var id = $('poolId').value;
    var name = $('poolName').value.trim();
    if (!name) { msg('poolMsg', '请填写卡池名称', true); return; }
    var c1 = Number($('poolC1').value), c10 = Number($('poolC10').value);
    if (!Number.isInteger(c1) || c1 < 0 || !Number.isInteger(c10) || c10 < 0) {
      msg('poolMsg', '价格需为非负整数', true);
      return;
    }
    var btn = $('poolSaveBtn');
    btn.disabled = true;
    var body = id
      ? { id: Number(id), name: name, cost1: c1, cost10: c10, active: isSwitchOn('poolActive') }
      : { name: name, cost1: c1, cost10: c10 };
    try {
      await A.api('/api/admin/gacha-pools' + (id ? '/update' : ''), A.jsonBody(body));
      A.toast(id ? '卡池已更新' : '已新增卡池', 'ok');
      closeModal('mPool');
      loadPools();
    } catch (e) {
      msg('poolMsg', (e && e.message) || '保存失败', true);
    } finally {
      btn.disabled = false;
    }
  }

  async function togglePool(id) {
    var p = findById(POOLS, id);
    if (!p) return;
    try {
      await A.api('/api/admin/gacha-pools/update', A.jsonBody({ id: id, active: !p.active }));
      A.toast(p.active ? '已停用' : '已启用', 'ok');
      loadPools();
    } catch (e) {
      A.toast((e && e.message) || '操作失败', 'err');
    }
  }

  /* ---------- 奖品 ---------- */
  async function loadPrizes() {
    var seq = ++prizeRead, body = $('prizeBody');
    if (!body || !$('pPool')) return;
    var pool = Number($('pPool').value) || 0;
    CURPOOL = pool;
    PRIZES = [];
    $('prizeAddBtn').disabled = !pool;
    body.innerHTML = '<tr><td colspan="8" class="empty">' + (pool ? '正在加载本卡池奖品…' : '先新建卡池，再添加奖品') + '</td></tr>';
    if (!pool) return;
    try {
      var d = await A.api('/api/admin/gacha-prizes?poolId=' + pool);
      if (seq !== prizeRead || !body.isConnected || CURPOOL !== pool) return;
      PRIZES = d.prizes || [];
      renderPrizes();
    } catch (e) {
      if (seq !== prizeRead || !body.isConnected) return;
      body.innerHTML = '<tr><td colspan="8" class="empty">奖品加载失败，请点刷新重试。</td></tr>';
      A.toast((e && e.message) || '加载失败', 'err');
    }
  }

  function prizeLabel(p) {
    if (p.kind === 'points') return p.value + ' 积分';
    if (p.kind === 'exp') return p.value + ' 经验';
    return p.name || '实物奖品';
  }

  function renderPrizes() {
    var body = $('prizeBody');
    if (!PRIZES.length) {
      body.innerHTML = '<tr><td colspan="8" class="empty">该卡池还没有奖品，点右上角「＋ 新增奖品」</td></tr>';
      return;
    }
    body.innerHTML = PRIZES.map(function (p) {
      var u = imgUrl(p.image);
      var thumb = u
        ? '<img src="' + esc(u) + '" alt="" style="width:44px;height:44px;border-radius:10px;object-fit:cover;border:1px solid var(--adm-line);display:block;background:var(--adm-card-2)">'
        : '<div style="width:44px;height:44px;border-radius:10px;border:1px dashed var(--adm-line);display:flex;align-items:center;justify-content:center;font-size:17px;background:var(--adm-card-2)">' + (p.kind === 'exp' ? '✨' : (p.kind === 'points' ? '💎' : '🎁')) + '</div>';
      var stock = p.kind === 'physical'
        ? (p.stock === -1 ? '<span class="badge gray">不限</span>' : esc(p.stock))
        : '<span class="adm-mono">—</span>';
      return '<tr>' +
        '<td>' + thumb + '</td>' +
        '<td>' + esc(KIND_CN[p.kind] || p.kind) + '</td>' +
        '<td>' + rarityBadge(p.rarity, p.rarityName || '') + '</td>' +
        '<td><b>' + esc(prizeLabel(p)) + '</b>' + (p.description ? '<div class="adm-mono">' + esc(p.description) + '</div>' : '') + '</td>' +
        '<td>' + stock + '</td>' +
        '<td class="num">' + esc(p.weight) + '</td>' +
        '<td>' + (p.active ? '<span class="badge green">上架</span>' : '<span class="badge gray">已下架</span>') + '</td>' +
        '<td><div class="adm-toolbar" style="gap:6px">' +
          '<button type="button" class="admin-btn sm" data-act="edit-prize" data-id="' + esc(p.id) + '">编辑</button>' +
          (p.active ? '<button type="button" class="admin-btn sm danger" data-act="del-prize" data-id="' + esc(p.id) + '">下架</button>' : '') +
        '</div></td>' +
      '</tr>';
    }).join('');
  }

  function togglePrizeFields() {
    var kind = $('prKind').value;
    $('prValueWrap').style.display = kind === 'physical' ? 'none' : '';
    $('prPhysicalWrap').style.display = kind === 'physical' ? '' : 'none';
  }

  function openPrize(id) {
    var p = id ? findById(PRIZES, id) : null;
    if (!CURPOOL || (id && (!p || Number(p.poolId) !== CURPOOL))) return;
    EDITPRIZE = p || null;
    editPool = CURPOOL;
    $('prActiveWrap').style.display = p ? '' : 'none';
    $('prActive').checked = !p || !!p.active;
    $('prizeTitle').textContent = p ? '编辑奖品' : '新增奖品';
    $('prizeId').value = p ? p.id : '';
    $('prKind').value = p ? p.kind : 'points';
    $('prRarity').value = p ? p.rarity : 'normal';
    $('prValue').value = p && p.kind !== 'physical' ? p.value : '';
    $('prName').value = p ? (p.name || '') : '';
    $('prDesc').value = p ? (p.description || '') : '';
    $('prStock').value = p ? p.stock : '';
    $('prWeight').value = p ? p.weight : 1;
    $('prFile').value = '';
    $('prImgHint').textContent = p && p.image
      ? '当前已有图片，选择新文件将替换；不选则保留原图。'
      : '支持 png/jpg/gif/webp/bmp，≤2MB。';
    $('prizeMsg').textContent = '';
    $('prizeMsg').className = 'adm-form-msg';
    togglePrizeFields();
    openModal('mPrize');
  }

  async function savePrize() {
    var id = $('prizeId').value;
    var kind = $('prKind').value, rarity = $('prRarity').value;
    var fd = new FormData();
    if (id) fd.append('id', id);
    fd.append('poolId', String(editPool));
    fd.append('kind', kind);
    fd.append('rarity', rarity);
    fd.append('weight', String(Number($('prWeight').value) || 1));
    if (kind === 'physical') {
      var name = $('prName').value.trim();
      if (!name) { msg('prizeMsg', '实物奖品请填写奖品名', true); return; }
      fd.append('name', name);
      fd.append('description', $('prDesc').value.trim());
      var stock = Number($('prStock').value);
      fd.append('stock', String(Number.isInteger(stock) ? stock : -1));
      fd.append('value', '0');
      var f = $('prFile').files[0];
      if (f) fd.append('file', f);
    } else {
      var v = Number($('prValue').value);
      if (!Number.isInteger(v) || v <= 0) { msg('prizeMsg', '请填写大于 0 的数量', true); return; }
      fd.append('value', String(v));
      fd.append('stock', '-1');
      fd.append('name', '');
      fd.append('description', '');
    }
    if (id) fd.append('active', $('prActive').checked ? '1' : '0');
    var btn = $('prizeSaveBtn');
    btn.disabled = true;
    try {
      await A.api('/api/admin/gacha-prizes' + (id ? '/update' : ''), { method: 'POST', body: fd });
      A.toast(id ? '已更新奖品' : '已新增奖品', 'ok');
      closeModal('mPrize');
      loadPools();
    } catch (e) {
      msg('prizeMsg', (e && e.message) || '保存失败', true);
    } finally {
      btn.disabled = false;
    }
  }

  async function delPrize(id) {
    var p = findById(PRIZES, id);
    var ok = await A.confirm(
      '确定下架奖品「' + prizeLabel(p || {}) + '」？\n\n下架后不再参与抽卡（不会删除数据，抽卡记录仍可追溯）。',
      { title: '下架奖品', okText: '下架', cancelText: '取消', danger: true }
    );
    if (!ok) return;
    try {
      await A.api('/api/admin/gacha-prizes/' + id, { method: 'DELETE' });
      A.toast('已下架', 'ok');
      loadPools();
    } catch (e) {
      A.toast((e && e.message) || '下架失败', 'err');
    }
  }

  /* ---------- 抽卡记录 ---------- */
  async function loadLogs() {
    var q = new URLSearchParams();
    if ($('lPool').value) q.set('poolId', $('lPool').value);
    if ($('lRarity').value) q.set('rarity', $('lRarity').value);
    if ($('lKind').value) q.set('kind', $('lKind').value);
    var kw = $('lKw').value.trim();
    if (kw) q.set('keyword', kw);
    q.set('limit', '200');
    try {
      var d = await A.api('/api/admin/gacha-logs?' + q.toString());
      $('logStats').textContent = '记录 ' + (d.total != null ? d.total : 0) + ' 条 · 稀有及以上 ' +
        (d.rareTotal != null ? d.rareTotal : 0) + ' · 限定 ' + (d.limitedTotal != null ? d.limitedTotal : 0);
      var logs = d.logs || [];
      if (!logs.length) {
        $('logBody').innerHTML = '<tr><td colspan="6" class="empty">没有匹配的记录</td></tr>';
        return;
      }
      $('logBody').innerHTML = logs.map(function (l) {
        var prize = l.kind === 'physical'
          ? (l.name || '实物')
          : (l.kind === 'points' ? l.value + ' 积分' : l.value + ' 经验');
        return '<tr>' +
          '<td><span class="adm-mono">' + esc(A.fmtTime(l.createdAt)) + '</span></td>' +
          '<td>' + esc(l.username) + (l.nickname ? '<div class="adm-mono">' + esc(l.nickname) + '</div>' : '') + '</td>' +
          '<td>' + esc(l.poolName || '—') + '</td>' +
          '<td>' + rarityBadge(l.rarity, l.rarityName || '') + '</td>' +
          '<td><b>' + esc(prize) + '</b>' + (l.isLimited ? ' <span class="badge red">限定</span>' : '') + '</td>' +
          '<td class="num">' + (l.pullNo ? esc(l.pullNo) : '<span class="adm-mono">—</span>') + '</td>' +
        '</tr>';
      }).join('');
    } catch (e) {
      A.toast((e && e.message) || '加载失败', 'err');
    }
  }

  /* ---------- 弹窗 / 事件 ---------- */
  function bindModal(id) {
    var m = $(id);
    m.addEventListener('click', function (e) {
      var closeBtn = e.target.closest ? e.target.closest('[data-close]') : null;
      if (e.target === m || closeBtn) closeModal(id);
    });
  }
  function onKey(e) {
    if (e.key === 'Escape') {
      closeModal('mPool');
      closeModal('mPrize');
    }
  }

  var PAGE_HTML = [
    '<section class="panel">',
      '<div class="panel-h">',
        '<h2>概率 / 保底配置</h2>',
        '<span class="sub">稀有 · 精品 · 限定</span>',
        '<div class="grow"></div>',
        '<button type="button" class="adm-switch" id="cEnabled" role="switch" aria-checked="false" aria-label="启用抽卡"></button>',
        '<span class="adm-hint" style="font-weight:600">启用抽卡</span>',
        '<button type="button" class="admin-btn" id="cReloadBtn">' + A.icon('refresh') + '重新加载</button>',
        '<button type="button" class="admin-btn primary" id="cSaveBtn">' + A.icon('check') + '保存配置</button>',
      '</div>',
      '<div class="panel-b">',
        '<div class="adm-form-grid">',
          '<div class="adm-field" style="margin-bottom:0"><label for="f5base">稀有基础概率（%）</label><input class="adm-input" type="number" id="f5base" step="0.001" min="0" max="100"></div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="f5soft">软保底起始抽数</label><input class="adm-input" type="number" id="f5soft" step="1" min="1"></div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="f5step">软保底每抽递增（%）</label><input class="adm-input" type="number" id="f5step" step="0.1" min="0" max="100"></div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="f5hard">硬保底抽数（必出）</label><input class="adm-input" type="number" id="f5hard" step="1" min="1"></div>',
        '</div>',
        '<div class="adm-form-grid" style="margin-top:13px">',
          '<div class="adm-field" style="margin-bottom:0"><label for="f4base">精品基础概率（%）</label><input class="adm-input" type="number" id="f4base" step="0.001" min="0" max="100"></div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="f4hard">精品保底抽数（必出，紫色以上）</label><input class="adm-input" type="number" id="f4hard" step="1" min="1"></div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="limRate">限定概率（%）</label><input class="adm-input" type="number" id="limRate" step="1" min="0" max="100"></div>',
        '</div>',
        '<div class="adm-form-msg" id="cMsg"></div>',
        '<div class="adm-hint">说明：稀有概率 = 基础概率；从「软保底起始抽数」起每抽 +递增%，到「硬保底抽数」必出；出稀有后计数归零。精品按基础概率，到保底抽数必出（保证每十抽至少一个紫色以上）。限定概率=命中稀有时直接出「限定五星」的概率，未命中则歪到「稀有」档；歪过一次后，下次稀有必为限定（大保底）。保底按「用户 × 卡池」永久累计。</div>',
      '</div>',
    '</section>',

    '<section class="panel">',
      '<div class="panel-h">',
        '<h2>卡池</h2>',
        '<span class="sub">单抽 / 十连消耗与启停</span>',
        '<div class="grow"></div>',
        '<button type="button" class="admin-btn" id="poolRefreshBtn">' + A.icon('refresh') + '刷新</button>',
        '<button type="button" class="admin-btn primary" id="poolAddBtn">' + A.icon('plus') + '新增卡池</button>',
      '</div>',
      '<div class="panel-b flush">',
        '<div class="adm-table-wrap">',
          '<table class="adm-table">',
            '<thead><tr><th>卡池</th><th>单抽（积分）</th><th>十连（积分）</th><th>奖品数</th><th>状态</th><th>操作</th></tr></thead>',
            '<tbody id="poolBody"><tr><td colspan="6" class="empty">加载中…</td></tr></tbody>',
          '</table>',
        '</div>',
      '</div>',
    '</section>',

    '<section class="panel">',
      '<div class="panel-h">',
        '<h2>奖品</h2>',
        '<select class="adm-select auto" id="pPool" aria-label="选择卡池" style="min-width:150px"></select>',
        '<div class="grow"></div>',
        '<button type="button" class="admin-btn" id="prizeRefreshBtn">' + A.icon('refresh') + '刷新</button>',
        '<button type="button" class="admin-btn primary" id="prizeAddBtn">' + A.icon('plus') + '新增奖品</button>',
      '</div>',
      '<div class="panel-b flush">',
        '<div class="adm-table-wrap">',
          '<table class="adm-table">',
            '<thead><tr><th>图片</th><th>类型</th><th>稀有度</th><th>奖品 / 数量</th><th>库存</th><th>权重</th><th>状态</th><th>操作</th></tr></thead>',
            '<tbody id="prizeBody"><tr><td colspan="8" class="empty">加载中…</td></tr></tbody>',
          '</table>',
        '</div>',
      '</div>',
    '</section>',

    '<section class="panel">',
      '<div class="panel-h">',
        '<h2>抽卡记录</h2>',
        '<span class="sub" id="logStats"></span>',
        '<div class="grow"></div>',
        '<select class="adm-select auto" id="lPool" aria-label="卡池筛选" style="min-width:130px"></select>',
        '<select class="adm-select auto" id="lRarity" aria-label="稀有度筛选">',
          '<option value="">全部稀有度</option><option value="normal">普通</option><option value="premium">精品</option>',
          '<option value="rare">稀有</option><option value="limited">限定五星</option>',
        '</select>',
        '<select class="adm-select auto" id="lKind" aria-label="类型筛选">',
          '<option value="">全部类型</option><option value="points">积分</option><option value="exp">经验</option><option value="physical">实物</option>',
        '</select>',
        '<input class="adm-input auto" id="lKw" placeholder="搜索用户/奖品…" style="width:170px" aria-label="搜索用户或奖品">',
        '<button type="button" class="admin-btn" id="logRefreshBtn">' + A.icon('refresh') + '刷新</button>',
      '</div>',
      '<div class="panel-b flush">',
        '<div class="adm-table-wrap">',
          '<table class="adm-table">',
            '<thead><tr><th>时间</th><th>用户</th><th>卡池</th><th>稀有度</th><th>奖品</th><th>第几抽</th></tr></thead>',
            '<tbody id="logBody"><tr><td colspan="6" class="empty">加载中…</td></tr></tbody>',
          '</table>',
        '</div>',
      '</div>',
    '</section>',

    /* 卡池编辑 */
    '<div class="adm-modal" id="mPool">',
      '<div class="adm-modal-card">',
        '<div class="adm-modal-h"><span id="poolTitle">新增卡池</span><span class="grow"></span><button class="adm-x" type="button" data-close="mPool" aria-label="关闭">×</button></div>',
        '<div class="adm-modal-b">',
          '<input type="hidden" id="poolId">',
          '<div class="adm-field"><label for="poolName">卡池名称</label><input class="adm-input" id="poolName" maxlength="30" placeholder="例如 新手池"></div>',
          '<div class="adm-field"><label for="poolC1">单抽消耗（积分）</label><input class="adm-input" type="number" id="poolC1" min="0" step="1" placeholder="例如 3"></div>',
          '<div class="adm-field"><label for="poolC10">十连消耗（积分）</label><input class="adm-input" type="number" id="poolC10" min="0" step="1" placeholder="例如 30"></div>',
          '<div class="adm-field" id="poolActiveWrap" style="display:none">',
            '<label>状态</label>',
            '<div class="adm-check" style="gap:9px"><button type="button" class="adm-switch" id="poolActive" role="switch" aria-checked="false"></button><span>启用该卡池</span></div>',
          '</div>',
          '<div class="adm-form-msg" id="poolMsg"></div>',
        '</div>',
        '<div class="adm-modal-f">',
          '<button type="button" class="admin-btn" data-close="mPool">取消</button>',
          '<button type="button" class="admin-btn primary" id="poolSaveBtn">保存</button>',
        '</div>',
      '</div>',
    '</div>',

    /* 奖品编辑 */
    '<div class="adm-modal" id="mPrize">',
      '<div class="adm-modal-card lg">',
        '<div class="adm-modal-h"><span id="prizeTitle">新增奖品</span><span class="grow"></span><button class="adm-x" type="button" data-close="mPrize" aria-label="关闭">×</button></div>',
        '<div class="adm-modal-b">',
          '<input type="hidden" id="prizeId">',
          '<div class="adm-form-grid">',
            '<div class="adm-field" style="margin-bottom:0"><label for="prKind">类型</label>',
              '<select class="adm-select" id="prKind">',
                '<option value="points">积分（填数量）</option>',
                '<option value="exp">经验（填数量）</option>',
                '<option value="physical">实物（填名称/图片/描述/库存）</option>',
              '</select>',
            '</div>',
            '<div class="adm-field" style="margin-bottom:0"><label for="prRarity">稀有度</label>',
              '<select class="adm-select" id="prRarity">',
                '<option value="normal">普通</option><option value="premium">精品</option>',
                '<option value="rare">稀有</option><option value="limited">限定五星</option>',
              '</select>',
            '</div>',
          '</div>',
          '<div class="adm-field" id="prValueWrap" style="margin-top:13px"><label for="prValue">数量（积分 / 经验）</label>',
            '<input class="adm-input" type="number" id="prValue" min="1" step="1" placeholder="例如 100"></div>',
          '<div id="prPhysicalWrap" style="margin-top:13px">',
            '<div class="adm-field"><label for="prName">奖品名</label><input class="adm-input" id="prName" maxlength="60" placeholder="例如 限定手办 / 京东卡"></div>',
            '<div class="adm-field"><label for="prDesc">奖品描述</label><textarea class="adm-textarea" id="prDesc" rows="3" placeholder="奖品说明，中奖后用户可在「我的订单」查看"></textarea></div>',
            '<div class="adm-field"><label for="prFile">奖品图片（≤2MB）</label><input class="adm-input" type="file" id="prFile" accept="image/*" style="padding:7px 10px">',
              '<div class="adm-hint" id="prImgHint" style="margin-top:6px"></div></div>',
            '<div class="adm-field"><label for="prStock">库存（-1 = 不限；设为具体数字则抽完即止）</label>',
              '<input class="adm-input" type="number" id="prStock" step="1" placeholder="例如 10，填 -1 不限"></div>',
          '</div>',
          '<div class="adm-field" style="margin-top:13px"><label for="prWeight">权重（同稀有度内的相对概率，默认 1）</label>',
            '<input class="adm-input" type="number" id="prWeight" min="1" step="1" placeholder="1"></div>',
          '<label class="adm-check" id="prActiveWrap"><input type="checkbox" id="prActive"> 上架奖品（参与对应卡池抽取）</label>',
          '<div class="adm-form-msg" id="prizeMsg"></div>',
        '</div>',
        '<div class="adm-modal-f">',
          '<button type="button" class="admin-btn" data-close="mPrize">取消</button>',
          '<button type="button" class="admin-btn primary" id="prizeSaveBtn">保存</button>',
        '</div>',
      '</div>',
    '</div>'
  ].join('');

  A.page('gacha', {
    eyebrow: 'Community',
    title: '抽卡管理',
    sub: '概率与保底、卡池、奖品与抽卡记录',
    render: function (root) {
      root.innerHTML = PAGE_HTML;

      POOLS = [];
      PRIZES = [];
      CURPOOL = 0;
      EDITPRIZE = null;
      kwTimer = null;

      /* 概率配置 */
      $('cEnabled').addEventListener('click', function () {
        setSwitch('cEnabled', !isSwitchOn('cEnabled'));
      });
      $('cReloadBtn').addEventListener('click', loadConfig);
      $('cSaveBtn').addEventListener('click', saveConfig);

      /* 卡池 */
      $('poolRefreshBtn').addEventListener('click', loadPools);
      $('poolAddBtn').addEventListener('click', function () { openPool(0); });
      $('poolActive').addEventListener('click', function () {
        setSwitch('poolActive', !isSwitchOn('poolActive'));
      });
      $('poolSaveBtn').addEventListener('click', savePool);
      $('poolBody').addEventListener('click', function (e) {
        var b = e.target.closest ? e.target.closest('button[data-act]') : null;
        if (!b) return;
        var id = Number(b.getAttribute('data-id'));
        var act = b.getAttribute('data-act');
        if (act === 'edit-pool') openPool(id);
        else if (act === 'toggle-pool') togglePool(id);
      });

      /* 奖品 */
      $('pPool').addEventListener('change', loadPrizes);
      $('prizeRefreshBtn').addEventListener('click', loadPrizes);
      $('prizeAddBtn').addEventListener('click', function () { openPrize(0); });
      $('prKind').addEventListener('change', togglePrizeFields);
      $('prizeSaveBtn').addEventListener('click', savePrize);
      $('prizeBody').addEventListener('click', function (e) {
        var b = e.target.closest ? e.target.closest('button[data-act]') : null;
        if (!b) return;
        var id = Number(b.getAttribute('data-id'));
        var act = b.getAttribute('data-act');
        if (act === 'edit-prize') openPrize(id);
        else if (act === 'del-prize') delPrize(id);
      });

      /* 抽卡记录 */
      $('lPool').addEventListener('change', loadLogs);
      $('lRarity').addEventListener('change', loadLogs);
      $('lKind').addEventListener('change', loadLogs);
      $('logRefreshBtn').addEventListener('click', loadLogs);
      $('lKw').addEventListener('input', function () {
        clearTimeout(kwTimer);
        kwTimer = setTimeout(loadLogs, 250);
      });

      /* 弹窗 */
      bindModal('mPool');
      bindModal('mPrize');
      document.addEventListener('keydown', onKey);
      A.onCleanup(function () {
        prizeRead++; clearTimeout(kwTimer);
        document.removeEventListener('keydown', onKey);
      });

      loadConfig();
      loadPools().then(loadLogs);
    }
  });
})();
