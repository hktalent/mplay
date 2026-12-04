/* mplay · 发现页（v3.5.0）
 *
 * 三个榜、三个列表，都只呈现「结果」：不写音源、不写更新频率、不解释缓存。
 * 榜单由后端把几家官方榜融合去重后给出；前端只负责渲染、试听、下载。
 */
(function (global) {
  'use strict';
  const D = (global.MPDiscover = global.MPDiscover || {});
  let B = null;
  let charts = [];
  let activeChart = 0;
  let loading = false;
  let lastLoadedAt = 0;
  let chartTimer = 0;

  const T = function (s) { return B ? B.T(s) : s; };
  const esc = function (s) { return B ? B.esc(s) : String(s == null ? '' : s); };
  const $ = function (id) { return document.getElementById(id); };
  const fmtTime = function (v) {
    if (B && B.fmtTime) return B.fmtTime(v);
    const n = Math.max(0, Math.round(Number(v) || 0));
    return Math.floor(n / 60) + ':' + String(n % 60).padStart(2, '0');
  };

  D.boot = function (bridge) { B = bridge; };

  async function loadCharts() {
    if (loading) return;
    loading = true;
    try {
      const data = await B.api('/api/charts?limit=30');
      charts = (data && data.charts) || [];
      lastLoadedAt = Date.now();
      if (activeChart >= charts.length) activeChart = 0;
      renderTabs();
      renderChart();
    } catch (e) {
      const box = $('chart-list');
      if (box) box.innerHTML = '<div class="disc-empty">' + esc(T('榜单暂时加载不出来')) + '</div>';
    } finally {
      loading = false;
    }
  }

  function renderTabs() {
    const box = $('chart-tabs');
    if (!box) return;
    box.innerHTML = '';
    charts.forEach(function (c, i) {
      const b = document.createElement('button');
      b.type = 'button';
      b.className = 'chart-tab' + (i === activeChart ? ' is-on' : '');
      b.textContent = c.name;
      b.addEventListener('click', function () {
        if (activeChart === i) return;
        activeChart = i;
        renderTabs();
        renderChart();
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

  function row(t, idx) {
    const el = document.createElement('div');
    el.className = 'chart-row';
    const rank = document.createElement('div');
    rank.className = 'rank' + (idx < 3 ? ' is-top' : '');
    rank.textContent = String(t.rank || idx + 1);
    const art = document.createElement('div');
    art.className = 'chart-art';
    if (t.cover) art.style.backgroundImage = 'url("' + String(t.cover).replace(/"/g, '%22') + '")';
    else art.textContent = String(t.title || '·').slice(0, 1);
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
    play.title = T('试听');
    play.innerHTML = '<svg viewBox="0 0 24 24"><path d="M8 5l11 7-11 7z"/></svg>';
    play.addEventListener('click', function (ev) {
      ev.stopPropagation();
      B.playRemote(songOf(t), true);
    });
    acts.appendChild(play);
    const dl = document.createElement('button');
    dl.type = 'button';
    dl.className = 'ico';
    dl.title = T('下载到曲库');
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

  function renderChart() {
    const box = $('chart-list');
    if (!box) return;
    const c = charts[activeChart];
    if (!c) { box.innerHTML = ''; return; }
    box.innerHTML = '';
    const list = (c && c.items) || [];
    if (!list.length) {
      box.innerHTML = '<div class="disc-empty">' + esc(T('这个榜暂时没有数据')) + '</div>';
      return;
    }
    list.forEach(function (t, i) { box.appendChild(row(t, i)); });
  }

  async function downloadSongs(songs) {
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
      setTimeout(loadDownloads, 6000);
    } catch (e) { B.toastErr(e); }
  }

  async function loadTrends() {
    try {
      const data = await B.api('/api/trends?limit=14');
      const box = $('trend-chips');
      if (!box) return;
      box.innerHTML = '';
      (data.items || []).forEach(function (it) {
        const b = document.createElement('button');
        b.type = 'button';
        b.className = 'trend-chip';
        b.textContent = it.query;
        b.addEventListener('click', function () {
          B.go('search', { q: it.query });
        });
        box.appendChild(b);
      });
    } catch (e) { /* 静默 */ }
  }

  function renderRank(box, items, emptyText) {
    box.innerHTML = '';
    if (!items.length) {
      box.innerHTML = '<p class="disc-empty">' + esc(T(emptyText)) + '</p>';
      return;
    }
    items.forEach(function (it, i) {
      const rowEl = document.createElement('button');
      rowEl.type = 'button';
      rowEl.className = 'top-row';
      rowEl.innerHTML = '<span class="rank">' + (i + 1) + '</span>' +
        '<span class="top-text"><b>' + esc(it.title || it.key) + '</b><i>' + esc(it.artist || '') + '</i></span>' +
        '<span class="top-count">' + it.count + '</span>';
      rowEl.addEventListener('click', function () {
        const q = [it.title, it.artist].filter(Boolean).join(' ');
        if (q) B.go('search', { q: q });
      });
      box.appendChild(rowEl);
    });
  }

  async function loadTop() {
    const box = $('top-played');
    if (!box) return;
    try {
      const data = await B.api('/api/stats/top?limit=12');
      renderRank(box, data.items || [], '还没有播放记录');
    } catch (e) { /* 静默 */ }
  }

  async function loadDownloads() {
    const box = $('top-downloaded');
    if (!box) return;
    try {
      const data = await B.api('/api/stats/downloads?limit=12');
      renderRank(box, data.items || [], '还没有下载记录');
    } catch (e) { /* 静默 */ }
  }

  D.render = function () {
    // app.js 的 init 是异步的，MPApp 可能晚于本文件出现；拿不到就等下一轮。
    if (!B && global.MPApp) B = global.MPApp;
    if (!B) { setTimeout(function () { D.render(); }, 400); return; }
    loadTrends();
    loadTop();
    loadDownloads();
    if (!charts.length || Date.now() - lastLoadedAt > 10 * 60 * 1000) loadCharts();
    if (chartTimer) clearInterval(chartTimer);
    chartTimer = setInterval(function () {
      const view = document.getElementById('view-discover');
      if (!view || view.hidden) {
        clearInterval(chartTimer);
        chartTimer = 0;
        return;
      }
      loadCharts();
      loadTrends();
      loadTop();
      loadDownloads();
    }, 10 * 60 * 1000);
  };

  function init() {
    if (global.MPApp) D.boot(global.MPApp);
    const view = document.getElementById('view-discover');
    if (global.MPApp && view && !view.hidden) D.render();
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})(window);
