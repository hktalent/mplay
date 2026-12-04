/* mplay · 桌面歌词（v3.4.1）
 *
 * 主窗口这边的职责很简单：开一个小窗，然后把「当前在唱哪一句」推过去。
 * 走 BroadcastChannel（同源同浏览器，不需要后端），小窗关了就当没有。
 * 小窗发回来的指令（暂停 / 上一首 / 下一首 / 拖动进度）在这里落到播放器上。
 */
(function () {
  'use strict';

  var A = null, p = null, bc = null, win = null, timer = 0;
  var lastSent = 0;
  var KEY_OPEN = 'mplay.lw.open';

  function app() { return A || (A = window.MPApp); }

  function ensureBC() {
    if (bc || !window.BroadcastChannel) { return bc; }
    bc = new BroadcastChannel('mplay-lyric');
    bc.onmessage = function (ev) {
      var d = ev.data || {};
      var a = app();
      if (!a || !p) { return; }
      switch (d.cmd) {
        case 'sync':
        case 'ping':
          // 小窗刚开 / 心跳：立刻补一帧，不然它得等下一次歌词变化才亮
          push(true);
          break;
        case 'toggle': p.toggle(); break;
        case 'prev': a.next(-1, true); break;
        case 'next': a.next(1, true); break;
        case 'fwd': p.nudge(10); break;
        case 'back': p.nudge(-10); break;
        case 'seek': if (typeof d.v === 'number') { p.seekTo(d.v); push(true); } break;
      }
    };
    return bc;
  }

  function payload() {
    var a = app();
    if (!a) { return null; }
    var S = a.state() || {};
    var it = S.current || null;
    var el = p && p.el;
    return {
      type: 'state',
      title: it ? (it.title || '') : '',
      artist: it ? [it.artist, it.album].filter(Boolean).join(' · ') : '',
      line: S.nowText || '',
      trans: S.nowTrans || '',
      pos: el ? (el.currentTime || 0) : 0,
      dur: (p && p.duration) || (el && el.duration) || 0,
      playing: !!(el && !el.paused)
    };
  }

  function push(force) {
    // 不要求 win 句柄：用户也可能直接在别的标签页打开 /lyric-window.html，
    // 那边的「sync」同样要有人应答。
    if (win && win.closed) { win = null; paintBtn(); }
    var now = Date.now();
    if (!force && now - lastSent < 250) { return; }
    lastSent = now;
    var d = payload();
    if (!d) { return; }
    if (!ensureBC()) { return; }
    try { bc.postMessage(d); } catch (e) {}
  }

  function open() {
    if (win && !win.closed) { win.focus(); return win; }
    var w = Math.max(560, Math.min(960, Math.round(window.innerWidth * 0.6)));
    var h = 230;
    var left = Math.max(0, Math.round(window.screenX + (window.outerWidth - w) / 2));
    var top = Math.max(0, Math.round(window.screenY + 80));
    win = window.open('/lyric-window.html?v=20261204b', 'mplay-lyrics',
      'width=' + w + ',height=' + h + ',left=' + left + ',top=' + top +
      ',menubar=no,toolbar=no,location=no,status=no,resizable=yes,scrollbars=no');
    if (!win) {
      var a = app();
      if (a) { a.toast('浏览器拦了新窗口，请允许 mplay 弹窗后再点', true); }
      return null;
    }
    localStorage.setItem(KEY_OPEN, '1');
    ensureBC();
    setTimeout(function () { push(true); }, 400);
    return win;
  }

  function close() {
    if (win && !win.closed) { try { win.close(); } catch (e) {} }
    win = null;
    localStorage.setItem(KEY_OPEN, '0');
  }

  function toggle() {
    if (win && !win.closed) { close(); }
    else { open(); }
    paintBtn();
  }

  function paintBtn() {
    var b = document.getElementById('btn-desklyric');
    if (!b) { return; }
    var on = !!(win && !win.closed);
    b.classList.toggle('on', on);
    b.setAttribute('aria-pressed', on ? 'true' : 'false');
    b.textContent = on ? '桌面歌词 ●' : '桌面歌词';
  }

  function boot() {
    var a = app();
    if (!a) { return; }
    p = a.player();
    if (!p) { return; }
    ensureBC();

    var foot = document.querySelector('.lyric-foot');
    if (foot && !document.getElementById('btn-desklyric')) {
      var btn = document.createElement('button');
      btn.className = 'mini-btn';
      btn.id = 'btn-desklyric';
      btn.type = 'button';
      btn.title = '把歌词放到一个独立小窗，方便一边干活一边看';
      btn.textContent = '桌面歌词';
      btn.addEventListener('click', toggle);
      // 放在「大字模式」后面，和歌词相关的按钮挤在一起
      var anchor = document.getElementById('btn-lyric-mode');
      if (anchor && anchor.nextSibling) { foot.insertBefore(btn, anchor.nextSibling); }
      else { foot.appendChild(btn); }
    }

    p.on('time', function () { push(false); });
    p.on('playstate', function () { push(true); });
    p.on('load', function () { push(true); });

    // 小窗被用户手动关掉时，把按钮状态同步回来
    timer = setInterval(function () {
      if (win && win.closed) { win = null; localStorage.setItem(KEY_OPEN, '0'); paintBtn(); }
    }, 2000);

    window.addEventListener('beforeunload', function () {
      if (timer) { clearInterval(timer); }
      if (bc) { try { bc.close(); } catch (e) {} }
    });

    paintBtn();
  }

  if (document.readyState === 'complete' || document.readyState === 'interactive') {
    setTimeout(boot, 1100);
  } else {
    document.addEventListener('DOMContentLoaded', function () { setTimeout(boot, 1100); });
  }
})();
