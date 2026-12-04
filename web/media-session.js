/* mplay · 锁屏 / 媒体键（v3.4.1）
 *
 * 浏览器和 WebView 都认 navigator.mediaSession：接上以后
 *   - Android / 鸿蒙：锁屏卡片有封面、标题、进度条，通知栏能上一首/暂停/下一首，
 *     蓝牙耳机、车机的实体键也会走这里；
 *   - macOS / Windows 桌面壳：键盘的 ⏯ ⏭ ⏮ 键、系统「正在播放」面板同样生效。
 *
 * 以前没有这段，所以「手机上锁屏就断了」「媒体键没反应」——不是播放器的问题，
 * 是没告诉系统「我在播什么」。
 */
(function () {
  'use strict';

  var ms = navigator.mediaSession;
  if (!ms) { return; }

  var A = null;
  var lastPosPush = 0;

  function app() { return A || (A = window.MPApp); }
  function player() {
    var a = app();
    return a ? a.player() : null;
  }

  function absURL(u) {
    if (!u) { return ''; }
    try { return new URL(u, location.href).href; } catch (e) { return u; }
  }

  function setMeta(item) {
    if (!ms.metadata || !window.MediaMetadata) { return; }
    if (!item) {
      try { ms.metadata = null; } catch (e) {}
      return;
    }
    var art = [];
    var cover = absURL(item.cover);
    if (cover) {
      // 只给一个尺寸：浏览器会自己缩放；给太多反而让某些车机挑错。
      art = [{ src: cover, sizes: '512x512', type: 'image/jpeg' }];
    }
    try {
      ms.metadata = new MediaMetadata({
        title: item.title || item.name || 'mplay',
        artist: item.artist || '',
        album: item.album || '',
        artwork: art
      });
    } catch (e) {}
  }

  function pushPosition(force) {
    if (!ms.setPositionState) { return; }
    var p = player();
    if (!p || !p.el) { return; }
    var dur = p.duration || p.el.duration || 0;
    var pos = p.el.currentTime || 0;
    // 位置状态别推太勤：每 5 秒一次足够，锁屏进度条本来就是秒级的。
    var now = Date.now();
    if (!force && now - lastPosPush < 5000) { return; }
    lastPosPush = now;
    if (!isFinite(dur) || dur <= 0) { return; }
    try {
      ms.setPositionState({
        duration: dur,
        playbackRate: p.el.playbackRate || 1,
        position: Math.max(0, Math.min(dur, pos))
      });
    } catch (e) {}
  }

  function setState(playing) {
    try { ms.playbackState = playing ? 'playing' : 'paused'; } catch (e) {}
  }

  function boot() {
    var a = app();
    if (!a) { return; }
    var p = a.player();
    if (!p) { return; }

    p.on('load', function (item) {
      setMeta(item);
      pushPosition(true);
    });
    p.on('playstate', function (playing) {
      setState(playing);
      var s = a.state();
      if (s && s.current) { setMeta(s.current); }
      pushPosition(true);
    });
    p.on('time', function () { pushPosition(false); });
    p.on('duration', function () { pushPosition(true); });

    function act(name, fn) {
      try { ms.setActionHandler(name, fn); } catch (e) { /* 不支持的浏览器会抛，忽略 */ }
    }

    act('play', function () { p.play(); });
    act('pause', function () { p.pause(); });
    act('stop', function () { p.pause(); p.seekTo(0); });
    act('previoustrack', function () { a.next(-1, true); });
    act('nexttrack', function () { a.next(1, true); });
    act('seekbackward', function (d) { p.nudge(-((d && d.seekOffset) || 10)); pushPosition(true); });
    act('seekforward', function (d) { p.nudge((d && d.seekOffset) || 10); pushPosition(true); });
    act('seekto', function (d) {
      if (!d || typeof d.seekTime !== 'number') { return; }
      p.seekTo(d.seekTime);
      pushPosition(true);
    });

    var s = a.state();
    if (s && s.current) {
      setMeta(s.current);
      setState(!p.el.paused);
    }
  }

  // app.js 在 DOMContentLoaded 后才建好 window.MPApp，这里等一拍再挂。
  if (document.readyState === 'complete' || document.readyState === 'interactive') {
    setTimeout(boot, 900);
  } else {
    document.addEventListener('DOMContentLoaded', function () { setTimeout(boot, 900); });
  }
})();
