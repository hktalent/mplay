/* mplay · 输出设备选择（v3.4.29）
 *
 * 只有 Chromium 系桌面浏览器实现了 HTMLMediaElement.setSinkId / AudioContext.setSinkId，
 * Safari（含 iOS / iPadOS）与 Firefox 没有任何办法指定输出设备，只能跟随系统默认。
 * 所以这里先做能力探测：不支持就隐藏入口，绝不让用户点了没反应。
 *
 * 两条输出路径都要管：
 *   1) 原生播放元素（<video>、频谱用的隐藏 <audio>、无缝播放的第二只元素）
 *   2) 按需音效链的 AudioContext —— 走了 EQ 之后声音是从 context 出去的，
 *      这时给元素设 sink 没用，必须给 context 设。
 */
(function (global) {
  'use strict';

  const KEY = 'mplay.sinkId';
  const MP = (global.MPSink = global.MPSink || {});

  const ua = navigator.userAgent || '';
  const isIOS = /iPad|iPhone|iPod/.test(ua) ||
    (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
  const proto = global.HTMLMediaElement && global.HTMLMediaElement.prototype;
  const hasElSink = !!(proto && typeof proto.setSinkId === 'function');
  const hasEnum = !!(navigator.mediaDevices && navigator.mediaDevices.enumerateDevices);

  // iOS 上的 setSinkId 即便存在也只会抛 NotSupportedError，直接当不支持。
  let ok = hasElSink && hasEnum && !isIOS;

  const ctxs = [];
  let current = '';          // 当前选择的 deviceId（'' = 系统默认）
  let currentLabel = '';
  let lastError = null;

  function readSaved() {
    try {
      const raw = localStorage.getItem(KEY);
      if (!raw) return null;
      const o = JSON.parse(raw);
      if (o && typeof o.id === 'string') return o;
    } catch (e) { /* 隐私模式 / 旧版本裸字符串 */ }
    return null;
  }
  function writeSaved(id, label) {
    try {
      if (!id) localStorage.removeItem(KEY);
      else localStorage.setItem(KEY, JSON.stringify({ id: id, label: label || '' }));
    } catch (e) { /* 忽略 */ }
  }

  (function boot() {
    const saved = readSaved();
    if (saved) { current = saved.id; currentLabel = saved.label || ''; }
  })();

  /* ── 媒体元素：新元素一播放就自动套用当前选择 ──────────────
     不能只在 set() 时遍历一次：无缝播放会新建元素、频谱的隐藏音轨也是后建的。 */
  function applyEl(el, id) {
    if (!el || typeof el.setSinkId !== 'function') return Promise.resolve();
    const want = id || '';
    if (el.__mpSink === want) return Promise.resolve();
    return el.setSinkId(want).then(function () {
      el.__mpSink = want;
    }).catch(function (err) {
      el.__mpSink = null;
      // NotAllowedError：没有设备权限（还没选过设备）；NotSupportedError：这台设备真做不到。
      if (err && (err.name === 'NotSupportedError' || err.name === 'InvalidStateError')) ok = false;
      throw err;
    });
  }

  if (ok) {
    const origPlay = proto.play;
    if (typeof origPlay === 'function' && !proto.__mpSinkPatched) {
      proto.play = function () {
        if (current) {
          const self = this;
          applyEl(self, current).catch(function () { /* 播放本身不该被设备切换拖垮 */ });
        }
        return origPlay.apply(this, arguments);
      };
      proto.__mpSinkPatched = true;
    }
  }

  function mediaEls() {
    try {
      return Array.prototype.slice.call(document.querySelectorAll('audio,video'));
    } catch (e) { return []; }
  }

  function applyAll(id) {
    const jobs = [];
    mediaEls().forEach(function (el) { jobs.push(applyEl(el, id)); });
    ctxs.forEach(function (c) {
      if (!c || typeof c.setSinkId !== 'function') return;
      jobs.push(c.setSinkId(id || '').catch(function (err) { lastError = err; }));
    });
    return Promise.all(jobs);
  }

  /* ── 设备列表 ──────────────────────────────────────── */
  function list() {
    if (!ok) return Promise.resolve([]);
    return navigator.mediaDevices.enumerateDevices().then(function (all) {
      const seen = {};
      const out = [];
      all.forEach(function (d) {
        if (d.kind !== 'audiooutput') return;
        // deviceId 为空的条目就是「系统默认」，它的语义和下拉框第一项重复；
        // 'communications' 是 Windows 给通话软件的同一只设备的第二个 id，也去掉。
        if (!d.deviceId || d.deviceId === 'default' || d.deviceId === 'communications') return;
        if (seen[d.deviceId]) return;
        seen[d.deviceId] = 1;
        out.push({ id: d.deviceId, label: d.label || '', group: d.groupId || '' });
      });
      return out;
    }).catch(function () { return []; });
  }

  /* 设备名要授权才给：Chromium 的 speaker-selection 权限拿到后 label 才有内容。
     没有权限时先退回 enumerateDevices 的「输出设备 1/2」占位，用户仍可选。 */
  function named(devs) {
    let n = 0;
    let anon = 0;
    const out = devs.map(function (d) {
      n += 1;
      if (!d.label) anon += 1;
      return { id: d.id, label: d.label || ('输出设备 ' + n) };
    });
    // 一个名字都拿不到说明还没授予 speaker-selection 权限：
    // 标一下，让用户知道该点「系统选择器…」而不是对着「输出设备 1/2」瞎猜。
    out.anonymous = anon === out.length && anon > 0;
    return out;
  }

  /* ── 对外 API ──────────────────────────────────────── */
  MP.ok = function () { return ok; };
  MP.current = function () { return current; };
  MP.currentLabel = function () {
    if (!current) return '';
    return currentLabel || '';
  };
  MP.lastError = function () { return lastError; };

  MP.trackCtx = function (ctx) {
    if (!ctx || ctxs.indexOf(ctx) >= 0) return ctx;
    ctxs.push(ctx);
    if (current && typeof ctx.setSinkId === 'function') {
      ctx.setSinkId(current).catch(function (err) { lastError = err; });
    }
    return ctx;
  };

  MP.list = function () {
    return list().then(named);
  };

  MP.set = function (id, label) {
    if (!ok) return Promise.reject(new Error('unsupported'));
    const want = id || '';
    return applyAll(want).then(function () {
      // 只要有一个元素/上下文报错就算失败：宁可退回默认，也不装作切过去了
      let bad = null;
      mediaEls().forEach(function (el) {
        if (el.__mpSink !== want) bad = bad || new Error('sink failed');
      });
      if (bad) throw bad;
      current = want;
      currentLabel = want ? (label || '') : '';
      writeSaved(want, currentLabel);
      lastError = null;
      return { id: current, label: currentLabel };
    }).catch(function (err) {
      lastError = err;
      // 权限不足时把界面拉回真实的输出状态，避免下拉框说谎
      const name = err && err.name;
      if (name === 'NotAllowedError' || name === 'NotSupportedError') ok = ok && name !== 'NotSupportedError';
      throw err;
    });
  };

  /* 系统选择器：Chrome 105+ 的 selectAudioOutput 会弹设备列表并顺带授予权限，
     比「先枚举再选」少一步 getUserMedia。不支持时退回枚举。 */
  MP.pick = function () {
    const md = navigator.mediaDevices;
    if (md && typeof md.selectAudioOutput === 'function') {
      return md.selectAudioOutput().then(function (d) {
        return MP.set(d.deviceId, d.label);
      });
    }
    return list().then(function (devs) {
      if (!devs.length) throw new Error('no-device');
      return devs;
    });
  };

  // 系统里插拔耳机 / 切换默认设备时把列表刷新一遍，界面靠这个事件重画
  MP.onDeviceChange = function (cb) {
    if (!navigator.mediaDevices || !navigator.mediaDevices.addEventListener) return function () {};
    const h = function () { cb(); };
    navigator.mediaDevices.addEventListener('devicechange', h);
    return function () { navigator.mediaDevices.removeEventListener('devicechange', h); };
  };
})(window);
