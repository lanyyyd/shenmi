/* 管理后台 · 壁纸库 */
(function () {
  'use strict';
  var A = window.Admin, $ = A.$;

  function esc(s) { return A.esc(s); }

  var ITEMS = [];

  var PAGE_HTML = [
    '<section class="panel">',
      '<div class="panel-h"><h2>上传壁纸</h2><span class="sub">可多选，支持 png / jpg / gif / webp / bmp，单张不超过 20MB</span></div>',
      '<div class="panel-b">',
        '<div class="adm-toolbar">',
          '<input class="adm-input auto" type="file" id="wFile" accept=".png,.jpg,.jpeg,.gif,.webp,.bmp,image/*" multiple style="padding:7px 10px;max-width:380px">',
          '<button class="admin-btn primary" id="wUploadBtn" type="button">' + A.icon('plus') + '上传</button>',
        '</div>',
      '</div>',
    '</section>',

    '<section class="panel">',
      '<div class="panel-h">',
        '<h2>已上传</h2>',
        '<span class="sub" id="wCount"></span>',
        '<div class="grow"></div>',
        '<button class="admin-btn" id="wReloadBtn" type="button">' + A.icon('refresh') + '刷新</button>',
      '</div>',
      '<div class="panel-b">',
        '<div id="wGrid" style="display:grid;grid-template-columns:repeat(auto-fill,minmax(220px,1fr));gap:14px">' +
          '<div class="empty-state" style="grid-column:1/-1">加载中…</div>' +
        '</div>',
      '</div>',
    '</section>'
  ].join('');

  async function load() {
    var r, d;
    try {
      r = await fetch('/api/wallpapers');
      d = await r.json().catch(function () { return {}; });
    } catch (e) {
      var g0 = $('wGrid');
      if (g0) g0.innerHTML = '<div class="empty-state" style="grid-column:1/-1">加载失败：' + esc(e && e.message || '网络错误') + '</div>';
      return;
    }
    var grid = $('wGrid');
    if (!grid) return;
    ITEMS = d.wallpapers || [];
    if ($('wCount')) $('wCount').textContent = ITEMS.length ? '共 ' + ITEMS.length + ' 张' : '';
    if (!ITEMS.length) {
      grid.innerHTML = '<div class="empty-state" style="grid-column:1/-1">还没有上传壁纸</div>';
      return;
    }
    grid.innerHTML = ITEMS.map(function (w) {
      return '<div style="position:relative;border:1px solid var(--adm-line);border-radius:13px;overflow:hidden;background:var(--adm-card-2)">' +
        '<img src="' + esc(w.url) + '" loading="lazy" alt="" style="display:block;width:100%;height:150px;object-fit:cover;background:#222">' +
        '<button class="admin-btn sm" type="button" data-act="del" data-id="' + esc(w.id) + '" style="position:absolute;top:8px;right:8px;background:rgba(8,12,24,.62);border-color:transparent;color:#fff">删除</button>' +
        '</div>';
    }).join('');
  }

  async function upload() {
    var input = $('wFile');
    var files = Array.prototype.slice.call(input.files || []);
    if (!files.length) { A.toast('请先选择图片', 'err'); return; }
    var fd = new FormData();
    files.forEach(function (f) { fd.append('files', f); });
    var btn = $('wUploadBtn');
    btn.disabled = true;
    var r;
    try {
      r = await fetch('/api/wallpapers/admin/upload', { method: 'POST', body: fd });
    } catch (e) {
      btn.disabled = false;
      A.toast('上传失败：网络错误', 'err');
      return;
    }
    var d = await r.json().catch(function () { return {}; });
    btn.disabled = false;
    if (!r.ok) {
      A.toast(d.detail ? '上传失败：' + d.detail : '上传失败（' + r.status + '）', 'err');
      return;
    }
    var okCount = d.count || 0;
    if (okCount) {
      A.toast('已上传 ' + okCount + ' 张' + ((d.errors || []).length ? '，' + (d.errors || []).length + ' 张失败' : ''), 'ok');
    } else {
      A.toast((d.errors || [])[0] || '上传失败', 'err');
    }
    input.value = '';
    load();
  }

  async function removeItem(id) {
    var ok = await A.confirm('删除这张壁纸？已使用它的客户端不受影响。', {
      title: '删除壁纸', okText: '删除', danger: true
    });
    if (!ok) return;
    var r, d;
    try {
      r = await fetch('/api/wallpapers/admin/' + id, { method: 'DELETE' });
      d = await r.json().catch(function () { return {}; });
    } catch (e) {
      A.toast('删除失败：' + (e && e.message || '网络错误'), 'err');
      return;
    }
    if (!r.ok) { A.toast(d.detail || '删除失败', 'err'); return; }
    A.toast('已删除', 'ok');
    load();
  }

  A.page('wallpapers', {
    eyebrow: 'Content',
    title: '壁纸库',
    sub: '客户端壁纸库，支持多图上传与删除',
    render: function (root) {
      root.innerHTML = PAGE_HTML;
      $('wUploadBtn').addEventListener('click', upload);
      $('wReloadBtn').addEventListener('click', load);
      $('wGrid').addEventListener('click', function (e) {
        var btn = e.target.closest('button[data-act="del"]');
        if (!btn) return;
        removeItem(btn.getAttribute('data-id'));
      });
      load();
    }
  });
})();
