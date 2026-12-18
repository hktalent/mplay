/* mplay · 播放引擎
   一个 <video> 元素同时承担音频与视频播放（音频时隐藏画面层），
   对外暴露统一状态与事件，Web / 桌面（urlbox 内嵌）共用。 */
(function (global) {
  'use strict';

  const M = (global.MPPlay = global.MPPlay || {});

  // 默认原声直通：不在后台改变采样率、动态、谐波或声场。
  // EQ / 响度 / 压缩 / 激励 / 噪声门 / 拓宽都由用户显式开启，
  // 超过 100% 的音量仍会建立带限制器的 WebAudio 链。
  M.FX_DEFAULTS = {
    upsample: false, loudness: false, comp: false,
    exciter: 0, gate: false, widen: 0
  };

  function clamp(v, min, max) { return Math.max(min, Math.min(max, v)); }

  // 文案翻译：i18n 把 T 挂在 window.MPI 上，播放引擎在它之前/之后加载都能用。
  // 之前这里直接写 T(...)，而 T 在这个作用域里根本不存在——任何播放错误都会
  // 先抛 ReferenceError，'error' 事件发不出去，界面既不报错也不重试。
  const T = function (s) {
    const i18n = global.MPI;
    return i18n && i18n.T ? i18n.T(s) : s;
  };
  const fmt = M.lyrics ? M.lyrics.fmtTime : function (s) { return String(s); };

  function Player(videoEl) {
    this.el = videoEl;
    this.el.preload = 'metadata';
    this.item = null;
    this.handlers = Object.create(null);
    this.duration = 0;
    this.isVideo = false;
    this._volume = 1; // 0–5：默认 unity gain；100% 以上走 WebAudio 增益 + 限制器
    this._rate = 1;
    this._muted = false;
    // 3 段 EQ + 空间音效只在用户主动开启后接入本机曲库播放链。
    this.eq = { low: 0, mid: 0, high: 0 };
    this.space = 'off';
    this.fxOpts = Object.assign({}, M.FX_DEFAULTS);
    this.lufs = 0;
    this.fx = null;
    this.fxActive = false;
    // 记录“用户想播放”的意图：页面被系统挂起后，可见时只在意图仍为播放时恢复，
    // 不会把用户主动按下的暂停又自己播起来。
    this._intentPlay = false;
    this.setAudioSession();
    this._bind();
  }

  /* iOS/Safari 的音频会话分类：playback 表示这是音乐/媒体，不是提示音，
     锁屏或切到后台时系统按媒体会话处理，而不是按短音效立即挂起。 */
  Player.prototype.setAudioSession = function () {
    try {
      if (navigator.audioSession) navigator.audioSession.type = 'playback';
    } catch (e) { /* 浏览器不支持 audioSession 时静默跳过 */ }
  };

  Player.prototype.on = function (name, fn) {
    (this.handlers[name] = this.handlers[name] || []).push(fn);
    return this;
  };

  Player.prototype.emit = function (name, payload) {
    const list = this.handlers[name];
    if (list) for (let i = 0; i < list.length; i++) list[i](payload);
  };

  Player.prototype._bind = function () {
    const self = this;
    const el = this.el;

    el.addEventListener('loadedmetadata', function () {
      self.duration = isFinite(el.duration) ? el.duration : (self.item && self.item.duration) || 0;
      self.emit('duration', self.duration);
      self.emit('state', self.state());
    });
    el.addEventListener('durationchange', function () {
      self.duration = isFinite(el.duration) ? el.duration : 0;
      self.emit('duration', self.duration);
    });
    el.addEventListener('timeupdate', function () {
      self.emit('time', el.currentTime);
    });
    el.addEventListener('seeking', function () { self.emit('time', el.currentTime); });
    el.addEventListener('play', function () { self._intentPlay = true; self.setAudioSession(); self.resumeFX(); self.emit('playstate', true); });
    el.addEventListener('pause', function () {
      // 后台被系统暂停时不要清掉播放意图；只有用户在前台主动暂停才清。
      if (!document.hidden && !el.ended) self._intentPlay = false;
      self.emit('playstate', false);
    });
    el.addEventListener('ended', function () { self._intentPlay = false; self.emit('ended'); });
    el.addEventListener('waiting', function () { self.emit('waiting', true); });
    el.addEventListener('playing', function () { self.emit('waiting', false); });
    el.addEventListener('canplay', function () { self.emit('waiting', false); });
    el.addEventListener('error', function () {
      // errorText 只负责措辞，不能因为取文案失败就把整个事件吞掉。
      let msg = '';
      try { msg = self.errorText(); } catch (e) { msg = 'playback failed'; }
      self.emit('error', msg);
    });
    el.addEventListener('click', function () {
      if (self.isVideo) self.toggle();
    });
    el.addEventListener('dblclick', function () {
      if (self.isVideo) self.requestFullscreen();
    });

    // 只做“恢复”，不做“隐藏就暂停”。音乐一旦开始播，切后台/最小化继续走；
    // 若系统仍把媒体挂起，回到前台且原本处于播放意图时再续播。
    const resumeIfWanted = function () {
      if (!document.hidden && self._intentPlay && self.el.paused && !self.el.ended) {
        const p = self.el.play();
        if (p && p.catch) p.catch(function () {});
      }
      self.resumeFX();
    };
    document.addEventListener('visibilitychange', resumeIfWanted);
    window.addEventListener('pageshow', resumeIfWanted);
  };

  Player.prototype.errorText = function () {
    const el = this.el;
    const err = el.error;
    if (!err) return T('播放失败');
    switch (err.code) {
      case 1: return T('播放被中断');
      case 2: return T('读取源时出错（网络或地址不可用）');
      case 3: return T('解码失败，可能是这个格式当前浏览器/内核不支持');
      case 4: return T('格式不支持或文件不可访问（试试换 .mp3/.m4a/.mp4）');
      default: return T('播放失败');
    }
  };

  Player.prototype.state = function () {
    return {
      playing: !this.el.paused && !this.el.ended,
      time: this.el.currentTime || 0,
      duration: this.duration,
      volume: this._volume,
      muted: this._muted,
      rate: this._rate,
      item: this.item,
      isVideo: this.isVideo
    };
  };

  /* 载入一条曲目。item = {id,url,kind,title,artist,cover,duration,isLocalFile} */
  Player.prototype.load = function (item, autoplay) {
    const self = this;
    this.item = item;
    this.isVideo = item.kind === 'video';
    const el = this.el;
    this.duration = item.duration || 0;
    this.emit('duration', this.duration);

    if (this.isVideo) {
      el.hidden = false;
      el.removeAttribute('hidden');
    } else {
      el.hidden = true;
      el.setAttribute('hidden', '');
    }
    el.setAttribute('playsinline', '');
    // 元素一旦进过 WebAudio 就永久绑定，之后放跨域音源会被静音（进度照走没声音）。
    // 遇到这种就先改用同源中转地址，宁可绕一道也不能静音。
    if (el.__mpSrc && !canFX(item) && item.fallbackUrl && canFX({ url: item.fallbackUrl })) {
      item = Object.assign({}, item, { url: item.fallbackUrl, fallbackUrl: '', viaProxy: true });
      this.item = item;
    }
    el.src = item.url;
    el.load();
    // 只有「用户调过 EQ / 开过空间音效」才建 WebAudio 链：默认播放路径保持原样，
    // 对端直连（可能跨域无 CORS）也不会因为进了 WebAudio 而静音。
    if (this.fx || this.wantFX()) {
      this.fxActive = this.ensureFX(item);
      if (this.fx && canFX(item)) { this.attachFX(el); this.guardFX(); }
    }
    if (this.isVideo) {
      el.style.objectFit = 'contain';
    }
    if (autoplay !== false) {
      const p = el.play();
      if (p && p.catch) {
        p.catch(function (e) {
          // 浏览器自动播放策略：需要用户手势
          self.emit('blocked', e && e.name ? e.name : 'NotAllowedError');
        });
      }
    }
    this.emit('load', item);
    this.emit('state', this.state());
    return this;
  };

  Player.prototype.play = function () {
    this._intentPlay = true;
    this.setAudioSession();
    const p = this.el.play();
    if (p && p.catch) {
      const self = this;
      p.catch(function (e) { self.emit('blocked', e && e.name ? e.name : 'NotAllowedError'); });
    }
  };
  Player.prototype.pause = function () { this._intentPlay = false; this.el.pause(); };
  Player.prototype.toggle = function () {
    if (!this.item) return;
    if (this.el.paused) this.play(); else this.pause();
  };

  Player.prototype.seekTo = function (sec) {
    if (!isFinite(sec)) return;
    const d = this.duration || this.el.duration || 0;
    this.el.currentTime = clamp(sec, 0, d > 0 ? d : sec);
    this.emit('time', this.el.currentTime);
  };
  Player.prototype.nudge = function (delta) { this.seekTo((this.el.currentTime || 0) + delta); };

  // 音量上限 500%：1 以上交给 WebAudio 的 boost + limiter，
  // 原生 <video> 的 volume 只能到 1，所以 >100% 时必须先有音效链。
  Player.prototype.setVolume = function (v) {
    this._volume = clamp(v, 0, 5);
    if (this._volume > 1 && !this.fx && this.item) this.fxActive = this.ensureFX(this.item);
    this.applyVolume();
    this.emit('volume', this._volume);
    this.emit('state', this.state());
  };

  Player.prototype.applyVolume = function () {
    const muted = this._muted;
    // >100% 需要 WebAudio 链路；跨域 / 对端曲目建不了链，只能停在原生 100%
    // fxDead：音效链在这台设备上起不来（老 Safari 常见），>100% 也就别指望了
    this.volumeLimited = this._volume > 1 && (!this.fx || this.fxDead);
    if (this.fx && this._volume > 1) {
      this.el.volume = muted ? 0 : 1;
      this.setNode(this.fx.boost, muted ? 0 : this._volume);
    } else {
      this.el.volume = muted ? 0 : Math.min(1, this._volume);
      if (this.fx) this.setNode(this.fx.boost, 1);
    }
  };

  Player.prototype.setNode = function (node, v) {
    if (!node) return;
    const fx = this.fx;
    const t = fx && fx.ctx ? fx.ctx.currentTime : 0;
    try {
      if (node.gain.setTargetAtTime) node.gain.setTargetAtTime(v, t, 0.04);
      else node.gain.value = v;
    } catch (e) {}
  };
  Player.prototype.toggleMute = function () {
    this._muted = !this._muted;
    this.applyVolume();
    this.emit('volume', this._muted ? 0 : this._volume);
    this.emit('state', this.state());
    return this._muted;
  };
  Player.prototype.setRate = function (r) {
    this._rate = clamp(Number(r) || 1, 0.5, 3);
    this.el.playbackRate = this._rate;
    this.emit('rate', this._rate);
    this.emit('state', this.state());
  };
  Player.prototype.requestFullscreen = function () {
    const el = this.el;
    try {
      if (document.documentElement.requestFullscreen && el.requestFullscreen) {
        el.requestFullscreen().catch(function () {});
      } else if (el.webkitRequestFullscreen) {
        el.webkitRequestFullscreen();
      } else if (el.webkitEnterFullscreen) {
        el.webkitEnterFullscreen();
      } else {
        return false;
      }
      return true;
    } catch (e) {
      return false;
    }
  };

  M.Player = Player;

  /* ── 音频可视化 ─────────────────────────────────────
     一处分析、多处显示：Spectrum 负责取频谱（整页只有一个），
     Bars 负责把 levels 画成竖条，播放页大条带和迷你条的小频谱共用同一份数据。
     为了不把主播放元素绑进 WebAudio（跨域音源会被静音，且不可撤销），
     分析用一只隐藏的 <audio> 拉同一路流，输出接 gain=0，听不到第二次声音。
     拿不到真实频谱（跨域 / 无 WebAudio / 持续无信号）时退回装饰动画。 */
  const VIZ_N = 48;

  function canAnalyze(url) {
    if (!url) return false;
    if (String(url).slice(0, 5) === 'blob:') return true;
    try {
      const u = new URL(url, location.href);
      return u.origin === location.origin;
    } catch (e) {
      return false;
    }
  }

  /* 频谱渲染器（v1.9.0 起支持多种样式）：
     bars   竖条（默认，低频在左）
     mirror 从中间向上下对称生长
     dots   一排会呼吸的圆点
     bands3 只有 3 段：低音 / 中音 / 高音（每段一格，看整体走向） */
  const BAND_SPLIT = [0.18, 0.62]; // 低频占 0–18%，中频 18–62%，其余高频

  function Bars(el, n, style) {
    this.el = el;
    this.style = style || 'bars';
    this.n = this.style === 'bands3' ? 3 : n;
    this.bars = [];
    this.el.hidden = true;
    this.el.className = this.el.className.replace(/\s*viz-(bars|mirror|dots|bands3|sand|webgl|wspark|wwater|worb|wfog|wbloomsel|wbloom|wlinks)/g, '') + ' viz-' + this.style;
    const frag = document.createDocumentFragment();
    const labels = ['低', '中', '高'];
    for (let i = 0; i < this.n; i++) {
      const b = document.createElement('i');
      b.style.animationDelay = (-(0.15 + (i % 9) * 0.11)).toFixed(2) + 's';
      if (this.style === 'bands3') {
        b.dataset.label = labels[i] || '';
        b.title = labels[i] || '';
      }
      frag.appendChild(b);
      this.bars.push(b);
    }
    this.el.innerHTML = '';
    this.el.appendChild(frag);
  }

  Bars.prototype.setStyle = function (style) {
    if (!style || style === this.style) return;
    const el = this.el;
    const n = this.n;
    el.innerHTML = '';
    this.style = style;
    this.n = style === 'bands3' ? 3 : n;
    this.bars = [];
    el.className = el.className.replace(/\s*viz-(bars|mirror|dots|bands3|sand|webgl|wspark|wwater|worb|wfog|wbloomsel|wbloom|wlinks)/g, '') + ' viz-' + style;
    const labels = ['低', '中', '高'];
    for (let i = 0; i < this.n; i++) {
      const b = document.createElement('i');
      b.style.animationDelay = (-(0.15 + (i % 9) * 0.11)).toFixed(2) + 's';
      if (style === 'bands3') { b.dataset.label = labels[i] || ''; b.title = labels[i] || ''; }
      el.appendChild(b);
      this.bars.push(b);
    }
  };

  Bars.prototype.clear = function () {
    for (let i = 0; i < this.bars.length; i++) {
      if (this.style === 'dots') this.bars[i].style.transform = 'scale(0.35)';
      else this.bars[i].style.height = this.style === 'mirror' ? '5%' : '8%';
    }
  };

  function bandAvg(levels, lo, hi) {
    const len = levels.length;
    const a = Math.floor(lo * len), b = Math.max(a + 1, Math.floor(hi * len));
    let sum = 0, c = 0;
    for (let j = a; j < b && j < len; j++) { sum += levels[j]; c++; }
    return c ? sum / c : 0;
  }

  Bars.prototype.draw = function (levels, timeData, beat, features) {
    const len = levels.length;
    const punch = Math.max(0, Math.min(1, features && typeof features.punch === 'number' ? features.punch : (beat || 0)));
    const kick = Math.max(0, Math.min(1, features && typeof features.kick === 'number' ? features.kick : 0));
    if (this.style === 'bands3') {
      const bands = [
        bandAvg(levels, 0, BAND_SPLIT[0]),
        bandAvg(levels, BAND_SPLIT[0], BAND_SPLIT[1]),
        bandAvg(levels, BAND_SPLIT[1], 1)
      ];
      for (let i = 0; i < 3; i++) {
        const b = this.bars[i];
        if (!b) continue;
        const boost = 1 + (i === 0 ? 0.65 * kick : 0.35 * punch);
        b.style.height = Math.max(6, Math.min(100, bands[i] * 100 * boost)).toFixed(1) + '%';
      }
      return;
    }
    for (let i = 0; i < this.n; i++) {
      const lo = Math.floor((i / this.n) * len);
      const hi = Math.max(lo + 1, Math.floor(((i + 1) / this.n) * len));
      let sum = 0, c = 0;
      for (let j = lo; j < hi && j < len; j++) { sum += levels[j]; c++; }
      const v = c ? sum / c : 0;
      const b = this.bars[i];
      if (!b) continue;
      const boost = 1 + 0.38 * punch + (i < 6 ? 0.30 * kick : 0);
      if (this.style === 'dots') {
        b.style.transform = 'scale(' + (0.35 + Math.min(1, v * boost) * 1.5).toFixed(2) + ')';
        b.style.opacity = (0.45 + Math.min(1, v * boost) * 0.55).toFixed(2);
      } else if (this.style === 'mirror') {
        b.style.height = Math.max(4, Math.min(50, v * boost * 50)).toFixed(1) + '%';
      } else {
        b.style.height = Math.max(6, Math.min(100, v * boost * 100)).toFixed(1) + '%';
      }
    }
  };

  Bars.prototype.setVisible = function (v) { this.el.hidden = !v; };

  Bars.prototype.setPlaying = function (playing) {
    this.el.classList.toggle('is-playing', !!playing);
  };

  Bars.prototype.setFake = function (fake) {
    this.el.classList.toggle('is-fake', !!fake);
  };

  /* ── Neon：canvas 频谱（v2.1.0）─────────────────────
     和 Bars 同样的接口（draw/clear/setVisible/setPlaying/setFake），但用一块
     canvas 画：发光竖条 + 顶部峰值点 + 向下倒影 + 随响度呼吸的背景光晕。
     canvas 只负责像素，尺寸跟着容器走；隐藏时不跑动画。 */
  function Neon(el, n) {
    this.el = el;
    this.n = n;
    this.transparent = el.classList.contains('art-viz');
    this.style = 'neon';
    this.peaks = new Array(n).fill(0);
    this.levels = new Array(n).fill(0);
    this.playing = false;
    this.fake = false;
    this.raf = 0;
    this.t0 = 0;
    el.hidden = true;
    el.innerHTML = '';
    el.className = el.className.replace(/\s*viz-(bars|mirror|dots|bands3|neon|sand|webgl|wspark|wwater|worb|wfog|wbloomsel|wbloom|wlinks)/g, '') + ' viz-neon';
    const cv = document.createElement('canvas');
    cv.className = 'viz-canvas';
    el.appendChild(cv);
    this.cv = cv;
    this.g = cv.getContext('2d');
    this.resize();
    const self = this;
    if (global.ResizeObserver) {
      this.ro = new ResizeObserver(function () { self.resize(); });
      this.ro.observe(el);
    }
  }

  Neon.prototype.resize = function () {
    const r = this.el.getBoundingClientRect();
    const dpr = Math.min(2.5, global.devicePixelRatio || 1);
    const w = Math.max(80, Math.round(r.width));
    const h = Math.max(40, Math.round(r.height));
    this.w = w; this.h = h; this.dpr = dpr;
    this.cv.width = Math.round(w * dpr);
    this.cv.height = Math.round(h * dpr);
    this.g.setTransform(dpr, 0, 0, dpr, 0, 0);
  };

  Neon.prototype.setStyle = function (style) { this.style = 'neon'; };
  Neon.prototype.setVisible = function (v) {
    this.el.hidden = !v;
    if (!v) { this.stopFake(); this.stopIdle(); }
    else if (!this.playing) this.startIdle();
  };
  Neon.prototype.setPlaying = function (p) {
    this.playing = !!p;
    if (!this.playing) { this.stopFake(); this.startIdle(); }
    else { this.stopIdle(); if (this.fake) this.startFake(); }
  };
  // 暂停时也慢慢呼吸，别让频谱区域变成一块死掉的空框
  Neon.prototype.startIdle = function () {
    if (this.idleRaf || this.playing || this.fake || this.el.hidden) return;
    const self = this;
    const loop = function (t) {
      if (self.playing || self.fake || self.el.hidden) { self.idleRaf = 0; return; }
      self.idleRaf = requestAnimationFrame(loop);
      if (t - (self.lastIdle || 0) < 33) return;
      self.lastIdle = t;
      self.draw(self.levels);
    };
    this.idleRaf = requestAnimationFrame(loop);
  };
  Neon.prototype.stopIdle = function () {
    if (this.idleRaf) { cancelAnimationFrame(this.idleRaf); this.idleRaf = 0; }
  };
  Neon.prototype.setFake = function (fake) {
    this.fake = !!fake;
    if (this.fake && this.playing) this.startFake(); else this.stopFake();
  };
  Neon.prototype.clear = function () {
    this.levels = new Array(this.n).fill(0);
    if (this.g) this.g.clearRect(0, 0, this.w, this.h);
  };
  Neon.prototype.startFake = function () {
    const self = this;
    if (this.raf) return;
    this.t0 = this.t0 || performance.now();
    const loop = function (t) {
      if (!self.fake || !self.playing) { self.raf = 0; return; }
      self.raf = requestAnimationFrame(loop);
      const ph = (t - self.t0) / 1000;
      const lv = new Array(self.n);
      for (let i = 0; i < self.n; i++) {
        const base = 0.28 + 0.22 * Math.sin(ph * 2.1 + i * 0.55);
        lv[i] = Math.max(0.06, Math.min(1, base + 0.35 * Math.abs(Math.sin(ph * 3.3 + i * 0.9))));
      }
      self.draw(lv);
    };
    this.raf = requestAnimationFrame(loop);
  };
  Neon.prototype.stopFake = function () {
    if (this.raf) { cancelAnimationFrame(this.raf); this.raf = 0; }
  };

  Neon.prototype.draw = function (levels, timeData, beat, features) {
    const g = this.g;
    if (!g) return;
    const w = this.w, h = this.h;
    if (!w || !h) { this.resize(); return; }
    const n = this.n;
    const bp = Math.max(0, Math.min(1, beat || 0));
    const punch = Math.max(0, Math.min(1, features && typeof features.punch === 'number' ? features.punch : bp));
    const kick = Math.max(0, Math.min(1, features && typeof features.kick === 'number' ? features.kick : bp));
    // 拖尾：半透明覆盖，而不是整屏清空，移动看起来更顺。
    // 作为 #art 背景时用 destination-out 淡出旧像素，保持画布透明，别糊住封面。
    if (this.transparent) {
      g.globalCompositeOperation = 'destination-out';
      g.fillStyle = 'rgba(0, 0, 0, 0.16)';
      g.fillRect(0, 0, w, h);
    } else {
      g.globalCompositeOperation = 'source-over';
      g.fillStyle = 'rgba(9, 10, 14, 0.16)';
      g.fillRect(0, 0, w, h);
    }
    g.globalCompositeOperation = 'source-over';

    let avg = 0;
    for (let i = 0; i < n; i++) avg += levels[i] || 0;
    avg /= n || 1;
    // 暂停 / 无数据时也给一点低幅度的呼吸波形，避免整块看起来是死的
    const t0 = performance.now() / 1000;
    if (avg < 0.012) {
      levels = levels.slice();
      for (let i = 0; i < n; i++) {
        const ph = t0 * 0.9 + i * 0.42;
        levels[i] = 0.045 + 0.035 * Math.abs(Math.sin(ph)) + 0.02 * Math.abs(Math.sin(ph * 2.7 + i));
      }
      avg = 0.06;
    }
    // 自动增益：按当前整体响度做参照，安静的曲子也能看到起伏，响的曲子不糊成一片
    this.agc = Math.max(0.07, (this.agc || 0.12) * 0.9 + avg * 0.1);
    const agc = this.agc;
    const pulse = Math.min(1, avg / (agc * 1.2) + bp * 0.34);

    // 背景光晕：跟着整体响度呼吸
    const cx = w / 2, cy = h * 0.82;
    const rad = g.createRadialGradient(cx, cy, 0, cx, cy, Math.max(w, h) * 0.75);
    rad.addColorStop(0, 'rgba(255, 120, 50, ' + (0.05 + pulse * 0.12).toFixed(3) + ')');
    rad.addColorStop(0.45, 'rgba(255, 70, 120, ' + (0.03 + pulse * 0.06).toFixed(3) + ')');
    rad.addColorStop(1, 'rgba(8, 9, 13, 0)');
    g.fillStyle = rad;
    g.fillRect(0, 0, w, h);

    // 地平线光带 + 竖向扫描光，给「光影」一层纵深
    g.save();
    g.globalCompositeOperation = 'lighter';
    const hz = g.createLinearGradient(0, h - 12, 0, h - 4);
    hz.addColorStop(0, 'rgba(255, 110, 60, 0)');
    hz.addColorStop(0.5, 'rgba(255, 150, 90, ' + (0.10 + pulse * 0.30).toFixed(3) + ')');
    hz.addColorStop(1, 'rgba(120, 220, 255, ' + (0.08 + pulse * 0.22).toFixed(3) + ')');
    g.fillStyle = hz;
    g.fillRect(0, h - 12, w, 8);

    const sweepX = (t0 * 0.22 % 1) * w;
    const sw = g.createLinearGradient(sweepX - 46, 0, sweepX + 46, 0);
    sw.addColorStop(0, 'rgba(120, 235, 255, 0)');
    sw.addColorStop(0.5, 'rgba(140, 240, 255, 0.07)');
    sw.addColorStop(1, 'rgba(120, 235, 255, 0)');
    g.fillStyle = sw;
    g.fillRect(0, 0, w, h - 10);
    g.restore();

    // 竖条几何
    const gap = Math.max(1.5, w / n * 0.22);
    const bw = Math.max(2, (w - gap * (n + 1)) / n);
    const base = h - 8;          // 地平线
    const maxH = h * 0.72;
    const t = performance.now() / 1000;

    for (let i = 0; i < n; i++) {
      const raw = Math.max(0, Math.min(1, levels[i] || 0));
      const v = Math.min(1, Math.pow(Math.min(1, raw / (agc * 1.45)), 0.95));
      // 鼓点单独抬前 8 根低频条，整体 punch 抬全部；高度变化要能一眼看见
      const boost = 1 + 0.55 * punch + (i < 8 ? 0.40 * kick : 0);
      const vv = Math.min(1, v * boost);
      const bh = Math.max(3, vv * maxH);
      const x = gap + i * (bw + gap);
      const y = base - bh;

      // 峰值点：上升立即跟，回落缓慢
      const pk = Math.max(bh, this.peaks[i] * (this.fake ? 0.9 : 0.94));
      this.peaks[i] = pk;

      // 竖向渐变：底部品牌橙 → 中部暖白 → 顶部电光青
      const grad = g.createLinearGradient(0, base, 0, y - 6);
      const hueShift = (i / n) * 26;
      grad.addColorStop(0, 'rgba(255, 92, 64, 0.95)');
      grad.addColorStop(0.55, 'rgba(255, 150, ' + (80 + Math.round(hueShift)) + ', 0.95)');
      grad.addColorStop(1, 'rgba(120, 235, 255, 0.98)');

      // 发光：shadowBlur 比 CSS box-shadow 更贴合条的形状
      g.save();
      g.shadowColor = 'rgba(255, 130, 70, ' + (0.35 + vv * 0.5 + bp * 0.2).toFixed(2) + ')';
      g.shadowBlur = 10 + vv * 26 + bp * 18;
      g.fillStyle = grad;
      const r = Math.min(bw / 2, 4);
      roundRect(g, x, y, bw, bh, r);
      g.fill();
      g.restore();

      // 顶部高光帽
      g.save();
      g.globalCompositeOperation = 'lighter';
      g.fillStyle = 'rgba(230, 250, 255, ' + (0.35 + vv * 0.5 + bp * 0.2).toFixed(2) + ')';
      g.shadowColor = 'rgba(160, 240, 255, 0.9)';
      g.shadowBlur = 12;
      g.fillRect(x, Math.max(0, base - pk - 2), bw, 2);
      g.restore();

      // 倒影：地平线以下，低透明度、渐隐
      g.save();
      g.globalAlpha = 0.20 + vv * 0.20;
      const rg = g.createLinearGradient(0, base, 0, base + bh * 0.55);
      rg.addColorStop(0, 'rgba(255, 140, 90, 0.95)');
      rg.addColorStop(1, 'rgba(255, 80, 60, 0)');
      g.fillStyle = rg;
      roundRect(g, x, base + 2, bw, Math.max(2, bh * 0.55), r);
      g.fill();
      g.restore();
    }

    // 几粒缓慢上升的光点：纯装饰，给「光影」一点动势
    g.save();
    g.globalCompositeOperation = 'lighter';
    for (let k = 0; k < 9; k++) {
      const seed = k * 1.7;
      const px = ((seed * 137.5) % w + w) % w;
      const py = base - ((t * (12 + k * 5) + seed * 61) % (h * 0.75));
      const a = 0.05 + 0.16 * Math.abs(Math.sin(t * 0.8 + k));
      g.fillStyle = 'rgba(255, 210, 170, ' + a.toFixed(3) + ')';
      g.beginPath();
      g.arc(px, py, 1.2 + (k % 3) * 0.6, 0, Math.PI * 2);
      g.fill();
    }
    g.restore();

    // 底部渐隐，避免条底生硬
    const fade = g.createLinearGradient(0, base, 0, h);
    fade.addColorStop(0, 'rgba(9, 10, 14, 0)');
    fade.addColorStop(1, 'rgba(9, 10, 14, 0.75)');
    g.fillStyle = fade;
    g.fillRect(0, base, w, h - base);
  };

  function roundRect(g, x, y, w, h, r) {
    r = Math.min(r, w / 2, h / 2);
    g.beginPath();
    g.moveTo(x + r, y);
    g.arcTo(x + w, y, x + w, y + h, r);
    g.arcTo(x + w, y + h, x, y + h, r);
    g.arcTo(x, y + h, x, y, r);
    g.arcTo(x, y, x + w, y, r);
    g.closePath();
  }

  /* 频谱数据源：一个页面只建一份，首次真正需要时才建 AudioContext */
  /* ── Phosphor 风格频谱（v2.2.0，借鉴 phosphor 的 CRT 示波器/瀑布/雷达）──
     scope：真·时域波形（余辉拖尾 + 网格）
     led：14 段 LED 柱 + 峰值保持
     waterfall：滚动频谱瀑布
     radar：圆形频谱 + 扫描线
     颜色取自 phosphor 的荧光配色（amber / green / blue / white）。 */
  const VIZ_PALETTES = {
    amber: { main: '#ffb000', bright: '#ffe066', dim: 'rgba(255, 176, 0, 0.32)' },
    green: { main: '#33ff66', bright: '#c8ffd6', dim: 'rgba(51, 255, 102, 0.30)' },
    blue: { main: '#55a8ff', bright: '#d8efff', dim: 'rgba(85, 168, 255, 0.30)' },
    white: { main: '#dfe9ff', bright: '#ffffff', dim: 'rgba(223, 233, 255, 0.26)' }
  };

  function Phosphor(el, n, style) {
    this.el = el;
    this.n = n;
    this.style = style || 'scope';
    this.palette = VIZ_PALETTES.amber;
    this.playing = false;
    this.fake = false;
    this.raf = 0;
    this.t0 = 0;
    this.hist = [];
    this.peaks = new Array(16).fill(0);
    this.sweep = 0;
    el.hidden = true;
    el.className = el.className.replace(/\s*viz-(bars|mirror|dots|bands3|neon|sand|webgl|wspark|wwater|worb|wfog|wbloomsel|wbloom|wlinks)/g, '') + ' viz-glow viz-' + this.style;
    const cv = document.createElement('canvas');
    cv.className = 'viz-canvas';
    el.innerHTML = '';
    el.appendChild(cv);
    this.cv = cv;
    this.g = cv.getContext('2d');
    this.resize();
    const self = this;
    if (global.ResizeObserver) {
      this.ro = new ResizeObserver(function () { self.resize(); });
      this.ro.observe(el);
    }
  }

  /* 对数分带：把 0..255 的频域数据压成 n 个 0..1 的带，低频更敏感 */
  Phosphor.prototype.bands = function (n, levels) {
    const lv = levels || [];
    // Spectrum.loop 已经把频域压成 48 个 0..1 的对数带，直接复用，别再二次/255
    if (lv.length === 48) return lv.map(function (v) { return Math.min(1, v * 1.15); });
    const top = Math.max(2, Math.floor((lv.length || 1) * 0.55));
    const out = [];
    for (let i = 0; i < n; i++) {
      const lo = Math.floor(Math.pow(top, i / n)) - (i ? 1 : 0);
      const hi = Math.max(lo + 1, Math.floor(Math.pow(top, (i + 1) / n)));
      let sum = 0, c = 0;
      for (let j = Math.max(0, lo); j < hi && j < lv.length; j++) { sum += lv[j]; c++; }
      out.push(c ? (sum / c) / 255 : 0);
    }
    return out;
  };
  Phosphor.prototype.resize = function () {
    const r = this.el.getBoundingClientRect();
    const dpr = Math.min(2, global.devicePixelRatio || 1);
    const w = Math.max(80, Math.round(r.width));
    const h = Math.max(40, Math.round(r.height));
    this.w = w; this.h = h;
    this.cv.width = Math.round(w * dpr);
    this.cv.height = Math.round(h * dpr);
    this.g.setTransform(dpr, 0, 0, dpr, 0, 0);
  };

  Phosphor.prototype.setStyle = function (style) { this.style = style || 'scope'; };
  Phosphor.prototype.setColor = function (name) {
    this.palette = VIZ_PALETTES[name] || VIZ_PALETTES.amber;
    this.clear();
  };
  Phosphor.prototype.setVisible = function (v) {
    this.el.hidden = !v;
    if (v && this.playing && this.fake) this.startFake();
  };
  Phosphor.prototype.setPlaying = function (p) {
    this.playing = !!p;
    if (this.playing && this.fake) this.startFake();
  };
  Phosphor.prototype.setFake = function (f) {
    this.fake = !!f;
    if (this.fake && this.playing) this.startFake();
  };
  Phosphor.prototype.clear = function () {
    this.hist = [];
    if (this.g) this.g.clearRect(0, 0, this.w, this.h);
  };
  Phosphor.prototype.startFake = function () {
    const self = this;
    if (this.raf) return;
    const loop = function (t) {
      if (!self.fake || !self.playing || self.el.hidden) { self.raf = 0; return; }
      self.raf = requestAnimationFrame(loop);
      const ph = t / 1000;
      const lv = new Array(self.n);
      for (let i = 0; i < self.n; i++) lv[i] = 0.05 + 0.25 * Math.abs(Math.sin(ph * 2.2 + i * 0.35)) * (0.6 + 0.4 * Math.sin(ph * 0.7));
      self.draw(lv);
    };
    this.raf = requestAnimationFrame(loop);
  };

  function paletteFor(p) { return p || VIZ_PALETTES.amber; }

  Phosphor.prototype.draw = function (levels, timeData, beat, features) {
    const g = this.g;
    if (!g) return;
    const w = this.w, h = this.h, P = paletteFor(this.palette);
    const bp = Math.max(0, Math.min(1, beat || 0));
    const punch = Math.max(0, Math.min(1, features && typeof features.punch === 'number' ? features.punch : bp));
    g.clearRect(0, 0, w, h);
    g.fillStyle = 'rgba(8, 10, 14, 0.55)';
    g.fillRect(0, 0, w, h);

    // 整块荧光屏跟着鼓点轻微缩放，所有 2D 样式共享同一个“呼吸”
    if (punch > 0.01) {
      g.save();
      g.translate(w / 2, h / 2);
      g.scale(1 + 0.035 * punch, 1 + 0.035 * punch);
      g.translate(-w / 2, -h / 2);
    }
    if (this.style === 'scope') this.drawScope(g, w, h, P, timeData, levels);
    else if (this.style === 'led') this.drawLED(g, w, h, P, levels);
    else if (this.style === 'waterfall') this.drawWaterfall(g, w, h, P, levels);
    else if (this.style === 'speaker') this.drawSpeaker(g, w, h, P, levels, timeData);
    else if (this.style === 'vu') this.drawVU(g, w, h, P, levels, timeData);
    else if (this.style === 'lissajous') this.drawLissajous(g, w, h, P, timeData, levels);
    else if (this.style === 'ripples') this.drawRipples(g, w, h, P, levels, timeData);
    else this.drawRadar(g, w, h, P, levels);
    if (punch > 0.01) g.restore();

    // 鼓点瞬间给整屏加一层很薄的暖光，避免只有数据条在动、背景不动
    if (bp > 0.02) {
      g.save();
      g.globalCompositeOperation = 'lighter';
      g.fillStyle = 'rgba(255, 210, 150, ' + (0.025 + bp * 0.075).toFixed(3) + ')';
      g.fillRect(0, 0, w, h);
      g.restore();
    }

    // CRT 扫描线 + 暗角，来自 phosphor 的玻璃质感
    g.save();
    g.globalAlpha = 0.12;
    g.fillStyle = '#000';
    for (let y = 0; y < h; y += 4) g.fillRect(0, y, w, 1);
    g.restore();

    // 四角刻度
    g.save();
    g.globalAlpha = 0.35;
    g.strokeStyle = P.main;
    g.lineWidth = 1;
    const tk = 10;
    [[0,0,1,1],[w,0,-1,1],[0,h,1,-1],[w,h,-1,-1]].forEach(function (c) {
      g.beginPath();
      g.moveTo(c[0] + c[2] * tk, c[1] + c[3]);
      g.lineTo(c[0] + c[2] * 0.5, c[1] + c[3] * 0.5);
      g.lineTo(c[0] + c[2], c[1] + c[3] * tk);
      g.stroke();
    });
    g.restore();
  };

  Phosphor.prototype.drawScope = function (g, w, h, P, timeData, levels) {
    // 网格
    g.save();
    g.strokeStyle = P.dim;
    g.lineWidth = 1;
    for (let x = 0; x <= w; x += w / 8) { g.beginPath(); g.moveTo(x, 0); g.lineTo(x, h); g.stroke(); }
    for (let y = 0; y <= h; y += h / 4) { g.beginPath(); g.moveTo(0, y); g.lineTo(w, y); g.stroke(); }
    g.restore();

    const pts = [];
    const n = 220;
    if (timeData && timeData.length) {
      for (let i = 0; i < n; i++) {
        const k = Math.floor(i / n * timeData.length);
        pts.push((timeData[k] / 128.0) - 1);
      }
    } else {
      const lv = levels || [];
      for (let i = 0; i < n; i++) {
        const a = lv.length ? lv[Math.floor(i / n * lv.length)] : 0.1;
        pts.push(Math.sin(i / n * Math.PI * 8 + performance.now() / 600) * (0.2 + a * 1.4));
      }
    }
    let amp = 0;
    for (let i = 0; i < pts.length; i++) amp = Math.max(amp, Math.abs(pts[i]));
    const cy = h * 0.52, scale = h * 0.36 * (1 + Math.min(0.5, amp));

    // 余辉：先叠一层半透明旧帧
    g.save();
    g.globalAlpha = 0.55;
    g.strokeStyle = P.main;
    g.lineWidth = 6;
    g.beginPath();
    pts.forEach(function (v, i) {
      const x = i / (pts.length - 1) * w;
      const y = cy - v * scale;
      if (i === 0) g.moveTo(x, y); else g.lineTo(x, y);
    });
    g.stroke();
    g.restore();

    g.save();
    g.strokeStyle = P.bright;
    g.lineWidth = 1.6;
    g.shadowColor = P.main;
    g.shadowBlur = 12;
    g.beginPath();
    pts.forEach(function (v, i) {
      const x = i / (pts.length - 1) * w;
      const y = cy - v * scale;
      if (i === 0) g.moveTo(x, y); else g.lineTo(x, y);
    });
    g.stroke();
    g.restore();

    g.fillStyle = P.dim;
    g.font = '10px ui-monospace, monospace';
    g.fillText('TIME / 20ms', 8, 14);
  };

  Phosphor.prototype.drawLED = function (g, w, h, P, levels) {
    const bands = 16, segs = 16;
    const gap = 3, bw = (w - gap * (bands - 1)) / bands;
    const vals = this.bands(bands, levels);
    for (let i = 0; i < bands; i++) {
      const v = vals[i];
      this.peaks[i] = Math.max(v, this.peaks[i] * 0.92);
      const lit = Math.floor(v * segs);
      const segH = (h - 18) / segs;
      for (let k = 0; k < segs; k++) {
        const y = h - 10 - (k + 1) * segH;
        const on = k < lit;
        const hot = k >= segs - 3;
        g.globalAlpha = on ? 0.95 : 0.10;
        g.fillStyle = on ? (hot ? P.bright : P.main) : P.dim;
        g.fillRect(i * (bw + gap), y + 1, bw, Math.max(2, segH - 2));
      }
      g.globalAlpha = 0.8;
      g.fillStyle = P.bright;
      g.fillRect(i * (bw + gap), h - 10 - this.peaks[i] * (h - 18) - 2, bw, 2);
    }
    g.globalAlpha = 1;
  };

  Phosphor.prototype.drawWaterfall = function (g, w, h, P, levels) {
    const bands = 32;
    const row = this.bands(bands, levels);
    this.hist.unshift(row);
    if (this.hist.length > 90) this.hist.pop();
    const rh = h / this.hist.length, cw = w / bands;
    for (let r = 0; r < this.hist.length; r++) {
      const a = 1 - r / this.hist.length;
      for (let i = 0; i < bands; i++) {
        const v = this.hist[r][i];
        g.globalAlpha = 0.18 + v * 0.72 * (0.5 + a * 0.5);
        g.fillStyle = v > 0.55 ? P.bright : P.main;
        g.fillRect(i * cw, r * rh, cw - 0.5, rh);
      }
    }
    g.globalAlpha = 1;
  };

  /* 一拖二：左右两只音箱，低音驱动纸盆上下运动，tweeter 轻微反相。
     封面在中间挡住箱体一部分，所以音箱贴左右下角、朝向中间。 */
  Phosphor.prototype.drawSpeaker = function (g, w, h, P, levels, timeData) {
    const self = this;
    const lv = levels || [];
    let bass = 0;
    for (let i = 0; i < 8 && i < lv.length; i++) bass += lv[i] || 0;
    bass = Math.min(1, bass / 8 * 1.7);
    let rms = 0;
    if (timeData && timeData.length) {
      const step = Math.max(1, Math.floor(timeData.length / 256));
      let sum = 0, n = 0;
      for (let i = 0; i < timeData.length; i += step) {
        const v = (timeData[i] - 128) / 128;
        sum += v * v; n++;
      }
      rms = Math.sqrt(sum / Math.max(1, n));
    }
    const pulse = Math.min(1, bass * 0.8 + rms * 0.55);
    self.spkPhase = (self.spkPhase || 0) + 0.09 + pulse * 0.22;

    const sw = Math.max(w < 560 ? 86 : 118, Math.min(210, w * 0.235));
    const sh = Math.max(200, Math.min(h - 18, h * 0.8));
    const bottom = h - 8;
    const side = Math.max(6, w * 0.012);
    const cab = {
      xl: side, xr: w - side - sw, y: bottom - sh, w: sw, h: sh
    };

    const rr = function (x, y, ww, hh, r) {
      g.beginPath();
      g.moveTo(x + r, y);
      g.arcTo(x + ww, y, x + ww, y + hh, r);
      g.arcTo(x + ww, y + hh, x, y + hh, r);
      g.arcTo(x, y + hh, x, y, r);
      g.arcTo(x, y, x + ww, y, r);
      g.closePath();
    };

    const drawCab = function (x, dir) {
      // 箱体
      const grad = g.createLinearGradient(x, cab.y, x + sw, cab.y + sh);
      grad.addColorStop(0, '#2a3039');
      grad.addColorStop(0.55, '#141920');
      grad.addColorStop(1, '#090c11');
      rr(x, cab.y, sw, sh, 12);
      g.fillStyle = grad;
      g.fill();
      g.strokeStyle = P.main;
      g.globalAlpha = 0.78;
      g.lineWidth = 2;
      g.stroke();

      // 木纹/格栅
      g.globalAlpha = 0.12;
      g.strokeStyle = P.main;
      g.lineWidth = 1;
      for (let yy = cab.y + 10; yy < cab.y + sh - 8; yy += 12) {
        g.beginPath(); g.moveTo(x + 5, yy); g.lineTo(x + sw - 5, yy); g.stroke();
      }
      g.globalAlpha = 1;

      // 单元中心
      const woofer = { cx: x + sw / 2, cy: cab.y + sh * 0.64, r: sw * 0.36 };
      const tweeter = { cx: x + sw / 2, cy: cab.y + sh * 0.23, r: sw * 0.15 };

      // 高音单元
      g.globalAlpha = 0.92;
      g.fillStyle = '#04070c';
      g.beginPath(); g.arc(tweeter.cx, tweeter.cy + Math.sin(self.spkPhase + Math.PI) * pulse * 2, tweeter.r, 0, Math.PI * 2); g.fill();
      g.strokeStyle = P.main;
      g.lineWidth = 1.5;
      g.stroke();

      // 低音单元外框
      g.globalAlpha = 0.95;
      g.fillStyle = '#02040a';
      g.beginPath(); g.arc(woofer.cx, woofer.cy, woofer.r * 1.08, 0, Math.PI * 2); g.fill();
      g.strokeStyle = P.bright;
      g.lineWidth = 2;
      g.beginPath(); g.arc(woofer.cx, woofer.cy, woofer.r * 1.06, 0, Math.PI * 2); g.stroke();

      // 纸盆：上下位移 + 随响度轻微膨胀
      const dy = Math.sin(self.spkPhase) * (3 + pulse * 15);
      const scale = 1 + pulse * 0.055;
      g.save();
      g.translate(woofer.cx, woofer.cy + dy);
      g.scale(1, scale);
      g.globalAlpha = 0.55 + pulse * 0.3;
      g.shadowColor = '#000';
      g.shadowBlur = 12;
      g.shadowOffsetY = 5;
      g.fillStyle = P.main;
      g.beginPath(); g.arc(0, 0, woofer.r * 0.98, 0, Math.PI * 2); g.fill();
      g.shadowColor = 'transparent';
      g.shadowBlur = 0;
      g.shadowOffsetY = 0;
      g.globalAlpha = 0.85;
      g.fillStyle = '#241607';
      g.beginPath(); g.arc(0, 0, woofer.r * 0.72, 0, Math.PI * 2); g.fill();
      g.globalAlpha = 0.9;
      g.fillStyle = P.bright;
      g.beginPath(); g.arc(0, 0, woofer.r * 0.2, 0, Math.PI * 2); g.fill();
      // 折环
      g.globalAlpha = 0.9;
      g.strokeStyle = P.bright;
      g.lineWidth = 2.5;
      g.beginPath(); g.arc(0, 0, woofer.r * 0.86, 0, Math.PI * 2); g.stroke();
      g.beginPath(); g.arc(0, 0, woofer.r * 0.58, 0, Math.PI * 2); g.stroke();
      // 防尘帽
      g.globalAlpha = 0.9;
      g.fillStyle = P.bright;
      g.beginPath(); g.arc(0, 0, woofer.r * 0.18, 0, Math.PI * 2); g.fill();
      g.restore();

      // 单元背后的声波：越响越明显
      g.globalAlpha = 0.28 + pulse * 0.4;
      g.strokeStyle = P.main;
      for (let k = 1; k <= 2; k++) {
        g.beginPath();
        g.arc(woofer.cx, woofer.cy, woofer.r * (1.08 + k * 0.12 + pulse * 0.05), 0, Math.PI * 2);
        g.stroke();
      }
      g.globalAlpha = 1;

      // L / R 铭牌
      g.globalAlpha = 0.8;
      g.fillStyle = P.main;
      g.font = '600 11px system-ui, -apple-system, sans-serif';
      g.fillText(dir < 0 ? 'L' : 'R', x + 8, cab.y + sh - 9);
    };

    drawCab(cab.xl, -1);
    drawCab(cab.xr, 1);

    // 中间的功放 + 两根喇叭线（一拖二）
    const ampW = Math.min(130, w * 0.16), ampH = 18;
    const ampX = (w - ampW) / 2, ampY = bottom - ampH;
    g.globalAlpha = 0.5;
    g.strokeStyle = P.dim;
    g.lineWidth = 1.5;
    g.beginPath();
    g.moveTo(ampX + 6, ampY + 2);
    g.quadraticCurveTo(ampX - sw * 0.2, ampY + 10, cab.xl + sw * 0.5, cab.y + sh - 4);
    g.moveTo(ampX + ampW - 6, ampY + 2);
    g.quadraticCurveTo(ampX + ampW + sw * 0.2, ampY + 10, cab.xr + sw * 0.5, cab.y + sh - 4);
    g.stroke();
    rr(ampX, ampY, ampW, ampH, 5);
    g.globalAlpha = 0.55;
    g.fillStyle = '#11151b';
    g.fill();
    g.strokeStyle = P.main;
    g.globalAlpha = 0.45;
    g.stroke();
    g.globalAlpha = 0.85;
    g.fillStyle = P.bright;
    for (let i = 0; i < 3; i++) {
      g.globalAlpha = 0.35 + pulse * 0.6;
      g.beginPath(); g.arc(ampX + 10 + i * 8, ampY + 9, 2, 0, Math.PI * 2); g.fill();
    }
    g.globalAlpha = 1;
  };

  // VU 指针表：从 Phosphor 的模拟 VU 迁移，左/右各一只，指针带阻尼。
  Phosphor.prototype.drawVU = function (g, w, h, P, levels, timeData) {
    const lv = levels || [];
    let rmsL = 0, rmsR = 0, nL = 0, nR = 0;
    if (timeData && timeData.length) {
      const half = Math.floor(timeData.length / 2);
      for (let i = 0; i < half; i += 4) {
        const a = (timeData[i] - 128) / 128, b = (timeData[half + i] - 128) / 128;
        rmsL += a * a; rmsR += b * b; nL++; nR++;
      }
    }
    if (!nL) {
      rmsL = Math.min(1, (lv[0] || 0) / 255 * 1.3);
      rmsR = Math.min(1, (lv[2] || lv[1] || 0) / 255 * 1.3);
      nL = nR = 1;
    }
    const db = function (ms, n) {
      const d = 10 * Math.log10(Math.max(ms / Math.max(1, n), 1e-8));
      return Math.max(0, Math.min(1, (d + 34) / 34)); // -34dB…0dB
    };
    const target = [db(rmsL, nL), db(rmsR, nR)];
    this.vu = this.vu || [0, 0];
    // 封面固定在中间，VU 放到左右两侧空白区，别被专辑图吃掉。
    const boxes = [
      { cx: w * 0.15, dir: -1 }, { cx: w * 0.85, dir: 1 }
    ];
    const R = Math.max(24, Math.min(w * 0.125, h * 0.42));
    g.save();
    g.strokeStyle = P.dim;
    g.lineWidth = 1;
    g.font = '600 10px system-ui, -apple-system, sans-serif';
    for (let m = 0; m < 2; m++) {
      const b = boxes[m];
      this.vu[m] += (target[m] - this.vu[m]) * 0.16;
      const a0 = Math.PI * 1.08, a1 = Math.PI * 1.92;
      g.globalAlpha = 0.9;
      g.beginPath(); g.arc(b.cx, h * 0.62, R, a0, a1); g.stroke();
      g.beginPath(); g.arc(b.cx, h * 0.62, R * 0.78, a0, a1); g.stroke();
      for (let k = 0; k <= 5; k++) {
        const a = a0 + (a1 - a0) * k / 5;
        const r0 = R * (k % 2 ? 0.9 : 0.82);
        g.beginPath();
        g.moveTo(b.cx + Math.cos(a) * r0, h * 0.62 + Math.sin(a) * r0);
        g.lineTo(b.cx + Math.cos(a) * (R * 0.95), h * 0.62 + Math.sin(a) * (R * 0.95));
        g.stroke();
      }
      const ang = a0 + (a1 - a0) * this.vu[m];
      g.strokeStyle = P.bright;
      g.lineWidth = 2;
      g.shadowColor = P.main; g.shadowBlur = 10;
      g.beginPath();
      g.moveTo(b.cx, h * 0.62);
      g.lineTo(b.cx + Math.cos(ang) * R * 0.86, h * 0.62 + Math.sin(ang) * R * 0.86);
      g.stroke();
      g.shadowBlur = 0;
      g.fillStyle = P.bright;
      g.beginPath(); g.arc(b.cx, h * 0.62, 4, 0, Math.PI * 2); g.fill();
      g.fillStyle = P.main;
      g.fillText(m ? 'R' : 'L', b.cx - 5, h * 0.82);
    }
    g.restore();
  };

  // 李萨如：X 用当前波形，Y 用延迟 1/8 周期的波形，画出相位关系。
  Phosphor.prototype.drawLissajous = function (g, w, h, P, timeData, levels) {
    const n = 420, delay = 512;
    let base = [];
    if (timeData && timeData.length > delay + n) {
      for (let i = 0; i < n; i++) {
        base.push([(timeData[i] - 128) / 128, (timeData[i + delay] - 128) / 128]);
      }
      // 示波器自动增益：安静段也把图形撑满，否则只剩中间一个小点。
      let peak = 0.02;
      base.forEach(function (p) { peak = Math.max(peak, Math.abs(p[0]), Math.abs(p[1])); });
      base = base.map(function (p) { return [p[0] / peak, p[1] / peak]; });
    } else {
      const lv = levels || [];
      const p = performance.now() / 700;
      for (let i = 0; i < n; i++) {
        const a = i / n * Math.PI * 2;
        const amp = 0.72 + Math.min(1, (lv[2] || 0) / 255) * 0.25;
        base.push([Math.sin(a * 3 + p) * amp, Math.sin(a * 2 + p * 0.7) * amp]);
      }
    }
    // 左右两块示波屏，避开中间的专辑封面。
    const screens = [{ cx: w * 0.16, flip: 1 }, { cx: w * 0.84, flip: -1 }];
    const R = Math.max(28, Math.min(w * 0.12, h * 0.34));
    screens.forEach(function (sc) {
      const cy = h / 2;
      g.save();
      g.globalAlpha = 0.32; g.strokeStyle = P.dim;
      g.beginPath();
      g.moveTo(sc.cx - R - 6, cy); g.lineTo(sc.cx + R + 6, cy);
      g.moveTo(sc.cx, cy - R - 6); g.lineTo(sc.cx, cy + R + 6); g.stroke();
      g.globalAlpha = 1;
      g.lineWidth = 1.3;
      g.strokeStyle = P.main;
      g.shadowColor = P.main;
      g.shadowBlur = 9;
      g.beginPath();
      base.forEach(function (p, i) {
        const x = sc.cx + p[0] * R;
        const y = cy + p[1] * R * sc.flip;
        if (i === 0) g.moveTo(x, y); else g.lineTo(x, y);
      });
      g.stroke();
      g.strokeStyle = P.bright;
      g.globalAlpha = 0.8;
      g.lineWidth = 0.6;
      g.stroke();
      g.restore();
    });
  };

  // 涟漪：低频脉冲向外扩散的同心圆，响应整段响度。
  Phosphor.prototype.drawRipples = function (g, w, h, P, levels, timeData) {
    const lv = levels || [];
    let bass = 0;
    for (let i = 0; i < 6 && i < lv.length; i++) bass += lv[i] || 0;
    bass = Math.min(1, bass / 6 / 255 * 1.8);
    this.ripplePhase = (this.ripplePhase || 0) + 0.014 + bass * 0.028;
    // 左右各一个波源，避免整幅涟漪的中心被封面挡住。
    const cy = h / 2;
    const maxR = Math.max(26, Math.min(w * 0.2, h * 0.5));
    const centers = [w * 0.16, w * 0.84];
    g.save();
    centers.forEach(function (cx, ci) {
      for (let k = 0; k < 7; k++) {
        const p = (this.ripplePhase + k / 7 + ci * 0.12) % 1;
        const r = maxR * p;
        g.globalAlpha = (1 - p) * (0.32 + bass * 0.6);
        g.strokeStyle = k % 2 ? P.bright : P.main;
        g.lineWidth = 1 + (1 - p) * 2.5;
        g.beginPath(); g.arc(cx, cy, Math.max(2, r), 0, Math.PI * 2); g.stroke();
      }
    }, this);
    g.globalAlpha = 0.25 + bass * 0.5;
    g.fillStyle = P.main;
    centers.forEach(function (cx) {
      g.beginPath(); g.arc(cx, cy, maxR * 0.06 + bass * 10, 0, Math.PI * 2); g.fill();
    });
    g.restore();
  };

  Phosphor.prototype.drawRadar = function (g, w, h, P, levels) {
    const cx = w / 2, cy = h / 2, R = Math.min(w, h) * 0.98;
    const lv = levels || [];
    g.save();
    g.translate(cx, cy);
    g.strokeStyle = P.dim;
    for (let k = 1; k <= 4; k++) {
      g.beginPath(); g.arc(0, 0, R * k / 4, 0, Math.PI * 2); g.stroke();
    }
    g.beginPath();
    g.moveTo(-R, 0); g.lineTo(R, 0); g.moveTo(0, -R); g.lineTo(0, R);
    g.stroke();
    g.restore();

    const n = 48;
    const vals = this.bands(n, levels);
    g.save();
    g.translate(cx, cy);
    for (let i = 0; i < n; i++) {
      const a = -Math.PI / 2 + i / n * Math.PI * 2;
      const v = Math.max(0.03, vals[i]);
      const len = R * (0.16 + v * 0.8);
      g.strokeStyle = v > 0.5 ? P.bright : P.main;
      g.globalAlpha = 0.5 + v * 0.5;
      g.lineWidth = Math.max(2, R * 0.03);
      g.beginPath();
      g.moveTo(Math.cos(a) * R * 0.08, Math.sin(a) * R * 0.08);
      g.lineTo(Math.cos(a) * len, Math.sin(a) * len);
      g.stroke();
    }
    // 扫描线
    this.sweep = ((this.sweep || 0) + 1) % 360;
    g.globalAlpha = 0.18;
    g.fillStyle = P.main;
    g.beginPath();
    g.moveTo(0, 0);
    g.arc(0, 0, R, (this.sweep - 8) * Math.PI / 180, this.sweep * Math.PI / 180);
    g.closePath();
    g.fill();
    g.restore();
  };

  /* ── Sand：克拉尼沙盘（v2.3.7）────────────────────────
     真实沙盘（Chladni plate / cymatics）的二维近似：
     方形板以某个频率驱动，板面驻波位移
         Z = cos(mπx)·cos(nπy) − cos(nπx)·cos(mπy)
     波腹振动最猛，沙粒被抖离波腹，最后停在几乎不动的节线（nodal line）上，
     图样随驱动频率变化：低频 m,n 小 → 十字 / 蝶形这类简单图形，
     高频 → 细密网格。频谱质心决定 m,n，总能量决定沙粒跳多高、成线多快。

     每粒沙独立记账：板内坐标 (u,v)、离板高度 h、水平/垂直速度。
     空中只受重力与气流，落地后才被节线「吸」过去——先跳、后成线，
     和真沙盘一个节奏。 */
  function Sand(el, n) {
    this.el = el;
    this.n = n;
    this.style = 'sand';
    this.palette = VIZ_PALETTES.amber;
    this.playing = false;
    this.fake = false;
    this.raf = 0;
    this.w = 0; this.h = 0;
    this.t = 0; this.last = 0;
    this.energy = 0; this.energyPrev = 0; this.impulse = 0;
    this.mode = { m: 3, n: 4 };
    this.candidateMode = null;
    this.modeHold = 0;
    this.modeClock = 0;
    this.grains = [];
    this.fw = 96; this.fh = 96;
    const cell = this.fw * this.fh;
    this.field = new Float32Array(cell);
    this.gx = new Float32Array(cell);
    this.gy = new Float32Array(cell);
    this.fieldPeak = 1;
    el.hidden = true;
    el.className = el.className.replace(/\s*viz-(bars|mirror|dots|bands3|neon|glow|sand|scope|led|waterfall|radar|vu|lissajous|ripples|speaker|webgl|wspark|wwater|worb|wfog|wbloomsel|wbloom|wlinks)/g, '') + ' viz-sand';
    const cv = document.createElement('canvas');
    cv.className = 'viz-canvas';
    el.innerHTML = '';
    el.appendChild(cv);
    this.cv = cv;
    this.g = cv.getContext('2d');
    this.resize();
    const self = this;
    if (global.ResizeObserver) {
      this.ro = new ResizeObserver(function () { self.resize(); });
      this.ro.observe(el);
    }
  }

  Sand.prototype.resize = function () {
    const r = this.el.getBoundingClientRect();
    const dpr = Math.min(2, global.devicePixelRatio || 1);
    const w = Math.max(80, Math.round(r.width || 240));
    const h = Math.max(60, Math.round(r.height || 160));
    this.w = w; this.h = h; this.dpr = dpr;
    this.cv.width = Math.round(w * dpr);
    this.cv.height = Math.round(h * dpr);
    this.g.setTransform(dpr, 0, 0, dpr, 0, 0);
    const side = Math.max(60, Math.min(w, h) - Math.min(w, h) * 0.06);
    this.ps = side;
    // 宽舞台上把沙盘略偏右，左边留给曲名/歌手，避免长标题压在沙纹上
    this.px = w > 620 ? (w - side) * 0.66 : (w - side) / 2;
    this.py = (h - side) / 2;
    const want = Math.max(2200, Math.min(12000, Math.round(side * side / 16)));
    this.seed(want);
    this.buildField();
    if (!this.playing) {
      this.settle(160);
      this.render();
    }
  };

  // 铺沙：六成先落在节线附近，四成随机撒（真沙盘第一次起振往往已经有旧纹）
  Sand.prototype.seed = function (want) {
    const list = this.grains;
    while (list.length > want) list.pop();
    while (list.length < want) {
      let u = Math.random(), v = Math.random();
      // 六成沙先落在节线附近，剩下四成随机撒：暂停时也有像样的沙纹，
      // 不是一盘均匀的噪点。等真实音频来了再重新分布。
      if (list.length % 10 < 6) {
        for (let k = 0; k < 36; k++) {
          u = Math.random(); v = Math.random();
          if (this.sampleField(u, v) < 0.06) break;
        }
      }
      list.push({
        u: u, v: v, h: 0, vh: 0, vu: 0, vv: 0,
        w: 0.7 + Math.random() * 0.9,
        ph: Math.random() * 6.283
      });
    }
  };

  // 暂停/刚创建时先让沙在节线上落定，避免第一眼是一盘随机噪点
  Sand.prototype.settle = function (steps) {
    const keep = this.energy;
    this.energy = 0.05;
    for (let i = 0; i < (steps || 80); i++) this.step(0.02);
    this.energy = keep;
  };

  /* 驻波场 + 梯度：重建一次给几千粒沙查表，只在模式变化时重算。
     单一模态才对应「一个驱动频率下的真实沙盘」；叠加多组模态会得到
     现实中不存在的合成节线，所以这里只保留一组 (m,n)。 */
  Sand.prototype.buildField = function () {
    const fw = this.fw, fh = this.fh, f = this.field, PI = Math.PI;
    const m = this.mode.m, n = this.mode.n;
    let peak = 0.0001;
    for (let j = 0; j < fh; j++) {
      const y = (j + 0.5) / fh;
      for (let i = 0; i < fw; i++) {
        const x = (i + 0.5) / fw;
        const z = Math.cos(m * PI * x) * Math.cos(n * PI * y) -
                  Math.cos(n * PI * x) * Math.cos(m * PI * y);
        const a = Math.abs(z);
        f[j * fw + i] = a;
        if (a > peak) peak = a;
      }
    }
    this.fieldPeak = peak;
    for (let j = 0; j < fh; j++) {
      for (let i = 0; i < fw; i++) {
        const idx = j * fw + i;
        const im = i > 0 ? idx - 1 : idx, ip = i < fw - 1 ? idx + 1 : idx;
        const jm = j > 0 ? idx - fw : idx, jp = j < fh - 1 ? idx + fw : idx;
        this.gx[idx] = (f[ip] - f[im]) * fw * 0.5 / peak;
        this.gy[idx] = (f[jp] - f[jm]) * fh * 0.5 / peak;
        f[idx] = f[idx] / peak;
      }
    }
  };

  Sand.prototype.sampleField = function (u, v) {
    const fw = this.fw, fh = this.fh;
    const x = Math.max(0, Math.min(0.99999, u)) * fw - 0.5;
    const y = Math.max(0, Math.min(0.99999, v)) * fh - 0.5;
    const i0 = Math.max(0, Math.floor(x)), j0 = Math.max(0, Math.floor(y));
    const i1 = Math.min(fw - 1, i0 + 1), j1 = Math.min(fh - 1, j0 + 1);
    const tx = Math.max(0, x - i0), ty = Math.max(0, y - j0);
    const a = j0 * fw + i0, b = j0 * fw + i1, c = j1 * fw + i0, d = j1 * fw + i1;
    const top = this.field[a] * (1 - tx) + this.field[b] * tx;
    const bot = this.field[c] * (1 - tx) + this.field[d] * tx;
    return top * (1 - ty) + bot * ty;
  };

  Sand.prototype.gradAt = function (u, v) {
    const fw = this.fw, fh = this.fh;
    const i = Math.max(0, Math.min(fw - 1, Math.round(u * fw - 0.5)));
    const j = Math.max(0, Math.min(fh - 1, Math.round(v * fh - 0.5)));
    const idx = j * fw + i;
    return { x: this.gx[idx], y: this.gy[idx] };
  };

  /* 频谱质心 → 模态号。查表比「m=k, n=k+1」更像真实沙盘：
     不同频段能量落到不同 (m,n)，图形有十字、蝶形、网格、花瓣等变化，
     而不是永远沿对角线一族。表按频率大致从低到高排列。 */
  const SAND_MODES = [
    { m: 2, n: 3 }, { m: 1, n: 4 }, { m: 3, n: 4 }, { m: 2, n: 5 },
    { m: 4, n: 5 }, { m: 1, n: 6 }, { m: 3, n: 6 }, { m: 5, n: 6 },
    { m: 2, n: 7 }, { m: 4, n: 7 }, { m: 6, n: 7 }, { m: 3, n: 8 },
    { m: 5, n: 8 }, { m: 7, n: 8 }, { m: 4, n: 9 }, { m: 6, n: 9 },
    { m: 5, n: 10 }, { m: 7, n: 10 }
  ];

  Sand.prototype.pickMode = function (levels) {
    const lv = levels || [];
    const N = lv.length;
    if (!N) return;
    let total = 0, wsum = 0, low = 0, mid = 0, high = 0;
    for (let i = 0; i < N; i++) {
      const w = lv[i];
      total += w; wsum += w * i;
      if (i < N * 0.20) low += w;
      else if (i < N * 0.64) mid += w;
      else high += w;
    }
    if (total < 0.02) return;
    const cen = wsum / total / (N - 1);       // 0（低频）→ 1（高频）
    const tilt = (high - low) / total;        // 偏亮 / 偏闷
    // 质心决定主档位，亮度偏差最多再挪一格：同一首歌不会来回跳图，
    // 换一首歌（配器、人声亮度不同）就会换一组节线。
    let idx = Math.round(Math.pow(cen, 0.72) * (SAND_MODES.length - 1) + tilt * 1.6);
    idx = Math.max(0, Math.min(SAND_MODES.length - 1, idx));
    const next = SAND_MODES[idx];
    if (next.m === this.mode.m && next.n === this.mode.n) {
      this.candidateMode = null;
      return;
    }
    if (!this.candidateMode || this.candidateMode.m !== next.m || this.candidateMode.n !== next.n) {
      this.candidateMode = next;
      this.candidateTicks = 1;
      return;
    }
    this.candidateTicks++;
    if (this.candidateTicks < 4 || this.modeHold < 2.2) return;
    this.mode = { m: next.m, n: next.n };
    this.modeHold = 0;
    this.candidateMode = null;
    this.candidateTicks = 0;
    this.buildField();
  };

  Sand.prototype.step = function (dt) {
    dt = Math.max(0.001, Math.min(0.05, dt));
    const e = Math.max(0, Math.min(1, this.energy));
    const G = 2.6;             // 重力（归一化板高/秒²）
    const margin = 0.012;
    for (let k = 0; k < this.grains.length; k++) {
      const p = this.grains[k];
      const f = this.sampleField(p.u, p.v);
      if (p.h > 0) {
        // 腾空：只受重力，水平速度保持惯性；沙粒真的被「抛」起来
        p.vh -= G * dt;
        p.h += p.vh * dt;
        p.u += p.vu * dt;
        p.v += p.vv * dt;
        if (p.h <= 0) {
          p.h = 0; p.vh = 0;
          p.vu *= 0.35; p.vv *= 0.35;
        }
      } else {
        // 贴板：向 |Z| 更小的节线方向滑；波腹处振动强，会把沙抛起来
        const gd = this.gradAt(p.u, p.v);
        const gn = Math.hypot(gd.x, gd.y) + 1e-6;
        const pull = (0.25 + f * 1.15) * (0.35 + e * 0.65);
        p.vu += (-gd.x / gn) * pull * dt;
        p.vv += (-gd.y / gn) * pull * dt;
        const jitter = (0.12 + f * 0.85) * (0.20 + e * 0.80);
        p.vu += (Math.random() - 0.5) * jitter * dt;
        p.vv += (Math.random() - 0.5) * jitter * dt;
        // 节线上摩擦极大，沙才会「停成线」，而不是一路滑到板角堆成一坨
        const friction = 4.0 + Math.max(0, 1 - f * 6) * 34;
        const damp = Math.exp(-friction * dt);
        p.vu *= damp; p.vv *= damp;
        const sp = Math.hypot(p.vu, p.vv);
        if (sp > 0.8) { p.vu = p.vu / sp * 0.8; p.vv = p.vv / sp * 0.8; }
        p.u += p.vu * dt;
        p.v += p.vv * dt;
        // 起跳：波腹越强、能量越大、瞬态越猛，跳得越高
        // 板一振，整盘沙都会轻轻跳；波腹处跳得最高，节线上的只是微颤。
        // 这样即使沙已经收成线，也一直有「沙粒被震起来」的动感。
        if (e > 0.06 && Math.random() < ((0.20 + 1.15 * f) * e + this.impulse * 0.8) * dt) {
          p.vh = (0.24 + Math.random() * 0.46) * (0.45 + e * 0.6) * (0.42 + 0.58 * Math.sqrt(f));
          p.h = 0.0001;
          p.vu += (Math.random() - 0.5) * 0.13;
          p.vv += (Math.random() - 0.5) * 0.13;
        }
      }
      if (p.u < margin) { p.u = margin; p.vu = Math.abs(p.vu) * 0.35; }
      else if (p.u > 1 - margin) { p.u = 1 - margin; p.vu = -Math.abs(p.vu) * 0.35; }
      if (p.v < margin) { p.v = margin; p.vv = Math.abs(p.vv) * 0.35; }
      else if (p.v > 1 - margin) { p.v = 1 - margin; p.vv = -Math.abs(p.vv) * 0.35; }
    }
  };

  Sand.prototype.render = function () {
    const g = this.g;
    if (!g || !this.w) return;
    const w = this.w, h = this.h, ps = this.ps, P = this.palette;
    g.clearRect(0, 0, w, h);

    // 托盘底：四周暗、中央略亮，像一块压实的金属沙盘
    g.fillStyle = 'rgba(5, 6, 8, 0.96)';
    g.fillRect(0, 0, w, h);
    const grd = g.createRadialGradient(w / 2, h / 2, ps * 0.05, w / 2, h / 2, ps * 0.78);
    grd.addColorStop(0, '#211d18');
    grd.addColorStop(0.58, '#171410');
    grd.addColorStop(1, '#0a0a0c');
    g.fillStyle = grd;
    g.fillRect(this.px, this.py, ps, ps);

    // 边框内侧的一圈暗角，让沙盘显得有深度
    const vg = g.createRadialGradient(this.px + ps / 2, this.py + ps / 2, ps * 0.34, this.px + ps / 2, this.py + ps / 2, ps * 0.72);
    vg.addColorStop(0, 'rgba(0,0,0,0)');
    vg.addColorStop(1, 'rgba(0,0,0,0.46)');
    g.fillStyle = vg;
    g.fillRect(this.px, this.py, ps, ps);

    // 边框 + 振动高光
    g.strokeStyle = 'rgba(190, 166, 126, 0.42)';
    g.lineWidth = 1;
    g.strokeRect(this.px + 0.5, this.py + 0.5, ps - 1, ps - 1);
    g.save();
    g.globalAlpha = 0.32 + this.impulse * 0.55;
    g.strokeStyle = P.main;
    g.shadowColor = P.main;
    g.shadowBlur = 10 * (0.4 + this.impulse);
    g.strokeRect(this.px + 1.5, this.py + 1.5, ps - 3, ps - 3);
    g.restore();

    // 贴板沙粒：先在板上铺一层暖沙，再把节线附近提亮。
    // 分层画、不逐粒换 fillStyle，几千粒也不会拖慢 60fps。
    const n = this.grains.length;
    g.fillStyle = 'rgba(205, 184, 146, 0.45)';
    for (let i = 0; i < n; i++) {
      const p = this.grains[i];
      if (p.h > 0) continue;
      const x = this.px + p.u * ps;
      const y = this.py + p.v * ps;
      const s = p.w * 1.35;
      g.fillRect(x - s / 2, y - s / 2, s, s);
    }
    g.fillStyle = 'rgba(255, 236, 196, 0.96)';
    for (let i = 0; i < n; i++) {
      const p = this.grains[i];
      if (p.h > 0) continue;
      const f = this.sampleField(p.u, p.v);
      if (f > 0.085) continue;
      const x = this.px + p.u * ps;
      const y = this.py + p.v * ps;
      const s = p.w * 1.6;
      g.fillRect(x - s / 2, y - s / 2, s, s);
    }

    // 节线最核心的一层：更亮、更细，让沙纹边缘干净
    g.fillStyle = 'rgba(255, 247, 224, 1)';
    for (let i = 0; i < n; i++) {
      const p = this.grains[i];
      if (p.h > 0) continue;
      const f = this.sampleField(p.u, p.v);
      if (f > 0.035) continue;
      const x = this.px + p.u * ps;
      const y = this.py + p.v * ps;
      const s = p.w * 1.25;
      g.fillRect(x - s / 2, y - s / 2, s, s);
    }

    // 腾空沙粒：影子留在板上，本体按 h 抬高、放大，跳起来的高度一眼可见
    for (let i = 0; i < n; i++) {
      const p = this.grains[i];
      if (p.h <= 0) continue;
      const x = this.px + p.u * ps;
      const y = this.py + p.v * ps;
      const lift = p.h * ps;
      const air = Math.min(1, p.h * 14);
      g.fillStyle = 'rgba(0, 0, 0, 0.26)';
      g.fillRect(x - 1, y - 1, 2, 2);
      const sz = 1.3 + air * 2.1;
      g.fillStyle = air > 0.55 ? 'rgba(255, 244, 214, 0.98)' : 'rgba(255, 224, 176, 0.9)';
      g.fillRect(x - sz / 2, y - lift - sz / 2, sz, sz);
    }

    // 起振的一瞬：整盘泛一层光
    if (this.impulse > 0.02) {
      g.save();
      g.globalAlpha = this.impulse * 0.14;
      g.fillStyle = P.main;
      g.fillRect(this.px, this.py, ps, ps);
      g.restore();
    }
  };

  Sand.prototype.draw = function (levels) {
    const now = performance.now();
    const dt = this.last ? (now - this.last) / 1000 : 0.016;
    this.last = now;
    this.t += dt;
    const lv = levels || [];
    let peak = 0, sum = 0;
    for (let i = 0; i < lv.length; i++) { if (lv[i] > peak) peak = lv[i]; sum += lv[i]; }
    const target = Math.min(1, peak * 0.25 + (sum / Math.max(1, lv.length)) * 1.8);
    this.energyPrev = this.energy;
    // 起振快、收得快：沙盘对瞬态最敏感
    this.energy += (target - this.energy) * (target > this.energy ? 0.35 : 0.12);
    const rise = this.energy - this.energyPrev;
    if (rise > 0.035) this.impulse = Math.min(1, this.impulse + rise * 1.6);
    this.impulse *= Math.pow(0.86, dt * 60);

    this.modeHold += dt;
    this.modeClock += dt;
    if (this.modeClock > 0.28) { this.modeClock = 0; this.pickMode(lv); }
    this.step(dt);
    this.render();
  };

  Sand.prototype.setStyle = function (style) { this.style = 'sand'; };
  Sand.prototype.setColor = function (name) {
    this.palette = VIZ_PALETTES[name] || VIZ_PALETTES.amber;
    if (!this.playing) this.render();
  };
  Sand.prototype.setVisible = function (v) {
    this.el.hidden = !v;
    if (!v) this.restartIdle();
    else if (!this.playing) this.restartIdle();
  };
  Sand.prototype.setPlaying = function (p) {
    this.playing = !!p;
    if (!this.playing) { this.restartIdle(); return; }
    // 播放开始：停掉待机呼吸，交给「真动画」的那一条 rAF
    if (this.raf) { cancelAnimationFrame(this.raf); this.raf = 0; }
    if (this.fake) this.startFake();
  };
  Sand.prototype.setFake = function (f) {
    this.fake = !!f;
    if (this.fake && this.playing) this.startFake();
  };
  Sand.prototype.clear = function () {
    this.last = 0;
    this.restartIdle();
  };
  // 暂停时也慢慢晃一下：别变成一块死板的饼
  Sand.prototype.restartIdle = function () {
    if (this.playing || this.fake || this.el.hidden) return;
    if (this.raf) { cancelAnimationFrame(this.raf); this.raf = 0; }
    const self = this;
    const loop = function (t) {
      if (self.playing || self.fake || self.el.hidden) { self.raf = 0; return; }
      self.raf = requestAnimationFrame(loop);
      if (t - (self.lastIdle || 0) < 220) return;
      self.lastIdle = t;
      self.energy *= 0.55;
      self.step(0.02);
      self.render();
    };
    this.raf = requestAnimationFrame(loop);
  };
  Sand.prototype.startFake = function () {
    const self = this;
    if (this.raf) { cancelAnimationFrame(this.raf); this.raf = 0; }
    const loop = function (t) {
      if (!self.fake || !self.playing || self.el.hidden) { self.raf = 0; return; }
      self.raf = requestAnimationFrame(loop);
      const ph = t / 1000;
      const lv = new Array(self.n);
      const burst = 0.5 + 0.5 * Math.sin(ph * 1.6);
      for (let i = 0; i < self.n; i++) {
        lv[i] = 0.03 + 0.42 * Math.abs(Math.sin(ph * 2.6 + i * 0.29)) * (0.35 + 0.65 * burst);
        if (i < 8) lv[i] *= 1.35;
      }
      self.draw(lv);
    };
    this.raf = requestAnimationFrame(loop);
  };

  function Spectrum(player) {
    this.player = player;
    this.levels = new Array(VIZ_N).fill(0);
    this.bars = [];
    this.playing = false;
    this.mode = 'fake'; // fake | real
    this.raf = 0;
    this.silent = 0;
    this.ctx = null;
    this.analyser = null;
    this.data = null;
    this.anEl = null;
    this.slots = null;
    this.beatEnv = 0;      // 合成节拍包络：kick / snare / hat 的最大值
    this.kickEnv = 0;      // 底鼓 onset，给低频和中低频冲击
    this.snareEnv = 0;     // 军鼓 / 拍手 onset
    this.hatEnv = 0;       // 踩镲 / 高频瞬态 onset
    this.punch = 0;        // 更慢的整体「泵感」，用来抬场景亮度/尺度
    this.flux = 0;         // 当前最大谱通量，调试和 shader 的瞬态参考
    this.bpm = 0;          // 由 kick 间隔估算出的 BPM，仅作节拍参考
    this.agc = 1;          // 显示频谱的自动增益，避免安静歌看不到起伏
    this.levelAvg = 0;
    this.oAn = null;       // 不做平滑的 onset 分析器
    this.oData = null;
    this.prevSpec = null;
    this._onsetState = null;
    this._lastKick = 0;
    this._beatTimes = [];
    this.lastFrame = 0;
    this.features = { beat: 0, kick: 0, snare: 0, hat: 0, punch: 0, flux: 0, bpm: 0 };
  }

  // 记录容器，切换样式时整组重建（DOM 竖条 ↔ canvas 霓虹不能共用元素）
  Spectrum.prototype.setSlots = function (mainEl, miniEl) {
    this.slots = { main: mainEl, mini: miniEl };
  };

  function classList(value) {
    return String(value || '').split(/\s+/).filter(Boolean);
  }

  /* 所有频谱都从 MPViz 注册表取。插件只拿到容器、频段数和只读上下文，
     分析器、节拍检测、暂停冻结仍由 Spectrum 统一负责。 */
  Spectrum.prototype.build = function (style) {
    if (!this.slots) return null;
    this.bars = [];
    this.pluginId = '';
    const self = this;
    const main = this.slots.main;
    const reg = global.MPViz || null;
    const requested = reg ? reg.resolve(style) : null;
    let plugin = requested;
    let r = null;

    const dispose = function (obj) {
      if (!obj) return;
      try { if (obj.destroy) obj.destroy(); } catch (e) { /* 插件清理失败不阻塞切换 */ }
    };
    const tryMount = function (p) {
      if (!p || !main || typeof p.create !== 'function') return null;
      try {
        const inst = p.create(main, VIZ_N, {
          spectrum: self,
          player: self.player,
          color: self.color || 'amber',
          plugin: p,
          // 插件自己声明的参数（设置页生成控件，值存在 localStorage）
          params: reg.paramValues ? reg.paramValues(p.id) : null
        });
        if (!inst || inst.failed) { dispose(inst); return null; }
        if (!inst.__vizId) inst.__vizId = p.id;
        return inst;
      } catch (e) {
        console.error('[MPViz] 插件 ' + p.id + ' 创建失败', e);
        return null;
      }
    };

    if (main) {
      r = tryMount(plugin);
      // 插件注册表缺失但宇宙渲染器在包里：旧包/漏打包时仍能直接起宇宙星海。
      if (!r && !reg && style === 'cosmos' && global.MPCosmos && global.MPCosmos.Cosmos) {
        try {
          r = new global.MPCosmos.Cosmos(main, VIZ_N);
          plugin = { id: 'cosmos', stageClass: 'viz-cosmos-on' };
        } catch (e) { r = null; }
      }
      if (!r) {
        // 插件缺失 / WebGL 初始化失败 / create 抛错：依次回退默认、霓虹、第一个可用插件。
        const tried = Object.create(null);
        if (plugin) tried[plugin.id] = true;
        const fallbacks = [];
        if (reg) {
          const def = reg.resolve('');
          if (def) fallbacks.push(def);
          const neon = reg.get('neon');
          if (neon) fallbacks.push(neon);
          reg.list().forEach(function (p) { fallbacks.push(p); });
        }
        for (let i = 0; i < fallbacks.length && !r; i++) {
          if (tried[fallbacks[i].id]) continue;
          tried[fallbacks[i].id] = true;
          main.innerHTML = '';
          plugin = fallbacks[i];
          r = tryMount(plugin);
        }
      }
      if (r) {
        if (r.setColor) r.setColor(this.color || 'amber');
        this.bars.push(r);
        this.pluginId = plugin ? plugin.id : '';
      } else {
        // 极端的兼容场景：插件文件没打进包或注册表缺失时，至少保留霓虹频谱，
        // 不让整个舞台只剩封面。
        main.innerHTML = '';
        try {
          r = new Neon(main, VIZ_N);
          plugin = { id: 'neon', stageClass: '' };
          this.bars.push(r);
          this.pluginId = 'neon';
        } catch (e) {
          plugin = null;
        }
      }
    }

    if (this.slots.mini) {
      const miniStyle = (plugin && plugin.id === 'bands3') ? 'bands3' : 'bars';
      this.bars.push(new Bars(this.slots.mini, 12, miniStyle));
    }

    const stage = global.document && global.document.getElementById('stage');
    if (stage) {
      // 先摘掉注册表里所有插件的舞台类，避免自定义插件卸载后残留。
      if (reg) {
        reg.list().forEach(function (p) {
          classList(p.stageClass).forEach(function (c) { stage.classList.remove(c); });
        });
      }
      classList(this._stageClass).forEach(function (c) { stage.classList.remove(c); });
      const nextClass = plugin ? plugin.stageClass : '';
      classList(nextClass).forEach(function (c) { stage.classList.add(c); });
      // 封面在 CSS 里固定为右下角小图，不占用频谱中心。
      this._stageClass = nextClass;
    }
    return this.pluginId || null;
  };

  // 设置页改了某个插件的参数：只把它转发给支持 setParam 的渲染器。
  Spectrum.prototype.setParams = function (id, values) {
    this.bars.forEach(function (r) {
      if (!r || typeof r.setParam !== 'function') return;
      if (id && r.__vizId && r.__vizId !== id) return;
      Object.keys(values || {}).forEach(function (k) {
        try { r.setParam(k, values[k]); } catch (e) { /* 单个参数出错不影响其它 */ }
      });
    });
  };

  Spectrum.prototype.setColor = function (name) {
    this.color = name || 'amber';
    this.bars.forEach(function (r) { if (r.setColor) r.setColor(this.color); }, this);
    if (this.playing) this.bars.forEach(function (r) { r.draw(this.levels, this.timeData, this.beatEnv, this.features); }, this);
  };

  Spectrum.prototype.setStyle = function (style) {
    const alive = this.playing;
    // 样式切换会重建 DOM。优先让插件自己释放 rAF / ResizeObserver / WebGL 资源；
    // 老插件没有 destroy 时再做一次兼容清理。
    this.bars.forEach(function (r) {
      try { if (r.destroy) r.destroy(); } catch (e) { /* 插件清理失败不阻塞切换 */ }
      if (r.el) r.el.hidden = true;
      if (r.raf) { cancelAnimationFrame(r.raf); r.raf = 0; }
      if (r.ro) { r.ro.disconnect(); r.ro = null; }
      if (r.setPlaying) r.setPlaying(false);
    });
    if (this.slots && this.slots.main) this.slots.main.innerHTML = '';
    const wanted = style || (global.MPViz ? global.MPViz.defaultId : 'neon');
    const actual = this.build(wanted) || wanted;
    const isAudio = this.player.item ? this.player.item.kind !== 'video' : true;
    this.bars.forEach(function (r) {
      r.setVisible(isAudio);
      r.setPlaying(alive);
      r.draw(this.levels, this.timeData, this.beatEnv, this.features);
    }, this);
    return actual;
  };

  Spectrum.prototype.attach = function (renderer) {
    this.bars.push(renderer);
    return renderer;
  };

  Spectrum.prototype.ensureGraph = function () {
    if (this.analyser) return true;
    const AC = window.AudioContext || window.webkitAudioContext;
    if (!AC) return false;
    try {
      this.ctx = new AC();
      // 有输出设备选择时，分析用上下文也跟着一起走（本身是静音输出，只是保持一致）
      if (window.MPSink && window.MPSink.trackCtx) window.MPSink.trackCtx(this.ctx);
      this.anEl = document.createElement('audio');
      this.anEl.preload = 'auto';
      this.anEl.style.cssText = 'position:absolute;left:-9999px;width:0;height:0;opacity:0;pointer-events:none';
      document.body.appendChild(this.anEl);
      const src = this.ctx.createMediaElementSource(this.anEl);
      const an = this.ctx.createAnalyser();
      an.fftSize = 1024;
      an.smoothingTimeConstant = 0.55;
      const oan = this.ctx.createAnalyser();
      oan.fftSize = 2048;
      oan.smoothingTimeConstant = 0; // onset 必须看原始瞬态，不能等频谱平滑
      const mute = this.ctx.createGain();
      mute.gain.value = 0; // 只取频谱，不出声
      src.connect(an);
      src.connect(oan);
      an.connect(mute);
      mute.connect(this.ctx.destination);
      this.analyser = an;
      this.data = new Uint8Array(an.frequencyBinCount);
      this.ownOAn = oan;
      this.ownOData = new Uint8Array(oan.frequencyBinCount);
      return true;
    } catch (e) {
      this.analyser = null;
      return false;
    }
  };

  Spectrum.prototype.reset = function (item) {
    this.stop();
    this.levelClear();
    this.anElStop();
    // 上一首留下的静默计数/重试状态必须清干净：否则新歌一开播就被判定“没信号”
    this.silent = 0;
    this._anTries = 0;
    if (this._anTimer) { clearTimeout(this._anTimer); this._anTimer = 0; }
    const isAudio = !!(item && item.kind !== 'video');
    this.bars.forEach(function (r) {
      r.setVisible(isAudio);
      r.clear();
      if (r.resetScene) r.resetScene();
      if (r.setFake) r.setFake(false);
    });
  };

  /* 尺寸兜底：全屏里切歌时 #viz 可能刚重排完，canvas 还留着上一首的尺寸，
     画出来是空白或错位。挑几个时间点补 resize，插件不在就跳过。 */
  Spectrum.prototype.kickResize = function () {
    const self = this;
    const once = function () {
      self.bars.forEach(function (r) {
        try { if (r.resize) r.resize(); } catch (e) {}
      });
    };
    if (this._rsTos) this._rsTos.forEach(function (t) { clearTimeout(t); });
    once();
    this._rsTos = [setTimeout(once, 60), setTimeout(once, 260), setTimeout(once, 700)];
  };

  /* 音频上下文唤醒：自动切歌没有用户手势，Safari 会把 resume() 拒掉，
     分析器一直吐 0。绑一次全局手势，用户一碰屏幕就把上下文和频谱拉回来。 */
  Spectrum.prototype.wakeCtx = function () {
    const self = this;
    if (!this._wakeBound) {
      this._wakeBound = true;
      const wake = function () {
        if (!self.ctx) return;
        if (self.ctx.state !== 'running') {
          try { self.ctx.resume(); } catch (e) {}
          return;
        }
        if (!self.playing || !self.player.item) return;
        if (self.mode !== 'real') {
          // 手势回来时重启一次，避免每次点击都重建整条链
          if (now - (self._lastWake || 0) < 800) return;
          self._lastWake = now;
          self.start();
          return;
        }
        if (self.anEl && self.anEl.paused) self.feedAnEl(self.player.item);
      };
      ['pointerdown', 'touchstart', 'keydown'].forEach(function (t) {
        window.addEventListener(t, wake, true);
      });
    }
    if (!this.ctx || this.ctx.state === 'running') return;
    try {
      const p = this.ctx.resume();
      if (p && p.catch) p.catch(function () {});
    } catch (e) {}
  };

  /* 隐藏 audio 取频谱：Safari 16 换源后立刻 play() 常被打断，
     失败就退避重试；重试到底还不行就转装饰动画，绝不留下静止画面。 */
  Spectrum.prototype.feedAnEl = function (item) {
    const self = this;
    const el = this.anEl;
    if (!el || !item || !item.url) return;
    if (this._anTimer) { clearTimeout(this._anTimer); this._anTimer = 0; }
    const target = item.url;
    const seek = Math.max(0, (this.player.el && this.player.el.currentTime) || 0);
    try {
      if (el.getAttribute('src') !== target) {
        el.setAttribute('src', target);
        try { el.load(); } catch (e) {}
      }
      if (seek > 0.5) { try { el.currentTime = seek; } catch (e) {} }
      else { try { el.currentTime = 0; } catch (e) {} }
    } catch (e) {}
    this._anTries = 0;
    const attempt = function () {
      if (!self.playing || self.mode !== 'real') return;
      const onFail = function () {
        self._anTries = (self._anTries || 0) + 1;
        if (self._anTries <= 3 && self.playing) {
          self.wakeCtx();
          self._anTimer = setTimeout(attempt, 350 * self._anTries);
        } else if (self.playing) {
          self.toFake(); // 装饰动画接管，画面继续动
          try { window.__mpMark && window.__mpMark('viz-fallback:analyser-blocked'); } catch (e) {}
        }
      };
      let p;
      try { p = el.play(); } catch (e) { p = null; }
      if (p && p.catch) {
        p.catch(onFail);
      } else {
        setTimeout(function () { if (el.paused) onFail(); }, 450);
      }
    };
    attempt();
  };

  Spectrum.prototype.levelClear = function () {
    this.levels = new Array(VIZ_N).fill(0);
    this.beatEnv = 0;
    this.kickEnv = 0;
    this.snareEnv = 0;
    this.hatEnv = 0;
    this.punch = 0;
    this.flux = 0;
    this.bpm = 0;
    this.agc = 1;
    this.levelAvg = 0;
    this.prevSpec = null;
    this._onsetState = null;
    this._lastKick = 0;
    this._beatTimes = [];
    this.lastFrame = 0;
    this._anChk = 0;
    this.features = { beat: 0, kick: 0, snare: 0, hat: 0, punch: 0, flux: 0, bpm: 0 };
    this.bars.forEach(function (r) { r.clear(); });
  };

  Spectrum.prototype.anElStop = function () {
    if (this.anEl) {
      try { this.anEl.pause(); } catch (e) {}
    }
  };

  Spectrum.prototype.stop = function () {
    this.playing = false;
    if (this.raf) { cancelAnimationFrame(this.raf); this.raf = 0; }
    this.bars.forEach(function (r) { r.setPlaying(false); });
  };

  Spectrum.prototype.pause = function () {
    this.stop();
    this.anElStop();
    this.levelClear();
  };

  Spectrum.prototype.toFake = function () {
    this.mode = 'fake';
    this.anElStop();
    this.levelClear();
    this.bars.forEach(function (r) {
      if (r.setFake) r.setFake(true);
      r.setPlaying(true);
    });
    // 装饰模式同样要有帧驱动，否则插件停在最后一帧，看起来就是“频谱坏了”
    if (this.playing && !this.raf) this.loop();
  };

  Spectrum.prototype.start = function () {
    const item = this.player.item;
    if (this.raf) { cancelAnimationFrame(this.raf); this.raf = 0; }
    if (!item) {
      // 自动切歌时 item 还没挂上：短延时补一次，别让整条动画链断掉
      this.playing = true;
      const self = this;
      this._lateTries = (this._lateTries || 0) + 1;
      if (this._lateTries <= 3) {
        setTimeout(function () { if (self.playing) self.start(); }, 200);
      }
      return;
    }
    if (item.kind === 'video') { this.playing = false; return; }
    this.playing = true;
    this._lateTries = 0;

    // 走了音效链就有现成的分析器：同一份声音，不再另开一路隐藏播放
    if (this.player.fxActive && this.player.fx) {
      this.player.resumeFX();
      this.anElStop();
      this.mode = 'real';
      this.analyser = this.player.fx.an;
      this.data = this.player.fx.data;
      this.oAn = this.player.fx.oAn;
      this.oData = this.player.fx.oData;
      this.bars.forEach(function (r) { if (r.setFake) r.setFake(false); r.setPlaying(true); r.setVisible(true); });
      this.silent = 0;
      this.kickResize();
      this.loop();
      return;
    }

    if (canAnalyze(item.url) && this.ensureGraph()) {
      this.mode = 'real';
      this.oAn = this.ownOAn;
      this.oData = this.ownOData;
      this.bars.forEach(function (r) {
        if (r.setFake) r.setFake(false);
        r.setPlaying(true);
        r.setVisible(true);
      });
      this.silent = 0;
      this.kickResize();
      this.wakeCtx();
      this.feedAnEl(item);
      this.loop();
      return;
    }
    // 跨域 / 无 WebAudio：装饰动画，节奏仍跟播放状态走
    this.mode = 'fake';
    try { window.__mpMark && window.__mpMark('viz-fallback:no-analyser'); } catch (e) {}
    this.bars.forEach(function (r) {
      if (r.setFake) r.setFake(true);
      r.setPlaying(true);
      r.setVisible(true);
    });
    this.kickResize();
    this.loop();
  };

  /* 多频段 onset：用未平滑的 FFT 算谱通量，分别盯底鼓 / 军鼓 / 踩镲。
     只用一个低频门限会把贝斯、男声也当鼓点；拆成三段后，底鼓负责“落地”，
     军鼓和踩镲负责“碎拍”，视觉上的节奏层次才够。 */
  Spectrum.prototype.readOnset = function (an, data, now, dt) {
    const bins = data.length;
    if (!this.prevSpec || this.prevSpec.length !== bins) {
      this.prevSpec = new Uint8Array(data);
      return;
    }
    const prev = this.prevSpec;
    const sr = (an.context && an.context.sampleRate) || 44100;
    const binHz = sr / Math.max(1, an.fftSize);
    const loBin = function (hz) { return Math.max(1, Math.min(bins - 1, Math.floor(hz / binHz))); };
    const hiBin = function (hz) { return Math.max(2, Math.min(bins, Math.ceil(hz / binHz))); };
    const avg = function (lo, hi) {
      let sum = 0, c = 0;
      for (let i = lo; i < hi; i++) { sum += data[i]; c++; }
      return c ? sum / c / 255 : 0;
    };
    const flux = function (lo, hi) {
      let sum = 0, c = 0;
      for (let i = lo; i < hi; i++) {
        const d = data[i] - prev[i];
        if (d > 0) sum += d;
        c++;
      }
      return c ? sum / c / 255 : 0;
    };
    const kLo = loBin(40), kHi = hiBin(120);
    const sLo = loBin(160), sHi = hiBin(1200);
    const hLo = loBin(1800), hHi = hiBin(9000);
    const kickE = avg(kLo, kHi), kickF = flux(kLo, kHi);
    const snareE = avg(sLo, sHi), snareF = flux(sLo, sHi);
    const hatE = avg(hLo, hHi), hatF = flux(hLo, hHi);

    if (!this._onsetState) {
      this._onsetState = {
        kick: { hist: [], last: 0 },
        snare: { hist: [], last: 0 },
        hat: { hist: [], last: 0 }
      };
    }
    // v2.5：用「近 0.75s 的 flux 中位数」做自适应门槛。
    // 原来的 avg+1.8*dev 在周期性鼓点上会被自己的瞬态抬高门槛，
    // 结果第一下之后几乎不再触发——120BPM 测试里 5 秒只出 1 个 kick。
    const trig = function (st, f, e, floor, refractory, gate) {
      if (!st.hist) st.hist = [];
      const hist = st.hist;
      const sorted = hist.slice().sort(function (a, b) { return a - b; });
      const med = sorted.length ? sorted[Math.floor(sorted.length / 2)] : 0;
      const base = Math.max(0.012, med * 1.25) + 0.010;
      const hit = f > base && e > floor && gate !== false && now - st.last > refractory;
      hist.push(f);
      if (hist.length > 46) hist.shift();   // 60fps 下约 0.75s
      st.base = base; st.f = f; st.e = e;
      if (!hit) return 0;
      st.last = now;
      return Math.min(1, 0.65 + (f - base) * 4.0);
    };
    // 频段互斥：底鼓必须比军鼓/踩镲的低频泄漏更强；军鼓也必须压过底鼓。
    // 否则 220Hz 的军鼓会把 160Hz 以下一起抬起来，kick 被误判成 4Hz。
    const kick = trig(this._onsetState.kick, kickF, kickE, 0.045, 140, kickE > snareE * 1.0 && kickE > hatE * 0.8);
    const snare = trig(this._onsetState.snare, snareF, snareE, 0.035, 100, snareE > kickE * 0.55);
    const hat = trig(this._onsetState.hat, hatF, hatE, 0.012, 80, hatE > snareE * 0.25);

    this.prevSpec.set(data);
    this.kickEnv = Math.max(this.kickEnv * Math.exp(-dt * 9.0), kick);
    this.snareEnv = Math.max(this.snareEnv * Math.exp(-dt * 15.0), snare);
    this.hatEnv = Math.max(this.hatEnv * Math.exp(-dt * 22.0), hat);
    this.punch = Math.max(
      this.punch * Math.exp(-dt * 5.2),
      kick * 0.95,
      snare * 0.58,
      hat * 0.22
    );
    this.beatEnv = Math.max(this.kickEnv, this.snareEnv * 0.65, this.hatEnv * 0.35);
    this.flux = Math.max(this.flux * Math.exp(-dt * 14.0), kickF, snareF, hatF);

    if (kick > 0.6 && kickE > snareE * 0.9) {
      if (this._lastKick && now - this._lastKick > 240 && now - this._lastKick < 1400) {
        this._beatTimes.push(now - this._lastKick);
        if (this._beatTimes.length > 8) this._beatTimes.shift();
        const sorted = this._beatTimes.slice().sort(function (a, b) { return a - b; });
        const med = sorted[Math.floor(sorted.length / 2)];
        if (med) this.bpm = Math.max(40, Math.min(210, Math.round(60000 / med)));
      }
      this._lastKick = now;
    }
  };


  Spectrum.prototype.loop = function () {
    const self = this;
    const step = function () {
      if (!self.playing) { self.raf = 0; return; }
      self.raf = requestAnimationFrame(step);
      const now = performance.now();
      const dt = self.lastFrame ? Math.min(0.10, (now - self.lastFrame) / 1000) : 0.016;
      self.lastFrame = now;
      /* 装饰模式（跨域音源 / 分析器起不来 / 一直拿不到数据）也每帧驱动插件。
         以前这里直接 return，rAF 链一断画面就凝固——切歌后“频谱坏了”就是这么来的。 */
      if (self.mode !== 'real') {
        if (!self.levels || self.levels.length !== VIZ_N) self.levels = new Array(VIZ_N).fill(0);
        if (!self.timeData || self.timeData.length !== 1024) self.timeData = new Uint8Array(1024);
        const t0 = now / 1000;
        for (let i = 0; i < VIZ_N; i++) {
          const ph = t0 * 1.15 + i * 0.42;
          self.levels[i] = 0.10 + 0.085 * Math.abs(Math.sin(ph)) + 0.045 * Math.abs(Math.sin(ph * 2.3 + i * 0.7));
        }
        for (let i = 0; i < 1024; i++) {
          self.timeData[i] = 128 + Math.round(26 * Math.sin(t0 * 2 + i * 0.05));
        }
        self.bars.forEach(function (r) {
          r.draw(self.levels, self.timeData, 0.12, self.features);
        });
        return;
      }
      const an = self.analyser;
      if (!an || !self.data) return;
      // 隐藏音轨被系统悄悄暂停（Safari 常见）时，定期把它拉回来
      if (++self._anChk > 90) {
        self._anChk = 0;
        if (self.anEl && self.anEl.paused && self.player.el && !self.player.el.paused) {
          self.feedAnEl(self.player.item);
        }
      }
      an.getByteFrequencyData(self.data);
      if (!self.timeData || self.timeData.length !== an.fftSize) self.timeData = new Uint8Array(an.fftSize);
      an.getByteTimeDomainData(self.timeData);
      if (self.oAn && self.oData && self.oData.length === self.oAn.frequencyBinCount) {
        self.oAn.getByteFrequencyData(self.oData);
        self.readOnset(self.oAn, self.oData, now, dt);
      }
      const bins = self.data.length;
      // 对数频带：48 格覆盖 20Hz–约 12kHz，而不是把绝大多数格子浪费在没能量的高频
      const fMax = Math.max(8, Math.min(bins - 1, Math.round(bins * 0.55)));
      let peak = 0;
      let rawAvg = 0;
      const raw = new Array(VIZ_N);
      for (let i = 0; i < VIZ_N; i++) {
        // 1.5 次幂：低频带窄、高频带宽，既不会几十格挤在 bin1，也不会丢掉高频
        const lo = Math.floor(fMax * Math.pow(i / VIZ_N, 1.5));
        const hi = Math.max(lo + 1, Math.floor(fMax * Math.pow((i + 1) / VIZ_N, 1.5)));
        let sum = 0, c = 0;
        for (let j = lo; j < hi; j++) { sum += self.data[j]; c++; }
        let v = c ? sum / c / 255 : 0;
        // 1.05 次幂保留强弱对比；0.8 会把安静频带抬平，看起来就“不够炸”
        v = Math.pow(v, 1.05);
        if (v > peak) peak = v;
        raw[i] = v;
        rawAvg += v;
      }
      rawAvg /= VIZ_N;
      // 自动增益按约 1 秒的慢平均走，安静段落有起伏，响的段落不糊成一片
      self.levelAvg = self.levelAvg ? self.levelAvg * 0.93 + rawAvg * 0.07 : rawAvg;
      const targetGain = 0.50 / Math.max(0.055, self.levelAvg);
      self.agc = self.agc ? self.agc * 0.90 + targetGain * 0.10 : targetGain;
      self.agc = Math.max(0.65, Math.min(3.0, self.agc));
      for (let i = 0; i < VIZ_N; i++) {
        const v = Math.min(1, raw[i] * self.agc);
        const prev = self.levels[i];
        self.levels[i] = v > prev ? v : prev * 0.84; // 起音立即冲高，回落更快
      }
      self.features.beat = self.beatEnv;
      self.features.kick = self.kickEnv;
      self.features.snare = self.snareEnv;
      self.features.hat = self.hatEnv;
      self.features.punch = self.punch;
      self.features.flux = self.flux;
      self.features.bpm = self.bpm;
      self.bars.forEach(function (r) {
        r.draw(self.levels, self.timeData, self.beatEnv, self.features);
      });
      // 连续 5 秒完全没有信号（多半是解码拿不到数据），退回装饰动画
      if (peak < 0.004) {
        if (++self.silent > 300) self.toFake();
      } else {
        self.silent = 0;
      }
    };
    step();
  };


  /* ── 音效链（v1.9.0）───────────────────────────────
     主干：<video> → 低架 → 中峰 → 高架 → 干/湿分路 → 输出
     湿路由卷积混响（程序生成脉冲响应，不下载任何采样）构成，
     KTV 另加一级短延迟回声，就是包厢里那种「拖尾」。

     只在「同一实例的曲库流」上启用：跨域直连（含回源 302 到对端）如果被
     塞进 WebAudio，CORS 不通过会静音，那才是真的没声音——所以这种情况退回
     直连播放，用隐藏 <audio> 取频谱的老办法。 */
  const canFX = function (item) {
    if (!item || item.peer) return false;      // 对端条目走 302/中转，可能是跨域
    if (!canAnalyze(item.url)) return false;   // blob: 与同源
    return true;
  };

  const SPACES = {
    off: null,
    room: { dur: 0.55, wet: 0.16, pre: 0.008, damp: 7200, mix: 1 },
    ktv: { dur: 1.6, wet: 0.28, pre: 0.018, damp: 5600, mix: 1, echo: { time: 0.13, fb: 0.2, gain: 0.16 } },
    hall: { dur: 2.4, wet: 0.32, pre: 0.022, damp: 4600, mix: 1 },
    mall: { dur: 1.1, wet: 0.2, pre: 0.012, damp: 8200, mix: 1 },
    square: { dur: 3.4, wet: 0.36, pre: 0.030, damp: 3600, mix: 1 },
    stadium: { dur: 4.4, wet: 0.4, pre: 0.042, damp: 3000, mix: 1 }
  };

  // makeIR 造一段「噪声 × 指数衰减」的立体声脉冲响应。左右声道各用一份噪声，
  // 混响才有宽度；前 30ms 加几处早期反射，听起来像有墙。
  function makeIR(ctx, preset) {
    const rate = ctx.sampleRate;
    const len = Math.max(1, Math.floor(preset.dur * rate));
    const buf = ctx.createBuffer(2, len, rate);
    for (let ch = 0; ch < 2; ch++) {
      const d = buf.getChannelData(ch);
      let seed = ch ? 0x9e3779b9 : 0x85ebca6b;
      const rnd = function () { // 固定种子的 LCG：每次生成同一间房，听感稳定
        seed = (seed * 1664525 + 1013904223) >>> 0;
        return seed / 4294967296 * 2 - 1;
      };
      for (let i = 0; i < len; i++) {
        const t = i / len;
        d[i] = rnd() * Math.pow(1 - t, 2.2);
      }
      const taps = [[0.011, 0.5], [0.019, -0.35], [0.027, 0.28]];
      for (const tap of taps) {
        const idx = Math.floor(tap[0] * rate);
        if (idx < len) d[idx] += tap[1];
      }
    }
    return buf;
  }

  Player.prototype.wantFX = function () {
    const o = this.fxOpts || {};
    return !!(this.eq.low || this.eq.mid || this.eq.high) || this.space !== 'off' ||
      this._volume > 1 || o.loudness || o.comp || o.gate || (o.exciter > 0) || (o.widen > 0);
  };

  // ── 按需音效链 ──────────────────────────────────
  //  EQ → 可旁路多段压缩 → 激励器 → 噪声门 → 立体声拓宽 → 混响 → 响度归一化
  //  → 用户增益(0–500%) → 限制器 → 输出
  //
  // latencyHint=playback 优先保证连续播放；不指定 sampleRate，跟随输出设备，
  // 避免 44.1kHz 源被强制转成 48kHz 后又随设备重采样。upsample 只控制激励器
  // 的 4× 谐波过采样，不再改变整条播放链的采样率。
  Player.prototype.ensureFX = function (item) {
    const AC = window.AudioContext || window.webkitAudioContext;
    item = item || this.item;
    if (!AC || !canFX(item)) return false;
    if (this.fx) return true;
    try {
      const ctx = new AC({ latencyHint: 'playback' });
      // 开启音效后声音从 AudioContext 出去，输出设备必须设在 context 上
      if (window.MPSink && window.MPSink.trackCtx) window.MPSink.trackCtx(ctx);
      const up = !!this.fxOpts.upsample;
      // v3.4.5：这里只搭链、不碰播放元素。跨域音源一旦被 createMediaElementSource
      // 接管就会被浏览器永久静音——进度条照走、一点声音没有，而且不可撤销。
      // 元素在 attachFX 时才接进来，而且只接同源地址。
      const src = ctx.createGain();
      src.gain.value = 1;
      const elGain = ctx.createGain();
      elGain.gain.value = 1;

      // 1) EQ（沿用 v1.9.0 的三段）
      const low = ctx.createBiquadFilter();
      low.type = 'lowshelf'; low.frequency.value = 220;
      const mid = ctx.createBiquadFilter();
      mid.type = 'peaking'; mid.frequency.value = 1100; mid.Q.value = 0.9;
      const high = ctx.createBiquadFilter();
      high.type = 'highshelf'; high.frequency.value = 4200;

      // 2) 多段压缩：低 / 中 / 高三条并联，各自压缩后再求和
      const lp = ctx.createBiquadFilter(); lp.type = 'lowpass'; lp.frequency.value = 250; lp.Q.value = 0.7;
      const hp1 = ctx.createBiquadFilter(); hp1.type = 'highpass'; hp1.frequency.value = 250; hp1.Q.value = 0.7;
      const lp2 = ctx.createBiquadFilter(); lp2.type = 'lowpass'; lp2.frequency.value = 2500; lp2.Q.value = 0.7;
      const hp2 = ctx.createBiquadFilter(); hp2.type = 'highpass'; hp2.frequency.value = 2500; hp2.Q.value = 0.7;
      const band = function (prev, next, makeup) {
        const c = ctx.createDynamicsCompressor();
        c.threshold.value = -30; c.knee.value = 6; c.ratio.value = 2.6;
        c.attack.value = 0.012; c.release.value = 0.32;
        const g = ctx.createGain(); g.gain.value = makeup;
        prev.connect(c); c.connect(g); g.connect(next);
        return { c: c, g: g };
      };
      const bus1 = ctx.createGain();
      const compLow = band(lp, bus1, 1.2);
      hp1.connect(lp2);
      const compMid = band(lp2, bus1, 1.6);
      const compHigh = band(hp2, bus1, 1.28);
      // 关闭压缩时必须走独立干路。仅提高压缩器阈值无法还原分频与补偿增益。
      const compDry = ctx.createGain(); compDry.gain.value = 1;
      const compWet = ctx.createGain(); compWet.gain.value = 0;

      // 3) 激励器：抬 5kHz 以上，用 tanh 造谐波，再按强度混回
      const hpX = ctx.createBiquadFilter();
      hpX.type = 'highpass'; hpX.frequency.value = 5200; hpX.Q.value = 0.5;
      const shaper = ctx.createWaveShaper();
      const curve = new Float32Array(1024);
      for (let i = 0; i < curve.length; i++) {
        const x = i * 2 / (curve.length - 1) - 1;
        curve[i] = Math.tanh(x * 2.6) * 0.55 + x * 0.45;
      }
      shaper.curve = curve;
      // 超采样：让谐波生成在 4 倍网格上做，避免折叠回可听频段
      shaper.oversample = up ? '4x' : 'none';
      const xg = ctx.createGain(); xg.gain.value = 0; // applyFx 里按强度设

      const bus2 = ctx.createGain(); // 激励后的汇总点（频谱也从这里取）
      high.connect(compDry); compDry.connect(bus2);
      bus1.connect(compWet); compWet.connect(bus2);
      hpX.connect(shaper); shaper.connect(xg); xg.connect(bus2);

      // 4) 噪声门：极弱信号时轻微下压（-12dB），安静段不再沙沙响
      const gate = ctx.createGain();

      // 5) 立体声拓宽：mid/side，侧信号按强度抬升；0 时完全等价原声
      const wsplit = ctx.createChannelSplitter(2);
      const wmerge = ctx.createChannelMerger(2);
      const gLL = ctx.createGain(), gRL = ctx.createGain();
      const gLR = ctx.createGain(), gRR = ctx.createGain();
      gLL.gain.value = 1; gRR.gain.value = 1; gRL.gain.value = 0; gLR.gain.value = 0;
      wsplit.connect(gLL); gLL.connect(wmerge, 0, 0);
      wsplit.connect(gRL); gRL.connect(wmerge, 0, 1);
      wsplit.connect(gLR); gLR.connect(wmerge, 0, 0);
      wsplit.connect(gRR); gRR.connect(wmerge, 0, 1);

      // 6) 混响（干/湿分路，沿用 v1.9.0 的空间预设）
      const dry = ctx.createGain(); dry.gain.value = 1;
      const wet = ctx.createGain(); wet.gain.value = 0;
      const conv = ctx.createConvolver();
      const mix = ctx.createGain();

      // 7) 响度归一化 + 用户增益 + 限制器（链路最后一级）
      const norm = ctx.createGain();
      const boost = ctx.createGain(); boost.gain.value = 1;
      const lim = ctx.createDynamicsCompressor();
      lim.threshold.value = -2; lim.knee.value = 0; lim.ratio.value = 20;
      lim.attack.value = 0.002; lim.release.value = 0.18;

      const an = ctx.createAnalyser();
      an.fftSize = 2048;
      an.smoothingTimeConstant = 0.55;
      const oAn = ctx.createAnalyser();
      oAn.fftSize = 2048;
      oAn.smoothingTimeConstant = 0; // 瞬态检测专用，不能和显示频谱共用平滑
      const kAn = ctx.createAnalyser();
      kAn.fftSize = 2048;
      const kHp = ctx.createBiquadFilter();
      kHp.type = 'highpass'; kHp.frequency.value = 38; kHp.Q.value = 0.5;
      const kShelf = ctx.createBiquadFilter();
      kShelf.type = 'highshelf'; kShelf.frequency.value = 4000; kShelf.gain.value = 4;

      // 连线
      src.connect(elGain); elGain.connect(low); low.connect(mid); mid.connect(high);
      high.connect(lp); high.connect(hp1); high.connect(hp2); high.connect(hpX);
      bus2.connect(gate); gate.connect(wsplit);
      wmerge.connect(dry); dry.connect(mix);
      wmerge.connect(conv); conv.connect(wet); wet.connect(mix);
      mix.connect(norm); norm.connect(boost); boost.connect(lim); lim.connect(ctx.destination);
      bus2.connect(an);
      bus2.connect(oAn);
      bus2.connect(kHp); kHp.connect(kShelf); kShelf.connect(kAn);

      this.fx = {
        ctx: ctx, src: src, low: low, mid: mid, high: high,
        comp: { low: compLow.c, mid: compMid.c, high: compHigh.c },
        compDry: compDry, compWet: compWet,
        bus1: bus1, bus2: bus2,
        hpX: hpX, shaper: shaper, xg: xg,
        gate: gate, wsplit: wsplit, wmerge: wmerge,
        gLL: gLL, gRL: gRL, gLR: gLR, gRR: gRR,
        dry: dry, wet: wet, conv: conv, mix: mix,
        norm: norm, boost: boost, lim: lim,
        an: an, data: new Uint8Array(an.frequencyBinCount),
        oAn: oAn, oData: new Uint8Array(oAn.frequencyBinCount),
        kAn: kAn, kData: new Float32Array(kAn.fftSize),
        echo: null, space: null, lufsMs: 0,
        loopTimer: 0, upsample: up
      };
      // 老 Safari 会在「来电 / 切换输出设备 / 页面进后台」时把 ctx 打成
      // suspended / interrupted。此时元素还挂在链上就等于静音，所以状态一变
      // 非 running 就把元素摘出来直通，恢复了再挂回去。
      const self = this;
      try {
        ctx.onstatechange = function () {
          if (ctx.state === 'running') {
            if (self.fxDead) {
              self.fxDead = false;
              if (self.item && canFX(self.item)) self.attachFX(self.el);
            }
            return;
          }
          if (self.el && self.el.__mpSrc) {
            try { self.el.__mpSrc.disconnect(); } catch (e) {}
            self.fxDead = true;
            try { self.emit('fxoff', ctx.state); } catch (e) {}
          }
        };
      } catch (e) { /* 老浏览器不支持 statechange，靠 guardFX 兜底 */ }
      this.applyEQ();
      this.applySpace(this.space);
      this.applyFx(this.fxOpts);
      this.applyVolume();
      if (this.item && canFX(this.item)) { this.attachFX(this.el); this.guardFX(); }
      this.startDynamics();
      return true;
    } catch (e) {
      this.fx = null;
      return false;
    }
  };

  // 把一个 media 元素接进已建好的音效链（无缝播放交接 / 换回 <video> 时用）。
  // 同一个元素只能建一次 MediaElementSource，所以节点缓存在元素上。
  Player.prototype.fxRunning = function () {
    const fx = this.fx;
    return !!(fx && fx.ctx && fx.ctx.state === 'running');
  };

  Player.prototype.attachFX = function (el) {
    const fx = this.fx;
    if (!fx || !fx.ctx || !el) return null;
    // 跨域元素接进 WebAudio = 静音；没设 src 的元素也一样，宁可不接。
    if (!canAnalyze(el.currentSrc || el.src || '')) return null;
    // v3.4.11：老 Safari（16.x 及以前）里 AudioContext 经常停在 suspended，
    // 元素一旦被接进 WebAudio 就再也不出声：进度条照走、一点声音没有、还不报错。
    // 只认 running 的 ctx；没跑起来就先不接元素（原生直通），等 resume 成功再补接。
    if (fx.ctx.state !== 'running') {
      this.resumeFX();
      return null;
    }
    try {
      let src = el.__mpSrc;
      if (!src) { src = fx.ctx.createMediaElementSource(el); el.__mpSrc = src; }
      let g = el.__mpGain;
      if (!g) { g = fx.ctx.createGain(); g.gain.value = 1; el.__mpGain = g; }
      try { src.disconnect(); } catch (e) {}
      src.connect(g);
      try { g.disconnect(); } catch (e) {}
      g.connect(fx.low);
      return { src: src, gain: g };
    } catch (e) { return null; }
  };

  // 响度 / 噪声门每 120ms 算一次；响度增益使用慢测量与慢增益，避免 Pumping。
  Player.prototype.startDynamics = function () {
    const self = this;
    const fx = this.fx;
    if (!fx) return;
    const setNorm = function (gain) {
      try {
        if (fx.norm.gain.setTargetAtTime) fx.norm.gain.setTargetAtTime(gain, fx.ctx.currentTime, 0.4);
        else fx.norm.gain.value = gain;
      } catch (e) {}
    };
    clearInterval(fx.loopTimer);
    fx.loopTimer = setInterval(function () {
      if (!fx || !fx.ctx || fx.ctx.state === 'closed') return;
      const o = self.fxOpts;
      // K 加权近似响度；约 2.3 秒的测量窗口避免跟随每个短促峰值。
      try { fx.kAn.getFloatTimeDomainData(fx.kData); } catch (e) {}
      let sum = 0;
      const d = fx.kData;
      for (let i = 0; i < d.length; i++) sum += d[i] * d[i];
      const ms = sum / (d.length || 1);
      fx.lufsMs = fx.lufsMs ? fx.lufsMs * 0.95 + ms * 0.05 : ms;
      const lufs = -0.691 + 10 * Math.log10(Math.max(fx.lufsMs, 1e-10));
      self.lufs = lufs;
      if (o.loudness && isFinite(lufs) && lufs > -60) {
        // 手动开启时使用音乐常用的 -14 LUFS；限制提升幅度，保留动态与余量。
        const db = Math.max(-12, Math.min(6, -14 - lufs));
        setNorm(Math.pow(10, db / 20));
      } else {
        setNorm(1);
      }
      // 噪声门：-50dB 以下（多半是编码底噪 / 空白段）拉低 12dB
      if (o.gate) {
        const db = 10 * Math.log10(Math.max(ms, 1e-10));
        const floor = db < -50 ? 0.25 : 1;
        self.setNode(fx.gate, floor);
      } else {
        self.setNode(fx.gate, 1);
      }
    }, 120);
  };

  Player.prototype.resumeFX = function () {
    const self = this;
    const fx = this.fx;
    if (!fx || !fx.ctx || !fx.ctx.resume) return;
    if (fx.ctx.state === 'running') return;
    try {
      const p = fx.ctx.resume();
      if (p && p.then) {
        p.then(function () {
          // 起来了才把当前元素接进链；没起来就继续走原生输出。
          if (self.el && self.item && canFX(self.item)) self.attachFX(self.el);
        }).catch(function () {});
      }
    } catch (e) { /* 起不来就算了，直通照样能响 */ }
  };

  // 兜底看门狗：元素已经接进 WebAudio、但 ctx 迟迟不 running 时，把元素摘出来，
  // 让声音回到原生通道。宁可少 EQ，也不能「看着在播、其实没声音」。
  Player.prototype.guardFX = function () {
    const self = this;
    clearTimeout(this._fxGuard);
    this._fxGuard = setTimeout(function () {
      const fx = self.fx, el = self.el;
      if (!fx || !fx.ctx || !el || !el.__mpSrc) return;
      if (fx.ctx.state === 'running') return;
      try { el.__mpSrc.disconnect(); } catch (e) {}
      self.fxDead = true;
      try { self.emit('fxoff', fx.ctx.state); } catch (e) {}
    }, 1500);
  };

  Player.prototype.applyEQ = function () {
    const fx = this.fx;
    if (!fx) return;
    const t = fx.ctx.currentTime;
    const set = function (node, v) {
      const g = Math.max(-12, Math.min(12, Number(v) || 0));
      if (node.gain.setTargetAtTime) node.gain.setTargetAtTime(g, t, 0.02);
      else node.gain.value = g;
    };
    set(fx.low, this.eq.low);
    set(fx.mid, this.eq.mid);
    set(fx.high, this.eq.high);
  };

  Player.prototype.setEQ = function (eq) {
    this.eq = {
      low: Math.max(-12, Math.min(12, Number(eq && eq.low) || 0)),
      mid: Math.max(-12, Math.min(12, Number(eq && eq.mid) || 0)),
      high: Math.max(-12, Math.min(12, Number(eq && eq.high) || 0))
    };
    if (this.wantFX() && !this.fx && this.item) this.fxActive = this.ensureFX(this.item);
    this.applyEQ();
    this.emit('eq', this.eq);
  };

  Player.prototype.applySpace = function (name) {
    const fx = this.fx;
    const preset = SPACES[name] || null;
    if (!fx) return;
    const ctx = fx.ctx;
    const t = ctx.currentTime;
    if (!preset) {
      fx.wet.gain.setTargetAtTime(0, t, 0.05);
      fx.dry.gain.setTargetAtTime(1, t, 0.05);
      fx.space = null;
      return;
    }
    if (fx.space !== name) {
      fx.conv.buffer = makeIR(ctx, preset);
      fx.space = name;
      fx.conv.normalize = true;
    }
    fx.wet.gain.setTargetAtTime(preset.wet, t, 0.05);
    fx.dry.gain.setTargetAtTime(1, t, 0.05);
    // KTV 的短延迟回声：接在干路上，湿路已经有混响了
    if (preset.echo) {
      if (!fx.echo) {
        const d = ctx.createDelay(1);
        const fb = ctx.createGain();
        const g = ctx.createGain();
        fx.high.connect(d); d.connect(fb); fb.connect(d); d.connect(g); g.connect(fx.mix);
        fx.echo = { d: d, fb: fb, g: g };
      }
      fx.echo.d.delayTime.setTargetAtTime(preset.echo.time, t, 0.05);
      fx.echo.fb.gain.setTargetAtTime(preset.echo.fb, t, 0.05);
      fx.echo.g.gain.setTargetAtTime(preset.echo.gain, t, 0.05);
    } else if (fx.echo) {
      fx.echo.g.gain.setTargetAtTime(0, t, 0.05);
      fx.echo.fb.gain.setTargetAtTime(0, t, 0.05);
    }
  };

  Player.prototype.setSpace = function (name) {
    this.space = SPACES[name] ? name : 'off';
    if (this.wantFX() && !this.fx && this.item) this.fxActive = this.ensureFX(this.item);
    this.applySpace(this.space);
    this.emit('space', this.space);
  };

  // 音质增强开关 / 强度：全部是全局参数，改完立即作用到当前播放。
  Player.prototype.setFx = function (o) {
    o = o || {};
    const def = Object.assign({}, M.FX_DEFAULTS);
    const n = {
      upsample: o.upsample === undefined ? def.upsample : !!o.upsample,
      loudness: o.loudness === undefined ? def.loudness : !!o.loudness,
      comp: o.comp === undefined ? def.comp : !!o.comp,
      exciter: clamp(Number(o.exciter === undefined ? def.exciter : o.exciter) || 0, 0, 100),
      gate: o.gate === undefined ? def.gate : !!o.gate,
      widen: clamp(Number(o.widen === undefined ? def.widen : o.widen) || 0, 0, 100)
    };
    this.fxOpts = n;
    if (this.wantFX() && !this.fx && this.item) this.fxActive = this.ensureFX(this.item);
    this.applyFx(n);
    this.emit('fx', n);
  };

  Player.prototype.applyFx = function (o) {
    const fx = this.fx;
    if (!fx) return;
    this.fxOpts = o;
    const ctx = fx.ctx;
    // 多段压缩使用真正的干/湿切换，关闭后不经过分频、压缩和补偿增益。
    const on = !!o.comp;
    this.setNode(fx.compDry, on ? 0 : 1);
    this.setNode(fx.compWet, on ? 1 : 0);
    // 超采样只作用于谐波生成，不修改 AudioContext 的设备采样率。
    try { fx.shaper.oversample = o.upsample ? '4x' : 'none'; } catch (e) {}
    fx.upsample = !!o.upsample;
    // 激励器强度：0 → 0；100 → 0.55 的谐波量
    this.setNode(fx.xg, (Number(o.exciter) || 0) / 100 * 0.55);
    // 立体声拓宽：0 → 完全等价原声；100 → 侧信号 0.42
    const w = (Number(o.widen) || 0) / 100 * 0.42;
    const t2 = ctx.currentTime;
    const setG = function (node, v) {
      try { node.gain.setTargetAtTime(v, t2, 0.06); } catch (e) { node.gain.value = v; }
    };
    setG(fx.gLL, 1 + w * 0.5);
    setG(fx.gRR, 1 + w * 0.5);
    setG(fx.gRL, -w * 0.5);
    setG(fx.gLR, -w * 0.5);
    // 关掉时立即复位
    if (!o.gate) this.setNode(fx.gate, 1);
    if (!o.loudness) this.setNode(fx.norm, 1);
    this.applyVolume();
  };

  Player.prototype.getFx = function () { return this.fxOpts; };
  Player.prototype.getLufs = function () { return this.lufs || 0; };

  /* 把频谱接到若干容器上：main 是播放页大条带，mini 是最小化时的迷你条 */
  Player.prototype.setupViz = function (mainEl, miniEl, style) {
    if (!mainEl) return;
    const self = this;
    this.spectrum = new Spectrum(this);
    this.spectrum.setSlots(mainEl, miniEl);
    this.spectrum.build(style);
    // 音效链本身有十几个节点和三只分析器，首次建链放在点击播放里做，
    // 冷启动时会把「按下播放 → 出声」硬生生拖长几百毫秒。页面空闲时先建好，
    // 第一次播放就只剩媒体请求本身。
    this.prewarmFX();
    const main = this.spectrum.bars[0];
    const mini = this.spectrum.bars[1] || null;
    this.on('load', function (item) { self.spectrum.reset(item); });
    this.on('playstate', function (playing) { if (playing) self.spectrum.start(); else self.spectrum.pause(); });
    this.on('ended', function () { self.spectrum.pause(); });
    return { main: main, mini: mini };
  };

  Player.prototype.prewarmFX = function () {
    const self = this;
    if (this.fx || !this.wantFX()) return;
    const run = function () {
      if (self.fx) return;
      // 还没选歌，先把链搭好（不含任何元素，不会静音任何音源）；
      // 真正播放时由 attachFX 把同源元素接进链，第一次出声就只剩媒体请求。
      self.fxActive = self.ensureFX({ url: global.location.origin + '/' });
    };
    if (global.requestIdleCallback) {
      global.requestIdleCallback(run, { timeout: 2500 });
    } else {
      global.setTimeout(run, 800);
    }
  };

  Player.prototype.setVizStyle = function (style) {
    if (!this.spectrum) return null;
    return this.spectrum.setStyle(style);
  };

  // 插件参数热更新（设置页的「频谱参数」改一下就生效，不用重开播放）
  Player.prototype.setVizParams = function (id, values) {
    if (!this.spectrum) return;
    this.spectrum.setParams(id, values);
  };

  Player.prototype.setVizColor = function (name) {
    if (!this.spectrum) return;
    this.spectrum.setColor(name);
  };

  M.Neon = Neon;
  M.Sand = Sand;
  M.Viz = Spectrum;
  M.Bars = Bars;
  // 内置插件通过这些绘制引擎实现；自定义插件不依赖它们，直接从零画即可。
  M.VizRenderers = { Bars: Bars, Neon: Neon, Phosphor: Phosphor, Sand: Sand };
  M.VIZ_N = VIZ_N;
  M.SPACES = SPACES;
})(window);
