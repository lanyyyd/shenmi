/* 管理后台 · AI 生图设置 */
(function () {
  'use strict';
  var A = window.Admin, $ = A.$;
  function esc(s) { return A.esc(s); }

  var TEXT_FIELDS = ['text_base_url', 'text_model', 'image_base_url', 'image_model',
    'prompt_system', 'prompt_template', 'style_suffix', 'extra_prompt', 'negative_prompt'];
  var NUM_FIELDS = ['daily_limit', 'retry_max', 'retry_backoff_sec', 'job_timeout_sec', 'text_temperature',
    'text_max_tokens', 'text_timeout_sec', 'image_timeout_sec'];
  var SELECT_FIELDS = ['store_size', 'dish_size'];
  var BOOL_FIELDS = ['enabled', 'auto_on_create'];
  var KEY_FIELDS = ['text_api_key', 'image_api_key'];

  var clearedKeys = {};
  var lastPrompt = '';

  function setMsg(t, err) {
    var el = $('msg');
    if (!el) return;
    el.textContent = t || '';
    el.className = 'adm-form-msg ' + (err ? 'err' : 'ok');
  }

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
  function toggleKey(id, btn) {
    var inp = $(id);
    var show = inp.type === 'password';
    inp.type = show ? 'text' : 'password';
    btn.textContent = show ? '隐藏' : '显示';
  }
  function clearKey(id) {
    $(id).value = '';
    clearedKeys[id] = true;
    setMsg('已清空 Key（记得点保存生效）');
  }

  function statusText(s) {
    return ({ queued: '排队中', running: '生成中', ok: '已完成', failed: '失败', canceled: '已取消' })[s] || s;
  }
  function statusClass(s) {
    return ({ queued: 'amber', running: 'teal', ok: 'green', failed: 'red', canceled: 'gray' })[s] || 'gray';
  }

  /* ---------- 配置加载 / 保存 ---------- */
  async function loadConfig() {
    setMsg('加载中…');
    try {
      var d = await A.api('/api/admin/ai-image-config');
      fillForm(d.config || {});
      renderReady(d.ready, d.config);
      renderStats(d.stats);
      setMsg('');
    } catch (e) {
      setMsg('加载失败：' + ((e && e.message) || '未知错误'), true);
    }
  }

  function fillForm(c) {
    var i, k, el;
    for (i = 0; i < TEXT_FIELDS.length; i++) {
      k = TEXT_FIELDS[i]; el = $(k);
      if (el) el.value = (c[k] != null ? c[k] : '');
    }
    for (i = 0; i < NUM_FIELDS.length; i++) {
      k = NUM_FIELDS[i]; el = $(k);
      if (el) el.value = (c[k] != null ? c[k] : '');
    }
    for (i = 0; i < SELECT_FIELDS.length; i++) {
      k = SELECT_FIELDS[i]; el = $(k);
      if (el && c[k]) {
        // 允许配置里是自定义值：没有对应 option 时补一个
        var has = Array.prototype.some.call(el.options, function (o) { return o.value === c[k]; });
        if (!has) el.add(new Option(c[k], c[k]));
        el.value = c[k];
      }
    }
    for (i = 0; i < BOOL_FIELDS.length; i++) setSwitch(BOOL_FIELDS[i], !!c[BOOL_FIELDS[i]]);
    for (i = 0; i < KEY_FIELDS.length; i++) {
      k = KEY_FIELDS[i]; el = $(k);
      if (el) {
        el.value = (c[k] != null ? c[k] : '');
        el.type = 'password';
      }
      delete clearedKeys[k];
    }
  }

  function renderReady(ready, c) {
    var t = $('readyTag');
    if (!t) return;
    t.textContent = ready ? '已就绪' : '未就绪';
    t.className = 'badge ' + (ready ? 'green' : 'gray');
  }

  function renderStats(s) {
    s = s || {};
    var bs = s.byStatus || {};
    var items = [
      { k: '排队', v: bs.queued || 0, cls: 'amber' },
      { k: '生成中', v: bs.running || 0, cls: 'teal' },
      { k: '成功', v: bs.ok || 0, cls: 'green' },
      { k: '失败', v: bs.failed || 0, cls: 'red' },
      { k: '已取消', v: bs.canceled || 0, cls: 'gray' },
      { k: '今日已生成', v: s.todayDone || 0, cls: '' }
    ];
    $('statBar').innerHTML = items.map(function (it) {
      return '<span class="badge ' + it.cls + '" style="padding:6px 11px;font-size:11.5px;font-weight:600">' + it.k +
        ' <b style="font-size:13px;margin-left:2px;font-variant-numeric:tabular-nums">' + esc(it.v) + '</b></span>';
    }).join('');
  }

  async function saveConfig() {
    var body = {}, i, k, raw, n;
    for (i = 0; i < TEXT_FIELDS.length; i++) {
      k = TEXT_FIELDS[i];
      body[k] = String($(k).value != null ? $(k).value : '').trim();
    }
    for (i = 0; i < BOOL_FIELDS.length; i++) body[BOOL_FIELDS[i]] = isSwitchOn(BOOL_FIELDS[i]);
    for (i = 0; i < SELECT_FIELDS.length; i++) body[SELECT_FIELDS[i]] = $(SELECT_FIELDS[i]).value;
    for (i = 0; i < NUM_FIELDS.length; i++) {
      k = NUM_FIELDS[i];
      raw = String($(k).value != null ? $(k).value : '').trim();
      n = Number(raw);
      if (raw === '' || !isFinite(n)) {
        setMsg('「' + k + '」需要填写有效数字', true);
        A.toast('保存失败', 'err');
        return;
      }
      body[k] = n;
    }
    for (i = 0; i < KEY_FIELDS.length; i++) {
      k = KEY_FIELDS[i];
      body[k] = $(k).value || '';
      body['clear_' + k] = !!clearedKeys[k];
    }
    var btn = $('saveBtn');
    btn.disabled = true;
    setMsg('保存中…');
    try {
      var d = await A.api('/api/admin/ai-image-config', A.jsonBody(body));
      fillForm(d.config || body);
      renderReady(d.ready, d.config);
      renderStats(d.stats);
      setMsg('✅ 已保存');
      A.toast('AI 生图配置已保存', 'ok');
      loadJobs();
    } catch (e) {
      setMsg('保存失败：' + ((e && e.message) || '未知错误'), true);
      A.toast('保存失败', 'err');
    } finally {
      btn.disabled = false;
    }
  }

  /* ---------- 测试 ---------- */
  async function testPrompt() {
    var name = ($('test_name').value || '').trim();
    if (!name) { A.toast('先填一个名称'); return; }
    var btn = $('testPromptBtn');
    btn.disabled = true;
    $('promptOut').textContent = '生成中…';
    try {
      var d = await A.api('/api/admin/ai-image/test-prompt', A.jsonBody({
        kind: $('test_kind').value,
        name: name,
        store: ($('test_store').value || '').trim()
      }));
      lastPrompt = d.prompt || '';
      $('promptOut').innerHTML = '<b>' + (d.source === 'model' ? '文本模型' : '内置模板') + '</b><br>' + esc(d.prompt);
    } catch (e) {
      $('promptOut').textContent = '失败：' + ((e && e.message) || '未知错误');
      lastPrompt = '';
    } finally {
      btn.disabled = false;
    }
  }

  async function testGenerate() {
    var name = ($('test_name').value || '').trim();
    if (!name && !lastPrompt) { A.toast('先填名称或生成提示词'); return; }
    var btn = $('testGenBtn');
    btn.disabled = true;
    A.toast('生图中，请稍候…');
    try {
      var body = {
        kind: $('test_kind').value,
        name: name,
        store: ($('test_store').value || '').trim()
      };
      if (lastPrompt) body.prompt = lastPrompt;
      var d = await A.api('/api/admin/ai-image/test-generate', A.jsonBody(body));
      $('previewImg').src = d.url + '?t=' + Date.now();
      $('previewPrompt').textContent = '提示词：' + d.prompt + '　尺寸：' + d.size;
      $('previewBox').style.display = 'block';
      A.toast('生图完成', 'ok');
    } catch (e) {
      A.toast('生图失败：' + ((e && e.message) || '未知错误'), 'err');
    } finally {
      btn.disabled = false;
    }
  }

  /* ---------- 扫描补全 ---------- */
  async function scan(dryRun) {
    var limit = Math.max(1, Math.min(500, Number($('scan_limit').value || 200)));
    var scope = $('scan_scope').value;
    if (!dryRun) {
      var ok = await A.confirm('确认把扫描到的无图对象全部加入生成队列？', {
        title: '全部入队', okText: '确认入队', cancelText: '取消'
      });
      if (!ok) return;
    }
    $('scanOut').textContent = dryRun ? '扫描中…' : '入队中…';
    try {
      var d = await A.api('/api/admin/ai-image/scan', A.jsonBody({ scope: scope, limit: limit, dryRun: dryRun }));
      var stores = d.stores || [], dishes = d.dishes || [];
      var line = '店铺 ' + stores.length + ' 个、菜品 ' + dishes.length + ' 个无图' +
        (dryRun ? '（预览，未入队）' : '，已入队 ' + d.queued + ' 条');
      var names = [];
      stores.forEach(function (x) { names.push(x.name); });
      dishes.forEach(function (x) { names.push(x.name); });
      names = names.slice(0, 20);
      $('scanOut').innerHTML = esc(line) + (names.length ? '<br>' + esc(names.join('、')) : '');
      if (!dryRun) loadJobs();
    } catch (e) {
      $('scanOut').textContent = '失败：' + ((e && e.message) || '未知错误');
    }
  }

  /* ---------- 队列 ---------- */
  async function loadJobs() {
    try {
      var d = await A.api('/api/admin/ai-image/jobs?limit=30');
      renderStats(d.stats);
      var jobs = d.jobs || [];
      if (!jobs.length) {
        $('jobRows').innerHTML = '<tr><td colspan="6" class="empty">暂无任务</td></tr>';
        return;
      }
      $('jobRows').innerHTML = jobs.map(function (j) {
        var kind = j.kind === 'store' ? '店铺' : '菜品';
        var ts = j.finished_at || j.updated_at || j.created_at;
        var ops = '';
        if (j.status === 'failed' || j.status === 'canceled') {
          ops += '<button type="button" class="admin-btn sm" data-act="retry" data-id="' + esc(j.id) + '">重试</button>';
        }
        if (j.status === 'queued' || j.status === 'running') {
          ops += '<button type="button" class="admin-btn sm danger" data-act="cancel" data-id="' + esc(j.id) + '">取消</button>';
        }
        return '<tr>' +
          '<td class="num">' + esc(j.id) + '</td>' +
          '<td>' + kind + ' #' + esc(j.target_id) + '</td>' +
          '<td><span class="badge ' + statusClass(j.status) + '">' + esc(statusText(j.status)) + '</span></td>' +
          '<td style="max-width:360px;color:var(--adm-muted);line-height:1.5;word-break:break-word">' + esc(j.prompt || j.error || '—') + '</td>' +
          '<td><span class="adm-mono">' + esc(A.fmtTime(ts)) + '</span></td>' +
          '<td>' + (ops ? '<div class="adm-toolbar" style="gap:6px">' + ops + '</div>' : '<span class="adm-mono">—</span>') + '</td>' +
        '</tr>';
      }).join('');
    } catch (e) {}
  }

  async function retryJob(id) {
    try {
      await A.api('/api/admin/ai-image/jobs/' + id + '/retry', { method: 'POST' });
      A.toast('已重新入队', 'ok');
    } catch (e) {
      A.toast('操作失败：' + ((e && e.message) || ''), 'err');
    }
    loadJobs();
  }

  async function cancelJob(id) {
    try {
      await A.api('/api/admin/ai-image/jobs/' + id + '/cancel', { method: 'POST' });
      A.toast('已取消', 'ok');
    } catch (e) {
      A.toast('操作失败：' + ((e && e.message) || ''), 'err');
    }
    loadJobs();
  }

  function bindSwitch(id) {
    $(id).addEventListener('click', function () {
      setSwitch(id, !isSwitchOn(id));
    });
  }

  var PAGE_HTML = [
    '<div class="adm-note" style="margin-bottom:14px">新建店铺/菜品且没有配图时自动入队：先用「文本模型」根据名称与店铺信息生成提示词，再用「生图模型」出图，压缩成 webp 后写回。默认关闭，填好模型与 Key 后再启用。</div>',

    /* 总开关 */
    '<section class="panel">',
      '<div class="panel-h"><h2>总开关</h2><div class="grow"></div><span class="badge gray" id="readyTag">未就绪</span></div>',
      '<div class="panel-b">',
        '<div class="adm-field">',
          '<div class="adm-check" style="gap:9px"><button type="button" class="adm-switch" id="enabled" role="switch" aria-checked="false" aria-label="启用 AI 自动配图"></button><span style="font-size:13px;font-weight:600">启用 AI 自动配图</span></div>',
          '<div class="adm-hint" style="margin-top:6px">关闭后不再处理队列；已生成的图片不受影响。</div>',
        '</div>',
        '<div class="adm-field">',
          '<div class="adm-check" style="gap:9px"><button type="button" class="adm-switch" id="auto_on_create" role="switch" aria-checked="false" aria-label="新建店铺/菜品时自动生成"></button><span style="font-size:13px;font-weight:600">新建店铺/菜品时自动生成</span></div>',
          '<div class="adm-hint" style="margin-top:6px">只对没有图片的新对象生效；用户自己上传过图片的永远不会被覆盖。</div>',
        '</div>',
        '<div class="adm-form-grid" style="margin-top:14px">',
          '<div class="adm-field" style="margin-bottom:0"><label for="daily_limit">每日生成上限（张）</label><input class="adm-input" id="daily_limit" type="number" min="1" step="1" placeholder="50"></div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="retry_max">失败重试次数</label><input class="adm-input" id="retry_max" type="number" min="0" step="1" placeholder="2"></div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="retry_backoff_sec">重试间隔（秒）</label><input class="adm-input" id="retry_backoff_sec" type="number" min="0" step="5" placeholder="20"></div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="job_timeout_sec">单条任务超时（秒）</label><input class="adm-input" id="job_timeout_sec" type="number" min="30" step="10" placeholder="120"></div>',
        '</div>',
      '</div>',
    '</section>',

    /* 文本模型 */
    '<section class="panel">',
      '<div class="panel-h"><h2>文本模型 · 生成提示词</h2><span class="sub">把店铺 / 菜品信息转成生图提示词</span></div>',
      '<div class="panel-b">',
        '<div class="adm-form-grid">',
          '<div class="adm-field" style="margin-bottom:0"><label for="text_base_url">接口地址（base_url）</label>',
            '<input class="adm-input" id="text_base_url" placeholder="https://api.deepseek.com">',
            '<div class="adm-hint" style="margin-top:6px">会自动拼 /chat/completions；也可以直接填完整地址。</div>',
          '</div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="text_model">模型名称</label>',
            '<input class="adm-input" id="text_model" list="textModels" placeholder="deepseek-chat">',
            '<datalist id="textModels">',
              '<option value="deepseek-chat"></option>',
              '<option value="gpt-4o-mini"></option>',
              '<option value="qwen-plus"></option>',
              '<option value="glm-4-flash"></option>',
            '</datalist>',
          '</div>',
        '</div>',
        '<div class="adm-field" style="margin-top:13px"><label for="text_api_key">API Key</label>',
          '<div style="display:flex;gap:8px;align-items:center">',
            '<input class="adm-input" id="text_api_key" type="password" placeholder="留空 / 保持掩码表示不修改" style="flex:1;min-width:0">',
            '<button type="button" class="admin-btn" id="textKeyToggle">显示</button>',
            '<button type="button" class="admin-btn danger" id="textKeyClear">清空</button>',
          '</div>',
          '<div class="adm-hint" style="margin-top:6px">文本模型不可用时会自动退回内置模板，出图流程不会中断。</div>',
        '</div>',
        '<div class="adm-form-grid" style="margin-top:13px">',
          '<div class="adm-field" style="margin-bottom:0"><label for="text_temperature">温度（temperature）</label><input class="adm-input" id="text_temperature" type="number" min="0" max="2" step="0.1" placeholder="0.7"></div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="text_max_tokens">最大 token</label><input class="adm-input" id="text_max_tokens" type="number" min="50" step="10" placeholder="200"></div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="text_timeout_sec">请求超时（秒）</label><input class="adm-input" id="text_timeout_sec" type="number" min="5" step="5" placeholder="30"></div>',
        '</div>',
      '</div>',
    '</section>',

    /* 生图模型 */
    '<section class="panel">',
      '<div class="panel-h"><h2>生图模型</h2><span class="sub">OpenAI 兼容接口</span></div>',
      '<div class="panel-b">',
        '<div class="adm-form-grid">',
          '<div class="adm-field" style="margin-bottom:0"><label for="image_base_url">接口地址（base_url）</label>',
            '<input class="adm-input" id="image_base_url" placeholder="https://api.openai.com/v1">',
            '<div class="adm-hint" style="margin-top:6px">OpenAI 兼容；会自动拼 /images/generations。</div>',
          '</div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="image_model">模型名称</label>',
            '<input class="adm-input" id="image_model" list="imgModels" placeholder="gpt-image-1">',
            '<datalist id="imgModels">',
              '<option value="sensenova-u1.5-lite"></option>',
              '<option value="gpt-image-1"></option>',
              '<option value="dall-e-3"></option>',
              '<option value="flux-schnell"></option>',
              '<option value="seedream-4.0"></option>',
            '</datalist>',
          '</div>',
        '</div>',
        '<div class="adm-field" style="margin-top:13px"><label for="image_api_key">API Key</label>',
          '<div style="display:flex;gap:8px;align-items:center">',
            '<input class="adm-input" id="image_api_key" type="password" placeholder="留空 / 保持掩码表示不修改" style="flex:1;min-width:0">',
            '<button type="button" class="admin-btn" id="imageKeyToggle">显示</button>',
            '<button type="button" class="admin-btn danger" id="imageKeyClear">清空</button>',
          '</div>',
        '</div>',
        '<div class="adm-form-grid" style="margin-top:13px">',
          '<div class="adm-field" style="margin-bottom:0"><label for="store_size">店铺封面尺寸</label>',
            '<select class="adm-select" id="store_size">',
              '<option value="2048x1536">2048x1536（3:2，2K）</option>',
              '<option value="1664x2496">1664x2496（2:3，2K）</option>',
              '<option value="1536x1024">1536x1024（4:3，gpt-image-1）</option>',
              '<option value="1792x1024">1792x1024（DALL·E 3 横向）</option>',
              '<option value="1024x768">1024x768（4:3 通用）</option>',
              '<option value="1024x1024">1024x1024（方图）</option>',
            '</select>',
          '</div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="dish_size">菜品图片尺寸</label>',
            '<select class="adm-select" id="dish_size">',
              '<option value="2048x2048">2048x2048（1:1，2K）</option>',
              '<option value="1664x2496">1664x2496（2:3，2K）</option>',
              '<option value="1024x1024">1024x1024（1:1）</option>',
              '<option value="1024x768">1024x768（4:3）</option>',
              '<option value="1536x1024">1536x1024</option>',
            '</select>',
          '</div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="image_timeout_sec">生图超时（秒）</label><input class="adm-input" id="image_timeout_sec" type="number" min="30" step="10" placeholder="90"></div>',
        '</div>',
      '</div>',
    '</section>',

    /* 提示词 */
    '<section class="panel">',
      '<div class="panel-h"><h2>提示词</h2><span class="sub">文本模型系统提示词与用户消息模板</span></div>',
      '<div class="panel-b">',
        '<div class="adm-field"><label for="prompt_system">文本模型的系统提示词</label>',
          '<textarea class="adm-textarea" id="prompt_system" rows="4"></textarea></div>',
        '<div class="adm-field"><label for="prompt_template">给文本模型的用户消息模板</label>',
          '<textarea class="adm-textarea" id="prompt_template" rows="5"></textarea>',
          '<div class="adm-hint" style="margin-top:6px">可用变量：{dish} 菜品名 / {store} 店铺名 / {location} 位置 / {siblings} 同店其他菜品。</div></div>',
        '<div class="adm-field"><label for="style_suffix">风格后缀（追加到每条提示词）</label>',
          '<textarea class="adm-textarea" id="style_suffix" rows="3"></textarea></div>',
        '<div class="adm-form-grid">',
          '<div class="adm-field" style="margin-bottom:0"><label for="extra_prompt">额外要求（可选）</label>',
            '<textarea class="adm-textarea" id="extra_prompt" rows="3" placeholder="例如：暖色调、木质桌面、浅景深"></textarea></div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="negative_prompt">负向约束</label>',
            '<textarea class="adm-textarea" id="negative_prompt" rows="3" placeholder="no text, no watermark, no logo, no people"></textarea></div>',
        '</div>',
      '</div>',
    '</section>',

    /* 测试 */
    '<section class="panel">',
      '<div class="panel-h"><h2>测试</h2><span class="sub">单次验证文本模型与生图模型</span></div>',
      '<div class="panel-b">',
        '<div class="adm-form-grid">',
          '<div class="adm-field" style="margin-bottom:0"><label for="test_kind">类型</label>',
            '<select class="adm-select" id="test_kind"><option value="dish">菜品</option><option value="store">店铺</option></select></div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="test_name">名称</label><input class="adm-input" id="test_name" placeholder="例如：麻婆豆腐"></div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="test_store">所属店铺（可空）</label><input class="adm-input" id="test_store" placeholder="例如：蜀香川菜馆"></div>',
        '</div>',
        '<div class="adm-toolbar" style="margin-top:14px">',
          '<button type="button" class="admin-btn" id="testPromptBtn">' + A.icon('sparkles') + '测试文本模型（只生成提示词）</button>',
          '<button type="button" class="admin-btn" id="testGenBtn">' + A.icon('image') + '测试生图（会消耗一次额度）</button>',
        '</div>',
        '<div class="adm-hint" id="promptOut" style="margin-top:12px"></div>',
        '<div id="previewBox" style="display:none;margin-top:12px">',
          '<img id="previewImg" alt="预览" style="max-width:320px;width:100%;border-radius:12px;border:1px solid var(--adm-line);display:block">',
          '<div class="adm-hint" id="previewPrompt" style="margin-top:8px;word-break:break-word"></div>',
        '</div>',
      '</div>',
    '</section>',

    /* 队列 */
    '<section class="panel">',
      '<div class="panel-h">',
        '<h2>队列与补全</h2>',
        '<span class="admin-live"><i></i>每 5 秒自动刷新</span>',
        '<div class="grow"></div>',
        '<button type="button" class="admin-btn" id="jobsRefreshBtn">' + A.icon('refresh') + '刷新</button>',
      '</div>',
      '<div class="panel-b">',
        '<div class="adm-toolbar" id="statBar" style="margin-bottom:14px"></div>',
        '<div class="adm-form-grid">',
          '<div class="adm-field" style="margin-bottom:0"><label for="scan_scope">扫描范围</label>',
            '<select class="adm-select" id="scan_scope">',
              '<option value="all">店铺 + 菜品</option>',
              '<option value="stores">仅店铺</option>',
              '<option value="dishes">仅菜品</option>',
            '</select></div>',
          '<div class="adm-field" style="margin-bottom:0"><label for="scan_limit">单次上限</label><input class="adm-input" id="scan_limit" type="number" min="1" max="500" value="200"></div>',
          '<div class="adm-field" style="margin-bottom:0;display:flex;align-items:flex-end;gap:8px">',
            '<button type="button" class="admin-btn" id="scanPreviewBtn">预览待补全</button>',
            '<button type="button" class="admin-btn primary" id="scanAllBtn">全部入队</button>',
          '</div>',
        '</div>',
        '<div class="adm-hint" id="scanOut" style="margin-top:12px"></div>',
        '<div class="adm-table-wrap" style="margin-top:14px">',
          '<table class="adm-table">',
            '<thead><tr><th>ID</th><th>对象</th><th>状态</th><th>提示词</th><th>时间</th><th>操作</th></tr></thead>',
            '<tbody id="jobRows"><tr><td colspan="6" class="empty">加载中…</td></tr></tbody>',
          '</table>',
        '</div>',
      '</div>',
    '</section>',

    '<div class="adm-toolbar" style="margin-top:2px">',
      '<button type="button" class="admin-btn primary" id="saveBtn">' + A.icon('check') + '保存配置</button>',
      '<button type="button" class="admin-btn" id="reloadBtn">' + A.icon('refresh') + '重新加载</button>',
    '</div>',
    '<div class="adm-form-msg" id="msg"></div>'
  ].join('');

  A.page('ai-image', {
    eyebrow: 'Community',
    title: 'AI 生图设置',
    sub: '自动配图：文本模型生成提示词 + 生图模型出图',
    render: function (root) {
      root.innerHTML = PAGE_HTML;

      clearedKeys = {};
      lastPrompt = '';

      bindSwitch('enabled');
      bindSwitch('auto_on_create');

      $('textKeyToggle').addEventListener('click', function () { toggleKey('text_api_key', this); });
      $('textKeyClear').addEventListener('click', function () { clearKey('text_api_key'); });
      $('imageKeyToggle').addEventListener('click', function () { toggleKey('image_api_key', this); });
      $('imageKeyClear').addEventListener('click', function () { clearKey('image_api_key'); });

      $('testPromptBtn').addEventListener('click', testPrompt);
      $('testGenBtn').addEventListener('click', testGenerate);

      $('scanPreviewBtn').addEventListener('click', function () { scan(true); });
      $('scanAllBtn').addEventListener('click', function () { scan(false); });
      $('jobsRefreshBtn').addEventListener('click', loadJobs);

      $('jobRows').addEventListener('click', function (e) {
        var b = e.target.closest ? e.target.closest('button[data-act]') : null;
        if (!b) return;
        var id = Number(b.getAttribute('data-id'));
        var act = b.getAttribute('data-act');
        if (act === 'retry') retryJob(id);
        else if (act === 'cancel') cancelJob(id);
      });

      $('saveBtn').addEventListener('click', saveConfig);
      $('reloadBtn').addEventListener('click', loadConfig);

      loadConfig();
      loadJobs();
      var timer = setInterval(loadJobs, 5000);
      A.onCleanup(function () { clearInterval(timer); });
    }
  });
})();
