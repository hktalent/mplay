/* mplay · 无缝播放与交叉淡入（v3.4.1）
 *
 * 白皮书里「gapless」这件事，浏览器的难点从来不是解码，而是
 * `<audio>` 换 src 那一下：清空、重新握手、等首包，安静的空档就是「咔」。
 *
 * 这里的做法是提前把下一首装进一个隐藏的 <audio>（aux）里预缓冲：
 *   1) 交叉淡入 = 0：本首放完那一刻，aux 从头直接开播，同时把它提升成主元素。
 *      数据早在缓冲里，所以中间没有空档 —— 这才是真无缝。
 *   2) 交叉淡入 = N 秒：本首还剩 N 秒时 aux 开播，两边音量对拉
 *      （本首 1→0、下一首 0→1），本首自然放完后交接，听感是叠着过去的。
 *
 * 提升主元素 = 把 player.el 换成 aux、重新挂一遍事件、旧元素销毁。
 * 音效链（EQ / 空间音效）是绑死在具体元素上的 WebAudio MediaElementSource，
 * 所以一旦开了音效，本模块自动让路，退回原来的切歌方式 —— 宁可没有淡入，
 * 也不能让用户以为 EQ 还在工作。
 */
(function () {
  'use strict';

  var A = null;
  var p = null;
  var aux = null;          // 预缓冲用的隐藏元素
  var pre = null;          // { item, index }
  var xf = 0;              // 交叉淡入秒数
  var st = { active: false, timer: 0, from: 0 };
  var origEmit = null;
  var homeEl = null;       // 原始 <video id="video">，视频/回退时要用回来
  var LS_KEY = 'mplay.crossfade';

  function app() { return A || (A = window.MPApp); }
  function state() { var a = app(); return a ? a.state() : null; }
  function clamp(v, a, b) { return v < a ? a : (v > b ? b : v); }

  function readXf() {
    var v = parseFloat(localStorage.getItem(LS_KEY) || '0');
    if (!isFinite(v) || v < 0) { v = 0; }
    return clamp(v, 0, 12);
  }

  function audioOnly(it) {
    return !!(it && it.url && it.kind !== 'video');
  }

  // 下一首是谁：和 app.next(1) 的取法保持一致（不含随机播放的单曲循环）。
  function peekNext() {
    var S = state();
    if (!S || !S.queue || !S.queue.length) { return null; }
    if (S.repeat === 'one') { return null; }   // 单曲循环没有「下一首」
    var i = S.qi + 1;
    if (i >= S.queue.length) {
      if (S.repeat === 'all' && S.queue.length > 1) { i = 0; }
      else { return null; }
    }
    if (i === S.qi) { return null; }
    var it = S.queue[i];
    return audioOnly(it) ? { item: it, index: i } : null;
  }

  function makeAux() {
    var el = document.createElement('audio');
    el.preload = 'auto';
    el.setAttribute('playsinline', '');
    el.setAttribute('webkit-playsinline', '');
    el.volume = 0;
    return el;
  }

  function preload() {
    pre = null;
    if (!p) { return; }
    var nx = peekNext();
    if (!nx) { return; }
    if (!aux) { aux = makeAux(); }
    pre = nx;
    try {
      aux.src = nx.item.url;
      aux.load();
      // 开了 EQ / 空间音效时，预载元素同样要接进同一条 WebAudio 链，
      // 否则它一开口就是「没处理过」的声音，交接瞬间音色会跳一下。
      if (p.fx && p.attachFX) {
        var nodes = p.attachFX(aux);
        if (nodes) { nodes.gain.gain.value = 1; }
      }
    } catch (e) { pre = null; }
  }

  // 每绑一次事件就多一份监听：'ended' 会连锁触发两次 next。加个标记只绑一次。
  function rebind(el) {
    if (!el || el.__mpBound) { return; }
    el.__mpBound = 1;
    var save = p.el;
    p.el = el;
    try { p._bind(); } finally { p.el = save; }
  }

  // 交接后 DOM 里必须还有唯一一个 id="video"：
  // 账号模块的进度上报/续播是按 getElementById('video') 找元素的，
  // 元素被换掉又没更新 id，那之后的听歌记录就全丢了。
  function promoteToDOM(old, next) {
    try {
      old.removeAttribute('id');
      next.id = 'video';
      if (!next.parentNode && homeEl && homeEl.parentNode) {
        homeEl.parentNode.insertBefore(next, homeEl);
      }
    } catch (e) {}
    // 换下来的旧元素（除了原始 <video>，放视频还要用它）直接摘掉，
    // 否则一首一个，播一整天 DOM 里能攒出几百个空壳。
    try { if (old && old !== homeEl && old.parentNode) { old.parentNode.removeChild(old); } } catch (e) {}
    rebind(next);
    try { window.dispatchEvent(new CustomEvent('mplay:element')); } catch (e) {}
  }

  // 要放视频了：把主元素换回真正的 <video>（audio 元素放不了画面）
  function restoreHome() {
    if (!homeEl || p.el === homeEl) { return false; }
    var cur = p.el;
    try { cur.pause(); cur.removeAttribute('src'); cur.load(); } catch (e) {}
    try { cur.removeAttribute('id'); } catch (e) {}
    try { homeEl.setAttribute('id', 'video'); } catch (e) {}
    p.el = homeEl;
    if (p.fx && p.attachFX) {
      var hn = p.attachFX(homeEl);
      if (hn && p.fx) { try { p.fx.src.disconnect(); } catch (e) {} p.fx.src = hn.src; }
    }
    rebind(homeEl);
    p.isVideo = true;
    try { window.dispatchEvent(new CustomEvent('mplay:element')); } catch (e) {}
    return true;
  }

  function stopRamp() {
    if (!st.timer) { return; }
    try { clearInterval(st.timer); } catch (e) {}
    st.timer = 0;
  }

  function cancelXF(restoreVol) {
    stopRamp();
    if (st.active && aux) {
      try { aux.pause(); } catch (e) {}
      try { aux.currentTime = 0; } catch (e) {}
    }
    st.active = false;
    if (restoreVol && p && p.el) {
      try { p.el.volume = clamp(p._volume == null ? 1 : p._volume, 0, 1); } catch (e) {}
    }
  }

  function startXF(remain) {
    if (st.active || !aux || !pre) { return; }
    st.active = true;
    st.from = (p.el.currentTime || 0);
    try { aux.currentTime = 0; } catch (e) {}
    aux.volume = 0;
    var pr = aux.play();
    if (pr && pr.catch) { pr.catch(function () { cancelXF(true); }); }

    var base = clamp(p._volume == null ? 1 : p._volume, 0, 1);
    var startedAt = (window.performance && performance.now) ? performance.now() : Date.now();
    var span = Math.max(400, remain * 1000);
    var nowFn = function () { return (window.performance && performance.now) ? performance.now() : Date.now(); };

    // 用定时器推进而不是 rAF：标签页不可见 / 被节流时 rAF 会完全停摆，
    // 那样两边的音量就卡在起手那一刻 —— 淡入变成「下一首以 0 音量偷偷播完」。
    // rAF 在后台同样会被降到 1Hz，靠不住；50ms 一步的定时器哪里都跑得动。
    stopRamp();
    var ramp = function () {
      if (!st.active) { stopRamp(); return; }
      var t = clamp((nowFn() - startedAt) / span, 0, 1);
      try {
        aux.volume = clamp(base * t, 0, 1);
        p.el.volume = clamp(base * (1 - t), 0, 1);
      } catch (e) {}
      if (t >= 1) { stopRamp(); }
    };
    ramp();
    st.timer = setInterval(ramp, 50);
  }

  function handoff() {
    var nx = pre;
    var S = state();
    if (!nx || !aux || !S) { return false; }
    if (aux.readyState < 2) { return false; }

    var old = p.el;
    stopRamp();
    st.active = false;

    // 没做交叉淡入时，这里是「起跑」那一下；已在播时保持当前进度。
    if (aux.paused) {
      aux.volume = clamp(p._volume == null ? 1 : p._volume, 0, 1);
      var pr = aux.play();
      if (pr && pr.catch) { pr.catch(function () {}); }
    } else {
      aux.volume = clamp(p._volume == null ? 1 : p._volume, 0, 1);
    }

    var promoted = aux;
    if (p.fx && p.attachFX) {
      var gn = p.attachFX(promoted);
      if (gn && p.fx) { try { p.fx.src.disconnect(); } catch (e) {} p.fx.src = gn.src; }
    }
    p.el = promoted;
    aux = null;
    promoteToDOM(old, promoted);

    // 旧元素彻底放掉，别让它偷偷占一个解码器
    try {
      old.pause();
      old.removeAttribute('src');
      old.load();
    } catch (e) {}

    p.item = nx.item;
    p.isVideo = false;

    A.playItem(nx.item, S.queue, nx.index, undefined, { keepView: true, handoff: true });
    pre = null;
    setTimeout(preload, 500);
    return true;
  }

  function hookEmit() {
    if (!p || origEmit) { return; }
    origEmit = p.emit;
    p.emit = function (name, payload) {
      if (name === 'ended' && pre && aux && aux.readyState >= 2) {
        if (handoff()) { return; }
      }
      return origEmit.call(p, name, payload);
    };
  }

  // 视频条目在 load 之前就得把 <video> 换回来，否则 src 会塞进 <audio> 里
  function hookLoad() {
    if (p.__mpLoadHooked) { return; }
    p.__mpLoadHooked = 1;
    var origLoad = p.load;
    p.load = function (item, autoplay) {
      if (item && item.kind === 'video') { restoreHome(); }
      return origLoad.call(p, item, autoplay);
    };
  }

  function boot() {
    var a = app();
    if (!a) { return; }
    p = a.player();
    if (!p || !p.el) { return; }
    homeEl = p.el;
    xf = readXf();
    hookEmit();
    hookLoad();

    p.on('load', function () {
      cancelXF(true);
      if (pre) { pre = null; }
      if (aux) {
        try { aux.pause(); aux.removeAttribute('src'); aux.load(); } catch (e) {}
      }
      setTimeout(function () { preload(); }, 1200);
    });

    p.on('time', function () {
      var dur = p.duration || 0;
      var cur = (p.el && p.el.currentTime) || 0;

      // 用户拖回去了：取消正在进行的淡入，别让「下一首」还盖在上面播
      if (st.active && cur < st.from - 1.5) { cancelXF(true); return; }
      if (st.active) { return; }
      if (!pre && (!aux || aux.readyState === 0)) {
        if (dur > 0 && dur - cur < 30) { preload(); }
        return;
      }
      if (xf > 0 && dur > 0 && pre && aux && aux.readyState >= 2) {
        var remain = dur - cur;
        if (remain > 0.5 && remain <= xf) { startXF(remain); }
      }
    });


    injectSetting();
  }

  /* ── 设置项：交叉淡入秒数 ───────────────────────── */
  function injectSetting() {
    var cards = document.querySelector('#view-settings .cards');
    if (!cards || document.getElementById('card-gapless')) { return; }
    var sec = document.createElement('section');
    sec.className = 'card';
    sec.id = 'card-gapless';
    sec.innerHTML =
      '<div class="card-head"><h2>无缝播放</h2></div>' +
      '<p class="tiny">下一首会提前缓冲；设成 0 就是真无缝（首尾紧接），设成 1–12 秒则是两首叠着交接。</p>' +
      '<div class="row" style="display:flex;align-items:center;gap:12px;margin-top:10px">' +
      '<input type="range" id="xf-range" min="0" max="12" step="1" style="flex:1" aria-label="交叉淡入秒数">' +
      '<span class="tiny" id="xf-num" style="min-width:64px;text-align:right"></span>' +
      '</div>' +
      '<p class="tiny" id="xf-hint"></p>';
    cards.appendChild(sec);

    var r = sec.querySelector('#xf-range');
    var num = sec.querySelector('#xf-num');
    var hint = sec.querySelector('#xf-hint');
    r.value = String(xf);
    num.textContent = xf > 0 ? xf + ' 秒' : '关闭';
    hint.textContent = '开启 EQ / 音效时自动让路（音效链绑在播放元素上，交接会丢效果）。';

    r.addEventListener('input', function () {
      var v = clamp(parseFloat(r.value) || 0, 0, 12);
      xf = v;
      localStorage.setItem(LS_KEY, String(v));
      num.textContent = v > 0 ? v + ' 秒' : '关闭';
      if (v === 0) { cancelXF(true); }
    });
  }

  if (document.readyState === 'complete' || document.readyState === 'interactive') {
    setTimeout(boot, 1000);
  } else {
    document.addEventListener('DOMContentLoaded', function () { setTimeout(boot, 1000); });
  }
})();
