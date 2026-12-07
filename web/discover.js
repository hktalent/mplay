/* mplay · 发现页（v3.5.0）
 *
 * 榜单：热歌榜 / 下载榜 / 听歌榜。
 * 每个榜每页 20 条；tab 与分页固定在列表上下，只有歌曲列表自身滚动。
 * 不出现音源、更新频率、缓存之类与听歌无关的信息。
 */
(function (global) {
  'use strict';
  const D = (global.MPDiscover = global.MPDiscover || {});
  let B = null;
  let active = 'hot';
  let page = 1;
  const PAGE_SIZE = 20;
  const TAB_DEFS = [
    { id: 'hot', name: '热歌榜' },
    { id: 'downloads', name: '下载榜' },
    { id: 'plays', name: '听歌榜' }
  ];
  const lists = { hot: [], new: [], rise: [], downloads: [], plays: [] };
  const loaded = { charts: false, stats: false };
  let loading = false;

  const T = function (s) { return B ? B.T(s) : s; };
  const esc = function (s) { return B ? B.esc(s) : String(s == null ? '' : s); };
  const $ = function (id) { return document.getElementById(id); };
  const fmtTime = function (v) {
    if (B && B.fmtTime) return B.fmtTime(v);
    const n = Math.max(0, Math.round(Number(v) || 0));
    return Math.floor(n / 60) + ':' + String(n % 60).padStart(2, '0');
  };
  const tabName = function (id) {
    const c = (D.charts || []).find(function (x) { return x.id === id; });
    if (c && c.name) return T(c.name);
    const d = TAB_DEFS.find(function (x) { return x.id === id; });
    return T(d ? d.name : id);
  };

  D.boot = function (bridge) { B = bridge; };

  async function loadCharts() {
    if (loading) return;
    loading = true;
    try {
      const data = await B.api('/api/charts?limit=60');
      const charts = (data && data.charts) || [];
      D.charts = charts;
      lists.hot = []; lists.new = []; lists.rise = [];
      charts.forEach(function (c) {
        if (lists[c.id]) lists[c.id] = c.items || [];
      });
      loaded.charts = true;
      renderTabs();
      renderList();
    } catch (e) {
      loaded.charts = true;
      if (!lists.hot.length && !lists.new.length && !lists.rise.length) {
        const box = $('chart-list');
        if (box) box.innerHTML = '<div class="disc-empty">' + esc(T('榜单暂时加载不出来')) + '</div>';
      }
    } finally {
      loading = false;
    }
  }

  function renderTabs() {
    const box = $('chart-tabs');
    if (!box) return;
    box.innerHTML = '';
    TAB_DEFS.forEach(function (t) {
      const b = document.createElement('button');
      b.type = 'button';
      b.className = 'chart-tab' + (t.id === active ? ' is-on' : '');
      b.textContent = tabName(t.id);
      b.setAttribute('role', 'tab');
      b.setAttribute('aria-selected', t.id === active ? 'true' : 'false');
      b.addEventListener('click', function () {
        if (active === t.id) return;
        active = t.id;
        page = 1;
        renderTabs();
        renderList();
      });
      box.appendChild(b);
    });
  }

  function songOf(t) {
    return {
      key: t.key || t.stream,
      stream: t.stream,
      title: t.title,
      artist: t.artist,
      album: t.album,
      duration: t.duration,
      cover: t.cover,
      source: t.source
    };
  }

  function chartRow(t, rankNo) {
    const song = songOf(t);
    const key = song.key || song.stream;
    const ref = {
      id: key, key: key, title: song.title || '', artist: song.artist || '',
      album: song.album || '', duration: song.duration || 0, cover: song.cover || '',
      source: song.source || 'kuwo', stream: song.stream || '', mode: 'remote'
    };
    const actions = [];
    if (window.MPFav) {
      const favOn = window.MPFav.isFav(key);
      actions.push({
        className: 'ico fav-ico' + (favOn ? ' is-on' : ''),
        label: T(favOn ? '取消收藏' : '收藏这首歌'),
        icon: window.MPFav.icons.heart,
        dataset: { favId: key },
        onClick: function () { window.MPFav.toggle(ref); }
      });
      actions.push({
        label: T('下载文件'),
        icon: window.MPFav.icons.download,
        onClick: function () { downloadSongs([song]); }
      });
      actions.push({
        label: T('查看所在列表'),
        icon: window.MPFav.icons.list,
        onClick: function () { window.MPFav.openLists(ref); }
      });
    }

    return window.MPTrackRow.create({
      id: key,
      title: song.title || '',
      sub: [song.artist],
      durationText: song.duration >= 30 ? fmtTime(song.duration) : '',
      cover: song.cover || '',
      seed: key,
      index: rankNo,
      indexTop: rankNo <= 3,
      actions: actions,
      playLabel: T('播放'),
      onPlay: function () { B.playRemote(song, true); },
      onPlayDblClick: function () { B.playRemote(song, false); },
      onClick: function (ev) {
        if (ev.detail > 1) return;
        B.playRemote(song, true);
      },
      onDblClick: function (ev) {
        if (ev.target.closest('.track-side')) return;
        B.playRemote(song, false);
      }
    });
  }

  function statRow(it, rankNo) {
    return window.MPTrackRow.create({
      id: it.key || it.title,
      title: it.title || it.key || '',
      sub: [it.artist],
      seed: it.key || it.title,
      index: rankNo,
      indexTop: rankNo <= 3,
      classes: 'is-stat',
      sideText: Number(it.count || 0).toLocaleString(),
      onClick: function () {
        const q = [it.title, it.artist].filter(Boolean).join(' ');
        if (q) B.go('search', { q: q });
      }
    });
  }

  function pageItems() {
    let list = lists[active] || [];
    // 榜单只展示能直接播的：没有地址、十几秒片段的条目不进入前端。
    if (active === 'hot') {
      list = list.filter(function (it) {
        return it && it.stream && (!it.duration || it.duration >= 45);
      });
    }
    const totalPages = Math.max(1, Math.ceil(list.length / PAGE_SIZE));
    if (page > totalPages) page = totalPages;
    const start = (page - 1) * PAGE_SIZE;
    return { list: list.slice(start, start + PAGE_SIZE), total: list.length, totalPages: totalPages, start: start };
  }

  function renderList() {
    const box = $('chart-list');
    if (!box) return;
    const info = pageItems();
    box.innerHTML = '';
    if (!info.list.length) {
      const empty = !loaded.charts && !loaded.stats ? '正在加载榜单…'
        : (active === 'downloads' ? '还没有下载记录' : active === 'plays' ? '还没有播放记录' : '这个榜暂时没有数据');
      box.innerHTML = '<div class="disc-empty">' + esc(T(empty)) + '</div>';
    } else {
      info.list.forEach(function (it, i) {
        const kind = (active === 'downloads' || active === 'plays') ? 'stat' : 'chart';
        box.appendChild(kind === 'stat' ? statRow(it, info.start + i + 1) : chartRow(it, info.start + i + 1));
      });
    }
    box.scrollTop = 0;
    renderPager(info);
  }

  function pageNumbers(current, total) {
    if (total <= 7) {
      const out = [];
      for (let i = 1; i <= total; i++) out.push(i);
      return out;
    }
    const out = [1];
    const from = Math.max(2, current - 1);
    const to = Math.min(total - 1, current + 1);
    if (from > 2) out.push('…');
    for (let i = from; i <= to; i++) out.push(i);
    if (to < total - 1) out.push('…');
    out.push(total);
    return out;
  }

  function renderPager(info) {
    const box = $('chart-pager');
    if (!box) return;
    const total = info.totalPages;
    box.innerHTML = '';
    const btn = function (label, disabled, go, on) {
      const b = document.createElement('button');
      b.type = 'button';
      b.className = 'pg' + (on ? ' is-on' : '');
      b.textContent = T(label);
      b.disabled = !!disabled;
      if (!disabled && go) b.addEventListener('click', function () { gotoPage(go); });
      box.appendChild(b);
    };
    btn('首页', page <= 1, 1);
    btn('上页', page <= 1, page - 1);
    pageNumbers(page, total).forEach(function (n) {
      if (n === '…') {
        const gap = document.createElement('span');
        gap.className = 'pg-gap';
        gap.textContent = '…';
        box.appendChild(gap);
      } else {
        btn(String(n), false, n, n === page);
      }
    });
    btn('下页', page >= total, page + 1);
    btn('尾页', page >= total, total);
    const hint = document.createElement('span');
    hint.className = 'pg-info';
    hint.textContent = T('第 ') + page + ' / ' + total + T(' 页 · ') + info.total + T(' 首');
    box.appendChild(hint);
  }

  function gotoPage(n) {
    const info = pageItems();
    n = Math.max(1, Math.min(info.totalPages, n));
    if (n === page) return;
    page = n;
    renderList();
  }

  async function downloadSongs(songs) {
    // 榜单/趋势都是单首入口：和其它页面共用「并行取源 + 浏览器另存为」。
    if (songs.length === 1 && window.MPFav && window.MPFav.download) {
      const s = songs[0];
      window.MPFav.download({
        id: s.key, title: s.title, artist: s.artist, album: s.album,
        cover: s.cover, duration: s.duration, source: s.source, stream: s.stream,
        mode: s.mode, kind: s.kind
      });
      return;
    }
    const items = [];
    songs.forEach(function (s) {
      const req = window.MPFav && window.MPFav.downloadReqOf
        ? window.MPFav.downloadReqOf({
          id: s.key, title: s.title, artist: s.artist, album: s.album,
          cover: s.cover, duration: s.duration, source: s.source, stream: s.stream
        })
        : null;
      if (req) items.push(req);
    });
    if (!items.length) { B.toast(T('这首暂时没有可下载的地址')); return; }
    try {
      const data = await B.api('/api/download/batch', { method: 'POST', body: { items: items } });
      B.toast(T('已开始下载：') + (data.total || items.length) + T(' 首'));
      setTimeout(loadStats, 6000);
    } catch (e) { B.toastErr(e); }
  }

  let trendItems = [];
  let trendBound = false;
  const TREND_CHIPS = 10;

  function trendChip(it, className) {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = 'trend-chip' + (className ? ' ' + className : '');
    b.textContent = it.query;
    b.title = it.query;
    b.addEventListener('click', function () {
      setTrendOpen(false);
      B.go('search', { q: it.query });
    });
    return b;
  }

  function renderTrendPop() {
    const grid = $('trend-pop-grid');
    if (!grid) return;
    grid.innerHTML = '';
    trendItems.forEach(function (it) { grid.appendChild(trendChip(it)); });
  }

  function setTrendOpen(open) {
    const btn = $('trend-toggle');
    const pop = $('trend-pop');
    if (!btn || !pop) return;
    pop.hidden = !open;
    btn.setAttribute('aria-expanded', open ? 'true' : 'false');
    btn.title = T(open ? '收起' : '展开全部');
    btn.setAttribute('aria-label', btn.title);
    if (open) renderTrendPop();
  }

  function bindTrend() {
    if (trendBound) return;
    const btn = $('trend-toggle');
    const pop = $('trend-pop');
    const close = $('trend-pop-close');
    if (!btn || !pop) return;
    trendBound = true;
    btn.addEventListener('click', function (ev) {
      ev.stopPropagation();
      setTrendOpen(pop.hidden);
    });
    if (close) close.addEventListener('click', function () { setTrendOpen(false); });
    document.addEventListener('click', function (ev) {
      if (pop.hidden) return;
      if (pop.contains(ev.target) || btn.contains(ev.target)) return;
      setTrendOpen(false);
    });
    document.addEventListener('keydown', function (ev) {
      if (ev.key === 'Escape' && !pop.hidden) setTrendOpen(false);
    });
  }

  async function loadTrends() {
    try {
      const data = await B.api('/api/trends?limit=30');
      const box = $('trend-chips');
      const strip = box && box.closest('.trend-strip');
      if (!box) return;
      box.innerHTML = '';
      trendItems = (data.items || []).filter(function (it) { return it && it.query; });
      if (strip) strip.hidden = !trendItems.length;
      trendItems.slice(0, TREND_CHIPS).forEach(function (it) { box.appendChild(trendChip(it)); });
      if (!trendItems.length) setTrendOpen(false);
      bindTrend();
    } catch (e) { /* 静默 */ }
  }

  async function loadStats() {
    try {
      const both = await Promise.all([
        B.api('/api/stats/top?limit=500').catch(function () { return { items: [] }; }),
        B.api('/api/stats/downloads?limit=500').catch(function () { return { items: [] }; })
      ]);
      lists.plays = (both[0] && both[0].items) || [];
      lists.downloads = (both[1] && both[1].items) || [];
      loaded.stats = true;
      if (active === 'downloads' || active === 'plays') renderList();
    } catch (e) { /* 静默 */ }
  }


  /* ── 猜你喜欢（v4.4.0）─────────────────────────────────────────
   * 后端按收藏（≥5 首）在后台让 AI 总结口味 → 去音源搜同类歌 → 落快照。
   * 这里只读快照：没算好就显示「正在按你的收藏找歌…」，绝不让人干等。
   * 多选 + 后台下载只在本机直连（127.0.0.1）时开放，由后端再校验一次。
   */
  let recData = null;
  let recLoading = false;
  let recSel = new Map();
  let recBusy = false;
  let recPoll = 0;

  function recKey(it) { return it.key || it.stream || ((it.title || '') + '|' + (it.artist || '')); }

  function recDownloadable(it) {
    if (!it) return false;
    if (/^\/api\/(kuwo|kugou|netease|gequbao)\/stream\//.test(String(it.stream || ''))) return true;
    if (it.source === 'kuwo' || /^(kuwo|kugou|netease|gequbao):/.test(String(it.key || ''))) return true;
    return /^https?:\/\//i.test(String(it.stream || ''));
  }

  function recSyncBar() {
    const on = !!(recData && recData.local);
    const pickAll = $('rec-pick-all');
    const clear = $('rec-clear');
    const go = $('rec-dl');
    [pickAll, clear, go].forEach(function (b) { if (b) b.hidden = !on; });
    if (clear) clear.disabled = recBusy || !recSel.size;
    if (pickAll) pickAll.disabled = recBusy;
    if (go) {
      go.disabled = recBusy || !recSel.size;
      go.textContent = recBusy
        ? T('下载中…')
        : T('后台下载') + (recSel.size ? ' (' + recSel.size + ')' : '');
    }
  }

  function recPaintPicked() {
    const box = $('rec-list');
    if (!box) return;
    box.querySelectorAll('.track-row[data-rec-key]').forEach(function (row) {
      const k = row.dataset.recKey;
      const picked = recSel.has(k);
      row.classList.toggle('is-picked', picked);
      const cb = row.querySelector('.pick input');
      if (cb) cb.checked = picked;
    });
  }

  function recRow(it, index) {
    const key = recKey(it);
    const song = songOf(it);
    const ref = {
      id: key, key: key, title: song.title || '', artist: song.artist || '',
      album: song.album || '', duration: song.duration || 0, cover: song.cover || '',
      source: song.source || 'kuwo', stream: song.stream || '', mode: 'remote'
    };
    const actions = [];
    if (window.MPFav) {
      const favOn = window.MPFav.isFav(key);
      actions.push({
        className: 'ico fav-ico' + (favOn ? ' is-on' : ''),
        label: T(favOn ? '取消收藏' : '收藏这首歌'),
        icon: window.MPFav.icons.heart,
        dataset: { favId: key },
        onClick: function () { window.MPFav.toggle(ref); }
      });
      actions.push({
        label: T('下载文件'),
        icon: window.MPFav.icons.download,
        onClick: function () { downloadSongs([song]); }
      });
    }
    const local = !!(recData && recData.local) && recDownloadable(it);
    const row = window.MPTrackRow.create({
      id: key,
      title: song.title || '',
      sub: [song.artist, it.note ? T('因为「') + it.note + T('」') : ''],
      durationText: song.duration >= 30 ? fmtTime(song.duration) : '',
      cover: song.cover || '',
      seed: key,
      index: index,
      indexTop: index <= 3,
      actions: actions,
      picked: recSel.has(key),
      playLabel: T('播放'),
      onPlay: function () { B.playRemote(song, true); },
      onPlayDblClick: function () { B.playRemote(song, false); },
      onClick: function (ev) {
        if (ev.detail > 1) return;
        B.playRemote(song, true);
      },
      onDblClick: function (ev) {
        if (ev.target.closest('.track-side')) return;
        B.playRemote(song, false);
      },
      pick: local ? {
        checked: recSel.has(key),
        label: T('勾选后后台下载'),
        onChange: function (checked, ev) {
          if (checked) recSel.set(key, it);
          else recSel.delete(key);
          const el = ev.target.closest('.track-row');
          if (el) el.classList.toggle('is-picked', checked);
          recSyncBar();
        }
      } : null
    });
    row.dataset.recKey = key;
    return row;
  }

  function renderRec() {
    const panel = $('rec-panel');
    if (!panel) return;
    const d = recData;
    if (!d || !d.enough) {
      // 收藏不足 5 首：整块不出现，不打扰。
      panel.hidden = true;
      return;
    }
    const items = (d.items || []).slice();
    if (!items.length && !d.ready) {
      // 还没算出来：等后台，不显示空壳
      panel.hidden = true;
      return;
    }
    panel.hidden = false;
    const sub = $('rec-sub');
    if (sub) {
      const n = d.seeds || d.have || 0;
      sub.textContent = d.building
        ? T('正在按你的收藏重新找歌…')
        : T('按你的收藏口味推荐') + ' · ' + n + T(' 首') + (d.source === 'ai' ? ' · AI' : T('（按歌手）'));
    }
    const tastes = $('rec-tastes');
    if (tastes) {
      tastes.innerHTML = '';
      (d.tastes || []).slice(0, 6).forEach(function (t) {
        const chip = document.createElement('span');
        chip.className = 'rec-taste';
        chip.textContent = t;
        tastes.appendChild(chip);
      });
    }
    const box = $('rec-list');
    if (box) {
      box.innerHTML = '';
      if (!items.length) {
        box.innerHTML = '<div class="disc-empty">' + esc(T(d.error || '还没找到合适的同类歌')) + '</div>';
      } else {
        items.forEach(function (it, i) { box.appendChild(recRow(it, i + 1)); });
      }
    }
    const note = $('rec-note');
    if (note) {
      note.textContent = items.length
        ? T('推荐只根据你自己的收藏计算，收藏不会共享给任何人。')
        : '';
    }
    recSyncBar();
  }

  async function loadRec(force) {
    if (!B && global.MPApp) B = global.MPApp;
    if (!B) { setTimeout(function () { loadRec(force); }, 400); return; }
    if (recLoading) return;
    recLoading = true;
    try {
      const d = await B.api('/api/recommend' + (force ? '?refresh=1' : ''));
      recData = d || null;
      if (d && !d.enough) {
        const panel = $('rec-panel');
        if (panel) panel.hidden = true;
        return;
      }
      // 后台还在算：15 秒后再来看一眼
      if (d && d.building) setTimeout(function () { loadRec(false); }, 15000);
      const keys = new Set(((d && d.items) || []).map(recKey));
      recSel.forEach(function (v, k) { if (!keys.has(k)) recSel.delete(k); });
      renderRec();
    } catch (e) {
      /* 静默：推荐算不出来不影响听歌 */
    } finally {
      recLoading = false;
    }
  }

  async function recDownload() {
    if (recBusy || !recSel.size) return;
    const items = [];
    recSel.forEach(function (it) {
      const req = window.MPFav && window.MPFav.downloadReqOf
        ? window.MPFav.downloadReqOf({
          id: recKey(it), key: recKey(it), title: it.title, artist: it.artist,
          album: it.album, cover: it.cover, duration: it.duration,
          source: it.source, stream: it.stream
        })
        : null;
      if (req) items.push(req);
    });
    if (!items.length) { B.toast(T('选中的歌暂时没有可下载的地址')); return; }
    recBusy = true;
    recSyncBar();
    try {
      const res = await B.api('/api/recommend/download', { method: 'POST', body: { items: items } });
      B.toast(T('已提交 ') + (res.total || items.length) + T(' 首，后台下载中'));
      recPoll = 0;
      recWatch(res.jobId, res.total || items.length);
    } catch (e) {
      recBusy = false;
      recSyncBar();
      B.toastErr(e);
    }
  }

  function recWatch(jobId, total) {
    const tick = async function () {
      try {
        const job = await B.api('/api/download/batch/' + encodeURIComponent(jobId));
        const note = $('rec-note');
        if (note) note.textContent = T('后台下载 ') + (job.done || 0) + '/' + (job.total || total) + (job.failed ? T(' · 失败 ') + job.failed : '');
        if (job.running) { recPoll = setTimeout(tick, 1200); return; }
        recBusy = false;
        const ok = Math.max(0, (job.total || total) - (job.failed || 0));
        B.toast(T('下载完成：') + ok + T(' 首') + (job.failed ? T('，失败 ') + job.failed + T(' 首') : ''));
        recSel.clear();
        recPaintPicked();
        recSyncBar();
        if (B.loadLibrary) B.loadLibrary().catch(function () {});
      } catch (e) {
        recBusy = false;
        recSyncBar();
      }
    };
    recPoll = setTimeout(tick, 800);
  }

  function bindRec() {
    const more = $('rec-more');
    if (more && !more.dataset.bound) {
      more.dataset.bound = '1';
      more.addEventListener('click', function () {
        more.disabled = true;
        const note = $('rec-note');
        if (note) note.textContent = T('正在按你的收藏重新找歌…');
        loadRec(true).finally(function () { more.disabled = false; });
      });
    }
    const all = $('rec-pick-all');
    if (all && !all.dataset.bound) {
      all.dataset.bound = '1';
      all.addEventListener('click', function () {
        const items = ((recData && recData.items) || []).filter(recDownloadable);
        const on = !items.length || !items.every(function (it) { return recSel.has(recKey(it)); });
        if (!on) recSel.clear();
        else items.forEach(function (it) { recSel.set(recKey(it), it); });
        recPaintPicked();
        recSyncBar();
      });
    }
    const clr = $('rec-clear');
    if (clr && !clr.dataset.bound) {
      clr.dataset.bound = '1';
      clr.addEventListener('click', function () {
        recSel.clear();
        recPaintPicked();
        recSyncBar();
      });
    }
    const go = $('rec-dl');
    if (go && !go.dataset.bound) {
      go.dataset.bound = '1';
      go.addEventListener('click', recDownload);
    }
  }

  D.recommend = function () { loadRec(false); };

  D.render = function () {
    // app.js 的 init 是异步的，MPApp 可能晚于本文件出现；拿不到就等下一轮。
    if (!B && global.MPApp) B = global.MPApp;
    if (!B) { setTimeout(function () { D.render(); }, 400); return; }
    bindRec();
    loadRec(false);
    loadTrends();
    loadStats();
    loadCharts();
    renderTabs();
  };

  // 由 app.js 的统一「自动刷新」定时器调用，页面自己不再另起一套计时。
  D.refresh = function () {
    loadRec(false);
    loadCharts();
    loadTrends();
    loadStats();
  };

  function init() {
    if (global.MPApp) D.boot(global.MPApp);
    const view = document.getElementById('view-discover');
    if (global.MPApp && view && !view.hidden) D.render();
    // app.js 的 init 可能早于本文件的 IIFE 执行（同一份 bundle 里的先后顺序），
    // 那一轮 show('discover') 会因为我们还不存在而跳过。这里自己补一发：
    // 等桥接就绪、页面确实停在发现页，再渲染一次。
    let tries = 24;
    (function kick() {
      if (global.MPApp) D.boot(global.MPApp);
      const v = document.getElementById('view-discover');
      if (global.MPApp && v && !v.hidden) { D.render(); return; }
      if (!v) return;
      if (--tries > 0) setTimeout(kick, 250);
    })();
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})(window);
