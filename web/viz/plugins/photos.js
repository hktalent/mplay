/* 照片幻灯 · 本地相册
 *
 * 服务端（internal/server/photos.go）按用户配置的目录列图片，这里做播放：
 *   - 每张停 8 秒，Ken Burns 慢推 + 随机转场（淡入 / 推移 / 缩放 / 百叶窗 / 圆形 / 故障位移）
 *   - 底部 48 段频谱随音乐律动，边缘冷光按底鼓呼吸
 *   - 没配目录时给一张「选目录」卡片；桌面版直接弹系统对话框（/api/pick/folder）
 *   - 暂停时停 rAF，改用低频定时器继续翻页，当相框挂着也不停
 */
(function () {
  if (!window.MPViz || !window.MPViz.register) return;

  var HOLD_MS = 8000;       // 每张停留
  var FADE_MS = 1300;       // 转场时长
  var MAX_ITEMS = 1500;

  var TRANSITIONS = ['fade', 'push', 'zoom', 'blinds', 'circle', 'glitch'];

  var CSS_ID = 'mpviz-photos-css';
  var CSS_TEXT = [
    '.viz-photos-on #photos-ui{position:absolute;top:0;left:0;right:0;bottom:0;display:flex;align-items:center;justify-content:center;z-index:5;pointer-events:none;}',
    '.viz-photos-on #photos-ui[hidden]{display:none;}',
    '.pv-card{pointer-events:auto;width:min(560px,86%);padding:22px 24px;border-radius:16px;background:rgba(8,12,20,.74);border:1px solid rgba(255,255,255,.12);box-shadow:0 18px 48px rgba(0,0,0,.5);color:#e9eefc;font:15px/1.55 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC",sans-serif;backdrop-filter:blur(10px);-webkit-backdrop-filter:blur(10px);text-align:left;}',
    '.pv-card h3{margin:0 0 10px;font-size:18px;font-weight:600;letter-spacing:.02em;}',
    '.pv-card p{margin:0 0 14px;color:#a9b4cc;font-size:13.5px;}',
    '.pv-path{display:flex;gap:8px;margin:0 0 12px;}',
    '.pv-path input{flex:1;min-width:0;padding:9px 11px;border-radius:9px;border:1px solid rgba(255,255,255,.16);background:rgba(0,0,0,.36);color:#e9eefc;font:13px/1.3 ui-monospace,SFMono-Regular,Menlo,monospace;}',
    '.pv-row{display:flex;flex-wrap:wrap;gap:8px;align-items:center;}',
    '.pv-btn{appearance:none;padding:9px 14px;border-radius:9px;border:1px solid rgba(255,255,255,.18);background:rgba(255,255,255,.08);color:#eef3ff;font:13px/1 inherit;cursor:pointer;}',
    '.pv-btn:hover{background:rgba(255,255,255,.16);}',
    '.pv-btn.primary{background:#e8b45a;border-color:#e8b45a;color:#1a1206;font-weight:600;}',
    '.pv-msg{margin-top:10px;font-size:12.5px;color:#8f9bb3;min-height:16px;}',
    '.pv-msg.err{color:#ff9a8b;}',
    '.pv-foot{position:absolute;right:16px;bottom:14px;z-index:4;font:12px/1.4 -apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC",sans-serif;color:rgba(255,255,255,.5);text-shadow:0 1px 6px rgba(0,0,0,.7);pointer-events:none;max-width:52%;text-align:right;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;}'
  ].join('\n');

  function injectCSS() {
    if (document.getElementById(CSS_ID)) return;
    var st = document.createElement('style');
    st.id = CSS_ID;
    st.textContent = CSS_TEXT;
    document.head.appendChild(st);
  }

  function removeCSS() {
    var st = document.getElementById(CSS_ID);
    if (st && st.parentNode) st.parentNode.removeChild(st);
  }

  function clamp(v, a, b) { return v < a ? a : (v > b ? b : v); }
  function easeOut(t) { return 1 - Math.pow(1 - t, 3); }
  function easeInOut(t) { return t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2; }

  window.MPViz.register({
    id: 'photos',
    label: '照片幻灯 · 本地相册',
    labelEn: 'Photo Slideshow · Local Album',
    group: '相册',
    groupEn: 'Album',
    groupOrder: 6,
    order: 10,
    stageClass: 'viz-photos-on',
    description: '读取本机照片目录，全屏幻灯片：Ken Burns 慢推 + 六种随机转场，底部频谱随歌律动',

    create: function (el, n, ctx) {
      injectCSS();
      el.innerHTML = '';
      el.style.overflow = 'hidden';
      el.hidden = false;   // 播放器可能先把它藏起来，插件接管后自己负责显隐

      var self = this;
      var cvs = document.createElement('canvas');
      cvs.style.cssText = 'position:absolute;top:0;left:0;width:100%;height:100%;display:block;';
      el.appendChild(cvs);
      var g = cvs.getContext('2d');

      var ui = document.createElement('div');
      ui.id = 'photos-ui';
      ui.hidden = true;
      el.appendChild(ui);

      var foot = document.createElement('div');
      foot.className = 'pv-foot';
      foot.hidden = true;
      el.appendChild(foot);

      var W = 0, H = 0, dpr = 1;
      var dir = '';
      var items = [];
      var idx = 0;
      var layers = [];        // [{img, mtime, bornAt, kb:{s0,s1,dx0,dy0,dx1,dy1}, ok}]
      var cur = null, nxt = null;
      var trans = null;       // {type, t0, dirX, dirY}
      var lastLevels = null;
      var levelsSmooth = new Array(48).fill(0);
      var playing = false;
      var visible = true;
      var fake = false;
      var destroyed = false;
      var lastBeat = 0, glow = 0;
      var color = 'amber';
      var rafId = 0, tickTimer = 0;
      var loadToken = 0;
      var switching = false;
      var lastSwitchAt = 0;

      var COLORS = {
        amber: [232, 180, 90],
        green: [112, 224, 168],
        blue: [120, 176, 255],
        white: [236, 240, 250]
      };
      function tint(a) {
        var c = COLORS[color] || COLORS.amber;
        return 'rgba(' + c[0] + ',' + c[1] + ',' + c[2] + ',' + a + ')';
      }

      /* ── 尺寸 ───────────────────────────────────────────── */
      function resize() {
        dpr = Math.min(2, window.devicePixelRatio || 1);
        var w = el.clientWidth || 640;
        var h = el.clientHeight || 360;
        if (!w || !h) return;
        W = w; H = h;
        cvs.width = Math.round(w * dpr);
        cvs.height = Math.round(h * dpr);
        g.setTransform(dpr, 0, 0, dpr, 0, 0);
        lastLevels = lastLevels || new Array(n).fill(0);
        drawFrame(now());
      }

      function now() { return (window.performance && performance.now) ? performance.now() : Date.now(); }

      /* ── 数据 ───────────────────────────────────────────── */
      function fetchJSON(url, opt) {
        return fetch(url, opt).then(function (r) {
          if (!r.ok) {
            var e = new Error('HTTP ' + r.status);
            e.status = r.status;
            throw e;
          }
          return r.json();
        });
      }

      // 公网域名（m.51pwn.com 这类反代）访问时，服务端会拒绝本地相册；
      // 这里给一句人话，而不是 "HTTP 403"。
      var MSG_LAN = '本地相册只在本机或同一局域网里可见。通过公网域名（如 m.51pwn.com）打开时，照片不会显示，也不会外发。';
      function errText(e) {
        if (e && e.status === 403) return MSG_LAN;
        return (e && e.message) || '读取失败';
      }

      function showUI(html, bind) {
        ui.innerHTML = html;
        ui.hidden = false;
        if (bind) bind(ui);
      }

      function hideUI() { ui.hidden = true; ui.innerHTML = ''; }

      function uiNoDir(reason) {
        showUI(
          '<div class="pv-card" data-vf-ui="1">' +
          '<h3>照片幻灯：先选一个照片目录</h3>' +
          '<p>' + (reason || '服务端会读取这个目录里的 jpg / png / webp / gif / heic（最多 3 层，1500 张），只在本机回读，不上传。') + '</p>' +
          '<div class="pv-row"><button class="pv-btn primary" data-act="pick">选择文件夹…</button></div>' +
          '<div class="pv-path" style="margin-top:12px"><input data-act="path" placeholder="也可以直接粘贴绝对路径，例如 /Users/me/Pictures/2026"></div>' +
          '<div class="pv-row"><button class="pv-btn" data-act="save">用这个路径</button><button class="pv-btn" data-act="reload">重新读取</button></div>' +
          '<div class="pv-msg" data-act="msg"></div>' +
          '</div>',
          function (root) {
            var msg = root.querySelector('[data-act="msg"]');
            root.querySelector('[data-act="pick"]').addEventListener('click', function () {
              msg.className = 'pv-msg';
              msg.textContent = '正在打开系统选择框…';
              fetchJSON('/api/pick/folder', { method: 'POST' }).then(function (r) {
                if (r && r.ok && r.path) { return saveDir(r.path); }
                if (r && r.cancelled) { msg.textContent = '已取消'; return; }
                msg.className = 'pv-msg err';
                msg.textContent = (r && r.error) || '这台机器打不开选择框，请粘贴路径';
              }).catch(function (e) {
                msg.className = 'pv-msg err';
                msg.textContent = '打不开选择框：' + errText(e);
              });
            });
            root.querySelector('[data-act="save"]').addEventListener('click', function () {
              var v = (root.querySelector('[data-act="path"]').value || '').trim();
              if (!v) { msg.className = 'pv-msg err'; msg.textContent = '先填一个路径'; return; }
              saveDir(v);
            });
            root.querySelector('[data-act="reload"]').addEventListener('click', function () { boot(); });
          }
        );
      }

      function saveDir(p) {
        return fetchJSON('/api/photos/config', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ dir: p })
        }).then(function (r) {
          if (r && r.ok) { hideUI(); dir = r.dir; return reload(); }
          throw new Error((r && r.error) || '设置失败');
        }).catch(function (e) {
          var msg = ui.querySelector('[data-act="msg"]');
          if (msg) { msg.className = 'pv-msg err'; msg.textContent = errText(e); }
        });
      }

      function boot() {
        var token = ++loadToken;
        fetchJSON('/api/photos/config').then(function (c) {
          if (token !== loadToken || destroyed) return;
          dir = (c && c.dir) || '';
          if (!dir) { uiNoDir(); return; }
          reload();
        }).catch(function (e) {
          if (token !== loadToken) return;
          uiNoDir('读取配置失败：' + errText(e));
        });
      }

      function reload() {
        var token = ++loadToken;
        fetchJSON('/api/photos/list').then(function (r) {
          if (token !== loadToken || destroyed) return;
          items = (r && r.items) || [];
          if (!items.length) {
            uiNoDir('这个目录里没找到图片（目录：' + (r && r.dir || dir) + '）。换个目录试试。');
            return;
          }
          if (items.length > MAX_ITEMS) items = items.slice(0, MAX_ITEMS);
          hideUI();
          idx = 0;
          cur = null; nxt = null; trans = null;
          layers = [];
          lastSwitchAt = now();
          loadCurrent(true);
        }).catch(function (e) {
          if (token !== loadToken) return;
          uiNoDir('列目录失败：' + errText(e));
        });
      }

      /* ── 图片加载 ───────────────────────────────────────── */
      function loadImage(item) {
        return new Promise(function (resolve, reject) {
          var img = new Image();
          img.decoding = 'async';
          img.onload = function () { resolve(img); };
          img.onerror = function () { reject(new Error('load fail')); };
          img.src = item.url;
        });
      }

      function kbFor() {
        // 随机方向与幅度：4%–9% 的放大，位移不超过 3%
        var dirs = [[-1, -1], [1, -1], [-1, 1], [1, 1], [0, -1], [0, 1], [-1, 0], [1, 0]];
        var d = dirs[(Math.random() * dirs.length) | 0];
        var z = 1.04 + Math.random() * 0.05;
        var p = 0.008 + Math.random() * 0.022;
        return { s0: 1, s1: z, dx0: -d[0] * p, dy0: -d[1] * p, dx1: d[0] * p, dy1: d[1] * p };
      }

      function makeLayer(item, img) {
        return { img: img, item: item, bornAt: now(), kb: kbFor() };
      }

      function loadCurrent(fresh) {
        if (!items.length) return;
        var item = items[idx % items.length];
        loadImage(item).then(function (img) {
          if (destroyed) return;
          var layer = makeLayer(item, img);
          if (fresh) { cur = layer; drawFrame(now()); }
          else { nxt = layer; startTransition(); }
          preload(idx + 1);
        }).catch(function () {
          // 这张读不出来就跳下一张，别卡住幻灯
          if (items.length > 1) { idx = (idx + 1) % items.length; loadCurrent(fresh); }
        });
      }

      function preload(i) {
        var it = items[i % items.length];
        if (!it) return;
        var im = new Image();
        im.decoding = 'async';
        im.src = it.url;
      }

      function finishTransition() {
        cur = nxt; nxt = null; trans = null;
        lastSwitchAt = now();
      }

      function advance() {
        if (!items.length || switching) return;
        switching = true;
        var nextIdx = (idx + 1) % items.length;
        var item = items[nextIdx];
        // 同一张重复时（只有一张）直接保持
        if (items.length === 1) { switching = false; return; }
        loadImage(item).then(function (img) {
          switching = false;
          idx = nextIdx;
          nxt = makeLayer(item, img);
          var t = TRANSITIONS[(Math.random() * TRANSITIONS.length) | 0];
          trans = { type: t, t0: now(), dirX: Math.random() < 0.5 ? 1 : -1, dirY: Math.random() < 0.5 ? 1 : -1 };
          preload(idx + 1);
        }).catch(function () {
          switching = false;
          idx = nextIdx;      // 坏图跳过
          advance();
        });
      }

      /* ── 绘制 ───────────────────────────────────────────── */
      function coverRect(img) {
        var iw = img.naturalWidth || img.width || 16;
        var ih = img.naturalHeight || img.height || 9;
        var s = Math.max(W / iw, H / ih);
        var w = iw * s, h = ih * s;
        return { x: (W - w) / 2, y: (H - h) / 2, w: w, h: h };
      }

      function drawLayer(layer, alpha, kbT, extra) {
        if (!layer || alpha <= 0) return;
        var r = coverRect(layer.img);
        var s = layer.kb.s0 + (layer.kb.s1 - layer.kb.s0) * kbT;
        var dx = (layer.kb.dx0 + (layer.kb.dx1 - layer.kb.dx0) * kbT) * W;
        var dy = (layer.kb.dy0 + (layer.kb.dy1 - layer.kb.dy0) * kbT) * H;
        var w = r.w * s, h = r.h * s;
        var x = (W - w) / 2 + dx, y = (H - h) / 2 + dy;
        g.globalAlpha = alpha;
        if (extra && extra.ctx) extra.ctx();
        g.drawImage(layer.img, x, y, w, h);
        if (extra && extra.after) extra.after();
        if (extra && extra.restore) extra.restore();
        g.globalAlpha = 1;
      }

      function kbT(layer, t) {
        if (!layer) return 0;
        var d = (t - layer.bornAt) / (HOLD_MS + FADE_MS);
        return clamp(d, 0, 1);
      }

      function drawTransition(t) {
        var p = clamp((t - trans.t0) / FADE_MS, 0, 1);
        var e = easeInOut(p);
        var type = trans.type;
        var cT = kbT(cur, t), nT = kbT(nxt, t);

        if (type === 'fade') {
          drawLayer(cur, 1, cT);
          drawLayer(nxt, e, nT);
        } else if (type === 'push') {
          var dx = -trans.dirX * W * e, dx2 = trans.dirX * W * (1 - e);
          g.save(); g.translate(dx, 0); drawLayer(cur, 1, cT); g.restore();
          g.save(); g.translate(dx2, 0); drawLayer(nxt, 1, nT); g.restore();
        } else if (type === 'zoom') {
          g.save();
          g.globalAlpha = 1 - e;
          drawLayer(cur, 1, cT);
          g.restore();
          g.save();
          var s = 1.18 - 0.18 * easeOut(p);
          g.translate(W / 2, H / 2); g.scale(s, s); g.translate(-W / 2, -H / 2);
          drawLayer(nxt, e, nT);
          g.restore();
        } else if (type === 'blinds') {
          drawLayer(cur, 1, cT);
          var bands = 14;
          var bh = H / bands;
          for (var i = 0; i < bands; i++) {
            var bp = clamp((p - i * 0.035) / 0.5, 0, 1);
            if (bp <= 0) continue;
            var by = i * bh;
            g.save();
            g.beginPath(); g.rect(0, by, W, bh * bp + 1); g.clip();
            drawLayer(nxt, 1, nT);
            g.restore();
          }
        } else if (type === 'circle') {
          drawLayer(cur, 1, cT);
          var rad = Math.sqrt(W * W + H * H) * easeOut(p) * 0.62;
          g.save();
          g.beginPath(); g.arc(W / 2, H / 2, rad, 0, Math.PI * 2); g.clip();
          drawLayer(nxt, 1, nT);
          g.restore();
        } else { // glitch
          drawLayer(cur, 1, cT);
          var rows = 22;
          var rh = H / rows;
          for (var j = 0; j < rows; j++) {
            if (Math.random() > p * 1.8) continue;
            var off = (Math.random() - 0.5) * W * 0.6 * (1 - p);
            g.save();
            g.beginPath(); g.rect(0, j * rh, W, rh); g.clip();
            g.translate(off, 0);
            drawLayer(nxt, clamp(p * 1.4, 0, 1), nT);
            g.restore();
          }
          // 色彩分离的残影
          g.save();
          g.globalCompositeOperation = 'screen';
          g.globalAlpha = (1 - p) * 0.35;
          g.fillStyle = tint(0.5);
          g.fillRect(0, (Math.random() * H) | 0, W, 2 + Math.random() * 10);
          g.restore();
        }
      }

      function drawOverlay(t) {
        // 暗角 + 底部渐变，保证文字与频谱都读得清
        var vg = g.createRadialGradient(W / 2, H / 2, Math.min(W, H) * 0.25, W / 2, H / 2, Math.max(W, H) * 0.72);
        vg.addColorStop(0, 'rgba(0,0,0,0)');
        vg.addColorStop(1, 'rgba(0,0,0,.42)');
        g.fillStyle = vg;
        g.fillRect(0, 0, W, H);

        var bg = g.createLinearGradient(0, H * 0.62, 0, H);
        bg.addColorStop(0, 'rgba(3,6,12,0)');
        bg.addColorStop(1, 'rgba(3,6,12,.72)');
        g.fillStyle = bg;
        g.fillRect(0, H * 0.62, W, H * 0.38);

        // 边缘冷光：跟底鼓呼吸
        if (glow > 0.01) {
          var gw = Math.min(W, H) * 0.06;
          var lg = g.createLinearGradient(0, 0, 0, gw * 3);
          lg.addColorStop(0, tint(0.22 * glow));
          lg.addColorStop(1, 'rgba(0,0,0,0)');
          g.fillStyle = lg;
          g.fillRect(0, 0, W, gw * 3);
        }

        // 底部频谱
        var levels = lastLevels;
        if ((!levels || !levels.length) && fake) {
          // 取不到真实频谱时给一层缓慢起伏的装饰波，别让底部空着
          levels = levelsSmooth;
          for (var k = 0; k < 48; k++) {
            levelsSmooth[k] = 0.06 + 0.05 * (1 + Math.sin(t / 900 + k * 0.4));
          }
        }
        levels = levels || [];
        var bars = Math.min(48, levels.length || 0);
        if (bars) {
          var bandW = W / bars;
          var maxH = H * 0.115;
          for (var i = 0; i < bars; i++) {
            var v = levelsSmooth[i] || 0;
            var h = Math.max(1, v * maxH);
            g.fillStyle = tint(0.1 + v * 0.6);
            g.fillRect(i * bandW + bandW * 0.28, H - h, bandW * 0.44, h);
          }
        }
      }

      function drawFrame(t) {
        // 播放器切插件时可能没给我们 setVisible(true)，这里自愈：
        // [hidden] 带 !important，属性在就整块不渲染。
        if (visible && el.hidden) el.hidden = false;
        if (!W || !H) { resize(); if (!W || !H) return; }
        g.clearRect(0, 0, W, H);
        g.fillStyle = '#05070c';
        g.fillRect(0, 0, W, H);

        // 平滑频谱 + 光晕
        if (lastLevels) {
          for (var i = 0; i < lastLevels.length && i < 48; i++) {
            levelsSmooth[i] += (lastLevels[i] - levelsSmooth[i]) * 0.22;
          }
        }
        var dt = t - lastBeat;
        glow *= Math.pow(0.94, Math.max(1, dt / 16));
        lastBeat = t;

        if (trans && nxt) {
          drawTransition(t);
          if (t - trans.t0 >= FADE_MS) finishTransition();
        } else if (cur) {
          drawLayer(cur, 1, kbT(cur, t));
        }

        drawOverlay(t);

        // 到点换片（暂停时也在走，当相框用）
        if (!trans && cur && t - lastSwitchAt >= HOLD_MS) advance();

        if (cur) {
          var it = cur.item;
          var txt = it.name || '';
          if (foot.textContent !== txt) foot.textContent = txt;
          foot.hidden = false;
        }
      }

      /* ── 循环 ───────────────────────────────────────────── */
      function loop() {
        rafId = 0;
        if (destroyed || !playing || !visible) return;
        drawFrame(now());
        rafId = requestAnimationFrame(loop);
      }

      function startLoop() {
        if (rafId || destroyed || !visible) return;
        rafId = requestAnimationFrame(loop);
      }

      function stopLoop() {
        if (rafId) cancelAnimationFrame(rafId);
        rafId = 0;
      }

      function startTick() {
        if (tickTimer || destroyed) return;
        tickTimer = setInterval(function () {
          if (destroyed || !visible) return;
          if (!playing) drawFrame(now());   // 暂停时低频推进幻灯
        }, 180);
      }

      function stopTick() {
        if (tickTimer) clearInterval(tickTimer);
        tickTimer = 0;
      }

      /* ── 对外接口 ───────────────────────────────────────── */
      boot();
      resize();
      window.addEventListener('resize', resize);
      startTick();

      return {
        draw: function (levels, timeData, beat, features) {
          lastLevels = levels || lastLevels;
          if (features && features.kick > 0.55) glow = Math.min(1, glow + features.kick * 0.7);
          if (!playing) drawFrame(now());
        },
        setVisible: function (v) {
          visible = !!v;
          el.hidden = !visible;   // 默认条状频谱被我们接管，不能用它的 hidden 语义
          if (!visible) { stopLoop(); }
          else { resize(); if (playing) startLoop(); }
        },
        setPlaying: function (p) {
          playing = !!p;
          if (playing) startLoop();
          else { stopLoop(); drawFrame(now()); }
        },
        setFake: function (f) { fake = !!f; },
        setColor: function (c) { if (COLORS[c]) color = c; },
        resetScene: function () {
          if (items.length > 1) { idx = (idx + 1) % items.length; cur = null; nxt = null; trans = null; loadCurrent(true); }
        },
        clear: function () {
          g.fillStyle = '#05070c';
          g.fillRect(0, 0, W, H);
        },
        destroy: function () {
          destroyed = true;
          stopLoop();
          stopTick();
          window.removeEventListener('resize', resize);
          removeCSS();
          if (cvs.parentNode) cvs.parentNode.removeChild(cvs);
          if (ui.parentNode) ui.parentNode.removeChild(ui);
          if (foot.parentNode) foot.parentNode.removeChild(foot);
          cur = null; nxt = null; layers = [];
        }
      };
    }
  });
})();