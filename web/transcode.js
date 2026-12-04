/* mplay · 服务端转码（v3.4.1）
 *
 * 浏览器解不了的（.ape / .wma / .dsd / 某些 .m4a、某些 FLAC 变体），
 * 以前只能「用系统播放器打开」。现在服务端有 ffmpeg，可以让它现转成
 * mp3/aac/opus 再推过来，页面里照常播、照常拖进度。
 *
 * 两个入口：
 *   1) 播放失败时，错误提示旁边多一个「转码播放」——
 *      这条路不需要用户懂格式，点了能响就行；
 *   2) 设置里可以选默认转码的目标格式与码率。
 */
(function () {
  'use strict';

  var A = null, p = null;
  var st = { ready: false, ok: false, formats: ['mp3'], path: '' };
  var K_FORMAT = 'mplay.tc.format';
  var K_BR = 'mplay.tc.br';

  function app() { return A || (A = window.MPApp); }

  function fmt() { return localStorage.getItem(K_FORMAT) || 'mp3'; }
  function br() { return parseInt(localStorage.getItem(K_BR) || '192', 10) || 192; }

  function probe() {
    return fetch('/api/transcode/status', { credentials: 'same-origin' })
      .then(function (r) { return r.json(); })
      .then(function (d) {
        st.ready = true;
        st.ok = !!(d && d.available);
        st.formats = (d && d.formats) || ['mp3'];
        st.path = (d && d.path) || '';
        window.MPTranscode = st;
        return st;
      })
      .catch(function () { st.ready = true; st.ok = false; return st; });
  }

  function transcodeURL(item) {
    var id = item.mediaId || item.id;
    if (!id) { return ''; }
    var out = '/api/transcode/' + encodeURIComponent(id) + '?format=' + encodeURIComponent(fmt()) +
      '&br=' + br();
    var el = p && p.el;
    var at = el ? el.currentTime || 0 : 0;
    if (at > 2) { out += '&ss=' + Math.floor(at); }
    return out;
  }

  function playTranscoded(item) {
    var a = app();
    if (!a) { return; }
    var url = transcodeURL(item);
    if (!url) { return; }
    var next = Object.assign({}, item, {
      url: url,
      transcoded: true,
      // 转码流不是原始文件，缩略封面/歌词仍按原条目取，所以别动 mediaId
    });
    var S = a.state();
    if (S.queue && S.queue[S.qi] && S.queue[S.qi].mediaId === next.mediaId) {
      S.queue[S.qi] = next;
    }
    S.current = next;
    p.load(next, true);
    var at = (p.el && p.el.currentTime) || 0;
    if (at > 2) { setTimeout(function () { p.seekTo(at); }, 300); }
  }

  // 错误提示里补一个按钮：只在「服务端能转」且这不是转码流本身时出现
  function offerButton() {
    var a = app();
    if (!a) { return; }
    var S = a.state();
    var cur = S && S.current;
    var box = document.getElementById('stage-msg');
    if (!box || box.hidden || !cur || !cur.mediaId) { return; }
    if (cur.transcoded || !st.ok) { return; }
    if (box.querySelector('#tc-btn')) { return; }
    var b = document.createElement('button');
    b.className = 'mini-btn';
    b.id = 'tc-btn';
    b.type = 'button';
    b.textContent = '转码播放（' + fmt().toUpperCase() + ' ' + br() + 'k）';
    b.title = '让服务端用 ffmpeg 现转一份浏览器能放的';
    b.onclick = function () {
      b.disabled = true;
      b.textContent = '转码中…';
      cur.transcodeTried = true;
      playTranscoded(cur);
    };
    box.appendChild(b);
  }

  /* ── 设置卡片 ───────────────────────────────────── */
  function injectSetting() {
    var cards = document.querySelector('#view-settings .cards');
    if (!cards || document.getElementById('card-transcode')) { return; }
    var sec = document.createElement('section');
    sec.className = 'card';
    sec.id = 'card-transcode';
    sec.innerHTML =
      '<div class="card-head"><h2>服务端转码</h2></div>' +
      '<p class="tiny" id="tc-state">检测中…</p>' +
      '<div class="mp-row" style="display:flex;gap:10px;flex-wrap:wrap;align-items:center;margin-top:8px">' +
      '<label class="tiny">格式 <select id="tc-format" class="select tiny">' +
      '<option value="mp3">MP3</option><option value="aac">AAC</option><option value="opus">Opus</option></select></label>' +
      '<label class="tiny">码率 <select id="tc-br" class="select tiny">' +
      '<option value="96">96k</option><option value="128">128k</option><option value="192">192k</option>' +
      '<option value="256">256k</option><option value="320">320k</option></select></label>' +
      '<span class="tiny">播放失败时会多出「转码播放」按钮；.ape/.wma/.dsd 这类容器就靠它。</span>' +
      '</div>';
    cards.appendChild(sec);

    var selF = sec.querySelector('#tc-format');
    var selB = sec.querySelector('#tc-br');
    selF.value = fmt();
    selB.value = String(br());
    selF.onchange = function () { localStorage.setItem(K_FORMAT, selF.value); };
    selB.onchange = function () { localStorage.setItem(K_BR, selB.value); };

    probe().then(function (s) {
      var el = sec.querySelector('#tc-state');
      if (!s.ok) { el.textContent = '服务端没有可用的 ffmpeg —— 装上后重启 mplay 就会自动识别。'; return; }
      el.textContent = '可用：' + s.path + ' · 支持 ' + s.formats.join(' / ');
    });
  }

  function boot() {
    var a = app();
    if (!a) { return; }
    p = a.player();
    if (!p) { return; }
    probe();
    injectSetting();
    // app.js 的错误处理会先渲染提示框，这里等它画完再补按钮
    p.on('error', function () { setTimeout(offerButton, 900); });
  }

  if (document.readyState === 'complete' || document.readyState === 'interactive') {
    setTimeout(boot, 1200);
  } else {
    document.addEventListener('DOMContentLoaded', function () { setTimeout(boot, 1200); });
  }
})();
