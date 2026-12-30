/* 管理后台 · 云存档管理 */
(function () {
  'use strict';
  var A = window.Admin, $ = A.$;
  function esc(s) { return A.esc(s); }

  var SOURCE_NAME = { mod: '模组自动备份', auto: '客户端自动备份', drag: '手动上传' };
  var SAVES = [], searchSeq = 0, currentRead = null;

  /* ---------- 数据加载 ---------- */
  async function loadGames(signal) {
    try {
      var d = await A.api('/api/save/games');
      if (signal.aborted) return;
      var sel = $('fGame');
      if (!sel) return;
      (d.games || []).forEach(function (g) {
        var o = document.createElement('option');
        o.value = g.key;
        o.textContent = g.name;
        sel.appendChild(o);
      });
    } catch (e) {}
  }

  async function loadSaves() {
    var fq = $('fQ'), fg = $('fGame'), fs = $('fSource'), tbody = $('tbody');
    if (!fq || !fg || !fs || !tbody) return;
    var p = new URLSearchParams();
    var q = fq.value.trim();
    if (q) p.set('q', q);
    if (fg.value) p.set('game', fg.value);
    if (fs.value) p.set('source', fs.value);
    if (currentRead) currentRead.abort();
    var read = new AbortController(), seq = ++searchSeq;
    currentRead = read;
    tbody.innerHTML = '<tr><td colspan="7" class="empty">加载中…</td></tr>';
    try {
      var d = await A.api('/api/save/admin/list?' + p.toString(), {signal:read.signal});
      if (read.signal.aborted || seq !== searchSeq || !tbody.isConnected) return;
      var chip = $('totalChip');
      if (chip) chip.textContent = (d.total || 0) + ' 个';
      render(d.saves || []);
    } catch (e) {
      if (read.signal.aborted || seq !== searchSeq || !tbody.isConnected) return;
      tbody.innerHTML = '<tr><td colspan="7" class="empty">' + esc(e.message) + '</td></tr>';
    } finally {
      if (currentRead === read) currentRead = null;
    }
  }

  function render(list) {
    var tbody = $('tbody');
    if (!tbody) return;
    SAVES = list;
    if (!list.length) {
      tbody.innerHTML = '<tr><td colspan="7" class="empty">没有匹配的存档</td></tr>';
      return;
    }
    tbody.innerHTML = list.map(function (x, i) {
      var sub = [
        x.versionName ? '整合包：' + x.versionName : '',
        x.gameVersion ? '游戏版本：' + x.gameVersion : ''
      ].filter(Boolean).join('　');
      return '<tr>' +
        '<td data-label="存档">' +
          '<b>' + esc(x.saveName || x.name) + '</b>' +
          (x.shared ? ' <span class="badge">已共享</span>' : '') +
          (x.saveFolder ? '<div class="adm-mono" style="margin-top:3px">' + esc(x.saveFolder) + '</div>' : '') +
          (sub ? '<div class="adm-mono" style="margin-top:2px">' + esc(sub) + '</div>' : '') +
          (x.savePath ? '<div class="adm-mono" style="margin-top:2px;word-break:break-all">' + esc(x.savePath) + '</div>' : '') +
        '</td>' +
        '<td data-label="归属用户">' + esc(x.owner || x.ownerName || '—') + '</td>' +
        '<td data-label="游戏">' + esc(x.gameName || x.game) + '</td>' +
        '<td data-label="来源"><span class="badge gray">' + esc(SOURCE_NAME[x.source] || x.source || '—') + '</span></td>' +
        '<td data-label="大小" class="num"><span class="adm-mono">' + A.fmtSize(x.size) + '</span></td>' +
        '<td data-label="备份时间"><span class="adm-mono">' + esc(x.savedAtText || '—') + '</span></td>' +
        '<td data-label="操作">' +
          '<div class="adm-toolbar" style="gap:6px;flex-wrap:nowrap">' +
            '<button class="admin-btn sm danger" type="button" data-act="del" data-idx="' + i + '">删除</button>' +
          '</div>' +
        '</td>' +
      '</tr>';
    }).join('');
  }

  async function deleteSave(item, button) {
    var title = item.saveName || item.name || String(item.id);
    var owner = item.owner || item.ownerName || '未知用户';
    await A.once('save:delete:' + item.id, button, async function () {
      var yes = await A.confirm('删除「' + title + '」（归属：' + owner + '，ID：' + item.id +
        '）？服务器上的这个存档文件也会被删除，无法恢复。', {
        title: '删除云存档', okText: '删除此存档', danger: true
      });
      if (!yes || !button.isConnected) return;
      try {
        await A.api('/api/save/admin/delete', A.jsonBody({ ids: [item.id] }));
        A.toast('已删除「' + title + '」', 'ok');
        if (A.current === 'saves') loadSaves();
      } catch (e) { A.toast(e.message, 'err'); }
    });
  }

  /* ---------- 页面结构 ---------- */
  var PAGE_HTML =
    '<div class="panel">' +
      '<div class="panel-h">' +
        '<h2>全部云存档</h2>' +
        '<span class="badge gray" id="totalChip">0 个</span>' +
        '<div class="grow"></div>' +
        '<span class="adm-hint">按备份时间倒序</span>' +
      '</div>' +
      '<div class="panel-b" style="padding:14px 18px;border-bottom:1px solid var(--adm-line)">' +
        '<div class="adm-toolbar">' +
          '<input class="adm-input auto" id="fQ" placeholder="搜索用户名 / 存档名" style="width:230px">' +
          '<select class="adm-select auto" id="fGame" aria-label="按游戏筛选"><option value="">全部游戏</option></select>' +
          '<select class="adm-select auto" id="fSource" aria-label="按来源筛选">' +
            '<option value="">全部来源</option>' +
            '<option value="mod">模组自动备份</option>' +
            '<option value="auto">客户端自动备份</option>' +
            '<option value="drag">手动上传</option>' +
          '</select>' +
          '<button class="admin-btn primary" id="queryBtn" type="button">查询</button>' +
        '</div>' +
      '</div>' +
      '<div class="adm-table-wrap">' +
        '<table class="adm-table adm-record-cards">' +
          '<thead><tr><th>存档</th><th>归属用户</th><th>游戏</th><th>来源</th><th>大小</th><th>备份时间</th><th>操作</th></tr></thead>' +
          '<tbody id="tbody"></tbody>' +
        '</table>' +
      '</div>' +
    '</div>';

  A.page('saves', {
    eyebrow: 'Operations',
    title: '云存档管理',
    sub: '查看、筛选与清理用户的云存档备份',
    render: function (root, signal) {
      A.onCleanup(function () { searchSeq++; if (currentRead) currentRead.abort(); currentRead = null; });
      root.innerHTML = PAGE_HTML;

      A.setHeader({
        actions: '<button class="admin-btn" id="refreshBtn" type="button">' + A.icon('refresh') + '刷新</button>'
      });

      $('refreshBtn').addEventListener('click', loadSaves);
      $('queryBtn').addEventListener('click', loadSaves);
      $('fQ').addEventListener('keydown', function (e) {
        if (e.key === 'Enter') loadSaves();
      });
      $('fGame').addEventListener('change', loadSaves);
      $('fSource').addEventListener('change', loadSaves);
      $('tbody').addEventListener('click', function (e) {
        var b = e.target.closest('button[data-act="del"]');
        if (!b) return;
        var idx = Number(b.getAttribute('data-idx'));
        var item = SAVES[idx];
        if (item) deleteSave(item, b);
      });

      async function init() {
        await loadGames(signal);
        if (!signal.aborted) loadSaves();
      }
      init();
    }
  });
})();
