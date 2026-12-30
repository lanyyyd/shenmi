/* 管理后台 · 客户端更新 */
(function () {
  'use strict';
  var A = window.Admin, $ = A.$;

  function esc(s) { return A.esc(s); }

  var RELEASES = [];
  var PLATFORM = 'windows';
  var PLAT_NAME = { windows: '电脑端', android: '手机端' };
  var PLAT_EXT = { windows: '.exe', android: '.apk' };
  var notesId = null;
  var ghPollTimer = null;
  var ghReloadTimer = null;
  var releaseSeq = 0;

  var PAGE_HTML = [
    '<section class="adm-toolbar" style="margin-bottom:16px">',
      '<div class="adm-seg" id="platSeg">',
        '<button type="button" data-p="windows" class="on">电脑端</button>',
        '<button type="button" data-p="android">手机端</button>',
      '</div>',
      '<span class="adm-hint">两个平台各自维护一条当前下发版本</span>',
    '</section>',

    '<section class="panel" id="ghCard">',
      '<div class="panel-h">',
        '<h2>GitHub 自动更新</h2>',
        '<span class="badge gray">电脑端 · 含极域版本</span>',
        '<div class="grow"></div>',
        '<button class="admin-btn" id="ghProbeBtn" type="button">测速</button>',
        '<button class="admin-btn" id="ghRunBtn" type="button">立即检查</button>',
      '</div>',
      '<div class="panel-b">',
        '<div class="adm-toolbar" style="margin-bottom:13px">',
          '<label class="adm-check"><input type="checkbox" id="ghEnabled"> 开启定时自动下载</label>',
          '<span class="adm-grow"></span>',
          '<span class="adm-hint">间隔</span>',
          '<input class="adm-input sm auto" id="ghInterval" type="number" min="5" style="width:96px">',
          '<span class="adm-hint">分钟</span>',
          '<span class="adm-hint">最多保留</span>',
          '<input class="adm-input sm auto" id="ghKeep" type="number" min="0" style="width:84px">',
          '<span class="adm-hint">个版本</span>',
          '<span class="adm-hint">仓库</span>',
          '<input class="adm-input sm auto" id="ghRepo" placeholder="owner/repo" style="width:200px">',
        '</div>',
        '<div class="adm-field">',
          '<label for="ghMirrors">GitHub 加速源（每行一个，可留空）</label>',
          '<textarea class="adm-textarea" id="ghMirrors" rows="3" placeholder="https://gh.dayiu.cn"></textarea>',
          '<div class="adm-hint" style="margin-top:6px">每次下载前自动测延迟，优先用最快的源，失败自动切换下一个；也支持 <code>https://xxx/{url}</code> 占位写法。</div>',
        '</div>',
        '<div class="adm-field">',
          '<label for="ghToken">GitHub Token（可选，避免 API 限流）</label>',
          '<input class="adm-input" id="ghToken" type="password" placeholder="留空表示保持原值">',
        '</div>',
        '<div class="adm-toolbar">',
          '<button class="admin-btn primary" id="ghSaveBtn" type="button">保存设置</button>',
        '</div>',
        '<div class="adm-form-msg" id="ghMsg" style="white-space:pre-wrap"></div>',
        '<div class="adm-hint adm-mono" id="ghStatus" style="white-space:pre-wrap;margin-top:8px"></div>',
      '</div>',
    '</section>',

    '<section class="panel">',
      '<div class="panel-h"><h2>上传新版本</h2><span class="badge" id="platChip">电脑端</span></div>',
      '<div class="panel-b">',
        '<div class="adm-field">',
          '<label for="upFile">安装包文件</label>',
          '<input class="adm-input" type="file" id="upFile" accept=".exe" style="padding:7px 10px">',
          '<div class="adm-hint" id="upHint" style="margin-top:6px">仅支持 .exe 安装包；上传成功即设为当前下发版本，客户端下次检查更新时可获取；被替换的版本保留在历史列表（按保留数量清理）。</div>',
        '</div>',
        '<div class="adm-field">',
          '<label for="upVersion">版本号</label>',
          '<input class="adm-input" id="upVersion" placeholder="例如 0.1.42" maxlength="60">',
        '</div>',
        '<div class="adm-field">',
          '<label for="upNotes">更新内容（可多行）</label>',
          '<textarea class="adm-textarea" id="upNotes" rows="5" placeholder="本次更新说明，一行一条即可"></textarea>',
        '</div>',
        '<div class="adm-toolbar">',
          '<button class="admin-btn primary" id="upBtn" type="button">上传并发布</button>',
        '</div>',
        '<div class="adm-form-msg" id="upStatus"></div>',
      '</div>',
    '</section>',

    '<section class="panel">',
      '<div class="panel-h">',
        '<h2>版本列表</h2>',
        '<span class="badge gray" id="listChip">电脑端</span>',
        '<div class="grow"></div>',
        '<button class="admin-btn" id="reloadBtn" type="button">' + A.icon('refresh') + '刷新</button>',
      '</div>',
      '<div class="adm-table-wrap">',
        '<table class="adm-table">',
          '<thead><tr><th>版本号</th><th>文件大小</th><th>更新时间</th><th>下载次数</th><th>是否当前版本</th><th>操作</th></tr></thead>',
          '<tbody id="releaseBody"></tbody>',
        '</table>',
      '</div>',
    '</section>',

    '<div class="adm-modal" id="notesModal">',
      '<div class="adm-modal-card">',
        '<div class="adm-modal-h"><span>编辑更新公告</span><span class="grow"></span><button class="adm-x" type="button" data-close aria-label="关闭">×</button></div>',
        '<div class="adm-modal-b">',
          '<div class="adm-hint" id="notesVersion" style="margin-bottom:8px"></div>',
          '<textarea class="adm-textarea" id="notesText" rows="8" placeholder="本次更新说明，一行一条即可"></textarea>',
        '</div>',
        '<div class="adm-modal-f">',
          '<button class="admin-btn" type="button" data-close>取消</button>',
          '<button class="admin-btn primary" type="button" id="notesSave">保存</button>',
        '</div>',
      '</div>',
    '</div>'
  ].join('');

  /* ---------------- 小工具 ---------------- */
  function setMsg(el, text, bad) {
    if (!el) return;
    text = text || '';
    el.textContent = text;
    el.className = 'adm-form-msg' + (bad ? ' err' : (text.charAt(0) === '✅' ? ' ok' : ''));
  }
  function upStatus(t, err) { setMsg($('upStatus'), t, err); }
  function ghMsg(text, bad) { setMsg($('ghMsg'), text, bad); }

  function fmtSpeed(bps) {
    var n = Number(bps) || 0;
    if (n >= 1048576) return (n / 1048576).toFixed(1) + ' MB/s';
    if (n >= 1024) return (n / 1024).toFixed(0) + ' KB/s';
    return n + ' B/s';
  }

  function findRelease(id) {
    for (var i = 0; i < RELEASES.length; i++) {
      if (String(RELEASES[i].id) === String(id)) return RELEASES[i];
    }
    return null;
  }

  /* ---------------- 平台切换 / 版本列表 ---------------- */
  function switchPlatform(p) {
    PLATFORM = p;
    A.qsa('#platSeg button').forEach(function (b) {
      b.classList.toggle('on', b.getAttribute('data-p') === p);
    });
    var name = PLAT_NAME[p];
    if ($('platChip')) $('platChip').textContent = name;
    if ($('listChip')) $('listChip').textContent = name;
    if ($('upFile')) $('upFile').accept = PLAT_EXT[p];
    if ($('upHint')) $('upHint').textContent = '仅支持 ' + PLAT_EXT[p] + ' 安装包；上传成功即设为当前下发版本，客户端下次检查更新时可获取；被替换的版本保留在历史列表（按保留数量清理）。';
    if ($('ghCard')) $('ghCard').classList.toggle('hidden', p !== 'windows');
    upStatus('');
    RELEASES = [];
    if ($('releaseBody')) $('releaseBody').innerHTML = '<tr><td colspan="6" class="empty">加载中…</td></tr>';
    loadReleases();
  }

  async function loadReleases() {
    var seq = ++releaseSeq;
    var plat = PLATFORM;
    var r, d;
    try {
      r = await fetch('/api/admin/releases?platform=' + encodeURIComponent(plat), { cache: 'no-store' });
      d = await r.json().catch(function () { return {}; });
    } catch (e) {
      if (seq !== releaseSeq) return;
      A.toast('加载失败：网络错误', 'err');
      return;
    }
    if (seq !== releaseSeq) return;
    if (!d.ok) { A.toast(d.error || '加载失败', 'err'); return; }
    RELEASES = d.releases || [];
    renderReleases();
  }

  function renderReleases() {
    var body = $('releaseBody');
    if (!body) return;
    if (!RELEASES.length) {
      body.innerHTML = '<tr><td colspan="6" class="empty">还没有上传过安装包</td></tr>';
      return;
    }
    body.innerHTML = RELEASES.map(function (x) {
      var html = '<tr>';
      html += '<td><b>' + esc(x.version) + '</b>';
      if (x.edition === 'nojiyu') html += ' <span class="badge gray" style="margin-left:4px">无极域</span>';
      if (x.fileName) html += '<div class="adm-mono" style="margin-top:4px;color:var(--adm-muted)">' + esc(x.fileName) + '</div>';
      if (x.notes) html += '<div class="adm-mono" style="margin-top:2px;white-space:pre-wrap;color:var(--adm-muted)">' + esc(x.notes) + '</div>';
      html += '</td>';
      html += '<td><span class="adm-mono">' + A.fmtSize(x.fileSize) + '</span></td>';
      html += '<td><span class="adm-mono">' + A.fmtTime(x.updatedAt) + '</span></td>';
      html += '<td class="num">' + esc(x.downloadCount != null ? x.downloadCount : 0) + '</td>';
      html += '<td>' + (x.active ? '<span class="badge green">当前版本</span>' : '<span class="badge gray">历史版本</span>') + '</td>';
      html += '<td><div class="adm-toolbar">' +
        '<button class="admin-btn sm" type="button" data-act="notes" data-id="' + esc(x.id) + '">编辑公告</button>' +
        (x.active ? '' : '<button class="admin-btn sm" type="button" data-act="activate" data-id="' + esc(x.id) + '">设为当前版本</button>') +
        '<button class="admin-btn sm danger" type="button" data-act="delete" data-id="' + esc(x.id) + '">删除</button>' +
        '</div></td>';
      html += '</tr>';
      return html;
    }).join('');
  }

  /* ---------------- 上传新版本 ---------------- */
  async function uploadRelease() {
    var f = $('upFile').files[0];
    if (!f) return upStatus('请选择安装包文件', true);
    var target = PLATFORM, ext = PLAT_EXT[target];
    if (f.name.toLowerCase().slice(-ext.length) !== ext) {
      return upStatus('当前是「' + PLAT_NAME[PLATFORM] + '」分类，只能上传 ' + ext + ' 文件', true);
    }
    var version = $('upVersion').value.trim();
    if (!version) return upStatus('请填写版本号', true);
    var notes = $('upNotes').value.trim();
    var btn = $('upBtn');
    btn.disabled = true;
    var locked = [$('upFile'), $('upVersion'), $('upNotes')].concat(A.qsa('#platSeg button'));
    locked.forEach(function (e) { e.disabled = true; });
    upStatus('正在上传并发布…');
    var fd = new FormData();
    fd.append('file', f);
    fd.append('version', version);
    fd.append('notes', notes);
    fd.append('platform', target);
    fd.append('activate', 'true');
    try {
      var r = await fetch('/api/admin/releases', { method: 'POST', body: fd });
      var d = await r.json().catch(function () { return {}; });
      if (!btn.isConnected) return;
      if (!r.ok || !d.ok) {
        upStatus('上传失败：' + (d.detail || d.error || '未知错误'), true);
        A.toast('上传失败', 'err');
        return;
      }
      if (!Number(d.id) || d.active === false) {
        upStatus('未确认已发布，请刷新版本列表核对当前版本。', true);
        loadReleases();
        return;
      }
      upStatus('✅ 上传并发布成功，已设为当前下发版本。');
      A.toast('已发布' + PLAT_NAME[target] + ' ' + version, 'ok');
      $('upFile').value = '';
      $('upVersion').value = '';
      $('upNotes').value = '';
      loadReleases();
    } catch (e) {
      if (!btn.isConnected) return;
      upStatus('未收到发布结果，请刷新版本列表核对后再重试。', true);
      A.toast('发布结果待核对', 'err');
    } finally {
      btn.disabled = false; locked.forEach(function (e) { e.disabled = false; });
    }
  }

  async function activateRelease(row) {
    var agreed = await A.confirm('将「' + (PLAT_NAME[row.platform] || PLAT_NAME[PLATFORM]) + ' ' + row.version +
      '」设为当前下发版本？客户端将收到这个版本。', {title:'切换下发版本',okText:'确认下发',cancelText:'取消',danger:true});
    if (!agreed) return;
    var r, d;
    try {
      r = await fetch('/api/admin/releases/activate', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ id: row.id })
      });
      d = await r.json().catch(function () { return {}; });
    } catch (e) {
      A.toast('操作失败：' + (e && e.message || '网络错误'), 'err');
      return;
    }
    if (!r.ok || !d.ok) { A.toast(d.detail || d.error || '操作失败', 'err'); return; }
    A.toast('已设为当前下发版本', 'ok');
    loadReleases();
  }

  async function deleteRelease(row) {
    var ok = await A.confirm('确定删除版本「' + row.version + '」？\n\n该版本的安装包文件也会一并删除，此操作不可恢复。', {
      title: '删除版本', okText: '删除', danger: true
    });
    if (!ok) return;
    var r, d;
    try {
      r = await fetch('/api/admin/releases/' + row.id, { method: 'DELETE' });
      d = await r.json().catch(function () { return {}; });
    } catch (e) {
      A.toast('删除失败：' + (e && e.message || '网络错误'), 'err');
      return;
    }
    if (!r.ok || !d.ok) { A.toast(d.detail || d.error || '删除失败', 'err'); return; }
    A.toast('已删除 ' + row.version, 'ok');
    loadReleases();
  }

  /* ---------------- 编辑更新公告 ---------------- */
  function editNotes(row) {
    notesId = row.id;
    $('notesVersion').textContent = '版本 ' + row.version + (row.active ? '（当前下发版本）' : '（历史版本）');
    $('notesText').value = row.notes || '';
    $('notesModal').classList.add('on');
    $('notesText').focus();
  }

  function closeNotes() {
    $('notesModal').classList.remove('on');
  }

  async function saveNotes() {
    var btn = $('notesSave');
    btn.disabled = true;
    var text = $('notesText').value;
    try {
      var r = await fetch('/api/admin/releases/update', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        cache: 'no-store',
        credentials: 'same-origin',
        body: JSON.stringify({ id: notesId, notes: text })
      });
      var d = await r.json().catch(function () { return {}; });
      if (!r.ok || !d.ok) {
        var hint = (r.status === 404 || r.status === 405)
          ? '（服务端未加载编辑公告接口，请重启/重新部署后端）'
          : '';
        A.toast('保存失败（HTTP ' + r.status + '）：' + (d.detail || d.error || '服务端未返回原因') + hint, 'err');
        return;
      }
      var row = findRelease(notesId);
      if (row) row.notes = text;
      A.toast('✅ 更新公告已保存', 'ok');
      closeNotes();
      loadReleases();
    } catch (e) {
      A.toast('保存失败：' + (e && e.message || e), 'err');
    } finally {
      btn.disabled = false;
    }
  }

  /* ---------------- GitHub 自动更新 ---------------- */
  function stopGhPoll() {
    if (ghPollTimer) { clearInterval(ghPollTimer); ghPollTimer = null; }
  }

  function ghStatusText(st) {
    var map = { ok: '✅ 成功', skipped: '⏭ 已跳过', error: '❌ 失败', checking: '⏳ 检查中' };
    return map[st.lastResult] || '—';
  }

  function renderGh(st, prog) {
    st = st || {};
    var el = $('ghStatus');
    if (!el) return;
    var lines = [];
    lines.push('状态：' + ghStatusText(st) + (st.message ? '　' + st.message : ''));
    if (st.version) lines.push('最新版本：' + st.version + (st.asset ? '（' + st.asset + '）' : ''));
    if (st.updatedTs) lines.push('最近更新：' + A.fmtTime(st.updatedTs));
    if (Array.isArray(st.mirrors) && st.mirrors.length) {
      lines.push('下载源测速：' + st.mirrors.map(function (m) {
        return m.label + ' ' + (m.ms == null ? '不可达' : m.ms + 'ms');
      }).join('　'));
    }
    if (prog && prog.active) {
      var pct = prog.total ? Math.min(100, prog.downloaded * 100 / prog.total) : (prog.percent || 0);
      lines.push('');
      lines.push('正在下载版本：' + (prog.version || '—') + (prog.asset ? '（' + prog.asset + '）' : ''));
      lines.push('下载源：' + (prog.source || '测速 / 连接中…'));
      lines.push('下载进度：' + (prog.total
        ? pct.toFixed(1) + '%　' + A.fmtSize(prog.downloaded) + ' / ' + A.fmtSize(prog.total)
        : A.fmtSize(prog.downloaded)));
      lines.push('下载速度：' + fmtSpeed(prog.speed));
    }
    el.textContent = lines.join('\n');
  }

  async function loadGh() {
    var r, d;
    try {
      r = await fetch('/api/admin/gh-update');
      d = await r.json().catch(function () { return {}; });
    } catch (e) {
      if ($('ghStatus')) $('ghStatus').textContent = '加载失败：' + (e && e.message || '');
      return;
    }
    if (!$('ghStatus')) return;
    if (!r.ok || !d.ok) {
      $('ghStatus').textContent = '加载失败：' + (d.detail || d.error || '');
      return;
    }
    var c = d.config || {};
    $('ghEnabled').checked = !!c.enabled;
    $('ghInterval').value = c.interval || 360;
    $('ghKeep').value = (c.keep === 0 ? 0 : (c.keep || 5));
    $('ghRepo').value = c.repo || '';
    $('ghMirrors').value = (c.mirrors || []).join('\n');
    $('ghToken').value = '';
    $('ghToken').placeholder = c.hasToken ? '已配置，留空表示保持原值' : '可选，用于避免 GitHub API 限流';
    renderGh(d.status || {}, d.progress || {});

    // 检查/下载期间高频刷新，展示进度、速度与版本
    stopGhPoll();
    if ((d.status || {}).lastResult === 'checking' || (d.progress || {}).active) {
      ghPollTimer = setInterval(async function () {
        var el = $('ghStatus');
        if (!el || !document.body.contains(el)) { stopGhPoll(); return; }
        try {
          var rr = await fetch('/api/admin/gh-update');
          var dd = await rr.json().catch(function () { return {}; });
          if (dd.ok && $('ghStatus')) {
            renderGh(dd.status || {}, dd.progress || {});
            if ((dd.status || {}).lastResult !== 'checking' && !(dd.progress || {}).active) stopGhPoll();
          }
        } catch (e) {}
      }, 1500);
    }
  }

  async function saveGh() {
    var body = {
      enabled: $('ghEnabled').checked,
      interval: Number($('ghInterval').value) || 360,
      keep: Number($('ghKeep').value) >= 0 ? Number($('ghKeep').value) : 5,
      repo: $('ghRepo').value.trim(),
      mirrors: $('ghMirrors').value,
      token: $('ghToken').value.trim()
    };
    var r, d;
    try {
      r = await fetch('/api/admin/gh-update/config', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body)
      });
      d = await r.json().catch(function () { return {}; });
    } catch (e) {
      ghMsg('保存失败：' + (e && e.message || '网络错误'), true);
      return;
    }
    if (!r.ok || !d.ok) { ghMsg('保存失败：' + (d.detail || d.error || '未知错误'), true); return; }
    ghMsg('✅ 已保存');
    $('ghToken').value = '';
    loadGh();
  }

  async function runGh() {
    ghMsg('已开始检查，正在下载…');
    var r, d;
    try {
      r = await fetch('/api/admin/gh-update/run', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: '{}'
      });
      d = await r.json().catch(function () { return {}; });
    } catch (e) {
      ghMsg('启动失败：' + (e && e.message || '网络错误'), true);
      return;
    }
    if (!r.ok || !d.ok) { ghMsg(d.detail || d.msg || '启动失败', true); return; }
    if (ghReloadTimer) clearTimeout(ghReloadTimer);
    ghReloadTimer = setTimeout(function () { ghReloadTimer = null; loadGh(); }, 1500);
  }

  async function probeGh() {
    ghMsg('测速中…');
    var r, d;
    try {
      r = await fetch('/api/admin/gh-update/probe');
      d = await r.json().catch(function () { return {}; });
    } catch (e) {
      ghMsg('测速失败：' + (e && e.message || '网络错误'), true);
      return;
    }
    if (!r.ok || !d.ok) { ghMsg(d.detail || d.msg || '测速失败', true); return; }
    ghMsg('✅ ' + (d.version || '') + ' ' + (d.asset || '') + '\n' +
      (d.mirrors || []).map(function (m) {
        return m.label + '：' + (m.ms == null ? '不可达' : m.ms + ' ms');
      }).join('\n'));
  }

  /* ---------------- 页面注册 ---------------- */
  A.page('update', {
    eyebrow: 'Content',
    title: '客户端更新',
    sub: '管理电脑端与手机端版本、安装包与 GitHub 自动更新',
    render: function (root) {
      root.innerHTML = PAGE_HTML;

      $('platSeg').addEventListener('click', function (e) {
        var b = e.target.closest('button[data-p]');
        if (b) switchPlatform(b.getAttribute('data-p'));
      });
      $('reloadBtn').addEventListener('click', loadReleases);
      $('upBtn').addEventListener('click', uploadRelease);
      $('ghSaveBtn').addEventListener('click', saveGh);
      $('ghProbeBtn').addEventListener('click', probeGh);
      $('ghRunBtn').addEventListener('click', runGh);
      $('notesSave').addEventListener('click', saveNotes);

      $('releaseBody').addEventListener('click', function (e) {
        var btn = e.target.closest('button[data-act]');
        if (!btn) return;
        var row = findRelease(btn.getAttribute('data-id'));
        if (!row) return;
        var act = btn.getAttribute('data-act');
        if (act === 'notes') editNotes(row);
        else if (act === 'activate') activateRelease(row);
        else if (act === 'delete') deleteRelease(row);
      });

      var modal = $('notesModal');
      modal.addEventListener('click', function (e) {
        if (e.target === modal || e.target.closest('[data-close]')) closeNotes();
      });
      function onKey(e) {
        if (e.key === 'Escape' && modal.classList.contains('on')) closeNotes();
      }
      document.addEventListener('keydown', onKey);

      A.onCleanup(function () {
        stopGhPoll();
        if (ghReloadTimer) { clearTimeout(ghReloadTimer); ghReloadTimer = null; }
        document.removeEventListener('keydown', onKey);
      });

      switchPlatform('windows');
      loadGh();
    }
  });
})();
