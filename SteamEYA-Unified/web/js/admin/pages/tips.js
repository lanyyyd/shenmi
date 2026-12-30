/* 管理后台 · 导航 Tips */
(function () {
  'use strict';
  var A = window.Admin, $ = A.$;
  function esc(s) { return A.esc(s); }

  var TIPS = [], CFG = {}, readSeq = 0, scope = null;
  var cfgBase = '', newBase = '';
  function cfgState() { return JSON.stringify([$('tpCfgApi').value, $('tpCfgWeight').value, isSwitchOn('tpCfgEnabled')]); }
  function newState() { return JSON.stringify([$('tpNewContent').value, $('tpNewWeight').value]); }

  var PAGE_HTML =
    '<section class="dash-grid two-eq" style="margin-top:0;margin-bottom:18px">' +
    /* 一言配置 */
    '<div class="panel" style="margin-bottom:0">' +
      '<div class="panel-h">' +
        '<h2>一言 API</h2>' +
        '<span class="sub">随机文案的远端来源</span>' +
        '<div class="grow"></div>' +
        '<button class="admin-btn sm" id="tpPreviewBtn" type="button">' + A.icon('sparkles') + '试取一条</button>' +
      '</div>' +
      '<div class="panel-b">' +
        '<div class="adm-field">' +
          '<label>接口地址</label>' +
          '<input class="adm-input" id="tpCfgApi" placeholder="https://v1.hitokoto.cn/?encode=text" maxlength="500">' +
          '<div class="adm-hint">支持返回纯文本或 JSON（自动读取 <span class="adm-mono">hitokoto</span> / <span class="adm-mono">text</span> 字段）。仅允许 http/https。</div>' +
        '</div>' +
        '<div class="adm-form-grid">' +
          '<div class="adm-field">' +
            '<label>一言权重</label>' +
            '<input class="adm-input" id="tpCfgWeight" type="number" min="0" max="1000" step="1" value="1">' +
            '<div class="adm-hint">默认 1。设成 0 等于暂时不使用一言。</div>' +
          '</div>' +
          '<div class="adm-field">' +
            '<label>总开关</label>' +
            '<div style="display:flex;align-items:center;gap:9px;min-height:39px">' +
              '<button type="button" class="adm-switch" id="tpCfgEnabled" role="switch" aria-checked="false"></button>' +
              '<span style="font-size:12.5px;font-weight:600">参与随机</span>' +
            '</div>' +
          '</div>' +
        '</div>' +
        '<div class="adm-toolbar">' +
          '<button class="admin-btn primary" id="tpCfgBtn" type="button">保存配置</button>' +
          '<span class="adm-hint" id="tpRatioHint"></span>' +
        '</div>' +
      '</div>' +
    '</div>' +

    /* 新增 */
    '<div class="panel" style="margin-bottom:0">' +
      '<div class="panel-h"><h2>添加条目</h2><span class="sub">手动气泡文案</span></div>' +
      '<div class="panel-b">' +
        '<div class="adm-field">' +
          '<label>显示内容</label>' +
          '<textarea class="adm-textarea" id="tpNewContent" maxlength="200" placeholder="例如：今天也要顺顺利利。"></textarea>' +
        '</div>' +
        '<div class="adm-field">' +
          '<label>权重</label>' +
          '<input class="adm-input" id="tpNewWeight" type="number" min="0" max="1000" step="1" value="10" style="max-width:180px">' +
          '<div class="adm-hint">权重越大越常出现；默认 10，约为一条一言的 10 倍。</div>' +
        '</div>' +
        '<div class="adm-toolbar">' +
          '<button class="admin-btn primary" id="tpAddBtn" type="button">' + A.icon('plus') + '添加</button>' +
        '</div>' +
      '</div>' +
    '</div>' +
    '</section>' +

    /* 列表 */
    '<section class="panel">' +
      '<div class="panel-h">' +
        '<h2>条目列表</h2>' +
        '<span class="sub" id="tpCount"></span>' +
        '<div class="grow"></div>' +
        '<button class="admin-btn sm" id="tpRefreshBtn" type="button">' + A.icon('refresh') + '刷新</button>' +
      '</div>' +
      '<div class="panel-b flush">' +
        '<div class="adm-table-wrap">' +
          '<table class="adm-table">' +
            '<thead><tr><th>内容</th><th style="width:96px">权重</th><th style="width:84px">启用</th><th style="width:104px">操作</th></tr></thead>' +
            '<tbody id="tpTbody"><tr><td colspan="4" class="empty">加载中…</td></tr></tbody>' +
          '</table>' +
        '</div>' +
      '</div>' +
    '</section>';

  /* ---------------- 加载 ---------------- */
  async function loadAll() {
    if (!$('tpTbody')) return;
    var n = ++readSeq, ownScope = scope;
    try {
      var r = await fetch('/api/admin/tips', {signal: ownScope});
      var d = {};
      try { d = await r.json(); } catch (e) {}
      if (ownScope.aborted || n !== readSeq) return;
      if (!d.ok) {
        A.toast(d.detail || d.error || '加载失败', 'err');
        return;
      }
      TIPS = d.tips || [];
      CFG = d.config || {};
      if (cfgBase === cfgState()) {
      $('tpCfgApi').value = CFG.api || '';
      $('tpCfgWeight').value = CFG.hitokotoWeight == null ? 1 : CFG.hitokotoWeight;
      setSwitch('tpCfgEnabled', !!CFG.hitokotoEnabled);
      cfgBase = cfgState();
      }
      render();
      updateRatio();
    } catch (e) {
      if (!ownScope.aborted && n === readSeq) A.toast('加载失败', 'err');
    }
  }

  function findTip(id) {
    for (var i = 0; i < TIPS.length; i++) {
      if (String(TIPS[i].id) === String(id)) return TIPS[i];
    }
    return null;
  }

  function render() {
    var tbody = $('tpTbody');
    if (!tbody) return;
    var count = $('tpCount');
    if (count) count.textContent = TIPS.length ? ('共 ' + TIPS.length + ' 条') : '';
    if (!TIPS.length) {
      tbody.innerHTML = '<tr><td colspan="4" class="empty">还没有手动条目，当前只靠一言</td></tr>';
      return;
    }
    tbody.innerHTML = TIPS.map(function (x) {
      return '<tr>' +
        '<td><textarea class="adm-textarea" data-role="content" data-id="' + esc(x.id) + '" style="min-height:58px">' + esc(x.content) + '</textarea></td>' +
        '<td><input class="adm-input sm" type="number" min="0" max="1000" data-role="weight" data-id="' + esc(x.id) + '" value="' + esc(x.weight) + '" style="width:78px;text-align:center"></td>' +
        '<td><button type="button" class="adm-switch' + (x.active ? ' on' : '') + '" role="switch" aria-checked="' + (x.active ? 'true' : 'false') + '" data-role="active" data-id="' + esc(x.id) + '"></button></td>' +
        '<td><div class="adm-toolbar" style="gap:6px">' +
          '<button class="admin-btn sm danger" type="button" data-act="del" data-id="' + esc(x.id) + '">删除</button><span class="tip-row-status" data-row-status role="status"></span>' +
        '</div></td>' +
        '</tr>';
    }).join('');
  }

  /* ---------------- 开关 ---------------- */
  function setSwitchEl(el, on) {
    if (!el) return;
    el.classList.toggle('on', !!on);
    el.setAttribute('aria-checked', on ? 'true' : 'false');
  }
  function setSwitch(id, on) { setSwitchEl($(id), on); }
  function isSwitchOn(id) {
    var el = $(id);
    return !!(el && el.classList.contains('on'));
  }

  function updateRatio() {
    var hint = $('tpRatioHint');
    if (!hint) return;
    var manual = TIPS.filter(function (x) { return x.active; }).reduce(function (a, x) {
      return a + Number(x.weight || 0);
    }, 0);
    var hk = isSwitchOn('tpCfgEnabled') ? Math.max(0, Number($('tpCfgWeight').value) || 0) : 0;
    var total = manual + hk;
    if (total <= 0) { hint.textContent = '当前没有任何可抽内容'; return; }
    var pct = function (v) { return (v / total * 100).toFixed(v / total > 0.995 ? 0 : 1); };
    hint.textContent = '手动 ' + pct(manual) + '% · 一言 ' + pct(hk) + '%';
  }

  /* ---------------- 配置 / 新增 ---------------- */
  async function saveConfig() {
    var sent = cfgState(), ownScope = scope;
    var btn = $('tpCfgBtn');
    if (btn) btn.disabled = true;
    try {
      var r = await fetch('/api/admin/tips/config', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          api: $('tpCfgApi').value.trim(),
          hitokotoWeight: Number($('tpCfgWeight').value) || 0,
          hitokotoEnabled: isSwitchOn('tpCfgEnabled')
        })
      });
      var d = {};
      try { d = await r.json(); } catch (e) {}
      if (!r.ok || !d.ok) { A.toast(d.detail || d.error || '保存失败', 'err'); return; }
      if (ownScope.aborted) return;
      cfgBase = sent;
      A.toast('配置已保存', 'ok');
      loadAll();
    } catch (e) {
      A.toast('保存失败', 'err');
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  async function addTip() {
    var ownScope = scope, submitted = newState();
    var contentEl = $('tpNewContent');
    var content = contentEl.value.trim();
    if (!content) { A.toast('请填写内容', 'err'); return; }
    var btn = $('tpAddBtn');
    if (btn) btn.disabled = true;
    try {
      var r = await fetch('/api/admin/tips', {
        method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ content: content, weight: Number($('tpNewWeight').value) || 10, active: true })
      });
      var d = {};
      try { d = await r.json(); } catch (e) {}
      if (!r.ok || !d.ok) { A.toast(d.detail || d.error || '添加失败', 'err'); return; }
      if (ownScope.aborted) return;
      if (submitted === newState()) { contentEl.value = ''; newBase = newState(); }
      A.toast('已添加', 'ok');
      loadAll();
    } catch (e) {
      A.toast('添加失败', 'err');
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  /* ---------------- 行内编辑 ---------------- */
  // Each row has an explicit status. On failure restore the last acknowledged data.
  async function saveTipField(id,field,value,el){
    var old=findTip(id),ownScope=scope;if(!old||!el)return;
    var row=el.closest('tr'),status=row.querySelector('[data-row-status]');
    if(row.dataset.busy==='1')return;
    row.dataset.busy='1';Array.from(row.querySelectorAll('input,textarea,button')).forEach(function(x){x.disabled=true;});
    status.textContent='正在保存…';status.classList.remove('err');
    try{
      var body={};body[field]=value;
      var r=await fetch('/api/admin/tips/'+id,{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});
      var data=await r.json();if(!r.ok||!data.ok)throw Error(data.detail||data.error||'保存失败');
      if(ownScope.aborted||!row.isConnected)return;
      var actual=data.tip&&data.tip[field]!==undefined?data.tip[field]:value;
      old[field]=actual;if(field==='active')setSwitchEl(el,!!actual);else el.value=actual;
      status.textContent='已保存';A.toast('已保存','ok');updateRatio();
    }catch(e){
      if(ownScope.aborted||!row.isConnected)return;
      if(field==='active')setSwitchEl(el,!!old.active);else el.value=old[field];
      status.classList.add('err');status.textContent='未保存成功确认，已恢复原值；可刷新核实或重试';
      A.toast(e.message||'保存失败','err');
    }finally{
      if(row.isConnected){row.dataset.busy='0';Array.from(row.querySelectorAll('input,textarea,button')).forEach(function(x){x.disabled=false;});}
    }
  }
  function saveContent(id,el){
    var old=findTip(id),text=String(el.value||'').trim();if(!old)return;
    if(!text){A.toast('内容不能为空','err');el.value=old.content||'';return;}
    if(text===old.content)return;
    el.value=text;saveTipField(id,'content',text,el);
  }
  function saveWeight(id,el){
    var old=findTip(id),weight=Number(el.value);
    if(!old)return;
    if(!Number.isInteger(weight)||weight<0||weight>1000||el.value===''){A.toast('请输入 0–1000 的整数','err');el.value=old.weight;return;}
    if(weight===Number(old.weight))return;
    saveTipField(id,'weight',weight,el);
  }
  function saveActive(id,checked,el){saveTipField(id,'active',checked,el);}

  async function delTip(id) {
    var yes = await A.confirm('确定删除这条？', { title: '删除条目', okText: '删除', danger: true });
    if (!yes) return;
    try {
      var r = await fetch('/api/admin/tips/' + id, { method: 'DELETE' });
      var d = {};
      try { d = await r.json(); } catch (e) {}
      if (!r.ok || !d.ok) { A.toast(d.detail || d.error || '删除失败', 'err'); return; }
      A.toast('已删除', 'ok');
      loadAll();
    } catch (e) {
      A.toast('删除失败', 'err');
    }
  }

  /* 试取一条：直接走客户端用的接口，验证一言是否可达 */
  async function preview() {
    A.toast('正在取…');
    try {
      var r = await fetch('/api/tips/next');
      var d = await r.json();
      A.toast((d.source === 'hitokoto' ? '一言：' : d.source === 'manual' ? '手动：' : '兜底：') + d.content);
    } catch (e) {
      A.toast('取失败：' + (e && e.message || e), 'err');
    }
  }

  /* ---------------- 列表事件委托 ---------------- */
  function bindTable() {
    var tbody = $('tpTbody');
    if (!tbody) return;

    tbody.addEventListener('click', function (e) {
      var sw = e.target.closest('button[data-role="active"]');
      if (sw) {
        var on = !sw.classList.contains('on');
        setSwitchEl(sw, on);
        saveActive(sw.getAttribute('data-id'), on, sw);
        return;
      }
      var del = e.target.closest('button[data-act="del"]');
      if (del) delTip(del.getAttribute('data-id'));
    });

    tbody.addEventListener('focusout', function (e) {
      var ta = e.target;
      if (ta && ta.getAttribute && ta.getAttribute('data-role') === 'content') {
        saveContent(ta.getAttribute('data-id'), ta);
      }
    });

    tbody.addEventListener('keydown', function (e) {
      var ta = e.target;
      if (e.key === 'Enter' && e.ctrlKey && ta && ta.getAttribute && ta.getAttribute('data-role') === 'content') {
        ta.blur();
      }
    });

    tbody.addEventListener('change', function (e) {
      var inp = e.target;
      if (inp && inp.getAttribute && inp.getAttribute('data-role') === 'weight') {
        saveWeight(inp.getAttribute('data-id'), inp);
      }
    });
  }

  /* ---------------- 注册页面 ---------------- */
  A.page('tips', {
    eyebrow: 'Content',
    title: '导航 Tips',
    sub: '导航气泡文案与一言 API 配置',
    render: function (root, signal) {
      scope = signal;
      root.innerHTML = PAGE_HTML;
      cfgBase = cfgState(); newBase = newState();
      A.watchDraft(function () { return cfgState() !== cfgBase || newState() !== newBase; });
      A.setHeader({
        actions: '<button class="admin-btn" id="tpTopRefresh" type="button">' + A.icon('refresh') + '刷新</button>'
      });

      $('tpTopRefresh').addEventListener('click', loadAll);
      $('tpPreviewBtn').addEventListener('click', preview);
      $('tpCfgBtn').addEventListener('click', saveConfig);
      $('tpCfgWeight').addEventListener('input', updateRatio);
      $('tpCfgEnabled').addEventListener('click', function () {
        var el = $('tpCfgEnabled');
        setSwitchEl(el, !el.classList.contains('on'));
        updateRatio();
      });
      $('tpAddBtn').addEventListener('click', addTip);
      $('tpRefreshBtn').addEventListener('click', loadAll);
      bindTable();
      loadAll();
    }
  });
})();
