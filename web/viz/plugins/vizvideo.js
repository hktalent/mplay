/* 视频频谱 · 本地视频轮播（vizvideo）
 *
 * 在「设置 → 频谱视频目录」里指定一个本地目录，服务端 /api/viz/videos 会列出
 * 其中所有视频；插件拿到的每个 video 都用 muted 播放（永远不会出声，音频仍
 * 来自播放器），播完一支自动切下一支，并做一次交叉淡入。
 *
 * 频谱没有丢：画面下方是一条半透明频谱带，画面本身跟着底鼓轻微推近，
 * 暂停时两者一起冻结（不在暂停时跑 rAF）。
 */
(function (global) {
  'use strict';
  if (!global.MPViz) return;

  const FADE_MS = 700;
  const COLORS = {
    amber: [255, 181, 71],
    green: [80, 255, 170],
    blue: [80, 180, 255],
    white: [230, 245, 255]
  };

  function el(tag, css) {
    const d = document.createElement(tag);
    if (css) d.setAttribute('style', css);
    return d;
  }

  function VizVideo(el0, n) {
    this.el = el0;
    this.n = n || 48;
    this.playing = false;
    this.visible = true;
    this.fake = false;
    this.color = COLORS.amber;
    this.levels = new Array(this.n).fill(0);
    this.list = [];
    this.idx = -1;
    this.cur = null;
    this.next = null;
    this.empty = '';
    this.dead = false;
    this.skip = 0;
    this.t = 0;

    el0.hidden = true;
    el0.innerHTML = '';

    const wrap = el('div',
      'position:absolute;inset:0;overflow:hidden;background:#05060a;');
    this.wrap = wrap;

    // 两块 video 轮换：一块正在放，另一块装载下一支，用 opacity 做交叉淡入。
    this.vids = [0, 1].map(() => {
      const v = el('video',
        'position:absolute;inset:0;width:100%;height:100%;object-fit:cover;' +
        'opacity:0;transition:opacity ' + FADE_MS + 'ms ease;' +
        'transform:scale(1.02);will-change:opacity,transform;' +
        'background:#05060a;pointer-events:none;');
      // muted 必须在设置 src 之前置位，否则 iOS/Safari 会按有声媒体处理
      // 并拒绝自动播放（甚至真把播放器的声音抢掉）。
      v.muted = true;
      v.defaultMuted = true;
      v.volume = 0;
      v.playsInline = true;
      v.setAttribute('playsinline', '');
      v.setAttribute('webkit-playsinline', '');
      v.setAttribute('muted', '');
      v.preload = 'auto';
      v.disablePictureInPicture = true;
      v.addEventListener('ended', () => {
        if (v === this.cur) this.advance();
      });
      v.addEventListener('error', () => {
        if (v === this.cur) this.skipBad();
      });
      wrap.appendChild(v);
      return v;
    });

    this.canvas = el('canvas',
      'position:absolute;left:0;right:0;bottom:0;width:100%;height:22%;' +
      'pointer-events:none;opacity:.9;');
    wrap.appendChild(this.canvas);
    this.g = this.canvas.getContext('2d');

    this.hint = el('div',
      'position:absolute;inset:0;display:flex;align-items:center;justify-content:center;' +
      'text-align:center;padding:24px;color:#9fb0c6;font-size:13px;line-height:1.7;');
    this.hint.style.display = 'none';
    wrap.appendChild(this.hint);

    el0.appendChild(wrap);

    this.resize();
    if (global.ResizeObserver) {
      this.ro = new ResizeObserver(() => this.resize());
      this.ro.observe(el0);
    }
    // 设置页保存目录后派发 mpviz:videos：立刻重拉，不用切走再切回。
    this.onCfg = () => this.load();
    document.addEventListener('mpviz:videos', this.onCfg);

    this.load();
  }

  VizVideo.prototype.resize = function () {
    const r = this.el.getBoundingClientRect();
    const dpr = Math.min(2, global.devicePixelRatio || 1);
    this.w = Math.max(80, Math.round(r.width));
    this.h = Math.max(60, Math.round(r.height));
    // 画布只覆盖底部那条频谱带：整幅高度会让柱子被压缩成几像素高。
    this.bandH = Math.max(28, Math.round(this.h * 0.22));
    this.canvas.width = Math.round(this.w * dpr);
    this.canvas.height = Math.round(this.bandH * dpr);
    this.g.setTransform(dpr, 0, 0, dpr, 0, 0);
    // 压暗一层的渐变缓存：亮画面上也能看清柱子。
    const gr = this.g.createLinearGradient(0, 0, 0, this.bandH);
    gr.addColorStop(0, 'rgba(0,0,0,0)');
    gr.addColorStop(1, 'rgba(0,0,0,0.5)');
    this.scrim = gr;
  };

  VizVideo.prototype.hintText = function (msg) {
    this.empty = msg || '';
    if (msg) {
      this.hint.innerHTML = '';
      const b = el('div');
      b.textContent = msg;
      this.hint.appendChild(b);
      this.hint.style.display = 'flex';
    } else {
      this.hint.style.display = 'none';
    }
  };

  // 拉一次清单；配置在设置页改完会广播 mpviz:videos，插件会重新拉。
  VizVideo.prototype.load = function () {
    if (this.dead) return;
    fetch('/api/viz/videos', { cache: 'no-store' })
      .then((r) => r.json())
      .then((d) => {
        if (this.dead) return;
        this.list = (d && d.videos) || [];
        if (!this.list.length) {
          this.hintText((d && d.error) || '视频目录里没有可用视频');
          return;
        }
        this.hintText('');
        this.skip = 0;
        this.idx = -1;
        this.reset();
        this.playFrom(this.playing);
      })
      .catch(() => this.hintText('读取视频清单失败：检查服务是否在运行'));
  };

  VizVideo.prototype.reset = function () {
    this.idx = -1;
    if (this.cur) {
      this.cur.pause();
      this.cur.removeAttribute('src');
      this.cur.load();
      this.cur.style.opacity = '0';
    }
    this.cur = null;
  };

  VizVideo.prototype.advance = function () {
    this.playFrom(this.playing);
  };

  // 解码不了（例如浏览器不支持 mkv）就跳过；整轮都失败则停在提示上。
  VizVideo.prototype.skipBad = function () {
    this.skip++;
    if (this.skip > this.list.length) {
      this.hintText('这个目录里的视频都无法解码（建议 mp4 / webm）');
      return;
    }
    this.playFrom(this.playing);
  };

  VizVideo.prototype.playFrom = function (autoplay) {
    if (this.dead || !this.list.length) return;
    this.idx = (this.idx + 1) % this.list.length;
    const item = this.list[this.idx];
    const a = this.vids[0];
    const b = this.vids[1];
    const prev = this.cur;
    const target = prev === a ? b : a;

    target.style.opacity = '0';
    target.src = item.url;
    target.dataset.name = item.name || '';

    const start = () => {
      if (this.dead) return;
      this.cur = target;
      // 前一块等淡入完成再停，避免黑闪。
      const stop = () => {
        if (prev && prev !== target) {
          prev.style.opacity = '0';
          setTimeout(() => {
            if (prev !== this.cur) {
              prev.pause();
              prev.removeAttribute('src');
              try { prev.load(); } catch (e) { /* 忽略 */ }
            }
          }, FADE_MS + 60);
        }
      };
      if (!autoplay) {
        try { target.pause(); } catch (e) { /* 忽略 */ }
        target.style.opacity = '1';
        stop();
        return;
      }
      const p = target.play();
      if (p && p.catch) {
        p.then(() => { target.style.opacity = '1'; stop(); })
          .catch(() => {
            // 无用户手势时浏览器可能拒绝播放：停在首帧并提示点一下播放。
            target.style.opacity = '1';
            this.hintText('浏览器拦截了自动播放，点一下播放按钮即可');
            stop();
          });
      } else {
        target.style.opacity = '1';
        stop();
      }
    };

    if (target.readyState >= 2) {
      start();
    } else {
      target.addEventListener('loadeddata', start, { once: true });
      // 有些容器 loadeddata 迟迟不来，用 canplay 兜一层。
      target.addEventListener('canplay', start, { once: true });
      target.load();
    }
  };

  VizVideo.prototype.setColor = function (name) {
    this.color = COLORS[name] || COLORS.amber;
  };

  VizVideo.prototype.setVisible = function (v) {
    this.visible = !!v;
    // 容器本身由播放器统一 hidden 控制；只藏 wrap 的话 #viz 仍然是 display:none。
    this.el.hidden = !v;
    this.wrap.style.display = v ? '' : 'none';
    if (!v) {
      if (this.cur) this.cur.pause();
    } else {
      this.resize();
    }
  };

  VizVideo.prototype.setPlaying = function (p) {
    this.playing = !!p;
    if (!this.list.length) return;
    if (p) {
      if (this.cur) {
        const r = this.cur.play();
        if (r && r.catch) r.catch(() => {});
      } else {
        this.playFrom(true);
      }
    } else if (this.cur) {
      this.cur.pause();
    }
  };

  VizVideo.prototype.setFake = function (f) {
    this.fake = !!f;
  };

  // 暂停时保留当前画面（视频是背景，清空反而闪黑），只重置频谱带。
  VizVideo.prototype.clear = function () {
    this.levels.fill(0);
    this.g.clearRect(0, 0, this.w, this.bandH || this.h * 0.22);
  };

  VizVideo.prototype.resetScene = function () {
    this.reset();
    this.playFrom(this.playing);
  };

  VizVideo.prototype.draw = function (levels, timeData, beat, features) {
    const n = Math.min(this.n, levels.length);
    const cw = this.w;
    const ch = this.bandH || this.h * 0.22;
    const g = this.g;
    g.clearRect(0, 0, cw, ch);
    if (this.scrim) {
      g.fillStyle = this.scrim;
      g.fillRect(0, 0, cw, ch);
    }

    const rgb = this.color;
    const barW = cw / n;
    for (let i = 0; i < n; i++) {
      const v = levels[i] || 0;
      this.levels[i] = this.levels[i] * 0.62 + v * 0.38;
      const hh = Math.max(1, this.levels[i] * (ch - 6));
      const a = 0.28 + 0.55 * this.levels[i];
      g.fillStyle = 'rgba(' + rgb[0] + ',' + rgb[1] + ',' + rgb[2] + ',' + a.toFixed(3) + ')';
      g.fillRect(i * barW + 1, ch - hh, Math.max(1, barW - 2), hh);
    }

    // 底鼓给画面一点推近，节拍不必贴脸，只要「有呼吸」。
    const kick = features && features.kick ? features.kick : 0;
    const punch = features && features.punch ? features.punch : 0;
    const scale = 1.02 + Math.min(0.05, kick * 0.045 + punch * 0.02);
    const bri = 0.92 + Math.min(0.35, kick * 0.3);
    if (this.cur) {
      this.cur.style.transform = 'scale(' + scale.toFixed(3) + ')';
      this.cur.style.filter = 'brightness(' + bri.toFixed(2) + ') saturate(1.05)';
    }
  };

  VizVideo.prototype.destroy = function () {
    this.dead = true;
    if (this.ro) this.ro.disconnect();
    document.removeEventListener('mpviz:videos', this.onCfg);
    this.vids.forEach((v) => {
      try {
        v.pause();
        v.removeAttribute('src');
        v.load();
      } catch (e) { /* 忽略 */ }
    });
    this.el.innerHTML = '';
  };

  global.MPViz.register({
    id: 'vizvideo',
    label: '视频频谱 · 本地视频轮播',
    labelEn: 'Video Visualizer · Local Clips',
    group: '视频',
    groupEn: 'Video',
    groupOrder: 50,
    order: 10,
    stageClass: 'viz-video-on',
    description: '设置里指定本地视频目录，逐个静音播放，播完自动下一支，频谱叠加在画面底部',
    create: function (el0, n) { return new VizVideo(el0, n); }
  });
})(window);
