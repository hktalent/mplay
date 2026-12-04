/* mplay · 收藏 / 下载 / 「这首歌在哪些列表里」（v2.0.0）
 *
 * 独立成文件，理由和 playlists.js 一样：app.js 已经三千多行，这几块交互
 * 自成一体（都是围绕「一首歌的引用」做事），拆出来改起来不容易踩到播放逻辑。
 *
 * 对外只露 window.MPFav：app.js 在 boot 时注入 bridge（api / withToken / toast /
 * 弹层 / 播放），自己不直接拼请求头或读写 DOM 状态。
 */
(function (global) {
  'use strict';
  const MPFav = (global.MPFav = global.MPFav || {});
  let B = null;
  let items = [];           // 服务端的收藏列表（已补齐 stream/cover）
  let ids = new Set();      // 快速判断「是否已收藏」
  let busy = false;

  const T = function (s) { return B ? B.T(s) : s; };
  const esc = function (s) { return B ? B.esc(s) : String(s == null ? '' : s); };
  const q = function (sel, root) { return (root || document).querySelector(sel); };
  const qa = function (sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); };

  MPFav.boot = function (bridge) { B = bridge; };

  /* ── 状态 ─────────────────────────────────────────── */
  MPFav.load = async function () {
    try {
      const data = await B.api('/api/favorites');
      items = data.items || [];
      ids = new Set(items.map(function (it) { return it.id; }));
      return items;
    } catch (e) {
      if (e && e.auth) return items;
      throw e;
    }
  };

  MPFav.items = function () { return items; };
  MPFav.isFav = function (id) { return !!id && ids.has(id); };
  MPFav.count = function () { return ids.size; };

  // paint 把 ❤️ 的选中态刷到所有引用处（曲库行、搜索结果、播放页）。
  MPFav.paint = function () {
    qa('[data-fav-id]').forEach(function (btn) {
      const on = ids.has(btn.dataset.favId);
      btn.classList.toggle('is-on', on);
      btn.setAttribute('aria-label', T(on ? '取消收藏' : '收藏这首歌'));
      btn.setAttribute('title', T(on ? '取消收藏' : '收藏这首歌'));
    });
    const pb = q('#btn-fav');
    if (pb) {
      const cur = B.currentTrack();
      const on = cur ? ids.has(cur.id) : false;
      pb.classList.toggle('is-on', on);
      pb.disabled = !cur;
    }
  };

  /* ── ❤️ 开关 ──────────────────────────────────────── */
  MPFav.toggle = async function (ref) {
    if (!ref || !ref.id) return;
    const on = ids.has(ref.id);
    try {
      if (on) {
        await B.api('/api/favorites/' + encodeURIComponent(ref.id), { method: 'DELETE' });
        ids.delete(ref.id);
        items = items.filter(function (it) { return it.id !== ref.id; });
        B.toast(T('已取消收藏'));
      } else {
        await B.api('/api/favorites', { method: 'POST', body: favBody(ref) });
        ids.add(ref.id);
        B.toast(T('已收藏'));
        // 列表页要立刻能看到这一条，不等下次刷新
        MPFav.load().catch(function () {});
      }
    } catch (e) { B.toastErr(e); return; }
    MPFav.paint();
    if (B.updateNavCounts) B.updateNavCounts();
    if (B.state().view === 'favorites') MPFav.render();
  };

  function favBody(ref) {
    return {
      id: ref.id, title: ref.title || '', artist: ref.artist || '', album: ref.album || '',
      duration: ref.duration || 0, cover: ref.cover || '', source: ref.source || '',
      stream: ref.stream || '', page: ref.page || ''
    };
  }

  /* ── 收藏页 ───────────────────────────────────────── */
  MPFav.render = async function () {
    const box = q('#fav-list');
    if (!box) return;
    box.innerHTML = '<p class="tiny">' + esc(T('正在读取收藏…')) + '</p>';
    try {
      await MPFav.load();
    } catch (e) {
      box.innerHTML = '';
      B.toastErr(e);
      return;
    }
    q('#fav-empty').hidden = items.length > 0;
    box.innerHTML = '';
    if (!items.length) return;

    const frag = document.createDocumentFragment();
    items.forEach(function (it) { frag.appendChild(favRow(it)); });
    box.appendChild(frag);
    MPFav.paint();
    if (B.updateNavCounts) B.updateNavCounts();
  };

  function favRow(it) {
    const row = document.createElement('div');
    row.className = 'track-row fav-row';
    row.dataset.id = it.id;

    // 和曲库用同一套图标：有封面用封面，没有用歌名首字。
    const cover = it.cover ? (it.cover.indexOf('http') === 0 ? it.cover : B.withToken(it.cover)) : '';
    const thumb = window.MPThumb
      ? window.MPThumb.make({ title: it.title, cover: cover, seed: it.id })
      : (function () {
        const t = document.createElement('div');
        t.className = 'thumb';
        const ph = document.createElement('div');
        ph.className = 'ph';
        ph.textContent = (it.title || '?').trim().charAt(0).toUpperCase() || '♪';
        t.appendChild(ph);
        return t;
      })();

    const meta = document.createElement('div');
    meta.className = 'track-meta';
    const title = document.createElement('div');
    title.className = 'track-title';
    title.textContent = it.title || it.id;
    const sub = document.createElement('div');
    sub.className = 'track-sub';
    const bits = [it.artist || T('未知歌手'), it.album, sourceLabel(it)];
    if (it.mode === 'library' && it.inLibrary === false) bits.push(T('不在当前曲库'));
    if (it.mode !== 'library' && it.online === false) bits.push(T('来源离线'));
    sub.textContent = bits.filter(Boolean).join(' · ');
    meta.appendChild(title);
    meta.appendChild(sub);

    const side = document.createElement('div');
    side.className = 'track-side';
    const dur = document.createElement('span');
    dur.className = 'track-dur';
    dur.textContent = it.duration ? B.fmtTime(it.duration) : '';
    side.appendChild(dur);

    // 在线、本地曲库、对端共享都显示同一个下载入口；服务端统一并行取源，
    // 本地已有文件就直接复用，不会再存一份。
    if (it.mode === 'library' || playableRemote(it)) {
      side.appendChild(iconBtn('ico', T('下载文件'), ICON_DL, function (ev) {
        ev.stopPropagation();
        MPFav.download(refOf(it));
      }));
    }
    side.appendChild(iconBtn('ico', T('查看所在列表'), ICON_LIST, function (ev) {
      ev.stopPropagation();
      MPFav.openLists(refOf(it));
    }, true));

    const heart = iconBtn('ico fav-ico is-on', T('取消收藏'), ICON_HEART, function (ev) {
      ev.stopPropagation();
      MPFav.toggle(refOf(it));
    });
    heart.dataset.favId = it.id;
    side.appendChild(heart);

    const play = document.createElement('button');
    play.type = 'button';
    play.className = 'play-btn';
    play.setAttribute('aria-label', T('播放'));
    play.innerHTML = '<svg viewBox="0 0 24 24"><path d="M8 5l11 7-11 7z"/></svg>';
    play.addEventListener('click', function (ev) {
      ev.stopPropagation();
      if (ev.detail > 1) return;
      playOne(it, true);
    });
    play.addEventListener('dblclick', function (ev) { ev.stopPropagation(); openOne(it); });
    side.appendChild(play);

    row.appendChild(thumb);
    row.appendChild(meta);
    row.appendChild(side);
    row.addEventListener('click', function (ev) {
      if (ev.detail > 1) return;
      playOne(it, true);
    });
    row.addEventListener('dblclick', function (ev) {
      if (ev.target.closest('.track-side')) return;
      openOne(it);
    });
    return row;
  }

  function sourceLabel(it) {
    if (it.sourceName) return T(it.sourceName);
    if (!it.source) return '';
    if (it.source === 'library') return it.peer ? T('对端 ') + it.peer : T('本地');
    return it.source;
  }

  function playableRemote(it) {
    return it.mode !== 'library' && !!it.stream;
  }

  function playOne(it, keepView) {
    const list = items.filter(function (x) { return x.mode === 'library' || x.stream; });
    const queue = list.map(refOf).map(B.itemFromRef);
    const idx = Math.max(0, list.findIndex(function (x) { return x.id === it.id; }));
    B.playItem(queue[idx], queue, idx, undefined, { keepView: !!keepView });
  }

  function openOne(it) {
    const cur = B.currentTrack && B.currentTrack();
    if (cur && cur.id === it.id) { B.openPlayer(); return; }
    playOne(it, false);
  }

  /* ── 下载到曲库 ───────────────────────────────────── */
  // 把一条结果/收藏/播放中的曲目折成下载请求。
  // 关键点：搜索结果和收藏里存的是本机代理流（/api/kuwo/stream/<rid> 之类），
  // 播放时由服务端现解析签名直链；下载也得把地址原样交给服务端去解析，
  // 不能要求前端手上有一个能直接拉的公网 URL。
  function downloadReqOf(ref) {
    if (!ref) return null;
    const id = String(ref.id || '');
    const stream = String(ref.stream || '');
    const base = {
      title: ref.title || '', artist: ref.artist || '', album: ref.album || '',
      cover: ref.cover || '', duration: ref.duration || 0, source: ref.source || '', ext: ref.ext || '',
      // 服务端换源要多候选时靠这个 key 找原曲；没有它就退化成按歌名+歌手找。
      key: String(ref.key || (id.match(/^[a-z]+:.+$/) ? id : '')),
      id: id
    };
    let m = id.match(/^kuwo:(.+)$/) || stream.match(/^\/api\/kuwo\/stream\/([^/?#]+)/) || id.match(/^\/api\/kuwo\/stream\/([^/?#]+)/);
    if (m) {
      base.kind = 'kuwo';
      base.rid = m[1];
      return base;
    }
    // 本地曲库 / 对端共享条目：服务端先按媒体 ID 找本地文件，找不到再用标题+歌手
    // 去所有音源和对端并行取。这样曲库、收藏、播放页、搜索结果走的是同一套入口。
    const media = stream.match(/^\/media\/([^/?#]+)/);
    if (media) {
      base.kind = 'library';
      base.id = decodeURIComponent(media[1]);
      return base;
    }
    if (ref.mode === 'library' || ref.source === 'library' || ref.source === 'peer') {
      base.kind = 'library';
      return base;
    }
    const proxy = /^\/api\/(kuwo|kugou|netease|gequbao)\/stream\//;
    if (proxy.test(stream) || proxy.test(id)) {
      base.kind = 'url';
      base.url = proxy.test(stream) ? stream : id;
      return base;
    }
    if (/^https?:\/\//i.test(stream)) {
      base.kind = 'url';
      base.url = stream;
      return base;
    }
    return null;
  }

  MPFav.downloadReqOf = downloadReqOf;

  function safeDownloadName(ref) {
    const raw = String((ref && (ref.title || ref.artist)) || 'download');
    const clean = raw.replace(/[\\/:*?"<>|\x00-\x1f]/g, '').trim().slice(0, 120) || 'download';
    let ext = String((ref && ref.ext) || '').toLowerCase();
    if (!/^\.[a-z0-9]{1,6}$/.test(ext)) ext = (ref && ref.kind === 'video') ? '.mp4' : '.mp3';
    return clean + ext;
  }

  function downloadPickerTypes(ref) {
    if (ref && ref.kind === 'video') {
      return [{ description: '视频', accept: { 'video/*': ['.mp4', '.m4v', '.mkv', '.webm', '.mov'] } }];
    }
    return [{ description: '音频', accept: { 'audio/*': ['.mp3', '.m4a', '.flac', '.ogg', '.wav', '.opus'] } }];
  }

  function clickDownloadLink(url, name) {
    const a = document.createElement('a');
    a.href = url;
    a.download = name || 'download';
    a.rel = 'noopener';
    a.style.display = 'none';
    document.body.appendChild(a);
    a.click();
    a.remove();
  }

  MPFav.download = async function (ref) {
    if (!ref) return;
    if (busy) { B.toast(T('上一个下载还没完成，稍等一下')); return; }
    const body = downloadReqOf(ref);
    if (!body) { B.toast(T('这条结果没有可下载的地址（只提供试听或外链）')); return; }

    // 先把「保存到哪」定下来：Chromium 系浏览器会立刻弹出系统保存窗口。
    // 不支持 File System Access API 的浏览器退回隐藏 <a download>，仍由浏览器接管下载。
    let handle = null;
    busy = true;
    if (window.showSaveFilePicker) {
      try {
        handle = await window.showSaveFilePicker({
          suggestedName: safeDownloadName(ref),
          types: downloadPickerTypes(ref)
        });
      } catch (e) {
        if (e && e.name === 'AbortError') {
          busy = false;
          return;
        }
        handle = null;
      }
    }

    B.toast(T('正在并行取源：本地曲库 / 各音源 / P2P…'));
    try {
      const res = await B.api('/api/download/prepare', { method: 'POST', body: body });
      const note = String(res.note || '');
      // 三路都取不到时服务端会排后台任务；这时还没有可保存的文件。
      if (res.queued) {
        if (handle && handle.remove) { try { await handle.remove(); } catch (e) {} }
        B.toast(note || T('已交给服务器后台下载，稍后会自动出现在曲库'));
        busy = false;
        return;
      }
      if (!res.url) throw new Error(T('服务端没有返回可下载的文件'));
      if (handle) {
        B.toast(T('正在写入文件…'));
        const fr = await fetch(res.url, { credentials: 'same-origin' });
        if (!fr.ok) throw new Error(T('读取下载文件失败：HTTP ') + fr.status);
        const writable = await handle.createWritable();
        if (fr.body && fr.body.pipeTo) {
          await fr.body.pipeTo(writable);
        } else {
          const blob = await fr.blob();
          await writable.write(blob);
          await writable.close();
        }
        B.toast(T('已保存：') + (res.name || safeDownloadName(ref)));
      } else {
        clickDownloadLink(res.url, res.name || safeDownloadName(ref));
        B.toast(T('浏览器下载已开始：') + (res.name || safeDownloadName(ref)));
      }
      if (note) B.toast(note);
      B.reloadLibrary();
    } catch (e) {
      if (handle && handle.remove) { try { await handle.remove(); } catch (x) {} }
      B.toastErr(e);
    }
    busy = false;
  };

  function absStream(ref) {
    const s = ref.stream || '';
    if (!s) return '';
    if (s.indexOf('http') === 0) return s;
    // 相对地址是本机代理（/api/kuwo/...）；交给服务端重新解析更可靠，不走这里。
    return '';
  }

  /* ── 「这首歌在哪些列表里」 ────────────────────────── */
  MPFav.openLists = async function (ref) {
    if (!ref || !ref.id) return;
    let data;
    try {
      const res = await Promise.all([
        B.api('/api/playlists'),
        B.api('/api/playlists/by-track/' + encodeURIComponent(ref.id))
      ]);
      data = { lists: (res[0] && res[0].playlists) || [], mine: (res[1] && res[1].playlists) || [] };
    } catch (e) { B.toastErr(e); return; }

    const inCount = data.mine.filter(function (p) { return p.in; }).length;
    const html =
      '<p class="tiny tl-lead">' + esc(ref.title || ref.id) +
      (ref.artist ? ' · ' + esc(ref.artist) : '') + ' — ' +
      esc(inCount ? T('已在 ') + inCount + T(' 张列表里') : T('还不在任何列表里')) + '</p>' +
      '<div class="tl-list">' +
      (data.lists.length
        ? data.lists.map(function (p) {
          const m = data.mine.filter(function (x) { return x.id === p.id; })[0] || {};
          const on = !!m.in;
          return '<button class="tl-row' + (on ? ' is-on' : '') + '" type="button" data-pid="' + esc(p.id) +
            '" data-track="' + esc(m.trackId || '') + '">' +
            '<span class="tl-name">' + esc(p.name) + '</span>' +
            '<span class="tl-count">' + (p.count || 0) + T(' 首') + '</span>' +
            '<span class="tl-flag">' + (on ? '✓ ' + esc(T('移除')) : '＋ ' + esc(T('添加'))) + '</span>' +
            '</button>';
        }).join('')
        : '<p class="tiny">' + esc(T('还没有列表，下面新建一张就会把这首歌放进去。')) + '</p>') +
      '<button class="tl-row tl-new" type="button" data-pid=""><span class="tl-name">＋ ' + esc(T('新建列表…')) +
      '</span><span class="tl-flag">' + esc(T('添加')) + '</span></button>' +
      '</div>';

    B.openModal((ref.title || ref.id) + ' — ' + T('所在列表'), html);
    qa('#modal-body .tl-row').forEach(function (btn) {
      btn.addEventListener('click', async function () {
        const pid = btn.dataset.pid;
        const on = btn.classList.contains('is-on');
        if (!pid) {
          const name = global.prompt(T('新列表的名字'), T('我的列表'));
          if (name == null) return;
          try {
            const p = await B.api('/api/playlists', { method: 'POST', body: { name: name, ids: [ref.id], tracks: [snapshot(ref)] } });
            B.toast(T('已新建「') + p.playlist.name + T('」，并加入这首歌'));
            B.closeModal();
          } catch (e) { B.toastErr(e); }
          return;
        }
        try {
          if (on) {
            const key = btn.dataset.track || ref.id;
            await B.api('/api/playlists/' + encodeURIComponent(pid) + '/tracks/' + encodeURIComponent(key), { method: 'DELETE' });
            B.toast(T('已从列表移除'));
          } else {
            await B.api('/api/playlists/' + encodeURIComponent(pid) + '/tracks', {
              method: 'POST', body: { ids: [ref.id], tracks: [snapshot(ref)] }
            });
            B.toast(T('已加入列表'));
          }
          MPFav.openLists(ref); // 重新拉一遍，状态以服务端为准
        } catch (e) { B.toastErr(e); }
      });
    });
  };

  function snapshot(ref) {
    return {
      id: ref.id, title: ref.title || '', artist: ref.artist || '', album: ref.album || '',
      duration: ref.duration || 0
    };
  }

  function refOf(it) {
    return {
      id: it.id, title: it.title, artist: it.artist, album: it.album, duration: it.duration,
      cover: it.cover, stream: it.stream, page: it.page, source: it.source,
      mode: it.mode, kind: it.kind, ext: it.ext || ''
    };
  }

  /* ── 小图标 ───────────────────────────────────────── */
  const ICON_HEART = '<svg viewBox="0 0 24 24"><path d="M12 20s-7-4.4-7-9.4A4 4 0 0 1 12 6a4 4 0 0 1 7 4.6c0 5-7 9.4-7 9.4z"/></svg>';
  const ICON_DL = '<svg viewBox="0 0 24 24"><path d="M12 4v10M8 11l4 4 4-4"/><path d="M5 18h14"/></svg>';
  const ICON_LIST = '<svg viewBox="0 0 24 24"><path d="M5 7h14M5 12h14M5 17h9"/></svg>';

  function iconBtn(cls, label, icon, onClick, stop) {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = cls;
    b.setAttribute('aria-label', label);
    b.setAttribute('title', label);
    b.innerHTML = icon;
    b.addEventListener('click', onClick);
    if (stop !== false) b.dataset.stop = '1';
    return b;
  }

  MPFav.icons = { heart: ICON_HEART, download: ICON_DL, list: ICON_LIST };
  MPFav.iconBtn = iconBtn;
})(window);
