/* mplay · 前端主逻辑
   路由：#/library #/search #/player #/settings
   Web 站点与 urlbox 桌面窗口共用同一份代码，桌面额外能力通过 /api/config 的 desktop 字段探测。 */
(function () {
  'use strict';

  const L = window.MPPlay.lyrics;
  // i18n：界面默认英文，中文作为可选语言。T() 把中文原文按词表换成英文。
  const I18N = window.MPI || { T: function (s) { return s; }, setLang: function () {}, getLang: function () { return 'en'; }, localizeDOM: function () {} };
  const T = I18N.T;
  const $ = function (id) { return document.getElementById(id); };
  const $$ = function (sel, root) { return Array.prototype.slice.call((root || document).querySelectorAll(sel)); };
  const VIZ = window.MPViz || null;
  let vizBoot = null;
  let vizSeq = 0;

  const LS = {
    get: function (k, d) {
      try {
        const v = localStorage.getItem('mplay.' + k);
        return v === null ? d : JSON.parse(v);
      } catch (e) { return d; }
    },
    set: function (k, v) {
      try { localStorage.setItem('mplay.' + k, JSON.stringify(v)); } catch (e) { /* 隐私模式 */ }
    }
  };

  /* v2.3.3：背景色色盘。只选背景色，其余 token 由 MPPalette 按对比度计算。 */
  const PAL = window.MPPalette;

  const AUDIO_EXT = ['mp3', 'flac', 'm4a', 'm4b', 'aac', 'ogg', 'oga', 'opus', 'wav', 'ape', 'wma', 'aiff', 'aif', 'alac'];
  const VIDEO_EXT = ['mp4', 'm4v', 'mkv', 'webm', 'mov', 'avi', 'ts', 'flv', 'wmv'];

  const bootLang = (function () {
    // 优先级：?lang= 链接参数 > 本机选择 > 默认英文
    const q = new URLSearchParams(location.search).get('lang');
    if (q === 'zh' || q === 'en') { LS.set('lang', q); return q; }
    const v = LS.get('lang', '');
    return v === 'zh' ? 'zh' : 'en';
  })();
  I18N.setLang(bootLang);
  if (PAL) PAL.boot();
  if (document.documentElement) document.documentElement.lang = bootLang === 'zh' ? 'zh-CN' : 'en';

  // 频谱插件化：旧版本默认 neon / cosmos 或没有值的一次性迁移到注册表默认
  // （当前默认是「太阳系 · 3D 漫游」）。
  (function migrateVizStyle() {
    if (!VIZ) return;
    const saved = LS.get('vizStyle', '');
    if (!saved || saved === 'neon' || saved === 'cosmos') {
      LS.set('vizStyle', VIZ.defaultId || 'solar');
    }
  })();

  const SAVED_VIZ = LS.get('vizStyle', 'solar');

  const S = {
    lang: bootLang,
    view: 'library',
    // v2.2.6：进入播放页时的来源（曲库 / 列表 / 收藏 / 搜索），用于面包屑与返回
    origin: null,
    token: (function () {
      const q = new URLSearchParams(location.search).get('token');
      // 从 ?token= 进来的一次性链接，落地到 localStorage，后续请求/媒体流才能带上
      if (q) { LS.set('token', q); return q; }
      return LS.get('token', '') || '';
    })(),
    config: null,
    desktop: false,
    lib: {
      authErr: false, items: [], total: 0, stats: null, roots: [], pageSize: 11, loadingMore: false,
      chats: {}, watch: null },
    // v2.2.3 同曲聊天状态：只跟随当前播放这首，心跳 15s，服务端 60s 过期
    chat: { track: '', on: false, count: 0, self: false, timer: 0, lastToast: '' },
    ws: null, wsOpen: false, wsRetry: 0, wsTimer: null, scanWaiters: [],
    filter: 'all',
    sort: LS.get('sort', 'title'),
    q: '',
    localQ: '',
    repeat: LS.get('repeat', 'all'),
    queue: [],
    qi: -1,
    current: null,
    doc: null,
    lyricMsg: '',
    lyricKind: '', // ok / none / instrumental / loading：全屏频谱据此决定要不要倒计时重试
    nowText: '',
    nowTrans: '',
    searchMode: 'song',
    autoRefresh: Number(LS.get('autoRefresh', 5)) || 0,
    autoLayout: LS.get('autoLayout', '1') !== '0',
    lastQuery: LS.get('lastQuery', ''),
    searchPage: 1,
    seeking: false,
    files: [],
    blockedShown: false,
    // v1.9.0：曲库多选（拖拽 / 右键加列表用）与在听人数
    picked: new Set(),
    dragIds: [],
    pickAnchor: '',
    listenCid: LS.get('listenCid', ''),
    ktv: LS.get('ktv', false),
    eq: LS.get('eq', { low: 0, mid: 0, high: 0 }),
    space: LS.get('space', 'off'),
    vizStyle: (VIZ && VIZ.has(SAVED_VIZ)) ? SAVED_VIZ : (VIZ ? VIZ.defaultId : 'solar'),
    vizColor: LS.get('vizColor', 'amber'),
    // 音效默认值集中由播放引擎提供（见 player.js 的 MPPlay.FX_DEFAULTS）。
    fx: LS.get('fx', null)
  };

  // 只迁移旧版本写入的整套出厂参数；任何一项被用户改过的配置都保留。
  const FX_DEFAULTS = window.MPPlay.FX_DEFAULTS || {
    upsample: false, loudness: false, comp: false, exciter: 0, gate: false, widen: 0
  };
  (function migrateFxDefaults() {
    const old = S.fx;
    const looksFactoryDSP = old && old.upsample === true && old.loudness === true &&
      old.comp === true && old.gate === true &&
      ((old.exciter === 45 && old.widen === 25) || (old.exciter === 52 && old.widen === 20));
    if (!old || looksFactoryDSP) {
      S.fx = Object.assign({}, FX_DEFAULTS);
      return;
    }
    S.fx = Object.assign({}, FX_DEFAULTS, old);
  })();
  if (!S.listenCid) {
    S.listenCid = Math.random().toString(36).slice(2, 10);
    LS.set('listenCid', S.listenCid);
  }

  /* 硬刷新会让当前文档短暂失去 SW 控制。先让 SW 重新 claim，再拉插件块，
     否则插件代码会绕过缓存重新下载。 */
  function ensureVizController() {
    if (!navigator.serviceWorker || !navigator.serviceWorker.getRegistration) return Promise.resolve();
    return navigator.serviceWorker.getRegistration().then(function (reg) {
      if (!reg || !reg.active || navigator.serviceWorker.controller) return;
      return new Promise(function (resolve) {
        let done = false;
        const finish = function () {
          if (done) return;
          done = true;
          resolve();
        };
        navigator.serviceWorker.addEventListener('controllerchange', finish, { once: true });
        reg.active.postMessage({ type: 'mplay-claim' });
        setTimeout(finish, 800);
      });
    }).catch(function () { /* SW 不可用不影响播放 */ });
  }

  /* 启动只拉当前选中的插件块；其余 27 个等切换时再按版本 URL 拉取。 */
  function bootViz() {
    const wanted = S.vizStyle;
    const ready = ensureVizController().then(function () {
      return (VIZ && VIZ.ensure) ? VIZ.ensure(wanted) : null;
    });
    vizBoot = ready.catch(function () { return null; }).then(function () {
      player.setupViz($('viz'), $('mini-viz'), wanted);
      player.setVizColor(S.vizColor);
      return wanted;
    });
    return vizBoot;
  }

  function refreshVizSelects() {
    if (!VIZ) return;
    const opts = { translate: T, lang: I18N.getLang() };
    VIZ.fillSelect($('in-viz'), S.vizStyle, opts);
    if (VIZ.enhanceSelect) VIZ.enhanceSelect($('in-viz'), opts);
    if ($('fx-viz')) {
      VIZ.fillSelect($('fx-viz'), S.vizStyle, opts);
      if (VIZ.enhanceSelect) VIZ.enhanceSelect($('fx-viz'), opts);
    }
    updateVizIcon();
  }

  function vizLangIsEn() {
    return String((I18N && I18N.getLang && I18N.getLang()) || '').indexOf('en') === 0;
  }
  function vizLabel(p) {
    return (vizLangIsEn() && p.labelEn) ? p.labelEn : (p.label || p.id);
  }
  function vizPreviewSrc(p) {
    return '/viz/previews/' + encodeURIComponent(p.id) + '.jpg';
  }
  /* 首屏清单为了省流量不带 description，图库需要 28 条完整文案，
     打开时补拉一次 /viz-manifest.json 并缓存。 */
  let vizMeta = null;
  let vizMetaLoading = null;
  function loadVizMeta() {
    if (vizMeta) return Promise.resolve(vizMeta);
    if (!vizMetaLoading) {
      vizMetaLoading = fetch('/viz-manifest.json', { cache: 'no-cache' })
        .then(function (r) { return r.ok ? r.json() : []; })
        .then(function (arr) {
          const map = {};
          (arr || []).forEach(function (x) { if (x && x.id) map[x.id] = x; });
          vizMeta = map;
          return map;
        })
        .catch(function () { vizMetaLoading = null; return null; });
    }
    return vizMetaLoading;
  }
  function vizDesc(p) {
    const meta = vizMeta && vizMeta[p.id];
    return p.description || (meta && meta.description) ||
      (vizLangIsEn() ? (p.groupEn || p.group || '') : (p.group || ''));
  }
  function updateVizIcon() {
    if (!VIZ) return;
    const cur = VIZ.resolve(S.vizStyle);
    if (!cur) return;
    const img = $('viz-icon');
    if (img) {
      img.src = cur.icon || '';
      img.alt = vizLabel(cur);
    }
    const big = $('viz-preview-img');
    if (big) {
      big.src = vizPreviewSrc(cur);
      big.alt = vizLabel(cur) + ' 效果预览';
    }
    const name = $('viz-preview-name');
    if (name) name.textContent = vizLabel(cur);
    const desc = $('viz-preview-desc');
    if (desc) desc.textContent = vizDesc(cur);
    if (VIZ.syncSelect) {
      VIZ.syncSelect($('in-viz'));
      VIZ.syncSelect($('fx-viz'));
    }
  }

  /* 设置里的效果图库：展示每个插件的一张实拍预览；点选只切换样式，
     播放页 #viz 仍然由插件实时绘制，不会把预览图塞进频谱位置。 */
  function renderVizGallery() {
    const grid = $('viz-gallery-grid');
    if (!grid || !VIZ) return;
    grid.innerHTML = VIZ.list().map(function (p) {
      const on = p.id === (VIZ.resolve(S.vizStyle) || {}).id ? ' is-on' : '';
      return '<button class="viz-card' + on + '" type="button" data-viz-id="' + esc(p.id) + '">' +
        '<img src="' + esc(vizPreviewSrc(p)) + '" alt="" loading="lazy" decoding="async">' +
        '<span class="viz-card-txt"><b>' + esc(vizLabel(p)) + '</b><span>' + esc(vizDesc(p)) + '</span></span>' +
        '</button>';
    }).join('');
  }
  function openVizGallery() {
    const box = $('viz-gallery');
    if (!box) return;
    renderVizGallery();
    box.hidden = false;
    const close = $('viz-gallery-close');
    if (close) close.focus();
    loadVizMeta().then(function () {
      if (!box.hidden) renderVizGallery();
    });
  }
  function closeVizGallery() {
    const box = $('viz-gallery');
    if (box) box.hidden = true;
  }
  refreshVizSelects();

  /* 告诉 iOS/Safari：这是音乐播放会话，不是短提示音。支持 audioSession 的
     浏览器会按媒体类型处理锁屏/后台；不支持时静默跳过。 */
  try {
    if (navigator.audioSession) navigator.audioSession.type = 'playback';
  } catch (e) { /* 不影响播放 */ }
  const player = new window.MPPlay.Player($('video'));
  bootViz();
  player.setFx(S.fx);
  // 运行时加载的第三方插件注册后，下拉框立即出现；被卸载的当前插件自动退回默认。
  if (VIZ) {
    document.addEventListener('mpviz:change', function () {
      if (!VIZ.has(S.vizStyle)) {
        S.vizStyle = VIZ.defaultId;
        LS.set('vizStyle', S.vizStyle);
        setVizStyle(S.vizStyle);
      }
      refreshVizSelects();
      // 插件块刚注册上来时它才带上 params，这里补画一次参数区。
      renderVizParams();
      if ($('viz-gallery') && !$('viz-gallery').hidden) renderVizGallery();
    });
  }
  const LV = new L.LyricView($('lyrics'), {
    onSeek: function (t) { player.seekTo(t); },
    getTime: function () { return (player.el && player.el.currentTime) || 0; }
  });

  /* ── 工具 ─────────────────────────────────────────── */
  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }
  function fmtTime(s) { return L.fmtTime(s); }
  /* 时间点：不足 10 秒时保留一位小数，避免「跳到 0:00」看起来像没定位 */
  function fmtAt(s) {
    if (!isFinite(s)) return '';
    return s < 10 ? (Math.round(s * 10) / 10).toFixed(1) + 's' : fmtTime(s);
  }
  function fmtSize(n) {
    if (!n) return '';
    const u = ['B', 'KB', 'MB', 'GB'];
    let i = 0, v = n;
    while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
    return (v >= 10 || i === 0 ? Math.round(v) : v.toFixed(1)) + u[i];
  }
  function parseName(name) {
    const base = name.replace(/\.(mp3|flac|m4a|m4b|aac|ogg|oga|opus|wav|ape|wma|aiff|aif|alac|mp4|m4v|mkv|webm|mov|avi|ts|flv|wmv)$/i, '');
    const clean = base.replace(/[\[\(（【]\s*(320k|128k|flac|aac|ogg|hi-?res|无损|高音质|高清)\s*[\]\)）】]/gi, '')
      .replace(/^\s*\d{1,3}\s*[.\-、_]\s*/, '')
      .replace(/_/g, ' ')
      .trim();
    let title = clean, artist = '';
    const dl = clean.match(/《([^》]+)》/);
    if (dl) title = dl[1].trim();
    const parts = clean.split(/\s+-\s+|\s*-\s*/);
    if (parts.length >= 2 && !dl) {
      const a = parts[0].trim(), b = parts.slice(1).join(' - ').trim();
      // 中文歌手在前更常见；若第一段是英文而第二段是中文，也按「歌手 - 歌名」
      title = b; artist = a;
    }
    const by = clean.match(/\bby\s+(\S+)$/i);
    if (by && !artist) { artist = by[1]; title = clean.replace(by[0], '').trim(); }
    return { title: title || base, artist: artist };
  }
  /* ── 模糊匹配 ───────────────────────────────────────
     与 Go 端 media.FuzzyScore 同一套规则，前端用它做「当前列表内即时筛选」和
     「播放清单搜索」，输入即出结果，不逐字打服务器。
     规则：空格切词、每词都要命中（顺序随意、可跨字段）；
     前缀命中 > 连续包含 > 跳跃命中（字符按序出现，间隔 ≤ FUZZY_GAP）。 */
  const FUZZY_GAP = 6;
  function fuzzyLoose(tok, hay) {
    const t = Array.from(tok), h = Array.from(hay);
    if (!t.length || t.length > h.length) return false;
    for (let start = 0; start < h.length; start++) {
      if (h[start] !== t[0]) continue;
      let i = 1, last = start, ok = true;
      while (i < t.length) {
        let pos = last + 1, found = false;
        for (; pos < h.length && pos <= last + FUZZY_GAP + 1; pos++) {
          if (h[pos] === t[i]) { last = pos; i++; found = true; break; }
        }
        if (!found) { ok = false; break; }
      }
      if (ok) return true;
    }
    return false;
  }
  function fuzzyTokenScore(tok, hay) {
    if (!tok) return 1;
    if (hay.indexOf(tok) === 0) return 5;
    if (hay.indexOf(tok) >= 0) return 4;
    return fuzzyLoose(tok, hay) ? 3 : 0;
  }
  // 返回得分，0 表示不匹配（空查询得 1，调用方可以直接用 score === 0 过滤）
  function fuzzyScore(q, fields) {
    const toks = String(q || '').toLowerCase().trim().split(/\s+/).filter(Boolean);
    if (!toks.length) return 1;
    const hay = (fields || []).filter(function (v) { return v != null && v !== ''; })
      .map(function (v) { return String(v).toLowerCase(); });
    if (!hay.length) return 0;
    const joined = hay.join(' ');
    let total = 0;
    for (const tok of toks) {
      let best = 0;
      for (const h of hay) {
        const sc = fuzzyTokenScore(tok, h);
        if (sc > best) best = sc;
      }
      if (!best) {
        if (joined.indexOf(tok) >= 0) best = 4;
        else if (fuzzyLoose(tok, joined)) best = 3;
      }
      if (!best) return 0;
      total += best;
    }
    return total;
  }
  // 按相关度筛一批对象；q 为空时原样返回，保持服务端排序不动。
  function fuzzyFilter(q, list, fieldsOf) {
    if (!String(q || '').trim()) return list;
    const rows = [];
    for (const it of list) {
      const sc = fuzzyScore(q, fieldsOf(it));
      if (sc > 0) rows.push({ it: it, s: sc });
    }
    rows.sort(function (a, b) { return b.s - a.s; });
    return rows.map(function (r) { return r.it; });
  }

  function authQS() { return S.token ? ('token=' + encodeURIComponent(S.token)) : ''; }
  function withToken(url) {
    if (!S.token) return url;
    return url + (url.indexOf('?') >= 0 ? '&' : '?') + authQS();
  }
  function hue(str) {
    let h = 0;
    for (let i = 0; i < String(str).length; i++) h = (h * 31 + String(str).charCodeAt(i)) % 360;
    return h;
  }
  let toastTimer = 0;
  function toast(msg, isErr) {
    const el = $('toast');
    el.textContent = msg;
    el.className = 'toast' + (isErr ? ' err' : '');
    el.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { el.hidden = true; }, isErr ? 5200 : 2400);
  }

  /* 全局兜底（v3.4.11）：
     真正的错误收集器在 index.html 的内联脚本里（bundle 挂了它也能跑），
     这里只把窗口上的入口接过来，缺了就地补一个最小实现，保证 MP_LAST_ERROR 有值。 */
  window.MP_LAST_ERROR = window.MP_LAST_ERROR || null;
  if (!window.__mpReport) {
    window.__mpReport = function (kind, msg, stack) {
      window.MP_LAST_ERROR = { kind: kind, msg: String(msg == null ? 'unknown' : msg), at: Date.now() };
      try { console.error('[mplay] ' + kind + ': ' + msg + (stack ? '\n' + stack : '')); } catch (e) {}
      try { if ($('toast')) toast(T('脚本出错：') + String(msg), true); } catch (e) {}
    };
  }
  try { window.__mpMark && window.__mpMark('bundle'); } catch (e) { /* 打点失败无所谓 */ }

  // 带一个按钮的提示：用于「检测到打不开的歌，要不要现在清掉」这种要当场决定的事。
  function toastAction(msg, actionLabel, onAction, ms) {
    const el = $('toast');
    el.className = 'toast act';
    el.innerHTML = '<span class="toast-msg"></span><button type="button" class="toast-btn"></button>';
    el.querySelector('.toast-msg').textContent = msg;
    const btn = el.querySelector('.toast-btn');
    btn.type = 'button';
    btn.textContent = actionLabel;
    btn.addEventListener('click', function (e) {
      e.stopPropagation();
      el.hidden = true;
      onAction();
    });
    el.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { el.hidden = true; }, ms || 9000);
  }

  // 访问令牌是可选项：浏览/播放不再弹提示条。只有用户主动做写操作
  // 且服务端拒绝时，才用一条普通 toast 说明，不在启动时打扰。
  function toastErr(e) {
    toast((e && e.message) || T('操作失败'), true);
  }

  function goFillToken() {
    go('settings');
    setTimeout(function () {
      const box = $('in-client-token');
      const card = box && box.closest('.card');
      if (card) card.scrollIntoView({ block: 'center' });
      if (box) box.focus();
    }, 120);
  }

  // GET 级别的浏览器内存缓存 + 并发去重。
  // 切收藏/列表/曲库、重复点同一个搜索、反复打开账号面板时，短时间内直接复用
  // 上一次结果；写操作成功后整体失效，避免把旧数据写回页面。
  const API_CACHE_TTL = 60000;
  const apiCache = new Map();       // key -> { at, ttl, data }
  const apiInflight = new Map();    // key -> Promise<data>
  let cacheEpoch = 0;               // 失效次数，防止失效前发出的慢请求把旧数据写回缓存

  function apiTTL(path) {
    if (path.indexOf('/api/config') === 0) return 300000;
    if (path.indexOf('/api/search') === 0) return 60000;
    if (path.indexOf('/api/kuwo/link/') === 0) return 60000;
    if (path.indexOf('/api/playlists/by-track/') === 0) return 60000;
    if (path.indexOf('/api/me') === 0) return 30000;
    return API_CACHE_TTL;
  }

  function apiCacheable(path, method, opts) {
    if (method !== 'GET' || opts.cache === false) return false;
    if (path.indexOf('/api/') !== 0) return false;
    const base = path.split('?')[0];
    // 只缓存「读多写少」的业务数据；状态轮询、进度、聊天、健康检查必须实时。
    if (base === '/api/me' || base === '/api/me/recent' || base === '/api/me/roots') return true;
    const prefixes = [
      '/api/favorites', '/api/playlists', '/api/library', '/api/config',
      '/api/search', '/api/charts', '/api/trends', '/api/stats',
      '/api/smartlists', '/api/kuwo/link/', '/api/lyric/', '/api/track/'
    ];
    return prefixes.some(function (p) {
      return base === p || base.indexOf(p) === 0;
    });
  }

  function cloneAPIData(data) {
    if (data == null || typeof data !== 'object') return data;
    try { return typeof structuredClone === 'function' ? structuredClone(data) : JSON.parse(JSON.stringify(data)); }
    catch (e) { return data; }
  }

  function invalidateApiCache(prefix) {
    const p = prefix || '';
    cacheEpoch++;
    Array.from(apiCache.keys()).forEach(function (k) {
      if (!p || k.indexOf(p) >= 0) apiCache.delete(k);
    });
    // 失效时连正在飞的 GET 一起去掉；否则写完后新的读取会复用旧请求的结果。
    Array.from(apiInflight.keys()).forEach(function (k) {
      if (!p || k.indexOf(p) >= 0) apiInflight.delete(k);
    });
  }
  window.MPApiCache = { clear: invalidateApiCache, size: function () { return apiCache.size; } };

  // 不是所有写操作都该清空整个读缓存：播放一首歌会 POST /api/listen，
  // 每 10 秒还会上报进度；若每次都全清，收藏/列表缓存刚建好就失效。
  // 这里按接口只失效真正相关的数据，账号切换仍走全清。
  function writeDedupable(path) {
    const base = path.split('?')[0];
    if (/^\/api\/(me\/progress|listen|stats\/play|chat)/.test(base)) return false;
    return true;
  }

  function invalidateForWrite(path) {
    const base = path.split('?')[0];
    if (base.indexOf('/api/') !== 0) return;
    if (base.indexOf('/api/favorites') === 0) { invalidateApiCache('/api/favorites'); return; }
    if (base.indexOf('/api/playlists') === 0) { invalidateApiCache('/api/playlists'); invalidateApiCache('/api/smartlists'); return; }
    if (base.indexOf('/api/library') === 0) {
      invalidateApiCache('/api/library'); invalidateApiCache('/api/stats');
      invalidateApiCache('/api/charts'); invalidateApiCache('/api/trends'); return;
    }
    if (base.indexOf('/api/smartlists') === 0) { invalidateApiCache('/api/smartlists'); invalidateApiCache('/api/playlists'); return; }
    if (base.indexOf('/api/me') === 0) { invalidateApiCache('/api/me'); return; }
    if (base.indexOf('/api/kuwo') === 0 || base.indexOf('/api/download') === 0) { invalidateApiCache('/api/library'); return; }
    if (base.indexOf('/api/config') === 0 || base.indexOf('/api/settings') === 0) { invalidateApiCache('/api/config'); return; }
    if (base.indexOf('/api/listen') === 0 || base.indexOf('/api/stats') === 0) {
      invalidateApiCache('/api/me'); invalidateApiCache('/api/stats');
      invalidateApiCache('/api/charts'); invalidateApiCache('/api/trends'); return;
    }
    if (base.indexOf('/api/chat') === 0) return;
    // 不认识的写接口按保守策略处理，避免留下脏数据。
    invalidateApiCache();
  }

  async function api(path, opts) {
    opts = opts || {};
    const method = String(opts.method || 'GET').toUpperCase();
    const cacheable = apiCacheable(path, method, opts);
    const key = method + ' ' + path + ' ' + (S.token || '');
    const epoch = cacheEpoch;
    const now = Date.now();

    if (cacheable) {
      const hit = apiCache.get(key);
      if (hit && now - hit.at < hit.ttl) return cloneAPIData(hit.data);
      if (hit) apiCache.delete(key);
      const running = apiInflight.get(key);
      if (running) return cloneAPIData(await running);
    }

    const headers = Object.assign({}, opts.headers || {});
    if (S.token) headers['X-Mplay-Token'] = S.token;
    let body = opts.body;
    if (body != null && typeof body !== 'string') {
      headers['Content-Type'] = 'application/json';
      body = JSON.stringify(body);
    }

    // 同一个写请求正在路上时，连点只复用这一次，避免重复建列表/重复收藏。
    // 播放、进度、聊天这类高频上报不做复用，防止上一次慢请求压住新状态。
    let writeKey = '';
    if (method !== 'GET' && writeDedupable(path)) {
      writeKey = 'W ' + method + ' ' + path + ' ' + (S.token || '') + ' ' + String(body == null ? '' : body);
      const writing = apiInflight.get(writeKey);
      if (writing) return cloneAPIData(await writing);
    }

    const run = (async function () {
      const res = await fetch(path, { method: method, headers: headers, body: body });
      if (res.status === 401 || res.status === 403) {
        let info = null;
        try { info = await res.json(); } catch (e) { info = null; }
        const err = new Error((info && info.error) || T('需要访问令牌：到「设置 → 访问与运行」填写并保存'));
        err.auth = true;
        err.authRequired = !!(info && info.authRequired);
        err.hint = (info && info.hint) || '';
        throw err;
      }
      const ct = res.headers.get('content-type') || '';
      let data = null;
      if (ct.indexOf('application/json') >= 0) data = await res.json();
      else data = await res.text();
      if (!res.ok) {
        const raw = (data && data.error) ? data.error : (typeof data === 'string' ? data.slice(0, 140) : T('请求失败 ') + res.status);
        throw new Error(T(raw));
      }
      if (data && data.ok === false && data.error) {
        const err = new Error(T(data.error));
        err.payload = data;
        throw err;
      }
      return data;
    })();

    if (!cacheable) {
      if (writeKey) apiInflight.set(writeKey, run);
      try {
        const data = await run;
        // 写操作只失效相关 GET 缓存；播放/进度上报不碰收藏与列表缓存。
        if (method !== 'GET') invalidateForWrite(path);
        return data;
      } finally {
        if (writeKey && apiInflight.get(writeKey) === run) apiInflight.delete(writeKey);
      }
    }

    apiInflight.set(key, run);
    try {
      const data = await run;
      // 若请求期间发生过失效（写操作/切账号），这份结果可能已经旧了，只返回不写缓存。
      if (epoch === cacheEpoch) {
        apiCache.set(key, { at: Date.now(), ttl: apiTTL(path), data: cloneAPIData(data) });
        if (apiCache.size > 80) {
          const cut = Date.now();
          apiCache.forEach(function (v, k) { if (cut - v.at >= v.ttl) apiCache.delete(k); });
          while (apiCache.size > 80) apiCache.delete(apiCache.keys().next().value);
        }
      }
      return data;
    } finally {
      if (apiInflight.get(key) === run) apiInflight.delete(key);
    }
  }

  /* ── 曲库实时事件（v2.2.2）───────────────────────
     扫描增删文件后服务端主动推 WebSocket；前端只拉一次当前分页，
     不再靠「点完等 3 分钟」的轮询。断线自动重连，作为轮询的升级路径。 */
  function waitForScan(timeoutMs, sinceMs) {
    return new Promise(function (resolve) {
      const item = { done: false, timer: 0, since: sinceMs || 0, resolve: function (ev) {
        if (item.done) return;
        item.done = true;
        clearTimeout(item.timer);
        resolve(ev || null);
      } };
      item.timer = setTimeout(function () { item.resolve(null); }, timeoutMs || 30000);
      S.scanWaiters.push(item);
    });
  }

  function applyScanDone(ev) {
    if (!ev) return;
    const changed = (ev.added || 0) + (ev.removed || 0) + (ev.changed || 0);
    // 只唤醒「发起时间不早于本次扫描」的等待者。否则点击重新扫描时，
    // 可能被点击前已在跑、刚好结束的旧扫描提前唤醒。
    let matched = 0;
    const keep = [];
    S.scanWaiters.forEach(function (w) {
      if (w.since && (ev.at || 0) < w.since) { keep.push(w); return; }
      matched++;
      w.resolve(ev);
    });
    S.scanWaiters = keep;
    if (ev.error) toast(T('扫描出错：') + ev.error, true);
    if (!changed) return;
    // 扫描结果变了，曲库缓存必须失效，否则下一次切回曲库会读到旧列表。
    invalidateApiCache('/api/library');
    if (!matched && S.view === 'library') loadLibrary().catch(function () {});
    if (!matched && S.view === 'playlists' && window.MPList) {
      try { window.MPList.render(); } catch (e) {}
    }
    if (!matched) {
      toast(T('曲库已更新：新增 ') + (ev.added || 0) + T('，移除 ') + (ev.removed || 0));
    }
  }

  function connectEvents() {
    if (!window.WebSocket || S.ws) return;
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
    let url = proto + '//' + location.host + '/api/events';
    if (S.token) url += '?token=' + encodeURIComponent(S.token);
    let ws;
    try { ws = new WebSocket(url); } catch (e) { return; }
    S.ws = ws;
    ws.onopen = function () {
      S.wsOpen = true;
      S.wsRetry = 0;
    };
    ws.onmessage = function (m) {
      let msg;
      try { msg = JSON.parse(m.data); } catch (e) { return; }
      if (!msg || !msg.payload) return;
      if (msg.type === 'library-scan') {
        if (msg.payload.type === 'scan-done') applyScanDone(msg.payload);
      } else if (msg.type === 'library') {
        // 封面在后台补好了、收藏/评分在别处改过：只在曲库页时悄悄刷一遍列表。
        invalidateApiCache('/api/library');
        if (S.view === 'library') loadLibrary().catch(function () {});
      } else if (msg.type === 'hello') {
        if (msg.payload.chats) {
          S.lib.chats = msg.payload.chats;
          paintChatRows('', -1);
          if (S.chat.track) {
            S.chat.count = S.lib.chats[S.chat.track] || 0;
            paintChat();
          }
        }
      } else if (msg.type === 'chat-state') {
        applyChatState(msg.payload, true);
      }
    };
    ws.onclose = function () {
      S.wsOpen = false;
      S.ws = null;
      if (S.wsTimer) return;
      const delay = Math.min(15000, 800 + S.wsRetry * 1200);
      S.wsRetry++;
      S.wsTimer = setTimeout(function () { S.wsTimer = null; connectEvents(); }, delay);
    };
    ws.onerror = function () { try { ws.close(); } catch (e) {} };
  }

  /* ── 布局：头尾固定，正文留位 ──────────────────────── */
  function measureBars() {
    const head = document.querySelector('header.topbar');
    const foot = document.querySelector('footer.site-footer');
    const hh = head ? head.getBoundingClientRect().height : 64;
    const fh = foot ? foot.getBoundingClientRect().height : 48;
    document.documentElement.style.setProperty('--header-h', Math.round(hh) + 'px');
    document.documentElement.style.setProperty('--footer-h', Math.round(fh) + 'px');
  }

  /* ── 路由与视图 ───────────────────────────────────── */
  const VIEWS = ['discover', 'library', 'playlists', 'playlist', 'favorites', 'search', 'player', 'settings'];

  // 从播放页按路径/返回键回搜索时，用离开前的快照原地恢复，
  // 不再重新打接口 —— 否则同样的查询会换一批结果，观感就是「页面刷新了」。
  let lastSearchSnapshot = null;
  // v3.4.5：搜索结果是「一次请求的快照」，刷新/从播放页回搜索时重新打接口
  // 会换一批结果（音源排序、缓存命中都在变），所以存一份到 sessionStorage，
  // 同一个查询原样恢复，只有用户主动重新搜索才刷新。
  const SEARCH_SNAP_KEY = 'mplay.searchSnap.v1';
  function persistSearchSnap(snap) {
    if (!snap) return;
    try {
      const body = JSON.stringify(snap);
      if (body.length < 2 * 1024 * 1024) sessionStorage.setItem(SEARCH_SNAP_KEY, body);
    } catch (e) { /* 配额满/隐私模式：不影响搜索本身 */ }
  }
  function readSearchSnap() {
    try {
      const raw = sessionStorage.getItem(SEARCH_SNAP_KEY);
      return raw ? JSON.parse(raw) : null;
    } catch (e) { return null; }
  }
  function applySearchSnap(snap) {
    if (!snap || !snap.data || !snap.q) return false;
    lastSearchSnapshot = snap;
    S.lastQuery = snap.q;
    LS.set('lastQuery', snap.q);
    S.searchMode = snap.mode === 'lyric' ? 'lyric' : 'song';
    S.searchPage = Math.max(1, Number(snap.page) || 1);
    const input = $('q');
    if (input) input.value = snap.q;
    syncSegmented();
    syncSearchClear();
    hideSearchHistory();
    if (S.searchMode === 'lyric') renderLyricSearch(snap.data);
    else renderSongSearch(snap.data, snap.lib || { items: [], total: 0 }, S.searchPage);
    return true;
  }
  let restoreSearchOnRoute = false;
  // 从播放页回原界面时保留原 DOM（收藏/列表/发现的滚动和已加载内容都不重来）。
  let restoreOriginView = false;

  /* v2.2.6：记住「从哪来的」，播放页顶部显示多级路径并可一键返回。 */
  function captureOrigin() {
    const r = parseHash();
    if (S.view === 'playlist') {
      const id = r.params.get('id') || '';
      const name = ($('pld-name') && $('pld-name').textContent.trim()) || T('列表');
      return { view: 'playlist', id: id, label: name };
    }
    if (S.view === 'favorites') return { view: 'favorites', label: T('收藏') };
    if (S.view === 'search') {
      const sv = $('search-results');
      return {
        view: 'search', label: T('搜索'),
        q: S.lastQuery || ($('q') && $('q').value) || '', mode: S.searchMode,
        scroll: sv ? sv.scrollTop : 0
      };
    }
    if (S.view === 'playlists') return { view: 'playlists', label: T('列表') };
    if (S.view === 'discover') return { view: 'discover', label: T('发现') };
    return { view: 'library', label: T('曲库') };
  }

  // 从 mini 条/双击列表进播放页时也记录来源，返回键才能回到搜索/收藏/列表。
  function openPlayerView() {
    if (S.view === 'player') return;
    S.origin = captureOrigin();
    go('player');
  }

  function returnToOrigin() {
    const o = S.origin;
    if (!o || o.view === 'player') { go('library'); return; }
    restoreOriginView = true;
    if (o.view === 'playlist' && o.id) { go('playlist', { id: o.id }); return; }
    if (o.view === 'search' && o.q) {
      restoreSearchOnRoute = true;
      go('search', { q: o.q, mode: o.mode || 'song' });
      return;
    }
    go(o.view);
  }

  function renderPlayerPath() {
    const nav = $('player-path');
    if (!nav) return;
    nav.innerHTML = '';
    const o = S.origin || { view: 'library', label: T('曲库') };
    const addLink = function (label, fn) {
      const b = document.createElement('button');
      b.type = 'button'; b.className = 'path-link'; b.textContent = label;
      b.addEventListener('click', fn);
      nav.appendChild(b);
    };
    const sep = function () {
      const x = document.createElement('span');
      x.className = 'path-sep'; x.setAttribute('aria-hidden', 'true'); x.textContent = '›';
      nav.appendChild(x);
    };
    addLink(T('曲库'), function () { restoreOriginView = true; go('library'); });
    if (o.view === 'playlist') {
      sep(); addLink(T('列表'), function () { restoreOriginView = true; go('playlists'); });
      sep();
      addLink(o.label || T('列表'), function () {
        restoreOriginView = true;
        if (o.id) go('playlist', { id: o.id }); else go('playlists');
      });
    } else if (o.view === 'favorites' || o.view === 'search' || o.view === 'discover') {
      sep(); addLink(o.label, function () {
        if (o.view === 'search' && o.q) {
          // 走快照恢复，别重新搜一遍。
          restoreSearchOnRoute = true;
          go('search', { q: o.q, mode: o.mode || 'song' });
        } else {
          restoreOriginView = true;
          go(o.view);
        }
      });
    }
    sep();
    const cur = document.createElement('span');
    cur.className = 'path-now';
    cur.textContent = (S.current && S.current.title) || T('正在播放');
    nav.appendChild(cur);
    const back = document.createElement('button');
    back.type = 'button'; back.className = 'btn ghost path-back';
    back.id = 'btn-player-back';
    back.textContent = '← ' + T('返回上一级');
    back.title = T('回到进入播放页前的界面');
    back.addEventListener('click', returnToOrigin);
    nav.appendChild(back);
  }


  function parseHash() {
    const raw = (location.hash || '#/library').replace(/^#/, '');
    const qi = raw.indexOf('?');
    const path = (qi >= 0 ? raw.slice(0, qi) : raw).replace(/\//g, '');
    const params = new URLSearchParams(qi >= 0 ? raw.slice(qi + 1) : '');
    return { view: VIEWS.indexOf(path) >= 0 ? path : 'library', params: params };
  }

  // 曲库标题不再占一行：点顶部「曲库」浮出操作层（打开文件夹 / 重新扫描 / 识别未匹配）。
  function toggleLibActions(open) {
    const el = $('lib-actions');
    if (!el) return;
    const next = typeof open === 'boolean' ? open : el.hidden;
    el.hidden = !next;
  }

  function bindLibActions() {
    const panel = $('lib-actions');
    const tabs = $('tabs');
    if (!panel || !tabs) return;
    tabs.addEventListener('click', function (ev) {
      const a = ev.target.closest('a[data-tab="library"]');
      if (!a) return;
      if (S.view === 'library') {
        ev.preventDefault();
        toggleLibActions();
      } else {
        S.pendingLibActions = true;
      }
    });
    panel.addEventListener('click', function (ev) {
      if (ev.target.closest('.lib-actions-x') || ev.target.closest('.btn')) toggleLibActions(false);
    });
    document.addEventListener('click', function (ev) {
      if (panel.hidden) return;
      if (panel.contains(ev.target)) return;
      if (ev.target.closest('#tabs a[data-tab="library"]')) return;
      toggleLibActions(false);
    });
    document.addEventListener('keydown', function (ev) {
      if (ev.key === 'Escape') toggleLibActions(false);
    });
  }

  function show(view, opts) {
    opts = opts || {};
    if (VIEWS.indexOf(view) < 0) view = 'library';
    S.view = view;
    document.body.classList.toggle('view-discover', view === 'discover');
    document.body.classList.toggle('view-player', view === 'player');
    if (view !== 'player' && window.MPVF) window.MPVF.exit();
    if (view !== 'library') toggleLibActions(false);
    if (view === 'library' && S.pendingLibActions) {
      S.pendingLibActions = false;
      toggleLibActions(true);
    }
    VIEWS.forEach(function (v) {
      const el = $('view-' + v);
      if (el) el.hidden = (v !== view);
    });
    $$('#tabs a').forEach(function (a) {
      a.classList.toggle('is-on', a.dataset.tab === view);
    });
    renderMini();
    if (!opts.keepScroll) window.scrollTo(0, 0);
    if (view === 'settings') { renderSettings(); layoutSettingsMasonry(true); }
    if (!opts.keepViewState) {
      if (view === 'discover' && window.MPDiscover) window.MPDiscover.render();
      if (view === 'playlists' && window.MPList) window.MPList.render();
      if (view === 'favorites' && window.MPFav) window.MPFav.render();
      if (view === 'playlist' && window.MPList) {
        const id = new URLSearchParams((location.hash.split('?')[1] || '')).get('id');
        if (id) window.MPList.renderDetail(id);
      }
    }
    if (view === 'player') renderPlayerPath();
  }

  function go(view, params) {
    let h = '#/' + view;
    if (params) {
      const qs = new URLSearchParams(params).toString();
      if (qs) h += '?' + qs;
    }
    if (location.hash === h) { show(view); return; }
    location.hash = h;
  }

  window.addEventListener('hashchange', function () {
    const r = parseHash();
    if (r.view === 'search' && r.params.get('q')) {
      const q = r.params.get('q');
      const mode = r.params.get('mode') === 'lyric' ? 'lyric' : 'song';
      $('q').value = q;
      S.searchMode = mode;
      syncSegmented();
      syncSearchClear();
      hideSearchHistory();
      const snap = lastSearchSnapshot || readSearchSnap();
      if (snap && snap.q === q && snap.mode === mode) {
        // 同一个查询：原样恢复上次那批结果，别重新打接口换一批。
        const scroll = restoreSearchOnRoute && snap.scroll;
        restoreSearchOnRoute = false;
        applySearchSnap(snap);
        const sv = $('search-results');
        if (sv && scroll) requestAnimationFrame(function () { sv.scrollTop = scroll; });
      } else {
        restoreSearchOnRoute = false;
        runSearch(q);
      }
    }
    if (r.view === 'player' && r.params.get('play')) deepPlay(r.params);
    const keepViewState = restoreOriginView;
    restoreOriginView = false;
    show(r.view, { keepScroll: true, keepViewState: keepViewState });
  });

  /* ── 曲库 ─────────────────────────────────────────── */
  // 缓存进度圆环：24px 的 SVG，dasharray 按百分比收放
  function ringSVG(pct) {
    const p = Math.max(0, Math.min(100, pct || 0));
    const r = 9;
    const c = 2 * Math.PI * r;
    const off = c * (1 - p / 100);
    return '<svg class="ring" viewBox="0 0 24 24" width="22" height="22" aria-hidden="true">' +
      '<circle class="ring-bg" cx="12" cy="12" r="' + r + '"/>' +
      '<circle class="ring-fg" cx="12" cy="12" r="' + r +
      '" style="stroke-dasharray:' + c.toFixed(2) + ';stroke-dashoffset:' + off.toFixed(2) + '"/></svg>';
  }

  // 后台歌词缓存的进度角标：库页每 3 秒问一次，跑完闪一下结果就隐藏。
  let cacheDoneAt = 0;
  function refreshCacheChip(force) {
    if (S.view !== 'library' && S.view !== 'settings' && !force) return;
    api('/api/cache/status').then(function (d) {
      const chip = $('cache-chip');
      const p = d.progress || {};
      const hint = $('cache-hint');
      if (hint) {
        const pct = p.total ? Math.round((p.done / p.total) * 100) : 0;
        hint.textContent = d.enabled
          ? (T('待缓存 ') + d.pending + T(' 首，已缓存 ') + (d.withLyric || 0) + '/' + (d.audio || 0) +
            (p.total ? T('　本轮 ') + p.done + '/' + p.total + '（' + pct + '%）' : '') +
            (d.lrclib ? '' : T('（歌词库未启用）')))
          : T('自动缓存已关闭');
      }
      if (!chip) return;
      if (p.running) {
        const done = p.done || 0;
        const total = p.total || 0;
        const pct = total ? Math.round((done / total) * 100) : 0;
        chip.hidden = false;
        chip.classList.remove('is-done');
        chip.innerHTML = ringSVG(pct) +
          '<span class="cache-pct">' + pct + '%</span>' +
          T('<span>缓存歌词 ') + done + '/' + total + '</span>';
        chip.title = T('缓存歌词：') + done + ' / ' + total + '（' + pct + '%）' +
          T('，命中 ') + (p.hit || 0) + T('，未找到 ') + (p.miss || 0) + T('，跳过 ') + (p.skipped || 0);
        return;
      }
      if (p.finishedAt && p.total && Math.abs(p.finishedAt - cacheDoneAt) > 0) {
        cacheDoneAt = p.finishedAt;
        const pct = Math.round(((p.hit || 0) / p.total) * 100);
        chip.hidden = false;
        chip.classList.add('is-done');
        chip.innerHTML = ringSVG(100) +
          '<span class="cache-pct">' + pct + '%</span>' +
          T('<span>已缓存 ') + p.hit + '/' + p.total + T(' 首</span>');
        chip.title = T('本轮缓存完成：命中 ') + (p.hit || 0) + ' / ' + p.total + '（' + pct + '%）' +
          T('，未找到 ') + (p.miss || 0) + T('，跳过 ') + (p.skipped || 0);
        setTimeout(function () { chip.hidden = true; }, 4000);
        loadLibrary().catch(function () {});
        return;
      }
      chip.hidden = true;
    }).catch(function () {});
  }
  setInterval(function () { refreshCacheChip(false); }, 3000);

  // 曲库条目参与模糊匹配的字段：歌名、歌手、专辑、文件名、路径。
  function libFields(e) {
    return [e.title || e.name, e.artist, e.album, e.name, e.path];
  }

  // 清掉搜索：本地筛词与服务端 q 一起复位，回到完整曲库。
  function resetLibSearch() {
    S.localQ = '';
    S.q = '';
    const box = $('lib-q');
    if (box) box.value = '';
    $('q').value = '';
    loadLibrary().catch(function (e) { toastErr(e); });
  }

  // opts.more 为真时按当前已加载条数做 offset，把下一页追加到列表末尾。
  async function loadLibrary(opts) {
    opts = opts || {};
    const more = !!opts.more;
    // 切排序/筛选/搜索时作废旧请求，避免慢返回的旧分页混进新列表。
    if (!more) S.lib.loadingMore = false;
    const reqId = (S.lib.reqSeq = (S.lib.reqSeq || 0) + 1);
    const params = new URLSearchParams();
    if (S.q) params.set('q', S.q);
    if (S.filter === 'audio' || S.filter === 'video') params.set('kind', S.filter);
    if (['lyric', 'nolyric', 'pending', 'instrumental'].indexOf(S.filter) >= 0) params.set('filter', S.filter);
    // 默认让服务端把打不开的条目藏起来；用户在芯片上点了「显示」才带出来看。
    if (S.showMissing) params.set('missing', '1');
    params.set('sort', S.sort);
    params.set('limit', String(S.lib.pageSize));
    if (more) params.set('offset', String(S.lib.items.length));
    let data;
    try {
      data = await api('/api/library?' + params.toString());
    } catch (e) {
      if (reqId !== S.lib.reqSeq) return null;
      // 没令牌时不要一直停在「正在加载曲库…」：给一个明确的空状态 + 去填写的入口。
      if (e && e.auth) {
        S.lib.authErr = true;
        S.lib.loaded = true;
        S.lib.items = [];
        S.lib.total = 0;
        renderLibrary();
      }
      throw e;
    }
    if (reqId !== S.lib.reqSeq) return data;
    S.lib.authErr = false;
    const page = data.items || [];
    S.lib.items = more ? S.lib.items.concat(page) : page;
    S.lib.total = data.total || 0;
    // 后端已无下一页但 total 仍偏大时，停止哨兵，避免空页反复请求。
    if (more && !page.length) S.lib.total = S.lib.items.length;
    S.lib.loaded = true;
    S.lib.stats = data.stats || {};
    S.lib.unplayable = typeof data.unplayable === 'number'
      ? data.unplayable
      : (S.lib.stats.unplayable || 0);
    S.lib.roots = data.roots || [];
    S.lib.peers = data.peers || [];
    S.lib.swarm = data.swarm || S.lib.swarm || null;
    S.lib.chats = data.chats || S.lib.chats || {};
    if (data.watch) { S.lib.watch = data.watch; paintWatchChip(data.watch); }
    S.lib.loadingMore = false;
    if (more) appendLibraryItems(page);
    else renderLibrary();
    updateNavCounts();
    renderSettingsDirs();
    // 每次整页刷新后主动探一次「文件还在不在」：发现打不开的就提示是否清除。
    // 只在第一页做一次，翻页/切筛选不重复跑。
    if (!more && !S.probedMissing && canProbeMissing()) {
      S.probedMissing = true;
      setTimeout(function () { probeMissing(); }, 350);
    }
    return data;
  }

  // 曲库无限滚动：默认一页 20 条，接近底部时提前拉下一页。
  // 只追加 DOM，不整表重绘，避免滚动位置被重置。
  function loadMoreLibrary() {
    if (S.lib.loadingMore || S.lib.items.length >= S.lib.total) return;
    if (String(S.localQ || '').trim()) return; // 列表内筛选只筛已加载的条目
    S.lib.loadingMore = true;
    const sentinel = $('lib-sentinel');
    if (sentinel) sentinel.classList.add('is-loading');
    loadLibrary({ more: true }).catch(function (e) {
      S.lib.loadingMore = false;
      const s = $('lib-sentinel');
      if (s) s.classList.remove('is-loading');
      toastErr(e);
    });
  }

  function updateLibSentinel() {
    const list = $('lib-list');
    if (!list) return;
    let s = $('lib-sentinel');
    const need = !String(S.localQ || '').trim() && S.lib.items.length < S.lib.total;
    if (!need) { if (s) s.remove(); return; }
    if (!s) {
      s = document.createElement('div');
      s.id = 'lib-sentinel';
      s.className = 'lib-sentinel';
      // 每页只拉 11 首后，短屏/窗很宽时列表可能滚不动——给一个能点的「加载更多」，别让翻页卡死
      s.innerHTML = '<button class="btn ghost lib-more" type="button"></button>';
      const b = s.querySelector('.lib-more');
      if (b) {
        b.textContent = T('加载更多');
        b.addEventListener('click', function () { loadMoreLibrary(); });
      }
    }
    const more = s.querySelector('.lib-more');
    if (more) {
      const left = Math.max(0, (S.lib.total || 0) - S.lib.items.length);
      more.textContent = T('加载更多') + (left > 0 ? ' · ' + left + T(' 首') : '');
    }
    if (s.parentNode !== list) list.appendChild(s);
  }

  function appendLibraryItems(page) {
    const list = $('lib-list');
    if (!list) return;
    const frag = document.createDocumentFragment();
    for (const e of page) frag.appendChild(trackRow(e));
    const sentinel = $('lib-sentinel');
    if (sentinel) sentinel.classList.remove('is-loading');
    if (sentinel && sentinel.parentNode === list) list.insertBefore(frag, sentinel);
    else list.appendChild(frag);
    updateLibSentinel();
  }

  // 字体/布局稳定后再检查一次，避免 20 条刚好填满时误判成「已可滚动」。
  function scheduleMaybeFillLibrary() {
    requestAnimationFrame(function () {
      maybeFillLibrary();
      setTimeout(maybeFillLibrary, 220);
    });
  }

  // 首屏 20 条在宽屏上可能还填不满容器：继续补页，直到出现可滚动高度。
  function maybeFillLibrary() {
    if (S.view !== 'library' || S.lib.loadingMore) return;
    if (S.lib.items.length >= S.lib.total) return;
    if (String(S.localQ || '').trim()) return;
    const sc = $('lib-scroll');
    if (!sc) return;
    if (sc.scrollHeight <= sc.clientHeight + 8) loadMoreLibrary();
  }

  /* ── 无法播放的条目 ───────────────────────────────
     文件被删/挪走/没权限时，条目先在索引里打 missing 标记：
     只隐藏、不删除文件；点「清除」才把它从曲库索引里摘掉。
     文件回来（重新挂载、修好权限）会自动去掉标记，不用手工处理。 */
  // 探测缺失文件是写接口，游客/未登录时后端会 401；没必要在公开首页制造一条红色请求。
  function canProbeMissing() {
    if (S.token) return true;
    try {
      const st = window.MPAccount && window.MPAccount.status && window.MPAccount.status();
      return !!(st && st.user);
    } catch (e) { return false; }
  }

  async function probeMissing(opts) {
    opts = opts || {};
    if (!canProbeMissing()) return null;
    let data;
    try {
      data = await api('/api/library/probe', { method: 'POST' });
    } catch (e) {
      return null;
    }
    // 无法播放的条目只在后台标记并从列表隐藏，不再打扰用户。
    if (opts.reload !== false) loadLibrary().catch(function () {});
    return data;
  }



  // 播放态只改现有行的 class，不再整页重绘曲库。
  // 之前 player.on('load') 直接 renderLibrary()，曲库滚到几百条后每次点播放
  // 都要重建全部行（封面、按钮、事件、拖拽），点击后自然要卡一下。
  function paintPlayingRows() {
    const cur = S.current || {};
    const mediaId = cur.mediaId ? String(cur.mediaId) : '';
    const remoteKey = cur.key ? String(cur.key) : '';
    document.querySelectorAll('.track-row.is-playing').forEach(function (row) {
      row.classList.remove('is-playing');
    });
    document.querySelectorAll('.track-row').forEach(function (row) {
      const id = row.dataset.id || '';
      if (!id) return;
      if ((mediaId && id === mediaId) || (remoteKey && 'remote:' + id === remoteKey)) {
        row.classList.add('is-playing');
      }
    });
  }

  function renderLibrary() {
    const st = S.lib.stats || {};    const scanning = st.scanning;
    const pending = typeof st.pending === 'number'
      ? st.pending
      : Math.max(0, (st.audio || 0) - (st.withLyric || 0) - (st.noLyric || 0));
    const audioWithLyric = typeof st.audioWithLyric === 'number' ? st.audioWithLyric : (st.withLyric || 0);

    const setNum = function (id, v) {
      const el = $(id);
      if (el) el.textContent = scanning && !v ? '…' : String(v || 0);
    };
    setNum('st-total', st.total);
    setNum('st-audio', st.audio);
    setNum('st-lyric', audioWithLyric);
    setNum('st-pending', pending);

    syncFilters();
    renderSwarm();

    // 本地模糊筛选：只在已加载的这批条目上过滤，输入即出结果，不发请求。
    const all = S.lib.items;
    const items = fuzzyFilter(S.localQ, all, libFields);
    const localQ = String(S.localQ || '').trim();

    // 曲库头部只保留搜索上下文；条目数、媒体目录、无法播放数量都不再占据空间。
    const chipBits = [];
    if (localQ) chipBits.push('<span>' + T('当前列表内筛选') + '</span>');
    if (S.q) chipBits.push('<button class="chip is-on" id="lib-q-clear" type="button">' + T('全库搜索：') + esc(S.q) + ' ✕</button>');
    const chips = $('lib-chips');
    if (chips) {
      chips.innerHTML = chipBits.join('');
      chips.hidden = !chipBits.length;
    }
    const clearQ = $('lib-q-clear');
    if (clearQ) clearQ.addEventListener('click', function () { resetLibSearch(); });

    const list = $('lib-list');
    list.innerHTML = '';
    if (!items.length && S.lib.authErr) {
      $('lib-empty').hidden = false;
      $('lib-empty-title').textContent = T('曲库暂时无法读取');
      $('lib-empty-desc').textContent = T('服务暂时没有返回曲库，请稍后刷新重试。');
      return;
    }
    if (!items.length) {
      $('lib-empty').hidden = false;
      const querying = !!(S.q || localQ);
      $('lib-empty-title').textContent = querying ? T('没找到匹配的曲目') : T('曲库还是空的');
      $('lib-empty-desc').textContent = querying
        ? (S.q ? T('换个关键词，或者到「搜索」里找在线音源。') : T('这个列表里没有匹配的歌，清掉关键词再看全部。'))
        : T('在设置里添加媒体目录后会自动扫描；也可以点「打开本地文件夹」直接选一个目录。');
      return;
    }
    $('lib-empty').hidden = true;

    const frag = document.createDocumentFragment();
    for (const e of items) {
      frag.appendChild(trackRow(e));
    }
    list.appendChild(frag);

    updateLibSentinel();
    updateLibSentinel();
  }

  function lyricBadge(e) {
    if (e.noLyric) return '<span class="badge none">' + esc(T(e.noLyric)) + '</span>';
    if (!e.lyricSource) return T('<span class="badge none">待配词</span>');
    if (e.synced && e.cueCount) return T('<span class="badge lyric">同步 ') + e.cueCount + T(' 行</span>');
    if (e.lyricSource === 'sidecar' || e.lyricSource === 'tag') return T('<span class="badge lyric">本地词</span>');
    return T('<span class="badge remote">在线词</span>');
  }

  // 跨实例条目的状态标签：来源名 + 在线/离线
  function peerBadge(e) {
    if (!e.peer) return '';
    const off = e.peerOnline === false;
    const tip = off ? T('「') + esc(e.peer) + T('」当前离线，这首暂时放不了') : T('来自「') + esc(e.peer) + T('」，点播放会直接从那台机器取流');
    return '<span class="badge peer' + (off ? ' off' : '') + '" title="' + tip + '">' +
      (off ? '⚠ ' : '⇄ ') + esc(e.peer) + '</span>';
  }

  // 顶栏的在线人数：同一枚令牌下有几台在线、其中几台在共享。
  function renderSwarm() {
    const el = $('swarm-chip');
    if (!el) return;
    const w = S.lib.swarm;
    if (!w) { el.hidden = true; return; }
    const online = w.online || 1;
    const sharing = typeof w.sharing === 'number' ? w.sharing : 0;
    const nodes = w.nodes || [];
    if (online <= 1 && nodes.length <= 1) { el.hidden = true; return; }
    el.hidden = false;
    el.textContent = T('在线 ') + online + T(' 台') + ' · ' + sharing + T(' 台共享');
    el.classList.toggle('is-off', sharing <= 0);
    el.title = nodes.map(function (n) {
      return n.name + (n.self ? T('（本机）') : '') + ' · ' +
        (n.online ? (T('在线 ') + (n.count || 0) + T(' 首')) : T('离线')) +
        (n.discovered ? T(' · 别台转告') : '') +
        (n.shared ? '' : T(' · 未共享'));
    }).join('\n');
  }

  // 「N 首无法播放」芯片：默认隐藏这些条目，点开才显示（只标记，不删文件和条目）。


  function peerChips(list) {
    // v2.2.6：只显示手写配置的对端；本机自身与自动发现的节点不重复占一行。
    list = (list || []).filter(function (p) { return p.url && !p.self && !p.discovered; });
    if (!list.length) return '';
    return list.map(function (p) {
      const off = !p.online;
      const shared = p.shared !== false;
      const label = off
        ? T('对端 ') + esc(p.name) + T(' 离线')
        : T('对端 ') + esc(p.name) + T(' 在线 · ') + (p.count || 0) + T(' 首') + (shared ? '' : T(' · 未共享'));
      const tip = off ? T(p.error || T('连不上，列表里它的歌暂时放不了')) : ('v' + (p.version || '?'));
      return '<span class="chip peer-chip' + (off ? ' off' : '') + '" title="' + esc(tip) + '">' + label + '</span>';
    }).join('');
  }

  // 没有封面（或封面取不到）时的占位：用歌名首字/首字母，底色按标题散列出色相。
  function thumbPlaceholder(e) {
    const ph = document.createElement('div');
    ph.className = 'ph';
    const raw = (e.title || e.name || '').trim();
    ph.style.setProperty('--hue', String(hue(raw || e.id || '?')));
    ph.textContent = Array.from(raw)[0] ? Array.from(raw)[0].toUpperCase() : '♪';
    return ph;
  }

  // 全站统一图标（web/thumb.js）；万一分片没加载到，用本机占位兜底，样子相同。
  function thumbIcon(title, cover, seed) {
    if (window.MPThumb) return window.MPThumb.make({ title: title, cover: cover, seed: seed });
    const thumb = document.createElement('div');
    thumb.className = 'thumb';
    thumb.appendChild(thumbPlaceholder({ title: title, id: seed }));
    if (cover) {
      const img = document.createElement('img');
      img.loading = 'lazy';
      img.alt = '';
      img.src = cover;
      img.addEventListener('error', function () { img.remove(); }, { once: true });
      thumb.appendChild(img);
    }
    return thumb;
  }

  function trackRow(e) {
    const titleText = e.title || e.name || '';
    const ref = refFromEntry(e);
    const actions = [];
    if (window.MPFav) {
      const favOn = window.MPFav.isFav(e.id);
      actions.push({
        className: 'ico fav-ico' + (favOn ? ' is-on' : ''),
        label: T(favOn ? '取消收藏' : '收藏这首歌'),
        icon: window.MPFav.icons.heart,
        dataset: { favId: e.id },
        onClick: function () { window.MPFav.toggle(ref); }
      });
      // 本地曲库也走统一保存入口：服务端按媒体 ID 直接取文件。
      if (!e.missing) {
        actions.push({
          label: T('下载文件'),
          icon: window.MPFav.icons.download,
          onClick: function () { window.MPFav.download(ref); }
        });
      }
      actions.push({
        label: T('查看所在列表'),
        icon: window.MPFav.icons.list,
        onClick: function () { window.MPFav.openLists(ref); }
      });
    }

    const badges = (e.missing ? '<span class="badge warn">' + esc(T('文件不可达')) + '</span>' : '') +
      peerBadge(e) + lyricBadge(e) + chatRowBadge('id:' + e.id);

    return window.MPTrackRow.create({
      id: e.id,
      title: titleText,
      sub: [e.artist || T('未知歌手'), e.album,
        (e.sidecars && e.sidecars.length ? e.sidecars.length + T(' 个字幕/歌词文件') : '')],
      durationText: e.duration ? fmtTime(e.duration) : '',
      cover: e.hasCover ? withToken('/cover/' + encodeURIComponent(e.id)) : '',
      seed: e.id,
      kind: e.kind === 'video' ? T('视频') : (e.ext || '').replace('.', '').toUpperCase(),
      badgesHTML: badges,
      playing: !!(S.current && S.current.mediaId === e.id),
      missing: !!e.missing,
      remoteOffline: !!(e.peer && e.peerOnline === false),
      picked: S.picked.has(e.id),
      actions: actions,
      playLabel: T('播放 ') + titleText,
      onPlay: function () {
        if (e.missing) { toast(T('文件已不可访问，这条已标记为无法播放'), true); return; }
        playFromLibrary(e.id, undefined, true);
      },
      onPlayDblClick: function () {
        if (e.missing) { toast(T('文件已不可访问，这条已标记为无法播放'), true); return; }
        openPlayerForMediaId(e.id);
      },
      onClick: function (ev) {
        if (ev.detail > 1) return; // 第二击留给 dblclick 打开播放页
        // Ctrl/⌘ 点、Shift 点、以及「已经选了几首」之后的单击都算多选，
        // 免得选到一半手滑变回播放。
        if (ev.ctrlKey || ev.metaKey || ev.shiftKey || S.picked.size) {
          if (ev.shiftKey && S.pickAnchor) togglePickRange(S.pickAnchor, e.id, ev.shiftKey);
          else togglePick(e.id);
          if (!S.pickAnchor) S.pickAnchor = e.id;
          return;
        }
        if (e.missing) { toast(T('文件已不可访问，这条已标记为无法播放'), true); return; }
        playFromLibrary(e.id, undefined, true);
      },
      onDblClick: function (ev) {
        if (ev.target.closest('.track-side') || S.picked.size || ev.ctrlKey || ev.metaKey || ev.shiftKey) return;
        if (e.missing) { toast(T('文件已不可访问，这条已标记为无法播放'), true); return; }
        openPlayerForMediaId(e.id);
      },
      onContextMenu: function (ev) {
        ev.preventDefault();
        openTrackMenu(e.id);
      },
      draggable: true,
      onDragStart: function (ev) {
        const ids = S.picked.has(e.id) ? Array.from(S.picked) : [e.id];
        S.dragIds = ids;
        if (ev.dataTransfer) {
          ev.dataTransfer.effectAllowed = 'copy';
          try {
            ev.dataTransfer.setData('application/x-mplay-ids', JSON.stringify(ids));
            ev.dataTransfer.setData('text/plain', ids.join('\n'));
          } catch (err) { /* 老浏览器 */ }
        }
        ev.currentTarget.classList.add('is-dragging');
        if (window.MPList) window.MPList.showDock();
      },
      onDragEnd: function (ev) {
        ev.currentTarget.classList.remove('is-dragging');
        S.dragIds = [];
        if (window.MPList) window.MPList.hideDock();
      }
    });
  }

  // 把一条曲库条目 / 一条在线结果 / 当前播放项统一成「歌的引用」：
  // MPFav 只认这种形状（id/title/artist/album/duration/cover/stream/source）。
  function refFromEntry(e) {
    return {
      id: e.id, title: e.title || e.name || '', artist: e.artist || '', album: e.album || '',
      duration: e.duration || 0, cover: e.hasCover ? '/cover/' + encodeURIComponent(e.id) : '',
      source: e.peer ? 'peer' : 'library', mode: 'library', kind: e.kind, ext: e.ext || ''
    };
  }

  function refFromResult(r) {
    return {
      id: r.key || r.stream || '', title: r.title || '', artist: r.artist || '',
      album: r.album || '', duration: r.duration || 0, cover: r.cover || '',
      stream: r.stream || '', page: r.page || '', source: r.source || r.sourceName || '',
      sourceName: r.sourceName || '', mode: 'remote', kind: 'audio'
    };
  }

  function refFromItem(item) {
    if (!item) return null;
    if (item.mediaId) {
      return {
        id: item.mediaId, title: item.title || '', artist: item.artist || '', album: item.album || '',
        duration: item.duration || 0, cover: item.cover || '', source: 'library', mode: 'library', kind: item.kind, ext: item.ext || ''
      };
    }
    if (item.remoteKey) {
      return {
        id: item.remoteKey, title: item.title || '', artist: item.artist || '', album: item.album || '',
        duration: item.duration || 0, cover: item.cover || '', stream: item.rawStream || item.url || '',
        page: item.page || '', source: item.note || 'remote', sourceName: item.note || '',
        mode: 'remote', kind: 'audio'
      };
    }
    return null;
  }

  // 收藏页/列表里点开一首在线歌：不带队列，单独播。
  function playRef(ref) {
    const item = itemFromRef(ref);
    if (!item || !item.url) { toast(T('这条没有可播放地址')); return; }
    playItem(item, [item], 0);
  }

  function itemFromRef(ref) {
    const url = ref.mode === 'library'
      ? withToken('/media/' + encodeURIComponent(ref.id))
      : withToken(ref.stream || '');
    return {
      key: ref.mode === 'library' ? 'lib:' + ref.id : 'remote:' + ref.id,
      mediaId: ref.mode === 'library' ? ref.id : '',
      remoteKey: ref.mode === 'library' ? '' : ref.id,
      rawStream: ref.stream || '',
      page: ref.page || '',
      kind: ref.kind === 'video' ? 'video' : 'audio',
      url: url,
      title: ref.title || '', artist: ref.artist || '', album: ref.album || '',
      duration: ref.duration || 0,
      cover: ref.cover ? (ref.cover.indexOf('http') === 0 ? ref.cover : withToken(ref.cover)) : '',
      source: ref.mode === 'library' ? 'library' : 'remote',
      note: ref.sourceName || ref.source || ''
    };
  }

  function itemFromEntry(e) {
    return {
      key: 'lib:' + e.id,
      mediaId: e.id,
      kind: e.kind === 'video' ? 'video' : 'audio',
      url: withToken('/media/' + encodeURIComponent(e.id)),
      // 对端条目：直连（https 302）若失败，用这个地址让本机中转一次
      relayUrl: e.peer ? withToken('/media/' + encodeURIComponent(e.id) + '?relay=1') : '',
      title: e.title || e.name,
      artist: e.artist || '',
      album: e.album || '',
      duration: e.duration || 0,
      cover: e.hasCover ? withToken('/cover/' + encodeURIComponent(e.id)) : '',
      source: 'library',
      peer: e.peer || '',
      peerName: e.peer || ''
    };
  }

  function playFromLibrary(id, seekTo, keepView) {
    const items = S.lib.items;
    const idx = items.findIndex(function (x) { return x.id === id; });
    if (idx < 0) return;
    const hit = items[idx];
    if (hit.peer && hit.peerOnline === false) {
      toast(T('「') + hit.peer + T('」当前离线，这首在本地没有副本，等它上线再放'), true);
      return;
    }
    const queue = items.map(itemFromEntry);
    playItem(queue[idx], queue, idx, seekTo, { keepView: !!keepView });
  }

  // 双击列表行：若这首已经在 mini 条里，直接切播放页，不重新起播；
  // 否则按正常路径起播并进播放页。首击已经把队列/进度准备好，所以通常只走 go()。
  function openPlayerForMediaId(id) {
    if (S.current && S.current.mediaId === id) { openPlayerView(); return; }
    playFromLibrary(id, undefined, false);
  }

  /* ── 多选（v1.9.0）─────────────────────────────────
     拖拽 / 右键加列表都基于这份选择。Ctrl(⌘)/Shift 点选，普通单击仍直接播放；
     一旦有选中项，单击就变成切换选中，避免拖着拖着滑回播放页。 */
  function togglePick(id) {
    if (S.picked.has(id)) S.picked.delete(id); else S.picked.add(id);
    syncPick();
  }

  function togglePickRange(fromId, toId, additive) {
    const ids = S.lib.items.map(function (x) { return x.id; });
    const a = ids.indexOf(fromId), b = ids.indexOf(toId);
    if (a < 0 || b < 0) { togglePick(toId); return; }
    const lo = Math.min(a, b), hi = Math.max(a, b);
    if (!additive) S.picked.clear();
    for (let i = lo; i <= hi; i++) S.picked.add(ids[i]);
    syncPick();
  }

  function syncPick() {
    const bar = $('pick-bar');
    const n = S.picked.size;
    $$('#lib-list .track-row').forEach(function (row) {
      row.classList.toggle('is-picked', S.picked.has(row.dataset.id));
    });
    if (bar) bar.hidden = n === 0;
    document.body.classList.toggle('pick-on', n > 0);
    const cnt = $('pick-count');
    if (cnt) cnt.textContent = T('已选 ') + n + T(' 首');
  }

  function clearPick() {
    S.picked.clear();
    S.pickAnchor = '';
    syncPick();
  }

  function pickIDs() { return Array.from(S.picked); }

  /* ── 在听人数（v1.9.0）──────────────────────────────
     播放时每 15 秒报一次心跳，暂停/切歌立刻报停——人数是「现在正在听」的
     设备数，不是播放次数。统计范围是这台实例。 */
  let listenTimer = 0;
  let listenTrack = '';

  function paintListen(n) {
    const el = $('listen-chip');
    if (!el) return;
    if (!S.current) { el.hidden = true; return; }
    el.hidden = false;
    el.textContent = n > 0
      ? (n + T(' 人在听'))
      : T('暂时只有你');
    el.classList.toggle('is-solo', n <= 1);
  }

  function listenBeat(id, stop) {
    if (!id) return;
    api('/api/listen', { method: 'POST', body: { id: id, cid: S.listenCid, stop: !!stop } })
      .then(function (d) { paintListen(d.count); })
      .catch(function () {});
  }

  function listenStart(item) {
    const id = item && item.mediaId;
    if (!id) { listenStop(); paintListen(0); return; }
    if (listenTrack && listenTrack !== id) listenBeat(listenTrack, true);
    listenTrack = id;
    listenBeat(id, false);
    clearInterval(listenTimer);
    listenTimer = setInterval(function () { if (listenTrack) listenBeat(listenTrack, false); }, 15000);
  }

  // 播放页右下的 ❤️ / 下载 / 列表：状态跟着当前这首走。
  function syncTrackActions() {
    if (!window.MPFav) return;
    window.MPFav.paint();
    const ref = refFromItem(S.current);
    const dl = $('btn-download');
    if (dl) {
      // 本地/对端/在线都统一交给 MPFav.download；它会在服务端并行取源后弹出保存窗口。
      const can = !!ref;
      dl.hidden = !can;
      dl.disabled = !can;
    }
    const tl = $('btn-tracklists');
    if (tl) tl.disabled = !ref;
  }

  function listenStop() {
    clearInterval(listenTimer);
    listenTimer = 0;
    if (listenTrack) listenBeat(listenTrack, true);
  }

  /* 曲库自动监测状态：监听由后端常驻，前端只显示是否就绪。
     目录变化经 WebSocket 推到列表，不需要再手动点「重新扫描」。 */
  function paintWatchChip(w) {
    const el = $('watch-chip');
    if (!el) return;
    w = w || (S.lib && S.lib.watch) || (S.config && S.config.watch) || null;
    if (!w) { el.hidden = true; return; }
    el.hidden = false;
    el.classList.toggle('is-off', !w.enabled);
    if (w.enabled) {
      el.textContent = T('自动监测') + ' · ' + (Number(w.directories) || Number(w.roots) || 0) +
        ' ' + T('个目录');
      el.title = T('曲库目录有增删改时自动刷新列表；当前去抖 ') +
        (Number(w.debounceMs) || 900) + 'ms';
    } else {
      el.textContent = T('自动监测未就绪');
      el.title = T('媒体目录暂不可监听；点「重新扫描」可先拉一遍完整曲库');
    }
  }

  /* ── 同曲聊天状态（v2.2.3）──────────────────────────
     状态属于“当前正在听的这一首”，不是账号在线状态：点击才开启，
     15 秒心跳，服务端 60 秒无心跳自动过期。开启后打开聊天室，
     同一首歌的其他听众通过 WebSocket 立刻看到人数。 */
  function chatNormalize(s) {
    return String(s == null ? '' : s).trim().toLowerCase().replace(/\s+/g, ' ');
  }
  function chatKeyOf(item) {
    if (!item) return '';
    if (item.mediaId) return 'id:' + item.mediaId;
    const t = chatNormalize(item.title || item.name);
    if (!t) return '';
    return 't:' + t + '|' + chatNormalize(item.artist || '');
  }
  function chatCnId(item) {
    if (!item) return '';
    const raw = item.mediaId || item.title || item.name || item.key || '';
    return String(raw).trim();
  }
  function chatUrl(item) {
    return 'https://chat.51pwn.com/?cnId=' + encodeURIComponent(chatCnId(item)) +
      '&atRd=true&stChat=1';
  }
  function chatRowBadge(id) {
    const n = Number((S.lib.chats || {})[id] || 0);
    return '<span class="badge chat" data-chat-id="' + esc(id) + '"' +
      (n > 0 ? '' : ' hidden') + '>💬 ' + n + ' ' + T('人在聊') + '</span>';
  }
  function paintChatRows(track, count) {
    const chats = S.lib.chats || {};
    document.querySelectorAll('[data-chat-id]').forEach(function (el) {
      const id = el.getAttribute('data-chat-id');
      const n = (count >= 0 && id === track) ? count : Number(chats[id] || 0);
      el.hidden = n <= 0;
      el.textContent = n > 0 ? ('💬 ' + n + ' ' + T('人在聊')) : '';
    });
  }
  function paintChat() {
    const c = S.chat || {};
    const n = Number(c.count || 0);
    const chip = $('chat-chip'), txt = $('chat-chip-text'), off = $('chat-off');
    if (chip) {
      chip.hidden = !(c.on || n > 0);
      chip.classList.toggle('is-on', !!c.on);
    }
    if (txt) {
      txt.textContent = c.on
        ? (n > 1 ? ('💬 ' + T('聊天已开启') + ' · ' + n + ' ' + T('人在聊')) : ('💬 ' + T('聊天已开启')))
        : ('💬 ' + n + ' ' + T('人在聊'));
    }
    if (off) off.hidden = !c.on;
    const btn = $('btn-chat');
    if (btn) {
      btn.classList.toggle('is-on', !!c.on);
      btn.classList.toggle('has-chat', n > 0);
      btn.title = c.on ? T('聊天已开启，点击再打开聊天室') : T('开启聊天：同曲的听众会看到');
      btn.setAttribute('aria-label', btn.title);
    }
    const dot = $('chat-dot');
    if (dot) {
      dot.hidden = n <= 0;
      dot.textContent = n > 99 ? '99+' : String(n);
    }
  }
  function applyChatState(st, live) {
    if (!st || !st.trackId) return;
    const id = st.trackId, n = Number(st.count || 0);
    if (n > 0) S.lib.chats[id] = n;
    else delete S.lib.chats[id];
    paintChatRows(id, n);
    if (id !== S.chat.track) return;
    const before = Number(S.chat.count || 0);
    S.chat.count = n;
    paintChat();
    if (live && n > before && before === 0 && !S.chat.on && S.current) {
      const title = S.current.title || S.current.name || chatCnId(S.current);
      toast(T('有人开启了《') + title + T('》的聊天，点气泡加入'));
      try {
        if (window.MPPlay && window.MPPlay.blip) window.MPPlay.blip();
      } catch (e) {}
    }
  }
  function chatStatus(track) {
    if (!track) return Promise.resolve(null);
    return api('/api/chat?track=' + encodeURIComponent(track) +
      '&cid=' + encodeURIComponent(S.listenCid))
      .then(function (d) {
        if (!d || d.trackId !== S.chat.track) return d;
        S.chat.count = Number(d.count || 0);
        S.chat.self = !!d.self;
        if (d.self) {
          S.chat.on = true;
          startChatTimer();
        }
        paintChat();
        return d;
      }).catch(function () { return null; });
  }
  function chatSend(active, track) {
    const id = track || S.chat.track;
    if (!id) return Promise.resolve(null);
    return api('/api/chat', {
      method: 'POST',
      body: { trackId: id, cid: S.listenCid, active: !!active }
    }).then(function (d) {
      if (d && d.trackId === S.chat.track) {
        S.chat.count = Number(d.count || 0);
        S.chat.self = !!d.self;
        paintChat();
      }
      return d;
    });
  }
  function startChatTimer() {
    clearInterval(S.chat.timer);
    S.chat.timer = setInterval(function () {
      if (!S.chat.on || !S.chat.track) return;
      chatSend(true, S.chat.track).catch(function () {});
    }, 15000);
  }
  function chatStart() {
    if (!S.current || !S.chat.track) {
      toast(T('先播放一首歌，再开启聊天'), true);
      return;
    }
    // 必须在点击栈里同步开窗，否则会被浏览器当成弹窗拦截
    try { window.open(chatUrl(S.current), '_blank', 'noopener,noreferrer'); } catch (e) {}
    if (S.chat.on) {
      chatSend(true, S.chat.track).catch(function () {});
      return;
    }
    S.chat.on = true;
    paintChat();
    startChatTimer();
    chatSend(true, S.chat.track).then(function (d) {
      if (!d) return;
      toast(T('聊天已开启，同曲的听众会看到'));
    }).catch(function (e) {
      S.chat.on = false;
      clearInterval(S.chat.timer);
      S.chat.timer = 0;
      paintChat();
      toastErr(e);
    });
  }
  function chatStop() {
    if (!S.chat.on) return;
    const id = S.chat.track;
    S.chat.on = false;
    clearInterval(S.chat.timer);
    S.chat.timer = 0;
    paintChat();
    chatSend(false, id).catch(function () {});
    toast(T('已结束这首歌的聊天状态'));
  }
  function chatTrackChanged(item) {
    const key = chatKeyOf(item);
    if (!key) return;
    if (key === S.chat.track) {
      S.chat.count = Number((S.lib.chats || {})[key] || S.chat.count || 0);
      paintChat();
      return;
    }
    const old = S.chat.track;
    if (old && S.chat.on) chatSend(false, old).catch(function () {});
    clearInterval(S.chat.timer);
    S.chat.timer = 0;
    S.chat.track = key;
    S.chat.on = false;
    S.chat.self = false;
    S.chat.count = Number((S.lib.chats || {})[key] || 0);
    paintChat();
    chatStatus(key);
  }
  function chatUnload() {
    if (!S.chat || !S.chat.on || !S.chat.track) return;
    const headers = { 'Content-Type': 'application/json' };
    if (S.token) headers['X-Mplay-Token'] = S.token;
    try {
      fetch('/api/chat', {
        method: 'POST', keepalive: true, headers: headers,
        body: JSON.stringify({ trackId: '', cid: S.listenCid, active: false })
      });
    } catch (e) {}
    S.chat.on = false;
  }

  /* ── 输出设备（v3.4.29）────────────────────────────
     只有 Chromium 桌面版实现了 setSinkId，其他环境这段整块不出现。
     选择结果存在本机 localStorage（键 mplay.sinkId），下次打开自动套用。 */
  function sinkFill() {
    const sel = $('in-sink');
    const M = window.MPSink;
    if (!sel || !M || !M.ok()) return;
    const cur = M.current();
    M.list().then(function (devs) {
      const opts = ['<option value="">' + esc(T('跟随系统默认')) + '</option>'];
      devs.forEach(function (d) {
        opts.push('<option value="' + esc(d.id) + '">' + esc(d.label) + '</option>');
      });
      // 记住的设备当下没枚举到（耳机拔了）也要留一行，否则界面会假装回到了默认
      if (cur && !devs.some(function (d) { return d.id === cur; })) {
        opts.push('<option value="' + esc(cur) + '">' +
          esc(M.currentLabel() || T('已选设备（当前未连接）')) + '</option>');
      }
      sel.innerHTML = opts.join('');
      sel.value = cur;
      const hint = $('sink-hint');
      if (hint) {
        // Chromium 在没有 speaker-selection 权限时只会给出「默认设备」这一项，
        // 所以拿不到设备时要把「先点系统选择器授权」说清楚，别让用户对着空列表发呆。
        hint.textContent = (devs.anonymous || !devs.length)
          ? T('还没有设备权限：点下面「列出全部设备…」选一次，之后这里就会列出所有输出设备')
          : T('只影响本机播放；Safari / Firefox / 移动端没有这个 API，只能跟随系统默认。');
      }
    });
  }

  function bindSink() {
    const row = $('row-sink');
    const M = window.MPSink;
    if (!row || !M || !M.ok()) return;
    row.hidden = false;
    sinkFill();
    const sel = $('in-sink');
    if (sel) sel.addEventListener('change', function () {
      const v = this.value;
      const label = v && this.selectedOptions[0] ? this.selectedOptions[0].textContent : '';
      M.set(v, label).then(function () {
        toast(v ? T('输出设备：') + label : T('已切回系统默认输出'));
      }).catch(function (err) {
        if (err && err.name === 'NotAllowedError') {
          toastErr(new Error(T('缺少音频输出权限，请先点「系统选择器…」授权')));
        } else {
          toastErr(err);
        }
        sinkFill();
      });
    });
    const pick = $('btn-sink-pick');
    if (pick) pick.addEventListener('click', function () {
      M.pick().then(function (r) {
        if (Array.isArray(r)) { toastErr(new Error(T('这个浏览器没有系统选择器，请用上面的下拉框'))); return; }
        sinkFill();
        toast(T('输出设备：') + (r.label || ''));
      }).catch(function (err) {
        if (err && err.name !== 'NotAllowedError') toastErr(err);
      });
    });
    const rf = $('btn-sink-refresh');
    if (rf) rf.addEventListener('click', function () {
      sinkFill();
      toast(T('设备列表已刷新'));
    });
    M.onDeviceChange(sinkFill);
  }

  /* ── 音效（v1.9.0）─────────────────────────────────
     EQ / 空间音效 / 频谱样式都存在本机；改完立刻作用到当前播放。 */
  function applyAudioSettings() {
    if (!player.setEQ) return;
    player.setEQ(S.eq);
    player.setSpace(S.space);
    setVizStyle(S.vizStyle);
    player.setVizColor(S.vizColor);
  }

  /* ── 波形进度条（v2.2.0）─────────────────────────
     同源音源用 WebAudio 解码取峰值，画在进度条底下；跨域/过大直接跳过，
     不阻塞播放，也不参与任何写操作。 */
  const WAVE = { url: '', peaks: null, loading: false };

  function paintSeekWave() {
    const cv = $('seek-wave');
    if (!cv) return;
    const wrap = cv.parentElement;
    if (!wrap) return;
    const dpr = Math.min(2, window.devicePixelRatio || 1);
    const w = Math.max(1, Math.round(wrap.clientWidth));
    const h = Math.max(10, Math.round(wrap.clientHeight));
    if (cv.width !== Math.round(w * dpr) || cv.height !== Math.round(h * dpr)) {
      cv.width = Math.round(w * dpr);
      cv.height = Math.round(h * dpr);
    }
    const g = cv.getContext('2d');
    if (!g) return;
    g.setTransform(dpr, 0, 0, dpr, 0, 0);
    g.clearRect(0, 0, w, h);
    if (!WAVE.peaks || !WAVE.peaks.length) return;
    // 颜色不写死：拿主题的强调色和「与背景相对的文字色」。
    // 原先未播放段固定 rgba(255,255,255,0.22)，在晨雾白上等于白底白线，
    // 波形几乎消失；现在跟随 --accent-rgb / --ink-rgb，深浅主题都看得见。
    const cs = getComputedStyle(cv);
    const accent = (cs.getPropertyValue('--accent-rgb') || '255, 154, 77').trim();
    const ink = (cs.getPropertyValue('--ink-rgb') || '255, 255, 255').trim();
    const dur = (player.el && player.el.duration) || 0;
    const cur = (player.el && player.el.currentTime) || 0;
    const ratio = dur ? cur / dur : 0;
    const bw = w / WAVE.peaks.length;
    const mid = h / 2;
    for (let i = 0; i < WAVE.peaks.length; i++) {
      const p = WAVE.peaks[i];
      const bh = Math.max(2, p * (h - 4));
      const played = (i + 0.5) / WAVE.peaks.length <= ratio;
      g.fillStyle = played ? 'rgba(' + accent + ',0.95)' : 'rgba(' + ink + ',0.38)';
      g.fillRect(i * bw, mid - bh / 2, Math.max(1, bw - 1), bh);
    }
  }

  // 封面默认就是右下角小图，不再绑定点击放大，空白区域继续让给频谱拖拽。
  function bindSeekHint() {
    const wrap = document.querySelector('.seek-wrap');
    const hint = $('seek-hint');
    if (!wrap || !hint) return;
    const paint = function (ev) {
      const dur = (player.el && player.el.duration) || 0;
      if (!dur) { hint.hidden = true; return; }
      const box = wrap.getBoundingClientRect();
      const x = Math.max(0, Math.min(box.width, ev.clientX - box.left));
      hint.hidden = false;
      hint.textContent = fmtTime(x / Math.max(1, box.width) * dur);
      hint.style.left = x + 'px';
    };
    wrap.addEventListener('pointermove', paint);
    wrap.addEventListener('pointerdown', paint);
    wrap.addEventListener('pointerleave', function () { hint.hidden = true; });
  }

  async function loadSeekWave() {
    WAVE.peaks = null;
    paintSeekWave();
    const el = player.el;
    if (!el) return;
    const url = el.currentSrc || el.src || '';
    if (!url) return;
    if (WAVE.url === url && WAVE.peaks) { paintSeekWave(); return; }
    if (WAVE.loading) return;
    const abs = new URL(url, location.href);
    if (abs.origin !== location.origin) return;
    // 在线歌曲不做前端整首解码：波形只是装饰，为此再 fetch 一遍整首音频
    // 会和正在播放的 Range 流抢带宽、抢解码线程，点击后的卡顿主要来自这里。
    // 本地曲库仍然照常画波形；在线曲目直接留空进度条。
    if (S.current && S.current.source === 'remote') {
      WAVE.peaks = null;
      paintSeekWave();
      return;
    }
    WAVE.loading = true;
    WAVE.url = url;
    try {
      const res = await fetch(url, { credentials: 'same-origin' });
      if (!res.ok) throw new Error('http ' + res.status);
      const buf = await res.arrayBuffer();
      if (buf.byteLength > 60 * 1024 * 1024) throw new Error('too large');
      const AC = window.AudioContext || window.webkitAudioContext;
      if (!AC) throw new Error('no audio context');
      const ac = new AC();
      const audio = await ac.decodeAudioData(buf);
      const ch = audio.getChannelData(0);
      const n = 200;
      const step = Math.max(1, Math.floor(ch.length / n));
      const peaks = [];
      for (let i = 0; i < n; i++) {
        let peak = 0;
        const start = i * step;
        const end = Math.min(ch.length, start + step);
        for (let j = start; j < end; j += 8) {
          const v = Math.abs(ch[j]);
          if (v > peak) peak = v;
        }
        peaks.push(peak);
      }
      const max = peaks.reduce(function (a, b) { return Math.max(a, b); }, 0) || 1;
      WAVE.peaks = peaks.map(function (p) { return Math.min(1, p / max); });
      ac.close && ac.close();
      paintSeekWave();
    } catch (e) {
      WAVE.peaks = null;
    } finally {
      WAVE.loading = false;
    }
  }

  function paintEQ() {
    ['low', 'mid', 'high'].forEach(function (k) {
      const v = Number(S.eq[k]) || 0;
      const r = $('eq-' + k);
      const n = $('eq-' + k + '-num');
      if (r) { r.value = String(v); r.style.setProperty('--p', ((v + 12) / 24 * 100) + '%'); }
      if (n && String(n.value) !== String(v)) n.value = String(v);
    });
  }

  function setEQBand(k, v) {
    let n = Math.max(-12, Math.min(12, Number(v) || 0));
    n = Math.round(n * 2) / 2;
    S.eq = Object.assign({ low: 0, mid: 0, high: 0 }, S.eq, { [k]: n });
    LS.set('eq', S.eq);
    paintEQ();
    player.setEQ(S.eq);
  }

  /* ── 预加载（v3.4.37）───────────────────────────────
     目标：切歌不要卡。一直提前备好两首——
       1) 当前列表里「顺序播放的下一首」（列表循环回到队首也算）
       2) 当前列表里「我听得最多的一首」，如果当前这首本身就是最多，就取第二多的
     备法是主动把文件读成 Blob：真正开播时直接把 src 换成 blob: 地址，
     不用等网络、不用等服务端转码；超过 16MB 的大文件（无损、视频）不读 Blob，
     退回隐藏的 <audio preload="auto">，让浏览器先把头部缓冲下来。
     两首都失败也不影响播放，只是回到原来的按需加载。 */
  const PRE = (function () {
    const MAX_BLOB = 16 * 1024 * 1024;   // 只对小文件整段读，避免吃内存
    const MAX_KEEP = 3;                  // 最多留几个 blob
    const TTL = 20 * 60 * 1000;
    const slots = { seq: null, hot: null };
    const blobs = new Map();             // key -> {url, size, at, use}
    let plays = Object.create(null);
    let playsSig = '';
    let playsAt = 0;

    function keyOf(item) {
      if (!item) return '';
      return item.mediaId ? 'm:' + item.mediaId : (item.remoteKey || item.key || item.url || '');
    }

    function mkEl() {
      const el = document.createElement('audio');
      el.preload = 'auto';
      el.muted = true;
      el.setAttribute('aria-hidden', 'true');
      el.style.cssText = 'position:fixed;left:-9999px;top:0;width:1px;height:1px;opacity:0;pointer-events:none';
      document.body.appendChild(el);
      return el;
    }

    function totalOf(range) {
      // Content-Range: bytes 0-123/4567
      if (!range) return 0;
      const m = /\/(\d+)\s*$/.exec(range);
      return m ? Number(m[1]) || 0 : 0;
    }

    function trim() {
      const now = Date.now();
      for (const [k, v] of blobs) {
        if (now - v.at > TTL) { blobs.delete(k); try { URL.revokeObjectURL(v.url); } catch (e) {} }
      }
      while (blobs.size > MAX_KEEP) {
        let victim = null;
        for (const [k, v] of blobs) {
          if (now - (v.use || 0) < 10 * 60 * 1000) continue;   // 正在播的先留着
          if (!victim || v.at < victim[1].at) victim = [k, v];
        }
        if (!victim) break;
        blobs.delete(victim[0]);
        try { URL.revokeObjectURL(victim[1].url); } catch (e) {}
      }
    }

    function putBlob(key, blob) {
      const old = blobs.get(key);
      if (old) { try { URL.revokeObjectURL(old.url); } catch (e) {} }
      let url = '';
      try { url = URL.createObjectURL(blob); } catch (e) { return; }
      blobs.set(key, { url: url, size: blob.size, at: Date.now(), use: 0 });
      trim();
    }

    function releaseSlot(name) {
      const slot = slots[name];
      if (!slot) return;
      if (slot.ctl) { try { slot.ctl.abort(); } catch (e) {} }
      if (slot.el) {
        try { slot.el.removeAttribute('src'); slot.el.load(); } catch (e) {}
      }
      slots[name] = null;
    }

    function preload(item, name) {
      const key = keyOf(item);
      if (!key || !item.url) { releaseSlot(name); return; }
      const cur = slots[name];
      if (cur && cur.key === key) return;         // 已经是它了
      releaseSlot(name);
      const slot = { key: key, item: item, el: null, ctl: null };
      slots[name] = slot;
      // 已经有现成 blob：直接命中，不用再请隐藏元素
      if (blobs.has(key)) return;
      if (/^(blob:|data:)/.test(item.url)) return;
      const ctl = (typeof AbortController === 'function') ? new AbortController() : null;
      slot.ctl = ctl;
      const opts = { credentials: 'same-origin', headers: { Range: 'bytes=0-' + (MAX_BLOB - 1) } };
      if (ctl) opts.signal = ctl.signal;
      fetch(item.url, opts).then(function (res) {
        if (!res.ok) throw new Error('http ' + res.status);
        const total = totalOf(res.headers.get('Content-Range'));
        if (total && total > MAX_BLOB) throw new Error('too big');
        return res.blob();
      }).then(function (b) {
        if (b.size > MAX_BLOB) throw new Error('too big');
        if (slots[name] !== slot || slot.key !== key) return;   // 期间已经换歌
        putBlob(key, b);
      }).catch(function (e) {
        if (e && e.name === 'AbortError') return;
        // 大文件、跨域不许读、服务端不支持 Range：退回元素预缓冲
        if (slots[name] !== slot) return;
        try {
          if (!slot.el) slot.el = mkEl();
          if (slot.el.getAttribute('src') !== item.url) {
            slot.el.src = item.url;
            slot.el.load();
          }
        } catch (err) { /* 预加载失败不该影响播放 */ }
      });
    }

    // 次数表按队列签名缓存 60 秒：拖列表、切歌都别反复打接口
    function loadPlays(queue) {
      const ids = [];
      const seen = Object.create(null);
      for (let i = 0; i < queue.length && ids.length < 800; i++) {
        const mid = queue[i] && queue[i].mediaId;
        if (!mid || seen[mid]) continue;
        seen[mid] = 1;
        ids.push(mid);
      }
      if (!ids.length) return;
      const sig = ids.length + '|' + ids[0] + '|' + ids[ids.length - 1];
      const now = Date.now();
      if (sig === playsSig && now - playsAt < 60000) return;
      playsSig = sig;
      playsAt = now;
      api('/api/stats/plays', { method: 'POST', body: { ids: ids } }).then(function (d) {
        plays = (d && d.plays) || Object.create(null);
        planHot();
      }).catch(function () { /* 老版本服务端没有这个接口就安静跳过 */ });
    }

    function planHot() {
      const queue = S.queue || [];
      if (!queue.length || !S.current) return;
      const curKey = keyOf(S.current);
      const seq = slots.seq && slots.seq.item ? keyOf(slots.seq.item) : '';
      let best = null, bestN = 0, second = null, secondN = 0;
      for (let i = 0; i < queue.length; i++) {
        const it = queue[i];
        if (!it || !it.mediaId) continue;
        const k = keyOf(it);
        if (k === curKey) continue;          // 当前这首不用预加载
        const n = plays[it.mediaId] || 0;
        if (!n) continue;
        if (n > bestN) { second = best; secondN = bestN; best = it; bestN = n; }
        else if (n > secondN) { second = it; secondN = n; }
      }
      // 最多的一首如果正好就是「下一首」，就让位给第二多的，别重复备同一首
      let pick = best;
      if (pick && keyOf(pick) === seq) pick = second;
      preload(pick || null, 'hot');
    }

    function plan() {
      const queue = S.queue || [];
      if (!queue.length || !S.current) return;
      const i = S.qi >= 0 ? S.qi : 0;
      let seqItem = null;
      if (queue.length > 1 && !(S.repeat === 'off' && i >= queue.length - 1)) {
        seqItem = queue[(i + 1) % queue.length];
      }
      if (seqItem && keyOf(seqItem) === keyOf(S.current)) seqItem = null;
      preload(seqItem, 'seq');
      loadPlays(queue);
      planHot();
    }

    // 开播前问一句「这首备好了吗」：有 blob 就换成它，播放端一字节都不用等
    function consume(item) {
      const key = keyOf(item);
      if (!key) return '';
      const v = blobs.get(key);
      if (!v) return '';
      v.use = Date.now();
      return v.url;
    }

    function state() {
      const out = { seq: null, hot: null, blobs: [], plays: 0 };
      ['seq', 'hot'].forEach(function (n) {
        const s = slots[n];
        if (s) out[n] = { id: s.item.mediaId || s.key, title: s.item.title || '', buffered: !!(s.el && s.el.readyState >= 2) };
      });
      for (const [k, v] of blobs) out.blobs.push({ key: k, size: v.size });
      out.plays = Object.keys(plays).length;
      return out;
    }

    return { plan: plan, consume: consume, state: state };
  })();
  window.MPPRE = PRE;

  /* ── 播放 ─────────────────────────────────────────── */
  // opts.keepView：从最小化条切歌时不要跳回播放页（在曲库/搜索页继续待着）
  // v3.5.0 听歌榜：每次开始播放上报一次。播放页内 seek/切音轨不会走这里，
  // 所以不会把同一首刷成几十次；失败静默，统计不能影响播放。
  let lastPlayKey = '';
  let lastPlayAt = 0;
  function reportPlay(item) {
    if (!item) return;
    const key = item.mediaId ? 'media:' + item.mediaId : (item.remoteKey || item.key || '');
    const title = item.title || '';
    if (!title) return;
    const now = Date.now();
    if (key === lastPlayKey && now - lastPlayAt < 15000) return;
    lastPlayKey = key;
    lastPlayAt = now;
    api('/api/stats/play', {
      method: 'POST',
      body: { key: key, title: title, artist: item.artist || '', source: item.source || '' }
    }).catch(function () { /* 统计失败无所谓 */ });
  }

  function playItem(item, queue, index, seekTo, opts) {
    S.queue = queue || [item];
    S.qi = typeof index === 'number' ? index : 0;
    S.current = item;
    S.blockedShown = false;

    // 先把媒体请求发出去，再做标题/封面/收藏状态这些界面工作。
    // 这两步顺序反过来时，封面解码、收藏面板刷新会先占住主线程，
    // 用户听到的「点了没反应」其实是音频要到这些工作之后才开始请求。
    if (!(opts && opts.handoff)) {
      // 预加载命中：直接放本地 blob，切歌不再等网络/转码
      const pre = PRE.consume(item);
      player.load(pre ? Object.assign({}, item, { url: pre, preloaded: true }) : item, true);
      setTimeout(loadSeekWave, 300);
    } else {
      player.item = item;
      player.isVideo = item.kind === 'video';
      setTimeout(loadSeekWave, 300);
    }

    const stage = $('stage');
    stage.classList.toggle('is-video', item.kind === 'video');
    stage.classList.toggle('is-audio', item.kind !== 'video');
    $('art').hidden = item.kind === 'video';
    $('subtitle-overlay').hidden = true;
    $('stage-msg').hidden = true;

    $('art-title').textContent = item.title || '';
    $('art-artist').textContent = [item.artist, item.album].filter(Boolean).join(' · ');
    syncTrackActions();
    renderArtCover(item);
    $('art-glow').style.backgroundImage = item.cover ? 'url("' + item.cover.replace(/"/g, '%22') + '")' : '';

    player.setVolume(player._volume);
    player.setRate(player._rate);
    applyAudioSettings();
    reportPlay(item);
    listenStart(item);
    chatTrackChanged(item);

    $('lyric-source').textContent = T('歌词');
    $('lyric-count').textContent = '';
    LV.empty(T('正在找歌词…'), item.kind === 'video' ? T('先找同名 .srt/.vtt，再按片名检索字幕库') : T('先找同名 .lrc，再按歌名/歌手去歌词库匹配'));
    S.nowText = '';
    S.nowTrans = '';
    S.lyricMsg = item.kind === 'video' ? '' : T('正在找歌词…');
    if (item.kind === 'video') {
      const nb = $('now-lyric');
      if (nb) nb.hidden = true;
    } else {
      setNowLyric(T('正在找歌词…'), '', 'is-tip');
    }

    loadLyricFor(item, false, 0);
    renderBadges(item, null, '');
    renderMini();
    if (!(opts && opts.keepView)) {
      if (S.view !== 'player') {
        S.origin = captureOrigin();
        go('player');
      } else {
        show('player');
        renderPlayerPath();
      }
      window.scrollTo(0, 0);
    } else if (S.view === 'player') {
      // keepView（自动下一首 / 无缝交接 / 迷你条切歌）原本整段跳过，
      // 结果播放页的面包屑还停在上一首的标题上 —— 只要还在播放页就重绘一次。
      renderPlayerPath();
    }
    if (typeof seekTo === 'number' && seekTo > 0) {
      const el = player.el;
      const apply = function () { player.seekTo(seekTo); };
      if (el && el.readyState >= 1) setTimeout(apply, 80);
      else if (el) el.addEventListener('loadedmetadata', apply, { once: true });
    }
    LS.set('last', item.key);
    saveSession(true);
    // 队列/当前曲目都就位了，重新排两首预加载（顺序下一首 + 列表里最常听的）
    PRE.plan();
  }

  /* ── 断点续播（v2.2.1）────────────────────────────
     队列存成轻量 ref（library 只存 id，remote 存直链），刷新后重建；
     进度每 3 秒落一次，pagehide 再补一刀，避免只丢最后几秒。 */
  let sessionSaveAt = 0;

  function saveSession(force) {
    if (!S.current) return;
    const cur = refFromItem(S.current);
    if (!cur) return;
    const queue = [];
    let qi = 0;
    // 当前曲目未必在队首：超长列表从当前曲目前 100 首开始截取，
    // 保证恢复后前后切歌都还在，且当前曲目一定被保存。
    const start = S.qi >= 400 ? Math.max(0, S.qi - 100) : 0;
    for (let i = start; i < S.queue.length; i++) {
      const r = refFromItem(S.queue[i]);
      if (!r) continue;
      if (i === S.qi) qi = queue.length;
      queue.push(r);
      if (queue.length >= 400) break;
    }
    if (!queue.length) return;
    const now = Date.now();
    if (!force && now - sessionSaveAt < 3000) return;
    sessionSaveAt = now;
    const t = (player.el && player.el.currentTime) || 0;
    LS.set('session', {
      v: 1, at: now, view: S.view, origin: S.origin, queue: queue, qi: qi,
      time: t > 0 ? t : 0,
      repeat: S.repeat
    });
  }

  function restoreSession() {
    const s = LS.get('session', null);
    if (!s || !s.queue || !s.queue.length) return false;
    if (s.at && Date.now() - s.at > 30 * 24 * 3600 * 1000) return false;
    const queue = s.queue.map(function (r) {
      try { return itemFromRef(r); } catch (e) { return null; }
    }).filter(Boolean);
    if (!queue.length) return false;
    if (s.origin && s.origin.view) S.origin = s.origin;
    const qi = Math.max(0, Math.min(queue.length - 1, Number(s.qi) || 0));
    if (s.repeat === 'one' || s.repeat === 'all' || s.repeat === 'off') S.repeat = s.repeat;
    const at = Number(s.time) || 0;
    playItem(queue[qi], queue, qi, at > 0 ? at : undefined, { keepView: true });
    // 刷新后先 show('player') 再恢复会话；此时 S.origin / S.current 才就位，重绘来源路径，
    // 否则会退回默认的「曲库 › 正在播放」。
    if (S.view === 'player') renderPlayerPath();
    toast(T('已恢复上次播放') + (at > 1 ? T('，从 ') + fmtTime(at) + T(' 继续') : ''));
    if (at > 1) {
      setTimeout(function () {
        if (Math.abs((player.el.currentTime || 0) - at) > 2) player.seekTo(at);
      }, 1500);
    }
    return true;
  }

  function renderArtCover(item) {
    const inner = $('art-inner');
    inner.innerHTML = '';
    if (item.cover) {
      const img = document.createElement('img');
      img.alt = '';
      img.draggable = false;
      img.src = item.cover;
      img.addEventListener('error', function () {
        inner.innerHTML = '<div class="art-letter">' + esc((item.title || '♪').charAt(0)) + '</div>';
      });
      inner.appendChild(img);
    } else {
      const letter = document.createElement('div');
      letter.className = 'art-letter';
      letter.textContent = (item.title || '♪').trim().charAt(0).toUpperCase() || '♪';
      inner.appendChild(letter);
    }
  }

  function renderBadges(item, doc, source) {
    const box = $('stage-badges');
    box.innerHTML = '';
    const add = function (text, cls) {
      const b = document.createElement('span');
      b.className = 'badge ' + (cls || '');
      b.textContent = text;
      box.appendChild(b);
    };
    if (item.kind === 'video') add(T('视频'));
    else add((item.source === 'library' ? T('本地') : T('在线')));
    if (doc && doc.cues && doc.cues.length) {
      add(sourceName(source) + ' · ' + doc.cues.length + T(' 行'), doc.synced ? 'lyric' : '');
    }
    if (item.preview) add(T('试听'), 'remote');
    if (item.note) add(item.note);
  }

  function sourceName(src) {
    const map = {
      sidecar: T('同名词幕'),
      tag: T('文件内嵌'),
      cache: T('本地缓存'),
      lrclib: 'LRCLIB',
      kugou: T('酷狗'),
      netease: T('网易云'),
      gequbao: T('歌曲宝'),
      opensubtitles: T('字幕库'),
      manual: T('手动导入'),
      remote: T('在线歌词'),
      file: T('本地文件')
    };
    return map[src] || (src ? src : T('歌词'));
  }

  async function loadLyricFor(item, force, pick) {
    try {
      $('btn-lyric-refetch').disabled = true;
      S.lyricKind = 'loading';
      S.lyricMsg = T('正在找歌词…');
      setNowLyric('', '', 'is-tip');
      let data;
      if (item.mediaId) {
        const p = [];
        if (force) p.push('force=1');
        if (pick) p.push('pick=' + pick);
        data = await api('/api/lyric/' + encodeURIComponent(item.mediaId) + (p.length ? '?' + p.join('&') : ''));
      } else if (item.lyricText) {
        data = { ok: true, source: 'file', doc: L.parseAuto(item.lyricText, item.lyricExt) };
      } else {
        const q = new URLSearchParams();
        q.set('track', item.title || '');
        q.set('artist', item.artist || '');
        if (item.album) q.set('album', item.album);
        if (item.duration) q.set('duration', String(Math.round(item.duration)));
        if (pick) q.set('pick', String(pick));
        data = await api('/api/remote/lyric?' + q.toString());
      }
      applyLyric(data, item);
    } catch (e) {
      S.lyricKind = 'none';
      S.lyricMsg = T('没有歌词');
      LV.empty(T('没找到歌词'), e && e.payload && e.payload.hint ? e.payload.hint : (e.message || ''));
      $('lyric-source').textContent = T('无歌词');
      $('lyric-count').textContent = '';
      renderBadges(item, null, '');
      if (e && e.auth) toastErr(e);
    } finally {
      $('btn-lyric-refetch').disabled = false;
    }
  }

  function applyLyric(data, item) {
    const doc = (data && data.doc) || null;
    if (doc && doc.instrumental) {
      // 歌词库确认是纯音乐：不再显示「没找到歌词」，直接说清楚，也别让人反复点重试
      S.doc = null;
      S.lyricKind = 'instrumental';
      S.lyricMsg = T('无歌词，纯音乐');
      const note = doc.note || T('无歌词，纯音乐');
      LV.empty(note, T('这首歌没有歌词（纯音乐）。需要的话可以点「导入」自己放一份 .lrc。'));
      $('lyric-source').textContent = note;
      $('lyric-count').textContent = '';
      renderBadges(item, null, '');
      return;
    }
    if (!doc || !doc.cues || !doc.cues.length) {
      S.doc = null;
      S.lyricKind = 'none';
      S.lyricMsg = T('没有歌词');
      LV.empty(T('没找到歌词'), T('可以点「导入」放一份 .lrc/.srt，或点「选择」手动挑一份在线歌词。'));
      $('lyric-source').textContent = T('无歌词');
      $('lyric-count').textContent = '';
      renderBadges(item, null, '');
      return;
    }
    S.doc = doc;
    S.lyricKind = 'ok';
    S.lyricMsg = '';
    LV.setOffset(LV.offset);
    LV.setDoc(doc);
    const synced = doc.synced && doc.cues.some(function (c) { return c.s > 0; });
    const src = (data && data.source) || doc.source || 'remote';
    $('lyric-source').textContent = sourceName(src) + (synced ? T(' · 同步') : T(' · 文本'));
    $('lyric-count').textContent = doc.cues.length + T(' 行');
    renderBadges(item, doc, src);
    const t = player.el.currentTime || 0;
    LV.tick(t, true);
    paintMiniLyric();

    if (item.kind === 'video') {
      const hasTime = doc.cues.some(function (c) { return isFinite(c.s) && c.s > 0; });
      $('subtitle-overlay').hidden = !hasTime;
    }
  }

  // 音效参数的唯一写入点：面板与设置页都走这里，保证两处不各存一份。
  function saveFx(fx) {
    S.fx = Object.assign({}, FX_DEFAULTS, fx || {});
    LS.set('fx', S.fx);
    player.setFx(S.fx);
    if (typeof renderFxSettings === 'function') renderFxSettings();
  }
  function saveEQ(eq) {
    S.eq = { low: Number(eq.low) || 0, mid: Number(eq.mid) || 0, high: Number(eq.high) || 0 };
    LS.set('eq', S.eq);
    player.setEQ(S.eq);
    paintEQ();
  }
  function saveSpace(name) {
    S.space = window.MPPlay.SPACES[name] ? name : 'off';
    LS.set('space', S.space);
    player.setSpace(S.space);
    if ($('in-space')) $('in-space').value = S.space;
  }
  /* iframe 型插件自己吃指针事件，双击到不了父文档；盖一层透明命中区把双击接回来。
     只在真有 iframe 时出现，canvas / video 插件不受影响。
     放在顶层：setVizStyle 和 connectEvents 都要用，塞进 connectEvents 会让前面的调用
     拿到 ReferenceError（Safari 上表现为 Unhandled Promise Rejection，初始化直接断掉）。 */
  function syncVizHit() {
    const viz = $('viz'), hit = $('viz-hit');
    if (!viz || !hit) return;
    const on = !!viz.querySelector('iframe');
    hit.hidden = !on;
  }

  function setVizStyle(style) {
    const wanted = (VIZ && VIZ.has(style)) ? style : (VIZ ? VIZ.defaultId : 'neon');
    const seq = ++vizSeq;
    const seed = vizBoot || ensureVizController();
    const ready = seed.then(function () {
      return (VIZ && VIZ.ensure) ? VIZ.ensure(wanted) : null;
    });
    return ready.catch(function () { return null; }).then(function () {
      if (seq !== vizSeq) return null;
      const actual = player.setVizStyle(wanted) || wanted;
      S.vizStyle = actual;
      LS.set('vizStyle', actual);
      if ($('in-viz')) $('in-viz').value = actual;
      if ($('fx-viz')) $('fx-viz').value = actual;
      updateVizIcon();
      syncVizHit();
      renderVizParams();
      return actual;
    }).catch(function () {
      // 界面收尾（命中区/参数面板）出错不能把整条频谱初始化链带崩：
      // Safari 上未处理的 rejection 会直接冒到控制台，表现为「脚本错误」。
      return null;
    });
  }
  // 每个频谱插件可以声明自己的参数（MPViz.params），这里按 schema 生成控件。
  // 值存在 localStorage（MPViz.setParams），改完立刻转发给正在跑的渲染器。
  /* 频谱参数：就挂在「频谱样式」选择器下面，永远只显示当前选中插件自己的参数。
     插件在 MPViz.register({...}) 里声明 params，这里按 schema 生成控件；没有声明就明确说
     「该插件没有可调参数」，而不是把整块藏起来让人以为坏了。 */
  function renderVizParams() {
    const box = $('viz-params');
    if (!box || !VIZ || !VIZ.params) return;
    const id = VIZ.resolve(S.vizStyle) ? VIZ.resolve(S.vizStyle).id : (S.vizStyle || VIZ.defaultId);
    let defs = [];
    try { defs = VIZ.params(id) || []; } catch (e) { defs = []; }
    const meta = VIZ.get ? VIZ.get(id) : null;
    const name = meta ? vizLabel(meta) : id;
    box.innerHTML = '';
    box.hidden = false;

    const head = document.createElement('div');
    head.className = 'viz-params-head';
    head.innerHTML = '<b></b><span class="tiny"></span>';
    head.querySelector('b').textContent = name + T(' 的参数');
    head.querySelector('span').textContent = defs.length
      ? (defs.length + T(' 项，改完立即生效'))
      : T('这个插件没有可调参数');
    box.appendChild(head);

    // 缩略图缺失时它就是唯一的补救入口，所以放这儿、永远可见。
    const foot = document.createElement('div');
    foot.className = 'viz-shot-row';
    const shotBtn = document.createElement('button');
    shotBtn.type = 'button';
    shotBtn.className = 'mini-btn ghost';
    shotBtn.textContent = T('重新截缩略图');
    const shotTip = document.createElement('span');
    shotTip.className = 'tiny';
    shotTip.textContent = T('在播放页让这个频谱跑起来时点一下，取当前帧当预览图');
    shotBtn.addEventListener('click', function () {
      const ok = window.MPVS && window.MPVS.capture ? window.MPVS.capture(true) : false;
      if (!ok) toast(T('现在截不到画面：先到播放页让这个频谱跑起来'), true);
    });
    foot.appendChild(shotBtn);
    foot.appendChild(shotTip);
    box.appendChild(foot);

    if (!defs.length) {
      const p = document.createElement('p');
      p.className = 'tiny viz-params-empty';
      p.textContent = T('换一个频谱样式，这里就换成它自己的参数。');
      box.appendChild(p);
      return;
    }

    const vals = VIZ.paramValues(id);

    defs.forEach(function (d) {
      const row = document.createElement('div');
      row.className = 'field-row';
      const label = document.createElement('label');
      const uid = 'vizp-' + d.key;
      label.setAttribute('for', uid);
      label.textContent = T(d.label);
      row.appendChild(label);

      const apply = function (v) {
        const next = VIZ.setParams(id, (function () { const o = {}; o[d.key] = v; return o; })());
        if (player && player.setVizParams) player.setVizParams(id, next);
      };

      if (d.type === 'dir') {
        // 目录类参数存服务端 config（外网/多端也能读到），改完直接派发到插件。
        const cfgKey = d.config || d.key;
        const wrap = document.createElement('div');
        wrap.className = 'viz-param-dir';
        const inp = document.createElement('input');
        inp.type = 'text';
        inp.id = uid;
        inp.className = 'input';
        inp.spellcheck = false;
        inp.autocomplete = 'off';
        inp.placeholder = d.placeholder || T('绝对路径，例如 /Users/you/Movies/风景');
        const cur = S.config ? (S.config[cfgKey] || '') : '';
        inp.value = cur;
        const pick = document.createElement('button');
        pick.type = 'button';
        pick.className = 'mini-btn';
        pick.textContent = T('选择目录');
        const clear = document.createElement('button');
        clear.type = 'button';
        clear.className = 'mini-btn ghost';
        clear.textContent = T('清空');

        const commit = function (v, quiet) {
          if (v && v.charAt(0) !== '/') {
            toast(T('请填绝对路径（以 / 开头），或用「选择目录」'), true);
            return;
          }
          const patch = {};
          patch[cfgKey] = v;
          patchConfig(patch, function (err) {
            if (err) return;
            if (S.config) S.config[cfgKey] = v;
            inp.value = v;
            try {
              document.dispatchEvent(new CustomEvent('mpviz:reload', { detail: { config: cfgKey, value: v } }));
            } catch (e) { /* 老浏览器忽略 */ }
            if (!quiet) toast(v ? T('已保存，插件立刻换用新设置') : T('已清空'));
          });
        };

        inp.addEventListener('keydown', function (ev) {
          if (ev.key === 'Enter') { ev.preventDefault(); commit(this.value.trim()); }
        });
        inp.addEventListener('change', function () { commit(this.value.trim()); });
        pick.addEventListener('click', function () {
          const btn = this;
          btn.disabled = true;
          api('/api/pick/folder', { method: 'POST' }).then(function (res) {
            btn.disabled = false;
            if (res && res.ok && res.path) return commit(res.path);
            if (res && res.error) toast(res.error, true);
          }).catch(function (e) { btn.disabled = false; toastErr(e); });
        });
        clear.addEventListener('click', function () { commit(''); });
        wrap.appendChild(inp);
        wrap.appendChild(pick);
        wrap.appendChild(clear);
        row.appendChild(wrap);
      } else if (d.type === 'select') {
        const sel = document.createElement('select');
        sel.id = uid;
        sel.className = 'select';
        (d.options || []).forEach(function (o) {
          const opt = document.createElement('option');
          opt.value = o.value;
          opt.textContent = T(o.label);
          sel.appendChild(opt);
        });
        sel.value = String(vals[d.key]);
        sel.addEventListener('change', function () { apply(this.value); });
        row.appendChild(sel);
      } else if (d.type === 'switch') {
        const b = document.createElement('button');
        b.type = 'button';
        b.id = uid;
        b.className = 'mini-btn';
        const paint = function (on) {
          b.textContent = on ? T('开') : T('关');
          b.classList.toggle('is-on', !!on);
        };
        paint(!!vals[d.key]);
        b.addEventListener('click', function () {
          const on = !b.classList.contains('is-on');
          paint(on);
          apply(on ? 1 : 0);
        });
        row.appendChild(b);
      } else if (d.type === 'range') {
        const wrap = document.createElement('div');
        wrap.className = 'viz-param-range';
        const inp = document.createElement('input');
        inp.type = 'range';
        inp.id = uid;
        inp.min = d.min;
        inp.max = d.max;
        inp.step = d.step;
        inp.value = vals[d.key];
        const out = document.createElement('b');
        const paint = function (v) { out.textContent = v + (d.unit || ''); };
        paint(inp.value);
        inp.addEventListener('input', function () { paint(this.value); });
        inp.addEventListener('change', function () { apply(this.value); });
        wrap.appendChild(inp);
        wrap.appendChild(out);
        row.appendChild(wrap);
      } else if (d.type === 'number') {
        const inp = document.createElement('input');
        inp.type = 'number';
        inp.id = uid;
        inp.className = 'input';
        inp.min = d.min;
        inp.max = d.max;
        inp.step = d.step;
        inp.value = vals[d.key];
        inp.addEventListener('change', function () { apply(this.value); });
        row.appendChild(inp);
      } else {
        const inp = document.createElement('input');
        inp.type = 'text';
        inp.id = uid;
        inp.className = 'input';
        inp.value = vals[d.key] == null ? '' : vals[d.key];
        inp.addEventListener('change', function () { apply(this.value); });
        row.appendChild(inp);
      }
      box.appendChild(row);
      if (d.help) {
        const h = document.createElement('p');
        h.className = 'tiny';
        h.textContent = T(d.help);
        box.appendChild(h);
      }
    });
  }

  function setVizColor(color) {
    S.vizColor = color || 'amber';
    LS.set('vizColor', S.vizColor);
    player.setVizColor(S.vizColor);
    if ($('in-viz-color')) $('in-viz-color').value = S.vizColor;
    if ($('fx-viz-color')) $('fx-viz-color').value = S.vizColor;
  }

  // 设置页有些卡片是模块在配置回来后直接插入 HTML 的；用观察器把后插入的文案
  // 也交给 i18n，否则切到英文后这些卡片仍是中文。
  function watchSettingsI18n() {
    const view = $('view-settings');
    if (!view || view.__i18nWatched || typeof MutationObserver !== 'function') return;
    view.__i18nWatched = true;
    let timer = 0;
    const flush = function () { timer = 0; I18N.localizeDOM(view); };
    new MutationObserver(function (muts) {
      for (let i = 0; i < muts.length; i++) {
        if (muts[i].addedNodes && muts[i].addedNodes.length) {
          if (!timer) timer = setTimeout(flush, 30);
          return;
        }
      }
    }).observe(view, { childList: true, subtree: true });
  }

  function renderFxSettings() {
    const o = S.fx || {};
    const set = function (id, v) { const el = $(id); if (el) el.checked = !!v; };
    set('sw-upsample', o.upsample === true);
    set('sw-loudness', o.loudness === true);
    set('sw-comp', o.comp === true);
    set('sw-gate', o.gate === true);
    if ($('in-exciter')) $('in-exciter').value = String(o.exciter == null ? FX_DEFAULTS.exciter : o.exciter);
    if ($('in-widen')) $('in-widen').value = String(o.widen == null ? FX_DEFAULTS.widen : o.widen);
  }

  /* 音量 UI：滑杆常驻在进度条同一行，静音按钮与百分比数字跟着状态走 */
  function syncVolumeUI() {
    const p = Math.round((player._volume || 0) * 100);
    ['volume', 'mini-volume'].forEach(function (id) {
      const el = $(id);
      if (!el) return;
      el.value = String(p);
      // --p 是滑杆填充百分比：0–500% 映射回 0–100%
      el.style.setProperty('--p', Math.min(100, p / 5) + '%');
    });
    const num = $('vol-num');
    if (num) num.textContent = player._muted ? T('静音') : p + '%';
    const ico = $('ico-vol');
    if (ico) {
      ico.innerHTML = player._muted
        ? '<path d="M4 9h4l5-4v14l-5-4H4z"/><path d="M17 9l4 6M21 9l-4 6"/>'
        : '<path d="M4 9h4l5-4v14l-5-4H4z"/><path d="M17 8a6 6 0 0 1 0 8"/>';
    }
    const btn = $('btn-mute');
    if (btn) {
      btn.setAttribute('aria-label', player._muted ? T('取消静音') : T('静音'));
      btn.classList.toggle('is-muted', !!player._muted);
    }
  }

  /* 当前歌词条：进度条上方常驻一行，任何时候都能看到唱到哪句。
     没有歌词/纯音乐时说明原因，避免被当成“卡住了”。 */
  function setNowLyric(main, trans, cls) {
    const box = $('now-lyric');
    if (!box) return;
    if (!S.current) { box.hidden = true; return; }
    box.hidden = false;
    box.classList.toggle('is-quiet', cls === 'is-quiet');
    box.classList.toggle('is-tip', cls === 'is-tip');
    const txt = $('nl-text');
    const tr = $('nl-trans');
    if (txt && S.nowText !== main) { txt.textContent = main; S.nowText = main; }
    if (tr && S.nowTrans !== trans) {
      tr.textContent = trans || '';
      tr.hidden = !trans;
      S.nowTrans = trans;
    }
    // 迷你条也跟着显示当前这句：切到曲库也能看见唱到哪
    const miniA = $('mini-artist');
    if (miniA) {
      const m = (main && cls !== 'is-tip') ? main : ((S.current && S.current.artist) || '');
      if (miniA.textContent !== m) miniA.textContent = m;
    }
  }

  function updateNowLyric() {
    const item = S.current;
    const box = $('now-lyric');
    if (!item) { if (box) box.hidden = true; return; }
    if (box) box.hidden = false;
    const cue = LV.activeCue();
    if (S.doc && cue && cue.t) { setNowLyric(cue.t, cue.tr || ''); return; }
    if (S.doc) { setNowLyric(T('♪ 前奏 / 间奏…'), '', 'is-quiet'); return; }
    setNowLyric(S.lyricMsg || T('没有歌词'), '', 'is-tip');
  }

  /* 迷你条进度条上方的动态歌词：跟着当前播放位置取 LV.activeCue()。
     没有同步歌词（纯文本 / 没歌词 / 视频）时整行不显示，不留一条空白顶着。
     换行统一 220ms 淡出淡入，快歌也不会闪得眼花。 */
  let miniLyricText = '';

  function paintMiniLyric() {
    const box = $('mini-lyric');
    if (!box) return;
    const tx = $('mini-lyric-text');
    const tr = $('mini-lyric-trans');
    const item = S.current;
    let text = '';
    let trans = '';
    if (item && item.kind !== 'video' && S.doc && S.doc.synced) {
      const cue = LV.activeCue();
      if (cue && cue.t) {
        text = cue.t;
        trans = cue.tr || '';
      } else {
        text = '♪';
      }
    }
    if (!text) {
      box.hidden = true;
      miniLyricText = '';
      if (tr) { tr.hidden = true; tr.textContent = ''; }
      return;
    }
    box.hidden = false;
    if (tx && text !== miniLyricText) {
      miniLyricText = text;
      tx.textContent = text;
      box.classList.add('is-swap');
      requestAnimationFrame(function () { box.classList.remove('is-swap'); });
    }
    if (tr) {
      const hasX = !!trans;
      if (hasX) tr.textContent = trans;
      tr.hidden = !hasX;
    }
  }

  function updatePlayhead(t) {
    saveSession(false);
    const d = player.duration || (player.el && player.el.duration) || 0;
    const pct = d > 0 ? Math.min(100, (t / d) * 100) : 0;
    if (!S.seeking) {
      $('seek').value = String(Math.round(pct * 10));
      $('seek').style.setProperty('--p', pct.toFixed(2) + '%');
    }
    $('t-cur').textContent = fmtTime(t);
    $('t-dur').textContent = fmtTime(d);
    LV.tick(t);

    if (S.current && S.current.kind === 'video') {
      const cue = LV.activeCue();
      const line = $('sub-line'), tr = $('sub-trans');
      if (cue && cue.t) {
        line.textContent = cue.t;
        tr.textContent = cue.tr || '';
        $('subtitle-overlay').hidden = false;
      } else {
        line.textContent = '';
        tr.textContent = '';
        $('subtitle-overlay').hidden = true;
      }
      const nb = $('now-lyric');
      if (nb) nb.hidden = true;
    } else {
      updateNowLyric();
    }

    const miniBar = $('mini-bar');
    if (miniBar) miniBar.style.width = pct.toFixed(1) + '%';
    // 迷你条的进度条是可拖的（曲库/搜索/设置页唯一的定位入口）；拖的时候
    // 别让 tick 把滑块位置抢回去。
    const miniSeek = $('mini-seek');
    if (miniSeek && !S.miniSeeking) miniSeek.value = String(Math.round(pct * 10));
    // 迷你条显示「当前 / 总时长」，缩小时也能看到整首有多长
    $('mini-time').textContent = fmtTime(t) + ' / ' + (isFinite(d) && d > 0 ? fmtTime(d) : '--:--');
    paintMiniLyric();
  }

  function setPlayIcon(playing) {
    const ico = playing
      ? '<path d="M9 5v14M15 5v14"/>'
      : '<path d="M8 5l11 7-11 7z"/>';
    $('ico-play').innerHTML = ico;
    $('mini-ico').innerHTML = ico;
    $('stage').classList.toggle('is-playing', playing);
    $('btn-play').setAttribute('aria-label', playing ? T('暂停') : T('播放'));
  }

  function renderMini() {
    syncRepeatMini();
    const mini = $('mini');
    const item = S.current;
    const visible = !!(item && S.view !== 'player');
    mini.hidden = !visible;
    // 高度按迷你条实际高度预留（多了一行歌词会长高），否则列表底部会被压住。
    const reserveMini = function () {
      const h = visible ? Math.round(mini.getBoundingClientRect().height + 16) : 0;
      document.documentElement.style.setProperty('--mini-h', h + 'px');
    };
    reserveMini();
    requestAnimationFrame(reserveMini);
    if (!item) return;
    $('mini-title').textContent = item.title || '';
    $('mini-artist').textContent = item.artist || (item.kind === 'video' ? T('视频') : '');
    // 迷你条的图标和曲库/搜索/收藏/列表同一套：有封面用封面，没有用歌名首字。
    const cover = $('mini-cover');
    const miniCover = item.cover
      ? (item.cover.indexOf('http') === 0 ? item.cover : withToken(item.cover))
      : '';
    cover.style.backgroundImage = '';
    cover.textContent = '';
    cover.appendChild(thumbIcon(item.title, miniCover, item.mediaId || item.id));
  }

  function next(delta, keepView) {
    if (!S.queue.length) return;
    let i = S.qi + (delta || 1);
    if (i >= S.queue.length) i = 0;
    if (i < 0) i = S.queue.length - 1;
    playItem(S.queue[i], S.queue, i, undefined, { keepView: !!keepView });
  }

  /* ── 循环模式 ───────────────────────────────────────
     all = 列表循环（播完最后一首回到第一首）
     one = 单曲循环（同一首反复，手动点下一首仍会跳）
     off = 顺序播放（播完最后一首停下，不再回头）
     手动上一首/下一首不受模式影响，跟主流播放器一致。 */
  const REPEAT_MODES = ['all', 'one', 'off'];
  const REPEAT_LABEL = { all: '列表循环', one: '单曲循环', off: '顺序播放' };

  function setRepeat(mode) {
    S.repeat = REPEAT_MODES.indexOf(mode) >= 0 ? mode : 'all';
    LS.set('repeat', S.repeat);
    applyRepeatUI();
    syncRepeatMini();
    toast(T(REPEAT_LABEL[S.repeat]));
  }

  function cycleRepeat() {
    const i = REPEAT_MODES.indexOf(S.repeat);
    setRepeat(REPEAT_MODES[(i + 1) % REPEAT_MODES.length]);
  }

  function applyRepeatUI() {
    const btn = $('btn-repeat');
    if (!btn) return;
    btn.dataset.mode = S.repeat;
    btn.classList.toggle('is-one', S.repeat === 'one');
    btn.classList.toggle('is-off', S.repeat === 'off');
    btn.setAttribute('aria-label', T(REPEAT_LABEL[S.repeat]));
    btn.title = T('循环模式（R）：列表循环 / 单曲循环 / 顺序播放');
  }

  // 一首播完：单曲循环原地重播，顺序播放到队尾就停，列表循环照旧往下走。
  function handleTrackEnded() {
    if (S.repeat === 'one' && S.current) {
      try { player.seekTo(0); } catch (e) { player.el.currentTime = 0; }
      player.play();
      return;
    }
    if (S.repeat === 'off' && S.qi >= S.queue.length - 1) {
      // 停在最后一首的末尾，不再跳回第一首
      $('stage').classList.remove('is-playing');
      return;
    }
    next(1, true);
  }

  // 迷你条也用同一套图标：在按钮上加个小角标表示单曲循环
  function syncRepeatMini() {
    const btn = $('mini-repeat');
    if (!btn) return;
    btn.dataset.mode = S.repeat;
    btn.classList.toggle('is-off', S.repeat === 'off');
    btn.setAttribute('aria-label', T(REPEAT_LABEL[S.repeat]));
    btn.title = T('循环模式（R）：列表循环 / 单曲循环 / 顺序播放');
  }

  /* ── 在线搜索 ─────────────────────────────────────── */
  const SEARCH_HISTORY_MAX = 10;

  function readSearchHistory() {
    const raw = LS.get('searchHistory', []);
    if (!Array.isArray(raw)) return [];
    return raw.map(function (x) {
      if (typeof x === 'string') return { q: x.trim(), mode: 'song' };
      if (x && typeof x.q === 'string') {
        return { q: x.q.trim(), mode: x.mode === 'lyric' ? 'lyric' : 'song' };
      }
      return null;
    }).filter(function (x) { return x && x.q; }).slice(0, SEARCH_HISTORY_MAX);
  }

  function rememberSearch(q, mode) {
    q = (q || '').trim();
    if (!q) return;
    mode = mode === 'lyric' ? 'lyric' : 'song';
    const low = q.toLowerCase();
    const list = readSearchHistory().filter(function (x) {
      return x.q.toLowerCase() !== low;
    });
    list.unshift({ q: q, mode: mode });
    LS.set('searchHistory', list.slice(0, SEARCH_HISTORY_MAX));
  }

  function syncSearchClear() {
    const input = $('q'), clear = $('search-clear');
    if (!input || !clear) return;
    clear.hidden = !input.value.trim();
  }

  function hideSearchHistory() {
    const box = $('search-history'), input = $('q'), top = document.querySelector('.topbar');
    if (box) box.hidden = true;
    if (top) top.style.paddingBottom = '';
    if (input) input.setAttribute('aria-expanded', 'false');
  }

  // 顶栏有 backdrop-filter，超出 header 高度的子元素会被裁掉。
  // 展开 topbar 的底部内边距，让历史面板仍在 header 的绘制范围内。
  function fitSearchHistory() {
    const box = $('search-history'), top = document.querySelector('.topbar');
    if (!box || !top) return;
    if (box.hidden) { top.style.paddingBottom = ''; return; }
    top.style.paddingBottom = (box.offsetHeight + 10) + 'px';
  }

  function renderSearchHistory(filter) {
    const box = $('search-history'), input = $('q');
    if (!box || !input) return;
    const f = String(filter || '').trim().toLowerCase();
    const all = readSearchHistory();
    const list = f ? all.filter(function (x) { return x.q.toLowerCase().indexOf(f) >= 0; }) : all;
    if (!list.length) { hideSearchHistory(); return; }

    box.innerHTML = '';
    const head = document.createElement('div');
    head.className = 'sh-head';
    const title = document.createElement('span');
    title.textContent = T('最近搜索');
    const clear = document.createElement('button');
    clear.type = 'button';
    clear.className = 'sh-clear';
    clear.textContent = T('清空');
    clear.addEventListener('click', function (ev) {
      ev.preventDefault();
      ev.stopPropagation();
      LS.set('searchHistory', []);
      hideSearchHistory();
    });
    head.appendChild(title);
    head.appendChild(clear);
    box.appendChild(head);

    list.forEach(function (item) {
      const b = document.createElement('button');
      b.type = 'button';
      b.className = 'sh-item';
      b.title = item.q;
      const ico = document.createElement('span');
      ico.className = 'sh-ico';
      ico.textContent = '⌕';
      const q = document.createElement('span');
      q.className = 'sh-q';
      q.textContent = item.q;
      const mode = document.createElement('span');
      mode.className = 'sh-mode';
      mode.textContent = item.mode === 'lyric' ? T('歌词片段') : T('歌曲');
      b.appendChild(ico);
      b.appendChild(q);
      b.appendChild(mode);
      b.addEventListener('click', function (ev) {
        ev.preventDefault();
        ev.stopPropagation();
        submitSearch(item.q, item.mode);
      });
      box.appendChild(b);
    });
    box.hidden = false;
    fitSearchHistory();
    input.setAttribute('aria-expanded', 'true');
  }

  function submitSearch(q, mode) {
    q = (q || '').trim();
    mode = mode === 'lyric' ? 'lyric' : 'song';
    const input = $('q');
    if (!q) {
      // 输入框空着直接点搜索：回到上一次的查询与结果，而不是一片空白。
      const snap = lastSearchSnapshot || readSearchSnap();
      if (snap && snap.q) {
        applySearchSnap(snap);
        go('search', { q: snap.q, mode: snap.mode });
        return;
      }
      if (input) input.focus();
      return;
    }
    if (input) input.value = q;
    S.searchMode = mode;
    syncSegmented();
    syncSearchClear();
    hideSearchHistory();
    rememberSearch(q, mode);
    const h = '#/search?' + new URLSearchParams({ q: q, mode: mode }).toString();
    // 同一个地址不会触发 hashchange，直接重搜；换地址交给路由，避免重复请求。
    if (location.hash === h) runSearch(q);
    else go('search', { q: q, mode: mode });
  }

  function syncSegmented() {
    const btn = $('search-mode-btn');
    if (!btn) return;
    const lyric = S.searchMode === 'lyric';
    btn.textContent = lyric ? T('歌词片段') : T('歌曲');
    btn.classList.toggle('is-lyric', lyric);
    btn.title = lyric ? T('当前按歌词片段搜索，点击切回歌曲') : T('当前按歌曲搜索，点击切到歌词片段');
  }

  function hideSearchPager() {
    const pager = $('search-pager');
    if (pager) { pager.hidden = true; pager.innerHTML = ''; }
  }

  async function runSearch(q, page) {
    q = (q || '').trim();
    page = Math.max(1, Number(page) || 1);
    S.lastQuery = q;
    LS.set('lastQuery', q);
    if (q) rememberSearch(q, S.searchMode);
    S.searchPage = page;
    const box = $('search-results');
    if (!q) {
      box.innerHTML = T('<div class="empty"><div class="empty-art">⌕</div><h2>想听点什么？</h2>') +
        T('<p>在上面的搜索框输入歌名、歌手，或者输入一句歌词。</p></div>');
      hideSearchPager();
      return;
    }
    box.innerHTML = T('<div class="empty"><p>正在搜索「') + esc(q) + '」…</p></div>';
    hideSearchPager();
    try {
      if (S.searchMode === 'lyric') {
        const data = await api('/api/search/lyrics?q=' + encodeURIComponent(q));
        lastSearchSnapshot = { q: q, page: page, mode: 'lyric', data: data, lib: null };
        persistSearchSnap(lastSearchSnapshot);
        renderLyricSearch(data);
        hideSearchPager();
      } else {
        // 曲库命中与在线音源一起拉：搜「牡丹亭」时本机明明有，却在搜索页只看到
        // 音源结果（或者一句「没有搜到」），是这个页面最容易让人误判的地方。
        const libP = page > 1
          ? Promise.resolve({ items: [], total: 0 })
          : api('/api/library?q=' + encodeURIComponent(q) + '&limit=24')
            .catch(function () { return { items: [], total: 0 }; });
        const data = await api('/api/search?q=' + encodeURIComponent(q) + '&page=' + page + '&pageSize=20&direct=1')
          .catch(function (e) { return { query: q, results: [], total: 0, page: page, pageSize: 20, totalPages: 1, errors: [e.message || '在线音源不可用'] }; });
        const lib = await libP;
        lastSearchSnapshot = { q: q, page: page, mode: 'song', data: data, lib: lib };
        persistSearchSnap(lastSearchSnapshot);
        renderSongSearch(data, lib, page);
      }
    } catch (e) {
      box.innerHTML = T('<div class="empty"><h2>搜索失败</h2><p>') + esc(e.message || '') + '</p></div>';
      hideSearchPager();
    }
  }

  // v2.4.0：搜索结果批量下载。选中项只存在当前页面内存里，提交后由后台队列跑。
  let batchSel = new Map();
  let batchPoll = 0;
  let batchBusy = false;

  function batchKey(r) {
    return (r && (r.key || r.stream || ((r.title || '') + '|' + (r.artist || '')))) || '';
  }

  function batchable(r) {
    if (!r) return false;
    // 四个音源的本机代理流都能由服务端解析成直链再下载，不能只认酷我。
    if (/^\/api\/(kuwo|kugou|netease|gequbao)\/stream\//.test(String(r.stream || ''))) return true;
    if (r.source === 'kuwo' || /^(kuwo|kugou|netease|gequbao):/.test(String(r.key || ''))) return true;
    return /^https?:\/\//i.test(String(r.stream || ''));
  }

  function batchReqOf(r) {
    // 单曲下载和批量下载共用同一套判定（酷我 rid / 本机代理流 / 公网直链），
    // 免得出现「单曲能下、勾选下载却没反应」这种两套逻辑的分叉。
    if (window.MPFav && window.MPFav.downloadReqOf) {
      return window.MPFav.downloadReqOf({ key: r.key || r.id, id: r.key || r.id, title: r.title, artist: r.artist, album: r.album, cover: r.cover, duration: r.duration, source: r.source, stream: r.stream });
    }
    return null;
  }

  function songCard(r) {
    const bkey = batchKey(r);
    const ref = refFromResult(r);
    const actions = [];
    if (window.MPFav) {
      const favOn = window.MPFav.isFav(ref.id);
      actions.push({
        className: 'ico fav-ico' + (favOn ? ' is-on' : ''),
        label: T(favOn ? '取消收藏' : '收藏这首歌'),
        icon: window.MPFav.icons.heart,
        dataset: { favId: ref.id },
        onClick: function () { window.MPFav.toggle(ref); }
      });
      if (r.stream) {
        actions.push({
          label: T('下载文件'),
          icon: window.MPFav.icons.download,
          onClick: function () { window.MPFav.download(ref); }
        });
      }
      actions.push({
        label: T('查看所在列表'),
        icon: window.MPFav.icons.list,
        onClick: function () { window.MPFav.openLists(ref); }
      });
    }

    const row = window.MPTrackRow.create({
      id: bkey,
      title: r.title || '',
      sub: [r.artist, r.year],
      durationText: r.duration ? fmtTime(r.duration) : '',
      cover: r.cover || '',
      seed: r.id || r.key || bkey,
      actions: actions,
      picked: batchSel.has(bkey),
      playLabel: T('播放'),
      onPlay: function () { playRemote(r, true); }, // 单击：停在搜索结果页，用 mini 条播
      onPlayDblClick: function () { openPlayerForResult(r); },
      onClick: function (ev) {
        if (ev.detail > 1) return; // 第二击走 dblclick，进播放页
        if (r.stream) playRemote(r, true);
        else if (r.page) window.open(r.page, '_blank', 'noopener');
      },
      onDblClick: function (ev) {
        if (ev.target.closest('.track-side')) return;
        if (r.stream) openPlayerForResult(r);
      },
      pick: batchable(r) ? {
        checked: batchSel.has(bkey),
        label: T('勾选后批量下载'),
        onChange: function (checked, ev) {
          if (checked) batchSel.set(bkey, r);
          else batchSel.delete(bkey);
          const el = ev.target.closest('.track-row');
          if (el) el.classList.toggle('is-picked', checked);
          syncBatchBar();
        }
      } : null
    });
    row.dataset.batchKey = bkey;
    return row;
  }

  // 首页四个统计块上的 ▶：把该集合一次取回来当播放队列（最多 300 条），
  // 不依赖当前已加载的那一页，所以「全部」也能从第一首开始连播。
  async function playCollection(filter, label) {
    const params = new URLSearchParams();
    params.set('filter', filter || 'all');
    params.set('limit', '300');
    if (S.sort) params.set('sort', S.sort);
    // 慢网下先给个反馈，避免「点了没反应」的错觉
    const slow = setTimeout(function () { toast(T('正在载入集合…')); }, 450);
    try {
      const data = await api('/api/library?' + params.toString());
      clearTimeout(slow);
      const items = (data && data.items) || [];
      if (!items.length) { toast(T('这个集合里还没有歌')); return; }
      const queue = items.map(itemFromEntry);
      playItem(queue[0], queue, 0);
      toast(T('播放集合：') + (label ? T(label) : '') + T(' · ') + queue.length + T(' 首'));
    } catch (e) { clearTimeout(slow); toastErr(e); }
  }

  // 直接播一条曲库里已有的条目（搜索页不依赖曲库页的 S.lib.items）。
  function playLibraryEntry(e, list, keepView) {
    const queue = (list || [e]).map(itemFromEntry);
    const idx = Math.max(0, queue.findIndex(function (x) { return x.mediaId === e.id; }));
    playItem(queue[idx], queue, idx, undefined, { keepView: !!keepView });
  }

  function openPlayerForLibraryEntry(e, list) {
    if (S.current && S.current.mediaId === e.id) { openPlayerView(); return; }
    playLibraryEntry(e, list, false);
  }

  function appendLibraryHits(grid, lib) {
    const items = (lib && lib.items) || [];

    // 曲库命中只放前 4 首：再往后就把在线结果和下载入口全顶到屏幕外，
    // 看起来像「搜索页没有下载按钮」。
    items.slice(0, 4).forEach(function (e) {
      const ref = refFromEntry(e);
      const actions = [];
      if (window.MPFav) {
        const favOn = window.MPFav.isFav(e.id);
        actions.push({
          className: 'ico fav-ico' + (favOn ? ' is-on' : ''),
          label: T(favOn ? '取消收藏' : '收藏这首歌'),
          icon: window.MPFav.icons.heart,
          dataset: { favId: e.id },
          onClick: function () { window.MPFav.toggle(ref); }
        });
        if (!e.missing) {
          actions.push({
            label: T('下载文件'),
            icon: window.MPFav.icons.download,
            onClick: function () { window.MPFav.download(ref); }
          });
        }
        actions.push({
          label: T('查看所在列表'),
          icon: window.MPFav.icons.list,
          onClick: function () { window.MPFav.openLists(ref); }
        });
      }

      grid.appendChild(window.MPTrackRow.create({
        id: e.id,
        title: e.title || e.name || '',
        sub: [e.artist, e.album, T('本地文件')],
        durationText: e.duration ? fmtTime(e.duration) : '',
        cover: e.hasCover ? withToken('/cover/' + encodeURIComponent(e.id)) : '',
        seed: e.id,
        kind: e.kind === 'video' ? T('视频') : (e.ext || '').replace('.', '').toUpperCase(),
        missing: !!e.missing,
        actions: actions,
        playLabel: T('播放'),
        onPlay: function () { playLibraryEntry(e, items, true); },
        onPlayDblClick: function () { openPlayerForLibraryEntry(e, items); },
        onClick: function (ev) {
          if (ev.detail > 1) return;
          playLibraryEntry(e, items, true);
        },
        onDblClick: function (ev) {
          if (ev.target.closest('.track-side')) return;
          openPlayerForLibraryEntry(e, items);
        }
      }));
    });
    return Math.min(items.length, 4);
  }

  /* v2.4.0 批量下载条：勾选 → 后台队列 → 轮询进度 → 完成后刷新曲库 */
  let batchBarEl = null;

  function syncBatchBar() {
    if (!batchBarEl) return;
    const n = batchSel.size;
    const count = batchBarEl.querySelector('.batch-count');
    const go = batchBarEl.querySelector('.batch-go');
    const clr = batchBarEl.querySelector('.batch-clear');
    batchBarEl.classList.toggle('is-empty', !n && !batchBusy);
    if (count) count.textContent = batchBusy
      ? T('后台下载中…')
      : (n ? T('已选 ') + n + T(' 首') : T('勾选后可批量下载'));
    if (go) {
      go.disabled = batchBusy || !n;
      go.textContent = batchBusy ? T('下载中…') : T('下载选中') + (n ? ' (' + n + ')' : '');
    }
    if (clr) clr.disabled = batchBusy || !n;
  }

  function buildBatchBar(results) {
    const bar = document.createElement('div');
    bar.className = 'batch-tools';
    const count = document.createElement('span');
    count.className = 'batch-count';
    const acts = document.createElement('div');
    acts.className = 'batch-actions';

    const all = document.createElement('button');
    all.type = 'button';
    all.className = 'btn ghost tiny';
    all.textContent = T('全选可下载');
    all.addEventListener('click', function () {
      const list = results.filter(batchable);
      const on = !list.length || !list.every(function (r) { return batchSel.has(batchKey(r)); });
      if (!on) batchSel.clear();
      else list.forEach(function (r) { batchSel.set(batchKey(r), r); });
      $$('.track-row[data-batch-key]').forEach(function (card) {
        const k = card.dataset.batchKey;
        if (!k) return;
        const picked = batchSel.has(k);
        card.classList.toggle('is-picked', picked);
        const cb = card.querySelector('.pick input');
        if (cb) cb.checked = picked;
      });
      syncBatchBar();
    });

    const clr = document.createElement('button');
    clr.type = 'button';
    clr.className = 'btn ghost tiny batch-clear';
    clr.textContent = T('清空');
    clr.addEventListener('click', function () {
      batchSel.clear();
      $$('.track-row[data-batch-key]').forEach(function (card) {
        card.classList.remove('is-picked');
        const cb = card.querySelector('.pick input');
        if (cb) cb.checked = false;
      });
      syncBatchBar();
    });

    const go = document.createElement('button');
    go.type = 'button';
    go.className = 'btn tiny batch-go';
    go.textContent = T('下载选中');
    go.addEventListener('click', startBatchDownload);

    acts.appendChild(all);
    acts.appendChild(clr);
    acts.appendChild(go);
    bar.appendChild(count);
    bar.appendChild(acts);
    batchBarEl = bar;
    syncBatchBar();
    return bar;
  }

  async function startBatchDownload() {
    if (batchBusy) return;
    const items = [];
    batchSel.forEach(function (r) {
      const req = batchReqOf(r);
      if (req) items.push(req);
    });
    if (!items.length) { toast(T('先勾选要下载的歌')); return; }
    batchBusy = true;
    syncBatchBar();
    try {
      const res = await api('/api/download/batch', { method: 'POST', body: { items: items } });
      toast(T('已提交 ') + (res.total || items.length) + T(' 首，后台下载中'));
      pollBatch(res.jobId, res.total || items.length);
    } catch (e) {
      batchBusy = false;
      syncBatchBar();
      toastErr(e);
    }
  }

  function pollBatch(jobId, total) {
    if (batchPoll) clearTimeout(batchPoll);
    const tick = async function () {
      try {
        const job = await api('/api/download/batch/' + encodeURIComponent(jobId));
        const done = job.done || 0;
        if (batchBarEl && batchBarEl.isConnected) {
          const count = batchBarEl.querySelector('.batch-count');
          if (count) count.textContent = T('后台下载 ') + done + '/' + (job.total || total) +
            (job.failed ? T(' · 失败 ') + job.failed : '');
        }
        if (job.running) {
          batchPoll = setTimeout(tick, 1000);
          return;
        }
        batchBusy = false;
        syncBatchBar();
        const ok = Math.max(0, (job.total || total) - (job.failed || 0));
        toast(T('批量下载完成：') + ok + T(' 首') + (job.failed ? T('，失败 ') + job.failed + T(' 首') : ''));
        loadLibrary().catch(function () {});
        batchSel.clear();
        $$('.track-row[data-batch-key]').forEach(function (card) {
          card.classList.remove('is-picked');
          const cb = card.querySelector('.pick input');
          if (cb) cb.checked = false;
        });
        syncBatchBar();
      } catch (e) {
        batchBusy = false;
        syncBatchBar();
        toastErr(e);
      }
    };
    batchPoll = setTimeout(tick, 600);
  }

  function searchPageNumbers(current, total) {
    if (total <= 7) {
      const out = [];
      for (let i = 1; i <= total; i++) out.push(i);
      return out;
    }
    if (current <= 3) {
      const out = [1, 2, 3, 4, 5].filter(function (n) { return n <= total; });
      if (total > 5) out.push('…', total);
      return out;
    }
    const out = [1];
    const from = Math.max(2, current - 2);
    const to = Math.min(total - 1, current + 2);
    if (from > 2) out.push('…');
    for (let i = from; i <= to; i++) out.push(i);
    if (to < total - 1) out.push('…');
    out.push(total);
    return out;
  }

  function renderSearchPager(data, page) {
    const pager = $('search-pager');
    if (!pager) return;
    const pageSize = Math.max(1, Number(data.pageSize) || 20);
    const total = Math.max(0, Number(data.total) || 0);
    const totalPages = Math.max(1, Number(data.totalPages) || Math.ceil(total / pageSize));
    if (total <= pageSize || totalPages <= 1) {
      pager.hidden = true;
      pager.innerHTML = '';
      return;
    }
    pager.hidden = false;
    pager.innerHTML = '';
    const add = function (label, target, disabled, on) {
      const b = document.createElement('button');
      b.type = 'button';
      b.className = 'pg' + (on ? ' is-on' : '');
      b.textContent = label;
      b.disabled = !!disabled;
      if (on) b.setAttribute('aria-current', 'page');
      if (!disabled && !on) {
        b.addEventListener('click', function () {
          runSearch(S.lastQuery, target).then(function () {
            window.scrollTo({ top: 0, behavior: 'smooth' });
          });
        });
      }
      pager.appendChild(b);
    };
    add(T('首页'), 1, page <= 1, false);
    add(T('上页'), page - 1, page <= 1, false);
    searchPageNumbers(page, totalPages).forEach(function (n) {
      if (n === '…') {
        const gap = document.createElement('span');
        gap.className = 'pg-gap';
        gap.textContent = '…';
        pager.appendChild(gap);
        return;
      }
      add(String(n), n, false, n === page);
    });
    add(T('下页'), page + 1, page >= totalPages, false);
    add(T('尾页'), totalPages, page >= totalPages, false);
    const info = document.createElement('span');
    info.className = 'pg-info';
    info.textContent = T('第 ') + page + ' / ' + totalPages + T(' 页 · 共 ') + total + T(' 首');
    pager.appendChild(info);
  }

  // 搜索结果刚出来时，后台把前几首的直链解析先做掉。
  // 在线源第一次播放的等待几乎都花在「解析直链 + 探测可用性」上，
  // 这段 HEAD 只走解析、不下载音频，用户真点播放时直接命中解析缓存。
  let warmStreamTimer = 0;
  function warmSearchStreams(list) {
    clearTimeout(warmStreamTimer);
    const urls = [];
    (list || []).forEach(function (r) {
      if (urls.length >= 3) return;
      // 已经有 CDN 直链的歌不用再走隧道预热；把名额留给没有直链的结果。
      if (r && r.stream && !r.direct && urls.indexOf(r.stream) < 0) urls.push(r.stream);
    });
    if (!urls.length) return;
    warmStreamTimer = setTimeout(function () {
      if (document.hidden) return;
      urls.forEach(function (url, i) {
        setTimeout(function () {
          // 用 1 字节 Range GET 而不是 HEAD：各家 CDN 对 HEAD 的支持不一致，
          // HEAD 被中断时解析缓存还没写回，预热就白做了。
          fetch(url, { headers: { Range: 'bytes=0-0' }, cache: 'no-store' }).catch(function () {});
        }, i * 180);
      });
    }, 900);
  }

  function renderSongSearch(data, lib, page) {
    const box = $('search-results');
    box.innerHTML = '';
    batchSel = new Map();
    batchBarEl = null;
    page = Math.max(1, Number(page) || 1);
    // 后端已过滤过；前端再兜一层，保证试听/无地址/会员付费/超短片段绝不出现。
    const results = (data.results || []).filter(function (r) {
      if (!r || !r.stream || r.preview) return false;
      if (r.duration && r.duration < 45) return false;
      return !/会员|付费|无法直接播放|无法播放|试听/.test(r.note || '');
    });
    const total = Math.max(0, Number(data.total) || results.length);
    const libItems = page === 1 ? ((lib && lib.items) || []) : [];
    window.__lastSongResults = results;

    const grid = document.createElement('div');
    grid.className = 'cards-grid';
    const libCount = libItems.length ? appendLibraryHits(grid, lib) : 0;

    if (!results.length) {
      hideSearchPager();
      if (!libCount) {
        box.innerHTML = T('<div class="empty"><div class="empty-art">∅</div><h2>没有搜到</h2><p>') +
          esc((data.errors && data.errors.length) ? data.errors.join('；') : T('曲库里也没有这首歌；刚加的文件请点「重新扫描曲库」。')) + '</p>' +
          '<div class="empty-actions"><button class="btn" type="button" id="sr-rescan">' + T('重新扫描曲库') + '</button>' +
          '<a class="btn ghost" href="#/search?mode=lyric&q=' + encodeURIComponent(S.lastQuery) + T('">改用歌词片段搜</a></div></div>');
        const rb = $('sr-rescan');
        if (rb) rb.addEventListener('click', function () { runRescan(); });
        return;
      }
      const only = document.createElement('div');
      only.className = 'result-section';
      only.appendChild(grid);
      box.appendChild(only);
      return;
    }

    // 用户点前 3 条的概率最高，提前和酷我 CDN 建连，省掉点击后的 DNS/TLS。
    const seenOrigin = new Set();
    results.forEach(function (r) {
      if (!r.direct || seenOrigin.size >= 3) return;
      let origin = '';
      try { origin = new URL(r.direct).origin; } catch (_) { return; }
      if (seenOrigin.has(origin)) return;
      seenOrigin.add(origin);
      const pre = document.createElement('link');
      pre.rel = 'preconnect';
      pre.href = origin;
      document.head.appendChild(pre);
    });
    results.forEach(function (r) { grid.appendChild(songCard(r)); });
    const sec = document.createElement('div');
    sec.className = 'result-section';
    if (results.some(batchable)) sec.appendChild(buildBatchBar(results));
    sec.appendChild(grid);
    box.appendChild(sec);
    renderSearchPager(data, page);
    warmSearchStreams(results);
  }

  function openPlayerForResult(r) {
    const key = 'remote:' + (r.key || r.stream);
    if (S.current && S.current.key === key) { openPlayerView(); return; }
    playRemote(r, false);
  }

  function playRemote(r, keepView) {
    if (!r.stream) {
      if (r.page) window.open(r.page, '_blank', 'noopener');
      else toast(T('这条结果没有可播放地址'));
      return;
    }
    const item = {
      key: 'remote:' + (r.key || r.stream),
      remoteKey: r.key || r.stream,
      rawStream: r.stream,
      page: r.page || '',
      kind: 'audio',
      // 酷我 CDN 直链是 HTTPS、支持 Range，而且用户到 CDN 通常比绕回家里的
      // 隧道快一个数量级；前 3 条由搜索接口附带，失败时播放器会自动回退代理。
      url: r.direct || r.stream,
      fallbackUrl: r.direct ? r.stream : '',
      title: r.title || '',
      artist: r.artist || '',
      album: r.album || '',
      duration: r.duration || 0,
      cover: r.cover || '',
      preview: !!r.preview,
      note: r.sourceName || r.source || '',
      source: 'remote'
    };
    const queue = (window.__lastSongResults || []).length
      ? (window.__lastSongResults || []).map(function (x) {
        return {
          key: 'remote:' + (x.key || x.stream), kind: 'audio', url: x.direct || x.stream,
          fallbackUrl: x.direct ? x.stream : '', rawStream: x.stream,
          title: x.title, artist: x.artist, album: x.album, duration: x.duration,
          cover: x.cover, preview: x.preview, note: x.sourceName || x.source, source: 'remote'
        };
      }).filter(function (x) { return x.url; })
      : [item];
    const idx = Math.max(0, queue.findIndex(function (x) { return x.key === item.key; }));
    playItem(item, queue, idx, undefined, { keepView: !!keepView });
    if (!item.preview && !item.duration) {
      toast(T('正在解析时长与歌词…'));
    }
  }

  // 榜单里的地址是平台给的稳定代理地址，但源站有时会临时拒绝（付费/版权/
  // 链接过期）。这时别只留一句「播放失败」，按歌名+歌手再搜一次，换一个源。
  async function tryAltSource(cur) {
    if (!cur || cur.source !== 'remote' || !cur.title || cur.altTried) return false;
    cur.altTried = true;
    const q = [cur.title, cur.artist].filter(Boolean).join(' ');
    let data;
    try {
      data = await api('/api/search?q=' + encodeURIComponent(q) + '&pageSize=12');
    } catch (e) { return false; }
    const sameKey = cur.remoteKey || '';
    const alt = (data.results || []).find(function (x) {
      if (!x || !x.stream || x.preview) return false;
      if (x.duration && x.duration < 45) return false;
      if (/会员|付费|无法直接播放|无法播放|试听/.test(x.note || '')) return false;
      return (x.key || x.stream) !== sameKey;
    });
    if (!alt) return false;
    const item = {
      key: 'remote:' + (alt.key || alt.stream),
      remoteKey: alt.key || alt.stream,
      rawStream: alt.stream,
      page: alt.page || '',
      kind: 'audio',
      url: alt.stream,
      title: alt.title || cur.title,
      artist: alt.artist || cur.artist,
      album: alt.album || '',
      duration: alt.duration || 0,
      cover: alt.cover || cur.cover || '',
      preview: false,
      note: alt.sourceName || alt.source || '',
      source: 'remote',
      altTried: true
    };
    if (S.queue && S.queue[S.qi] && S.queue[S.qi].key === cur.key) S.queue[S.qi] = item;
    S.current = item;
    player.load(item, true);
    toast(T('当前音源不可用，已自动换源'));
    return true;
  }

  function renderLyricSearch(data) {
    const box = $('search-results');
    box.innerHTML = '';

    // 1) 本地曲库命中
    const local = data.local || [];
    if (local.length) {
      const sec = document.createElement('div');
      sec.className = 'result-section';
      sec.innerHTML = T('<h3>本地曲库</h3>');
      local.forEach(function (hit) {
        sec.appendChild(snippetItem({
          title: hit.title,
          who: hit.artist,
          line: hit.text + (hit.trans ? ' / ' + hit.trans : ''),
          at: hit.start,
          primary: T('播放并跳到 ') + fmtAt(hit.start),
          onPrimary: function () { playFromLibrary(hit.mediaId, hit.start); },
          extra: {
            label: T('看歌词'),
            onClick: function () { previewLibraryLyric(hit.mediaId); }
          }
        }));
      });
      box.appendChild(sec);
    }

    // 2) 网易云：只有元信息
    const remote = data.remote || [];
    if (remote.length) {
      const sec = document.createElement('div');
      sec.className = 'result-section';
      sec.innerHTML = T('<h3>网易云 · 歌词命中</h3>');
      remote.forEach(function (r) {
        sec.appendChild(snippetItem({
          title: r.title,
          who: r.artist,
          line: r.matched || '',
          at: r.duration,
          primary: T('在曲库找这首歌'),
          onPrimary: function () { findInLibrary(r.title + ' ' + (r.artist || '')); },
          extra: r.page ? { label: T('打开主页'), href: r.page } : null
        }));
      });
      box.appendChild(sec);
    }

    // 3) 歌词库（LRCLIB）
    const library = data.library || [];
    if (library.length) {
      const sec = document.createElement('div');
      sec.className = 'result-section';
      sec.innerHTML = T('<h3>歌词库 · 歌名匹配</h3>');
      library.forEach(function (r) {
        sec.appendChild(snippetItem({
          title: r.trackName,
          who: r.artistName,
          line: r.snippet || (r.matched || []).join(' / '),
          at: r.duration,
          primary: T('拉这份歌词'),
          onPrimary: function () { previewRemoteLyric(r); },
          extra: { label: T('按歌名搜在线音频'), onClick: function () { go('search', { q: r.trackName, mode: 'song' }); } }
        }));
      });
      box.appendChild(sec);
    }

    if (!local.length && !remote.length && !library.length) {
      box.innerHTML += T('<div class="empty"><div class="empty-art">♪</div><h2>没有反查到歌曲</h2>') +
        '<p>' + esc((data.errors && data.errors.length ? data.errors.join('；') : T('试试更完整的一句歌词，或换成歌名搜索。'))) + '</p></div>';
    }
  }

  function snippetItem(o) {
    const box = document.createElement('div');
    box.className = 'snippet-item';
    const main = document.createElement('div');
    main.className = 'snippet-main';
    const song = document.createElement('div');
    song.className = 'snippet-song';
    song.innerHTML = esc(o.title) + (o.who ? '<span class="who">' + esc(o.who) + '</span>' : '');
    main.appendChild(song);
    if (o.line) {
      const line = document.createElement('div');
      line.className = 'snippet-line';
      line.textContent = o.line;
      main.appendChild(line);
    }
    if (o.at) {
      const at = document.createElement('p');
      at.className = 'tiny';
      at.textContent = T('时间点 ') + fmtAt(o.at);
      main.appendChild(at);
    }
    const actions = document.createElement('div');
    actions.className = 'snippet-actions';
    if (o.primary) {
      const b = document.createElement('button');
      b.className = 'mini-btn';
      b.type = 'button';
      b.textContent = o.primary;
      b.addEventListener('click', o.onPrimary);
      actions.appendChild(b);
    }
    if (o.extra) {
      if (o.extra.href) {
        const a = document.createElement('a');
        a.className = 'mini-btn';
        a.href = o.extra.href;
        a.target = '_blank';
        a.rel = 'noopener';
        a.textContent = o.extra.label;
        actions.appendChild(a);
      } else {
        const b = document.createElement('button');
        b.className = 'mini-btn';
        b.type = 'button';
        b.textContent = o.extra.label;
        b.addEventListener('click', o.extra.onClick);
        actions.appendChild(b);
      }
    }
    box.appendChild(main);
    box.appendChild(actions);
    return box;
  }

  function findInLibrary(q) {
    S.q = q.trim();
    S.filter = 'all';
    syncFilters();
    go('library');
    loadLibrary().then(function () {
      if (!S.lib.items.length) toast(T('曲库里没有「') + q + T('」，可以到「搜索」里找在线音源'));
      else toast(T('曲库里找到 ') + S.lib.total + T(' 条匹配'));
    }).catch(function (e) { toastErr(e); });
  }

  async function previewLibraryLyric(id) {
    try {
      const data = await api('/api/lyric/' + encodeURIComponent(id));
      openLyricPreview(data);
    } catch (e) { toastErr(e); }
  }

  async function previewRemoteLyric(r) {
    try {
      const q = new URLSearchParams();
      q.set('track', r.trackName || '');
      q.set('artist', r.artistName || '');
      if (r.albumName) q.set('album', r.albumName);
      if (r.duration) q.set('duration', String(Math.round(r.duration)));
      const data = await api('/api/remote/lyric?' + q.toString());
      openLyricPreview(data, r.trackName + ' · ' + (r.artistName || ''));
    } catch (e) { toastErr(e); }
  }

  function openLyricPreview(data, title) {
    const doc = data && data.doc;
    if (!doc || !doc.cues || !doc.cues.length) {
      toast((data && data.error) || T('这份歌词拉不下来'), true);
      return;
    }
    const html = doc.cues.slice(0, 200).map(function (c) {
      return '<div class="cand" style="display:block"><div class="t">' + fmtTime(c.s) + '  ' + esc(c.t || '') +
        '</div>' + (c.tr ? '<div class="m">' + esc(c.tr) + '</div>' : '') + '</div>';
    }).join('');
    openModal(title || doc.title || T('歌词预览'), '<div>' + html + '</div>' +
      (doc.cues.length > 200 ? T('<p class="tiny">只显示前 200 行</p>') : ''));
  }

  /* 深链：#/player?play=<id>&t=<秒> 直接播放某一首（分享/桌面快捷方式用） */
  function deepPlay(params) {
    if (!params) return false;
    const id = params.get('play');
    if (!id) return false;
    const t = Number(params.get('t') || 0);
    const hit = S.lib.items.find(function (x) { return x.id === id; });
    if (hit) {
      playFromLibrary(id, isFinite(t) ? t : 0);
      return true;
    }
    // 曲库分页后这一条可能还没加载到列表里：单独问一次服务端。
    api('/api/track/' + encodeURIComponent(id)).then(function (d) {
      const e = d && d.item;
      if (!e) throw new Error(T('链接里的曲目不在当前曲库，可能已被移动'));
      S.lib.items = S.lib.items.concat([e]);
      S.lib.total = Math.max(S.lib.total, S.lib.items.length);
      playFromLibrary(id, isFinite(t) ? t : 0);
    }).catch(function (err) {
      toastErr(err || new Error(T('链接里的曲目不在当前曲库，可能已被移动')));
    });
    return true;
  }

  /* ── 本地文件（不写曲库） ───────────────────────────── */
  function extOf(name) {
    const m = String(name).match(/\.([a-z0-9]+)$/i);
    return m ? m[1].toLowerCase() : '';
  }

  function acceptFiles(fileList) {
    const files = Array.prototype.slice.call(fileList || []);
    if (!files.length) return;
    const lyricMap = {};
    files.forEach(function (f) {
      const ext = extOf(f.name);
      if (['lrc', 'srt', 'vtt', 'ass', 'ssa', 'txt'].indexOf(ext) >= 0) {
        const base = f.name.replace(/\.([a-z0-9]+)$/i, '').toLowerCase();
        lyricMap[base] = f;
      }
    });

    const media = [];
    files.forEach(function (f) {
      const ext = extOf(f.name);
      const isAudio = AUDIO_EXT.indexOf(ext) >= 0;
      const isVideo = VIDEO_EXT.indexOf(ext) >= 0;
      if (!isAudio && !isVideo) return;
      const parsed = parseName(f.name);
      const track = {
        key: 'file:' + f.name + ':' + f.size + ':' + f.lastModified,
        kind: isVideo ? 'video' : 'audio',
        url: URL.createObjectURL(f),
        title: parsed.title,
        artist: parsed.artist,
        album: '',
        cover: '',
        duration: 0,
        source: 'file',
        note: fmtSize(f.size),
        _file: f
      };
      const base = f.name.replace(/\.([a-z0-9]+)$/i, '').toLowerCase();
      const lf = lyricMap[base];
      if (lf) {
        media.push(track);
        track._lyricFile = lf;
      } else {
        media.push(track);
      }
    });

    if (!media.length) { toast(T('没有可播放的音频或视频文件'), true); return; }

    const queue = [];
    const jobs = media.map(function (t) {
      const lyricFile = t._lyricFile;
      delete t._lyricFile;
      if (!lyricFile) { queue.push(t); return Promise.resolve(); }
      return lyricFile.text().then(function (text) {
        t.lyricText = text;
        t.lyricExt = extOf(lyricFile.name);
        queue.push(t);
      }).catch(function () { queue.push(t); });
    });
    Promise.all(jobs).then(function () {
      playItem(queue[0], queue, 0);
      toast(T('已打开 ') + queue.length + T(' 个本地文件（不写入曲库）'));
    });
  }

  function defaultDirPlaceholder() {
    const p = $('dir-input');
    if (!p) return;
    const pf = S.config && S.config.platform ? S.config.platform : '';
    if (/win/i.test(pf)) p.placeholder = 'D:\\Music';
    else p.placeholder = T('/Users/you/Music 或 /home/you/Music');
  }

  /* ── 版本自更新（仅桌面版） ─────────────────────────── */
  const UP = { st: null, busy: false, notified: false, checked: false };

  function upWhen(iso) {
    if (!iso) return T('—');
    const d = new Date(iso);
    if (isNaN(d.getTime())) return T('—');
    try { return d.toLocaleString(); } catch (e) { return iso; }
  }

  function upRender(st) {
    const card = $('card-update');
    if (!card || !st) return;
    if (!st.enabled) {
      card.hidden = true;
      if ($('update-chip')) $('update-chip').hidden = true;
      return;
    }
    UP.st = st;
    card.hidden = false;
    $('up-current').textContent = 'v' + (st.current || '—');
    $('up-latest').textContent = st.latest ? ('v' + st.latest + (st.hasUpdate ? ' · ' + T('有新版本') : '')) : T('尚未检查');
    $('up-checked').textContent = upWhen(st.checkedAt);
    const note = $('up-note');
    if (st.error) note.textContent = T('检查失败：') + st.error;
    else if (st.ready) note.textContent = T('新版本 v') + (st.readyVersion || st.latest) + T(' 已下载并校验，重启 app 即可安装；曲库和设置不会动。');
    else if (st.downloading) note.textContent = T('后台正在下载并校验新版本，完成后可一键重启更新。');
    else if (st.hasUpdate) note.textContent = T('可以更新：') + 'v' + (st.current || '') + ' → v' + st.latest + (st.size ? '（' + fmtSize(st.size) + '）' : '');
    else if (st.latest) note.textContent = T('已是最新版本。');
    const apply = $('btn-up-apply');
    if (apply) {
      apply.hidden = !st.hasUpdate || UP.busy;
      apply.disabled = UP.busy;
      apply.textContent = st.ready ? T('重启并更新') : T('下载并更新');
    }
    const chip = $('update-chip');
    if (chip) {
      const ver = st.ready ? st.readyVersion : st.latest;
      if (st.ready || st.hasUpdate) {
        chip.hidden = false;
        chip.textContent = T('新版本 v') + (ver || '') + T(st.ready ? ' · 重启安装' : ' · 查看');
      } else {
        chip.hidden = true;
      }
    }
    const notes = $('up-notes');
    if (notes) {
      const txt = (st.notes || '').trim();
      notes.textContent = txt;
      if ($('up-notes-wrap')) $('up-notes-wrap').hidden = !txt;
    }
  }

  let upPollTimer = 0;
  function upPoll(st) {
    clearTimeout(upPollTimer);
    // 后台下载/自动检查是异步的，页面开着时每 4 秒拉一次快照，直到 ready。
    if (!st || !st.hasUpdate || st.ready || st.error || !S.desktop) return;
    upPollTimer = setTimeout(function () {
      upCheck(false, true);
    }, 4000);
  }

  async function upCheck(refresh, silent) {
    try {
      const st = await api('/api/update' + (refresh ? '?refresh=1' : ''));
      upRender(st);
      upPoll(st);
      if (st && st.hasUpdate && !silent && !UP.notified) {
        UP.notified = true;
        toast(T('发现新版本 v') + st.latest + T('，可在「设置 → 版本更新」里一键更新'));
      }
      if (st && !st.enabled && silent) { const c = $('card-update'); if (c) c.hidden = true; }
      return st;
    } catch (e) {
      const note = $('up-note');
      if (note) note.textContent = T('检查更新失败：') + e.message;
      if (!silent) toastErr(e);
      return null;
    }
  }

  function upWaitRestart(target) {
    const t0 = Date.now();
    const timer = setInterval(async function () {
      if (Date.now() - t0 > 120000) {
        clearInterval(timer);
        const n = $('up-note');
        if (n) n.textContent = T('等待重启超时，请手动重新打开 mplay。');
        return;
      }
      try {
        const r = await fetch('/api/version', { cache: 'no-store' });
        if (!r.ok) return;
        const j = await r.json();
        const v = j && j.version;
        if (v && v !== (UP.st && UP.st.current)) {
          clearInterval(timer);
          const n = $('up-note');
          if (n) n.textContent = T('已更新到 v') + v + T('，正在刷新界面…');
          setTimeout(function () { location.reload(); }, 800);
        }
      } catch (e) { /* 服务正在重启，继续等 */ }
    }, 1500);
  }

  async function upApply() {
    if (UP.busy) return;
    const btn = $('btn-up-apply');
    if (!btn) return;
    UP.busy = true;
    btn.disabled = true;
    const label = btn.textContent;
    const ready = !!(UP.st && UP.st.ready);
    btn.textContent = T(ready ? '正在重启…' : '正在下载…');
    const note = $('up-note');
    if (note) note.textContent = T(ready
      ? '安装包已下载并通过校验，正在覆盖并重启…'
      : '正在下载安装包并校验 SHA256，完成后会自动重启，请稍候（约 10–30 秒）。');
    try {
      const r = await api('/api/update', { method: 'POST' });
      if (note) note.textContent = (r && r.message) || T('已写入新版本，正在重启…');
      btn.textContent = T('等待重启…');
      upWaitRestart(r && r.to);
    } catch (e) {
      UP.busy = false;
      btn.disabled = false;
      btn.textContent = label;
      if (note) note.textContent = T('更新失败：') + e.message;
      toastErr(e);
      upCheck(true, true);
    }
  }

  function upInit() {
    if ($('btn-up-check')) {
      $('btn-up-check').addEventListener('click', function () {
        const b = this;
        b.disabled = true;
        const t = b.textContent;
        b.textContent = T('检查中…');
        upCheck(true).finally(function () {
          b.disabled = false;
          b.textContent = t;
        });
      });
    }
    if ($('btn-up-apply')) $('btn-up-apply').addEventListener('click', function () { upApply(); });
    if ($('update-chip')) $('update-chip').addEventListener('click', function () {
      if (location.hash !== '#/settings') location.hash = '#/settings';
    });
  }

  /* ── 设置 ─────────────────────────────────────────── */
  async function loadConfig() {
    try {
      S.config = await api('/api/config');
      S.desktop = !!S.config.desktop;
      if (S.desktop) setTimeout(function () { upCheck(false, true); }, 900);
      // 浏览器还没有本地语言选择时，沿用服务端配置的语言
      const saved = LS.get('lang', '');
      const srv = S.config.language === 'zh-CN' || S.config.language === 'zh' ? 'zh' : 'en';
      if (!saved && srv !== S.lang) {
        LS.set('lang', srv);
        setTimeout(function () { location.reload(); }, 30);
        return;
      }
      // authToken 是可选能力，不再在启动时提示或拦截浏览/播放。
    } catch (e) {
      if (e.auth) {
        S.config = null;
      }
      if (!e.auth) toast(T('实例配置读取失败：') + e.message, true);
    }
    renderSettings();
    renderSettingsDirs();
    paintWatchChip(S.config && S.config.watch);
  }

  /* ── 酷我爬虫（v2.1.1）──────────────────────────────
     后端 Start 立刻返回，这里只负责轮询状态和展示分片。 */
  let crawlTimer = 0;
  function fmtBytes(n) {
    n = Number(n) || 0;
    if (n >= 1 << 30) return (n / (1 << 30)).toFixed(2) + ' GB';
    if (n >= 1 << 20) return (n / (1 << 20)).toFixed(1) + ' MB';
    if (n >= 1024) return (n / 1024).toFixed(0) + ' KB';
    return n + ' B';
  }
  function paintCrawl(st) {
    if (!st || st.supported === false) {
      if ($('crawl-state')) $('crawl-state').textContent = T('未启用');
      return;
    }
    const store = st.store || {};
    const shards = store.shards || [];
    if ($('crawl-state')) {
      $('crawl-state').textContent = st.running
        ? T('抓取中') + ' · ' + (st.queryIndex || 0) + '/' + (st.queryTotal || 0) + T(' 关键词')
        : (st.finishNote ? T('已结束') + ' · ' + T(st.finishNote) : T('空闲'));
    }
    if ($('crawl-query')) {
      $('crawl-query').textContent = st.query
        ? st.query + ' · ' + T('第 ') + (st.page || 0) + '/' + (st.pages || 0) + T(' 页')
        : '—';
    }
    if ($('crawl-saved')) {
      $('crawl-saved').textContent = (st.saved || 0) + ' / ' + (st.fetched || 0) +
        (st.skipped ? ' · ' + T('去重 ') + st.skipped : '') + (st.errors ? ' · ' + T('错误 ') + st.errors : '');
    }
    if ($('crawl-shards')) {
      $('crawl-shards').textContent = shards.length + T(' 片 · ') + fmtBytes(store.bytes || 0) +
        ' / ' + fmtBytes(store.maxBytes || 0) + T('（单片上限）');
    }
    if ($('crawl-dir')) $('crawl-dir').textContent = store.total != null
      ? (T('共 ') + store.total + T(' 条 · ') + (store.dir || '')) : '—';
    const list = $('crawl-shard-list');
    if (list) {
      list.innerHTML = '';
      shards.slice().reverse().forEach(function (sh) {
        const row = document.createElement('div');
        row.className = 'crawl-shard' + (sh.full ? ' is-full' : '');
        row.innerHTML = '<span class="name">' + esc(sh.name) + '</span>' +
          '<span class="bytes">' + fmtBytes(sh.bytes) + '</span>' +
          '<span class="count">' + (sh.count || 0) + T(' 条') + '</span>';
        list.appendChild(row);
      });
    }
    const start = $('btn-crawl-start');
    const stop = $('btn-crawl-stop');
    if (start) start.disabled = !!st.running;
    if (stop) stop.disabled = !st.running;
  }
  async function refreshCrawl() {
    try { paintCrawl(await api('/api/crawl/status')); } catch (e) { /* 轮询失败静默 */ }
  }
  function startCrawlPoll() {
    if (crawlTimer) return;
    refreshCrawl();
    crawlTimer = setInterval(function () {
      if (S.view !== 'settings') { clearInterval(crawlTimer); crawlTimer = 0; return; }
      refreshCrawl();
    }, 2000);
  }

  function renderSettings() {
    const c = S.config || {};
    startCrawlPoll();
    // 频谱参数按当前插件动态生成；插件是懒加载的，等它的块到了再画。
    if (VIZ && VIZ.ensure) {
      Promise.resolve(VIZ.ensure(S.vizStyle || VIZ.defaultId)).then(renderVizParams).catch(function () {});
    } else {
      renderVizParams();
    }

    const set = function (id, val) {
      const el = $(id);
      if (!el) return;
      el.checked = !!val;
    };
    set('sw-lrclib', c.enableLRCLIB);
    set('sw-kugou', c.enableKugou);
    set('sw-netease-source', c.enableNeteaseSource);
    set('sw-netease', c.enableNeteaseLyric);
    set('sw-sidecar', c.writeSidecar);
    set('sw-itunes', c.enableITunes);
    set('sw-archive', c.enableArchive);
    set('sw-kuwo', c.enableKuwo !== false);
    set('sw-netease-search', c.enableNeteaseSearch !== false);
    set('sw-kugou-search', c.enableKugouSearch !== false);
    set('sw-gequbao', c.enableGequbao !== false);
    set('sw-auto-dl', c.autoSaveKuwoSearch !== false);

    if ($('in-os-key') && !$('in-os-key').dataset.touched) {
      $('in-os-key').placeholder = c.subtitlesConfigured ? T('已配置（留空保持不变）') : T('未配置，视频无同名字幕时不会去字幕库检索');
    }
    if ($('in-jamendo') && !$('in-jamendo').dataset.touched) {
      $('in-jamendo').placeholder = c.jamendoConfigured ? T('已配置（留空保持不变）') : T('未配置');
    }
    if ($('in-sources') && !$('in-sources').dataset.touched) {
      $('in-sources').value = c.sources && c.sources.length ? JSON.stringify(c.sources, null, 2) : '';
    }
    if ($('in-token') && !$('in-token').dataset.touched) {
      $('in-token').placeholder = c.authRequired ? T('已设置（仅远程写），留空保持不变') : T('未设置：远程只能读');
    }
    if ($('client-token-hint')) {
      $('client-token-hint').textContent = S.token
        ? (T('这台浏览器已保存令牌（末四位 ') + S.token.slice(-4) + T('），请求会自动带上；要换一台设备时在那台上也填一次。'))
        : (c.authRequired
          ? T('这台实例设置了令牌，只影响远程写操作；浏览和播放不需要它。')
          : T('这台实例没有设令牌；浏览和播放开放，远程修改设置才会被拒绝。'));
    }
    if ($('in-peers') && !$('in-peers').dataset.touched) {
      $('in-peers').value = (c.peers || [])
        .filter(function (p) { return p.url && !p.discovered; })
        .map(function (p) { return p.name + '=' + p.url; }).join('\n');
    }
    if ($('in-node-name') && !$('in-node-name').dataset.touched) {
      $('in-node-name').value = c.nodeName || '';
    }
    if ($('tag-peers')) {
      const list = c.peers || [];
      const on = list.filter(function (p) { return p.online; }).length;
      $('tag-peers').textContent = !list.length ? T('未配置') : (on + ' / ' + list.length + T(' 在线'));
    }
    if ($('share-hint')) {
      const w = c.swarm || {};
      $('share-hint').textContent = T('正在共享：在线 ') + (w.online || 1) + T(' 台里 ') + (w.sharing || 1) + T(' 台在共享。');
      if ($('tag-share')) $('tag-share').textContent = T('自动共享中');
    }
    if ($('peers-hint')) {
      const list = c.peers || [];
      $('peers-hint').textContent = !list.length
        ? T('没配也可以正常用，只是列表只有本机曲库。')
        : list.map(function (p) {
            return p.name + ' · ' + (p.online ? (T('在线 ') + p.count + T(' 首')) : (T('离线：') + T(p.error || T('连不上'))));
          }).join('；');
    }
    set('sw-autocache', c.autoCacheLyrics !== false);
    if ($('tag-cache')) $('tag-cache').textContent = c.autoCacheLyrics === false ? T('已关闭') : T('自动');

    // 防锁屏/休眠只在 macOS 上有意义：其他平台整张卡直接藏掉。
    const awakeOK = c.keepAwakeSupported !== false;
    set('sw-awake', awakeOK && c.keepAwake);
    if ($('card-awake')) $('card-awake').style.display = awakeOK ? '' : 'none';
    if ($('tag-awake')) {
      $('tag-awake').textContent = !c.keepAwake ? T('已关闭')
        : (c.keepAwakeActive ? T('已生效') : T('未生效'));
      $('tag-awake').className = 'tag' + (c.keepAwakeActive ? ' tag-on' : '');
    }

    if ($('awake-hint')) {
      $('awake-hint').textContent = !c.keepAwake
        ? T('关闭时：锁屏不影响后台服务，但系统空闲睡眠或合盖后进程会被挂起、端口不再应答。')
        : (c.keepAwakeActive
          ? T('caffeinate 正在持有电源断言：屏幕不会休眠、屏保不会启动，空闲与合盖也不会睡。')
          : T('开关已打开但断言没生效：') + (c.keepAwakeError || T('caffeinate 未启动')));
    }
    set('sw-ai', c.aiIdentify);
    set('sw-ai-audio', c.aiUploadAudio);
    if ($('tag-ai')) {
      $('tag-ai').textContent = !c.aiIdentify ? T('未启用') : (c.aiConfigured ? T('已启用') : T('缺 API Key'));
    }
    if ($('in-ai-base') && !$('in-ai-base').dataset.touched) $('in-ai-base').value = c.aiBaseUrl || '';
    if ($('in-ai-model') && !$('in-ai-model').dataset.touched) $('in-ai-model').value = c.aiModel || '';
    if ($('in-ai-key') && !$('in-ai-key').dataset.touched) {
      $('in-ai-key').placeholder = c.aiConfigured ? T('已配置（留空保持不变）') : T('未配置');
    }
    if ($('ai-hint')) {
      $('ai-hint').textContent = c.aiIdentify
        ? (c.aiConfigured ? T('AI 识别已启用；音频片段上传：') + (c.aiUploadAudio ? T('允许') : T('关闭')) : T('已开启但还没有 Key，识别会退回本地规则 + 歌词库校验'))
        : T('当前只走本地规则 + 歌词库校验，不调用任何外部 AI。');
    }

    const kv = $('server-kv');
    kv.innerHTML = '';
    const rows = [
      [T('监听地址'), c.addr || ''],
      [T('配置文件'), c.configPath || ''],
      [T('局域网'), c.allowLan ? T('允许') : T('仅本机')],
      [T('服务端令牌'), c.authRequired ? T('已启用（仅远程写）') : T('未启用')],
      [T('桌面模式'), c.desktop ? T('是（urlbox 内嵌）') : T('否（浏览器访问）')],
      [T('本机播放器'), S.desktop ? T('可用') : T('Web 模式不可用')],
      [T('DLNA 投送'), T('查询中…')]
    ];
    rows.forEach(function (r) {
      const k = document.createElement('div');
      k.className = 'k';
      k.textContent = r[0];
      const v = document.createElement('div');
      v.className = 'v';
      v.textContent = r[1];
      kv.appendChild(k);
      kv.appendChild(v);
      if (r[0] === T('DLNA 投送')) {
        // v3.4.2：DLNA 的地址/原因只有后端知道，单独拉一次再回填。
        api('/api/dlna/status').then(function (d) {
          v.textContent = d.enabled ? (T('已开启 · ') + d.description) : (d.reason || T('未开启'));
          if (d.hint) v.title = d.hint;
        }).catch(function () { v.textContent = T('未开启'); });
      }
    });

    $('btn-reveal').hidden = !S.desktop;
    $('btn-open-player').hidden = !S.desktop;
    $('btn-clear-files').hidden = !S.files.length;
    layoutSettingsMasonry(true);
    // 设置页里有模块直接注入的 HTML，渲染后再本地化一次；模块稍后插入的再补一次。
    if (I18N && I18N.localizeDOM && $('view-settings')) {
      I18N.localizeDOM($('view-settings'));
      setTimeout(function () { if ($('view-settings')) I18N.localizeDOM($('view-settings')); }, 350);
    }
  }

  function renderSettingsDirs() {
    const list = $('dir-list');
    if (!list) return;
    list.innerHTML = '';
    const dirs = (S.config && S.config.mediaDirs) || S.lib.roots || [];
    $('tag-dirs').textContent = dirs.length + T(' 个');
    if (!dirs.length) {
      list.innerHTML = T('<li class="none">还没有目录，添加一个就会自动扫描</li>');
      return;
    }
    dirs.forEach(function (d) {
      const li = document.createElement('li');
      const span = document.createElement('span');
      span.textContent = d;
      const rm = document.createElement('button');
      rm.className = 'rm';
      rm.type = 'button';
      rm.textContent = T('移除');
      rm.disabled = dirsSaving; // 保存中重绘出来的新按钮也要保持禁用
      rm.addEventListener('click', function () { removeDir(d); });
      li.appendChild(span);
      li.appendChild(rm);
      list.appendChild(li);
    });
  }

  async function patchConfig(patch, done) {
    try {
      S.config = await api('/api/config', { method: 'POST', body: patch });
      renderSettings();
      renderSettingsDirs();
      if (done) done(null);
    } catch (e) {
      toastErr(e || new Error(T('保存失败')));
      if (done) done(e);
    }
  }

  // 连续点「移除」时，闭包里那份 dirs 是上一次渲染的快照：
  // 两次请求都基于同一份旧数组，后到的会把先前的删除覆盖回去。所以这里
  // 每次都从最新配置重算，并且在保存期间锁住按钮，避免并发 POST。
  let dirsSaving = false;

  function setDirButtonsDisabled(v) {
    const list = $('dir-list');
    if (!list) return;
    Array.prototype.forEach.call(list.querySelectorAll('button.rm'), function (b) { b.disabled = v; });
  }

  function removeDir(d) {
    if (dirsSaving) return;
    const cur = ((S.config && S.config.mediaDirs) || []).slice();
    const i = cur.indexOf(d);
    if (i < 0) return;
    cur.splice(i, 1);
    saveDirs(cur);
  }

  function saveDirs(dirs) {
    if (dirsSaving) return;
    dirsSaving = true;
    setDirButtonsDisabled(true);
    patchConfig({ mediaDirs: dirs }, function (err) {
      if (err) {
        dirsSaving = false;
        setDirButtonsDisabled(false);
        return;
      }
      // 成功后多锁 300ms：列表重排后按钮位置会变，手快的人第二下很容易
      // 点到「下一行」把另一个目录也删了。这段时间内忽略后续点击。
      setTimeout(function () {
        dirsSaving = false;
        setDirButtonsDisabled(false);
      }, 300);
      toast(T('已更新媒体目录，正在后台扫描'));
      setTimeout(function () { loadLibrary().catch(function () {}); }, 800);
    });
  }

  /* ── 弹层 ─────────────────────────────────────────── */
  function openModal(title, html) {
    $('modal-title').textContent = title;
    $('modal-body').innerHTML = html;
    $('modal').hidden = false;
  }
  function closeModal() { $('modal').hidden = true; }

  function openCandidates() {
    const item = S.current;
    if (!item) return;
    if (!item.mediaId) { toast(T('在线曲目没有候选歌词列表，可以直接点「重拉」')); return; }
    api('/api/lyric/' + encodeURIComponent(item.mediaId) + '/candidates').then(function (data) {
      const cands = data.candidates || [];
      if (!cands.length) {
        openModal(T('在线歌词候选'), '<p class="tiny">' + esc((data && data.error) || T('没有候选，确认设置里的 LRCLIB 已开启')) + '</p>');
        return;
      }
      openModal(T('挑一份歌词'), '<div id="cand-list"></div>');
      const box = $('cand-list');
      cands.forEach(function (c) {
        const row = document.createElement('div');
        row.className = 'cand';
        row.innerHTML = '<div><div class="t">' + esc(c.trackName) + '</div>' +
          '<div class="m">' + esc([c.artistName, c.albumName, c.duration ? fmtTime(c.duration) : '', c.hasSynced ? T('同步') : T('文本'), T('评分 ') + (c.score || 0).toFixed(2)].filter(Boolean).join(' · ')) + '</div></div>';
        const b = document.createElement('button');
        b.className = 'pick';
        b.type = 'button';
        b.textContent = T('用这份');
        b.addEventListener('click', function () {
          closeModal();
          loadLyricFor(S.current, true, c.id);
          toast(T('已改用候选：') + c.trackName);
        });
        row.appendChild(b);
        box.appendChild(row);
      });
    }).catch(function (e) { toastErr(e); });
  }

  function openTrackMenu(id) {
    const e = S.lib.items.find(function (x) { return x.id === id; });
    if (!e) return;
    const rows = [];
    rows.push([T('播放'), function () { playFromLibrary(e.id); }]);
    rows.push([T('添加到播放列表…'), function () {
      const ids = S.picked.has(e.id) ? pickIDs() : [e.id];
      window.MPList.pick(ids);
    }]);
    rows.push([T('重新拉取歌词'), function () { playFromLibrary(e.id); setTimeout(function () { loadLyricFor(S.current, true, 0); }, 400); }]);
    if (S.desktop) rows.push([T('在文件夹中显示'), function () { api('/api/open', { method: 'POST', body: { id: e.id, action: 'reveal' } }).catch(function (x) { toast(x.message, true); }); }]);
    if (S.desktop) rows.push([T('用系统播放器打开'), function () { api('/api/open', { method: 'POST', body: { id: e.id, action: 'player' } }).catch(function (x) { toast(x.message, true); }); }]);
    rows.push([T('复制播放地址'), function () {
      const url = withToken(location.origin + '/media/' + e.id);
      navigator.clipboard.writeText(url).then(function () { toast(T('已复制')); }, function () { toast(url); });
    }]);
    const html = rows.map(function (r, i) { return '<button class="cand" style="width:100%;cursor:pointer" data-i="' + i + '"><div class="t">' + esc(r[0]) + '</div></button>'; }).join('');
    openModal(e.title || e.name, html);
    $$('#modal-body .cand').forEach(function (b) {
      b.addEventListener('click', function () {
        closeModal();
        rows[Number(b.dataset.i)][1]();
      });
    });
  }

  /* ── 播放清单 ───────────────────────────────────────
     清单就是当前播放队列。里面的搜索是纯前端模糊过滤：只筛展示的那几行，
     序号仍是队列里的真实位置，点哪行就跳到哪首，不影响下一页/上一页的顺序。 */
  function openQueue() {
    if (!S.queue.length) { toast(T('还没有播放清单')); return; }
    openModal(T('播放清单'),
      '<div class="queue-bar"><input id="queue-q" type="search" class="queue-q" placeholder="' +
      esc(T('在清单里模糊搜索')) + '" aria-label="' + esc(T('在清单里搜索')) + '"></div>' +
      '<div class="queue-count tiny" id="queue-count"></div>' +
      '<div class="queue-list" id="queue-list"></div>');
    const box = $('queue-q');
    const paint = function () {
      const q = box ? box.value : '';
      const rows = fuzzyFilter(q, S.queue.map(function (it, i) { return { it: it, i: i }; }), function (r) {
        return [r.it.title, r.it.artist, r.it.album];
      });
      const list = $('queue-list');
      if (!list) return;
      const cnt = $('queue-count');
      if (cnt) cnt.textContent = T('共 ') + S.queue.length + T(' 首') + (String(q || '').trim() ? ' · ' + T('显示 ') + rows.length : '');
      if (!rows.length) {
        list.innerHTML = T('<p class="tiny queue-empty">清单里没有匹配的歌</p>');
        return;
      }
      list.innerHTML = rows.map(function (r) {
        const it = r.it;
        const on = r.i === S.qi ? ' is-on' : '';
        return '<button class="cand queue-row' + on + '" type="button" data-qi="' + r.i + '">' +
          '<span class="qi">' + (r.i + 1) + '</span>' +
          '<span class="qmeta"><span class="t">' + esc(it.title || '') + '</span>' +
          '<span class="m">' + esc(it.artist || T('未知歌手')) + '</span></span>' +
          '<span class="qdur">' + (it.duration ? fmtTime(it.duration) : '') + '</span>' +
          '</button>';
      }).join('');
      $$('#queue-list .queue-row').forEach(function (b) {
        b.addEventListener('click', function () {
          const qi = Number(b.dataset.qi);
          closeModal();
          // 在曲库/搜索页点清单不该被踢回播放页
          playItem(S.queue[qi], S.queue, qi, undefined, { keepView: S.view !== 'player' });
        });
      });
    };
    if (box) {
      let timer = 0;
      box.addEventListener('input', function () {
        clearTimeout(timer);
        timer = setTimeout(paint, 100);
      });
      box.addEventListener('keydown', function (ev) {
        if (ev.key !== 'Enter') return;
        ev.preventDefault();
        clearTimeout(timer);
        const first = document.querySelector('#queue-list .queue-row');
        if (first) first.click();  // 回车直接播第一条匹配
      });
    }
    paint();
  }

  function openCurrentMenu() {
    const item = S.current;
    if (!item) { toast(T('先播放一首')); return; }
    const rows = [
      [T('播放清单'), function () { openQueue(); }],
      [T('复制播放地址'), function () {
        navigator.clipboard.writeText(item.url).then(function () { toast(T('已复制')); }, function () { toast(item.url); });
      }],
      [T('导出歌词 LRC'), exportLRC],
      [T('重新拉取歌词'), function () { loadLyricFor(item, true, 0); }]
    ];
    if (item.mediaId && S.desktop) rows.push([T('在文件夹中显示'), function () {
      api('/api/open', { method: 'POST', body: { id: item.mediaId, action: 'reveal' } }).catch(function (x) { toast(x.message, true); });
    }]);
    if (item.mediaId && S.desktop) rows.push([T('用系统播放器打开'), function () {
      api('/api/open', { method: 'POST', body: { id: item.mediaId, action: 'player' } }).catch(function (x) { toast(x.message, true); });
    }]);
    if (!item.mediaId) rows.push([T('在浏览器里打开来源页'), function () {
      if (item.page) window.open(item.page, '_blank', 'noopener');
      else toast(T('这条在线结果没有来源页'));
    }]);
    const html = rows.map(function (r, i) { return '<button class="cand" style="width:100%;cursor:pointer" data-i="' + i + '"><div class="t">' + esc(r[0]) + '</div></button>'; }).join('');
    openModal(item.title || T('播放器操作'), html);
    $$('#modal-body .cand').forEach(function (b) {
      b.addEventListener('click', function () {
        closeModal();
        rows[Number(b.dataset.i)][1]();
      });
    });
  }

  function exportLRC() {
    if (!S.doc) { toast(T('当前没有歌词可导出'), true); return; }
    const text = LV.toLRC(S.current && S.current.title, S.current && S.current.artist);
    const blob = new Blob([text], { type: 'text/plain;charset=utf-8' });
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = ((S.current && S.current.title) || 'lyrics') + '.lrc';
    a.click();
    setTimeout(function () { URL.revokeObjectURL(a.href); }, 1000);
  }

  /* 重新扫描：以前是点完 1.2 秒重新拉一次列表，曲库大时扫描还没结束，
     拿到的还是旧数据，看着就像「新歌没加进来」。现在轮询 stats，等 scanning
     真的变 false 才刷新；条数变多了就把排序切到「最近添加」，让新歌出现在第一屏。 */
  async function runRescan() {
    const before = S.lib.stats && typeof S.lib.stats.total === 'number' ? S.lib.stats.total : S.lib.total;
    const btn = $('btn-rescan');
    if (btn) btn.disabled = true;
    try {
      const startedAt = Date.now();
      const wait = S.wsOpen ? waitForScan(60000, startedAt) : null;
      await api('/api/library/scan', { method: 'POST' });
      toast(T('正在重新扫描…'));
      if (wait) {
        const ev = await wait;
        if (!ev) { toast(T('扫描还没结束，稍后会自动刷新')); return; }
        const added = ev.added || 0;
        if (added > 0) {
          S.sort = 'newest';
          LS.set('sort', S.sort);
          const sel = $('lib-sort');
          if (sel) sel.value = S.sort;
        }
        await loadLibrary();
        const ms = Math.round((ev.at || Date.now()) - startedAt);
        let msg = added > 0
          ? (T('扫描完成：新增 ') + added + T(' 条，已切到「最近添加」'))
          : T('扫描完成，没有发现新文件');
        if (ev.removed > 0) msg += T('，移除 ') + ev.removed + T(' 条');
        msg += T('（用时 ') + ms + T(' 毫秒）');
        if (ev.skipped > 0) msg += T('（找到 ') + ev.found + T(' 个文件，') + ev.skipped + T(' 个未变化直接复用）');
        toast(msg);
        // 扫描只会丢掉目录里找不到的；固定条目/无权限文件要另外探一次。
        probeMissing({ reload: false });
        return;
      }
      // 没有 WebSocket（老浏览器/反代禁用 upgrade）时退回轮询。
      const deadline = Date.now() + 180000;
      let scanning = true;
      while (Date.now() < deadline) {
        await new Promise(function (r) { setTimeout(r, 400); });
        try {
          const st = await api('/api/stats');
          scanning = !!st.scanning;
          if (!scanning) {
            const added = (st.total || 0) - before;
            const skipped = st.scanSkipped || 0;
            const found = st.scanFound || 0;
            if (added > 0) {
              // 新增的歌按标题排可能落在几百名之后，直接切到「最近添加」最直观。
              S.sort = 'newest';
              LS.set('sort', S.sort);
              const sel = $('lib-sort');
              if (sel) sel.value = S.sort;
            }
            await loadLibrary();
            let msg = added > 0
              ? (T('扫描完成：新增 ') + added + T(' 条，已切到「最近添加」'))
              : T('扫描完成，没有发现新文件');
            if (skipped > 0) msg += T('（找到 ') + found + T(' 个文件，') + skipped + T(' 个未变化直接复用）');
            toast(msg);
            probeMissing({ reload: false });
            return;
          }
        } catch (e) { /* 扫描期间接口抖动不算失败，继续等 */ }
      }
      await loadLibrary();
      toast(T('扫描还没结束，稍后会自动刷新'));
    } catch (e) {
      toastErr(e);
    } finally {
      if (btn) btn.disabled = false;
    }
  }

  /* ── 事件绑定 ─────────────────────────────────────── */
  function syncFilters() {
    $$('#lib-tiles .tile').forEach(function (t) {
      t.classList.toggle('is-on', t.dataset.filter === S.filter);
    });
  }

  /* v2.2.7：各页标题 + 统计摘要整块吸顶（列表 / 收藏 / 搜索 / 单张列表 / 设置），
     长内容滚动时页头与「共 N 首」一类信息始终可见。曲库由 #lib-pin 统一处理。 */
  function bindViewHeads() {
    const heads = Array.prototype.slice.call(document.querySelectorAll('.view > .view-head'));
    const searchPin = $('search-pin');
    if (!heads.length && !searchPin) return;
    let raf = 0;
    const update = function () {
      raf = 0;
      const hh = parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--header-h')) || 64;
      heads.forEach(function (head) {
        const view = head.closest('.view');
        const stuck = view && !view.hidden &&
          head.getBoundingClientRect().top <= hh + 12 && window.scrollY > 8;
        head.classList.toggle('is-stuck', stuck);
      });
      if (searchPin) {
        const view = $('view-search');
        const stuck = view && !view.hidden &&
          searchPin.getBoundingClientRect().top <= hh + 12 && window.scrollY > 8;
        searchPin.classList.toggle('is-stuck', stuck);
      }
    };
    window.addEventListener('scroll', function () { if (!raf) raf = requestAnimationFrame(update); }, { passive: true });
    window.addEventListener('resize', update);
    update();
  }

  /* v2.2.6：曲库页头 / 筛选 / 对端状态整块吸顶；只在真正吸住时加深背景。 */
  function bindLibraryPin() {
    const pin = $('lib-pin');
    if (!pin) return;
    let raf = 0;
    const update = function () {
      raf = 0;
      const view = $('view-library');
      const hh = parseFloat(getComputedStyle(document.documentElement).getPropertyValue('--header-h')) || 64;
      const top = pin.getBoundingClientRect().top;
      pin.classList.toggle('is-stuck', !view.hidden && top <= hh + 12 && window.scrollY > 8);
    };
    window.addEventListener('scroll', function () { if (!raf) raf = requestAnimationFrame(update); }, { passive: true });
    window.addEventListener('resize', update);
    update();
  }

  /* v2.2.5：设置页按「最短栏目」重新分栏，卡片按自身高度紧密堆叠，
     不再出现 CSS 多列因卡片不可拆而一边高一边低、整行留白的问题。 */
  let settingsMasonryTimer = 0;
  function layoutSettingsMasonry() {
    const view = $('view-settings');
    const box = view && view.querySelector('.cards');
    if (!box) return;
    // 旧的 JS 分栏（masonry-col）在内部滚动容器里会量到 0 宽度，直接把卡片
    // 还原成普通子节点，分栏交给 CSS grid。
    if (box.querySelector('.masonry-col')) {
      const cards = Array.prototype.slice.call(box.querySelectorAll('.card'));
      box.textContent = '';
      cards.forEach(function (c) { box.appendChild(c); });
    }
    box.classList.remove('is-masonry');
  }
  function scheduleSettingsMasonry() {
    if (settingsMasonryTimer) clearTimeout(settingsMasonryTimer);
    settingsMasonryTimer = setTimeout(function () {
      settingsMasonryTimer = 0;
      layoutSettingsMasonry(false);
    }, 80);
  }

  /* v2.2.4：所有按钮 / 卡片 / 曲库行的指针跟随柔光。
     只写 CSS 变量，不挂事件到具体元素，列表重渲染后也自动生效。 */
  function bindPointerGlow() {
    if (window.matchMedia && window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    const SEL = '.btn,.chip,.ico,.tile,.tile-play,.track-row,.card,.pl-row,.chat-chip,.chat-off,.watch-chip,.dir-list li,.pl-rm';
    let cur = null, mx = '50%', my = '50%', raf = 0;
    const flush = function () {
      raf = 0;
      if (!cur) return;
      cur.style.setProperty('--mx', mx);
      cur.style.setProperty('--my', my);
    };
    document.addEventListener('pointermove', function (ev) {
      const t = ev.target && ev.target.closest ? ev.target.closest(SEL) : null;
      if (!t) { cur = null; return; }
      const r = t.getBoundingClientRect();
      if (!r.width || !r.height) return;
      cur = t;
      mx = ((ev.clientX - r.left) / r.width * 100).toFixed(1) + '%';
      my = ((ev.clientY - r.top) / r.height * 100).toFixed(1) + '%';
      if (!raf) raf = requestAnimationFrame(flush);
    }, { passive: true });
  }


  // 歌曲列表视图：区块 / 列表，记住用户选择，和文件管理器一样可切换。
  // 手机端固定条目模式，不受桌面端保存的区块偏好影响。
  // 默认一律列表视图：之前存过 grid 的老用户也迁一次（迁移标记只认一次，之后仍可手动切回区块）
  let songView = LS.get('songView', 'list') === 'list' ? 'list' : 'grid';
  if (!LS.get('songViewDefaultList') && songView !== 'list') {
    songView = 'list';
    LS.set('songView', 'list');
  }
  LS.set('songViewDefaultList', '1');
  const songViewMQ = window.matchMedia ? window.matchMedia('(max-width: 760px)') : { matches: false };
  function applySongView(v) {
    if (v) {
      songView = v === 'list' ? 'list' : 'grid';
      LS.set('songView', songView);
    }
    const effective = songViewMQ.matches ? 'list' : songView;
    document.body.setAttribute('data-song-view', effective);
    $$('.song-view-switch [data-song-view]').forEach(function (b) {
      const on = b.dataset.songView === effective;
      b.classList.toggle('is-on', on);
      b.setAttribute('aria-pressed', on ? 'true' : 'false');
    });
  }

  function fillSongViewSwitches() {
    const proto = $('song-view-switch');
    if (!proto) return;
    $$('.song-view-switch').forEach(function (box) {
      if (!box.querySelector('[data-song-view]')) box.innerHTML = proto.innerHTML;
    });
  }

  function bind() {
    fillSongViewSwitches();
    document.addEventListener('click', function (ev) {
      const btn = ev.target.closest('.song-view-switch [data-song-view]');
      if (!btn) return;
      applySongView(btn.dataset.songView);
    });
    if (songViewMQ.addEventListener) songViewMQ.addEventListener('change', function () { applySongView(); });
    else if (songViewMQ.addListener) songViewMQ.addListener(function () { applySongView(); });
    applySongView();
    $('search-form').addEventListener('submit', function (ev) {
      ev.preventDefault();
      submitSearch($('q').value, S.searchMode);
    });

    const searchInput = $('q'), searchClear = $('search-clear');
    if (searchInput) {
      searchInput.addEventListener('input', function () {
        syncSearchClear();
        renderSearchHistory(searchInput.value);
      });
      searchInput.addEventListener('focus', function () {
        syncSearchClear();
        renderSearchHistory(searchInput.value);
      });
      searchInput.addEventListener('keydown', function (ev) {
        if (ev.key === 'Escape') hideSearchHistory();
      });
    }
    if (searchClear) searchClear.addEventListener('click', function () {
      if (!searchInput) return;
      searchInput.value = '';
      syncSearchClear();
      hideSearchHistory();
      searchInput.focus();
    });
    document.addEventListener('click', function (ev) {
      if (ev.target.closest && !ev.target.closest('.searchbox') && !ev.target.closest('#search-history')) {
        hideSearchHistory();
      }
    });
    window.addEventListener('resize', function () {
      if (!$('search-history').hidden) fitSearchHistory();
    });
    syncSearchClear();

    const applyFilter = function (f) {
      S.filter = f || 'all';
      syncFilters();
      loadLibrary().catch(function (e) { toastErr(e); });
    };
    // 用事件委托：点 ▶、点 ▶ 里的 svg、点到按钮边缘都能命中，不再依赖逐个绑定
    const tiles = $('lib-tiles');
    if (tiles) {
      tiles.addEventListener('click', function (ev) {
        const play = ev.target.closest ? ev.target.closest('.tile-play') : null;
        if (play) {
          ev.preventDefault();
          ev.stopPropagation();
          playCollection(play.dataset.play, play.dataset.collection);
          return;
        }
        const main = ev.target.closest ? ev.target.closest('.tile-main') : null;
        if (main) applyFilter(main.dataset.filter);
      });
    }

    // 曲库列表自己是滚动容器：监听它的 scroll，而不是不会滚动的 window。
    // 距底部 700px 就提前拉下一页，滚动时几乎不会看到空档。
    const libScroll = $('lib-scroll');
    if (libScroll) {
      libScroll.addEventListener('scroll', function () {
        if (S.view !== 'library' || S.lib.loadingMore) return;
        if (String(S.localQ || '').trim()) return;
        if (S.lib.items.length >= S.lib.total) return;
        const remain = libScroll.scrollHeight - libScroll.scrollTop - libScroll.clientHeight;
        if (remain < 700) loadMoreLibrary();
      }, { passive: true });
    }
    // 不再在 resize 时偷偷补页：每页就是 11 首，要更多就点「加载更多」或滚到底

    $('lib-sort').value = S.sort;
    $('lib-sort').addEventListener('change', function () {
      S.sort = this.value;
      LS.set('sort', S.sort);
      loadLibrary().catch(function (e) { toastErr(e); });
    });

    // 曲库搜索框：输入即在本已加载的列表上模糊筛（不发请求）；回车才去搜整个曲库。
    const libQ = $('lib-q');
    if (libQ) {
      let timer = 0;
      const localFilter = function () {
        S.localQ = libQ.value;
        renderLibrary();
      };
      libQ.addEventListener('input', function () {
        clearTimeout(timer);
        // 100ms 防抖：连续输入时别每一帧都重排整张列表
        timer = setTimeout(localFilter, 100);
      });
      libQ.addEventListener('search', function () {
        if (!libQ.value) { clearTimeout(timer); localFilter(); }
      });
      libQ.addEventListener('keydown', function (ev) {
        if (ev.key === 'Escape') {
          // Esc 清词：浏览器给 type=search 的 ✕ 有的内核不画，键盘也能一键还原
          ev.preventDefault();
          resetLibSearch();
          return;
        }
        if (ev.key !== 'Enter') return;
        ev.preventDefault();
        clearTimeout(timer);
        const q = libQ.value.trim();
        if (!q) { resetLibSearch(); return; }
        // 回车：同样的模糊规则，但范围是整个曲库（不受已加载条数限制）
        S.localQ = '';
        S.q = q;
        loadLibrary().then(function () {
          toast(S.lib.total ? (T('全库命中：') + S.lib.total) : T('曲库里没有「') + q + T('」'));
        }).catch(function (e) { toastErr(e); });
      });
    }

    upInit();
    $('btn-rescan').addEventListener('click', function () { runRescan(); });
    if ($('btn-chat')) $('btn-chat').addEventListener('click', function () { chatStart(); });
    if ($('chat-chip')) $('chat-chip').addEventListener('click', function () { chatStart(); });
    if ($('chat-off')) $('chat-off').addEventListener('click', function (ev) {
      ev.stopPropagation();
      chatStop();
    });
    bindSeekHint();

    // 打开本地文件夹：
    //  - 有系统目录选择框（本机桌面/本机浏览器）：选目录 → 加进 mediaDirs → 立即扫描
    //  - 纯网页（远程部署 / 无图形会话）：浏览器目录选择 → 只做临时播放，不写曲库
    const addDirAndScan = function (dir) {
      const dirs = ((S.config && S.config.mediaDirs) || []).slice();
      const norm = function (p) { return String(p || '').replace(/\/+$/, ''); };
      const exists = dirs.some(function (d) { return norm(d) === norm(dir); });
      if (!exists) dirs.push(dir);
      const done = function () {
        toast(T('已加入曲库：') + dir + T('，正在扫描…'));
        runRescan();
        if (typeof renderSettingsDirs === 'function') renderSettingsDirs();
      };
      if (exists) { done(); return; }
      api('/api/config', { method: 'POST', body: { mediaDirs: dirs } }).then(function (cfg) {
        S.config = cfg;
        if (typeof renderSettings === 'function') renderSettings();
        done();
      }).catch(function (e) { toastErr(e); });
    };

    const pickNativeFolder = function () {
      toast(T('正在打开系统文件夹选择框…'));
      api('/api/pick/folder', { method: 'POST' }).then(function (res) {
        if (res && res.ok && res.path) {
          addDirAndScan(res.path);
          return;
        }
        if (res && res.error) toast(res.error, true);
        // cancelled：用户自己取消的，安静退出
      }).catch(function (e) { toastErr(e); });
    };

    const openFolder = function () {
      if (S.config && S.config.canPickFolder) { pickNativeFolder(); return; }
      $('folder-input').click();
    };
    $('btn-open-files').addEventListener('click', openFolder);
    $('btn-open-files-2').addEventListener('click', openFolder);
    $('folder-input').addEventListener('change', function () {
      const files = Array.prototype.slice.call(this.files || []);
      this.value = '';
      const media = files.filter(function (f) {
        const ext = extOf(f.name);
        return AUDIO_EXT.indexOf(ext) >= 0 || VIDEO_EXT.indexOf(ext) >= 0;
      });
      if (!media.length) { toast(T('这个文件夹里没有可播放的音视频文件'), true); return; }
      acceptFiles(media);
      toast(T('已从文件夹载入 ') + media.length + T(' 个文件（临时播放，未加入曲库）'));
    });
    $('file-input').addEventListener('change', function () {
      acceptFiles(this.files);
      this.value = '';
    });

    if ($('search-mode-btn')) $('search-mode-btn').addEventListener('click', function () {
      S.searchMode = S.searchMode === 'lyric' ? 'song' : 'lyric';
      syncSegmented();
      const q = $('q').value.trim() || S.lastQuery;
      if (q) submitSearch(q, S.searchMode);
    });

    // 播放器
    if ($('btn-eq')) $('btn-eq').addEventListener('click', function () { window.MPFX.open(); });
    /* ── 全屏频谱：双击画面 → 频谱铺满屏幕，歌词/字幕在中央按 KTV 逐字染色 ── */
    const VF = { on: false, cue: null, raf: 0, hintTimer: 0, lastNext: '', hist: false };
    const VF_ACCENT = { amber: '#ffd479', green: '#7dffa8', blue: '#7cc7ff', white: '#ffffff' };

    // 全屏歌词层的元素引用必须缓存：iframe 插件那一挂要把整层搬进子框架，
    // 搬完父文档里 getElementById 就查不到了（节点本身没变，引用一直有效）。
    const VF_EL = { layer: null, line: null, sub: null, next: null, hint: null, close: null };
    function vfCacheEls() {
      VF_EL.layer = VF_EL.layer || $('viz-focus');
      VF_EL.line = VF_EL.line || $('vf-line');
      VF_EL.sub = VF_EL.sub || $('vf-sub');
      VF_EL.next = VF_EL.next || $('vf-next');
      VF_EL.hint = VF_EL.hint || $('vf-hint');
      VF_EL.close = VF_EL.close || $('vf-close');
    }
    function vfLayer() { return VF_EL.layer || $('viz-focus'); }
    vfCacheEls();

    /* ── iframe 类频谱插件：歌词层要搬进子框架 ─────────────────────────
       Chrome 会把 <iframe>（尤其里面是 WebGL）提成独立合成层，压过父文档任何 z-index：
       实测 elementFromPoint 永远命中 iframe、原生全屏时歌词被画面盖住、双击也接不回来。
       唯一稳的办法是把歌词层真正的搬进 iframe 文档里（同源可 adopt），退出时搬回来。 */
    const VF_HOST = { doc: null };

    function vfFrameDoc() {
      const viz = $('viz');
      if (!viz) return null;
      const f = viz.querySelector('iframe');
      if (!f) return null;
      try { const d = f.contentDocument; if (d && d.body && d.head) return d; } catch (e) { /* 跨域 */ }
      return null;
    }

    // 把父文档里 .viz-focus / .vf-* 的样式规则抄一份进 iframe（同源样式表可读），
    // 保证两边的字号/配色/安全区完全一致，不用维护第二套 CSS。
    function vfCssText() {
      let txt = '';
      try {
        const sheets = document.styleSheets;
        for (let i = 0; i < sheets.length; i++) {
          let rules = null;
          try { rules = sheets[i].cssRules; } catch (e) { continue; }
          if (!rules) continue;
          for (let j = 0; j < rules.length; j++) {
            const r = rules[j];
            if (r.type === 7) { if (r.name === 'vf-in') txt += r.cssText + '\n'; continue; }
            const sel = r.selectorText || '';
            if (sel.indexOf('.viz-focus') < 0 && sel.indexOf('.vf-') < 0) continue;
            txt += r.cssText + '\n';
          }
        }
      } catch (e) { /* 读不到就只靠基础样式 */ }
      return txt +
        'html,body{height:100%;margin:0;background:#000;}' +
        '.viz-focus{position:fixed !important;inset:0 !important;}' +
        'body::after{content:none;}';
    }

    function vfAdoptLayer() {
      const layer = vfLayer();
      if (!layer) return;
      const d = vfFrameDoc();
      if (!d) { vfRestoreLayer(); return; }
      if (VF_HOST.doc === d && d.getElementById('viz-focus')) return;
      vfRestoreLayer();
      try {
        if (!d.querySelector('style[data-vf]')) {
          const st = document.createElement('style');
          st.setAttribute('data-vf', '1');
          st.textContent = vfCssText();
          d.head.appendChild(st);
        }
        d.documentElement.style.cssText = 'height:100%;overflow:hidden;background:#000;';
        d.body.style.cssText = 'height:100%;margin:0;overflow:hidden;background:#000;';
        const node = d.adoptNode(layer);
        node.hidden = false;
        d.body.appendChild(node);
        VF_HOST.doc = d;
      } catch (e) { VF_HOST.doc = null; }
    }

    function vfRestoreLayer() {
      const d = VF_HOST.doc;
      const layer = vfLayer();
      VF_HOST.doc = null;
      if (!d || !layer) return;
      try {
        const node = document.adoptNode(layer);
        node.hidden = true;
        const st = $('stage');
        if (st) st.appendChild(node); else document.body.appendChild(node);
      } catch (e) { /* 忽略 */ }
    }

    /* ── 歌词没拿到时：全屏里显示倒计时，自动「识别 → 拉取」反复重试 ──
       地址栏那套拉取（同名文件 / 内嵌标签 / 缓存 / 歌词库）都走 loadLyricFor(force)，
       这里只负责节奏与提示：开场先给 3 秒让首轮请求落地，还空就按 3→5→8→12→20→30 秒
       退避重试，最多 6 次；纯音乐 / 视频不重试。 */
    const VF_RETRY_WAIT = [3, 5, 8, 12, 20, 30];
    let VF_RETRY = null;

    function vfHasLyrics() { return !!(S.doc && S.doc.cues && S.doc.cues.length); }
    function vfRetryGiveUp() {
      const item = S.current;
      if (!item || item.kind === 'video') return true;
      if (S.lyricKind === 'instrumental') return true;
      return false;
    }
    function vfRetryStart() {
      if (vfHasLyrics() || vfRetryGiveUp()) { VF_RETRY = null; return; }
      VF_RETRY = { item: S.current, i: 0, at: Date.now() + VF_RETRY_WAIT[0] * 1000, busy: false, dead: false, tick: '' };
    }
    function vfRetryStop() { VF_RETRY = null; }
    function vfRetryText() {
      if (!VF_RETRY) return '';
      if (VF_RETRY.dead) return T('重试也失败了 · 可点「导入」放一份 .lrc');
      if (VF_RETRY.busy) {
        const sec = Math.max(0, Math.round((Date.now() - (VF_RETRY.busyAt || Date.now())) / 1000));
        return T('正在重新识别歌词…') + (sec >= 3 ? ' (' + sec + 's)' : '');
      }
      const left = Math.max(1, Math.ceil((VF_RETRY.at - Date.now()) / 1000));
      return T('没找到歌词') + ' · ' + left + 's ' + T('后重试') + ' (' + (VF_RETRY.i + 1) + '/' + VF_RETRY_WAIT.length + ')';
    }
    function vfRetryTick() {
      const r = VF_RETRY;
      if (!r || r.dead || r.busy || !VF.on) return;
      if (r.item !== S.current) { vfRetryStart(); return; }
      if (vfHasLyrics() || vfRetryGiveUp()) { VF_RETRY = null; return; }
      if (Date.now() < r.at) return;
      const item = r.item;
      r.busy = true; r.busyAt = Date.now(); r.i++;
      const done = function () {
        if (!VF_RETRY || VF_RETRY !== r) return;
        r.busy = false;
        if (vfHasLyrics()) { VF_RETRY = null; VF.cue = null; vfRender(LV.activeCue ? LV.activeCue() : null); return; }
        if (vfRetryGiveUp() || r.i >= VF_RETRY_WAIT.length) { r.dead = true; return; }
        r.at = Date.now() + VF_RETRY_WAIT[r.i] * 1000;
      };
      // 前两次走轻量路径（同名文件 / 内嵌 / 缓存，几百毫秒就有结果），
      // 还空才 force=1 重新识别整个链路（会真的去在线库捞，慢一些）。
      const force = r.i > 2;
      Promise.resolve().then(function () { return loadLyricFor(item, force); }).catch(function () {}).then(done);
    }
    // 倒计时每秒都要变，但 vfRender 只在换句时调用；这里单独刷新等待态文案
    function vfWaitPaint() {
      const line = VF_EL.line;
      if (!line || !VF_RETRY || VF.cue) return;
      const txt = vfRetryText();
      if (!txt || txt === VF_RETRY.tick) return;
      VF_RETRY.tick = txt;
      line.innerHTML = '';
      const sp = document.createElement('span');
      sp.className = 'seg vf-wait';
      sp.dataset.s = '0';
      sp.dataset.e = '0';
      sp.textContent = txt;
      line.appendChild(sp);
    }

    function vfRender(cue) {
      const line = VF_EL.line, sub = VF_EL.sub, next = VF_EL.next;
      if (!line) return;
      const accent = VF_ACCENT[S.vizColor] || VF_ACCENT.amber;
      line.style.setProperty('--vf-accent', accent);
      line.innerHTML = '';
      if (!cue || !cue.t) {
        const wait = (VF.on && VF_RETRY && !VF_RETRY.dead) ? vfRetryText() : '';
        if (wait) {
          const sp = document.createElement('span');
          sp.className = 'seg vf-wait';
          sp.dataset.s = '0'; sp.dataset.e = '0';
          sp.textContent = wait;
          line.appendChild(sp);
          if (VF_RETRY) VF_RETRY.tick = wait;
        } else {
          line.textContent = S.doc ? '♪' : (S.lyricMsg || '');
        }
      }
      else {
        const words = cue.words && cue.words.length ? cue.words : null;
        if (words) {
          // 逐字（增强型 LRC / 逐字字幕）：每个字一条渐变，唱到哪亮到哪
          words.forEach(function (w) {
            const sp = document.createElement('span');
            sp.className = 'seg';
            sp.textContent = w.w;
            sp.dataset.s = String(w.t || cue.s || 0);
            sp.dataset.e = String(w.e == null ? (w.t || cue.s || 0) : w.e);
            line.appendChild(sp);
          });
        } else {
          const sp = document.createElement('span');
          sp.className = 'seg';
          sp.textContent = cue.t;
          sp.dataset.s = String(cue.s || 0);
          sp.dataset.e = String(cue.e || (cue.s || 0) + 3);
          line.appendChild(sp);
        }
      }
      if (sub) {
        const tr = (cue && cue.tr) || '';
        sub.textContent = tr;
        sub.hidden = !tr;
      }
      if (next) {
        let nx = '';
        try {
          const cues = (LV.doc && LV.doc.cues) || [];
          const i = cue ? cues.indexOf(cue) : -1;
          nx = i >= 0 && cues[i + 1] ? (cues[i + 1].t || '') : '';
        } catch (e) { nx = ''; }
        next.textContent = nx;
      }
    }

    function vfFill(t) {
      const line = VF_EL.line;
      if (!line) return;
      const segs = line.querySelectorAll('.seg');
      for (let i = 0; i < segs.length; i++) {
        const s0 = Number(segs[i].dataset.s) || 0;
        const e0 = Number(segs[i].dataset.e) || s0;
        const f = e0 > s0 ? Math.max(0, Math.min(1, (t - s0) / (e0 - s0))) : (t >= s0 ? 1 : 0);
        segs[i].style.setProperty('--f', (f * 100).toFixed(1) + '%');
      }
    }

    function vfLoop() {
      if (!VF.on) return;
      VF.raf = requestAnimationFrame(vfLoop);
      const t = (player.el && player.el.currentTime) || 0;
      const cue = LV.activeCue ? LV.activeCue() : null;
      if (cue !== VF.cue) { VF.cue = cue; vfRender(cue); }
      vfFill(t);
      vfRetryTick();
      vfWaitPaint();
    }

    function vfHintFlash() {
      const hint = VF_EL.hint;
      if (!hint) return;
      hint.classList.remove('is-gone');
      clearTimeout(VF.hintTimer);
      VF.hintTimer = setTimeout(function () { hint.classList.add('is-gone'); }, 3600);
    }

    // 舞台从卡片尺寸变成 100vw/100vh 不会触发 window resize，
    // 用 ResizeObserver 的插件自己能跟上，靠 window resize 的必须手动捅一下
    // 真·浏览器全屏：整个文档一起进全屏（地址栏、标签栏都没了），不是「铺满当前窗口」。
    // 浏览器要求用户手势，双击那一下若被判失败（某些浏览器会吃掉 dblclick 的激活态），
    // 记一个 fsAsk，等用户下一次点/按键时再补一次，绝不把用户困在假全屏里。
    function vfWantFullscreen() {
      if (vfFsElement()) return;
      // 目标就是 #stage：频谱和歌词层都在里面，进的是真·浏览器全屏（不是铺满窗口）
      const el = $('stage');
      if (!el) return;
      // iOS 12 这类环境两个 API 都没有：直接走 CSS 铺满兜底，别每次点击都抛一次异常。
      if (!el.requestFullscreen && !el.webkitRequestFullscreen) { VF.fsAsk = false; return; }
      try {
        const p = el.requestFullscreen
          ? el.requestFullscreen({ navigationUI: 'hide' })
          : el.webkitRequestFullscreen();
        if (p && p.then) p.then(function () { VF.fsAsk = false; }).catch(function () { VF.fsAsk = true; });
        else VF.fsAsk = false;
      } catch (e) { VF.fsAsk = true; }
    }
    function vfPokeFrames() {
      const viz = $('viz');
      if (!viz) return;
      const frames = viz.querySelectorAll('iframe');
      for (let i = 0; i < frames.length; i++) {
        try {
          const w = frames[i].contentWindow;
          if (w) w.dispatchEvent(new Event('resize'));
        } catch (e) { /* 跨域就跳过 */ }
      }
    }
    function vfResize() {
      requestAnimationFrame(function () {
        window.dispatchEvent(new Event('resize'));
        vfPokeFrames();
        requestAnimationFrame(function () { window.dispatchEvent(new Event('resize')); vfPokeFrames(); });
      });
      setTimeout(function () { window.dispatchEvent(new Event('resize')); vfPokeFrames(); }, 320);
    }
    // 同源 iframe 插件会自己吃键盘：焦点一旦落进子框架，父窗口的 Esc 就收不到，
    // 只能把 Esc 也挂到子框架里，保证「按 Esc 一定退得出来」。
    function vfBindFrames() {
      const viz = $('viz');
      if (!viz || typeof viz.querySelectorAll !== 'function') return;
      const frames = viz.querySelectorAll('iframe');
      for (let i = 0; i < frames.length; i++) {
        const f = frames[i];
        if (f.dataset && f.dataset.vfEsc) continue;
        try {
          const w = f.contentWindow;
          if (!w || typeof w.addEventListener !== 'function') continue;
          // iframe 插件被 Chrome 提了合成层，父文档的 #viz-hit 收不到双击，
          // 进出全屏只能从子框架里接回来：不在全屏就进，全屏就退。
          w.addEventListener('dblclick', function (ev) {
            if (ev.altKey) return;
            if (VF.on) { ev.preventDefault(); exitVizFocus(); } else { ev.preventDefault(); enterVizFocus(); }
          }, true);
          w.addEventListener('keydown', function (ev) {
            if (!VF.on) return;
            if (ev.key === 'Escape' || ev.key === 'Esc' || ev.keyCode === 27) {
              ev.preventDefault(); ev.stopPropagation();
              exitVizFocus();
            }
          }, true);
          if (f.dataset) f.dataset.vfEsc = '1';
        } catch (e) { /* 跨域就跳过，父窗口的 Esc 仍然有效 */ }
      }
    }

    function enterVizFocus() {
      if (VF.on) return;
      if (!S.current || !$('viz') || $('viz').hidden) {
        toast(T('先选一个频谱样式，再双击画面全屏'));
        return;
      }
      VF.on = true; VF.cue = null;
      // 时钟/照片这类自己占满整屏的插件：全屏里不叠歌词，留给画面
      try {
        const st = $('stage');
        const cls = (st && st.classList) || null;
        if (cls && cls.contains('viz-flipclock-on')) document.body.classList.add('vf-clock');
        if (cls && cls.contains('viz-photos-on')) document.body.classList.add('vf-photos');
      } catch (e) { /* 忽略 */ }
      // 双击那一下就是唯一可靠的手势：全屏请求放最前面，中间一件事都别先干
      // （18:48 那个「真全屏」版本就是这么发的，后面加的 pushState / 搬家都排在它后面）。
      vfWantFullscreen();
      document.body.classList.add('viz-focus');
      if (vfLayer()) { vfLayer().hidden = false; vfLayer().style.setProperty('--vf-accent', VF_ACCENT[S.vizColor] || VF_ACCENT.amber); }
      vfRetryStart();
      vfRender(LV.activeCue ? LV.activeCue() : null);
      vfHintFlash();
      cancelAnimationFrame(VF.raf);
      VF.raf = requestAnimationFrame(vfLoop);
      vfResize();
      // 手机上唯一的「返回」就是系统返回键：入栈一格，按下时就退全屏而不是退页面
      if (!VF.hist) {
        try { history.pushState({ mpVizFocus: 1 }, ''); VF.hist = true; } catch (e) { /* 忽略 */ }
      }
      // 真·浏览器全屏：整个 #stage（频谱 + 歌词层都在里面）一起进全屏，
      // 这样连地址栏 / 标签栏都没有。iframe 插件是同源子框架，不会另起合成层，
      // 歌词层照样压在画面上面；万一被浏览器拒绝（权限 / 手势失效），CSS 铺满兜底。
      vfAdoptLayer();
      vfBindFrames();
    }

    function exitVizFocus(evOrFlag) {
      if (!VF.on) return;
      // 自己点「退出」时把那格 history 弹掉，免得返回键多按一次；由 popstate 触发的就别再 back
      const fromPop = !!(evOrFlag && evOrFlag.type === 'popstate') || evOrFlag === true;
      if (VF.hist) {
        VF.hist = false;
        if (!fromPop) { try { history.back(); } catch (e) { /* 忽略 */ } }
      }
      VF.on = false;
      cancelAnimationFrame(VF.raf); VF.raf = 0;
      clearTimeout(VF.hintTimer);
      document.body.classList.remove('viz-focus');
      document.body.classList.remove('vf-clock');
      document.body.classList.remove('vf-photos');
      vfRestoreLayer();
      if (vfLayer()) vfLayer().hidden = true;
      vfRetryStop();
      VF.cue = null;
      vfResize();
      if (vfFsElement()) {
        try {
          const p = document.exitFullscreen ? document.exitFullscreen() : document.webkitExitFullscreen();
          if (p && p.catch) p.catch(function () {});
        } catch (e) { /* 忽略 */ }
      }
    }

    function toggleVizFocus() { if (VF.on) exitVizFocus(); else enterVizFocus(); }

    function vfFsElement() { return document.fullscreenElement || document.webkitFullscreenElement || null; }
    function vfOnFsChange() {
      // 用户按浏览器自己的退出全屏（Esc / F11）、或从系统层面退出时，把我们的模式一起收掉
      if (VF.on && !vfFsElement()) exitVizFocus();
    }
    document.addEventListener('fullscreenchange', vfOnFsChange);
    document.addEventListener('webkitfullscreenchange', vfOnFsChange);
    document.addEventListener('keydown', function (ev) {
      if ((ev.key === 'Escape' || ev.key === 'Esc' || ev.keyCode === 27) && VF.on) {
        ev.preventDefault(); ev.stopPropagation();
        exitVizFocus();
      }
    }, true);
    /* 全屏时：上下方向键 / 滚轮 / 触控板上下滑 = 音量（桌面与 Web）。
       走捕获阶段，插件的 stopPropagation 拦不住；顺带在舞台里闪一个音量读数，
       因为真全屏下页面上的 toast 不可见。 */
    let vfVolHud = null, vfVolTimer = 0;
    function vfVolumeHud(v) {
      if (!vfVolHud) {
        vfVolHud = document.createElement('div');
        vfVolHud.id = 'vf-vol-hud';
        (VF_EL.layer || stageEl || document.body).appendChild(vfVolHud);
      }
      vfVolHud.textContent = '音量 ' + Math.round(v * 100) + '%';
      vfVolHud.className = 'is-on';
      clearTimeout(vfVolTimer);
      vfVolTimer = setTimeout(function () { vfVolHud.className = ''; }, 900);
    }
    function vfNudgeVolume(delta) {
      if (!S.current || !delta) return;
      const v = Math.max(0, Math.min(5, Math.round((player._volume + delta) * 100) / 100));
      if (Math.abs(v - player._volume) < 0.005) { vfVolumeHud(v); return; }
      player.setVolume(v);
      LS.set('volume', v);
      syncVolumeUI();
      vfVolumeHud(v);
    }
    document.addEventListener('keydown', function (ev) {
      if (!VF.on) return;
      if (ev.altKey || ev.ctrlKey || ev.metaKey) return;
      const tag = (ev.target && ev.target.tagName) || '';
      if (/INPUT|TEXTAREA|SELECT/.test(tag)) return;
      if (ev.key === 'ArrowUp') { ev.preventDefault(); ev.stopPropagation(); vfNudgeVolume(0.1); }
      else if (ev.key === 'ArrowDown') { ev.preventDefault(); ev.stopPropagation(); vfNudgeVolume(-0.1); }
    }, true);
    document.addEventListener('wheel', function (ev) {
      if (!VF.on || !S.current) return;
      ev.preventDefault();
      const now = Date.now();
      if (now - (VF.wheelAt || 0) < 55) return;
      const d = ev.deltaY || 0;
      if (!d) return;
      VF.wheelAt = now;
      // 触控板一次滑动会连发很多小 delta；行模式（鼠标滚轮）一格 ≈ 30，统一压成一次一小步
      const step = ev.deltaMode === 1 ? 0.1 : (Math.abs(d) > 60 ? 0.1 : 0.05);
      vfNudgeVolume(d > 0 ? -step : step);
    }, { passive: false });
    // 双击频谱区域：绑在 #stage 的捕获阶段——有的插件会吃掉 pointer 事件（iframe / video / canvas 自带监听），
    // 冒泡阶段收不到，捕获阶段先拿到就一定生效。
    const stageEl = $('stage');
    if (stageEl) {
      // 全屏被浏览器拒过一次后，下一次点画面就再补一次（此时一定有用户手势）。
      // 挂在 document 捕获阶段：iframe 插件里的点击在父文档命中的是 iframe 元素，
      // 事件照样冒到 document，比盯着 #stage 稳。
      document.addEventListener('click', function () {
        if (VF.on && VF.fsAsk) vfWantFullscreen();
      }, true);
      stageEl.addEventListener('dblclick', function (ev) {
        if (ev.altKey) return; // Alt+双击仍然循环切换样式
        if (VF.touchAt && Date.now() - VF.touchAt < 700) return; // 触摸双击已经处理过，别再来一次
        // 插件自己的按钮/输入框（如「选目录」卡片）不参与全屏手势，否则连点两下按钮就跳进全屏
        if (ev.target && ev.target.closest && ev.target.closest('[data-vf-ui]')) return;
        const inViz = ev.target && ev.target.closest && ev.target.closest('#viz, .art, #viz-focus');
        if (!inViz && !VF.on) return;
        ev.preventDefault();
        toggleVizFocus();
      }, true);
    }
    // Ctrl/⌘ + Shift + I：插件的双击被吃掉时的保险入口
    document.addEventListener('keydown', function (ev) {
      const k = (ev.key || '').toLowerCase();
      if (k !== 'i' || !(ev.ctrlKey || ev.metaKey) || !ev.shiftKey || ev.altKey) return;
      ev.preventDefault(); ev.stopPropagation();
      toggleVizFocus();
    }, true);
    if (vfLayer()) vfLayer().addEventListener('dblclick', function () { exitVizFocus(); });
    /* 触摸设备（Safari 12 这类没有 Pointer Events 的）：全屏里再双击一次要能出来。
       在 document 上收 touchend 自己判定，不依赖 #stage 那套手势状态。 */
    if (!window.PointerEvent) {
      let lastTap = 0;
      document.addEventListener('touchend', function (ev) {
        if (!VF.on) return;
        const t = Date.now();
        if (t - lastTap < 380) {
          lastTap = 0;
          const el = ev.target;
          if (el && el.closest && el.closest('#stage, #viz-focus')) exitVizFocus();
        } else lastTap = t;
      }, true);
    }
    if (VF_EL.close) VF_EL.close.addEventListener('click', function (ev) { ev.preventDefault(); ev.stopPropagation(); exitVizFocus(); });
    // 系统返回键：进入全屏时压了一格 history，这里把它接住
    window.addEventListener('popstate', function (ev) { if (VF.on) exitVizFocus(ev); });
    /* ── 手机手势（对齐 QQ 音乐听歌页）────────────────────────────────
       右侧竖滑 = 音量    左侧竖滑 = 亮度    横滑 = 拖进度
       单击 = 播放/暂停    双击 = 全屏频谱    长按 = 2 倍速（松手还原）
       只在 touch / pen 上生效，鼠标（桌面）完全不受影响。
       #stage 已经 touch-action:none，拖动不会连带滚页面。 */
    (function mobileGestures() {
      const stage = $('stage');
      if (!stage) return;
      const hudEl = $('mp-hud'), hudIco = $('mp-hud-ico'), hudVal = $('mp-hud-val'), hudFill = $('mp-hud-fill');
      const DIM = $('mp-dim');
      const LS_BRIGHT = 'mplay.screenBright';
      const cl = function (v, a, b) { return v < a ? a : (v > b ? b : v); };

      let bright = 0.88;
      try { const b = parseFloat(localStorage.getItem(LS_BRIGHT)); if (b >= 0.15 && b <= 1) bright = b; } catch (e) { /* 忽略 */ }
      function paintDim() { if (DIM) DIM.style.opacity = String((1 - bright) * 0.85); }
      paintDim();

      let hudTimer = 0;
      function hud(ico, text, frac, hold) {
        if (!hudEl) return;
        hudEl.hidden = false;
        hudEl.style.animation = 'none'; void hudEl.offsetWidth; hudEl.style.animation = '';
        if (hudIco) hudIco.textContent = ico || '';
        if (hudVal) hudVal.textContent = text || '';
        if (hudFill) hudFill.style.width = (cl(frac || 0, 0, 1) * 100) + '%';
        clearTimeout(hudTimer);
        if (!hold) hudTimer = setTimeout(function () { hudEl.hidden = true; }, 800);
      }
      function fmtTime(sec) {
        sec = Math.max(0, Math.round(sec || 0));
        const m = Math.floor(sec / 60), ss = sec % 60;
        return m + ':' + (ss < 10 ? '0' + ss : ss);
      }

      const g = { id: null, mode: '', moved: false, x0: 0, y0: 0, left: 0, w: 1, h: 1,
                  vol0: 1, br0: 0.88, seek0: 0, tar: 0, dur: 0, lp: 0 };
      let tapTimer = 0;

      function clearLP() { if (g.lp) { clearTimeout(g.lp); g.lp = 0; } }
      function release(ev) {
        if (stage.releasePointerCapture && g.id != null) { try { stage.releasePointerCapture(g.id); } catch (e) { /* 忽略 */ } }
      }

      function gDown(ev) {
        if (ev.pointerType === 'mouse') return;
        if (g.id !== null) return; // 只认第一根手指
        if (ev.target && ev.target.closest && ev.target.closest('button, a, input, select, label, .seek-row, .player-bar, .stage-badges, .chat-chip')) return;
        const r = stage.getBoundingClientRect();
        g.id = ev.pointerId; g.mode = ''; g.moved = false;
        g.x0 = ev.clientX; g.y0 = ev.clientY;
        g.left = r.left; g.w = Math.max(1, r.width); g.h = Math.max(1, r.height);
        g.vol0 = player._volume == null ? 1 : player._volume;
        g.br0 = bright;
        g.seek0 = player.el.currentTime || 0;
        g.dur = player.el.duration || 0;
        if (stage.setPointerCapture) { try { stage.setPointerCapture(ev.pointerId); } catch (e) { /* 忽略 */ } }
        clearLP();
      }

      function gMove(ev) {
        if (g.id !== ev.pointerId) return;
        const dx = ev.clientX - g.x0, dy = ev.clientY - g.y0;
        if (!g.moved) {
          // 先等手指走够 24px，方向才稳；否则第一下小碎动会把模式锁死在 'none'
          if (Math.abs(dx) < 24 && Math.abs(dy) < 24) return;
          g.moved = true;
          clearLP();
          if (Math.abs(dx) > Math.abs(dy) * 1.35) g.mode = 'seek';
          else if (Math.abs(dy) > Math.abs(dx) * 1.35) {
            const isVid = (S.current && S.current.kind === 'video') || !!player.isVideo;
            // 右半边一律音量；左半边只有视频才调亮度，听歌时左右都能调音量
            g.mode = (!isVid || g.x0 > g.left + g.w / 2) ? 'volume' : 'bright';
          }
          else g.mode = 'none';
        }
        if (g.mode === 'volume') {
          // 整屏高度 = 50% 音量；上滑变大、下滑变小
          const v = cl(g.vol0 + (-dy / g.h) * 0.5, 0, 5);
          player.setVolume(v);
          hud(v < 0.01 ? '🔇' : '🔊', Math.round(v * 100) + '%', Math.min(1, v), true);
        } else if (g.mode === 'bright') {
          bright = cl(g.br0 + (-dy / g.h) * 0.8, 0.15, 1);
          paintDim();
          hud('☀️', Math.round(bright * 100) + '%', bright, true);
        } else if (g.mode === 'seek') {
          const span = g.dur > 0 ? Math.min(g.dur, 180) : 90;
          g.tar = cl(g.seek0 + (dx / g.w) * span, 0, g.dur > 0 ? g.dur : g.seek0 + span);
          hud('⏱', fmtTime(g.tar) + ' / ' + fmtTime(g.dur), g.dur > 0 ? g.tar / g.dur : 0, true);
        }
      }

      function finish(ev, cancelled) {
        if (g.id !== ev.pointerId) return;
        clearLP();
        const mode = g.mode, moved = g.moved;
        if (moved && mode === 'seek') {
          player.seekTo(g.tar);
          hud('⏱', fmtTime(g.tar), g.dur > 0 ? g.tar / g.dur : 0, false);
        } else if (moved && mode === 'bright') {
          try { localStorage.setItem(LS_BRIGHT, String(bright)); } catch (e) { /* 忽略 */ }
        } else if (!moved && !cancelled) {
          // 单击播放/暂停；280ms 内的第二下留给「双击全屏」
          if (tapTimer) {
            clearTimeout(tapTimer); tapTimer = 0;
            VF.touchAt = Date.now();
            toggleVizFocus();
          } else {
            tapTimer = setTimeout(function () { tapTimer = 0; player.toggle(); }, 280);
          }
        }
        release(ev);
        g.id = null; g.mode = ''; g.moved = false;
      }
      stage.addEventListener('pointerdown', gDown, { capture: true, passive: true });
      stage.addEventListener('pointermove', gMove, { capture: true, passive: true });
      stage.addEventListener('pointerup', function (ev) { finish(ev, false); }, { capture: true, passive: true });
      stage.addEventListener('pointercancel', function (ev) { finish(ev, true); }, { capture: true, passive: true });

      /* iOS 12 / Safari 12 根本没有 Pointer Events（iOS 13 才加），
         上面那三件（双击全屏、单击暂停、左右滑调音量）在它们身上一件都收不到。
         这里用 touch 事件补一套，逻辑原样复用，不另写一份。 */
      if (!window.PointerEvent) {
        const BLOCK = 'button, a, input, select, label, .seek-row, .player-bar, .stage-badges, .chat-chip';
        const wrap = function (t) {
          return { pointerId: 'touch', pointerType: 'touch', clientX: t.clientX, clientY: t.clientY, target: t.target };
        };
        stage.addEventListener('touchstart', function (ev) {
          if (ev.touches.length !== 1 || g.id !== null) return;
          const t = ev.touches[0];
          // 只有确认要接管手势时才阻止默认：否则按钮点不动，页面也滚不动
          if (t.target && t.target.closest && t.target.closest(BLOCK)) return;
          ev.preventDefault();
          gDown(wrap(t));
        }, { capture: true, passive: false });
        stage.addEventListener('touchmove', function (ev) {
          if (g.id === null || ev.touches.length !== 1) return;
          ev.preventDefault();
          gMove(wrap(ev.touches[0]));
        }, { capture: true, passive: false });
        stage.addEventListener('touchend', function (ev) {
          if (g.id === null) return;
          const t = ev.changedTouches && ev.changedTouches[0];
          finish(wrap(t || { clientX: g.x0, clientY: g.y0 }), false);
        }, { capture: true, passive: true });
        stage.addEventListener('touchcancel', function (ev) {
          if (g.id === null) return;
          finish({ pointerId: 'touch' }, true);
        }, { capture: true, passive: true });
      }

      // 手势说明只给手机看，而且只提醒一次
      try {
        if (!localStorage.getItem('mplay.gestureTip') && window.matchMedia && window.matchMedia('(pointer: coarse)').matches) {
          setTimeout(function () {
            toast(T('手势') + '：' + T('右侧上下滑调音量') + ' · ' + T('横滑拖进度') + ' · ' + T('单击暂停/继续') + ' · ' + T('双击全屏'));
            try { localStorage.setItem('mplay.gestureTip', '1'); } catch (e) { /* 忽略 */ }
          }, 600);
        }
      } catch (e) { /* 忽略 */ }
    })();
    // connectEvents 和 init 不在同一层作用域：这里挂到 window 上，别处只认这个入口
    window.MPVF = {
      on: function () { return VF.on; },
      enter: enterVizFocus,
      exit: exitVizFocus,
      toggle: toggleVizFocus
    };

    /* iframe 型插件自己吃指针事件，双击到不了父文档；盖一层透明命中区把双击接回来。
       同步函数 syncVizHit 在顶层（setVizStyle 也要调），这里只负责监视 DOM 变化。 */
    (function watchVizFrames() {
      const viz = $('viz');
      if (!viz || typeof MutationObserver !== 'function') return;
      new MutationObserver(function () { syncVizHit(); vfBindFrames(); if (VF.on) vfAdoptLayer(); }).observe(viz, { childList: true });
      syncVizHit();
    })();

    /* 频谱缩略图：**所有**插件都靠这一步自更新，不靠人工出图。
       插件真的画起来的时候截一帧回传，服务端落到缓存目录，静态路由优先读它，
       所以「用过一次 = 缩略图变成自己那台机器上的真实画面」。

       规则（都是为了别把好图换成烂图）：
       - 同一插件 6 小时内最多截一次，切来切去不会反复写盘；
       - 正在播时截出来的最生动，优先截；暂停时只在「本来就没图」的情况下补一张；
       - 帧要够内容：纯黑/纯色（没画起来）直接丢弃；
       - iframe 型插件（solar / fountain / fluid / water / ocean）同源，直接读内层 canvas。 */
    const VIZ_SHOT = { miss: {}, tries: {}, timer: 0, last: {}, force: '' };
    const VIZ_SHOT_TTL = 6 * 3600 * 1000;
    const VIZ_SHOT_MAX_TRY = 8;
    function vizShotUrl(id) { return '/viz/previews/' + encodeURIComponent(id) + '.jpg'; }
    function vizShotStamp(id) {
      if (VIZ_SHOT.last[id]) return VIZ_SHOT.last[id];
      try {
        const v = Number(LS.get ? LS.get('vizShot:' + id, 0) : 0) || 0;
        VIZ_SHOT.last[id] = v;
        return v;
      } catch (e) { return 0; }
    }
    function vizShotMark(id) {
      VIZ_SHOT.last[id] = Date.now();
      try { if (LS.set) LS.set('vizShot:' + id, VIZ_SHOT.last[id]); } catch (e) { /* 隐私模式写不进去就算了 */ }
    }
    // force=true：用户点了「更新缩略图」，或者这个插件根本没图，不等节流。
    function vizShotNeed(id, force) {
      if (!id || (VIZ_SHOT.tries[id] || 0) >= VIZ_SHOT_MAX_TRY) return false;
      if (force) return true;
      if (VIZ_SHOT.force === id) return true;
      const stamp = vizShotStamp(id);
      if (!stamp) return true;                       // 从没截过
      return (Date.now() - stamp) > VIZ_SHOT_TTL;    // 过期了，遇到了就顺手换新
    }

    document.addEventListener('error', function (ev) {
      const el = ev.target;
      if (!el || el.tagName !== 'IMG') return;
      const m = /\/viz\/previews\/([a-z0-9_-]+)\.jpg/i.exec(el.getAttribute('src') || '');
      if (m) VIZ_SHOT.miss[decodeURIComponent(m[1]).toLowerCase()] = 1;
    }, true);

    function vizShotProbe(id) {
      if (!id || VIZ_SHOT.probed === id) return;
      VIZ_SHOT.probed = id;
      fetch(vizShotUrl(id), { method: 'HEAD', cache: 'no-store' })
        .then(function (r) { if (!r.ok) VIZ_SHOT.miss[id] = 1; else delete VIZ_SHOT.miss[id]; })
        .catch(function () { /* 离线时别乱标记 */ });
    }

    // 找出这个插件真正在画的那块画布：先看父文档，再进同源 iframe 里找最大的那层。
    function vizShotSource() {
      const viz = $('viz');
      if (!viz || viz.hidden) return null;
      const roots = [viz];
      const frames = viz.querySelectorAll('iframe');
      for (let i = 0; i < frames.length; i++) {
        try { if (frames[i].contentDocument) roots.push(frames[i].contentDocument); } catch (e) { /* 跨域就别碰 */ }
      }
      let best = null;
      roots.forEach(function (root) {
        const cvs = root.querySelectorAll ? root.querySelectorAll('canvas') : [];
        for (let i = 0; i < cvs.length; i++) {
          const cv = cvs[i];
          if (!cv || cv.width < 64 || cv.height < 36) continue;
          let r = null;
          try { r = cv.getBoundingClientRect(); } catch (e) { r = null; }
          if (r && (r.width < 32 || r.height < 18)) continue;     // 藏着的小画布不算
          if (!best || cv.width * cv.height > best.width * best.height) best = cv;
        }
      });
      if (best) return { src: best, w: best.width, h: best.height };
      const vd = viz.querySelector('video');
      if (vd && vd.videoWidth > 64 && vd.readyState >= 2) return { src: vd, w: vd.videoWidth, h: vd.videoHeight };
      return null;
    }

    // 又黑又平 = 还没画起来（比如刚切过来、上下文丢了），这种帧不要。
    function vizShotBoring(g, w, h) {
      let img;
      try { img = g.getImageData(0, 0, w, h).data; } catch (e) { return false; }
      const step = Math.max(1, Math.round(Math.sqrt(w * h / 2000)));
      let n = 0, sum = 0, sum2 = 0;
      for (let y = 0; y < h; y += step) {
        for (let x = 0; x < w; x += step) {
          const o = (y * w + x) * 4;
          const v = img[o] * 0.299 + img[o + 1] * 0.587 + img[o + 2] * 0.114;
          sum += v; sum2 += v * v; n++;
        }
      }
      if (!n) return true;
      const mean = sum / n, varr = sum2 / n - mean * mean;
      return varr < 9 && mean < 40;
    }

    function vizShotGrab() {
      const hit = vizShotSource();
      if (!hit) return null;
      const W = 480, H = Math.max(120, Math.round(W * hit.h / hit.w));
      const c = document.createElement('canvas');
      c.width = W; c.height = H;
      const g = c.getContext('2d');
      if (!g) return null;
      g.fillStyle = '#05070a'; g.fillRect(0, 0, W, H);
      try { g.drawImage(hit.src, 0, 0, W, H); } catch (e) { return null; }
      if (vizShotBoring(g, W, H)) return null;
      try { return c.toDataURL('image/jpeg', 0.82); } catch (e) { return null; }
    }

    function vizShotRefresh(id) {
      const path = vizShotUrl(id), ts = Date.now();
      document.querySelectorAll('img').forEach(function (img) {
        const src = (img.getAttribute('src') || '').split('?')[0];
        if (src === path) img.src = path + '?t=' + ts;
      });
      if (VIZ && VIZ.refreshThumbs) { try { VIZ.refreshThumbs(id); } catch (e) { /* 忽略 */ } }
      updateVizIcon();
    }

    function vizShotCapture(id, manual) {
      const data = vizShotGrab();
      if (!data) {
        if (manual) toast(T('这一帧还没画出来，等画面动起来再试'));
        return false;
      }
      VIZ_SHOT.tries[id] = (VIZ_SHOT.tries[id] || 0) + 1;
      if (VIZ_SHOT.force === id) VIZ_SHOT.force = '';
      fetch('/api/viz/preview?id=' + encodeURIComponent(id), {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ image: data })
      }).then(function (r) { return r.ok ? r.json() : null; }).then(function (res) {
        if (!res || !res.ok) return;
        delete VIZ_SHOT.miss[id];
        vizShotMark(id);
        vizShotRefresh(id);
        if (manual) toast(T('缩略图已更新'));
      }).catch(function () { /* 下次再试 */ });
      return true;
    }

    function vizShotTick() {
      if (!S.current || document.visibilityState !== 'visible') return;
      const p = VIZ && VIZ.resolve ? VIZ.resolve(S.vizStyle) : null;
      if (!p || !p.id) return;
      vizShotProbe(p.id);
      const force = VIZ_SHOT.force === p.id;
      if (!vizShotNeed(p.id, force)) return;
      const audio = document.querySelector('audio');
      const playing = audio && !audio.paused;
      // 暂停时只有在「本来就没图 / 用户手点」时才补，免得把播放中的漂亮画面换成静止帧。
      if (!playing && !force && !VIZ_SHOT.miss[p.id]) return;
      vizShotCapture(p.id, false);
    }
    window.MPVS = {
      // 用户点「更新缩略图」：下一拍强制截，不受 6 小时节流限制。
      capture: function (manual) {
        const p = VIZ && VIZ.resolve ? VIZ.resolve(S.vizStyle) : null;
        if (!p || !p.id) return false;
        if (manual === false) return vizShotCapture(p.id, false);
        VIZ_SHOT.force = p.id;
        VIZ_SHOT.tries[p.id] = 0;
        return vizShotCapture(p.id, true);
      },
      need: function (id) { return vizShotNeed(id, false); }
    };
    VIZ_SHOT.timer = setInterval(vizShotTick, 4000);
    window.addEventListener('pagehide', function () { clearInterval(VIZ_SHOT.timer); });

    // 频谱双击：按注册表当前顺序循环切换；第三方插件也会自动加入循环。
    const cycleViz = function (ev) {
      if (!ev.altKey) return; // 双击现在归全屏频谱，Alt+双击才切下一个
      ev.preventDefault();
      const list = VIZ ? VIZ.list().map(function (p) { return p.id; }) :
        ['cosmos', 'neon', 'bars', 'mirror'];
      if (!list.length) return;
      const i = list.indexOf(S.vizStyle);
      const next = list[(i + 1) % list.length];
      setVizStyle(next);
      const label = VIZ ? VIZ.label(next, I18N.getLang()) :
        (window.MPFX && window.MPFX.label ? window.MPFX.label(next) : next);
      toast(T('频谱样式：') + T(label));
    };
    ['viz', 'mini-viz'].forEach(function (id) {
      const el = $(id);
      if (el) el.addEventListener('dblclick', cycleViz);
    });
    $('btn-play').addEventListener('click', function () { player.toggle(); });
    $('mini-play').addEventListener('click', function (ev) { ev.stopPropagation(); player.toggle(); });
    const miniPrev = $('mini-prev');
    if (miniPrev) miniPrev.addEventListener('click', function (ev) { ev.stopPropagation(); next(-1, true); });
    const miniVol = $('mini-volume');
    if (miniVol) {
      miniVol.addEventListener('input', function () {
        const v = Number(this.value) / 100;
        player.setVolume(v);
        LS.set('volume', v);
        syncVolumeUI();
      });
      miniVol.addEventListener('dblclick', function () {
        player.setVolume(1);
        LS.set('volume', 1);
        syncVolumeUI();
      });
    }
    $('btn-prev').addEventListener('click', function () { next(-1); });
    $('btn-next').addEventListener('click', function () { next(1); });
    const rp = $('btn-repeat');
    if (rp) rp.addEventListener('click', cycleRepeat);
    const rpMini = $('mini-repeat');
    if (rpMini) rpMini.addEventListener('click', function (ev) { ev.stopPropagation(); cycleRepeat(); });
    applyRepeatUI();
    $('mini-next').addEventListener('click', function (ev) { ev.stopPropagation(); next(1, true); });
    // 迷你条上的播放/暂停图标由 setPlayIcon 统一处理
    $('btn-back10').addEventListener('click', function () { player.nudge(-10); });
    $('btn-fwd10').addEventListener('click', function () { player.nudge(10); });
    $('btn-full').addEventListener('click', function () {
      if (S.current && S.current.kind === 'video') player.requestFullscreen();
      else document.documentElement.requestFullscreen && document.documentElement.requestFullscreen().catch(function () {});
    });
    $('btn-more').addEventListener('click', openCurrentMenu);
    $('mini-cover').addEventListener('click', openPlayerView);
    $('mini-open').addEventListener('click', openPlayerView);

    $('seek').addEventListener('pointerdown', function () { S.seeking = true; });
    $('seek').addEventListener('input', function () {
      const pct = Number(this.value) / 10;
      this.style.setProperty('--p', pct.toFixed(2) + '%');
      const d = player.duration || 0;
      $('t-cur').textContent = fmtTime(d * pct / 100);
    });
    $('seek').addEventListener('change', function () {
      const d = player.duration || 0;
      player.seekTo(d * (Number(this.value) / 1000));
      S.seeking = false;
    });
    $('seek').addEventListener('pointerup', function () { S.seeking = false; });

    // 迷你条进度：点击/拖动都能定位（v1.7.1）
    const miniSeek = $('mini-seek');
    if (miniSeek) {
      const preview = function () {
        const pct = Number(miniSeek.value) / 10;
        const d = player.duration || 0;
        if ($('mini-bar')) $('mini-bar').style.width = pct.toFixed(1) + '%';
        if ($('mini-time')) $('mini-time').textContent = fmtTime(d * pct / 100) + ' / ' + (isFinite(d) && d > 0 ? fmtTime(d) : '--:--');
      };
      miniSeek.addEventListener('pointerdown', function () { S.miniSeeking = true; });
      miniSeek.addEventListener('input', preview);
      miniSeek.addEventListener('change', function () {
        const d = player.duration || 0;
        if (d > 0) player.seekTo(d * (Number(miniSeek.value) / 1000));
        S.miniSeeking = false;
      });
      miniSeek.addEventListener('pointercancel', function () { S.miniSeeking = false; });
    }

    const vol = LS.get('volume', 1);
    player.setVolume(vol);
    syncVolumeUI();
    // 音量 0–500%：>100% 由 WebAudio 增益 + 限制器完成
    $('volume').addEventListener('input', function () {
      const v = Number(this.value) / 100;
      player.setVolume(v);
      this.style.setProperty('--p', (Number(this.value) / 5) + '%');
      LS.set('volume', v);
      syncVolumeUI();
      if (v > 1 && player.volumeLimited && !S.volWarned) {
        S.volWarned = true;
        toast(T('该音源不支持超过 100% 的增益（跨域音频无法接入 WebAudio）'), true);
      }
    });
    player.on('volume', syncVolumeUI);
    $('btn-mute').addEventListener('click', function () {
      const muted = player.toggleMute();
      syncVolumeUI();
      toast(muted ? T('已静音') : T('已取消静音'));
    });
    $('volume').addEventListener('dblclick', function () {
      player.setVolume(1);
      LS.set('volume', 1);
      syncVolumeUI();
    });

    const rate = LS.get('rate', 1);
    $('rate').value = String(rate);
    player.setRate(rate);
    $('rate').addEventListener('change', function () {
      player.setRate(this.value);
      LS.set('rate', player._rate);
    });

    $('btn-lyric-refetch').addEventListener('click', function () {
      if (!S.current) return;
      LV.offset = 0;
      loadLyricFor(S.current, true, 0);
      toast(T('已强制重新拉取歌词'));
    });
    $('btn-lyric-pick').addEventListener('click', openCandidates);
    $('btn-offset-up').addEventListener('click', function () { toast(T('歌词偏移 ') + LV.nudgeOffset(0.1).toFixed(1) + 's'); });
    $('btn-offset-down').addEventListener('click', function () { toast(T('歌词偏移 ') + LV.nudgeOffset(-0.1).toFixed(1) + 's'); });
    $('btn-lyric-mode').addEventListener('click', function () {
      const big = LV.toggleBig();
      this.textContent = big ? T('普通模式') : T('大字模式');
    });

    // KTV 逐字模式：状态存本机，换歌不丢
    const ktvBtn = $('btn-ktv');
    if (ktvBtn) {
      const syncKTV = function () {
        const on = LV.setKTV(S.ktv);
        ktvBtn.classList.toggle('is-on', on);
        ktvBtn.textContent = on ? T('KTV 开') : 'KTV';
      };
      ktvBtn.addEventListener('click', function () {
        S.ktv = !S.ktv;
        LS.set('ktv', S.ktv);
        syncKTV();
        toast(S.ktv ? T('KTV 模式：逐字点亮') : T('已退出 KTV 模式'));
      });
      syncKTV();
    }

    // 音效按钮：直接跳到设置页那张卡片，省得自己找
    const effBtn = $('btn-eff');
    if (effBtn) {
      effBtn.addEventListener('click', function () {
        go('settings');
        setTimeout(function () {
          const card = $('card-audio');
          if (card) card.scrollIntoView({ block: 'center' });
        }, 120);
      });
    }

    // EQ：滑条和数字输入互相同步，改哪个都算
    ['low', 'mid', 'high'].forEach(function (k) {
      const r = $('eq-' + k);
      const n = $('eq-' + k + '-num');
      if (r) r.addEventListener('input', function () { setEQBand(k, r.value); });
      if (n) n.addEventListener('change', function () { setEQBand(k, n.value); });
    });
    if ($('in-space')) {
      $('in-space').value = S.space;
      $('in-space').addEventListener('change', function () {
        saveSpace(this.value);
        toast(S.space === 'off' ? T('空间音效已关闭') : T('空间音效：') + this.selectedOptions[0].textContent);
      });
    }
    bindSink();
    if ($('in-viz')) {
      refreshVizSelects();
      $('in-viz').value = S.vizStyle;
      $('in-viz').addEventListener('change', function () { setVizStyle(this.value); });
    }
    if ($('in-viz-color')) {
      $('in-viz-color').value = S.vizColor;
      $('in-viz-color').addEventListener('change', function () { setVizColor(this.value); });
    }
    if ($('btn-viz-gallery')) {
      $('btn-viz-gallery').addEventListener('click', openVizGallery);
    }
    if ($('viz-gallery')) {
      $('viz-gallery').addEventListener('click', function (e) {
        if (e.target === this) closeVizGallery();
      });
    }
    if ($('viz-gallery-close')) {
      $('viz-gallery-close').addEventListener('click', closeVizGallery);
    }
    if ($('viz-gallery-grid')) {
      $('viz-gallery-grid').addEventListener('click', function (e) {
        const card = e.target.closest ? e.target.closest('[data-viz-id]') : null;
        if (!card) return;
        const id = card.getAttribute('data-viz-id');
        if (!id) return;
        setVizStyle(id);
        closeVizGallery();
      });
    }
    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape') closeVizGallery();
    });
    // 音质增强卡片（与弹出面板共享同一份状态）
    renderFxSettings();
    [['sw-upsample', 'upsample'], ['sw-loudness', 'loudness'], ['sw-comp', 'comp'], ['sw-gate', 'gate']].forEach(function (p) {
      const el = $(p[0]);
      if (!el) return;
      el.addEventListener('change', function () {
        saveFx(Object.assign({}, S.fx, { [p[1]]: !!this.checked }));
      });
    });
    ['in-exciter', 'in-widen'].forEach(function (id) {
      const el = $(id);
      if (!el) return;
      el.addEventListener('input', function () {
        const key = id === 'in-exciter' ? 'exciter' : 'widen';
        saveFx(Object.assign({}, S.fx, { [key]: Number(this.value) }));
      });
    });
    if ($('btn-open-fx')) $('btn-open-fx').addEventListener('click', function () { window.MPFX.open(); });

    // 酷我爬虫
    if ($('btn-crawl-start')) $('btn-crawl-start').addEventListener('click', async function () {
      const btn = this;
      btn.disabled = true;
      try {
        const q = ($('in-crawl-q') && $('in-crawl-q').value || '').trim();
        await api('/api/crawl/start', { method: 'POST', body: {
          queries: q,
          pages: Number($('in-crawl-pages') && $('in-crawl-pages').value) || 3,
          max: Number($('in-crawl-max') && $('in-crawl-max').value) || 20000
        } });
        toast(T('爬虫已在后台启动'));
        refreshCrawl();
        startCrawlPoll();
      } catch (e) { toastErr(e); btn.disabled = false; }
    });
    if ($('btn-crawl-stop')) $('btn-crawl-stop').addEventListener('click', async function () {
      try {
        await api('/api/crawl/stop', { method: 'POST', body: {} });
        toast(T('已请求停止，当前请求结束后退出'));
        refreshCrawl();
      } catch (e) { toastErr(e); }
    });
    if ($('btn-eq-reset')) {
      $('btn-eq-reset').addEventListener('click', function () {
        saveEQ({ low: 0, mid: 0, high: 0 });
        saveSpace('off');
        toast(T('EQ 与空间音效已归零'));
      });
    }

    // 多选操作条
    if ($('pick-add')) $('pick-add').addEventListener('click', function () {
      const ids = pickIDs();
      if (!ids.length) return;
      window.MPList.pick(ids);
    });
    if ($('pick-play')) $('pick-play').addEventListener('click', function () {
      const ids = pickIDs();
      if (!ids.length) return;
      const queue = S.lib.items.filter(function (x) { return S.picked.has(x.id); }).map(itemFromEntry);
      if (!queue.length) return;
      clearPick();
      playItem(queue[0], queue, 0);
    });
    if ($('pick-clear')) $('pick-clear').addEventListener('click', clearPick);

    // 播放列表页的按钮
    const on = function (id, fn) { const el = $(id); if (el) el.addEventListener('click', fn); };
    on('btn-pl-new', function () { window.MPList.newList(); });
    on('btn-pl-empty-new', function () { window.MPList.newList(); });
    on('btn-pl-import', function () { window.MPList.importMusic(); });
    on('btn-pl-empty-import', function () { window.MPList.importMusic(); });
    on('btn-pl-import-file', function () { if ($('pl-file-input')) $('pl-file-input').click(); });
    if ($('pl-file-input')) {
      $('pl-file-input').addEventListener('change', function () {
        const f = this.files && this.files[0];
        if (!f) return;
        const kind = /\.xml$/i.test(f.name) ? 'xml' : 'm3u';
        f.text().then(function (text) { window.MPList.importText(kind, text, f.name); });
        this.value = '';
      });
    }
    on('btn-pld-play', function () { const id = window.MPList.currentId(); if (id) window.MPList.play(id); });
    on('btn-pld-add', function () { window.MPList.openAdd(); });
    on('btn-pld-rename', function () { window.MPList.renameCurrent(); });
    on('btn-pld-del', function () { window.MPList.removeCurrent(); });
    on('btn-pld-back', function () { go('playlists'); });
    $('btn-lyric-export').addEventListener('click', exportLRC);
    $('btn-lyric-import').addEventListener('click', function () {
      if (!S.current) { toast(T('先播放一首')); return; }
      $('lyric-file-input').click();
    });
    $('lyric-file-input').addEventListener('change', function () {
      const f = this.files && this.files[0];
      this.value = '';
      if (!f || !S.current) return;
      const ext = extOf(f.name);
      if (S.current.mediaId) {
        f.text().then(function (text) {
          return api('/api/lyric/' + encodeURIComponent(S.current.mediaId) + '?ext=' + encodeURIComponent(ext), {
            method: 'POST',
            body: text,
            headers: { 'Content-Type': 'text/plain; charset=utf-8' }
          });
        }).then(function (data) {
          applyLyric({ ok: true, doc: data.doc, source: 'manual' }, S.current);
          toast(T('已导入并缓存，') + (data.doc.cues ? data.doc.cues.length : 0) + T(' 行'));
        }).catch(function (e) { toastErr(e); });
      } else {
        f.text().then(function (text) {
          S.current.lyricText = text;
          S.current.lyricExt = ext;
          applyLyric({ ok: true, doc: L.parseAuto(text, ext), source: 'file' }, S.current);
          toast(T('已载入歌词 ') + f.name);
        });
      }
    });

    $('btn-reveal').addEventListener('click', function () {
      if (!S.current || !S.current.mediaId) return;
      api('/api/open', { method: 'POST', body: { id: S.current.mediaId, action: 'reveal' } }).catch(function (e) { toastErr(e); });
    });
    $('btn-open-player').addEventListener('click', function () {
      if (!S.current || !S.current.mediaId) return;
      api('/api/open', { method: 'POST', body: { id: S.current.mediaId, action: 'player' } }).catch(function (e) { toastErr(e); });
    });

    if (window.MPFav) {
      $('btn-fav').addEventListener('click', function () {
        const ref = refFromItem(S.current);
        if (ref) window.MPFav.toggle(ref);
      });
      $('btn-download').addEventListener('click', function () {
        const ref = refFromItem(S.current);
        if (ref) window.MPFav.download(ref);
      });
      $('btn-tracklists').addEventListener('click', function () {
        const ref = refFromItem(S.current);
        if (ref) window.MPFav.openLists(ref);
      });
    }

    $('modal-close').addEventListener('click', closeModal);
    $('modal').addEventListener('click', function (ev) {
      if (ev.target === this) closeModal();
    });

    // 设置
    const toggle = function (id, field) {
      const el = $(id);
      if (!el) return;
      el.addEventListener('change', function () {
        const patch = {};
        patch[field] = !!this.checked;
        patchConfig(patch, function (err) {
          if (!err) toast(T('已保存'));
        });
      });
    };
    toggle('sw-lrclib', 'enableLRCLIB');
    toggle('sw-kugou', 'enableKugou');
    toggle('sw-netease-source', 'enableNeteaseSource');
    toggle('sw-netease', 'enableNeteaseLyricSearch');
    toggle('sw-sidecar', 'writeSidecar');
    toggle('sw-itunes', 'enableITunes');
    toggle('sw-archive', 'enableArchive');
    toggle('sw-kuwo', 'enableKuwo');
    toggle('sw-netease-search', 'enableNeteaseSearch');
    toggle('sw-kugou-search', 'enableKugouSearch');
    toggle('sw-gequbao', 'enableGequbao');
    toggle('sw-auto-dl', 'autoSaveKuwoSearch');
    toggle('sw-ai', 'aiIdentify');
    toggle('sw-ai-audio', 'aiUploadAudio');
    toggle('sw-awake', 'keepAwake');

    if ($('in-dl-dir') && !$('in-dl-dir').dataset.touched && S.config) {
      $('in-dl-dir').value = S.config.downloadDir || '';
    }
    if ($('in-dl-dir')) {
      $('in-dl-dir').addEventListener('input', function () { this.dataset.touched = '1'; });
    }
    if ($('btn-save-dl')) {
      $('btn-save-dl').addEventListener('click', function () {
        patchConfig({ downloadDir: $('in-dl-dir').value.trim() }, function (err) {
          if (!err) { toast(T('已保存')); if (S.config) S.config.downloadDir = $('in-dl-dir').value.trim(); }
        });
      });
    }

    ['in-os-key', 'in-jamendo', 'in-sources', 'in-token', 'in-ai-base', 'in-ai-model', 'in-ai-key',
      'in-peers', 'in-node-name'].forEach(function (id) {
      const el = $(id);
      if (el) el.addEventListener('input', function () { this.dataset.touched = '1'; });
    });

    const addDirFromInput = function () {
      const v = $('dir-input').value.trim();
      // 输入框空着就点「添加目录」时，直接走系统目录选择框；以前这里静默
      // return，看起来像按钮没反应。
      if (!v) { openFolder(); return; }
      const dirs = ((S.config && S.config.mediaDirs) || []).slice();
      if (dirs.indexOf(v) >= 0) { toast(T('这个目录已经在列表里')); return; }
      dirs.push(v);
      $('dir-input').value = '';
      saveDirs(dirs);
    };
    $('dir-form').addEventListener('submit', function (ev) {
      ev.preventDefault();
      addDirFromInput();
    });
    // 桌面 WebView 里表单的隐式提交偶尔不触发，按钮上再绑一次；空输入时
    // 会落到 openFolder，等于「添加目录」就是选目录。
    $('btn-add-dir').addEventListener('click', function (ev) {
      ev.preventDefault();
      addDirFromInput();
    });

    $('btn-save-peers').addEventListener('click', function () {
      const btn = this;
      const lines = $('in-peers').value.split('\n');
      const peers = [];
      for (let i = 0; i < lines.length; i++) {
        const line = lines[i].trim();
        if (!line) continue;
        let name = '';
        let url = line;
        const eq = line.indexOf('=');
        if (eq > 0) { name = line.slice(0, eq).trim(); url = line.slice(eq + 1).trim(); }
        if (!url) continue;
        peers.push({ name: name, url: url });
      }
      btn.disabled = true;
      patchConfig({ peers: peers, nodeName: $('in-node-name').value.trim() }, function (err) {
        btn.disabled = false;
        if (err) return;
        $('in-peers').dataset.touched = '';
        $('in-node-name').dataset.touched = '';
        toast(peers.length ? T('已保存，正在刷新对端曲库') : T('已清空对端'));
        loadLibrary().catch(function () {});
      });
    });

    // 对端体检：列表拿得到吗？第一首真能取到 1KB 吗？断了断在哪一段。
    if ($('btn-probe-peers')) {
      $('btn-probe-peers').addEventListener('click', function () {
        const btn = this;
        btn.disabled = true;
        btn.textContent = T('检查中…');
        api('/api/peer/probe').then(function (d) {
          const list = d.peers || [];
          if (!list.length) { toast(T('还没有配置对端')); return; }
          const lines = list.map(function (p) {
            const head = p.name + '：';
            if (!p.snapshotOk) return head + T('连不上（') + (p.error || '') + '）';
            let msg = T('列表 ') + p.items + T(' 首');
            if (p.mediaOk) msg += T('，取流正常（') + p.mediaCode + ' · ' + p.mediaBytes + T(' 字节') + (p.mediaType ? ' · ' + p.mediaType : '') + '）';
            else msg += T('，但取流失败：') + (p.mediaError || '');
            return head + msg;
          });
          if ($('peers-hint')) $('peers-hint').textContent = lines.join('；');
          toast(T('检查完成，结果见下方说明'), false);
        }).catch(function (e) {
          toastErr(e);
        }).then(function () {
          btn.disabled = false;
          btn.textContent = T('检查对端能不能放歌');
        });
      });
    }

    $('btn-save-sources').addEventListener('click', function () {
      let arr;
      const raw = $('in-sources').value.trim();
      if (!raw) arr = [];
      else {
        try { arr = JSON.parse(raw); } catch (e) { toast(T('JSON 格式不对：') + e.message, true); return; }
        if (!Array.isArray(arr)) { toast(T('必须是一个 JSON 数组'), true); return; }
      }
      const patch = { sources: arr };
      if ($('in-jamendo').dataset.touched) patch.jamendoClientId = $('in-jamendo').value.trim();
      if ($('in-os-key').dataset.touched) patch.opensubtitlesApiKey = $('in-os-key').value.trim();
      patchConfig(patch, function (err) {
        if (err) return;
        $('in-jamendo').dataset.touched = '';
        $('in-os-key').dataset.touched = '';
        toast(T('音源配置已保存'));
      });
    });

    $('sw-autocache').addEventListener('change', function () {
      const on = this.checked;
      patchConfig({ autoCacheLyrics: on }, function (err) {
        if (err) return;
        if ($('tag-cache')) $('tag-cache').textContent = on ? T('自动') : T('已关闭');
        toast(on ? T('已开启：扫描后自动缓存歌词') : T('已关闭自动缓存'));
        if (on) refreshCacheChip();
      });
    });

    $('btn-cache-now').addEventListener('click', function () {
      const btn = this;
      btn.disabled = true;
      api('/api/cache/run', { method: 'POST' }).then(function (d) {
        if (!d.ok) { toast(d.error || d.hint || T('没跑起来'), true); return; }
        if (d.already) { toast(T('已经在后台缓存了（还剩 ') + (d.pending || 0) + T(' 首）')); return; }
        if (!d.pending) { toast(d.hint || T('没有需要缓存的曲目')); return; }
        toast(T('已开始后台缓存 ') + d.pending + T(' 首'));
        refreshCacheChip(true);
      }).catch(function (e) { toastErr(e); })
        .then(function () { btn.disabled = false; });
    });

    $('btn-save-ai').addEventListener('click', function () {
      const patch = {
        aiIdentify: !!$('sw-ai').checked,
        aiUploadAudio: !!$('sw-ai-audio').checked
      };
      if ($('in-ai-base').dataset.touched) patch.aiBaseUrl = $('in-ai-base').value.trim();
      if ($('in-ai-model').dataset.touched) patch.aiModel = $('in-ai-model').value.trim();
      if ($('in-ai-key').dataset.touched && $('in-ai-key').value.trim()) patch.aiApiKey = $('in-ai-key').value.trim();
      patchConfig(patch, function (err) {
        if (err) return;
        ['in-ai-base', 'in-ai-model', 'in-ai-key'].forEach(function (id) { $(id).dataset.touched = ''; });
        $('in-ai-key').value = '';
        toast(T('AI 识别设置已保存'));
      });
    });

    $('btn-ai-test').addEventListener('click', function () {
      const btn = this;
      btn.disabled = true;
      api('/api/ai/check', { method: 'POST' }).then(function (d) {
        toast(d.ok ? T('连通正常（') + (d.model || T('模型')) + '）' : (d.hint || T('接口不可用')), !d.ok);
      }).catch(function (e) { toastErr(e); }).then(function () { btn.disabled = false; });
    });

    $('btn-identify-batch').addEventListener('click', function () {
      const btn = this;
      if (btn.disabled) return;
      btn.disabled = true;
      toast(T('正在逐条识别未匹配曲目…'));
      api('/api/library/identify', { method: 'POST', body: { limit: 20, apply: true, onlyMissing: true } })
        .then(function (d) {
          const extra = d.failed ? '，' + d.failed + T(' 条没把握') : '';
          toast(T('识别完成：处理 ') + d.processed + T(' 条，写回 ') + d.updated + T(' 条') + extra);
          return loadLibrary();
        })
        .catch(function (e) { toastErr(e); })
        .then(function () { btn.disabled = false; });
    });

    $('btn-identify').addEventListener('click', function () {
      const item = S.current;
      if (!item || !item.mediaId) { toast(T('先播放一首曲库里的歌')); return; }
      const btn = this;
      if (btn.disabled) return;
      btn.disabled = true;
      toast(T('正在识别这首歌…'));
      api('/api/track/' + encodeURIComponent(item.mediaId) + '/identify', {
        method: 'POST',
        body: { apply: true, audio: true, fetchLyrics: true }
      }).then(function (d) {
        const best = d.best || {};
        if (d.item) {
          item.title = d.item.title || item.title;
          item.artist = d.item.artist || item.artist;
          item.album = d.item.album || item.album;
          $('art-title').textContent = item.title;
          $('art-artist').textContent = [item.artist, item.album].filter(Boolean).join(' · ');
        }
        if (d.apply) {
          toast(T('已识别为 ') + [best.title, best.artist].filter(Boolean).join(' - ') +
            (best.verified ? '' : T('（未经歌词库校验，建议核对）')));
          loadLyricFor(item, false, 0);
          loadLibrary().catch(function () {});
        } else {
          toast(d.error || (T('没找到可靠结果') + (best.title ? T('，最接近：') + best.title : '')), true);
        }
      }).catch(function (e) {
        toastErr(e);
      }).then(function () { btn.disabled = false; });
    });

    const langSel = $('lang-select');
    if (langSel) langSel.addEventListener('change', function () {
      const v = langSel.value === 'zh' ? 'zh' : 'en';
      LS.set('lang', v);
      I18N.setLang(v);
      // 存到服务端配置，换设备/换浏览器时保持一致；失败也不影响本地已生效
      api('/api/config', { method: 'POST', body: { language: v === 'zh' ? 'zh-CN' : 'en' } }).catch(function () {});
      I18N.localizeDOM(document.body);
      if (PAL) PAL.apply(document.documentElement.style.getPropertyValue('--bg'), false);
      $('lang-select').value = v;
      // 不重载页面：保住当前播放、队列与进度，只把当前视图的动态文案重画一遍
      renderMini();
      if (S.view === 'library') renderLibrary();
      if (S.view === 'settings') { renderSettings(); renderFxSettings(); I18N.localizeDOM($('view-settings')); }
      if (S.view === 'playlist' && window.MPList) window.MPList.render();
      if (S.view === 'playlists' && window.MPList) window.MPList.render();
      if (S.view === 'favorites' && window.MPFav) window.MPFav.render();
      if (S.current) { renderBadges(S.current, LV.doc || null, S.lyricSource || ''); }
      if (typeof updateNowLyric === 'function') updateNowLyric();
      toast(v === 'zh' ? '语言已切换：中文' : 'Language switched: English');
    });


    if ($('btn-save-client-token')) {
      $('btn-save-client-token').addEventListener('click', function () {
        const v = $('in-client-token').value.trim();
        if (!v) { toast(T('先填访问令牌再保存'), true); return; }
        // 只存本机：这一步不需要任何权限，所以「没有令牌就什么都点不动」的死锁
        // 在这里断开。存完刷新一次，媒体流/封面这些独立请求才能一起带上。
        LS.set('token', v);
        S.token = v;
        toast(T('已保存，正在重新加载'));
        setTimeout(function () { location.reload(); }, 250);
      });
    }
    if ($('btn-clear-client-token')) {
      $('btn-clear-client-token').addEventListener('click', function () {
        LS.set('token', '');
        S.token = '';
        toast(T('已清除本机令牌'));
        setTimeout(function () { location.reload(); }, 250);
      });
    }

    $('btn-save-token').addEventListener('click', function () {
      const v = $('in-token').value.trim();
      const patch = { authToken: v };
      patchConfig(patch, function (err) {
        if (err) return;
        if (v) { S.token = v; LS.set('token', v); }
        $('in-token').value = '';
        $('in-token').dataset.touched = '';
        toast(v ? T('访问令牌已设置，后续请求会带上') : T('已关闭访问令牌'));
      });
    });

    $('btn-clear-files').addEventListener('click', function () {
      S.files = [];
      S.queue = S.queue.filter(function (x) { return x.source !== 'file'; });
      renderSettings();
      toast(T('已清空本次打开的本地文件'));
    });

    // 键盘
    document.addEventListener('keydown', function (ev) {
      const tag = (ev.target && ev.target.tagName) || '';
      const typing = /INPUT|TEXTAREA|SELECT/.test(tag) || (ev.target && ev.target.isContentEditable);
      if (ev.key === 'Escape') { closeModal(); return; }
      if (typing) return;
      if (ev.code === 'Space' && S.current) { ev.preventDefault(); player.toggle(); }
      else if (ev.key === 'ArrowLeft' && S.current) { ev.preventDefault(); player.nudge(-5); }
      else if (ev.key === 'ArrowRight' && S.current) { ev.preventDefault(); player.nudge(5); }
      else if (ev.key === 'ArrowUp' && S.current) {
        ev.preventDefault();
        const v = Math.min(5, player._volume + 0.1);
        player.setVolume(v);
        LS.set('volume', v);
        syncVolumeUI();
      } else if (ev.key === 'ArrowDown' && S.current) {
        ev.preventDefault();
        const v = Math.max(0, player._volume - 0.1);
        player.setVolume(v);
        LS.set('volume', v);
        syncVolumeUI();
      } else if (ev.key === 'm' || ev.key === 'M') {
        ev.preventDefault();
        player.toggleMute();
        syncVolumeUI();
      } else if (ev.key === 'r' || ev.key === 'R') {
        ev.preventDefault();
        cycleRepeat();
      } else if (ev.key === '/') { ev.preventDefault(); $('q').focus(); }
    });

    // 拖拽文件
    let dragDepth = 0;
    const mask = document.createElement('div');
    mask.className = 'drop-mask';
    mask.hidden = true;
    mask.innerHTML = T('<div class="box">松手即可播放<br><span class="tiny">音频 / 视频 / 同名 .lrc .srt .vtt .ass</span></div>');
    document.body.appendChild(mask);
    window.addEventListener('dragenter', function (ev) {
      if (!ev.dataTransfer || Array.prototype.indexOf.call(ev.dataTransfer.types || [], 'Files') < 0) return;
      dragDepth++;
      mask.hidden = false;
    });
    window.addEventListener('dragover', function (ev) { ev.preventDefault(); });
    window.addEventListener('dragleave', function () {
      dragDepth = Math.max(0, dragDepth - 1);
      if (!dragDepth) mask.hidden = true;
    });
    window.addEventListener('drop', function (ev) {
      ev.preventDefault();
      dragDepth = 0;
      mask.hidden = true;
      if (ev.dataTransfer && ev.dataTransfer.files && ev.dataTransfer.files.length) {
        acceptFiles(ev.dataTransfer.files);
      }
    });

    // 播放器事件
    player.on('time', updatePlayhead);
    player.on('duration', function (d) {
      if (!d && S.current && S.current.duration) d = S.current.duration;
      $('t-dur').textContent = fmtTime(d);
      if (S.current && !S.current.duration && d > 0) {
        S.current.duration = d;
        if (S.current.mediaId) {
          api('/api/track/' + encodeURIComponent(S.current.mediaId) + '/duration', {
            method: 'POST', body: { duration: d }
          }).catch(function () {});
        }
      }
    });
    player.on('playstate', function (playing) {
      LV.setPlaying(playing);
      setPlayIcon(playing);
      if (playing && S.blockedShown) { S.blockedShown = false; }
      $('stage-msg').hidden = true;
      // 在听人数：继续播放就重新报到，暂停立刻退出，别让人以为你还在听
      if (playing) listenStart(S.current);
      else listenStop();
    });
    player.on('ended', handleTrackEnded);
    player.on('error', function (msg) {
      // 别人的歌：先按「浏览器直连那台机器」播；直连不通（证书、端口、WAF）
      // 就自动改走本机中转一次，而不是留一句看不懂的播放失败。
      const cur = S.current;
      if (cur && cur.relayUrl && !cur.relayed) {
        const at = (player.el && player.el.currentTime) || 0;
        const next = Object.assign({}, cur, { url: cur.relayUrl, relayed: true });
        if (S.queue && S.queue[S.qi] && S.queue[S.qi].mediaId === cur.mediaId) S.queue[S.qi] = next;
        S.current = next;
        toast(T('直连「') + (cur.peerName || cur.peer || '') + T('」没成功，已改由本机中转'));
        player.load(next, true);
        if (at > 0.2) setTimeout(function () { player.seekTo(at); }, 400);
        return;
      }
      // 酷我 CDN 直链过期或被源站拒绝：立刻退回本站 /api/kuwo/stream 代理，
      // 比重新搜一次换源快，也不会把「直链失效」误报成播放失败。
      if (cur && cur.fallbackUrl && !cur.fallbackTried) {
        const at = (player.el && player.el.currentTime) || 0;
        const next = Object.assign({}, cur, { url: cur.fallbackUrl, fallbackUrl: '', fallbackTried: true });
        if (S.queue && S.queue[S.qi] && S.queue[S.qi].key === cur.key) S.queue[S.qi] = next;
        S.current = next;
        toast(T('直链失效，已切回本站代理'));
        player.load(next, true);
        if (at > 0.2) setTimeout(function () { player.seekTo(at); }, 400);
        return;
      }
      function showPlayError(text) {
        // 播放失败是用户最常报的现象，顺手把原因上报一次，服务端能直接看到
        // 是哪首歌、什么源、元素报的什么错（老 Safari 只能靠这个复盘）。
        try {
          if (window.__mpReport) {
            const el = player.el;
            window.__mpReport('media',
              (text || 'play error') + ' | track=' + ((S.current && (S.current.title || S.current.id)) || '') +
              ' src=' + ((S.current && S.current.source) || '') +
              ' code=' + ((el && el.error && el.error.code) || 0) +
              ' net=' + ((el && el.networkState) || 0) + '/' + ((el && el.readyState) || 0),
              (el && el.error && el.error.message) || '');
          }
        } catch (e) { /* 上报不能影响提示 */ }
        const box = $('stage-msg');
        box.innerHTML = '<span>' + esc(text || T('播放失败')) + '</span>';
        const retry = document.createElement('button');
        retry.className = 'mini-btn';
        retry.textContent = T('用系统播放器打开');
        retry.addEventListener('click', function () {
          if (S.current && S.current.mediaId && S.desktop) {
            api('/api/open', { method: 'POST', body: { id: S.current.mediaId, action: 'player' } }).catch(function (e) { toastErr(e); });
          } else {
            toast(T('浏览器内核不支持这个容器（如 .mkv/.avi），桌面端可用系统播放器'), true);
          }
        });
        box.appendChild(retry);
        box.hidden = false;
      }
      // 远程源放不了：先自动换一个音源，换不到再报错。
      const retry = (cur && cur.source === 'remote') ? tryAltSource(cur) : Promise.resolve(false);
      retry.then(function (ok) {
        if (ok) return;
        // 旧版 Android WebView 在切视图/重设 src 的瞬间会抛一次假 error，音频其实还在走。
        // 等 600ms 复核：元素确实停在错误状态才报，避免「正在播却显示播放失败」。
        setTimeout(function () {
          const el = player.el;
          if (S.current !== cur) return;
          if (el && !el.paused && !el.ended && el.readyState >= 2 && !el.error) return;
          showPlayError(msg);
        }, 600);
      });
    });
    // 老设备上 WebAudio 链起不来时，声音会退回原生直通（没有 EQ / 响度）。
    // 这属于「能听就别打扰」，只提示一次，别每次都弹。
    player.on('fxoff', function (state) {
      if (S.fxOffShown) return;
      S.fxOffShown = true;
      toast(T('这台设备的音频效果链起不来（') + String(state || '') + T('），已改用直通播放，音乐照常可听'));
      try { window.__mpReport && window.__mpReport('fx', 'fx ctx state=' + state, ''); } catch (e) {}
    });
    player.on('blocked', function () {
      if (S.blockedShown) return;
      S.blockedShown = true;
      const box = $('stage-msg');
      box.innerHTML = T('<span>浏览器拦截了自动播放，点一下播放键继续</span>');
      box.hidden = false;
      setPlayIcon(false);
    });
    player.on('load', function (item) {
      $('art-title').textContent = item.title || '';
      $('art-artist').textContent = [item.artist, item.album].filter(Boolean).join(' · ');
      renderMini();
      paintPlayingRows();
    });

    window.addEventListener('pagehide', function () { saveSession(true); chatUnload(); });
    window.addEventListener('beforeunload', function () { saveSession(true); chatUnload(); });
    window.addEventListener('resize', measureBars);
    window.addEventListener('resize', renderMini);
    window.addEventListener('resize', scheduleSettingsMasonry);
    if (window.ResizeObserver) {
      const ro = new ResizeObserver(measureBars);
      const head = document.querySelector('header.topbar');
      const foot = document.querySelector('footer.site-footer');
      if (head) ro.observe(head);
      if (foot) ro.observe(foot);
    }
  }

  // 鼠标/手指移到导航上时提前把目标页数据拉进缓存，点击时直接渲染。
  function bindTabPrefetch() {
    const warm = function (view) {
      try {
        if (view === 'discover' && window.MPDiscover) window.MPDiscover.render();
        else if (view === 'favorites' && window.MPFav) window.MPFav.load().catch(function () {});
        else if (view === 'playlists' && window.MPList) window.MPList.load().catch(function () {});
      } catch (e) { }
    };
    $$('#tabs a').forEach(function (a) {
      const view = a.dataset.tab;
      if (!view) return;
      const once = function () { warm(view); };
      a.addEventListener('pointerenter', once, { once: true });
      a.addEventListener('touchstart', once, { once: true, passive: true });
      a.addEventListener('focus', once, { once: true });
    });
  }

  /* ── 启动 ─────────────────────────────────────────── */
  function footerFallback() {
    const box = $('foot-links');
    if (!box) return;
    setTimeout(function () {
      if (box.innerHTML.trim()) return;
      box.innerHTML = '<a href="/">mplay</a><a href="https://github.com/hktalent" target="_blank" rel="noopener">GitHub</a>' +
        T('<span class="tiny">本地与在线歌词同步的音视频播放器</span>');
      measureBars();
    }, 900);
  }

  /* ── 导航计数 / 定时自动刷新（v3.5.1）─────────────── */
  function setNavCount(id, n) {
    const el = $(id);
    if (!el) return;
    if (n === null || n === undefined || isNaN(Number(n))) { el.textContent = ''; return; }
    el.textContent = '(' + Number(n) + ')';
  }

  function updateNavCounts() {
    // 还没拿到曲库响应时不要先写 (0)，否则设置/搜索页会短暂显示错误的总数。
    if (S.lib.loaded) setNavCount('nav-count-library', S.lib.total || 0);
    if (window.MPList && window.MPList.count) setNavCount('nav-count-playlists', window.MPList.count());
    if (window.MPFav && window.MPFav.count) setNavCount('nav-count-favorites', window.MPFav.count());
  }

  // 登录/退出后，收藏、播放列表、私有曲库都要立刻换成当前账号的数据。
  // 以前只有账号浮标会变，列表要手动刷新整页才更新。
  function refreshAccountScoped() {
    // 账号切换后，旧账号的收藏/列表/曲库缓存必须立即作废。
    invalidateApiCache();
    if (window.MPFav) {
      if (S.view === 'favorites') {
        window.MPFav.render();
      } else {
        window.MPFav.load().then(function () {
          window.MPFav.paint();
          updateNavCounts();
        }).catch(function () {});
      }
    }
    if (window.MPList) {
      if (S.view === 'playlists') {
        window.MPList.render();
      } else if (S.view === 'playlist') {
        const id = window.MPList.currentId && window.MPList.currentId();
        if (id) window.MPList.renderDetail(id);
      } else {
        window.MPList.load().then(function () { updateNavCounts(); }).catch(function () {});
      }
    }
    loadLibrary().catch(function () {});
  }

  let autoRefreshTimer = 0;

  function autoRefreshTick() {
    if (document.hidden) return;
    if (S.view === 'library') loadLibrary().catch(function () {});
    else if (S.view === 'favorites' && window.MPFav) window.MPFav.render();
    else if (S.view === 'playlists' && window.MPList) window.MPList.render();
    else if (S.view === 'discover' && window.MPDiscover && window.MPDiscover.refresh) window.MPDiscover.refresh();
    updateNavCounts();
  }

  function applyAutoLayout() {
    document.documentElement.classList.toggle('layout-auto', !!S.autoLayout);
    const sel = $('sel-auto-layout');
    if (sel) sel.value = S.autoLayout ? '1' : '0';
  }

  function applyAutoRefresh() {
    if (autoRefreshTimer) { clearInterval(autoRefreshTimer); autoRefreshTimer = 0; }
    const min = Math.max(0, Number(S.autoRefresh) || 0);
    if (min > 0) autoRefreshTimer = setInterval(autoRefreshTick, min * 60 * 1000);
    const sel = $('sel-auto-refresh');
    if (sel) sel.value = String(min);
  }

  async function init() {
    // 静态文案（index.html）先翻译一遍，动态文案由 T() 在各渲染处处理
    I18N.localizeDOM(document.body);
    window.addEventListener('mplay:account', refreshAccountScoped);
    const langSel = $('lang-select');
    if (langSel) langSel.value = S.lang;
    measureBars();
    bind();
    watchSettingsI18n();
    const autoSel = $('sel-auto-refresh');
    if (autoSel) {
      autoSel.value = String(S.autoRefresh);
      autoSel.addEventListener('change', function () {
        S.autoRefresh = Math.max(0, Number(this.value) || 0);
        LS.set('autoRefresh', S.autoRefresh);
        applyAutoRefresh();
      });
    }
    applyAutoRefresh();
    const layoutSel = $('sel-auto-layout');
    if (layoutSel) {
      layoutSel.value = S.autoLayout ? '1' : '0';
      layoutSel.addEventListener('change', function () {
        S.autoLayout = this.value === '1';
        LS.set('autoLayout', S.autoLayout ? '1' : '0');
        applyAutoLayout();
      });
    }
    applyAutoLayout();
    bindPointerGlow();
    bindLibraryPin();
    bindViewHeads();
    const themePresets = $('theme-presets');
    if (themePresets && PAL) {
      themePresets.addEventListener('click', function (e) {
        const b = e.target.closest('.theme-swatch');
        if (!b) return;
        PAL.apply(b.dataset.bg, true);
      });
    }
    const themeBg = $('theme-bg');
    if (themeBg && PAL) {
      themeBg.addEventListener('input', function () { PAL.apply(this.value, false); });
      themeBg.addEventListener('change', function () { PAL.apply(this.value, true); });
    }
    const themeReset = $('theme-reset');
    if (themeReset && PAL) {
      themeReset.addEventListener('click', function () { PAL.apply(PAL.DEFAULT_BG, true); });
    }
    setInterval(paintSeekWave, 700);
    // 播放列表模块：注入它需要的少数几个能力，避免两个文件互相引用内部函数
    if (window.MPList) {
      window.MPList.boot({
        api: api,
        withToken: withToken,
        T: T,
        esc: esc,
        fmtTime: fmtTime,
        toast: toast,
        toastErr: toastErr,
        go: go,
        playItem: playItem,
        itemFromEntry: itemFromEntry,
        itemFromRef: itemFromRef,
        openModal: openModal,
        closeModal: closeModal,
        fuzzyFilter: fuzzyFilter,
        state: function () { return S; },
        dragIds: function () { return S.dragIds || []; },
        updateNavCounts: updateNavCounts
      });
      window.MPList.load().then(function () { updateNavCounts(); }).catch(function () {});
    }
    if (window.MPFX) {
      window.MPFX.boot({
        T: T,
        esc: esc,
        state: function () { return S; },
        player: function () { return player; },
        openModal: openModal,
        closeModal: closeModal,
        toast: toast,
        saveFx: saveFx,
        saveEQ: saveEQ,
        saveSpace: saveSpace,
        saveVolume: function (v) { LS.set('volume', v); syncVolumeUI(); },
        setVizStyle: setVizStyle,
        setVizColor: setVizColor
      });
    }

    // 收藏 / 下载 / 所在列表模块（v2.0.0）
    if (window.MPFav) {
      window.MPFav.boot({
        api: api,
        withToken: withToken,
        T: T,
        esc: esc,
        fmtTime: fmtTime,
        toast: toast,
        toastErr: toastErr,
        go: go,
        openPlayer: openPlayerView,
        openModal: openModal,
        closeModal: closeModal,
        playItem: playItem,
        itemFromRef: itemFromRef,
        currentTrack: function () { return refFromItem(S.current); },
        state: function () { return S; },
        reloadLibrary: function () { return loadLibrary(); },
        updateNavCounts: updateNavCounts
      });
      window.MPFav.load().then(function () { window.MPFav.paint(); updateNavCounts(); }).catch(function () {});
    }
    paintEQ();
    applyAudioSettings();
    syncSegmented();
    syncFilters();
    bindLibActions();
    defaultDirPlaceholder();
    footerFallback();
    bindTabPrefetch();
    setPlayIcon(false);
    renderMini();

    const r = parseHash();
    // 刷新落在播放页时，先用水合会话里的来源和当前曲名，避免首屏短暂显示「曲库 › 正在播放」。
    if (r.view === 'player') {
      const resumed = LS.get('session', null);
      if (resumed) {
        if (resumed.origin && resumed.origin.view) S.origin = resumed.origin;
        if (resumed.queue && resumed.queue.length) {
          const qi = Math.max(0, Math.min(resumed.queue.length - 1, Number(resumed.qi) || 0));
          const t = resumed.queue[qi] || {};
          S.current = { title: t.title || '', artist: t.artist || '', album: t.album || '' };
        }
      }
    }
    show(r.view);
    if (r.view === 'search' && r.params.get('q')) {
      const bootQ = r.params.get('q');
      $('q').value = bootQ;
      S.searchMode = r.params.get('mode') === 'lyric' ? 'lyric' : 'song';
      syncSegmented();
      syncSearchClear();
      const snap = readSearchSnap();
      if (!(snap && snap.q === bootQ && snap.mode === S.searchMode && applySearchSnap(snap))) {
        runSearch(bootQ);
      }
    }

    try {
      await loadConfig();
      defaultDirPlaceholder();
    } catch (e) { /* 已提示 */ }
    try {
      await loadLibrary();
    } catch (e) {
      toastErr(e || new Error(T('曲库读取失败')));
    }
    if (!deepPlay(r.params)) {
      try { restoreSession(); } catch (e) { /* 旧数据损坏就当没有 */ }
    }
    connectEvents();

    // v3.4.1 起几个独立模块（锁屏控制 / 无缝衔接 / 桌面歌词 / 智能列表 / 转码）
    // 需要少量内部能力；这里只暴露最小的几样，不把整个 S 交出去。
    window.MPApp = {
      player: function () { return player; },
      state: function () { return S; },
      playItem: playItem,
      playRemote: playRemote,
      next: next,
      go: go,
      api: api,
      T: T,
      esc: esc,
      toast: toast,
      toastErr: toastErr,
      fmtTime: fmtTime,
      itemFromEntry: itemFromEntry,
      loadLibrary: function () { return loadLibrary(); },
      vizFocus: window.MPVF
    };
  }

  // init 自己也要兜住：老 Safari 上初始化里任何一处同步抛错，
  // 以前就是「页面空着、什么都不响」；现在至少留下里程碑和原因。
  function bootSafe() {
    try {
      const r = init();
      if (r && r.catch) {
        r.then(function () { try { window.__mpMark && window.__mpMark('ready'); } catch (e) {} })
          .catch(function (e) {
            try { window.__mpReport && window.__mpReport('boot', 'init failed: ' + ((e && e.message) || e), (e && e.stack) || ''); } catch (_) {}
          });
      } else {
        try { window.__mpMark && window.__mpMark('ready'); } catch (e) {}
      }
    } catch (e) {
      try { window.__mpReport && window.__mpReport('boot', 'init threw: ' + ((e && e.message) || e), (e && e.stack) || ''); } catch (_) {}
    }
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', bootSafe);
  } else {
    bootSafe();
  }
})();

/* 公网/隧道首次加载后，用 Service Worker 缓存应用壳；
   后续打开不再每次都等首页 HTML 走隧道。 */
if ('serviceWorker' in navigator) {
  (function reg(n) {
    navigator.serviceWorker.register('/sw.js', { updateViaCache: 'none' })
      .then(function (r) { try { r.update(); } catch (_) {} })
      .catch(function () {
        // 隧道刚重启时可能短暂 502，退避重试几次。
        if (n < 3) setTimeout(function () { reg(n + 1); }, 2000 * (n + 1));
      });
  })(0);
}
