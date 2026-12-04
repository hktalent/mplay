/* mplay · 播放列表（v1.9.0）
   独立成文件，避免 app.js 继续膨胀；对外只露 MPList，需要的东西由 app.js
   在 boot 时通过 bridge 注入（api / 播放 / 弹层 / 文案）。

   交互约定：
   - 卡片本身就是拖放目标：从曲库把歌拖到卡片上就加进这张列表；
   - 拖拽时底部浮出一条「拖到这里」的船坞，列出所有列表 + 新建；
   - 右键曲库条目 →「添加到播放列表」→ 多选列表（可现场新建）；
   - 进入列表点任意一首，队列就是整张列表，从这首开始播。 */
(function (global) {
  'use strict';
  const MPList = (global.MPList = global.MPList || {});
  let B = null;             // bridge
  let lists = [];           // 列表概要
  let current = null;       // 当前打开的列表详情
  let busy = false;

  MPList.boot = function (bridge) { B = bridge; };

  const T = function (s) { return B ? B.T(s) : s; };
  const esc = function (s) { return B ? B.esc(s) : String(s == null ? '' : s); };
  const q = function (sel, root) { return (root || document).querySelector(sel); };
  const qa = function (sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); };

  /* ── 数据 ─────────────────────────────────────────── */
  MPList.load = async function () {
    const data = await B.api('/api/playlists');
    lists = data.playlists || [];
    return lists;
  };

  MPList.playlistNames = function () { return lists.map(function (p) { return { id: p.id, name: p.name, count: p.count }; }); };

  MPList.render = async function () {
    const grid = q('#pl-grid');
    if (!grid) return;
    grid.innerHTML = '<p class="tiny">' + esc(T('正在读取播放列表…')) + '</p>';
    try {
      await MPList.load();
    } catch (e) {
      grid.innerHTML = '';
      B.toastErr(e);
      return;
    }
    const sub = q('#pl-sub');
    if (sub) {
      const total = lists.reduce(function (n, p) { return n + (p.count || 0); }, 0);
      sub.textContent = lists.length
        ? T('共 ') + lists.length + T(' 张列表 · ') + total + T(' 首')
        : T('还没有列表：新建一张，或从「音乐」导入');
    }
    q('#pl-empty').hidden = lists.length > 0;
    grid.innerHTML = '';
    if (!lists.length) return;
    const frag = document.createDocumentFragment();
    lists.forEach(function (p) { frag.appendChild(card(p)); });
    grid.appendChild(frag);
  };

  function card(p) {
    const el = document.createElement('article');
    el.className = 'pl-card';
    el.dataset.id = p.id;
    const missing = Math.max(0, (p.count || 0) - (p.playable || 0));
    el.innerHTML =
      '<div class="pl-cover"><span class="pl-ico">♪</span><span class="pl-count">' + (p.count || 0) + '</span></div>' +
      '<div class="pl-body"><div class="pl-name">' + esc(p.name) + '</div>' +
      '<div class="pl-meta">' + (p.count || 0) + T(' 首') +
      (missing ? T(' · ') + missing + T(' 首不在曲库') : '') +
      (p.source === 'music' ? T(' · 来自「音乐」') : p.source === 'xml' ? T(' · 来自 XML') : p.source === 'm3u' ? T(' · 来自 M3U') : '') +
      '</div></div>' +
      '<div class="pl-acts">' +
      '<button class="ico pl-play" type="button" aria-label="' + esc(T('播放这张列表')) + '" title="' + esc(T('播放这张列表')) + '">' +
      '<svg viewBox="0 0 24 24"><path d="M8 5l11 7-11 7z"/></svg></button>' +
      '<button class="ico pl-more" type="button" aria-label="' + esc(T('更多')) + '" title="' + esc(T('更多')) + '">⋯</button>' +
      '</div>';

    el.addEventListener('click', function (ev) {
      if (ev.target.closest('.pl-play') || ev.target.closest('.pl-more')) return;
      B.go('playlist', { id: p.id });
    });
    el.addEventListener('dblclick', function () { MPList.play(p.id); });
    q('.pl-play', el).addEventListener('click', function (ev) { ev.stopPropagation(); MPList.play(p.id); });
    q('.pl-more', el).addEventListener('click', function (ev) {
      ev.stopPropagation();
      menu(p);
    });
    // 拖放：从曲库拖过来的歌直接进这张列表
    el.addEventListener('dragover', function (ev) {
      if (!B.dragIds().length) return;
      ev.preventDefault();
      el.classList.add('is-drop');
    });
    el.addEventListener('dragleave', function () { el.classList.remove('is-drop'); });
    el.addEventListener('drop', function (ev) {
      ev.preventDefault();
      el.classList.remove('is-drop');
      addTo(p.id, B.dragIds(), ev.dataTransfer);
    });
    return el;
  }

  function menu(p) {
    const rows = [
      [T('播放这张列表'), function () { MPList.play(p.id); }],
      [T('打开'), function () { B.go('playlist', { id: p.id }); }],
      [T('重命名'), function () { rename(p); }],
      [T('删除列表'), function () { remove(p); }]
    ];
    const html = rows.map(function (r, i) {
      return '<button class="cand" style="width:100%;cursor:pointer" data-i="' + i + '"><div class="t">' + esc(r[0]) + '</div></button>';
    }).join('');
    B.openModal(p.name, html);
    qa('#modal-body .cand').forEach(function (b) {
      b.addEventListener('click', function () { B.closeModal(); rows[Number(b.dataset.i)][1](); });
    });
  }

  async function rename(p) {
    const name = window.prompt(T('新的列表名'), p.name);
    if (name == null) return;
    const v = String(name).trim();
    if (!v || v === p.name) return;
    try {
      await B.api('/api/playlists/' + encodeURIComponent(p.id), { method: 'POST', body: { name: v } });
      B.toast(T('已重命名'));
      MPList.render();
      if (current && current.id === p.id) MPList.renderDetail(p.id);
    } catch (e) { B.toastErr(e); }
  }

  async function remove(p) {
    if (!window.confirm(T('删除「') + p.name + T('」这张列表？（不会删除歌曲文件）'))) return;
    try {
      await B.api('/api/playlists/' + encodeURIComponent(p.id), { method: 'DELETE' });
      B.toast(T('已删除列表'));
      if (current && current.id === p.id) { current = null; B.go('playlists'); }
      MPList.render();
    } catch (e) { B.toastErr(e); }
  }

  /* ── 详情 ─────────────────────────────────────────── */
  MPList.renderDetail = async function (id) {
    const box = q('#pld-list');
    if (!box) return;
    box.innerHTML = '<p class="tiny">' + esc(T('读取中…')) + '</p>';
    let data;
    try {
      data = await B.api('/api/playlists/' + encodeURIComponent(id));
    } catch (e) {
      box.innerHTML = '';
      B.toastErr(e);
      return;
    }
    current = data;
    const name = q('#pld-name');
    if (name) name.textContent = data.name;
    const playable = (data.tracks || []).filter(function (t) { return t.playable; }).length;
    const sub = q('#pld-sub');
    if (sub) {
      const missing = (data.count || 0) - playable;
      sub.textContent = (data.count || 0) + T(' 首') + (missing ? T(' · ') + missing + T(' 首不在曲库（灰色）') : '') +
        T(' · 进入后点任意一首，从这首开始放整张列表');
    }
    box.innerHTML = '';
    if (!data.tracks || !data.tracks.length) {
      box.innerHTML = T('<p class="pl-empty-line">这张列表还是空的：从曲库拖歌过来，或点右上角「添加曲目」。</p>');
      return;
    }
    const frag = document.createDocumentFragment();
    data.tracks.forEach(function (t, i) { frag.appendChild(detailRow(t, i, data)); });
    box.appendChild(frag);
  };

  function detailRow(t, i, data) {
    const row = document.createElement('div');
    row.className = 'track-row pl-row' + (t.playable ? '' : ' is-missing');
    // 和曲库用同一套图标：有封面用封面，没有（或文件不在）用歌名首字。
    const cover = t.playable && t.hasCover ? B.withToken('/cover/' + encodeURIComponent(t.id)) : '';
    const thumb = window.MPThumb
      ? window.MPThumb.make({ title: t.title, cover: cover, seed: t.id })
      : (function () {
        const th = document.createElement('div');
        th.className = 'thumb';
        const ph = document.createElement('div');
        ph.className = 'ph';
        ph.textContent = (t.title || '?').trim().charAt(0).toUpperCase() || '♪';
        th.appendChild(ph);
        return th;
      })();
    const idx = document.createElement('span');
    idx.className = 'pl-idx';
    idx.textContent = String(i + 1);
    thumb.appendChild(idx);

    const meta = document.createElement('div');
    meta.className = 'track-meta';
    meta.innerHTML = '<div class="track-title">' + esc(t.title) + '</div>' +
      '<div class="track-sub">' + esc(t.artist || T('未知歌手')) + (t.album ? ' · ' + esc(t.album) : '') +
      (t.remote ? ' · ' + T('在线') : '') +
      (t.playable ? '' : ' · ' + T('不在当前曲库')) + '</div>';

    const side = document.createElement('div');
    side.className = 'track-side';
    const dur = document.createElement('span');
    dur.className = 'track-dur';
    dur.textContent = t.duration ? B.fmtTime(t.duration) : '';
    side.appendChild(dur);
    if (t.playable) {
      const b = document.createElement('button');
      b.type = 'button';
      b.className = 'play-btn';
      b.title = T('从这首开始播放');
      b.innerHTML = '<svg viewBox="0 0 24 24"><path d="M8 5l11 7-11 7z"/></svg>';
      b.addEventListener('click', function (ev) {
        ev.stopPropagation();
        if (ev.detail > 1) return;
        playAt(i, true);
      });
      b.addEventListener('dblclick', function (ev) { ev.stopPropagation(); openAt(i); });
      side.appendChild(b);
    }
    const rm = document.createElement('button');
    rm.type = 'button';
    rm.className = 'ico pl-rm';
    rm.title = T('从列表里移除');
    rm.setAttribute('aria-label', T('从列表里移除'));
    rm.innerHTML = '<svg viewBox="0 0 24 24"><path d="M6 6l12 12M18 6l-12 12"/></svg>';
    rm.addEventListener('click', function (ev) {
      ev.stopPropagation();
      removeTrack(t);
    });
    side.appendChild(rm);

    row.appendChild(thumb);
    row.appendChild(meta);
    row.appendChild(side);
    row.addEventListener('click', function (ev) {
      if (ev.detail > 1) return;
      if (!t.playable) { B.toast(T('这首不在当前曲库，重新扫描或换个版本'), true); return; }
      playAt(i, true);
    });
    row.addEventListener('dblclick', function (ev) {
      if (ev.target.closest('.track-side')) return;
      if (t.playable) openAt(i);
    });
    return row;
  }

  function playAt(i, keepView) {
    if (!current) return;
    const entries = (current.tracks || []).filter(function (t) { return t.playable; });
    const src = (current.tracks || [])[i];
    if (!src || !src.playable) return;
    const queue = entries.map(entryItem);
    const at = entries.findIndex(function (t) { return t.id === src.id; });
    B.playItem(queue[at], queue, at, undefined, { keepView: !!keepView });
  }

  function openAt(i) {
    if (!current) return;
    const src = (current.tracks || [])[i];
    if (!src || !src.playable) return;
    const cur = B.state && B.state().current;
    const key = src.remote ? 'remote:' + src.id : 'lib:' + src.id;
    if (cur && cur.key === key) { B.openPlayer(); return; }
    playAt(i, false);
  }

  function entryItem(t) {
    if (t.remote) {
      // 在线歌（酷我）：列表里只存 rid，播放时由服务端现解析直链。
      return B.itemFromRef({
        id: t.id, title: t.title, artist: t.artist, album: t.album,
        duration: t.duration || 0, stream: t.stream, mode: 'remote',
        source: 'kuwo', sourceName: t.sourceName || '酷我音乐', kind: 'audio'
      });
    }
    return B.itemFromEntry({
      id: t.id, title: t.title, artist: t.artist, album: t.album,
      kind: t.kind || 'audio', duration: t.duration || 0, hasCover: !!t.hasCover,
      peer: t.peer || '', peerOnline: t.peerOnline
    });
  }

  async function removeTrack(t) {
    if (!current) return;
    if (!t.staleId && !t.playable) {
      // 没有曲库 id 的条目（导入来的、当前曲库没有）：按歌名删，走整体替换
      const keep = (current.tracks || []).filter(function (x) { return x !== t; }).map(toStored);
      try {
        await B.api('/api/playlists/' + encodeURIComponent(current.id), { method: 'POST', body: { tracks: keep } });
        B.toast(T('已从列表移除'));
        MPList.renderDetail(current.id);
      } catch (e) { B.toastErr(e); }
      return;
    }
    const key = t.id || t.staleId;
    try {
      await B.api('/api/playlists/' + encodeURIComponent(current.id) + '/tracks/' + encodeURIComponent(key), { method: 'DELETE' });
      B.toast(T('已从列表移除'));
      MPList.renderDetail(current.id);
    } catch (e) { B.toastErr(e); }
  }

  function toStored(t) {
    return { id: t.id || '', title: t.title, artist: t.artist || '', album: t.album || '', duration: t.duration || 0 };
  }

  /* ── 播放整张列表 ─────────────────────────────────── */
  MPList.play = async function (id) {
    let data;
    try {
      data = await B.api('/api/playlists/' + encodeURIComponent(id));
    } catch (e) { B.toastErr(e); return; }
    const items = (data.tracks || []).filter(function (t) { return t.playable; }).map(entryItem);
    if (!items.length) { B.toast(T('这张列表里没有能播的歌（可能都不在当前曲库）'), true); return; }
    B.playItem(items[0], items, 0);
    B.toast(T('正在播放「') + data.name + T('」，共 ') + items.length + T(' 首'));
  };

  /* ── 新建 / 导入 / 加歌 ───────────────────────────── */
  MPList.create = async function (name, ids) {
    const body = { name: name || '' };
    if (ids && ids.length) body.ids = ids;
    const res = await B.api('/api/playlists', { method: 'POST', body: body });
    MPList.render();
    return res.playlist;
  };

  MPList.newList = async function () {
    const name = window.prompt(T('新列表的名字'), T('我的列表'));
    if (name == null) return;
    try {
      const p = await MPList.create(String(name).trim());
      B.toast(T('已新建「') + p.name + T('」'));
      B.go('playlist', { id: p.id });
    } catch (e) { B.toastErr(e); }
  };

  MPList.importMusic = async function () {
    if (busy) return;
    busy = true;
    B.toast(T('正在读取「音乐」App…'));
    try {
      const res = await B.api('/api/playlists/import', { method: 'POST', body: { kind: 'music' } });
      const cnt = (res.names || []).length;
      B.toast((cnt === 1 ? T('导入完成：1 张列表') : T('导入完成：') + cnt + T(' 张列表')) +
        (res.skipped ? T('（跳过 ') + res.skipped + T(' 条）') : ''));
      await MPList.render();
    } catch (e) {
      B.toast((e && e.message) || T('导入失败'), true);
      // 失败时把「导出 XML 再导入」的退路直接摆出来，省得用户去猜
      if (e && e.hint) B.toast(e.hint, true);
    }
    busy = false;
  };

  MPList.importText = async function (kind, text, name) {
    try {
      const res = await B.api('/api/playlists/import', { method: 'POST', body: { kind: kind, content: text, name: name || '' } });
      const n = (res.names || []).length;
      B.toast(n === 1 ? T('导入完成：1 张列表') : T('导入完成：') + n + T(' 张列表'));
      await MPList.render();
    } catch (e) { B.toastErr(e); }
  };

  // addTo：把一堆曲库 id 加进列表。dataTransfer 里也可能带文件（拖 XML 进来）
  async function addTo(id, ids, dt) {
    const file = dt && dt.files && dt.files[0];
    if (file) {
      const text = await file.text();
      const kind = /\.xml$/i.test(file.name) ? 'xml' : 'm3u';
      return MPList.importText(kind, text, file.name);
    }
    if (!ids.length) return;
    try {
      const res = await B.api('/api/playlists/' + encodeURIComponent(id) + '/tracks', { method: 'POST', body: { ids: ids } });
      B.toast(res.added > 0
        ? T('已加入 ') + res.added + T(' 首')
        : T('这些歌已经在这张列表里了'));
      MPList.render();
      if (current && current.id === id) MPList.renderDetail(id);
    } catch (e) { B.toastErr(e); }
  }
  MPList.addTo = addTo;

  /* ── 拖拽船坞：拖歌时从底部浮出，列出全部列表 ───────── */
  MPList.showDock = function () {
    const dock = q('#drop-dock');
    if (!dock || !B.dragIds().length) return;
    const ids = B.dragIds();
    dock.innerHTML = '<span class="dock-title">' + esc(T('拖到列表：')) + '</span>' +
      lists.map(function (p) {
        return '<button class="chip dock-chip" type="button" data-id="' + esc(p.id) + '">' + esc(p.name) +
          ' <b>' + (p.count || 0) + '</b></button>';
      }).join('') +
      '<button class="chip dock-chip dock-new" type="button" data-id="">＋ ' + esc(T('新建列表')) + '</button>';
    dock.hidden = false;
    qa('#drop-dock .dock-chip').forEach(function (b) {
      b.addEventListener('click', async function () {
        const pid = b.dataset.id;
        if (!pid) {
          const name = window.prompt(T('新列表的名字'), T('我的列表'));
          if (name == null) return;
          try {
            const p = await MPList.create(String(name).trim(), ids);
            B.toast(T('已新建「') + p.name + T('」，加入 ') + ids.length + T(' 首'));
          } catch (e) { B.toastErr(e); }
        } else {
          await addTo(pid, ids);
        }
        MPList.hideDock();
      });
      b.addEventListener('dragover', function (ev) { ev.preventDefault(); b.classList.add('is-drop'); });
      b.addEventListener('dragleave', function () { b.classList.remove('is-drop'); });
      b.addEventListener('drop', function (ev) {
        ev.preventDefault();
        b.classList.remove('is-drop');
        const pid = b.dataset.id;
        if (pid) addTo(pid, ids, ev.dataTransfer);
        MPList.hideDock();
      });
    });
  };

  MPList.hideDock = function () {
    const dock = q('#drop-dock');
    if (dock) dock.hidden = true;
  };

  /* ── 「添加到播放列表」选择器（右键入口）───────────────── */
  MPList.pick = function (ids) {
    if (!ids || !ids.length) return;
    if (!lists.length) {
      // 一张列表都没有时，直接新建一张并把歌放进去，少一次点击
      const name = window.prompt(T('先新建一张列表，这些歌会直接放进去。名字：'), T('我的列表'));
      if (name == null) return;
      MPList.create(String(name).trim(), ids).then(function (p) {
        B.toast(T('已新建「') + p.name + T('」，加入 ') + ids.length + T(' 首'));
      }).catch(function (e) { B.toastErr(e); });
      return;
    }
    const html = lists.map(function (p) {
      return '<button class="cand pl-pick-row" style="width:100%;cursor:pointer" data-id="' + esc(p.id) + '">' +
        '<div class="t">' + esc(p.name) + '</div><div class="m">' + (p.count || 0) + T(' 首') + '</div></button>';
    }).join('') +
      '<button class="cand pl-pick-row pl-pick-new" style="width:100%;cursor:pointer" data-id=""><div class="t">＋ ' +
      esc(T('新建列表…')) + '</div></button>';
    B.openModal(T('添加到播放列表（') + ids.length + T(' 首）'), html);
    qa('#modal-body .pl-pick-row').forEach(function (b) {
      b.addEventListener('click', async function () {
        const pid = b.dataset.id;
        B.closeModal();
        if (!pid) {
          const name = window.prompt(T('新列表的名字'), T('我的列表'));
          if (name == null) return;
          try {
            const p = await MPList.create(String(name).trim(), ids);
            B.toast(T('已新建「') + p.name + T('」，加入 ') + ids.length + T(' 首'));
          } catch (e) { B.toastErr(e); }
          return;
        }
        await addTo(pid, ids);
      });
    });
  };

  /* ── 从曲库选歌添加（列表详情里的「添加曲目」）────────── */
  MPList.openAdd = function () {
    if (!current) return;
    const items = (B.state().lib.items || []);
    const html = '<div class="queue-bar"><input id="pl-add-q" type="search" class="queue-q" placeholder="' +
      esc(T('在曲库里搜索')) + '"></div><div class="queue-list" id="pl-add-list"></div>' +
      '<div class="row end"><button class="btn" id="pl-add-ok" type="button">' + esc(T('加入这张列表')) + '</button></div>';
    B.openModal(T('添加曲目'), html);
    const chosen = new Set();
    const paint = function () {
      const kw = (q('#pl-add-q') || {}).value || '';
      const rows = B.fuzzyFilter(kw, items, function (e) { return [e.title, e.artist, e.album, e.name]; }).slice(0, 300);
      const box = q('#pl-add-list');
      if (!box) return;
      box.innerHTML = rows.map(function (e) {
        return '<button class="cand queue-row' + (chosen.has(e.id) ? ' is-on' : '') + '" type="button" data-id="' + esc(e.id) + '">' +
          '<span class="t">' + esc(e.title || e.name) + '</span><span class="m">' + esc(e.artist || '') + '</span></button>';
      }).join('');
      qa('#pl-add-list .queue-row').forEach(function (b) {
        b.addEventListener('click', function () {
          if (chosen.has(b.dataset.id)) chosen.delete(b.dataset.id); else chosen.add(b.dataset.id);
          b.classList.toggle('is-on');
        });
      });
    };
    paint();
    if (q('#pl-add-q')) q('#pl-add-q').addEventListener('input', paint);
    if (q('#pl-add-ok')) {
      q('#pl-add-ok').addEventListener('click', async function () {
        if (!chosen.size) { B.toast(T('先选几首'), true); return; }
        B.closeModal();
        await addTo(current.id, Array.from(chosen));
      });
    }
  };

  MPList.renameCurrent = function () { if (current) rename(current); };
  MPList.removeCurrent = function () { if (current) remove(current); };
  MPList.currentId = function () { return current && current.id; };
})(window);
