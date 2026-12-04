/* mplay · 智能列表（v3.4.1）
 *
 * 存的是「什么样的歌」而不是「哪几首歌」：曲库一变，列表自己跟着变。
 * 后端 /api/smartlists 只做存储与规则计算，这里负责把规则编辑出来。
 *
 * 一条规则 = 字段 + 比较方式 + 值：
 *   is / isNot / contains / notContains   → value（文本）
 *   gt / gte / lt / lte                   → min（数字）
 *   between                               → min + max
 *   in                                    → values（逗号分隔）
 */
(function () {
  'use strict';

  var A = window.MPAccount;
  if (!A) { return; }
  var api = A.api, toast = A.toast, openPanel = A.openPanel, esc = A.esc, t = A.t;

  var lists = [];
  var editing = null;   // null = 新建，否则为 list 对象
  var preview = null;

  var FIELDS = [
    ['title', '标题'], ['artist', '歌手'], ['album', '专辑'], ['albumArtist', '专辑歌手'],
    ['year', '年份'], ['ext', '格式'], ['path', '路径'], ['duration', '时长(秒)'],
    ['size', '大小(字节)'], ['added', '加入时间'], ['plays', '播放次数'],
    ['lastPlayed', '上次播放'], ['favorite', '已收藏'], ['hasLyric', '有歌词']
  ];
  var OPS = [
    ['is', '是'], ['isNot', '不是'], ['contains', '包含'], ['notContains', '不包含'],
    ['gt', '大于'], ['gte', '≥'], ['lt', '小于'], ['lte', '≤'], ['between', '介于'], ['in', '属于其一']
  ];
  var SORTS = [
    ['title', '标题'], ['artist', '歌手'], ['album', '专辑'], ['year', '年份'],
    ['duration', '时长'], ['size', '大小'], ['added', '加入时间'], ['plays', '播放次数'],
    ['recent', '最近播放'], ['random', '随机']
  ];
  var NUMERIC = { year: 1, duration: 1, size: 1, added: 1, plays: 1, lastPlayed: 1, favorite: 1, hasLyric: 1 };
  var BOOL = { favorite: 1, hasLyric: 1 };
  var TIME = { added: 1, lastPlayed: 1 };

  var CSS = [
    '.mp-sm-fab{position:fixed;right:14px;bottom:calc(150px + env(safe-area-inset-bottom) + 108px);z-index:40;',
    'width:44px;height:44px;border-radius:50%;border:1px solid var(--line,#2a3b46);background:var(--card,#111e26);',
    'color:var(--fg,#e8f1f6);font-size:17px;box-shadow:0 6px 18px rgba(0,0,0,.35);cursor:pointer}',
    '.mp-sm-fab:hover{border-color:var(--accent,#4cc9f0)}',
    '.mp-sm-item{display:flex;gap:8px;align-items:center;padding:8px 0;border-bottom:1px dashed rgba(255,255,255,.08)}',
    '.mp-sm-item .nm{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}',
    '.mp-sm-item .ct{color:var(--muted,#8ba3b1);font-size:11px;white-space:nowrap}',
    '.mp-sm-rule{display:grid;grid-template-columns:1.1fr .9fr 1.4fr auto;gap:6px;margin:6px 0;align-items:center}',
    '.mp-sm-rule select,.mp-sm-rule input{min-width:0;width:100%}',
    '.mp-sm-vals{display:flex;gap:4px;min-width:0}',
    '.mp-sm-vals>*{min-width:0}',
    '.mp-sm-x{background:none;border:1px solid var(--line,#2a3b46);border-radius:6px;color:var(--muted,#8ba3b1);cursor:pointer;padding:2px 7px}',
    '.mp-sm-x:hover{color:#ff6b6b;border-color:#ff6b6b}'
  ].join('');
  (function css() {
    var s = document.createElement('style');
    s.textContent = CSS;
    document.head.appendChild(s);
  })();

  function opt(arr, cur) {
    return arr.map(function (p) {
      return '<option value="' + p[0] + '"' + (p[0] === cur ? ' selected' : '') + '>' + p[1] + '</option>';
    }).join('');
  }

  function bd() { return document.querySelector('#mp-acct-ov .mp-bd'); }

  /* ── 规则行 ──────────────────────────────────────── */
  function ruleRow(r) {
    r = r || { field: 'title', op: 'contains', value: '' };
    var numeric = !!NUMERIC[r.field];
    var bool = !!BOOL[r.field];
    var time = !!TIME[r.field];
    var third = '';
    if (r.op === 'between') {
      third = numericInput(r.min, '最小', time) + numericInput(r.max, '最大', time);
    } else if (/^(gt|gte|lt|lte)$/.test(r.op) && numeric) {
      third = numericInput(r.min, '', time);
    } else if (bool) {
      third = '<select class="mp-in" data-k="value"><option value="true"' + (r.value === 'true' ? ' selected' : '') +
        '>是</option><option value="false"' + (r.value === 'false' ? ' selected' : '') + '>否</option></select>';
    } else if (r.op === 'in') {
      third = '<input class="mp-in" data-k="values" placeholder="用逗号分隔，如 mp3,flac" value="' +
        ((r.values || []).join(',')) + '">';
    } else {
      third = '<input class="mp-in" data-k="value" placeholder="值" value="' + esc(r.value || '') + '">';
    }
    return '<div class="mp-sm-rule">' +
      '<select class="mp-in" data-k="field">' + opt(FIELDS, r.field) + '</select>' +
      '<select class="mp-in" data-k="op">' + opt(OPS, r.op) + '</select>' +
      '<div class="mp-sm-vals">' + third + '</div>' +
      '<button class="mp-sm-x" type="button" title="删掉这条">✕</button>' +
      '</div>';
  }

  // 时间型字段（加入时间 / 上次播放）用日期框，比让人填纳秒友好得多
  function numericInput(v, ph, time) {
    if (time) {
      var d = '';
      if (v) {
        var ms = v > 1e14 ? v / 1e6 : (v > 1e11 ? v : v * 1000);
        try { d = new Date(ms).toISOString().slice(0, 10); } catch (e) { d = ''; }
      }
      return '<input class="mp-in" data-k="' + (ph === '最大' ? 'max' : 'min') + '" type="date" value="' + d + '">';
    }
    return '<input class="mp-in" data-k="' + (ph === '最大' ? 'max' : 'min') + '" type="number" step="any" placeholder="' +
      ph + '" value="' + (v != null ? v : '') + '">';
  }

  function collectRules(scope) {
    var out = [];
    var rows = scope.querySelectorAll('.mp-sm-rule');
    for (var i = 0; i < rows.length; i++) {
      var g = rows[i];
      var r = {
        field: g.querySelector('[data-k="field"]').value,
        op: g.querySelector('[data-k="op"]').value
      };
      var v = g.querySelector('[data-k="value"]');
      var mn = g.querySelector('[data-k="min"]');
      var mx = g.querySelector('[data-k="max"]');
      var vs = g.querySelector('[data-k="values"]');
      if (v) { r.value = v.value.trim(); }
      if (vs) {
        r.values = vs.value.split(',').map(function (x) { return x.trim(); }).filter(Boolean);
      }
      if (mn && mn.value !== '') {
        r.min = parseFloat(mn.value);
        // added / lastPlayed 用户填的是日期，后端存的是纳秒时间戳
        if (TIME[r.field] && isNaN(r.min)) { r.min = 0; }
        if (TIME[r.field]) { r.min = nsOf(mn.value); }
      }
      if (mx && mx.value !== '') {
        r.max = TIME[r.field] ? nsOf(mx.value) : parseFloat(mx.value);
      }
      out.push(r);
    }
    return out;
  }

  // "2026-11-01"（日期选择器）或纯数字（直接给时间戳）都收
  function nsOf(v) {
    var s = String(v).trim();
    if (!s) { return 0; }
    if (/^\d+$/.test(s)) {
      var n = parseFloat(s);
      return n < 1e12 ? n * 1e9 : n;   // 秒 → 纳秒；已经是纳秒就不动
    }
    var ms = Date.parse(s);
    return isFinite(ms) ? ms * 1e6 : 0;
  }

  /* ── 面板 ────────────────────────────────────────── */
  function panel() {
    var ov = openPanel(t('智能列表', 'Smart playlists'), '');
    var box = ov.querySelector('.mp-bd');
    box.innerHTML =
      '<div class="mp-row"><span class="grow mp-note" id="sm-note">' +
      t('规则存的是「条件」，曲库变了列表会自己变。', 'Rules, not snapshots: the list follows your library.') + '</span>' +
      '<button class="mp-btn" id="sm-new">' + t('新建', 'New') + '</button></div>' +
      '<div id="sm-lists"><p class="mp-note">' + t('读取中…', 'Loading…') + '</p></div>' +
      '<div class="mp-sec" id="sm-edit" hidden></div>';

    box.querySelector('#sm-new').onclick = function () { startEdit(null); };
    refresh();
  }

  function refresh() {
    var box = bd();
    if (!box) { return; }
    var host = box.querySelector('#sm-lists');
    api('/api/smartlists').then(function (d) {
      lists = (d && d.items) || [];
      if (!lists.length) {
        host.innerHTML = '<p class="mp-note">' + t('还没有智能列表。试一张「最近添加」：排序按加入时间倒序，条数 50。',
          'No smart playlists yet.') + '</p>';
        return;
      }
      host.innerHTML = lists.map(function (l) {
        var rules = (l.rules || []).length;
        return '<div class="mp-sm-item" data-id="' + esc(l.id) + '">' +
          '<span class="nm">' + esc(l.name) + '</span>' +
          '<span class="ct">' + (l.count != null ? l.count : '?') + '/' + (l.total != null ? l.total : '?') +
          (rules ? ' · ' + rules + t(' 条规则', ' rules') : '') + '</span>' +
          '<button class="mp-btn ghost" data-act="play">' + t('播放', 'Play') + '</button>' +
          '<button class="mp-btn ghost" data-act="edit">' + t('编辑', 'Edit') + '</button>' +
          '<button class="mp-sm-x" data-act="del">✕</button>' +
          '</div>';
      }).join('');
      Array.prototype.forEach.call(host.querySelectorAll('.mp-sm-item'), function (row) {
        var id = row.getAttribute('data-id');
        row.querySelector('[data-act="play"]').onclick = function () { playList(id); };
        row.querySelector('[data-act="edit"]').onclick = function () {
          startEdit(lists.filter(function (x) { return x.id === id; })[0] || null);
        };
        row.querySelector('[data-act="del"]').onclick = function () { del(id); };
      });
    }).catch(function (e) {
      host.innerHTML = '<p class="mp-note">' + esc(e.message) + '</p>';
    });
  }

  function startEdit(l) {
    editing = l || null;
    var box = bd();
    if (!box) { return; }
    var host = box.querySelector('#sm-edit');
    host.hidden = false;
    var rulesHTML = ((l && l.rules) || []).map(ruleRow).join('');
    host.innerHTML =
      '<h3>' + (l ? t('编辑列表', 'Edit list') : t('新建列表', 'New list')) + '</h3>' +
      '<div class="mp-row"><input class="mp-in" id="sm-name" placeholder="' + t('列表名，例如「通勤 30 分钟」', 'Name') +
      '" value="' + esc((l && l.name) || '') + '"></div>' +
      '<div class="mp-row">' +
      '<label class="mp-note">' + t('满足', 'Match') + ' <select class="mp-in" id="sm-match">' +
      '<option value="all"' + (!l || l.match !== 'any' ? ' selected' : '') + '>全部</option>' +
      '<option value="any"' + (l && l.match === 'any' ? ' selected' : '') + '>任一</option></select></label>' +
      '<label class="mp-note">' + t('排序', 'Sort') + ' <select class="mp-in" id="sm-sort">' + opt(SORTS, (l && l.sort) || 'title') + '</select></label>' +
      '<label class="mp-note">' + t('条数', 'Limit') + ' <input class="mp-in" id="sm-limit" type="number" min="0" max="5000" style="width:80px" value="' +
      ((l && l.limit) || 0) + '"></label>' +
      '<label class="mp-note"><input type="checkbox" id="sm-rev"' + (l && l.reverse ? ' checked' : '') + '> ' + t('反向', 'Reverse') + '</label>' +
      '</div>' +
      '<div id="sm-rules">' + rulesHTML + '</div>' +
      '<div class="mp-row"><button class="mp-btn ghost" id="sm-add-rule">' + t('＋ 加一条条件', '+ Rule') + '</button>' +
      '<span class="grow"></span>' +
      '<button class="mp-btn ghost" id="sm-cancel">' + t('取消', 'Cancel') + '</button>' +
      '<button class="mp-btn" id="sm-preview">' + t('预演', 'Preview') + '</button>' +
      '<button class="mp-btn" id="sm-save">' + t('保存', 'Save') + '</button></div>' +
      '<div class="mp-ops-res" id="sm-res"></div>';

    host.querySelector('#sm-add-rule').onclick = function () {
      var w = document.createElement('div');
      w.innerHTML = ruleRow(null);
      host.querySelector('#sm-rules').appendChild(w.firstChild);
      bindRules(host);
      syncRow(host.querySelector('#sm-rules').lastChild);
    };
    host.querySelector('#sm-cancel').onclick = function () { host.hidden = true; host.innerHTML = ''; };
    host.querySelector('#sm-save').onclick = function () { save(false); };
    host.querySelector('#sm-preview').onclick = function () { save(true); };
    bindRules(host);
    Array.prototype.forEach.call(host.querySelectorAll('.mp-sm-rule'), syncRow);
    host.scrollIntoView({ block: 'nearest' });
  }

  function bindRules(host) {
    Array.prototype.forEach.call(host.querySelectorAll('.mp-sm-rule'), function (row) {
      row.querySelector('[data-k="field"]').onchange = function () { syncRow(row); };
      row.querySelector('[data-k="op"]').onchange = function () { syncRow(row); };
      row.querySelector('.mp-sm-x').onclick = function () { row.remove(); };
    });
  }

  // 字段/比较方式一变，第三个输入框要换形状（数字 / 是-否 / 区间 / 逗号列表 / 日期）
  function syncRow(row) {
    if (!row) { return; }
    var f = row.querySelector('[data-k="field"]');
    var o = row.querySelector('[data-k="op"]');
    if (!f || !o) { return; }
    var cur = row.querySelector('[data-k="value"]');
    var st = { field: f.value, op: o.value, value: cur ? cur.value : '', values: [] };
    var vs = row.querySelector('[data-k="values"]');
    if (vs) { st.values = vs.value.split(',').filter(Boolean); }
    var mn = row.querySelector('[data-k="min"]');
    var mx = row.querySelector('[data-k="max"]');
    if (mn && mn.value !== '') { st.min = TIME[f.value] ? nsOf(mn.value) : parseFloat(mn.value); }
    if (mx && mx.value !== '') { st.max = TIME[f.value] ? nsOf(mx.value) : parseFloat(mx.value); }

    var tmp = document.createElement('div');
    tmp.innerHTML = ruleRow(st);
    var fresh = tmp.firstChild;
    fresh.querySelector('[data-k="field"]').value = f.value;
    fresh.querySelector('[data-k="op"]').value = o.value;
    var parent = row.parentNode;
    parent.replaceChild(fresh, row);
    bindRules(parent);
  }

  function formBody() {
    var host = bd();
    var box = host.querySelector('#sm-edit');
    return {
      name: box.querySelector('#sm-name').value.trim(),
      match: box.querySelector('#sm-match').value,
      sort: box.querySelector('#sm-sort').value,
      limit: parseInt(box.querySelector('#sm-limit').value, 10) || 0,
      reverse: box.querySelector('#sm-rev').checked,
      rules: collectRules(box)
    };
  }

  function save(dry) {
    var b = formBody();
    if (!b.name) { toast(t('先给列表起个名字', 'Name it first'), true); return; }
    var p = editing
      ? api('/api/smartlists/' + encodeURIComponent(editing.id), { method: 'POST', body: b })
      : api('/api/smartlists', { method: 'POST', body: b });
    p.then(function (d) {
      if (dry) {
        var id = (d && d.list && d.list.id) || (editing && editing.id);
        return api('/api/smartlists/' + encodeURIComponent(id)).then(function (r) {
          paintPreview(r);
          editing = d && d.list ? d.list : editing;
          refresh();
        });
      }
      editing = (d && d.list) || editing;
      toast(t('已保存', 'Saved'));
      refresh();
      if (editing) {
        api('/api/smartlists/' + encodeURIComponent(editing.id)).then(paintPreview).catch(function () {});
      }
    }).catch(function (e) { toast(e.message, true); });
  }

  function paintPreview(r) {
    var res = bd() && bd().querySelector('#sm-res');
    if (!res) { return; }
    preview = (r && r.items) || [];
    var l = (r && r.list) || {};
    res.innerHTML = '<div class="mp-note">' + t('命中 ', 'Matched ') + (l.count || 0) +
      ' / ' + (l.total || 0) + t(' 首', '') + '</div>' +
      (preview.length ? preview.slice(0, 60).map(function (it) {
        return '<div class="mp-ops-it"><span class="grow">' + esc(it.title || it.name || '') +
          '</span><span class="sub">' + esc(it.artist || '') + '</span></div>';
      }).join('') : '<p class="mp-note">' + t('没有命中任何歌，条件放宽一点试试', 'Nothing matched') + '</p>') +
      (preview.length > 60 ? '<p class="mp-note">' + t('只显示前 60 首', 'Top 60 shown') + '</p>' : '');
  }

  function playList(id) {
    api('/api/smartlists/' + encodeURIComponent(id)).then(function (r) {
      var items = ((r && r.items) || []).map(function (e) {
        return window.MPApp ? window.MPApp.itemFromEntry(e) : null;
      }).filter(Boolean);
      if (!items.length) { toast(t('这张列表还是空的', 'Empty list'), true); return; }
      window.MPApp.playItem(items[0], items, 0);
    }).catch(function (e) { toast(e.message, true); });
  }

  function del(id) {
    api('/api/smartlists/' + encodeURIComponent(id), { method: 'DELETE' }).then(function () {
      toast(t('已删除', 'Deleted'));
      refresh();
    }).catch(function (e) { toast(e.message, true); });
  }

  /* ── 入口 ────────────────────────────────────────── */
  function boot() {
    if (document.getElementById('mp-smart-fab')) { return; }
    var b = document.createElement('button');
    b.className = 'mp-sm-fab';
    b.id = 'mp-smart-fab';
    b.type = 'button';
    b.title = t('智能列表：按规则自动生成的播放列表', 'Smart playlists');
    b.textContent = '⚡';
    b.onclick = function () { panel(); };
    document.body.appendChild(b);
  }

  if (document.readyState === 'complete' || document.readyState === 'interactive') {
    setTimeout(boot, 1300);
  } else {
    document.addEventListener('DOMContentLoaded', function () { setTimeout(boot, 1300); });
  }
})();
