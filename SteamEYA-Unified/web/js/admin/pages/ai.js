/* 管理后台 · AI 助手设置 */
(function () {
  'use strict';
  var A = window.Admin, $ = A.$;
  function esc(s) { return A.esc(s); }

  /* 表单字段（字符串/数字/布尔） */
  var TEXT_FIELDS = ['name', 'base_url', 'model', 'persona_private', 'persona_group', 'quiet_start', 'quiet_end', 'compress_model', 'quiz_course_id', 'quiz_ocr_model'];
  var NUM_FIELDS = ['active_gap_sec', 'active_daily_limit', 'max_context', 'max_tokens', 'temperature', 'cooldown_sec', 'group_daily_limit',
    'compress_threshold', 'compress_keep_tokens', 'compress_summary_max_tokens', 'model_context_window', 'model_max_output',
    'quiz_threshold', 'quiz_stem_min', 'quiz_ambiguity_gap', 'quiz_ocr_confidence_min', 'quiz_answer_max_tokens'];
  var BOOL_FIELDS = ['enabled', 'active_speak', 'auto_compress', 'quiz_enabled', 'quiz_allow_pending', 'quiz_search_all', 'quiz_store_answers', 'quiz_hit_prefix'];

  var MODEL_META = {};
  var ENABLED_MODELS = [];
  var EFFORT_STYLES = {};
  var THINKING_MODES = Object.create(null), thinkingSupported=false;
  var EFFORT_STYLE_OPTIONS = [
    ['', '自动（按模型匹配）'],
    ['off', '普通滑块（无角色）'],
    ['deepseek', '大肥鱼'],
    ['deepseek-winter', '大肥鱼·冬装'],
    ['openai', 'GPT龙娘'],
    ['claude', 'Claude娘'],
    ['gemini', 'Gemini哈基咪'],
    ['grok', 'Grok大小姐'],
    ['kimi', 'Kimi娘'],
    ['glm', 'GLM小Z狐'],
    ['qwen', 'Qwen娘'],
    ['minimax', 'MiniMax海螺娘']
  ];

  function switchRow(id, label) {
    return '<div style="display:flex;align-items:center;gap:9px">' +
      '<button type="button" class="adm-switch" id="' + id + '" role="switch" aria-checked="false"></button>' +
      '<span style="font-size:13px;font-weight:600">' + esc(label) + '</span></div>';
  }

  var PAGE_HTML =
    '<div class="adm-note" style="margin-bottom:14px;line-height:1.8">在这里填写 API Key / 模型 / 接口地址；私聊与群聊 @ 都由小火人自动回复，主动发言可在本页开关。</div>' +

    /* 基础 */
    '<section class="panel">' +
      '<div class="panel-h"><h2>基础</h2><span class="sub">接口、模型与前台可选模型</span></div>' +
      '<div class="panel-b">' +
        '<div class="adm-field">' + switchRow('enabled', '启用小火人') +
          '<div class="adm-hint" style="margin-top:6px">关闭后小火人不再回复私聊与群聊 @。</div></div>' +
        '<div class="adm-form-grid">' +
          '<div class="adm-field" style="margin-bottom:0"><label>显示名</label>' +
            '<input id="name" class="adm-input" placeholder="小火人" maxlength="20">' +
            '<div class="adm-hint">显示在聊天里的名字（会同步到 AI 账号昵称）。</div></div>' +
          '<div class="adm-field" style="margin-bottom:0"><label>接口地址（base_url）</label>' +
            '<input id="base_url" class="adm-input" placeholder="https://api.deepseek.com">' +
            '<div class="adm-hint">OpenAI 兼容接口地址，末尾不带 /。</div></div>' +
        '</div>' +
        '<div class="adm-field" style="margin-top:14px"><label>API Key</label>' +
          '<div class="adm-toolbar">' +
            '<input id="api_key" class="adm-input" type="password" style="flex:1;min-width:0" placeholder="sk-... 留空则小火人回复「未配置」提示">' +
            '<button class="admin-btn" id="keyToggle" type="button">显示</button>' +
            '<button class="admin-btn danger" id="clearKeyBtn" type="button">清空</button>' +
          '</div></div>' +
        '<div class="adm-field"><label>模型名称</label>' +
          '<div class="adm-toolbar">' +
            '<input id="model" class="adm-input" style="flex:1;min-width:0" placeholder="deepseek-flash" list="modelList" autocomplete="off">' +
            '<button class="admin-btn" id="fetchModelsBtn" type="button">获取模型</button>' +
          '</div>' +
          '<datalist id="modelList"></datalist>' +
          '<select id="modelPick" class="adm-select" style="margin-top:8px;display:none"></select>' +
          '<div class="adm-hint" id="modelsHint" style="margin-top:6px">填好接口地址和 API Key 后点「获取模型」；选中模型后自动填下面两个能力值，取不到就用默认 100000000 / 60000。</div>' +
        '</div>' +
        '<div class="adm-field"><label>前台可选模型（前台用户能选到的模型）</label>' +
          '<div id="enabledModelsBox" style="display:flex;flex-wrap:wrap;gap:8px;max-height:220px;overflow:auto;padding:10px;border:1.5px solid var(--adm-line);border-radius:10px;background:var(--adm-input-bg)"></div>' +
          '<div class="adm-toolbar" style="margin-top:8px">' +
            '<input id="enabledModelAdd" class="adm-input" style="flex:1;min-width:0" placeholder="手动添加模型 ID，回车添加" autocomplete="off">' +
            '<button type="button" class="admin-btn" id="addEnabledModelBtn">添加</button>' +
            '<button type="button" class="admin-btn" id="selectAllModelsBtn">全选</button>' +
            '<button type="button" class="admin-btn" id="clearEnabledModelsBtn">清空</button>' +
          '</div>' +
          '<div class="adm-hint">勾选几个，前台用户的模型选择里就显示几个（顺序与勾选顺序一致）；一个都不勾时回退为只显示上面「模型名称」里的默认模型。</div>' +
        '</div>' +
        '<div class="adm-field"><label>推理等级样式（按模型）</label>' +
          '<div id="effortStyleBox" style="display:flex;flex-direction:column;gap:8px"></div>' +
          '<div class="adm-hint">每个前台可选模型各自的思考强度滑块样式；「自动」按模型名匹配（deepseek→大肥鱼、gpt→GPT龙娘…），未匹配的回落大肥鱼·冬装。</div>' +
        '</div>' +
        '<div class="adm-form-grid">' +
          '<div class="adm-field" style="margin-bottom:0"><label>上下文窗口（token）</label>' +
            '<input id="model_context_window" class="adm-input" type="number" min="1" step="1" placeholder="100000000">' +
            '<div class="adm-hint">从供应商 /models 获取；取不到默认 100000000（100M）。</div></div>' +
          '<div class="adm-field" style="margin-bottom:0"><label>最大输出（token）</label>' +
            '<input id="model_max_output" class="adm-input" type="number" min="1" step="1" placeholder="60000">' +
            '<div class="adm-hint">从供应商 /models 获取；取不到默认 60000。</div></div>' +
        '</div>' +
        '<div class="adm-field" style="margin-top:14px;margin-bottom:0"><label>默认推理强度</label>' +
          '<select id="reasoning_effort" class="adm-select">' +
            '<option value="">默认（不传 reasoning_effort）</option>' +
            '<option value="low">低（low）</option>' +
            '<option value="medium">中（medium）</option>' +
            '<option value="high">高（high）</option>' +
            '<option value="max">Max（max）</option>' +
          '</select>' +
          '<div class="adm-hint">用户没在私聊里自己选时用这个；群聊 @ 回复也用这个。供应商不支持 reasoning_effort 时请保持「默认」。</div>' +
        '</div>' +
      '</div>' +
    '</section>' +

    /* 前台公开摘要；这不是推理强度设置。 */
    '<section class="panel" id="thinkingSection" hidden>' +
      '<div class="panel-h"><h2>深度思考卡片</h2><span class="sub">网页与安卓聊天室</span></div>' +
      '<div class="panel-b">' +
        '<p class="adm-hint">只显示模型接口明确提供的公开思考摘要。没有摘要就直接显示回答，不影响模型的推理强度。</p>' +
        '<div class="adm-field">' + switchRow('thinking_display_enabled','展示公开思考摘要') + '</div>' +
        '<div class="adm-field">' + switchRow('thinking_group_enabled','群聊 @ 时也展示（默认折叠）') + '</div>' +
        '<div class="adm-field"><label>按模型设置</label><div id="thinkingModelsBox"></div>' +
          '<p class="adm-hint">一般选「接收公开摘要」即可。仅当网关文档明确支持 OpenRouter 摘要请求时选择第三项；不支持的网关可能拒绝该请求。</p></div>' +
      '</div></section>' +

    /* 人设 */
    '<section class="panel">' +
      '<div class="panel-h"><h2>人设</h2><span class="sub">私聊与群聊分开配置</span></div>' +
      '<div class="panel-b">' +
        '<div class="adm-form-grid">' +
          '<div class="adm-field" style="margin-bottom:0"><label>私聊人设</label>' +
            '<textarea id="persona_private" class="adm-textarea" rows="5" placeholder="描述小火人在私聊里的语气、风格与边界"></textarea></div>' +
          '<div class="adm-field" style="margin-bottom:0"><label>群聊人设</label>' +
            '<textarea id="persona_group" class="adm-textarea" rows="5" placeholder="描述小火人在群聊被 @ 时的语气、风格与边界"></textarea></div>' +
        '</div>' +
      '</div>' +
    '</section>' +

    /* 主动发言 + 上下文压缩 */
    '<section class="dash-grid two-eq" style="margin-top:0;margin-bottom:18px">' +
      '<div class="panel" style="margin-bottom:0">' +
        '<div class="panel-h"><h2>主动发言</h2></div>' +
        '<div class="panel-b">' +
          '<div class="adm-field">' + switchRow('active_speak', '开启主动发言') +
            '<div class="adm-hint" style="margin-top:6px">开启后，群聊安静到设定时长时小火人会主动说话。</div></div>' +
          '<div class="adm-form-grid">' +
            '<div class="adm-field" style="margin-bottom:0"><label>静默秒数（群聊静默多久后才主动发言）</label>' +
              '<input id="active_gap_sec" class="adm-input" type="number" min="0" step="1" placeholder="600"></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>每日主动发言上限</label>' +
              '<input id="active_daily_limit" class="adm-input" type="number" min="0" step="1" placeholder="20"></div>' +
          '</div>' +
          '<div class="adm-form-grid" style="margin-top:12px">' +
            '<div class="adm-field" style="margin-bottom:0"><label>免打扰开始</label>' +
              '<input id="quiet_start" class="adm-input" type="time"></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>免打扰结束</label>' +
              '<input id="quiet_end" class="adm-input" type="time"></div>' +
          '</div>' +
          '<div class="adm-hint" style="margin-top:10px">免打扰时段内不会主动发言，支持跨零点（如 23:00–08:00）；两项留空表示不启用。另外必须至少有一人在线才会触发。</div>' +
        '</div>' +
      '</div>' +
      '<div class="panel" style="margin-bottom:0">' +
        '<div class="panel-h"><h2>上下文压缩（私聊）</h2></div>' +
        '<div class="panel-b">' +
          '<div class="adm-field">' + switchRow('auto_compress', '开启自动压缩') +
            '<div class="adm-hint" style="margin-top:6px">私聊上下文达到阈值时，先把较早的对话总结成摘要再回复；群聊保持 max_context 条不变。</div></div>' +
          '<div class="adm-form-grid">' +
            '<div class="adm-field" style="margin-bottom:0"><label>触发阈值（token）</label>' +
              '<input id="compress_threshold" class="adm-input" type="number" min="1" step="1" placeholder="700000"></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>压缩时保留最近（token）</label>' +
              '<input id="compress_keep_tokens" class="adm-input" type="number" min="0" step="1" placeholder="20000"></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>摘要最大输出（token）</label>' +
              '<input id="compress_summary_max_tokens" class="adm-input" type="number" min="100" step="1" placeholder="2000"></div>' +
            '<div class="adm-field" style="margin-bottom:0"><label>摘要模型（可选）</label>' +
              '<input id="compress_model" class="adm-input" placeholder="留空 = 跟随上面的模型"></div>' +
          '</div>' +
          '<div class="adm-hint" style="margin-top:10px">阈值按估算 token 计（汉字约 0.6 token/字）；生效阈值会自动压在「模型窗口 - 最大输出 - 4096」以内。</div>' +
        '</div>' +
      '</div>' +
    '</section>' +

    /* 刷题模式 */
    '<section class="panel">' +
      '<div class="panel-h"><h2>刷题模式（私聊）</h2><span class="sub">题干片段可查，按匹配度最多返回三题</span></div>' +
      '<div class="panel-b">' +
        '<div class="adm-field">' + switchRow('quiz_enabled', '启用刷题模式') +
          '<div class="adm-hint" style="margin-top:6px">用户在小火人私聊里打开「刷题」后，发文字或截图即可查询题库。每条命中先展示原题和题库答案，再由 AI 独立解答一次。最多复核三题。仅未命中时按设置入库。</div></div>' +
        '<div class="adm-form-grid">' +
          '<div class="adm-field" style="margin-bottom:0"><label>题库课程 ID</label>' +
            '<input id="quiz_course_id" class="adm-input" placeholder="chat-quiz">' +
            '<div class="adm-hint">默认自动建专用课程 chat-quiz；可填已有课程 ID 复用现有题库。</div></div>' +
          '<div class="adm-field" style="margin-bottom:0"><label>OCR 模型（可选）</label>' +
            '<input id="quiz_ocr_model" class="adm-input" placeholder="留空 = 自动（小火人当前模型 → QA 视觉模型）">' +
            '<div class="adm-hint">视觉模型只做题目转录；需支持图片输入。</div></div>' +
        '</div>' +
        '<div class="adm-form-grid" style="margin-top:14px">' +
          '<div class="adm-field" style="margin-bottom:0"><label>命中阈值（0~1）</label>' +
            '<input id="quiz_threshold" class="adm-input" type="number" min="0.5" max="1" step="0.01" placeholder="0.90"></div>' +
          '<div class="adm-field" style="margin-bottom:0"><label>题干最低相似度</label>' +
            '<input id="quiz_stem_min" class="adm-input" type="number" min="0.5" max="1" step="0.01" placeholder="0.80"></div>' +
          '<div class="adm-field" style="margin-bottom:0"><label>学习题干变体所需分差</label>' +
            '<input id="quiz_ambiguity_gap" class="adm-input" type="number" min="0" max="0.5" step="0.01" placeholder="0.05"></div>' +
          '<div class="adm-field" style="margin-bottom:0"><label>OCR 置信度下限</label>' +
            '<input id="quiz_ocr_confidence_min" class="adm-input" type="number" min="0" max="1" step="0.05" placeholder="0.4"></div>' +
          '<div class="adm-field" style="margin-bottom:0"><label>AI 作答最大输出（token）</label>' +
            '<input id="quiz_answer_max_tokens" class="adm-input" type="number" min="200" step="100" placeholder="4000"></div>' +
        '</div>' +
        '<div class="adm-field" style="margin-top:14px">' + switchRow('quiz_allow_pending', '允许「AI 待核验」答案参与模糊命中') +
          '<div class="adm-hint" style="margin-top:6px">关闭后只有管理员在「搜题题库」审核通过的题才能命中（更稳，但 AI 新答案下一个用户用不上）。</div></div>' +
        '<div class="adm-form-grid">' +
          '<div class="adm-field" style="margin-bottom:0">' + switchRow('quiz_search_all', '本课程未命中时再搜其他课程的已核验题') + '</div>' +
          '<div class="adm-field" style="margin-bottom:0">' + switchRow('quiz_store_answers', '仅未命中时把 AI 新答案写入题库') + '</div>' +
          '<div class="adm-field" style="margin-bottom:0">' + switchRow('quiz_hit_prefix', '回复前显示「题库命中 · 相似度 / AI 作答」前缀') + '</div>' +
        '</div>' +
        '<div class="adm-hint" style="margin-top:10px">OCR 用视觉模型（请求一次 AI）转录题目，只抄题不作答；入库前会清洗题号、markdown、UI 按钮文字、答案/解析段。AI 新答案进题库后为「待核验」，可在「搜题题库」审核。</div>' +
      '</div>' +
    '</section>' +

    /* 刷题调试 */
    '<section class="panel">' +
      '<div class="panel-h"><h2>刷题调试</h2><span class="sub">不经过聊天，直接测一次题库匹配</span></div>' +
      '<div class="panel-b">' +
        '<div class="adm-field"><label>测试匹配（可只贴半段题干，不调用 AI）</label>' +
          '<textarea id="quizTestText" class="adm-textarea" rows="4" placeholder="例如：下列说法正确的是？ A. ... B. ..."></textarea></div>' +
        '<div class="adm-toolbar">' +
          '<button class="admin-btn primary" id="quizTestBtn" type="button">' + A.icon('search') + '测试匹配</button>' +
          '<button class="admin-btn" id="quizLogsBtn" type="button">' + A.icon('refresh') + '刷新最近记录</button>' +
        '</div>' +
        '<div class="adm-hint" id="quizTestMsg" style="margin-top:8px"></div>' +
        '<pre id="quizTestResult" class="adm-mono" style="display:none;white-space:pre-wrap;line-height:1.7;margin:10px 0 0;padding:12px;border-radius:10px;background:var(--adm-card-2);border:1px solid var(--adm-line);max-height:300px;overflow:auto"></pre>' +
        '<div id="quizLogs" style="margin-top:12px"></div>' +
      '</div>' +
    '</section>' +

    /* 高级 */
    '<section class="panel">' +
      '<div class="panel-h"><h2>高级</h2><span class="sub">上下文、限流与回复参数</span></div>' +
      '<div class="panel-b">' +
        '<div class="adm-form-grid">' +
          '<div class="adm-field" style="margin-bottom:0"><label>上下文条数（max_context）</label>' +
            '<input id="max_context" class="adm-input" type="number" min="0" step="1" placeholder="20"></div>' +
          '<div class="adm-field" style="margin-bottom:0"><label>单次最大 token（max_tokens，0=跟随模型最大输出）</label>' +
            '<input id="max_tokens" class="adm-input" type="number" min="0" step="1" placeholder="0"></div>' +
          '<div class="adm-field" style="margin-bottom:0"><label>温度（temperature）</label>' +
            '<input id="temperature" class="adm-input" type="number" min="0" max="2" step="0.1" placeholder="0.8"></div>' +
          '<div class="adm-field" style="margin-bottom:0"><label>最小回复间隔秒（cooldown_sec）</label>' +
            '<input id="cooldown_sec" class="adm-input" type="number" min="0" step="1" placeholder="3"></div>' +
          '<div class="adm-field" style="margin-bottom:0"><label>群聊被 @ 每日上限（group_daily_limit）</label>' +
            '<input id="group_daily_limit" class="adm-input" type="number" min="0" step="1" placeholder="300"></div>' +
        '</div>' +
        '<div class="adm-hint" style="margin-top:12px">max_tokens 填 0 = 跟随所选模型的最大输出（默认 60000）；填正数则作为单次回复上限（且不超过模型最大输出）。max_context 只用于群聊 @ 回复。</div>' +
      '</div>' +
    '</section>' +

    /* 保存 */
    '<div class="adm-toolbar">' +
      '<button class="admin-btn primary" id="saveBtn" type="button">' + A.icon('check') + '保存</button>' +
      '<button class="admin-btn" id="reloadBtn" type="button">' + A.icon('refresh') + '重新加载</button>' +
    '</div>' +
    '<div class="adm-form-msg" id="msg" style="margin-top:10px"></div>';

  /* ---------------- 开关 ---------------- */
  function setSwitch(id, on) {
    var el = $(id); if (!el) return;
    el.classList.toggle('on', !!on);
    el.setAttribute('aria-checked', on ? 'true' : 'false');
  }
  function isSwitchOn(id) {
    var el = $(id);
    return !!(el && el.classList.contains('on'));
  }

  /* ---------------- 提示 ---------------- */
  function setMsg(t, err) {
    var el = $('msg'); if (!el) return;
    el.textContent = t || '';
    el.className = 'adm-form-msg ' + (err ? 'err' : 'ok');
  }

  /* ---------------- 前台可选模型 ---------------- */
  function renderThinkingModels() {
    var box=$('thinkingModelsBox'); if(!box)return;
    var ids=Array.from(new Set([String(($('model')||{}).value||'').trim()].concat(ENABLED_MODELS).filter(Boolean)));
    box.replaceChildren();
    if (!ids.length){box.textContent='选择上方的默认模型或添加前台可选模型后可以设置。';return;}
    ids.forEach(function(id){
      var row=document.createElement('label');row.className='adm-toolbar';row.style.marginBottom='8px';
      var label=document.createElement('span');label.textContent=id;label.style.overflowWrap='anywhere';row.appendChild(label);
      var sel=document.createElement('select');sel.className='adm-select';sel.style.width='auto';sel.style.maxWidth='100%';sel.setAttribute('data-thinking-model',id);
      [['public_summary','接收公开摘要（默认）'],['off','不显示摘要'],['openrouter_summary','请求 OpenRouter 公开摘要']].forEach(function(pair){
        var o=document.createElement('option');o.value=pair[0];o.textContent=pair[1];sel.appendChild(o);
      });
      sel.value=THINKING_MODES[id]||'public_summary';
      sel.disabled=!isSwitchOn('thinking_display_enabled');
      sel.addEventListener('change',function(){if(sel.value==='public_summary')delete THINKING_MODES[id];else THINKING_MODES[id]=sel.value;});
      row.appendChild(sel);box.appendChild(row);
    });
  }
  function refreshThinkingControls(){
    var section=$('thinkingSection');if(!section)return;
    section.hidden=!thinkingSupported;
    var group=$('thinking_group_enabled');if(group)group.disabled=!isSwitchOn('thinking_display_enabled');
    if(thinkingSupported)renderThinkingModels();
  }

  function renderEnabledModels() {
    refreshThinkingControls();
    var box = $('enabledModelsBox'); if (!box) return;
    var ids = Object.keys(MODEL_META);
    ENABLED_MODELS.forEach(function (id) { if (ids.indexOf(id) < 0) ids.push(id); });
    if (!ids.length) {
      box.innerHTML = '<span class="adm-hint">还没有模型列表：先点「获取模型」，或在下面手动添加模型 ID。</span>';
      return;
    }
    box.innerHTML = ids.map(function (id) {
      var on = ENABLED_MODELS.indexOf(id) >= 0;
      var style = 'padding:5px 11px;border:1px solid var(--adm-line);border-radius:999px;background:var(--adm-card-2);font-size:12.5px';
      if (on) style += ';border-color:var(--adm-primary);color:var(--adm-primary);background:var(--adm-primary-soft)';
      return '<label class="adm-check" style="' + style + '">' +
        '<input type="checkbox" value="' + esc(id) + '"' + (on ? ' checked' : '') + '>' +
        '<span>' + esc(id) + '</span></label>';
    }).join('');
    renderEffortStyles();
  }

  function renderEffortStyles() {
    var box = $('effortStyleBox'); if (!box) return;
    var ids = ENABLED_MODELS.slice();
    if (!ids.length) {
      var cur = String(($('model') || {}).value || '').trim();
      if (cur) ids = [cur];
    }
    if (!ids.length) {
      box.innerHTML = '<span class="adm-hint">先勾选前台可选模型，这里就会出现对应的样式设置。</span>';
      return;
    }
    box.innerHTML = ids.map(function (id) {
      var cur = EFFORT_STYLES[id] || '';
      var opts = EFFORT_STYLE_OPTIONS.map(function (o) {
        return '<option value="' + esc(o[0]) + '"' + (o[0] === cur ? ' selected' : '') + '>' + esc(o[1]) + '</option>';
      }).join('');
      return '<div class="adm-toolbar">' +
        '<span class="adm-mono" style="flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis" title="' + esc(id) + '">' + esc(id) + '</span>' +
        '<select class="adm-select" data-effort-style="' + esc(id) + '" style="width:190px;flex:0 0 190px">' + opts + '</select>' +
        '</div>';
    }).join('');
  }

  function toggleEnabledModel(el) {
    var id = el.value;
    if (el.checked) {
      if (ENABLED_MODELS.indexOf(id) < 0) ENABLED_MODELS.push(id);
    } else {
      ENABLED_MODELS = ENABLED_MODELS.filter(function (x) { return x !== id; });
    }
    renderEnabledModels();
  }

  function addEnabledModel() {
    var inp = $('enabledModelAdd'); if (!inp) return;
    var id = String(inp.value || '').trim();
    if (!id) return;
    if (ENABLED_MODELS.indexOf(id) < 0) ENABLED_MODELS.push(id);
    inp.value = '';
    renderEnabledModels();
  }

  function selectAllModels() {
    Object.keys(MODEL_META).forEach(function (id) {
      if (ENABLED_MODELS.indexOf(id) < 0) ENABLED_MODELS.push(id);
    });
    renderEnabledModels();
  }

  function clearEnabledModels() {
    ENABLED_MODELS = [];
    renderEnabledModels();
  }

  /* ---------------- API Key ---------------- */
  function toggleKey() {
    var inp = $('api_key'); if (!inp) return;
    var show = inp.type === 'password';
    inp.type = show ? 'text' : 'password';
    var btn = $('keyToggle');
    if (btn) btn.textContent = show ? '隐藏' : '显示';
  }

  function clearKey() {
    var inp = $('api_key');
    if (inp) inp.value = '';
    setMsg('已清空 API Key（记得点「保存」生效）');
  }

  /* ---------------- 配置加载 / 保存 ---------------- */
  async function loadConfig() {
    setMsg('加载中…');
    try {
      var d = await A.api('/api/admin/ai-config', { cache: 'no-store' });
      fillForm(d.config || {});
      setMsg('');
    } catch (e) {
      setMsg('加载失败：' + (e && e.message || e), true);
      A.toast('加载失败', 'err');
    }
  }

  function fillForm(c) {
    TEXT_FIELDS.forEach(function (k) {
      var el = $(k);
      if (el) el.value = (c[k] != null ? c[k] : '');
    });
    NUM_FIELDS.forEach(function (k) {
      var el = $(k);
      if (el) el.value = (c[k] != null ? c[k] : '');
    });
    BOOL_FIELDS.forEach(function (k) { setSwitch(k, !!c[k]); });
    thinkingSupported=Object.prototype.hasOwnProperty.call(c,'thinking_display_enabled');
    setSwitch('thinking_display_enabled',c.thinking_display_enabled===true);
    setSwitch('thinking_group_enabled',c.thinking_group_enabled===true);
    THINKING_MODES=Object.create(null);
    if(c.thinking_model_modes && typeof c.thinking_model_modes==='object'){
      Object.keys(c.thinking_model_modes).forEach(function(id){
        var v=c.thinking_model_modes[id];if(v==='off'||v==='openrouter_summary')THINKING_MODES[id]=v;
      });
    }
    var eff = $('reasoning_effort');
    if (eff) eff.value = (c.reasoning_effort || '');

    var models = Array.isArray(c.models) ? c.models : [];
    MODEL_META = {};
    models.forEach(function (m) { if (m && m.id) MODEL_META[m.id] = m; });
    var dl = $('modelList');
    if (dl) dl.innerHTML = models.map(function (m) {
      return '<option value="' + esc(m.id) + '"></option>';
    }).join('');
    var modelEl = $('model');
    fillModelPick(models, String(modelEl ? modelEl.value : '').trim());

    ENABLED_MODELS = Array.isArray(c.enabled_models)
      ? c.enabled_models.map(function (x) { return String(x || '').trim(); }).filter(Boolean)
      : [];
    EFFORT_STYLES = (c.effort_styles && typeof c.effort_styles === 'object') ? Object.assign({}, c.effort_styles) : {};
    renderEnabledModels();

    var kEl = $('api_key');
    if (kEl) {
      kEl.value = (c.api_key != null ? c.api_key : '');
      kEl.type = 'password';
    }
    var kt = $('keyToggle');
    if (kt) kt.textContent = '显示';
  }

  function fillModelPick(models, cur) {
    var sel = $('modelPick'); if (!sel) return;
    if (!models || !models.length) {
      sel.style.display = 'none';
      sel.innerHTML = '';
      return;
    }
    sel.innerHTML = '<option value="">— 从列表选择模型 —</option>' +
      models.map(function (m) {
        return '<option value="' + esc(m.id) + '">' + esc(m.id) + '</option>';
      }).join('');
    sel.style.display = '';
    sel.value = (cur && models.some(function (m) { return m.id === cur; })) ? cur : '';
  }

  function pickFetchedModel() {
    var sel = $('modelPick');
    var id = String(sel ? sel.value : '').trim();
    if (!id) return;
    var modelEl = $('model');
    if (modelEl) modelEl.value = id;
    applyModelMeta(id);
    refreshThinkingControls();
  }

  async function fetchModels() {
    var btn = $('fetchModelsBtn'); if (!btn || btn.disabled) return;
    var old = btn.textContent;
    btn.disabled = true;
    btn.textContent = '获取中…';
    try {
      var d = await A.api('/api/admin/ai/models', A.jsonBody({
        base_url: String($('base_url').value || '').trim(),
        api_key: String($('api_key').value || '')
      }));
      var models = d.models || [];
      MODEL_META = {};
      models.forEach(function (m) { if (m && m.id) MODEL_META[m.id] = m; });
      $('modelList').innerHTML = models.map(function (m) {
        return '<option value="' + esc(m.id) + '"></option>';
      }).join('');
      fillModelPick(models, String($('model').value || '').trim());
      renderEnabledModels();
      $('modelsHint').textContent = '已获取 ' + models.length + ' 个模型，点模型输入框选择（选中后自动填上下文窗口 / 最大输出）';
      A.toast('获取到 ' + models.length + ' 个模型');
      var cur = String($('model').value || '').trim();
      if (cur && MODEL_META[cur]) applyModelMeta(cur);
      setMsg('✅ 已获取模型列表，记得点「保存」');
    } catch (e) {
      setMsg('获取模型失败：' + (e && e.message || e), true);
      A.toast('获取模型失败', 'err');
    } finally {
      btn.disabled = false;
      btn.textContent = old;
    }
  }

  function applyModelMeta(id) {
    var m = MODEL_META[id]; if (!m) return;
    $('model_context_window').value = m.contextWindow || 100000000;
    $('model_max_output').value = m.maxOutput || 60000;
    $('modelsHint').textContent = '已选择 ' + id + '（能力来源：' + (m.source === 'provider' ? '供应商返回' : '默认值') + '）';
  }

  async function saveConfig() {
    var body = {};
    TEXT_FIELDS.forEach(function (k) {
      var el = $(k);
      body[k] = el ? String(el.value || '').trim() : '';
    });
    BOOL_FIELDS.forEach(function (k) { body[k] = isSwitchOn(k); });
    for (var i = 0; i < NUM_FIELDS.length; i++) {
      var k = NUM_FIELDS[i];
      var el = $(k);
      var raw = el ? String(el.value || '').trim() : '';
      var n = Number(raw);
      if (raw === '' || !isFinite(n)) {
        setMsg('「' + k + '」需要填写有效数字', true);
        A.toast('保存失败', 'err');
        return;
      }
      body[k] = n;
    }
    body.api_key = ($('api_key').value != null ? $('api_key').value : '');
    if(thinkingSupported){
      body.thinking_display_enabled=isSwitchOn('thinking_display_enabled');
      body.thinking_group_enabled=isSwitchOn('thinking_group_enabled');
      body.thinking_model_modes=Object.assign(Object.create(null),THINKING_MODES);
    }
    body.reasoning_effort = $('reasoning_effort').value || '';
    body.enabled_models = ENABLED_MODELS.slice();
    body.effort_styles = Object.assign({}, EFFORT_STYLES);

    var btn = $('saveBtn'), btnTop = $('saveTopBtn');
    if (btn) btn.disabled = true;
    if (btnTop) btnTop.disabled = true;
    setMsg('保存中…');
    try {
      var d = await A.api('/api/admin/ai-config', A.jsonBody(body));
      fillForm(d.config || body);
      setMsg('✅ 已保存');
      A.toast('AI 配置已保存', 'ok');
    } catch (e) {
      setMsg('保存失败：' + (e && e.message || e), true);
      A.toast('保存失败', 'err');
    } finally {
      if (btn) btn.disabled = false;
      if (btnTop) btnTop.disabled = false;
    }
  }

  /* ---------------- 刷题调试 ---------------- */
  async function quizTestMatch() {
    var text = String($('quizTestText').value || '').trim();
    if (!text) { A.toast('先输入题目'); return; }
    var btn = $('quizTestBtn'); if (!btn || btn.disabled) return;
    btn.disabled = true;
    $('quizTestMsg').textContent = '匹配中…';
    $('quizTestResult').style.display = 'none';
    try {
      var d = await A.api('/api/admin/quiz/test-match', A.jsonBody({ text: text }));
      var q = d.question || {};
      var lines = [];
      lines.push('课程：' + (d.courseId != null ? d.courseId : '—'));
      lines.push('解析题目：[' + (q.type || '') + '] ' + (q.stem || ''));
      (q.options || []).forEach(function (o) { lines.push('  ' + o.label + '. ' + o.text); });
      lines.push('');
      if (d.hit) {
        var hits = d.answers || [d.answer];
        hits.forEach(function (a, i) {
          lines.push('匹配 ' + (i + 1) + '/' + hits.length + ' · ' + (a.courseId || d.courseId) +
            ' · ' + (a.pending ? 'AI 待核验' : '已核验') + ' · 相似度 ' + Math.round((a.score || 0) * 100) + '%');
          if (a.stem) lines.push('原题：' + a.stem);
          lines.push('题库答案：' + (a.labels || []).join('、') + ((a.texts || []).length ? ' ' + (a.texts || []).join('；') : ''));
          if (a.explain) lines.push('解析：' + a.explain);
          lines.push('');
        });
      } else {
        lines.push('未命中题库（会走 AI 作答）');
        if (d.best) {
          lines.push('最相似：相似度 ' + Math.round((d.best.score || 0) * 100) + '% · ' +
            (d.best.pending ? 'AI待核验' : '已核验') + ' · 题 #' + d.best.questionId);
        }
      }
      $('quizTestResult').textContent = lines.join('\n');
      $('quizTestResult').style.display = 'block';
      $('quizTestMsg').textContent = '';
    } catch (e) {
      $('quizTestMsg').textContent = '失败：' + (e && e.message || e);
    } finally {
      btn.disabled = false;
    }
  }

  async function loadQuizLogs() {
    var box = $('quizLogs'); if (!box) return;
    box.innerHTML = '<div class="adm-loading" style="padding:14px 0">加载中…</div>';
    try {
      var d = await A.api('/api/admin/quiz/logs?limit=30', { cache: 'no-store' });
      var items = d.items || [];
      if (!items.length) {
        box.innerHTML = '<div class="empty-state" style="padding:18px 0">还没有刷题记录</div>';
        return;
      }
      var resTxt = {
        'bank_verified+ai': '题库已核验 · AI 已复核', 'bank_pending+ai': '题库待核验 · AI 已复核',
        'bank_verified+ai_error': '题库已核验 · AI 复核失败', 'bank_pending+ai_error': '题库待核验 · AI 复核失败',
        bank_verified: '题库已核验命中', bank_pending: '题库AI待核验命中', ai: 'AI作答', ai_error: 'AI作答失败' };
      var html = '<div class="adm-note" style="margin-bottom:4px">最近 ' + items.length + ' 条刷题记录</div>';
      items.forEach(function (x) {
        var when = x.createdAt ? A.fmtTimeSec(x.createdAt) : '';
        var score = Math.round((Number(x.score) || 0) * 100);
        var q = String(x.questionText || '').slice(0, 80);
        var res = resTxt[x.result] || x.result || '';
        var isBank = x.result && String(x.result).indexOf('bank_') === 0;
        html += '<div class="list-row">' +
          '<div class="list-main">' +
            '<b>' + esc(res) + (isBank ? ' · ' + score + '%' : '') +
              (when ? ' <span class="badge gray" style="margin-left:4px">' + esc(when) + '</span>' : '') + '</b>' +
            '<span>' + esc(q) + '</span>' +
          '</div>' +
        '</div>';
      });
      box.innerHTML = html;
    } catch (e) {
      box.innerHTML = '<div class="adm-note">加载失败：' + esc(e && e.message || e) + '</div>';
    }
  }

  /* ---------------- 事件绑定 ---------------- */
  function bind() {
    BOOL_FIELDS.forEach(function (id) {
      var el = $(id);
      if (!el) return;
      el.addEventListener('click', function () {
        setSwitch(id, !el.classList.contains('on'));
      });
    });

    ['thinking_display_enabled','thinking_group_enabled'].forEach(function(id){
      $(id).setAttribute('aria-label',id==='thinking_display_enabled'?'展示公开思考摘要':'群聊展示公开摘要');
      $(id).addEventListener('click',function(){setSwitch(id,!isSwitchOn(id));refreshThinkingControls();});
    });
    $('keyToggle').addEventListener('click', toggleKey);
    $('clearKeyBtn').addEventListener('click', clearKey);
    $('fetchModelsBtn').addEventListener('click', fetchModels);
    $('modelPick').addEventListener('change', pickFetchedModel);

    var modelEl = $('model');
    function onModelChange() {
      var id = String(modelEl.value || '').trim();
      if (MODEL_META[id]) applyModelMeta(id);
      if (!ENABLED_MODELS.length) renderEffortStyles();
      refreshThinkingControls();
    }
    modelEl.addEventListener('change', onModelChange);
    modelEl.addEventListener('input', onModelChange);

    var addInput = $('enabledModelAdd');
    addInput.addEventListener('keydown', function (e) {
      if (e.key === 'Enter') {
        e.preventDefault();
        addEnabledModel();
      }
    });
    $('addEnabledModelBtn').addEventListener('click', addEnabledModel);
    $('selectAllModelsBtn').addEventListener('click', selectAllModels);
    $('clearEnabledModelsBtn').addEventListener('click', clearEnabledModels);

    $('enabledModelsBox').addEventListener('change', function (e) {
      var t = e.target;
      if (t && t.tagName === 'INPUT' && t.type === 'checkbox') toggleEnabledModel(t);
    });
    var esb = $('effortStyleBox');
    if (esb) esb.addEventListener('change', function (e) {
      var t = e.target;
      if (!t || !t.getAttribute) return;
      var model = t.getAttribute('data-effort-style');
      if (model == null) return;
      var v = String(t.value || '');
      if (v) EFFORT_STYLES[model] = v; else delete EFFORT_STYLES[model];
    });

    $('quizTestBtn').addEventListener('click', quizTestMatch);
    $('quizLogsBtn').addEventListener('click', loadQuizLogs);
    $('saveBtn').addEventListener('click', saveConfig);
    $('reloadBtn').addEventListener('click', loadConfig);
    $('saveTopBtn').addEventListener('click', saveConfig);
    $('reloadTopBtn').addEventListener('click', loadConfig);
  }

  A.page('ai', {
    eyebrow: 'Community',
    title: 'AI 助手设置',
    sub: '配置小火人的接口、模型、人设、主动发言与刷题模式',
    render: function (root) {
      root.innerHTML = PAGE_HTML;
      MODEL_META = {};
      ENABLED_MODELS = [];
      EFFORT_STYLES = {};
      THINKING_MODES=Object.create(null);thinkingSupported=false;
      A.setHeader({
        actions: '<button class="admin-btn" id="reloadTopBtn" type="button">' + A.icon('refresh') + '重新加载</button>' +
          '<button class="admin-btn primary" id="saveTopBtn" type="button">' + A.icon('check') + '保存</button>'
      });
      bind();
      loadConfig();
    }
  });
})();
