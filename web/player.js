/* mplay · 播放引擎
   一个 <video> 元素同时承担音频与视频播放（音频时隐藏画面层），
   对外暴露统一状态与事件，Web / 桌面（urlbox 内嵌）共用。 */
(function (global) {
  'use strict';

  const M = (global.MPPlay = global.MPPlay || {});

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
    this._volume = 0.8;
    this._rate = 1;
    this._muted = false;
    // v1.9.0 音效：3 段 EQ + 空间音效（preset 名），只在「本机曲库」这条链上生效
    this.eq = { low: 0, mid: 0, high: 0 };
    this.space = 'off';
    this.fx = null;
    this.fxActive = false;
    this._bind();
  }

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
    el.addEventListener('play', function () { self.resumeFX(); self.emit('playstate', true); });
    el.addEventListener('pause', function () { self.emit('playstate', false); });
    el.addEventListener('ended', function () { self.emit('ended'); });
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
    el.src = item.url;
    el.load();
    // 只有「用户调过 EQ / 开过空间音效」才建 WebAudio 链：默认播放路径保持原样，
    // 对端直连（可能跨域无 CORS）也不会因为进了 WebAudio 而静音。
    if (this.fx || this.wantFX()) this.fxActive = this.ensureFX(item);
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
    const p = this.el.play();
    if (p && p.catch) {
      const self = this;
      p.catch(function (e) { self.emit('blocked', e && e.name ? e.name : 'NotAllowedError'); });
    }
  };
  Player.prototype.pause = function () { this.el.pause(); };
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

  Player.prototype.setVolume = function (v) {
    this._volume = clamp(v, 0, 1);
    this.el.volume = this._muted ? 0 : this._volume;
    this.emit('volume', this._volume);
    this.emit('state', this.state());
  };
  Player.prototype.toggleMute = function () {
    this._muted = !this._muted;
    this.el.volume = this._muted ? 0 : this._volume;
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
    this.el.className = this.el.className.replace(/\s*viz-(bars|mirror|dots|bands3)/g, '') + ' viz-' + this.style;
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
    el.className = el.className.replace(/\s*viz-(bars|mirror|dots|bands3)/g, '') + ' viz-' + style;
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

  Bars.prototype.draw = function (levels) {
    const len = levels.length;
    if (this.style === 'bands3') {
      const bands = [
        bandAvg(levels, 0, BAND_SPLIT[0]),
        bandAvg(levels, BAND_SPLIT[0], BAND_SPLIT[1]),
        bandAvg(levels, BAND_SPLIT[1], 1)
      ];
      for (let i = 0; i < 3; i++) {
        const b = this.bars[i];
        if (!b) continue;
        b.style.height = Math.max(6, Math.min(100, bands[i] * 100)).toFixed(1) + '%';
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
      if (this.style === 'dots') {
        b.style.transform = 'scale(' + (0.35 + Math.min(1, v) * 1.5).toFixed(2) + ')';
        b.style.opacity = (0.45 + Math.min(1, v) * 0.55).toFixed(2);
      } else if (this.style === 'mirror') {
        b.style.height = Math.max(4, Math.min(50, v * 50)).toFixed(1) + '%';
      } else {
        b.style.height = Math.max(6, Math.min(100, v * 100)).toFixed(1) + '%';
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

  /* 频谱数据源：一个页面只建一份，首次真正需要时才建 AudioContext */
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
  }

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
      this.anEl = document.createElement('audio');
      this.anEl.preload = 'auto';
      this.anEl.style.cssText = 'position:absolute;left:-9999px;width:0;height:0;opacity:0;pointer-events:none';
      document.body.appendChild(this.anEl);
      const src = this.ctx.createMediaElementSource(this.anEl);
      const an = this.ctx.createAnalyser();
      an.fftSize = 1024;
      an.smoothingTimeConstant = 0.72;
      const mute = this.ctx.createGain();
      mute.gain.value = 0; // 只取频谱，不出声
      src.connect(an);
      an.connect(mute);
      mute.connect(this.ctx.destination);
      this.analyser = an;
      this.data = new Uint8Array(an.frequencyBinCount);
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
    const isAudio = !!(item && item.kind !== 'video');
    this.bars.forEach(function (r) { r.setVisible(isAudio); r.clear(); r.setFake(false); });
  };

  Spectrum.prototype.levelClear = function () {
    this.levels = new Array(VIZ_N).fill(0);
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
    const playing = this.playing;
    this.bars.forEach(function (r) {
      r.setFake(true);
      r.setPlaying(playing);
    });
  };

  Spectrum.prototype.start = function () {
    const item = this.player.item;
    if (!item || item.kind === 'video') return;
    this.playing = true;

    // 走了音效链就有现成的分析器：同一份声音，不再另开一路隐藏播放
    if (this.player.fxActive && this.player.fx) {
      this.player.resumeFX();
      this.anElStop();
      this.mode = 'real';
      this.analyser = this.player.fx.an;
      this.data = this.player.fx.data;
      this.bars.forEach(function (r) { r.setFake(false); r.setPlaying(true); r.setVisible(true); });
      this.silent = 0;
      this.loop();
      return;
    }

    if (canAnalyze(item.url) && this.ensureGraph()) {
      if (this.ctx.state === 'suspended' && this.ctx.resume) {
        this.ctx.resume().catch(function () {});
      }
      try {
        this.anEl.src = item.url;
        this.anEl.currentTime = this.player.el.currentTime || 0;
        const p = this.anEl.play();
        if (p && p.catch) p.catch(function () {});
      } catch (e) {}
      this.mode = 'real';
      this.bars.forEach(function (r) {
        r.setFake(false);
        r.setPlaying(true);
        r.setVisible(true);
      });
      this.silent = 0;
      this.loop();
      return;
    }
    // 跨域 / 无 WebAudio：装饰动画，节奏仍跟播放状态走
    this.mode = 'fake';
    this.bars.forEach(function (r) {
      r.setFake(true);
      r.setPlaying(true);
      r.setVisible(true);
    });
  };

  Spectrum.prototype.loop = function () {
    const self = this;
    const step = function () {
      if (!self.playing || self.mode !== 'real') return;
      self.raf = requestAnimationFrame(step);
      const an = self.analyser;
      if (!an || !self.data) return;
      an.getByteFrequencyData(self.data);
      const bins = self.data.length;
      let peak = 0;
      for (let i = 0; i < VIZ_N; i++) {
        // 低频占更多格子（人耳对低频更敏感，视觉上也更像频谱）
        const lo = Math.floor(Math.pow(i / VIZ_N, 1.7) * bins);
        const hi = Math.min(bins, Math.max(lo + 1, Math.floor(Math.pow((i + 1) / VIZ_N, 1.7) * bins)));
        let sum = 0, c = 0;
        for (let j = lo; j < hi; j++) { sum += self.data[j]; c++; }
        let v = c ? sum / c / 255 : 0;
        v = Math.pow(v, 0.8);
        if (v > peak) peak = v;
        const prev = self.levels[i];
        self.levels[i] = v > prev ? v : prev * 0.86; // 上升快、下落慢
      }
      self.bars.forEach(function (r) { r.draw(self.levels); });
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
    return !!(this.eq.low || this.eq.mid || this.eq.high) || this.space !== 'off';
  };

  Player.prototype.ensureFX = function (item) {
    const AC = window.AudioContext || window.webkitAudioContext;
    item = item || this.item;
    if (!AC || !canFX(item)) return false;
    if (this.fx) return true;
    try {
      const ctx = new AC();
      const src = ctx.createMediaElementSource(this.el);
      const low = ctx.createBiquadFilter();
      low.type = 'lowshelf'; low.frequency.value = 220;
      const mid = ctx.createBiquadFilter();
      mid.type = 'peaking'; mid.frequency.value = 1100; mid.Q.value = 0.9;
      const high = ctx.createBiquadFilter();
      high.type = 'highshelf'; high.frequency.value = 4200;
      const dry = ctx.createGain(); dry.gain.value = 1;
      const wet = ctx.createGain(); wet.gain.value = 0;
      const conv = ctx.createConvolver();
      const an = ctx.createAnalyser();
      an.fftSize = 1024;
      an.smoothingTimeConstant = 0.72;
      src.connect(low); low.connect(mid); mid.connect(high);
      high.connect(dry); dry.connect(ctx.destination);
      high.connect(conv); conv.connect(wet); wet.connect(ctx.destination);
      // 频谱在 EQ 之后、混响之前取样：看到的是「你调过的声音」
      high.connect(an);
      this.fx = {
        ctx: ctx, src: src, low: low, mid: mid, high: high, dry: dry, wet: wet,
        conv: conv, an: an, data: new Uint8Array(an.frequencyBinCount),
        echo: null, space: null
      };
      this.applyEQ();
      this.applySpace(this.space);
      return true;
    } catch (e) {
      this.fx = null;
      return false;
    }
  };

  Player.prototype.resumeFX = function () {
    const fx = this.fx;
    if (fx && fx.ctx && fx.ctx.state === 'suspended' && fx.ctx.resume) {
      fx.ctx.resume().catch(function () {});
    }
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
        fx.high.connect(d); d.connect(fb); fb.connect(d); d.connect(g); g.connect(ctx.destination);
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
    if (this.space !== 'off' && !this.fx && this.item) this.fxActive = this.ensureFX(this.item);
    this.applySpace(this.space);
    this.emit('space', this.space);
  };

  /* 把频谱接到若干容器上：main 是播放页大条带，mini 是最小化时的迷你条 */
  Player.prototype.setupViz = function (mainEl, miniEl, style) {
    if (!mainEl) return;
    const self = this;
    this.spectrum = new Spectrum(this);
    const main = this.spectrum.attach(new Bars(mainEl, 48, style));
    const mini = miniEl ? this.spectrum.attach(new Bars(miniEl, 12, style === 'bands3' ? 'bands3' : style)) : null;
    this.on('load', function (item) { self.spectrum.reset(item); });
    this.on('playstate', function (playing) { if (playing) self.spectrum.start(); else self.spectrum.pause(); });
    this.on('ended', function () { self.spectrum.pause(); });
    return { main: main, mini: mini };
  };

  Player.prototype.setVizStyle = function (style) {
    if (!this.spectrum) return;
    this.spectrum.bars.forEach(function (r) { r.setStyle(style); });
  };

  M.Viz = Spectrum;
  M.Bars = Bars;
  M.SPACES = SPACES;
})(window);
