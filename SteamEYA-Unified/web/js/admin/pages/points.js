/* 管理后台 · 积分管理 */
(function () {
  'use strict';
  var A = window.Admin, $ = A.$;
  var ITEMS = [], ORDERS = [], page = null, modals = [];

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
    var act = btn.getAttribute('data-act');
    if (act === 'edit-item') openItem(btn.getAttribute('data-id'));
    else if (act === 'del-item') deleteItem(btn.getAttribute('data-id'));
    else if (act === 'fulfill') openFulfill(btn.getAttribute('data-id'));
    else if (act === 'del-file') delOrderFile(btn.getAttribute('data-fid'), btn.getAttribute('data-oid'));
  }

  var PAGE_HTML = [
    '<div id="pointsPage">',

      '<section class="kpi-grid fixed-4">',
        '<div class="kpi">',
          '<div class="k-top"><span class="k-icon amber">' + A.icon('star') + '</span><span class="k-label">积分商品</span></div>',
          '<div class="k-value" id="kItems">—</div>',
          '<div class="k-sub" id="kItemsSub">共 — 个</div>',
        '</div>',
        '<div class="kpi">',
          '<div class="k-top"><span class="k-icon teal">' + A.icon('clock') + '</span><span class="k-label">每日签到</span></div>',
          '<div class="k-value" id="kSignin">—</div>',
          '<div class="k-sub">随机积分区间</div>',
        '</div>',
        '<div class="kpi">',
          '<div class="k-top"><span class="k-icon red">' + A.icon('gift') + '</span><span class="k-label">待兑现订单</span></div>',
          '<div class="k-value" id="kPending">—</div>',
          '<div class="k-sub" id="kPendingSub">共 — 笔订单</div>',
        '</div>',
        '<div class="kpi">',
          '<div class="k-top"><span class="k-icon green">' + A.icon('check') + '</span><span class="k-label">已兑现订单</span></div>',
          '<div class="k-value" id="kIssued">—</div>',
          '<div class="k-sub">当前列表内</div>',
        '</div>',
      '</section>',

      '<section class="panel">',
        '<div class="panel-h">',
          '<h2>每日签到设置</h2><span class="sub">随机积分区间</span>',
          '<div class="grow"></div>',
          '<button class="admin-btn" id="sReloadBtn" type="button">重新加载</button>',
          '<button class="admin-btn primary" id="sBtn" type="button">保存</button>',
        '</div>',
        '<div class="panel-b">',
          '<div class="adm-form-grid">',
            '<div class="adm-field"><label for="sMin">最小积分</label>',
              '<input class="adm-input" type="number" id="sMin" min="0" step="1" placeholder="例如 1"></div>',
            '<div class="adm-field"><label for="sMax">最大积分</label>',
              '<input class="adm-input" type="number" id="sMax" min="0" step="1" placeholder="例如 10"></div>',
          '</div>',
          '<div class="adm-form-msg" id="sMsg"></div>',
          '<div class="adm-hint">说明：用户每日签到时，随机获得 [最小积分, 最大积分] 区间内的积分。</div>',
        '</div>',
      '</section>',

      '<section class="panel">',
        '<div class="panel-h">',
          '<h2>积分商品</h2><span class="sub" id="itemCount"></span>',
          '<div class="grow"></div>',
          '<button class="admin-btn" id="itemsReloadBtn" type="button">' + A.icon('refresh') + '刷新</button>',
          '<button class="admin-btn primary" id="itemAddBtn" type="button">' + A.icon('plus') + '新增商品</button>',
        '</div>',
        '<div class="panel-b flush">',
          '<div class="adm-table-wrap">',
            '<table class="adm-table">',
              '<thead><tr><th>图片</th><th>商品名</th><th>描述</th><th>积分价格</th><th>库存</th><th>状态</th><th>操作</th></tr></thead>',
              '<tbody id="itemBody"><tr><td colspan="7" class="empty">加载中…</td></tr></tbody>',
            '</table>',
          '</div>',
        '</div>',
      '</section>',

      '<section class="panel">',
        '<div class="panel-h">',
          '<h2>兑换订单</h2>',
          '<span class="badge amber" id="oPending">待兑现 0</span>',
          '<div class="grow"></div>',
          '<select class="adm-select auto" id="oStatus">',
            '<option value="">全部状态</option>',
            '<option value="redeemed">待兑现</option>',
            '<option value="issued">已兑现</option>',
          '</select>',
          '<input class="adm-input auto" id="oKeyword" placeholder="搜索用户/商品…" style="width:190px">',
          '<button class="admin-btn" id="ordersReloadBtn" type="button">' + A.icon('refresh') + '刷新</button>',
        '</div>',
        '<div class="panel-b flush">',
          '<div class="adm-table-wrap">',
            '<table class="adm-table">',
              '<thead><tr><th>订单</th><th>用户</th><th>商品</th><th>花费积分</th><th>兑换时间</th><th>状态</th><th>兑现内容</th><th>操作</th></tr></thead>',
              '<tbody id="oBody"><tr><td colspan="8" class="empty">加载中…</td></tr></tbody>',
            '</table>',
          '</div>',
        '</div>',
      '</section>',

      /* 新增 / 编辑商品 */
      '<div class="adm-modal" id="mItem">',
        '<div class="adm-modal-card">',
          '<div class="adm-modal-h"><span id="itemTitle">新增商品</span><span class="grow"></span><button class="adm-x" type="button" data-close>×</button></div>',
          '<div class="adm-modal-b">',
            '<input type="hidden" id="itemId">',
            '<div class="adm-field"><label for="itemName">商品名</label>',
              '<input class="adm-input" id="itemName" placeholder="商品名称" maxlength="60"></div>',
            '<div class="adm-field"><label for="itemDesc">商品描述</label>',
              '<textarea class="adm-textarea" id="itemDesc" rows="3" placeholder="商品描述（选填）"></textarea></div>',
            '<div class="adm-form-grid">',
              '<div class="adm-field"><label for="itemPrice">积分价格</label>',
                '<input class="adm-input" type="number" id="itemPrice" min="0" step="1" placeholder="例如 100"></div>',
              '<div class="adm-field"><label for="itemStock">库存（-1 = 不限量）</label>',
                '<input class="adm-input" type="number" id="itemStock" step="1" placeholder="例如 10，填 -1 表示不限量"></div>',
            '</div>',
            '<label class="adm-check" id="itemActiveWrap"><input type="checkbox" id="itemActive"> 上架商品（允许用户兑换）</label>',
            '<div class="adm-field"><label for="itemFile">商品图片（可选）</label>',
              '<input class="adm-input" type="file" id="itemFile" accept="image/*" style="padding:7px 10px">',
              '<div class="adm-hint" id="itemImgHint"></div></div>',
            '<div class="adm-form-msg" id="itemMsg"></div>',
          '</div>',
          '<div class="adm-modal-f">',
            '<button class="admin-btn" type="button" data-close>取消</button>',
            '<button class="admin-btn primary" id="itemSaveBtn" type="button">保存</button>',
          '</div>',
        '</div>',
      '</div>',

      /* 兑现订单（文字 + 图片/视频，随订单下发给用户） */
      '<div class="adm-modal" id="mFulfill">',
        '<div class="adm-modal-card lg">',
          '<div class="adm-modal-h"><span id="fTitle">订单兑现</span><span class="grow"></span><button class="adm-x" type="button" data-close>×</button></div>',
          '<div class="adm-modal-b">',
            '<input type="hidden" id="fId">',
            '<div class="adm-note" id="fInfo" style="margin-bottom:12px"></div>',
            '<div class="adm-field"><label for="fText">文字说明（用户可在「我的订单」查看）</label>',
              '<textarea class="adm-textarea" id="fText" rows="4" placeholder="例如：已按订单发放，激活码 XXXX-XXXX；或填写领取方式、联系方式等"></textarea></div>',
            '<div class="adm-field"><label for="fFiles">图片 / 视频（可多选，单个 ≤ 50MB，可多次追加）</label>',
              '<input class="adm-input" type="file" id="fFiles" accept="image/*,video/*" multiple style="padding:7px 10px"></div>',
            '<div id="fExisting" style="margin-bottom:8px"></div>',
            '<div class="adm-form-msg" id="fMsg"></div>',
          '</div>',
          '<div class="adm-modal-f">',
            '<button class="admin-btn" type="button" data-close>取消</button>',
            '<button class="admin-btn primary" id="fSaveBtn" type="button">确定并标记已兑现</button>',
          '</div>',
        '</div>',
      '</div>',

    '</div>'
  ].join('');

  /* ---------- 每日签到设置 ---------- */
  async function loadSigninConfig() {
    try {
      var d = await A.api('/api/admin/signin-config');
      if (!$('sMin')) return;
      $('sMin').value = (d.min == null ? '' : d.min);
      $('sMax').value = (d.max == null ? '' : d.max);
      $('kSignin').textContent = (d.min == null || d.max == null) ? '—' : (d.min + ' ~ ' + d.max);
    } catch (e) {
      A.toast(errMsg(e, '加载失败'), 'err');
    }
  }

  async function saveSigninConfig() {
    var min = Number($('sMin').value), max = Number($('sMax').value);
    if (!isInt(min) || !isInt(max) || min < 0 || max < 0) {
      setMsg('sMsg', '请填写非负整数积分', true);
      return;
    }
    if (min > max) {
      setMsg('sMsg', '最小积分不能大于最大积分', true);
      return;
    }
    var btn = $('sBtn');
    btn.disabled = true;
    try {
      var d = await A.api('/api/admin/signin-config', A.jsonBody({ min: min, max: max }));
      setMsg('sMsg', '✅ 已保存：' + (d.min == null ? min : d.min) + ' ~ ' + (d.max == null ? max : d.max), false);
      A.toast('签到设置已保存', 'ok');
      loadSigninConfig();
    } catch (e) {
      setMsg('sMsg', '保存失败：' + errMsg(e, '未知错误'), true);
      A.toast('保存失败', 'err');
    } finally {
      btn.disabled = false;
    }
  }

  /* ---------- 积分商品 ---------- */
  async function loadItems() {
    try {
      var d = await A.api('/api/admin/point-items');
      if (!$('itemBody')) return;
      ITEMS = d.items || [];
      renderItems();
    } catch (e) {
      A.toast(errMsg(e, '加载失败'), 'err');
      if ($('itemBody') && !ITEMS.length) $('itemBody').innerHTML = '<tr><td colspan="7" class="empty">加载失败</td></tr>';
    }
  }

  function renderItems() {
    var active = 0;
    ITEMS.forEach(function (x) { if (x.active) active++; });
    $('kItems').textContent = String(ITEMS.length);
    $('kItemsSub').textContent = '上架 ' + active + ' 个';
    $('itemCount').textContent = '共 ' + ITEMS.length + ' 个';

    var box = $('itemBody');
    if (!ITEMS.length) {
      box.innerHTML = '<tr><td colspan="7" class="empty">还没有添加积分商品</td></tr>';
      return;
    }
    box.innerHTML = ITEMS.map(function (x) {
      var img = x.image
        ? '<img src="' + esc(x.image) + '" alt="" style="width:48px;height:48px;border-radius:10px;object-fit:cover;border:1px solid var(--adm-line);background:var(--adm-card-2);display:block">'
        : '<span style="width:48px;height:48px;border-radius:10px;border:1px dashed var(--adm-line);display:flex;align-items:center;justify-content:center;font-size:10.5px;color:var(--adm-hint);background:var(--adm-card-2)">无图</span>';
      var stock = x.stock === -1 ? '<span class="badge gray">不限量</span>' : esc(x.stock);
      var st = x.active ? '<span class="badge green">上架</span>' : '<span class="badge gray">已下架</span>';
      var acts = '<button class="admin-btn sm" type="button" data-act="edit-item" data-id="' + esc(x.id) + '">编辑</button>' +
        (x.active ? '<button class="admin-btn sm danger" type="button" data-act="del-item" data-id="' + esc(x.id) + '">下架</button>' : '');
      return '<tr>' +
        '<td>' + img + '</td>' +
        '<td><b>' + esc(x.name) + '</b></td>' +
        '<td><span style="color:var(--adm-muted)">' + esc(x.description || '—') + '</span></td>' +
        '<td><b style="color:var(--adm-primary)">' + esc(x.price) + '</b></td>' +
        '<td>' + stock + '</td>' +
        '<td>' + st + '</td>' +
        '<td><div class="adm-toolbar" style="gap:6px">' + acts + '</div></td>' +
        '</tr>';
    }).join('');
  }

  function openItem(id) {
    var it = id ? findById(ITEMS, id) : null;
    $('itemTitle').textContent = it ? '编辑商品' : '新增商品';
    $('itemId').value = it ? it.id : '';
    $('itemName').value = it ? (it.name || '') : '';
    $('itemDesc').value = it ? (it.description || '') : '';
    $('itemPrice').value = it ? it.price : '';
    $('itemStock').value = it ? it.stock : '';
    $('itemActiveWrap').style.display = it ? '' : 'none';
    $('itemActive').checked = !it || !!it.active;
    $('itemFile').value = '';
    $('itemImgHint').textContent = it ? (it.image ? '当前已有图片，选择新文件将替换；不选则保留原图。' : '当前无图片。') : '';
    setMsg('itemMsg', '', false);
    openModal('mItem');
  }

  async function saveItem() {
    var id = $('itemId').value;
    var name = $('itemName').value.trim();
    if (!name) { setMsg('itemMsg', '请填写商品名', true); return; }
    var price = Number($('itemPrice').value);
    var stock = Number($('itemStock').value);
    if (!isInt(price) || price < 0) { setMsg('itemMsg', '积分价格需为非负整数', true); return; }
    if (!isInt(stock) || stock < -1) { setMsg('itemMsg', '库存需为整数，-1 表示不限量', true); return; }
    var desc = $('itemDesc').value.trim();
    var file = $('itemFile').files[0];

    var fd = new FormData();
    fd.append('name', name);
    fd.append('description', desc);
    fd.append('price', String(price));
    fd.append('stock', String(stock));
    if (file) fd.append('file', file);

    var btn = $('itemSaveBtn');
    btn.disabled = true;
    try {
      var url;
      if (id) {
        fd.append('id', id);
        fd.append('active', $('itemActive').checked ? '1' : '0');
        url = '/api/admin/point-items/update';
      } else {
        url = '/api/admin/point-items';
      }
      await A.api(url, { method: 'POST', body: fd });
      A.toast(id ? '已更新商品' : '已新增商品', 'ok');
      closeModal('mItem');
      loadItems();
    } catch (e) {
      setMsg('itemMsg', '保存失败：' + errMsg(e, '未知错误'), true);
    } finally {
      btn.disabled = false;
    }
  }

  async function deleteItem(id) {
    var it = findById(ITEMS, id);
    var ok = await A.confirm('确定下架商品「' + (it ? it.name : id) + '」？\n\n下架后该商品将不再展示给用户（不会删除数据）。',
      { title: '下架商品', okText: '下架', danger: true });
    if (!ok) return;
    try {
      await A.api('/api/admin/point-items/' + encodeURIComponent(id), { method: 'DELETE' });
      A.toast('已下架', 'ok');
      loadItems();
    } catch (e) {
      A.toast(errMsg(e, '下架失败'), 'err');
    }
  }

  /* ---------- 兑换订单（谁 / 何时 / 兑换了什么 / 已兑现） ---------- */
  async function loadOrders() {
    var st = $('oStatus') ? $('oStatus').value : '';
    try {
      var d = await A.api('/api/admin/orders?limit=200' + (st ? '&status=' + encodeURIComponent(st) : ''));
      if (!$('oBody')) return;
      ORDERS = d.orders || [];
      var pending = (d.pending == null ? 0 : d.pending);
      $('oPending').textContent = '待兑现 ' + pending;
      $('kPending').textContent = String(pending);
      var issued = 0;
      ORDERS.forEach(function (o) { if (o.status === 'issued') issued++; });
      $('kPendingSub').textContent = '当前列表共 ' + ORDERS.length + ' 笔';
      $('kIssued').textContent = String(issued);
      renderOrders();
    } catch (e) {
      A.toast(errMsg(e, '加载订单失败'), 'err');
    }
  }

  function renderOrders() {
    var kw = ($('oKeyword').value || '').trim().toLowerCase();
    var list = ORDERS.filter(function (o) {
      if (!kw) return true;
      return String(o.username || '').toLowerCase().indexOf(kw) >= 0 ||
        String(o.nickname || '').toLowerCase().indexOf(kw) >= 0 ||
        String(o.itemName || '').toLowerCase().indexOf(kw) >= 0;
    });
    var box = $('oBody');
    if (!list.length) {
      box.innerHTML = '<tr><td colspan="8" class="empty">没有匹配的订单</td></tr>';
      return;
    }
    box.innerHTML = list.map(function (o) {
      var reply = o.reply || {};
      var files = reply.files || [];
      var txt = reply.text || '';
      var done = o.status === 'issued';
      var summary;
      if (txt || files.length) {
        summary = (txt ? esc(txt.slice(0, 20)) + (txt.length > 20 ? '…' : '') : '') +
          (files.length ? (txt ? ' · ' : '') + files.length + ' 个图片/视频' : '');
      } else {
        summary = '<span class="adm-hint">—</span>';
      }
      return '<tr>' +
        '<td class="adm-mono" style="color:var(--adm-muted)">#' + esc(o.id) + '</td>' +
        '<td>' + esc(o.username || '（已注销用户）') + (o.nickname ? '<div class="adm-hint">' + esc(o.nickname) + '</div>' : '') + '</td>' +
        '<td><b>' + esc(o.itemName || '商品') + '</b></td>' +
        '<td><b style="color:var(--adm-primary)">' + esc(o.price) + '</b></td>' +
        '<td class="adm-mono" style="color:var(--adm-muted)">' + A.fmtTime(o.createdAt) + '</td>' +
        '<td>' + (done ? '<span class="badge green">已兑现</span>' : '<span class="badge amber">待兑现</span>') + '</td>' +
        '<td>' + summary + '</td>' +
        '<td><button class="admin-btn sm" type="button" data-act="fulfill" data-id="' + esc(o.id) + '">' + (done ? '修改兑现' : '去兑现') + '</button></td>' +
        '</tr>';
    }).join('');
  }

  function openFulfill(id) {
    var o = findById(ORDERS, id);
    if (!o) return;
    $('fId').value = o.id;
    $('fTitle').textContent = (o.status === 'issued' ? '修改兑现内容' : '订单兑现') + ' · #' + o.id;
    $('fInfo').textContent = '用户：' + (o.username || '（已注销用户）') + (o.nickname ? '（' + o.nickname + '）' : '') +
      ' · 商品：' + (o.itemName || '商品') + ' · 花费 ' + o.price + ' 积分 · 兑换于 ' + A.fmtTime(o.createdAt);
    $('fText').value = (o.reply && o.reply.text) || '';
    $('fFiles').value = '';
    setMsg('fMsg', '', false);
    renderExistingFiles(o);
    openModal('mFulfill');
  }

  function renderExistingFiles(o) {
    var files = (o.reply && o.reply.files) || [];
    var box = $('fExisting');
    if (!files.length) {
      box.innerHTML = '<div class="adm-hint">该订单还没有兑现的图片/视频。</div>';
      return;
    }
    box.innerHTML = '<div class="adm-hint" style="margin-bottom:8px">已上传的兑现文件（可删除）：</div>' +
      '<div style="display:flex;flex-wrap:wrap;gap:10px">' +
      files.map(function (f) {
        var prev = f.kind === 'video'
          ? '<video src="' + esc(f.url) + '" controls preload="metadata" style="width:104px;height:78px;object-fit:cover;border-radius:10px;border:1px solid var(--adm-line);background:#000"></video>'
          : '<img src="' + esc(f.url) + '" alt="" style="width:104px;height:78px;object-fit:cover;border-radius:10px;border:1px solid var(--adm-line)">';
        return '<div style="display:flex;flex-direction:column;gap:5px;align-items:center">' + prev +
          '<button class="admin-btn sm danger" type="button" data-act="del-file" data-fid="' + esc(f.id) + '" data-oid="' + esc(o.id) + '">删除</button></div>';
      }).join('') +
      '</div>';
  }

  async function delOrderFile(fid, oid) {
    var ok = await A.confirm('删除该兑现文件？用户端将不再显示。', { title: '删除兑现文件', okText: '删除', danger: true });
    if (!ok) return;
    try {
      await A.api('/api/admin/orders/files/' + encodeURIComponent(fid), { method: 'DELETE' });
      A.toast('已删除', 'ok');
      await loadOrders();
      var o = findById(ORDERS, oid);
      if (o && $('fExisting')) renderExistingFiles(o);
    } catch (e) {
      A.toast(errMsg(e, '删除失败'), 'err');
    }
  }

  async function saveFulfill() {
    var id = $('fId').value;
    if (!id) return;
    var fd = new FormData();
    fd.append('redemptionId', id);
    fd.append('text', $('fText').value.trim());
    var files = $('fFiles').files || [];
    for (var i = 0; i < files.length; i++) fd.append('files', files[i]);
    var btn = $('fSaveBtn');
    btn.disabled = true;
    try {
      var d = await A.api('/api/admin/orders/fulfill', { method: 'POST', body: fd });
      A.toast('已兑现' + (d.savedFiles ? '（新增 ' + d.savedFiles + ' 个文件）' : ''), 'ok');
      closeModal('mFulfill');
      loadOrders();
    } catch (e) {
      setMsg('fMsg', '保存失败：' + errMsg(e, '未知错误'), true);
    } finally {
      btn.disabled = false;
    }
  }

  /* ---------- 事件绑定 ---------- */
  function bind() {
    $('sBtn').addEventListener('click', saveSigninConfig);
    $('sReloadBtn').addEventListener('click', loadSigninConfig);
    $('itemsReloadBtn').addEventListener('click', loadItems);
    $('itemAddBtn').addEventListener('click', function () { openItem(''); });
    $('itemSaveBtn').addEventListener('click', saveItem);
    $('ordersReloadBtn').addEventListener('click', loadOrders);
    $('oStatus').addEventListener('change', loadOrders);
    $('oKeyword').addEventListener('input', renderOrders);
    $('fSaveBtn').addEventListener('click', saveFulfill);
    $('pointsRefreshBtn').addEventListener('click', function () {
      loadSigninConfig();
      loadItems();
      loadOrders();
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

  A.page('points', {
    eyebrow: 'Community',
    title: '积分管理',
    sub: '积分商品、兑换订单与每日签到配置',
    render: function (root) {
      root.innerHTML = PAGE_HTML;
      page = $('pointsPage');
      modals = A.qsa('.adm-modal', page);
      var mr = $('admModalRoot');
      if (mr) {
        for (var i = 0; i < modals.length; i++) mr.appendChild(modals[i]);
      }
      A.setHeader({
        actions: '<button class="admin-btn" id="pointsRefreshBtn" type="button">' + A.icon('refresh') + '刷新全部</button>'
      });
      bind();
      loadSigninConfig();
      loadItems();
      loadOrders();
    }
  });
})();
