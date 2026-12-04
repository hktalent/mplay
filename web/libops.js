/* mplay · 库管理面板（v3.4.0）
 *
 * 补的是「专业播放器都有、我们没有」的那几个库管理能力：
 *   - 批量改标签（MP3 ID3v2.3 / FLAC Vorbis，可模板展开、只补空字段、先预演）
 *   - 批量重命名（模板 + 冲突检测 + 预演 + 侧车歌词跟着走）
 *   - 重复曲目检测（同大小同标题/同大小同时长归组，可一键选保留）
 *   - 移到回收站（不物理删除，落在 <缓存>/trash/<时间戳>/）
 *
 * 依赖 account.js 暴露的 window.MPAccount（请求封装/弹层/样式/toast）。
 */
(function () {
  'use strict';

  var A = window.MPAccount;
  if (!A) { return; }
  var api = A.api, toast = A.toast, openPanel = A.openPanel, esc = A.esc, t = A.t;

  var picked = {};        // id -> true
  var lastItems = [];     // 当前列表

  var CSS = [
    '.mp-ops-fab{position:fixed;right:14px;bottom:calc(150px + env(safe-area-inset-bottom) + 54px);z-index:40;',
    'width:44px;height:44px;border-radius:50%;border:1px solid var(--line,#2a3b46);background:var(--card,#111e26);',
    'color:var(--fg,#e8f1f6);font-size:19px;box-shadow:0 6px 18px rgba(0,0,0,.35);cursor:pointer}',
    '.mp-ops-fab:hover{border-color:var(--accent,#4cc9f0)}',
    '.mp-ops-list{max-height:34vh;overflow:auto;border:1px solid var(--line,#2a3b46);border-radius:10px;padding:4px 8px;margin:8px 0}',
    '.mp-ops-it{display:flex;gap:8px;align-items:center;padding:5px 0;border-bottom:1px dashed rgba(255,255,255,.06)}',
    '.mp-ops-it .grow{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}',
    '.mp-ops-it .sub{color:var(--muted,#8ba3b1);font-size:11px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}',
    '.mp-ops-legend{display:flex;flex-wrap:wrap;gap:6px;margin:6px 0;color:var(--muted,#8ba3b1);font-size:11px}',
    '.mp-ops-res{max-height:24vh;overflow:auto;font-size:12px;margin-top:8px}',
    '.mp-ops-res .ok{color:#69db7c}.mp-ops-res .bad{color:#ff6b6b}',
    '.mp-ops-grp{border:1px solid var(--line,#2a3b46);border-radius:10px;padding:8px;margin:8px 0}',
    '.mp-ops-grp h4{margin:0 0 6px;font-size:12px;color:var(--muted,#8ba3b1)}',
  ].join('');
  (function ensureCSS() {
    var s = document.createElement('style');
    s.textContent = CSS;
    document.head.appendChild(s);
  })();

  function fmtSize(n) {
    var u = ['B', 'KB', 'MB', 'GB'], i = 0, f = n || 0;
    while (f >= 1024 && i < u.length - 1) { f /= 1024; i++; }
    return i === 0 ? n + ' B' : f.toFixed(1) + ' ' + u[i];
  }
  function fmtTime(s) {
    s = Math.max(0, Math.floor(s || 0));
    return Math.floor(s / 60) + ':' + (s % 60 < 10 ? '0' : '') + (s % 60);
  }

  /* ── 面板 ─────────────────────────────────────────── */
  function panel() {
    if (A.status() && A.status().multiUser && !A.status().user) {
      toast(t('批量改标签/重命名需要先登录', 'Sign in to edit tags or rename'), true);
      return;
    }
    var ov = openPanel(t('库管理', 'Library tools'), '');
    var bd = ov.querySelector('.mp-bd');
    bd.innerHTML =
      '<div class="mp-row"><input class="mp-in" id="ops-q" placeholder="' + t('按歌名/歌手筛选，留空=全部', 'Filter by title/artist') + '">' +
      '<button class="mp-btn" id="ops-load">' + t('载入', 'Load') + '</button></div>' +
      '<div class="mp-row"><span class="grow" id="ops-count" class="mp-note"></span>' +
      '<button class="mp-btn ghost" id="ops-all">' + t('全选', 'All') + '</button>' +
      '<button class="mp-btn ghost" id="ops-none">' + t('清空', 'None') + '</button></div>' +
      '<div class="mp-ops-list" id="ops-list"><p class="mp-note">' + t('点「载入」取当前曲库（最多 500 首）', 'Hit Load to fetch up to 500 tracks') + '</p></div>' +

      '<div class="mp-sec"><h3>' + t('批量改标签', 'Batch tags') + '</h3>' +
      '<div class="mp-row"><input class="mp-in" id="tag-title" placeholder="' + t('标题', 'Title') + '">' +
      '<input class="mp-in" id="tag-artist" placeholder="' + t('歌手', 'Artist') + '"></div>' +
      '<div class="mp-row"><input class="mp-in" id="tag-album" placeholder="' + t('专辑', 'Album') + '">' +
      '<input class="mp-in" id="tag-albumartist" placeholder="' + t('专辑歌手', 'Album artist') + '"></div>' +
      '<div class="mp-row"><input class="mp-in" id="tag-year" placeholder="' + t('年份', 'Year') + '">' +
      '<input class="mp-in" id="tag-genre" placeholder="' + t('风格', 'Genre') + '"></div>' +
      '<div class="mp-ops-legend">' + t('可用模板：', 'Tokens: ') + '{title} {artist} {album} {albumArtist} {year} {ext} {dir}' +
      ' · ' + t('留空的字段不动；填了但想清空就勾「清空」，例如把标题清掉用空值 + 清空勾选', 'empty = keep') + '</div>' +
      '<div class="mp-row"><label class="mp-note"><input type="checkbox" id="tag-onlyempty"> ' +
      t('只补空字段（不覆盖已有值）', 'Only fill empty fields') + '</label></div>' +
      '<div class="mp-row"><button class="mp-btn ghost" id="tag-preview">' + t('预演', 'Preview') + '</button>' +
      '<button class="mp-btn" id="tag-apply">' + t('写入所选', 'Write selected') + '</button></div>' +
      '<div class="mp-ops-res" id="tag-res"></div></div>' +

      '<div class="mp-sec"><h3>' + t('批量重命名', 'Batch rename') + '</h3>' +
      '<div class="mp-row"><input class="mp-in" id="ren-pattern" value="{artist} - {title}" placeholder="{artist}/{album}/{title}">' +
      '<button class="mp-btn" id="ren-apply">' + t('改名', 'Rename') + '</button></div>' +
      '<div class="mp-row"><button class="mp-btn ghost" id="ren-preview">' + t('预演', 'Preview') + '</button>' +
      '<span class="mp-note">' + t('模板里带 / 会在当前目录下建子目录；同名冲突会先报出来，不会强行覆盖。',
        'A "/" in the template creates sub-folders; conflicts are reported, never overwritten.') + '</span></div>' +
      '<div class="mp-ops-res" id="ren-res"></div></div>' +

      '<div class="mp-sec"><h3>' + t('在线补全标签', 'Online tags') + '</h3>' +
      '<div class="mp-row"><button class="mp-btn" id="sc-one">' + t('给选中的那首查', 'Look up selected') + '</button>' +
      '<button class="mp-btn ghost" id="sc-batch">' + t('批量补 5 首（缺歌手/来自文件名）', 'Batch 5 (missing/from filename)') + '</button>' +
      '<span class="mp-note" id="sc-status"></span></div>' +
      '<div class="mp-row"><label class="mp-note"><input type="checkbox" id="sc-fp"> ' +
      t('先用音频指纹（要装 fpcalc，并在设置里填 AcoustID key）', 'Fingerprint first (needs fpcalc + AcoustID key)') + '</label></div>' +
      '<div class="mp-ops-res" id="sc-res"></div></div>' +

      '<div class="mp-sec"><h3>' + t('重复曲目', 'Duplicates') + '</h3>' +
      '<div class="mp-row"><button class="mp-btn" id="dup-scan">' + t('检测重复', 'Find duplicates') + '</button>' +
      '<span class="mp-note" id="dup-note"></span></div>' +
      '<div id="dup-box"></div></div>';

    bd.querySelector('#ops-load').onclick = load;
    bd.querySelector('#ops-q').onkeydown = function (e) { if (e.key === 'Enter') { load(); } };
    bd.querySelector('#ops-all').onclick = function () {
      lastItems.forEach(function (it) { picked[it.id] = true; });
      paintList();
    };
    bd.querySelector('#ops-none').onclick = function () { picked = {}; paintList(); };
    bd.querySelector('#tag-preview').onclick = function () { submitTags(true); };
    bd.querySelector('#tag-apply').onclick = function () { submitTags(false); };
    bd.querySelector('#ren-preview').onclick = function () { submitRename(true); };
    bd.querySelector('#ren-apply').onclick = function () { submitRename(false); };
    bd.querySelector('#dup-scan').onclick = scanDup;
    bd.querySelector('#sc-one').onclick = scrapeOne;
    bd.querySelector('#sc-batch').onclick = scrapeBatch;
    scrapeStatus();
  }


  /* ── 在线刮削（v3.4.1）────────────────────────────
     先「只查不写」把候选摆出来，用户点「用这条」才落盘 —— 自动写错标签
     比不写更烦人，MusicBrainz 的同名录音太多了。 */
  function scrapeStatus() {
    var bd = document.querySelector('#mp-acct-ov .mp-bd');
    if (!bd) { return; }
    var note = bd.querySelector('#sc-status');
    if (!note) { return; }
    api('/api/scrape/status').then(function (d) {
      if (!d || !d.enabled) { note.textContent = t('服务端未启用', 'disabled'); return; }
      var bits = [];
      bits.push(d.musicbrainz ? t('MusicBrainz 可用', 'MusicBrainz ok') : t('MusicBrainz 不通', 'MusicBrainz down'));
      bits.push(d.fpcalc ? t('fpcalc 已装', 'fpcalc ok') : t('无 fpcalc', 'no fpcalc'));
      bits.push(d.acoustid ? t('AcoustID 已配', 'AcoustID set') : t('无 AcoustID key', 'no AcoustID key'));
      note.textContent = bits.join(' · ');
      var fp = bd.querySelector('#sc-fp');
      if (fp) { fp.disabled = !(d.fpcalc && d.acoustid); }
    }).catch(function () { note.textContent = ''; });
  }

  function currentIDs() {
    var ids = Object.keys(picked).filter(function (k) { return picked[k]; });
    return ids;
  }

  function scrapedBox() {
    var bd = document.querySelector('#mp-acct-ov .mp-bd');
    return bd ? bd.querySelector('#sc-res') : null;
  }

  function fillTagHelp(btn) {
    var fp = document.querySelector('#mp-acct-ov #sc-fp');
    var mode = (fp && fp.checked && !fp.disabled) ? 'fingerprint' : 'tags';
    return { btn: btn, mode: mode };
  }

  function scrapeOne() {
    var ids = currentIDs();
    var res = scrapedBox();
    if (!ids.length) { toast(t('先在上面的列表里勾一首', 'Pick a track first'), true); return; }
    if (ids.length > 1) { toast(t('一次只查一首，已用第一首', 'One at a time; using the first'), false); }
    var id = ids[0];
    var cfg = fillTagHelp();
    if (res) { res.innerHTML = '<p class="mp-note">' + t('查询中…（MusicBrainz 限速，约 1–3 秒）', 'Looking up…') + '</p>'; }
    api('/api/track/' + encodeURIComponent(id) + '/scrape', { method: 'POST', body: { mode: cfg.mode } })
      .then(function (d) { paintCandidates(id, d, cfg.mode); })
      .catch(function (e) {
        if (res) { res.innerHTML = '<p class="bad">' + esc(e.message) + '</p>'; }
      });
  }

  function paintCandidates(id, d, mode) {
    var res = scrapedBox();
    if (!res) { return; }
    var items = (d && d.items) || [];
    if (!items.length) {
      res.innerHTML = '<p class="mp-note">' + esc((d && d.note) || t('没找到匹配', 'No match')) + '</p>';
      return;
    }
    res.innerHTML =
      '<p class="mp-note">' + (d.via === 'fingerprint' ? t('按指纹找到 ', 'By fingerprint: ') : t('按标签找到 ', 'By tags: ')) +
      items.length + t(' 条候选', ' candidates') + '</p>' +
      items.map(function (c, i) {
        return '<div class="mp-ops-it">' +
          '<span class="grow">' + esc(c.title || '') + (c.album ? ' <span class="sub">' + esc(c.album) + '</span>' : '') + '</span>' +
          '<span class="sub">' + esc(c.artist || '') + (c.year ? ' · ' + esc(c.year) : '') +
          (c.score ? ' · ' + c.score + '%' : '') + '</span>' +
          '<button class="mp-btn ghost" data-pick="' + i + '">' + t('用这条', 'Use') + '</button>' +
          '</div>';
      }).join('');
    Array.prototype.forEach.call(res.querySelectorAll('[data-pick]'), function (b) {
      b.onclick = function () {
        var pick = parseInt(b.getAttribute('data-pick'), 10) || 0;
        b.disabled = true;
        b.textContent = t('写入中…', 'Writing…');
        api('/api/track/' + encodeURIComponent(id) + '/scrape', {
          method: 'POST', body: { mode: mode, apply: true, pick: pick }
        }).then(function (r) {
          b.textContent = t('已写入', 'Done');
          toast((r && r.note) || t('已写入标签', 'Tags written'));
          if (window.MPApp) { window.MPApp.loadLibrary(); }
        }).catch(function (e) {
          b.disabled = false;
          b.textContent = t('用这条', 'Use');
          toast(e.message, true);
        });
      };
    });
  }

  function scrapeBatch() {
    var ids = currentIDs();
    var res = scrapedBox();
    if (res) { res.innerHTML = '<p class="mp-note">' + t('批量查询中…每首约 1 秒，最多 10 首', 'Working…') + '</p>'; }
    var body = { limit: 5, onlyMissing: true, apply: true };
    if (ids.length) { body.ids = ids.slice(0, 10); body.onlyMissing = false; body.limit = Math.min(10, ids.length); }
    api('/api/library/scrape', { method: 'POST', body: body }).then(function (d) {
      var rows = (d && d.items) || [];
      if (!res) { return; }
      if (!rows.length) { res.innerHTML = '<p class="mp-note">' + esc((d && d.note) || t('没有需要补的', 'Nothing to do')) + '</p>'; return; }
      res.innerHTML = rows.map(function (r) {
        return '<div class="mp-ops-it"><span class="grow">' + esc(r.title || r.id) + '</span>' +
          '<span class="sub ' + (r.error ? 'bad' : (r.applied ? 'ok' : '')) + '">' +
          esc(r.error || r.applied || (r.count + t(' 条命中未写入', ' candidates'))) + '</span></div>';
      }).join('');
      if (window.MPApp) { window.MPApp.loadLibrary(); }
    }).catch(function (e) {
      if (res) { res.innerHTML = '<p class="bad">' + esc(e.message) + '</p>'; }
    });
  }

  function load() {
    var bd = document.querySelector('#mp-acct-ov .mp-bd');
    if (!bd) { return; }
    var q = bd.querySelector('#ops-q').value.trim();
    var box = bd.querySelector('#ops-list');
    box.innerHTML = '<p class="mp-note">' + t('读取中…', 'Loading…') + '</p>';
    api('/api/library?limit=500&kind=audio' + (q ? '&q=' + encodeURIComponent(q) : ''))
      .then(function (d) {
        lastItems = ((d && d.items) || []).filter(function (x) { return x.path; });
        picked = {};
        paintList();
      })
      .catch(function (e) { box.innerHTML = '<p class="bad">' + esc(e.message) + '</p>'; });
  }

  function paintList() {
    var bd = document.querySelector('#mp-acct-ov .mp-bd');
    if (!bd) { return; }
    var box = bd.querySelector('#ops-list');
    var cnt = Object.keys(picked).length;
    var cc = bd.querySelector('#ops-count');
    if (cc) { cc.textContent = t('共 ', 'total ') + lastItems.length + t(' 首，已选 ', ', picked ') + cnt; }
    if (!lastItems.length) {
      box.innerHTML = '<p class="mp-note">' + t('没有可操作的本地曲目（对端曲目不能改）。', 'No local tracks to edit.') + '</p>';
      return;
    }
    box.innerHTML = lastItems.map(function (it) {
      return '<div class="mp-ops-it"><input type="checkbox" data-id="' + esc(it.id) + '"' +
        (picked[it.id] ? ' checked' : '') + '>' +
        '<div class="grow"><div class="grow">' + esc(it.title || it.name) + '</div>' +
        '<div class="sub">' + esc([it.artist, it.album, fmtTime(it.duration)].filter(Boolean).join(' · ')) + '</div></div>' +
        '<button class="mp-btn ghost" data-one="' + esc(it.id) + '" title="' + esc(it.path) + '">' +
        t('只看这首', 'only') + '</button></div>';
    }).join('');
    box.querySelectorAll('input[data-id]').forEach(function (cb) {
      cb.onchange = function () {
        var id = cb.getAttribute('data-id');
        if (cb.checked) { picked[id] = true; } else { delete picked[id]; }
        paintList();
      };
    });
    // 「只看这首」= 清空其他选择，方便单首精准操作
    box.querySelectorAll('[data-one]').forEach(function (b) {
      b.onclick = function () {
        picked = {};
        picked[b.getAttribute('data-one')] = true;
        paintList();
      };
    });
  }

  function ids() {
    var out = [];
    for (var k in picked) { if (picked[k]) { out.push(k); } }
    return out;
  }

  function renderRes(sel, data) {
    var bd = document.querySelector('#mp-acct-ov .mp-bd');
    var box = bd && bd.querySelector(sel);
    if (!box) { return; }
    var lines = ((data && data.items) || []).map(function (r) {
      var name = r.title || r.path || r.id;
      var detail = r.error || r.skipped || r.to || '';
      return '<div class="' + (r.ok && !r.error ? 'ok' : 'bad') + '">' +
        (r.ok && !r.error ? '✓ ' : '✗ ') + esc(name) +
        (detail ? ' — ' + esc(detail) : '') + '</div>';
    });
    box.innerHTML = '<div class="mp-note">' + esc((data && data.note) || '') + '</div>' + lines.join('');
  }

  function submitTags(dry) {
    var bd = document.querySelector('#mp-acct-ov .mp-bd');
    var list = ids();
    if (!list.length) { toast(t('先勾选曲目', 'Pick some tracks first'), true); return; }
    var patch = {};
    [['title', '#tag-title'], ['artist', '#tag-artist'], ['album', '#tag-album'],
     ['albumArtist', '#tag-albumartist'], ['year', '#tag-year'], ['genre', '#tag-genre']]
      .forEach(function (p) {
        var el = bd.querySelector(p[1]);
        if (el && el.value !== '') { patch[p[0]] = el.value; }
      });
    if (!Object.keys(patch).length) { toast(t('至少填一个字段', 'Fill at least one field'), true); return; }
    var onlyEmpty = !!(bd.querySelector('#tag-onlyempty') || {}).checked;
    api('/api/library/tags', { method: 'POST', body: { ids: list, patch: patch, dryRun: dry, onlyEmpty: onlyEmpty } })
      .then(function (d) { renderRes('#tag-res', d); toast(d.note || ''); })
      .catch(function (e) { toast(e.message, true); });
  }

  function submitRename(dry) {
    var bd = document.querySelector('#mp-acct-ov .mp-bd');
    var list = ids();
    if (!list.length) { toast(t('先勾选曲目', 'Pick some tracks first'), true); return; }
    var pat = bd.querySelector('#ren-pattern').value.trim() || '{artist} - {title}';
    api('/api/library/rename', { method: 'POST', body: { ids: list, pattern: pat, dryRun: !!dry } })
      .then(function (d) {
        renderRes('#ren-res', d);
        toast(d.note || '');
        if (!dry) { setTimeout(load, 1200); }
      })
      .catch(function (e) { toast(e.message, true); });
  }

  function scanDup() {
    var bd = document.querySelector('#mp-acct-ov .mp-bd');
    var box = bd.querySelector('#dup-box');
    var note = bd.querySelector('#dup-note');
    box.innerHTML = '<p class="mp-note">' + t('扫描中…', 'Scanning…') + '</p>';
    api('/api/library/duplicates').then(function (d) {
      if (note) { note.textContent = d.note || ''; }
      var groups = (d && d.items) || [];
      if (!groups.length) {
        box.innerHTML = '<p class="mp-note">' + t('没有发现重复。', 'No duplicates found.') + '</p>';
        return;
      }
      box.innerHTML = groups.map(function (g, gi) {
        return '<div class="mp-ops-grp"><h4>' + esc(g.key || '') + ' · ' + fmtSize(g.size) + '</h4>' +
          g.items.map(function (it) {
            return '<div class="mp-ops-it"><input type="radio" name="dupg' + gi + '" data-gid="' + gi +
              '" data-id="' + esc(it.id) + '"' + (it.id === g.keep ? ' checked' : '') + '>' +
              '<div class="grow"><div class="grow">' + esc(it.title) + '</div>' +
              '<div class="sub" title="' + esc(it.path) + '">' + esc(it.path) + '</div></div>' +
              '<span class="mp-tag">' + (it.id === g.keep ? t('建议保留', 'keep') : t('多余', 'extra')) + '</span></div>';
          }).join('') +
          '<div class="mp-row"><button class="mp-btn ghost" data-delgrp="' + gi + '">' +
          t('其余移到回收站', 'Move others to trash') + '</button></div></div>';
      }).join('');

      var cache = groups;
      box.querySelectorAll('[data-delgrp]').forEach(function (b) {
        b.onclick = function () {
          var gi2 = Number(b.getAttribute('data-delgrp'));
          var g = cache[gi2];
          var keepEl = box.querySelector('input[name="dupg' + gi2 + '"]:checked');
          var keep = keepEl ? keepEl.getAttribute('data-id') : g.keep;
          var toDel = g.items.filter(function (x) { return x.id !== keep; }).map(function (x) { return x.id; });
          if (!toDel.length) { return; }
          if (!confirm(t('把这 ' + toDel.length + ' 个文件移到回收站？（不删除，可在缓存目录 trash 里找回）',
            'Move these ' + toDel.length + ' files to trash? (recoverable)'))) { return; }
          api('/api/library/trash', { method: 'POST', body: { ids: toDel } })
            .then(function (r) { toast(r.note || ''); scanDup(); load(); })
            .catch(function (e) { toast(e.message, true); });
        };
      });
    }).catch(function (e) {
      box.innerHTML = '<p class="bad">' + esc(e.message) + '</p>';
    });
  }

  /* ── 悬浮入口 ─────────────────────────────────────── */
  function fab() {
    var b = document.createElement('button');
    b.id = 'mp-ops-fab';
    b.className = 'mp-ops-fab';
    b.type = 'button';
    b.textContent = '🛠';
    b.title = t('库管理：批量标签 / 重命名 / 去重', 'Library tools');
    b.onclick = panel;
    document.body.appendChild(b);
  }
  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', fab);
  } else {
    fab();
  }
})();
