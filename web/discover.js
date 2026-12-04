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
    const el = document.createElement('div');
    el.className = 'chart-row';
    const rank = document.createElement('div');
    rank.className = 'rank' + (rankNo <= 3 ? ' is-top' : '');
    rank.textContent = String(rankNo);
    const art = document.createElement('div');
    art.className = 'chart-art';
    // 首字永远垫在底下：封面加载中、404 或干脆没有封面时都不会出现空白格。
    art.textContent = String(t.title || '·').slice(0, 1);
    if (t.cover) {
      const img = document.createElement('img');
      img.alt = '';
      img.loading = 'lazy';
      img.src = String(t.cover);
      img.addEventListener('error', function () { img.remove(); });
      art.appendChild(img);
    }
    const meta = document.createElement('div');
    meta.className = 'chart-meta-text';
    const ti = document.createElement('div');
    ti.className = 'title';
    ti.textContent = t.title || '';
    const ar = document.createElement('div');
    ar.className = 'artist';
    // 不足 30 秒的多半是平台标的片段时长，不拿来误导人。
    ar.textContent = [t.artist, t.duration >= 30 ? fmtTime(t.duration) : ''].filter(Boolean).join(' · ');
    meta.appendChild(ti);
    meta.appendChild(ar);
    const acts = document.createElement('div');
    acts.className = 'chart-acts';
    const play = document.createElement('button');
    play.type = 'button';
    play.className = 'ico';
    play.title = T('播放');
    play.innerHTML = '<svg viewBox="0 0 24 24"><path d="M8 5l11 7-11 7z"/></svg>';
    play.addEventListener('click', function (ev) {
      ev.stopPropagation();
      B.playRemote(songOf(t), true);
    });
    acts.appendChild(play);
    const dl = document.createElement('button');
    dl.type = 'button';
    dl.className = 'ico';
    dl.title = T('下载文件');
    dl.innerHTML = '<svg viewBox="0 0 24 24"><path d="M12 4v10"/><path d="M7 11l5 5 5-5"/><path d="M5 20h14"/></svg>';
    dl.addEventListener('click', function (ev) {
      ev.stopPropagation();
      downloadSongs([songOf(t)]);
    });
    acts.appendChild(dl);
    el.appendChild(rank);
    el.appendChild(art);
    el.appendChild(meta);
    el.appendChild(acts);
    el.addEventListener('click', function (ev) {
      if (ev.target.closest('button')) return;
      B.playRemote(songOf(t), true);
    });
    el.addEventListener('dblclick', function (ev) {
      if (ev.target.closest('button')) return;
      B.playRemote(songOf(t), false);
    });
    return el;
  }

  function statRow(it, rankNo) {
    const el = document.createElement('button');
    el.type = 'button';
    el.className = 'chart-row is-stat';
    el.innerHTML =
      '<span class="rank">' + rankNo + '</span>' +
      '<span class="chart-art">' + esc(String(it.title || it.key || '·').slice(0, 1)) + '</span>' +
      '<span class="chart-meta-text"><span class="title">' + esc(it.title || it.key || '') + '</span>' +
      '<span class="artist">' + esc(it.artist || '') + '</span></span>' +
      '<span class="stat-count">' + Number(it.count || 0).toLocaleString() + '</span>';
    el.addEventListener('click', function () {
      const q = [it.title, it.artist].filter(Boolean).join(' ');
      if (q) B.go('search', { q: q });
    });
    return el;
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

  D.render = function () {
    // app.js 的 init 是异步的，MPApp 可能晚于本文件出现；拿不到就等下一轮。
    if (!B && global.MPApp) B = global.MPApp;
    if (!B) { setTimeout(function () { D.render(); }, 400); return; }
    loadTrends();
    loadStats();
    loadCharts();
    renderTabs();
  };

  // 由 app.js 的统一「自动刷新」定时器调用，页面自己不再另起一套计时。
  D.refresh = function () {
    loadCharts();
    loadTrends();
    loadStats();
  };

  function init() {
    if (global.MPApp) D.boot(global.MPApp);
    const view = document.getElementById('view-discover');
    if (global.MPApp && view && !view.hidden) D.render();
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})(window);
