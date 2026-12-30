/* 管理后台 · 搜题题库 */
(function () {
  'use strict';
  var A = window.Admin, $ = A.$;
  function esc(s) { return A.esc(s); }

  var COURSES = [];
  var REVIEW_ITEMS = [], reviewRead = 0;
  var MODELS = [];
  var rootEl = null, routeScope=null, baselines={};
  var formIds={course:['c-id','c-name','c-visibility','c-sort','c-enabled'],model:['m-id','m-name','m-base','m-model','m-key','m-role','m-sort','m-enabled'],prompt:['p-type','p-template']};
  function snapshot(name){return JSON.stringify(formIds[name].map(function(id){var el=$(id);return el.type==='checkbox'?el.checked:el.value;}));}
  function mayReplace(name){return snapshot(name)===baselines[name]||window.confirm('表单有未保存修改。要放弃并打开另一条记录吗？');}
  function focusForm(id){var el=$(id);if(!el)return;el.scrollIntoView({behavior:'smooth',block:'center'});try{el.focus({preventScroll:true});}catch(e){el.focus();}}
  function markSaved(form,submitted,scope){if(scope===routeScope&&!scope.aborted)baselines[form]=submitted;}


  /* ---------------- 请求 ---------------- */
  async function api(url, opts) {
    var scope=routeScope;
    var o = { credentials: 'same-origin' };
    if (opts) {
      for (var k in opts) {
        if (Object.prototype.hasOwnProperty.call(opts, k)) o[k] = opts[k];
      }
    }
    if(!o.method||o.method==='GET')o.signal=scope;
    var r;
    try { r = await fetch(url, o); } catch (e) { if(scope.aborted)throw Error('已离开题库页');throw new Error('网络错误，请稍后重试'); }
    if(scope.aborted||scope!==routeScope)throw Error('已离开题库页');
    if (r.status === 401 || r.status === 403) throw new Error('NO_AUTH');
    var d = {};
    try { d = await r.json(); } catch (e) {}
    if(scope.aborted||scope!==routeScope)throw Error('已离开题库页');
    if (!r.ok || d.ok===false) throw new Error(d.detail || d.error || ('HTTP ' + r.status));
    return d;
  }

  function jsonBody(data) {
    return { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data) };
  }

  /* ---------------- 通用展示 ---------------- */
  function labelOf(s) {
    return { verified: '已核验', pending: '待核验', conflict: '冲突', rejected: '已剔除',
      open: '待处理', resolved: '已处理', dismissed: '已忽略' }[s] || s || '';
  }

  function statusBadge(s) {
    var cls = { verified: 'green', pending: 'amber', conflict: 'red', rejected: 'gray',
      open: 'amber', resolved: 'green', dismissed: 'gray' }[s] || 'gray';
    return '<span class="badge ' + cls + '">' + esc(labelOf(s)) + '</span>';
  }

  function callout(html) {
    return '<div class="adm-note" style="padding:11px 14px;border:1px solid var(--adm-line);border-radius:12px;' +
      'background:var(--adm-card-2);margin-bottom:14px;line-height:1.75">' + html + '</div>';
  }

  function kpi(icon, color, label, id, sub) {
    return '<div class="kpi">' +
      '<div class="k-top"><span class="k-icon' + (color ? ' ' + color : '') + '">' + A.icon(icon) + '</span>' +
      '<span class="k-label">' + esc(label) + '</span></div>' +
      '<div class="k-value" id="' + id + '">—</div>' +
      '<div class="k-sub">' + esc(sub || '') + '</div>' +
      '</div>';
  }

  var PAGE_HTML =
    '<section class="kpi-grid fixed-6">' +
      kpi('book', '', 'V2 题目', 's-total', '题库题目总数') +
      kpi('check', 'green', '已核验', 's-verified', '可参与模糊命中') +
      kpi('clock', 'amber', '待核验', 's-pending', '等待管理员审核') +
      kpi('alert', 'red', '冲突', 's-conflict', '答案存在冲突') +
      kpi('message', 'teal', '待处理反馈', 's-feedback', '用户反馈待处理') +
      kpi('refresh', '', '待补写', 's-outbox', '待补写题目') +
    '</section>' +

    '<div class="adm-toolbar" style="margin-bottom:16px">' +
      '<div class="adm-tabs" id="qaTabs">' +
        '<button class="adm-tab on" type="button" data-pane="review">待审 / 题目</button>' +
        '<button class="adm-tab" type="button" data-pane="courses">课程</button>' +
        '<button class="adm-tab" type="button" data-pane="feedback">反馈</button>' +
        '<button class="adm-tab" type="button" data-pane="models">AI 模型</button>' +
        '<button class="adm-tab" type="button" data-pane="legacy">旧题库（只读）</button>' +
        '<button class="adm-tab" type="button" data-pane="prompts">提示词</button>' +
      '</div>' +
    '</div>' +

    /* ===== 待审 / 题目 ===== */
    '<div id="pane-review">' +
      callout('只有「已核验」的题会参与模糊命中；「待核验」只允许同课程、同指纹精确复用。点「通过」前请确认勾选的选项就是正确答案 —— 题库存的是选项身份，不是屏幕字母。') +
      '<div class="panel">' +
        '<div class="panel-h">' +
          '<h2>题目列表</h2>' +
          '<div class="grow"></div>' +
          '<div class="adm-toolbar">' +
            '<select id="q-course" class="adm-select auto" style="min-width:150px"><option value="">全部课程</option></select>' +
            '<select id="q-status" class="adm-select auto" style="min-width:120px">' +
              '<option value="">全部状态</option>' +
              '<option value="pending">待核验</option>' +
              '<option value="verified">已核验</option>' +
              '<option value="conflict">冲突</option>' +
              '<option value="rejected">已剔除</option>' +
            '</select>' +
          '</div>' +
        '</div>' +
        '<div class="panel-b flush" id="q-list"><div class="adm-loading">加载中…</div></div>' +
      '</div>' +
    '</div>' +

    /* ===== 课程 ===== */
    '<div id="pane-courses" class="hidden">' +
      callout('课程是题库的隔离边界：同一道题在两门课里是两条记录，答案互不影响。「公开」= 所有登录用户可选；「受限」= 只有下面的授权用户可选（管理员始终可选）。') +
      '<div class="panel">' +
        '<div class="panel-h"><h2>课程列表</h2></div>' +
        '<div class="panel-b flush" id="course-list"><div class="adm-loading">加载中…</div></div>' +
      '</div>' +
      '<div class="panel">' +
        '<div class="panel-h"><h2>新增 / 修改课程</h2><span class="sub">课程 ID 建好后不要改</span></div>' +
        '<div class="panel-b">' +
          '<div class="adm-form-grid">' +
            '<div class="adm-field" style="margin-bottom:0"><label>课程 ID（稳定，客户端只认它）</label>' +
              '<input id="c-id" class="adm-input" placeholder="cs-basic"></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>显示名称</label>' +
              '<input id="c-name" class="adm-input" placeholder="计算机基础"></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>可见性</label>' +
              '<select id="c-visibility" class="adm-select">' +
                '<option value="all">公开（所有登录用户）</option>' +
                '<option value="restricted">受限（按用户授权）</option>' +
              '</select></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>排序（越小越靠前）</label>' +
              '<input id="c-sort" class="adm-input" type="number" value="0"></div>' +
          '</div>' +
          '<div style="margin-top:14px">' +
            '<label class="adm-check"><input id="c-enabled" type="checkbox" checked><span>启用</span></label>' +
          '</div>' +
          '<div class="adm-toolbar" style="margin-top:14px">' +
            '<button class="admin-btn primary" id="saveCourseBtn" type="button">保存课程</button><button class="admin-btn" id="newCourseBtn" type="button">新建另一门课程</button>' +
            '<span class="adm-hint">课程 ID 只能用小写字母、数字、下划线和短横线，建好后不要改。</span>' +
          '</div>' +
        '</div>' +
      '</div>' +
      '<div class="panel">' +
        '<div class="panel-h"><h2>课程授权</h2></div>' +
        '<div class="panel-b">' +
          '<div class="adm-form-grid">' +
            '<div class="adm-field" style="margin-bottom:0"><label>课程</label>' +
              '<select id="g-course" class="adm-select"></select></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>用户 ID</label>' +
              '<input id="g-user" class="adm-input" type="number" placeholder="在「用户管理」里查看 ID"></div>' +
          '</div>' +
          '<div class="adm-toolbar" style="margin-top:14px">' +
            '<button class="admin-btn primary" id="grantBtn" type="button">授权</button>' +
            '<button class="admin-btn danger" id="revokeBtn" type="button">取消授权</button>' +
            '<span class="adm-hint" id="g-list">已授权：—</span>' +
          '</div>' +
        '</div>' +
      '</div>' +
    '</div>' +

    /* ===== 反馈 ===== */
    '<div id="pane-feedback" class="hidden">' +
      callout('用户点「答案有误」时，题目会立刻从 verified 转为 conflict，停止继续复用。核对后可在「待审 / 题目」里重新通过，或在这里把反馈标记为已处理。') +
      '<div class="panel">' +
        '<div class="panel-h">' +
          '<h2>反馈列表</h2>' +
          '<div class="grow"></div>' +
          '<select id="f-status" class="adm-select auto" style="min-width:120px">' +
            '<option value="">全部</option>' +
            '<option value="open">待处理</option>' +
            '<option value="resolved">已处理</option>' +
            '<option value="dismissed">已忽略</option>' +
          '</select>' +
        '</div>' +
        '<div class="panel-b flush" id="f-list"><div class="adm-loading">加载中…</div></div>' +
      '</div>' +
    '</div>' +

    /* ===== AI 模型 ===== */
    '<div id="pane-models" class="hidden">' +
      callout('API Key 存在服务端数据库，客户端永远拿不到。<b>base_url 要填到域名级别</b>（如 <span class="adm-mono">https://api.deepseek.com</span>），程序会自动拼 <span class="adm-mono">/chat/completions</span>。V2 的文本作答默认取排序最靠前的启用模型；视觉转录取「多模态」模型。') +
      '<div class="panel">' +
        '<div class="panel-h"><h2>已配置的模型</h2></div>' +
        '<div class="panel-b flush" id="model-list"><div class="adm-loading">加载中…</div></div>' +
      '</div>' +
      '<div class="panel">' +
        '<div class="panel-h"><h2>新增 / 修改模型</h2></div>' +
        '<div class="panel-b">' +
          '<div class="adm-form-grid" style="grid-template-columns:repeat(auto-fit,minmax(240px,1fr))">' +
            '<div class="adm-field" style="margin-bottom:0"><label>模型 ID</label>' +
              '<input id="m-id" class="adm-input" placeholder="deepseek-chat"></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>显示名称</label>' +
              '<input id="m-name" class="adm-input" placeholder="DeepSeek 对话"></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>接口地址 base_url</label>' +
              '<input id="m-base" class="adm-input" placeholder="https://api.deepseek.com"></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>模型名（请求体里的 model）</label>' +
              '<input id="m-model" class="adm-input" placeholder="deepseek-chat"></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>API Key</label>' +
              '<input id="m-key" class="adm-input" type="password" placeholder="sk-..."></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>能力（AI 识图要选「多模态」）</label>' +
              '<select id="m-role" class="adm-select">' +
                '<option value="fast">文本（只能读题干）</option>' +
                '<option value="vision">多模态（能读截图）</option>' +
              '</select></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>排序（越小越靠前）</label>' +
              '<input id="m-sort" class="adm-input" type="number" value="0"></div>' +
          '</div>' +
          '<div style="margin-top:14px">' +
            '<label class="adm-check"><input id="m-enabled" type="checkbox" checked><span>启用</span></label>' +
          '</div>' +
          '<div class="adm-toolbar" style="margin-top:14px">' +
            '<button class="admin-btn primary" id="saveModelBtn" type="button">保存模型</button>' +
            '<span class="adm-hint">保存后客户端不需要选模型，服务端自动使用。</span>' +
          '</div>' +
        '</div>' +
      '</div>' +
    '</div>' +

    /* ===== 旧题库 ===== */
    '<div id="pane-legacy" class="hidden">' +
      callout('这是 V1 的历史库，仅供查看和清理；新客户端已经不再读写这里。旧版上报会进入隔离区（<span class="adm-mono">qa_legacy_quarantine</span>），不会出现在这个列表里。需要把旧题迁到 V2，请在后端执行 <span class="adm-mono">python -m app.migrate_v2</span>。') +
      '<div class="panel">' +
        '<div class="panel-h">' +
          '<h2>V1 题目</h2>' +
          '<div class="grow"></div>' +
          '<select id="l-status" class="adm-select auto" style="min-width:130px">' +
            '<option value="">全部</option>' +
            '<option value="pending">待验证</option>' +
            '<option value="verified">已验证</option>' +
            '<option value="conflict">答案冲突</option>' +
            '<option value="rejected">已剔除</option>' +
          '</select>' +
        '</div>' +
        '<div class="panel-b flush" id="legacy-list"><div class="adm-loading">加载中…</div></div>' +
      '</div>' +
    '</div>' +

    /* ===== 提示词 ===== */
    '<div id="pane-prompts" class="hidden">' +
      callout('提示词由服务端统一管理，客户端不可修改 —— 用户把提示词改坏了会直接产生脏题库。可用占位符：<span class="adm-mono">{{type}}</span> <span class="adm-mono">{{stem}}</span> <span class="adm-mono">{{options}}</span>。要求模型只输出 JSON，程序会解析并按选项做校验。') +
      '<div class="panel">' +
        '<div class="panel-h"><h2>当前提示词</h2></div>' +
        '<div class="panel-b flush" id="prompt-list"><div class="adm-loading">加载中…</div></div>' +
      '</div>' +
      '<div class="panel">' +
        '<div class="panel-h"><h2>新增版本</h2></div>' +
        '<div class="panel-b">' +
          '<div class="adm-field" style="max-width:360px"><label>适用题型</label>' +
            '<select id="p-type" class="adm-select">' +
              '<option value="default">default（所有题型兜底）</option>' +
              '<option value="choice">choice（单选）</option>' +
              '<option value="multi">multi（多选）</option>' +
              '<option value="judge">judge（判断）</option>' +
              '<option value="fill">fill（填空）</option>' +
              '<option value="short">short（简答）</option>' +
            '</select></div>' +
          '<div class="adm-field"><label>模板内容</label>' +
            '<textarea id="p-template" class="adm-textarea" rows="14" placeholder="你是答题助手…"></textarea></div>' +
          '<div class="adm-toolbar">' +
            '<button class="admin-btn primary" id="savePromptBtn" type="button">保存为新版本</button>' +
            '<span class="adm-hint">保存后立即生效（取该题型版本号最大的那条）。</span>' +
          '</div>' +
        '</div>' +
      '</div>' +
    '</div>';

  /* ---------------- 统计 ---------------- */
  async function loadStats() {
    try {
      var d = await api('/api/v2/qa/admin/stats');
      $('s-total').textContent = d.total != null ? d.total : 0;
      $('s-verified').textContent = d.verified != null ? d.verified : 0;
      $('s-pending').textContent = d.pending != null ? d.pending : 0;
      $('s-conflict').textContent = d.conflict != null ? d.conflict : 0;
      $('s-feedback').textContent = d.open_feedback != null ? d.open_feedback : 0;
      $('s-outbox').textContent = d.outbox != null ? d.outbox : 0;
    } catch (e) {
      if (e && e.message === 'NO_AUTH') location.href = '/';
    }
  }

  /* ---------------- 课程 ---------------- */
  async function loadCourses() {
    try {
      var d = await api('/api/v2/qa/admin/courses');
      COURSES = d.items || [];
      var box = $('course-list');
      if (!COURSES.length) {
        box.innerHTML = '<div class="empty-state">还没有课程。先在下面建一门，客户端才能选课搜题。</div>';
        return;
      }
      var rows = COURSES.map(function (c) {
        return '<tr>' +
          '<td class="adm-mono">' + esc(c.id) + '</td>' +
          '<td>' + esc(c.name) + '</td>' +
          '<td>' + (c.visibility === 'restricted' ? '<span class="badge amber">受限</span>' : '<span class="badge teal">公开</span>') + '</td>' +
          '<td>' + (c.enabled ? '<span class="badge green">启用</span>' : '<span class="badge gray">停用</span>') + '</td>' +
          '<td class="num adm-mono">' + esc(c.sort) + '</td>' +
          '<td style="white-space:nowrap">' +
            '<button class="admin-btn sm" type="button" data-act="edit-course" data-id="' + esc(c.id) + '">编辑</button> ' +
            '<button class="admin-btn danger sm" type="button" data-act="del-course" data-id="' + esc(c.id) + '">停用/删除</button>' +
          '</td>' +
        '</tr>';
      }).join('');
      box.innerHTML = '<div class="adm-table-wrap"><table class="adm-table">' +
        '<thead><tr><th>ID</th><th>名称</th><th>可见性</th><th>状态</th><th>排序</th><th></th></tr></thead>' +
        '<tbody>' + rows + '</tbody></table></div>';
      fillCourseSelects();
    } catch (e) {}
  }

  function fillCourseSelects() {
    var opts = COURSES.map(function (c) {
      return '<option value="' + esc(c.id) + '">' + esc(c.name) + ' (' + esc(c.id) + ')</option>';
    }).join('');
    var q = $('q-course'), g = $('g-course');
    if (q) {
      var cur = q.value;
      q.innerHTML = '<option value="">全部课程</option>' + opts;
      q.value = cur;
    }
    if (g) g.innerHTML = opts;
    if (g && g.value) loadGrants();
  }

  function editCourse(c) {
    if(!mayReplace('course'))return;
    $('c-id').value = c.id; $('c-id').readOnly=true;
    $('c-name').value = c.name;
    $('c-visibility').value = c.visibility || 'all';
    $('c-enabled').checked = !!c.enabled;
    $('c-sort').value = c.sort || 0;
    baselines.course=snapshot('course');focusForm('c-name');
  }

  async function saveCourse() {
    var submitted=snapshot('course'),scope=routeScope;
    var id = String($('c-id').value || '').trim();
    if (!id) { A.toast('课程 ID 不能为空'); return; }
    try {
      await api('/api/v2/qa/admin/courses', jsonBody({
        id: id,
        name: String($('c-name').value || '').trim() || id,
        visibility: $('c-visibility').value,
        enabled: $('c-enabled').checked,
        sort: parseInt($('c-sort').value || '0', 10)
      }));
      markSaved('course',submitted,scope);if(snapshot('course')===submitted)$('c-id').readOnly=true;A.toast('已保存', 'ok');
      loadCourses(); loadStats();
    } catch (e) { A.toast('保存失败：' + (e && e.message || e), 'err'); }
  }

  async function delCourse(id) {
    var ok = await A.confirm('确定停用/删除课程 ' + id + '？有题目时只会停用。', { title: '停用/删除课程', danger: true });
    if (!ok) return;
    try {
      var d = await api('/api/v2/qa/admin/courses/' + encodeURIComponent(id), { method: 'DELETE' });
      A.toast(d.disabled ? ('已停用（' + d.questions + ' 道题保留）') : '已删除', 'ok');
      loadCourses(); loadStats();
    } catch (e) { A.toast('失败：' + (e && e.message || e), 'err'); }
  }

  async function loadGrants() {
    var cid = $('g-course').value;
    if (!cid) return;
    try {
      var d = await api('/api/v2/qa/admin/courses/' + encodeURIComponent(cid) + '/grants');
      $('g-list').textContent = '已授权：' + ((d.user_ids || []).join(', ') || '—');
    } catch (e) {}
  }

  async function setGrant(allowed) {
    var cid = $('g-course').value;
    var uid = parseInt($('g-user').value || '0', 10);
    if (!cid || !uid) { A.toast('请选择课程并填写用户 ID'); return; }
    try {
      await api('/api/v2/qa/admin/courses/' + encodeURIComponent(cid) + '/grants', jsonBody({ user_id: uid, allowed: allowed }));
      A.toast(allowed ? '已授权' : '已取消授权', 'ok');
      loadGrants();
    } catch (e) { A.toast('失败：' + (e && e.message || e), 'err'); }
  }

  /* ---------------- 题目 / 审核 ---------------- */
  function optionsHtml(qid, options, selectedIds) {
    /* 勾选框的 name 用 q<id>，审核时按题收集。 */
    return (options || []).map(function (o) {
      var checked = (selectedIds || []).indexOf(o.option_id) >= 0 ? ' checked' : '';
      return '<label class="adm-check" style="display:flex;align-items:flex-start;gap:7px;padding:2px 0;line-height:1.6">' +
        '<input type="checkbox" data-q="' + esc(qid) + '" value="' + esc(o.option_id) + '"' + checked + ' style="margin-top:2px">' +
        '<span>' + esc(o.label) + '. ' + esc(o.text) + '</span>' +
      '</label>';
    }).join('');
  }

  async function loadReview() {
    var seq = ++reviewRead, box = $('q-list');
    if (!box) return;
    REVIEW_ITEMS = [];
    box.innerHTML = '<div class="adm-loading">正在加载当前筛选的题目…</div>';
    try {
      var cid = $('q-course').value;
      var st = $('q-status').value;
      var url = '/api/v2/qa/admin/questions?limit=200';
      if (cid) url += '&course_id=' + encodeURIComponent(cid);
      if (st) url += '&status=' + encodeURIComponent(st);

      var d = await api(url);
      if (seq !== reviewRead || !box.isConnected) return;
      REVIEW_ITEMS = d.items || [];
      if (!REVIEW_ITEMS.length) {
        box.innerHTML = '<div class="empty-state">这个条件下还没有题目。客户端搜到新题、或 AI 作答后会落到这里。</div>';
        return;
      }
      var rows = REVIEW_ITEMS.map(function (q) {
        var rev = q.revision || {};
        var selected = rev.answer_option_ids || [];
        var answerTexts = (rev.answer_texts || []).map(function (t) { return esc(t); }).join('、');
        return '<tr>' +
          '<td>' +
            '<div style="font-size:13px;line-height:1.7;max-width:360px">' + esc(q.stem) + '</div>' +
            '<div style="color:var(--adm-muted);font-size:12px;line-height:1.9;margin-top:4px">' +
              optionsHtml(q.id, q.options, selected) + '</div>' +
          '</td>' +
          '<td class="adm-mono">' + esc(q.course_id) + '<br>' + esc(q.type) + '</td>' +
          '<td><b>' + esc(selected.join(',')) + '</b><br><span class="adm-mono">' + answerTexts + '</span></td>' +
          '<td>' + statusBadge(q.status) + '<br><span class="adm-mono">v' + esc(q.version != null ? q.version : '') + '</span></td>' +
          '<td class="adm-mono">' + esc(rev.source || '') +
            (rev.model ? '<br>' + esc(rev.model) : '') +
            (rev.confidence != null ? '<br>conf ' + Number(rev.confidence).toFixed(2) : '') + '</td>' +
          '<td class="num adm-mono">' + esc(q.hit_count) + '</td>' +
          '<td style="white-space:nowrap">' +
            '<button class="admin-btn primary sm" type="button" data-act="review" data-id="' + esc(q.id) + '" data-status="verified">按勾选通过</button> ' +
            '<button class="admin-btn sm" type="button" data-act="review" data-id="' + esc(q.id) + '" data-status="conflict">冲突</button> ' +
            '<button class="admin-btn danger sm" type="button" data-act="review" data-id="' + esc(q.id) + '" data-status="rejected">剔除</button>' +
          '</td>' +
        '</tr>';
      }).join('');
      box.innerHTML = '<div class="adm-table-wrap"><table class="adm-table">' +
        '<thead><tr><th style="width:30%">题干 / 选项</th><th>课程</th><th>答案</th><th>状态</th><th>来源</th><th>命中</th><th></th></tr></thead>' +
        '<tbody>' + rows + '</tbody></table></div>';
    } catch (e) {
      if (seq !== reviewRead || !box.isConnected) return;
      box.innerHTML = '<div class="empty-state">题目加载失败：' + esc(e.message || '网络错误') +
        ' <button class="admin-btn sm" type="button" data-act="retry-review">重试</button></div>';
    }
  }

  function pickedOptions(qid) {
    return A.qsa('input[data-q="' + String(qid) + '"]:checked', rootEl).map(function (el) { return el.value; });
  }

  async function review(qid, status) {
    var ids = pickedOptions(qid);
    var row = null;
    for (var i = 0; i < REVIEW_ITEMS.length; i++) {
      if (String(REVIEW_ITEMS[i].id) === String(qid)) { row = REVIEW_ITEMS[i]; break; }
    }
    var hasOptions = !!(row && (row.options || []).length);

    if (status === 'verified' && hasOptions && !ids.length) {
      A.toast('先勾选正确答案对应的选项');
      return;
    }
    var body = { status: status };
    if (status === 'verified') body.answer_option_ids = ids;
    try {
      await api('/api/v2/qa/admin/questions/' + encodeURIComponent(qid) + '/review', jsonBody(body));
      A.toast('已更新', 'ok');
      loadReview(); loadStats();
    } catch (e) { A.toast('失败：' + (e && e.message || e), 'err'); }
  }

  /* ---------------- 反馈 ---------------- */
  async function loadFeedback() {
    try {
      var st = $('f-status').value;
      var d = await api('/api/v2/qa/admin/feedback?limit=200' + (st ? '&status=' + encodeURIComponent(st) : ''));
      var items = d.items || [];
      var box = $('f-list');
      if (!items.length) {
        box.innerHTML = '<div class="empty-state">没有反馈。</div>';
        return;
      }
      var rows = items.map(function (f) {
        return '<tr>' +
          '<td>' +
            '<div style="font-size:13px;line-height:1.7;max-width:320px">' + esc(f.stem || ('#' + f.question_id)) + '</div>' +
            '<span class="adm-mono">#' + esc(f.question_id) + ' · ' + esc(f.question_status || '') + '</span>' +
          '</td>' +
          '<td class="adm-mono">' + esc(f.course_id || '') + '</td>' +
          '<td>' + (f.kind === 'wrong' ? '<span class="badge red">答案有误</span>' : '<span class="badge green">确认</span>') + '</td>' +
          '<td style="color:var(--adm-muted);font-size:12px;line-height:1.7;max-width:280px">' + esc(f.note || '—') + '</td>' +
          '<td>' + statusBadge(f.status) + '</td>' +
          '<td style="white-space:nowrap">' +
            '<button class="admin-btn sm" type="button" data-act="handle-feedback" data-id="' + esc(f.id) + '" data-action="resolved">已处理</button> ' +
            '<button class="admin-btn sm ghost" type="button" data-act="handle-feedback" data-id="' + esc(f.id) + '" data-action="dismissed">忽略</button>' +
          '</td>' +
        '</tr>';
      }).join('');
      box.innerHTML = '<div class="adm-table-wrap"><table class="adm-table">' +
        '<thead><tr><th>题目</th><th>课程</th><th>类型</th><th>说明</th><th>状态</th><th></th></tr></thead>' +
        '<tbody>' + rows + '</tbody></table></div>';
    } catch (e) {}
  }

  async function handleFeedback(id, action) {
    try {
      await api('/api/v2/qa/admin/feedback/' + encodeURIComponent(id), jsonBody({ action: action }));
      A.toast('已更新', 'ok');
      loadFeedback(); loadStats();
    } catch (e) { A.toast('失败：' + (e && e.message || e), 'err'); }
  }

  /* ---------------- 模型 ---------------- */
  async function loadModels() {
    try {
      var d = await api('/api/v1/qa/admin/models');
      MODELS = d.items || [];
      var box = $('model-list');
      if (!MODELS.length) {
        box.innerHTML = '<div class="empty-state">还没有配置模型。填下面的表单添加一个，否则搜题只会查题库、不会问 AI。</div>';
        return;
      }
      var rows = MODELS.map(function (m) {
        var key = m.api_key
          ? '••••' + esc(String(m.api_key).slice(-4))
          : '<span style="color:var(--adm-red)">未填</span>';
        return '<tr>' +
          '<td class="adm-mono">' + esc(m.id) + '</td>' +
          '<td>' + esc(m.name) + '</td>' +
          '<td class="adm-mono">' + esc(m.base_url) + '</td>' +
          '<td class="adm-mono">' + esc(m.model_name) + '</td>' +
          '<td>' + (m.role === 'vision'
            ? '<span class="badge teal">多模态</span>'
            : '<span class="badge gray">' + esc(m.role || 'fast') + '</span>') + '</td>' +
          '<td class="adm-mono">' + key + '</td>' +
          '<td>' + (m.enabled ? '<span class="badge green">启用</span>' : '<span class="badge gray">停用</span>') + '</td>' +
          '<td style="white-space:nowrap">' +
            '<button class="admin-btn sm" type="button" data-act="edit-model" data-id="' + esc(m.id) + '">编辑</button> ' +
            '<button class="admin-btn danger sm" type="button" data-act="del-model" data-id="' + esc(m.id) + '">删除</button>' +
          '</td>' +
        '</tr>';
      }).join('');
      box.innerHTML = '<div class="adm-table-wrap"><table class="adm-table">' +
        '<thead><tr><th>ID</th><th>名称</th><th>地址</th><th>模型</th><th>能力</th><th>Key</th><th>状态</th><th></th></tr></thead>' +
        '<tbody>' + rows + '</tbody></table></div>';
    } catch (e) {}
  }

  function editModel(m) {
    if(!mayReplace('model'))return;
    $('m-id').value = m.id;
    $('m-name').value = m.name;
    $('m-base').value = m.base_url;
    $('m-model').value = m.model_name;
    $('m-key').value = m.api_key || '';
    $('m-enabled').checked = !!m.enabled;
    $('m-role').value = m.role === 'vision' ? 'vision' : 'fast';
    $('m-sort').value = m.sort || 0;
    baselines.model=snapshot('model');focusForm('m-name');
  }

  async function saveModel() {
    var submitted=snapshot('model'),scope=routeScope;
    var id = String($('m-id').value || '').trim();
    if (!id) { A.toast('模型 ID 不能为空'); return; }
    try {
      await api('/api/v1/qa/admin/models', jsonBody({
        id: id,
        name: String($('m-name').value || '').trim() || id,
        base_url: String($('m-base').value || '').trim(),
        model_name: String($('m-model').value || '').trim() || id,
        api_key: String($('m-key').value || '').trim(),
        role: $('m-role').value || 'fast',
        enabled: $('m-enabled').checked,
        sort: parseInt($('m-sort').value || '0', 10)
      }));
      markSaved('model',submitted,scope);A.toast('已保存', 'ok');
      loadModels(); loadStats();
    } catch (e) { A.toast('保存失败：' + (e && e.message || e), 'err'); }
  }

  async function delModel(id) {
    var ok = await A.confirm('确定删除模型 ' + id + '？', { title: '删除模型', danger: true });
    if (!ok) return;
    try {
      await api('/api/v1/qa/admin/models/' + encodeURIComponent(id), { method: 'DELETE' });
      A.toast('已删除', 'ok');
      loadModels();
    } catch (e) { A.toast('删除失败：' + (e && e.message || e), 'err'); }
  }

  /* ---------------- 旧题库 ---------------- */
  async function loadLegacy() {
    try {
      var st = $('l-status').value;
      var d = await api('/api/v1/qa/admin/questions?limit=200' + (st ? '&status=' + encodeURIComponent(st) : ''));
      var items = d.items || [];
      var box = $('legacy-list');
      if (!items.length) {
        box.innerHTML = '<div class="empty-state">旧题库是空的。</div>';
        return;
      }
      var rows = items.map(function (q) {
        var opts = (q.options || []).map(function (o) { return esc(o.key + '. ' + o.text); }).join('<br>') || '—';
        return '<tr>' +
          '<td><div style="font-size:13px;line-height:1.7;max-width:340px">' + esc(q.stem) + '</div></td>' +
          '<td style="color:var(--adm-muted);font-size:12px;line-height:1.9">' + opts + '</td>' +
          '<td><b>' + esc(q.answer_letter || '') + '</b> ' + esc(q.answer_text || '') + '</td>' +
          '<td>' + statusBadge(q.status) + '</td>' +
          '<td class="num adm-mono">' + esc(q.hit_count) + '</td>' +
          '<td style="white-space:nowrap">' +
            (q.status !== 'verified'
              ? '<button class="admin-btn sm" type="button" data-act="legacy-status" data-id="' + esc(q.id) + '" data-status="verified">通过</button> '
              : '') +
            (q.status !== 'rejected'
              ? '<button class="admin-btn sm" type="button" data-act="legacy-status" data-id="' + esc(q.id) + '" data-status="rejected">剔除</button> '
              : '') +
            '<button class="admin-btn danger sm" type="button" data-act="legacy-del" data-id="' + esc(q.id) + '">删除</button>' +
          '</td>' +
        '</tr>';
      }).join('');
      box.innerHTML = '<div class="adm-table-wrap"><table class="adm-table">' +
        '<thead><tr><th style="width:34%">题干</th><th>选项</th><th>答案</th><th>状态</th><th>命中</th><th></th></tr></thead>' +
        '<tbody>' + rows + '</tbody></table></div>';
    } catch (e) {}
  }

  async function legacyStatus(id, status) {
    try {
      await api('/api/v1/qa/admin/questions/' + encodeURIComponent(id) + '/status', jsonBody({ status: status }));
      A.toast('已更新', 'ok');
      loadLegacy();
    } catch (e) { A.toast('失败：' + (e && e.message || e), 'err'); }
  }

  async function legacyDel(id) {
    var ok = await A.confirm('确定删除这道旧题？相关投票和变体会一起删掉。', { title: '删除旧题', danger: true });
    if (!ok) return;
    try {
      await api('/api/v1/qa/admin/questions/' + encodeURIComponent(id), { method: 'DELETE' });
      A.toast('已删除', 'ok');
      loadLegacy();
    } catch (e) { A.toast('失败：' + (e && e.message || e), 'err'); }
  }

  /* ---------------- 提示词 ---------------- */
  async function loadPrompts() {
    try {
      var d = await api('/api/v1/qa/admin/prompts');
      var items = d.items || [];
      var box = $('prompt-list');
      if (!items.length) {
        box.innerHTML = '<div class="empty-state">还没有自定义提示词，正在使用内置默认模板。</div>';
        return;
      }
      box.innerHTML = items.map(function (p, idx) {
        var last = idx === items.length - 1;
        return '<div style="padding:14px 18px;' + (last ? '' : 'border-bottom:1px solid var(--adm-line-2);') + '">' +
          '<div style="display:flex;gap:8px;align-items:center;margin-bottom:8px;flex-wrap:wrap">' +
            '<b style="font-size:13px">' + esc(p.type) + '</b>' +
            '<span class="badge gray">v' + esc(p.version != null ? p.version : '') + '</span>' +
            (p.enabled ? '<span class="badge green">启用</span>' : '<span class="badge gray">停用</span>') +
          '</div>' +
          '<pre class="adm-mono" style="white-space:pre-wrap;line-height:1.7;max-height:220px;overflow:auto;margin:0;color:var(--adm-muted)">' + esc(p.template) + '</pre>' +
        '</div>';
      }).join('');
    } catch (e) {}
  }

  async function savePrompt() {
    var submitted=snapshot('prompt'),scope=routeScope;
    var tpl = String($('p-template').value || '').trim();
    if (!tpl) { A.toast('模板不能为空'); return; }
    try {
      var d = await api('/api/v1/qa/admin/prompts', jsonBody({ type: $('p-type').value, template: tpl }));
      markSaved('prompt',submitted,scope);
      if (d.version != null) A.toast('已保存为 v' + d.version, 'ok');
      else A.toast('已保存', 'ok');
      loadPrompts();
    } catch (e) { A.toast('保存失败：' + (e && e.message || e), 'err'); }
  }

  /* ---------------- 事件绑定 ---------------- */
  function onAct(container, handler) {
    if (!container) return;
    container.addEventListener('click', function (e) {
      var btn = e.target && e.target.closest ? e.target.closest('button[data-act]') : null;
      if (!btn) return;
      handler(btn.getAttribute('data-act'), btn);
    });
  }

  function bind(root) {
    $('qaRefreshBtn').addEventListener('click', loadAll);

    var tabs = root.querySelector('#qaTabs');
    tabs.addEventListener('click', function (e) {
      var btn = e.target && e.target.closest ? e.target.closest('.adm-tab') : null;
      if (!btn) return;
      var pane = btn.getAttribute('data-pane');
      A.qsa('.adm-tab', tabs).forEach(function (t) { t.classList.toggle('on', t === btn); });
      ['review', 'courses', 'feedback', 'models', 'legacy', 'prompts'].forEach(function (name) {
        var el = $('pane-' + name);
        if (el) el.classList.toggle('hidden', name !== pane);
      });
    });

    $('q-course').addEventListener('change', loadReview);
    $('q-list').addEventListener('click', function (e) {
      if (e.target.closest('[data-act="retry-review"]')) loadReview();
    });
    $('q-status').addEventListener('change', loadReview);
    $('f-status').addEventListener('change', loadFeedback);
    $('l-status').addEventListener('change', loadLegacy);
    $('g-course').addEventListener('change', loadGrants);

    $('newCourseBtn').addEventListener('click',function(){
      if(!mayReplace('course'))return;
      $('c-id').readOnly=false;$('c-id').value='';$('c-name').value='';$('c-visibility').value='all';$('c-sort').value='0';$('c-enabled').checked=true;
      baselines.course=snapshot('course');focusForm('c-id');
    });
    $('saveCourseBtn').addEventListener('click',function(){A.once('qa:saveCourse',this,saveCourse);});
    $('grantBtn').addEventListener('click', function () { setGrant(true); });
    $('revokeBtn').addEventListener('click', function () { setGrant(false); });
    $('saveModelBtn').addEventListener('click',function(){A.once('qa:saveModel',this,saveModel);});
    $('savePromptBtn').addEventListener('click',function(){A.once('qa:savePrompt',this,savePrompt);});

    onAct($('q-list'), function (act, btn) {
      if (act === 'review') review(btn.getAttribute('data-id'), btn.getAttribute('data-status'));
    });
    onAct($('course-list'), function (act, btn) {
      var id = btn.getAttribute('data-id');
      if (act === 'edit-course') {
        for (var i = 0; i < COURSES.length; i++) {
          if (String(COURSES[i].id) === String(id)) { editCourse(COURSES[i]); break; }
        }
      } else if (act === 'del-course') {
        delCourse(id);
      }
    });
    onAct($('f-list'), function (act, btn) {
      if (act === 'handle-feedback') handleFeedback(btn.getAttribute('data-id'), btn.getAttribute('data-action'));
    });
    onAct($('model-list'), function (act, btn) {
      var id = btn.getAttribute('data-id');
      if (act === 'edit-model') {
        for (var i = 0; i < MODELS.length; i++) {
          if (String(MODELS[i].id) === String(id)) { editModel(MODELS[i]); break; }
        }
      } else if (act === 'del-model') {
        delModel(id);
      }
    });
    onAct($('legacy-list'), function (act, btn) {
      var id = btn.getAttribute('data-id');
      if (act === 'legacy-status') legacyStatus(id, btn.getAttribute('data-status'));
      else if (act === 'legacy-del') legacyDel(id);
    });
  }

  function loadAll() {
    return Promise.all([loadStats(), loadCourses(), loadReview(), loadFeedback(), loadModels(), loadLegacy(), loadPrompts()]);
  }

  A.page('qa', {
    eyebrow: 'Content',
    title: '搜题题库',
    sub: '题库审核、课程授权、AI 模型与提示词管理',
    render: function (root,signal) {
      rootEl = root;routeScope=signal;
      COURSES = [];
      REVIEW_ITEMS = [];
      MODELS = [];
      root.innerHTML = PAGE_HTML;
      baselines={};Object.keys(formIds).forEach(function(name){baselines[name]=snapshot(name);});
      A.watchDraft(function(){return Object.keys(formIds).some(function(name){return snapshot(name)!==baselines[name];});});
      A.setHeader({
        actions: '<button class="admin-btn" id="qaRefreshBtn" type="button">' + A.icon('refresh') + '刷新</button>'
      });
      bind(root);
      loadAll();
    }
  });
})();
