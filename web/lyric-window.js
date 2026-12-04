/* mplay · 桌面歌词小窗（v3.4.1）
 * 页面在 lyric-window.html；因为 CSP 是 script-src 'self'，脚本必须独立成文件。
 */
(function () {
  'use strict';
  var bc = null;
  try { bc = new BroadcastChannel('mplay-lyric'); } catch (e) {}
  var $ = function (id) { return document.getElementById(id); };
  var cur = $('cur'), tr = $('tr'), next = $('next');
  var tCur = $('t-cur'), tDur = $('t-dur'), progI = $('prog-i'), prog = $('prog');
  var playing = false, dur = 0;

  function fmt(s) {
    s = Math.max(0, Math.floor(s || 0));
    var m = Math.floor(s / 60), r = s % 60;
    return m + ':' + (r < 10 ? '0' : '') + r;
  }

  function render(d) {
    if (!d) { return; }
    if (d.title) { $('title').textContent = d.title; }
    if (typeof d.artist === 'string') { $('artist').textContent = d.artist || ''; }
    if (typeof d.line === 'string') {
      cur.textContent = d.line || (playing ? '…' : '已暂停');
      cur.classList.toggle('empty', !d.line);
    }
    if (typeof d.trans === 'string') { tr.textContent = d.trans || ''; }
    if (typeof d.next === 'string') { next.textContent = d.next ? '下一句：' + d.next : ''; }
    if (typeof d.dur === 'number') { dur = d.dur; tDur.textContent = fmt(dur); }
    if (typeof d.pos === 'number') {
      tCur.textContent = fmt(d.pos);
      progI.style.width = dur > 0 ? Math.min(100, d.pos / dur * 100) + '%' : '0';
    }
    if (typeof d.playing === 'boolean') {
      playing = d.playing;
      document.body.style.opacity = '1';
      $('b-play').textContent = playing ? '⏸' : '▶';
      $('b-play').title = playing ? '暂停' : '播放';
    }
    document.title = (d.title ? d.title + ' · ' : '') + 'mplay 歌词';
  }

  function send(cmd, v) {
    if (!bc) { return; }
    bc.postMessage({ cmd: cmd, v: v });
  }

  if (bc) {
    bc.onmessage = function (ev) {
      var d = ev.data || {};
      if (d.type === 'state') { render(d); }
    };
    // 窗口可能是后开的：先要一份当前状态
    bc.postMessage({ cmd: 'sync' });
  } else {
    cur.textContent = '这个浏览器不支持 BroadcastChannel，换 Chrome / Edge / Safari 16+ 再试';
  }

  $('b-play').onclick = function () { send('toggle'); };
  $('b-prev').onclick = function () { send('prev'); };
  $('b-next').onclick = function () { send('next'); };
  $('b-mini').onclick = function () { scale(-2); };
  $('b-plus').onclick = function () { scale(2); };
  $('b-clear').onclick = function () { document.body.classList.toggle('clear'); };

  var fs = parseInt(localStorage.getItem('mplay.lw.fs') || '34', 10) || 34;
  function scale(d) {
    fs = Math.max(18, Math.min(64, fs + d));
    document.documentElement.style.setProperty('--fs', fs + 'px');
    localStorage.setItem('mplay.lw.fs', String(fs));
  }
  document.documentElement.style.setProperty('--fs', fs + 'px');

  prog.addEventListener('click', function (e) {
    if (!dur) { return; }
    var r = prog.getBoundingClientRect();
    send('seek', Math.max(0, Math.min(1, (e.clientX - r.left) / r.width)) * dur);
  });

  document.addEventListener('keydown', function (e) {
    if (e.code === 'Space') { e.preventDefault(); send('toggle'); }
    else if (e.code === 'ArrowRight') { send('fwd'); }
    else if (e.code === 'ArrowLeft') { send('back'); }
  });

  // 主窗口关了，这里也别留个僵尸窗
  if (bc) {
    setInterval(function () {
      bc.postMessage({ cmd: 'ping' });
    }, 4000);
  }
})();
