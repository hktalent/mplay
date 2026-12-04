/* mplay · 发现页（v3.5.0）
 *
 * 热门榜单（网易云 / 酷狗 / 酷我 共 9 个榜）、大家在搜、听歌榜、下载队列。
 * 和 favdl.js 一样独立成文件：只通过 MPApp 暴露的 api / T / toast / 播放入口
 * 和主程序交互，不碰 app.js 内部的 S。
 *
 * 关键交互：
 *   - 榜单行单击试听（走对应平台的 stream 代理），双击进播放页；
 *   - 「缓存本榜」把当前榜整榜丢给后台下载队列，防签名直链过期；
 *   - 榜单 15 分钟内由后端缓存，前端切 tab 不再打网络。
 */
(function (global) {
  'use strict';
  const D = (global.MPDiscover = global.MPDiscover || {});
  let B = null;
  let charts = [];
  let activeChart = 0;
  let loading = false;
  let lastLoadedAt = 0;
  let jobTimer = 0;

  const T = function (s) { return B ? B.T(s) : s; };
  const esc = function (s) { return B ? B.esc(s) : String(s == null ? '' : s); };
  const $ = function (id) { return document.getElementById(id); };
  const fmtTime = function (v) {
    if (B && B.fmtTime) return B.fmtTime(v);
    const n = Math.max(0, Math.round(Number(v) || 0));
    return Math.floor(n / 60) + ':' + String(n % 60).padStart(2, '0');
  };

  D.boot = function (bridge) { B = bridge; };

  async function loadCharts(force) {
    if (loading) return;
    loading = true;
    try {
      const data = await B.api('/api/charts?limit=30' + (force ? '&t=' + Date.now() : ''));
      charts = (data && data.charts) || [];
      lastLoadedAt = Date.now();
      if (activeChart >= charts.length) activeChart = 0;
      renderTabs();
      renderChart();
      renderMeta(data);
    } catch (e) {
      $('chart-list').innerHTML = '<div class="empty"><p>' + esc(e.message || T('榜单加载失败')) + '</p></div>';
    } finally {
      loading = false;
    }
  }

  function renderMeta(data) {
    const el = $('chart-meta');
    if (!el || !data) return;
    const when = new Date((data.at || Math.floor(Date.now() / 1000)) * 1000);
    el.textContent = T('每 15 分钟自动更新') + ' · ' + when.toLocaleTimeString();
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
      b.title = c.providerName + (c.error ? ' · ' + c.error : '');
      b.addEventListener('click', function () {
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
      source: t.source,
      sourceName: t.sourceName,
      note: t.sourceName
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
    ar.textContent = [t.artist, t.duration ? fmtTime(t.duration) : ''].filter(Boolean).join(' · ');
    meta.appendChild(ti);
    meta.appendChild(ar);
    const acts = document.createElement('div');
    acts.className = 'chart-acts';
    const src = document.createElement('span');
    src.className = 'badge';
    src.textContent = t.sourceName || t.source || '';
    acts.appendChild(src);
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
    dl.title = T('下载到曲库（后台）');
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
    if (c.error && !(c.items || []).length) {
      box.innerHTML = '<div class="empty"><p>' + esc(c.error) + '</p></div>';
      return;
    }
    const list = c.items || [];
    list.forEach(function (t, i) { box.appendChild(row(t, i)); });
    if (!list.length) box.innerHTML = '<div class="empty"><p>' + T('这个榜暂时没有数据') + '</p></div>';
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
    if (!items.length) { B.toast(T('这些曲目暂时没有可下载地址')); return; }
    try {
      const data = await B.api('/api/download/batch', { method: 'POST', body: { items: items } });
      B.toast(T('已加入后台下载：') + (data.total || items.length) + T(' 首'));
      loadJobs();
    } catch (e) { B.toastErr(e); }
  }

  function cacheChart() {
    const c = charts[activeChart];
    if (!c) return;
    const items = (c.items || []).map(songOf);
    if (!items.length) { B.toast(T('这个榜暂时没有可缓存的歌')); return; }
    downloadSongs(items);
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
        if (it.count) {
          const n = document.createElement('em');
          n.textContent = String(it.count);
          b.appendChild(n);
        }
        b.addEventListener('click', function () {
          B.go('search', { q: it.query });
        });
        box.appendChild(b);
      });
      const note = $('trend-note');
      if (note) note.textContent = data.seeded ? T('本机还没有搜索记录，先给你一些热词') : T('近 7 天本机搜索次数');
    } catch (e) { /* 静默：榜单是锦上添花 */ }
  }

  async function loadTop() {
    try {
      const data = await B.api('/api/stats/top?limit=12');
      const box = $('top-played');
      if (!box) return;
      box.innerHTML = '';
      const items = data.items || [];
      if (!items.length) {
        box.innerHTML = '<p class="disc-empty">' + T('还没有播放记录，听几首就长出来了') + '</p>';
        return;
      }
      items.forEach(function (it, i) {
        const row = document.createElement('button');
        row.type = 'button';
        row.className = 'top-row';
        row.innerHTML = '<span class="rank">' + (i + 1) + '</span>' +
          '<span class="top-text"><b>' + esc(it.title || it.key) + '</b><i>' + esc(it.artist || '') + '</i></span>' +
          '<span class="top-count">' + it.count + '</span>';
        row.addEventListener('click', function () {
          const q = [it.title, it.artist].filter(Boolean).join(' ');
          if (q) B.go('search', { q: q });
        });
        box.appendChild(row);
      });
    } catch (e) { /* 静默 */ }
  }

  async function loadJobs() {
    const box = $('dl-jobs');
    if (!box) return;
    try {
      const data = await B.api('/api/downloads');
      const jobs = (data.jobs || []).slice().reverse().slice(0, 5);
      box.innerHTML = '';
      if (!jobs.length) {
        box.innerHTML = '<p class="disc-empty">' + T('还没有后台下载任务') + '</p>';
        return;
      }
      jobs.forEach(function (j) {
        const done = (j.done || 0) + (j.failed || 0) + (j.skipped || 0);
        const total = j.total || 0;
        const pct = total ? Math.min(100, Math.round(done * 100 / total)) : 0;
        const el = document.createElement('div');
        el.className = 'dl-row';
        el.innerHTML = '<div class="dl-line"><span class="dl-mode">' + (j.mode === 'auto' ? T('搜索缓存') : T('批量下载')) + '</span>' +
          '<span class="dl-q">' + esc(j.query || j.id) + '</span>' +
          '<span class="dl-num">' + done + '/' + total + (j.failed ? ' · ✕' + j.failed : '') + '</span></div>' +
          '<div class="dl-bar"><i style="width:' + pct + '%"></i></div>';
        box.appendChild(el);
      });
    } catch (e) { /* 静默 */ }
  }

  D.render = function () {
    // app.js 的 init 是异步的（要先恢复会话），MPApp 可能晚于本文件出现；
    // 每次进页面都补一次绑定，拿不到就等下一轮，不把空 bridge 用到底。
    if (!B && global.MPApp) B = global.MPApp;
    if (!B) { setTimeout(function () { D.render(); }, 400); return; }
    const now = Date.now();
    loadTrends();
    loadTop();
    loadJobs();
    if (!charts.length || now - lastLoadedAt > 5 * 60 * 1000) loadCharts(false);
    if (jobTimer) clearInterval(jobTimer);
    jobTimer = setInterval(function () {
      if (!document.getElementById('view-discover') || document.getElementById('view-discover').hidden) {
        clearInterval(jobTimer);
        jobTimer = 0;
        return;
      }
      loadJobs();
    }, 4000);
  };

  function init() {
    const refresh = $('btn-discover-refresh');
    if (refresh) refresh.addEventListener('click', function () { loadCharts(true); loadTrends(); loadTop(); loadJobs(); });
    const cacheBtn = $('btn-chart-cache');
    if (cacheBtn) cacheBtn.addEventListener('click', cacheChart);
    if (global.MPApp) D.boot(global.MPApp);
    if (global.MPApp && document.getElementById('view-discover') && !document.getElementById('view-discover').hidden) D.render();
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})(window);
