/* mplay · 宇宙星海频谱（v3.6.0）
 *
 * 一块 Canvas 画出的「从太阳系到拉尼亚凯亚」的宇宙旅程：
 *   01 太阳系     太阳、八大行星、小行星带、彗星、远方的黑洞
 *   02 银河系     旋臂、银心黑洞、太阳系标记
 *   03 本星系群   银河系、仙女座、三角座与矮星系，潮汐桥
 *   04 室女座超星系团  数十个星系、M87 与喷流、星系团纤维
 *   05 拉尼亚凯亚  宇宙网、龙蛇般的星系流、巨引源黑洞
 *
 * 所有星点、旋臂、星系位置、宇宙网节点都由 seed 随机生成；每换一首歌
 * 或每次重建渲染器都会换一套。频谱能量驱动太阳日冕、旋臂转速、黑洞吸积盘
 * 与宇宙网流速；暂停时 rAF 完全停止，画面冻结在最后一帧。
 */
(function (global) {
  'use strict';

  const TAU = Math.PI * 2;
  const DUR = 15;
  const FADE = 1.15;

  const SCENES = [
    { name: '太阳系', en: 'SOLAR SYSTEM', scale: '1 AU' },
    { name: '银河系', en: 'MILKY WAY', scale: '100,000 ly' },
    { name: '本星系群', en: 'LOCAL GROUP', scale: '10 Mly' },
    { name: '室女座超星系团', en: 'VIRGO SUPERCLUSTER', scale: '110 Mly' },
    { name: '拉尼亚凯亚超星系团', en: 'LANIAKEA', scale: '520 Mly' }
  ];

  const PALETTES = {
    amber: { main: '#ffbe5c', hot: '#ffe9b0', cool: '#67e8ff', violet: '#b695ff', rose: '#ff7d8f' },
    green: { main: '#79ffb0', hot: '#dcffe9', cool: '#63f5ff', violet: '#8fc8ff', rose: '#ff9bc4' },
    blue: { main: '#79b8ff', hot: '#e2f0ff', cool: '#67f0ff', violet: '#b18cff', rose: '#ff92bf' },
    white: { main: '#e8f1ff', hot: '#ffffff', cool: '#a8e8ff', violet: '#c5b8ff', rose: '#ffc0cb' }
  };

  function clamp(v, a, b) { return v < a ? a : v > b ? b : v; }
  function mulberry32(a) {
    return function () {
      a |= 0; a = a + 0x6D2B79F5 | 0;
      let t = Math.imul(a ^ a >>> 15, 1 | a);
      t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t;
      return ((t ^ t >>> 14) >>> 0) / 4294967296;
    };
  }
  function rgba(hex, a) {
    const n = parseInt(hex.slice(1), 16);
    return 'rgba(' + (n >> 16 & 255) + ',' + (n >> 8 & 255) + ',' + (n & 255) + ',' + a + ')';
  }

  function Cosmos(el, n) {
    this.el = el;
    this.n = n || 48;
    this.style = 'cosmos';
    this.playing = false;
    this.fake = false;
    this.raf = 0;
    this.w = 640; this.h = 360; this.dpr = 1;
    this.t = 0;
    this._A = 1;
    this.levels = new Array(this.n).fill(0);
    this.bands = new Array(48).fill(0);
    this.beat = 0; this.kick = 0; this.energy = 0;
    this.bass = 0; this.mid = 0; this.high = 0;
    this.palette = PALETTES.amber;
    this.sprites = {};
    this.el.hidden = true;
    const cv = document.createElement('canvas');
    cv.className = 'viz-canvas cosmos-canvas';
    el.innerHTML = '';
    el.appendChild(cv);
    this.cv = cv;
    this.g = cv.getContext('2d');
    this._buildSprites();
    this.seed = (Date.now() ^ Math.floor(Math.random() * 0xffffffff)) >>> 0;
    this.rand = mulberry32(this.seed);
    this.resize();
    this.resetScene();
    const self = this;
    this._loop = function (ts) { self._tick(ts); };
    if (global.ResizeObserver) {
      this.ro = new ResizeObserver(function () { self.resize(); });
      this.ro.observe(el);
    }
  }

  Cosmos.prototype._buildSprites = function () {
    const make = function (hex) {
      const c = document.createElement('canvas');
      c.width = c.height = 64;
      const g = c.getContext('2d');
      const gr = g.createRadialGradient(32, 32, 0, 32, 32, 32);
      gr.addColorStop(0, rgba(hex, 1));
      gr.addColorStop(0.18, rgba(hex, 0.85));
      gr.addColorStop(0.48, rgba(hex, 0.24));
      gr.addColorStop(1, rgba(hex, 0));
      g.fillStyle = gr;
      g.fillRect(0, 0, 64, 64);
      return c;
    };
    this.sprites.white = make('#eef7ff');
    this.sprites.gold = make('#ffd27a');
    this.sprites.cyan = make('#71e8ff');
    this.sprites.rose = make('#ff879a');
    this.sprites.violet = make('#b396ff');
  };

  Cosmos.prototype.resize = function () {
    const r = this.el.getBoundingClientRect();
    const w = Math.max(120, Math.round(r.width || this.w));
    const h = Math.max(80, Math.round(r.height || this.h));
    const dpr = Math.min(1.5, global.devicePixelRatio || 1);
    if (w === this.w && h === this.h && this.cv.width === Math.round(w * dpr)) return;
    this.w = w; this.h = h; this.dpr = dpr;
    this.cv.width = Math.round(w * dpr);
    this.cv.height = Math.round(h * dpr);
    this.g.setTransform(dpr, 0, 0, dpr, 0, 0);
    this._measureCover();
    if (this.stars) { this._buildBackground(); this._render(0); }
  };

  Cosmos.prototype._measureCover = function () {
    let cover = { x: this.w * 0.5, y: this.h * 0.48, r: Math.min(this.w, this.h) * 0.24 };
    try {
      const stage = this.el.closest && this.el.closest('#stage');
      const art = stage && stage.querySelector('.art-inner');
      const img = art && art.querySelector('img');
      const a = (img && img.getBoundingClientRect()) || (art && art.getBoundingClientRect());
      const b = this.el.getBoundingClientRect();
      if (a && b.width > 4 && a.width > 4 && a.height > 4) {
        cover = {
          x: a.left + a.width / 2 - b.left,
          y: a.top + a.height / 2 - b.top,
          r: Math.min(a.width, a.height) / 2
        };
      }
    } catch (e) { /* 保持回退值 */ }
    this.cover = cover;
  };

  Cosmos.prototype._sprite = function (name, x, y, size, alpha) {
    if (!size || size < 0.2) return;
    const g = this.g;
    g.globalAlpha = this._A * (alpha == null ? 1 : alpha);
    g.drawImage(this.sprites[name] || this.sprites.white, x - size / 2, y - size / 2, size, size);
  };

  Cosmos.prototype._buildBackground = function () {
    const w = this.w, h = this.h;
    const c = document.createElement('canvas');
    c.width = w; c.height = h;
    const g = c.getContext('2d');
    const gr = g.createRadialGradient(w * 0.5, h * 0.48, 0, w * 0.5, h * 0.48, Math.max(w, h) * 0.72);
    gr.addColorStop(0, '#050a12');
    gr.addColorStop(0.52, '#02050a');
    gr.addColorStop(1, '#000104');
    g.fillStyle = gr;
    g.fillRect(0, 0, w, h);

    // 随机星云：颜色和位置每套 seed 不同
    const p = this.palette;
    const colors = [p.cool, p.violet, p.rose, p.cool];
    for (let i = 0; i < 5; i++) {
      const x = this.rand() * w, y = this.rand() * h;
      const rr = (0.18 + this.rand() * 0.34) * Math.max(w, h);
      const ng = g.createRadialGradient(x, y, 0, x, y, rr);
      const col = colors[Math.floor(this.rand() * colors.length)];
      ng.addColorStop(0, rgba(col, 0.030));
      ng.addColorStop(0.45, rgba(col, 0.010));
      ng.addColorStop(1, rgba(col, 0));
      g.fillStyle = ng;
      g.fillRect(0, 0, w, h);
    }
    // 一条斜向银河尘带，让背景不是一片均匀黑
    g.save();
    g.translate(w * 0.5, h * 0.5);
    g.rotate(-0.32 + this.rand() * 0.14);
    const band = g.createLinearGradient(0, -h * 0.2, 0, h * 0.2);
    band.addColorStop(0, 'rgba(120,180,255,0)');
    band.addColorStop(0.5, 'rgba(160,200,255,0.045)');
    band.addColorStop(1, 'rgba(120,180,255,0)');
    g.fillStyle = band;
    g.fillRect(-w, -h * 0.2, w * 2, h * 0.4);
    g.restore();
    this.bg = c;
  };

  Cosmos.prototype._makeCloud = function (count, arms, tight, jitter) {
    const rnd = this.rand;
    const out = [];
    for (let i = 0; i < count; i++) {
      const r = Math.pow(rnd(), 0.62);
      const arm = i % arms;
      const spread = jitter * (0.28 + 0.72 * (1 - r));
      const a = arm * TAU / arms + r * tight + (rnd() - 0.5) * spread;
      out.push({
        x: Math.cos(a) * r,
        y: Math.sin(a) * r * (0.34 + rnd() * 0.16),
        s: 0.55 + rnd() * (1 - r) * 2.6,
        a: 0.25 + rnd() * 0.75,
        c: r > 0.82 ? 'cool' : (rnd() < 0.2 ? 'rose' : (rnd() < 0.55 ? 'white' : 'gold')),
        tw: 0.6 + rnd() * 2.2
      });
    }
    return out;
  };

  Cosmos.prototype._seedWorld = function () {
    const rnd = this.rand;
    const W = this.w, H = this.h;

    // 背景星：分三层，越远越暗越小
    this.stars = [];
    const count = Math.round(clamp(W * H / 900, 380, 1150));
    for (let i = 0; i < count; i++) {
      const layer = rnd();
      this.stars.push({
        x: rnd(), y: rnd(),
        r: layer < 0.68 ? 0.9 + rnd() * 1.4 : 1.8 + rnd() * 2.2,
        a: 0.28 + rnd() * 0.70,
        tw: 0.4 + rnd() * 2.6,
        ph: rnd() * TAU,
        big: rnd() < 0.035,
        c: rnd() < 0.12 ? 'rose' : (rnd() < 0.24 ? 'cyan' : (rnd() < 0.5 ? 'gold' : 'white'))
      });
    }

    // 太阳系
    const planetNames = ['水星', '金星', '地球', '火星', '木星', '土星', '天王星', '海王星'];
    const cols = ['gold', 'rose', 'cyan', 'rose', 'gold', 'gold', 'cyan', 'violet'];
    this.planets = [];
    for (let i = 0; i < 8; i++) {
      const a = 0.095 + i * 0.034 + rnd() * 0.012;
      this.planets.push({
        name: planetNames[i],
        a: a, b: a * (0.34 + rnd() * 0.12),
        ph: rnd() * TAU,
        speed: 0.52 / Math.pow(a * 5, 0.72) * (0.85 + rnd() * 0.3),
        size: (i === 4 || i === 5 ? 0.022 : 0.010 + rnd() * 0.008),
        c: cols[i], ring: i === 5, moon: i === 2
      });
    }
    this.belt = [];
    for (let i = 0; i < 170; i++) {
      const a = 0.245 + rnd() * 0.07;
      this.belt.push({ a: a, b: a * 0.37, ph: rnd() * TAU, sp: 0.13 + rnd() * 0.08, s: 0.5 + rnd() * 1.4, al: 0.16 + rnd() * 0.45 });
    }
    this.comet = { a: 0.36 + rnd() * 0.08, b: 0.20 + rnd() * 0.06, ph: rnd() * TAU, sp: 0.11 + rnd() * 0.05 };

    // 银河系 / 本星系群 / 室女座 / 拉尼亚凯亚
    this.milky = this._makeCloud(760, 4, 6.3, 0.72);
    this.solarMark = { r: 0.54 + rnd() * 0.08, a: rnd() * TAU };
    this.group = [
      { name: '银河系', x: -0.145, y: -0.02, r: 0.145, rot: rnd() * TAU, spin: 0.055, cloud: this._makeCloud(230, 4, 6.0, 0.7) },
      { name: '仙女座', x: 0.175, y: -0.08, r: 0.175, rot: rnd() * TAU, spin: -0.045, cloud: this._makeCloud(280, 2, 5.0, 0.8) },
      { name: '三角座', x: 0.055, y: 0.235, r: 0.062, rot: rnd() * TAU, spin: 0.075, cloud: this._makeCloud(90, 2, 5.0, 0.9) }
    ];
    this.dwarfs = [];
    for (let i = 0; i < 28; i++) {
      const a = rnd() * TAU, rr = 0.14 + rnd() * 0.34;
      this.dwarfs.push({
        x: Math.cos(a) * rr, y: Math.sin(a) * rr * 0.66,
        r: 0.008 + rnd() * 0.022, ph: rnd() * TAU,
        sp: 0.02 + rnd() * 0.05, c: rnd() < 0.5 ? 'violet' : 'cyan'
      });
    }

    this.virgo = { members: [], links: [] };
    const mem = this.virgo.members;
    mem.push({ x: 0.78, y: 0.30, r: 0.048, core: true, rot: rnd() * TAU, spiral: false, cloud: null });
    for (let i = 0; i < 46; i++) {
      const a = rnd() * TAU, rr = Math.pow(rnd(), 0.72) * 0.47;
      const big = rnd() < 0.22;
      mem.push({
        x: 0.5 + Math.cos(a) * rr * 1.06,
        y: 0.52 + Math.sin(a) * rr * 0.68,
        r: 0.008 + rnd() * (big ? 0.028 : 0.014),
        rot: rnd() * TAU, spin: (rnd() - 0.5) * 0.10,
        spiral: big && rnd() < 0.7,
        cloud: big ? this._makeCloud(24, 2, 5.5, 0.8) : null,
        c: rnd() < 0.3 ? 'rose' : (rnd() < 0.5 ? 'gold' : 'cyan')
      });
    }
    // 每个星系连最近的 2 个，形成超星系团的纤维
    for (let i = 0; i < mem.length; i++) {
      const near = [];
      for (let j = 0; j < mem.length; j++) {
        if (i === j) continue;
        const dx = mem[i].x - mem[j].x, dy = mem[i].y - mem[j].y;
        near.push({ j: j, d: dx * dx + dy * dy });
      }
      near.sort(function (a, b) { return a.d - b.d; });
      for (let k = 0; k < 2; k++) if (near[k] && i < near[k].j) this.virgo.links.push([i, near[k].j, rnd() * 0.05 - 0.025]);
    }

    this.lania = { nodes: [], edges: [], attractor: { x: 0.82, y: 0.56 } };
    for (let i = 0; i < 46; i++) {
      const a = rnd() * TAU, rr = Math.pow(rnd(), 0.58) * 0.47;
      this.lania.nodes.push({
        x: 0.5 + Math.cos(a) * rr * 1.15,
        y: 0.52 + Math.sin(a) * rr * 0.88,
        r: 0.012 + rnd() * 0.030,
        ph: rnd() * TAU,
        c: rnd() < 0.5 ? 'cyan' : (rnd() < 0.6 ? 'violet' : 'gold')
      });
    }
    const nodes = this.lania.nodes;
    for (let i = 0; i < nodes.length; i++) {
      const near = [];
      for (let j = 0; j < nodes.length; j++) {
        if (i === j) continue;
        const dx = nodes[i].x - nodes[j].x, dy = nodes[i].y - nodes[j].y;
        near.push({ j: j, d: dx * dx + dy * dy });
      }
      near.sort(function (a, b) { return a.d - b.d; });
      for (let k = 0; k < 2; k++) {
        const j = near[k] && near[k].j;
        if (j != null && i < j) this.lania.edges.push([i, j, (rnd() - 0.5) * 0.09, rnd()]);
      }
    }
  };

  Cosmos.prototype.resetScene = function () {
    this.seed = (Date.now() ^ Math.floor(Math.random() * 0xffffffff)) >>> 0;
    this.rand = mulberry32(this.seed);
    this.t = 0;
    this.last = 0;
    this.levels = new Array(this.n).fill(0);
    this.bands = new Array(48).fill(0);
    this.energy = this.bass = this.mid = this.high = 0;
    this.kick = 0;
    this._seedWorld();
    this._buildBackground();
    this._render(0);
  };

  Cosmos.prototype.setColor = function (name) {
    this.palette = PALETTES[name] || PALETTES.amber;
    this._buildBackground();
    if (!this.playing) this._render(0);
  };

  Cosmos.prototype.setVisible = function (v) {
    this.el.hidden = !v;
    if (!v) { this._stop(); return; }
    this.resize();
    this._measureCover();
    const self = this;
    if (global.setTimeout) global.setTimeout(function () { self._measureCover(); if (!self.playing) self._render(0); }, 0);
    if (!this.playing) this._render(0);
  };

  Cosmos.prototype.setPlaying = function (p) {
    p = !!p;
    if (p === this.playing) return;
    this.playing = p;
    if (p) {
      this.last = 0;
      this._start();
    } else {
      this._stop();
      this._render(0);
    }
  };

  Cosmos.prototype.setFake = function (fake) { this.fake = !!fake; };

  Cosmos.prototype.destroy = function () {
    this.playing = false;
    if (this.raf) { cancelAnimationFrame(this.raf); this.raf = 0; }
    if (this.ro) { this.ro.disconnect(); this.ro = null; }
    if (this.el) this.el.innerHTML = '';
  };

  Cosmos.prototype.clear = function () {
    this.levels = new Array(this.n).fill(0);
    this.bands = new Array(48).fill(0);
    this.energy = this.bass = this.mid = this.high = 0;
    this.kick = 0;
    if (!this.playing) this._render(0);
  };

  Cosmos.prototype.draw = function (levels, timeData, beat, features) {
    this.levels = levels && levels.length ? levels : this.levels;
    if (typeof beat === 'number') this.beat = beat;
    if (features) {
      this.kick = Math.max(this.kick * 0.9, features.kick || 0);
      this.punch = features.punch || 0;
    }
    if (!this.playing) this._render(0);
  };

  Cosmos.prototype._start = function () {
    if (this.raf || this.el.hidden) return;
    this.raf = global.requestAnimationFrame(this._loop);
  };

  Cosmos.prototype._stop = function () {
    if (this.raf) global.cancelAnimationFrame(this.raf);
    this.raf = 0;
  };

  Cosmos.prototype._tick = function (ts) {
    if (!this.playing || this.el.hidden) { this.raf = 0; return; }
    this.raf = global.requestAnimationFrame(this._loop);
    const dt = this.last ? Math.min(0.05, (ts - this.last) / 1000) : 0.016;
    this.last = ts;
    this.t += dt;
    this._render(dt);
  };

  Cosmos.prototype._readBands = function () {
    const lv = this.levels;
    let bass = 0, mid = 0, high = 0, all = 0;
    for (let i = 0; i < 48; i++) {
      const lo = Math.floor(i * lv.length / 48);
      const hi = Math.max(lo + 1, Math.floor((i + 1) * lv.length / 48));
      let s = 0, c = 0;
      for (let j = lo; j < hi && j < lv.length; j++) { s += lv[j] || 0; c++; }
      const v = c ? s / c : 0;
      this.bands[i] = v;
      all += v;
      if (i < 10) bass += v;
      else if (i < 32) mid += v;
      else high += v;
    }
    this.bass += (bass / 10 - this.bass) * 0.22;
    this.mid += (mid / 22 - this.mid) * 0.18;
    this.high += (high / 16 - this.high) * 0.24;
    this.energy += (all / 48 - this.energy) * 0.20;
    this.kick *= 0.90;
  };

  Cosmos.prototype._render = function (dt) {
    const g = this.g;
    if (!g) return;
    this._readBands();
    g.setTransform(this.dpr, 0, 0, this.dpr, 0, 0);
    g.globalCompositeOperation = 'source-over';
    g.globalAlpha = 1;
    g.clearRect(0, 0, this.w, this.h);
    if (this.bg) g.drawImage(this.bg, 0, 0, this.w, this.h);
    this._drawStars();
    this._A = 1;

    const t = this.t;
    const idx = Math.floor(t / DUR) % SCENES.length;
    const local = t % DUR;
    if (local > DUR - FADE) {
      const p = (local - (DUR - FADE)) / FADE;
      this._drawScene(idx, 1 - p);
      this._drawScene((idx + 1) % SCENES.length, p);
      this._drawHud(idx, 1 - p);
      this._drawHud((idx + 1) % SCENES.length, p);
    } else {
      this._drawScene(idx, 1);
      this._drawHud(idx, 1);
    }
    g.globalCompositeOperation = 'source-over';
    g.globalAlpha = 1;
  };

  Cosmos.prototype._drawStars = function () {
    const g = this.g, w = this.w, h = this.h, t = this.t;
    g.globalCompositeOperation = 'lighter';
    for (let i = 0; i < this.stars.length; i++) {
      const s = this.stars[i];
      const tw = 0.55 + 0.45 * Math.sin(t * s.tw + s.ph);
      this._A = 1;
      const x = s.x * w, y = s.y * h;
      this._sprite(s.c, x, y, s.r * 3.8, s.a * tw);
      if (s.big) {
        g.globalAlpha = 0.34 * tw;
        g.strokeStyle = this.palette.cool;
        g.lineWidth = 0.8;
        const arm = s.r * (3.4 + 2.6 * tw);
        g.beginPath(); g.moveTo(x - arm, y); g.lineTo(x + arm, y); g.stroke();
        g.beginPath(); g.moveTo(x, y - arm); g.lineTo(x, y + arm); g.stroke();
      }
    }
    // 偶尔划过的流星：周期由 seed 决定
    const ph = (t + this.seed % 17) % 14;
    if (ph < 0.7) {
      const k = ph / 0.7;
      const x = w * (0.15 + k * 0.7), y = h * (0.18 + k * 0.22);
      g.globalAlpha = (1 - k) * 0.8;
      g.strokeStyle = this.palette.cool;
      g.lineWidth = 1.2;
      g.beginPath();
      g.moveTo(x, y);
      g.lineTo(x - 52, y - 20);
      g.stroke();
    }
  };

  Cosmos.prototype._drawScene = function (i, alpha) {
    if (alpha <= 0.002) return;
    this._A = alpha;
    const g = this.g;
    g.save();
    if (i === 0) this._solar();
    else if (i === 1) this._galaxy();
    else if (i === 2) this._group();
    else if (i === 3) this._virgo();
    else this._laniakea();
    g.restore();
  };

  Cosmos.prototype._spectrumRing = function (cx, cy, r0, len, alpha, rot) {
    const g = this.g, A = this._A;
    g.save();
    g.globalCompositeOperation = 'lighter';
    g.lineCap = 'round';
    const count = 64;
    for (let i = 0; i < count; i++) {
      const v = this.bands[Math.floor(i / count * 48)] || 0;
      const a = rot + i / count * TAU;
      const r1 = r0 + len * (0.10 + 0.90 * v);
      const r2 = r0 + len * (0.02 + 0.14 * v);
      g.globalAlpha = A * alpha * (0.18 + v * 0.82);
      g.strokeStyle = i % 3 === 0 ? this.palette.cool : this.palette.main;
      g.lineWidth = 0.9 + v * 2.2;
      g.beginPath();
      g.moveTo(cx + Math.cos(a) * r2, cy + Math.sin(a) * r2);
      g.lineTo(cx + Math.cos(a) * r1, cy + Math.sin(a) * r1);
      g.stroke();
    }
    g.restore();
  };

  Cosmos.prototype._coverHalo = function (alpha, rot) {
    const c = this.cover || { x: this.w * 0.5, y: this.h * 0.48, r: Math.min(this.w, this.h) * 0.24 };
    const len = Math.max(18, Math.min(44, Math.min(this.w, this.h) * 0.075));
    this._spectrumRing(c.x, c.y, c.r + 12, len, alpha, rot);
    const g = this.g, A = this._A;
    g.save();
    g.globalCompositeOperation = 'lighter';
    g.globalAlpha = A * alpha * 0.42;
    g.strokeStyle = this.palette.cool;
    g.lineWidth = 1;
    g.beginPath(); g.ellipse(c.x, c.y, c.r + 8, c.r + 8, 0, 0, TAU); g.stroke();
    g.restore();
  };

  Cosmos.prototype._inCover = function (x, y, pad) {
    const c = this.cover;
    if (!c) return false;
    const dx = x - c.x, dy = y - c.y, rr = c.r + (pad || 0);
    return dx * dx + dy * dy < rr * rr;
  };

  Cosmos.prototype._blackHole = function (cx, cy, r, alpha, rot, jet) {
    if (r < 1) return;
    const g = this.g, A = this._A, p = this.palette;
    g.save();
    g.globalCompositeOperation = 'lighter';
    this._sprite('violet', cx, cy, r * 11, alpha * (0.10 + this.energy * 0.12));
    this._sprite('cyan', cx, cy, r * 5.5, alpha * 0.10);

    // 吸积盘：沿椭圆轨道运动的高温粒子
    for (let i = 0; i < 30; i++) {
      const a = rot * 1.4 + i / 30 * TAU;
      const rr = r * (1.35 + 0.28 * Math.sin(a * 3 + rot));
      const x = cx + Math.cos(a) * rr;
      const y = cy + Math.sin(a) * rr * 0.30;
      this._sprite(i % 4 ? 'rose' : 'gold', x, y, r * (0.34 + 0.22 * Math.sin(a * 5)), alpha * 0.55);
    }
    // 光子环
    g.globalAlpha = A * alpha * 0.92;
    g.strokeStyle = p.hot;
    g.lineWidth = Math.max(1.1, r * 0.10);
    g.beginPath(); g.arc(cx, cy, r * 1.02, 0, TAU); g.stroke();
    g.globalAlpha = A * alpha * 0.48;
    g.strokeStyle = p.cool;
    g.lineWidth = Math.max(0.8, r * 0.05);
    g.beginPath(); g.arc(cx, cy, r * 1.55, -2.75, -0.35); g.stroke();
    g.beginPath(); g.arc(cx, cy, r * 1.55, 0.35, 2.75); g.stroke();

    if (jet) {
      const jw = r * 0.55, jl = r * 5.4;
      const lg = g.createLinearGradient(cx, cy - jl, cx, cy);
      lg.addColorStop(0, rgba(p.cool, 0));
      lg.addColorStop(0.65, rgba(p.cool, 0.18));
      lg.addColorStop(1, rgba(p.hot, 0.55));
      g.fillStyle = lg;
      g.globalAlpha = A * alpha;
      g.beginPath();
      g.moveTo(cx - jw, cy - jl); g.lineTo(cx + jw, cy - jl);
      g.lineTo(cx + jw * 0.16, cy); g.lineTo(cx - jw * 0.16, cy);
      g.closePath(); g.fill();
      g.save(); g.scale(1, -1); g.translate(0, -cy * 2);
      g.beginPath();
      g.moveTo(cx - jw * 0.7, cy - jl * 0.55); g.lineTo(cx + jw * 0.7, cy - jl * 0.55);
      g.lineTo(cx + jw * 0.10, cy); g.lineTo(cx - jw * 0.10, cy);
      g.closePath(); g.fill();
      g.restore();
    }

    // 黑洞本体：留出纯黑视界，外面一圈弯曲星光
    g.globalCompositeOperation = 'source-over';
    g.globalAlpha = A * alpha;
    g.fillStyle = '#000';
    g.beginPath(); g.arc(cx, cy, r * 0.94, 0, TAU); g.fill();
    g.restore();
  };

  Cosmos.prototype._solar = function () {
    const g = this.g, w = this.w, h = this.h, t = this.t, p = this.palette;
    const S = Math.min(w * 0.9, h * 1.18);
    const c = this.cover || { x: w * 0.5, y: h * 0.48, r: Math.min(w, h) * 0.24 };
    const cx = c.x, cy = c.y;
    const sunR = c.r * (0.24 + this.bass * 0.035 + this.kick * 0.05);

    g.globalCompositeOperation = 'lighter';
    this._sprite('gold', cx, cy, c.r * (1.45 + this.energy * 0.25), 0.10);

    // 轨道
    g.globalCompositeOperation = 'source-over';
    g.strokeStyle = p.cool;
    for (let i = 0; i < this.planets.length; i++) {
      const oa = c.r * (1.03 + i * 0.115);
      g.globalAlpha = this._A * 0.18;
      g.lineWidth = 0.8;
      g.beginPath(); g.ellipse(cx, cy, oa, oa * 0.50, 0, 0, TAU); g.stroke();
    }

    // 小行星带
    g.globalCompositeOperation = 'lighter';
    for (let i = 0; i < this.belt.length; i++) {
      const b = this.belt[i];
      const a = b.ph + t * b.sp * (1 + this.mid * 0.12);
      this._sprite('white', cx + Math.cos(a) * b.a * S, cy + Math.sin(a) * b.b * S, b.s * 2.1, b.al);
    }

    // 太阳日冕由封面光晕承担，绕着唱片封面燃烧
    this._coverHalo(0.95, t * 0.16);
    const pulse = 0.5 + 0.5 * Math.sin(t * 2.2);
    g.globalCompositeOperation = 'lighter';
    g.globalAlpha = this._A * (0.52 + pulse * 0.16);
    g.strokeStyle = p.hot;
    g.lineWidth = 1.6 + pulse * 1.8;
    g.beginPath(); g.ellipse(cx, cy, c.r + 5 + pulse * 2, c.r + 5 + pulse * 2, 0, 0, TAU); g.stroke();

    // 太阳本体
    const gr = g.createRadialGradient(cx, cy, 0, cx, cy, sunR * 1.8);
    gr.addColorStop(0, '#fffbe8');
    gr.addColorStop(0.24, p.hot);
    gr.addColorStop(0.55, p.main);
    gr.addColorStop(0.82, rgba('#ff6b35', 0.4));
    gr.addColorStop(1, rgba('#ff6b35', 0));
    g.globalAlpha = this._A;
    g.fillStyle = gr;
    g.beginPath(); g.arc(cx, cy, sunR * 1.8, 0, TAU); g.fill();
    g.globalCompositeOperation = 'lighter';
    this._sprite('gold', cx, cy, sunR * 5.6, 0.32);

    // 行星与拖尾
    for (let i = 0; i < this.planets.length; i++) {
      const pl = this.planets[i];
      const a = pl.ph + t * pl.speed * (1 + this.bass * 0.32);
      const oa = c.r * (1.03 + i * 0.115);
      const x = cx + Math.cos(a) * oa;
      const y = cy + Math.sin(a) * oa * 0.50;
      const size = Math.max(2.6, pl.size * S * 1.45 * (1 + this.mid * 0.18));
      g.globalCompositeOperation = 'lighter';
      g.globalAlpha = this._A * 0.34;
      g.strokeStyle = p.cool;
      g.lineWidth = 1.1;
      g.beginPath();
      g.arc(cx, cy, 1, 0, 0);
      g.stroke();
      g.beginPath();
      g.ellipse(cx, cy, oa, oa * 0.50, 0, a - 0.45, a);
      g.stroke();
      this._sprite(pl.c, x, y, size * 5.5, 0.28);
      g.globalAlpha = this._A;
      g.fillStyle = pl.c === 'gold' ? '#ffd27a' : pl.c === 'rose' ? '#ff9eaa' : pl.c === 'cyan' ? '#9be9ff' : '#c9b8ff';
      g.beginPath(); g.arc(x, y, size, 0, TAU); g.fill();
      if (pl.ring) {
        g.globalAlpha = this._A * 0.72;
        g.strokeStyle = '#ffe0a1';
        g.lineWidth = 1.2;
        g.beginPath(); g.ellipse(x, y, size * 2.4, size * 0.7, -0.35, 0, TAU); g.stroke();
      }
      if (pl.moon) {
        const ma = a * 7;
        this._sprite('white', x + Math.cos(ma) * size * 2.4, y + Math.sin(ma) * size * 1.1, size * 0.9, 0.8);
      }
    }

    // 彗星：离心轨道 + 背向太阳的尘埃尾
    const ca = this.comet.ph + t * this.comet.sp * (1 + this.high * 0.25);
    const cx2 = cx + Math.cos(ca) * this.comet.a * c.r * 4.8;
    const cy2 = cy + Math.sin(ca) * this.comet.b * c.r * 4.8;
    const away = Math.atan2(cy2 - cy, cx2 - cx);
    g.globalCompositeOperation = 'lighter';
    for (let k = 0; k < 16; k++) {
      const q = k / 16;
      this._sprite(k % 2 ? 'cyan' : 'white',
        cx2 - Math.cos(away) * q * S * 0.12 + (this.rand() - 0.5) * 3,
        cy2 - Math.sin(away) * q * S * 0.12 + (this.rand() - 0.5) * 3,
        (1 - q) * 3.2 + 0.8, (1 - q) * 0.62);
    }
    this._sprite('white', cx2, cy2, 9, 0.9);

    // 远处黑洞
    this._blackHole(w * 0.875, h * 0.20, S * 0.040, 0.95, t * 0.30, false);
  };

  Cosmos.prototype._spiralGlow = function (cx, cy, R, rot, alpha, arms) {
    const g = this.g, A = this._A, p = this.palette;
    g.save();
    g.translate(cx, cy);
    g.rotate(rot);
    g.scale(1, 0.46);
    g.globalCompositeOperation = 'lighter';
    g.lineCap = 'round';
    arms = arms || 4;
    for (let arm = 0; arm < arms; arm++) {
      for (let pass = 0; pass < 2; pass++) {
        g.beginPath();
        for (let k = 0; k <= 48; k++) {
          const q = k / 48;
          const rr = R * (0.07 + 0.93 * q);
          const aa = arm * TAU / arms + q * 4.6;
          const x = Math.cos(aa) * rr, y = Math.sin(aa) * rr;
          if (k === 0) g.moveTo(x, y); else g.lineTo(x, y);
        }
        g.strokeStyle = arm % 2 ? p.cool : p.violet;
        g.globalAlpha = A * alpha * (pass === 0 ? 0.055 : 0.16);
        g.lineWidth = pass === 0 ? 16 : 4.2;
        g.stroke();
      }
    }
    g.restore();
  };

  Cosmos.prototype._galaxyCloud = function (cx, cy, R, rot, alpha, cloud, stretch) {
    const g = this.g, A = this._A;
    g.save();
    g.translate(cx, cy);
    g.rotate(rot);
    g.scale(1, stretch || 1);
    g.globalCompositeOperation = 'lighter';
    for (let i = 0; i < cloud.length; i++) {
      const s = cloud[i];
      const tw = 0.72 + 0.28 * Math.sin(this.t * s.tw + i);
      this._sprite(s.c, s.x * R, s.y * R, s.s * 4.2, alpha * Math.min(1, s.a * 1.55) * tw);
    }
    g.restore();
  };

  Cosmos.prototype._galaxy = function () {
    const g = this.g, w = this.w, h = this.h, t = this.t, p = this.palette;
    const c = this.cover || { x: w * 0.5, y: h * 0.48, r: Math.min(w, h) * 0.24 };
    const cx = c.x, cy = c.y;
    const R = c.r * 2.25;
    const rot = t * (0.020 + this.mid * 0.012);

    g.globalCompositeOperation = 'lighter';
    this._sprite('violet', cx, cy, R * 1.45, 0.07 + this.energy * 0.05);
    // 旋臂上的大块星云，保证封面之外能看到银河结构
    for (let k = 0; k < 6; k++) {
      const a = rot + k * 1.25;
      const rr = R * (0.58 + (k % 3) * 0.13);
      this._sprite(k % 2 ? 'cyan' : 'violet', cx + Math.cos(a) * rr, cy + Math.sin(a) * rr * 0.55, R * 0.62, 0.16);
    }
    this._spiralGlow(cx, cy, R, rot, 1, 4);
    this._galaxyCloud(cx, cy, R, rot, 1, this.milky, 1);
    for (let k = 0; k < 46; k++) {
      const q = 0.18 + Math.random() * 0.78;
      const arm = k % 4;
      const aa = rot + arm * TAU / 4 + q * 4.6;
      const rr = R * q;
      const x = cx + Math.cos(aa) * rr;
      const y = cy + Math.sin(aa) * rr * 0.46;
      this._sprite(k % 3 ? 'cyan' : 'rose', x, y, 6 + Math.random() * 9, 0.45);
    }
    this._sprite('gold', cx, cy, R * 0.52, 0.4);
    this._sprite('white', cx, cy, R * 0.18, 0.8);

    // 银心黑洞：人马座 A*
    this._blackHole(cx, cy, R * 0.045, 0.95, t * 0.5, false);
    this._coverHalo(0.72, -t * 0.12);

    // 太阳系标记：位于一条旋臂上，随银河一起转
    const a = this.solarMark.a + rot;
    const mx = cx + Math.cos(a) * R * 0.82;
    const my = cy + Math.sin(a) * R * 0.47;
    const pulse = 0.55 + 0.45 * Math.sin(t * 2.4);
    g.globalAlpha = this._A * 0.9;
    g.strokeStyle = p.cool;
    g.lineWidth = 1.2;
    g.beginPath(); g.arc(mx, my, 5 + pulse * 3, 0, TAU); g.stroke();
    this._sprite('cyan', mx, my, 11, 0.8);
    if (w > 520) {
      g.globalAlpha = this._A * 0.75;
      g.fillStyle = p.cool;
      g.font = '600 10px -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif';
      g.textAlign = 'left';
      g.fillText('太阳系', mx + 10, my + 3);
    }

    // 远处一个正在吞噬星光的黑洞
    this._blackHole(w * 0.86, h * 0.19, Math.min(w, h) * 0.045, 0.9, t * 0.28, false);
  };

  Cosmos.prototype._group = function () {
    const g = this.g, w = this.w, h = this.h, t = this.t, p = this.palette;
    const c = this.cover || { x: w * 0.5, y: h * 0.48, r: Math.min(w, h) * 0.24 };
    const cr = c.r;
    const rot0 = t * 0.020;

    // 本星系群共同质心的轨道
    g.globalCompositeOperation = 'source-over';
    g.strokeStyle = p.cool;
    g.globalAlpha = this._A * 0.18;
    g.lineWidth = 0.9;
    g.beginPath(); g.ellipse(c.x, c.y, cr * 2.15, cr * 1.7, -0.16, 0, TAU); g.stroke();

    g.globalCompositeOperation = 'lighter';
    this._sprite('violet', c.x, c.y, cr * 2.8, 0.06);
    this._coverHalo(0.55, rot0 * 0.6);

    // 三大星系：围绕封面排布，避免被封面完全挡住
    const gals = [
      { x: c.x - cr * 1.45, y: c.y + cr * 0.20, R: cr * 0.94, rot: this.group[0].rot, spin: this.group[0].spin, cloud: this.group[0].cloud, bh: false },
      { x: c.x + cr * 1.34, y: c.y - cr * 0.32, R: cr * 1.02, rot: this.group[1].rot, spin: this.group[1].spin, cloud: this.group[1].cloud, bh: true },
      { x: c.x + cr * 1.02, y: c.y + cr * 1.22, R: cr * 0.44, rot: this.group[2].rot, spin: this.group[2].spin, cloud: this.group[2].cloud, bh: false }
    ];
    for (let i = 0; i < gals.length; i++) {
      const gal = gals[i];
      const rr = gal.R;
      this._sprite('cyan', gal.x, gal.y, rr * 1.45, 0.10);
      this._spiralGlow(gal.x, gal.y, rr, gal.rot + t * gal.spin, 0.95, i === 1 ? 2 : 4);
      this._galaxyCloud(gal.x, gal.y, rr, gal.rot + t * gal.spin, 1, gal.cloud, 0.55);
      this._sprite('gold', gal.x, gal.y, rr * 0.62, 0.55);
      this._sprite('white', gal.x, gal.y, rr * 0.20, 0.9);
      if (gal.bh) this._blackHole(gal.x, gal.y, rr * 0.06, 0.5, t * 0.4, false);
    }

    // 银河系 ↔ 仙女座 潮汐桥
    const A = gals[0], B = gals[1];
    g.globalCompositeOperation = 'lighter';
    g.strokeStyle = p.cool;
    g.globalAlpha = this._A * 0.22;
    g.lineWidth = 1.4;
    const mx = c.x - cr * 0.04, my = c.y + cr * 0.42;
    g.beginPath(); g.moveTo(A.x, A.y); g.quadraticCurveTo(mx, my, B.x, B.y); g.stroke();
    for (let i = 0; i < 22; i++) {
      const q = (i / 22 + t * 0.035) % 1;
      const ix = (1 - q) * (1 - q) * A.x + 2 * (1 - q) * q * mx + q * q * B.x;
      const iy = (1 - q) * (1 - q) * A.y + 2 * (1 - q) * q * my + q * q * B.y;
      this._sprite(i % 2 ? 'white' : 'cyan', ix, iy, 3.2, 0.65);
    }

    // 矮星系：沿共同质心散开
    for (let i = 0; i < this.dwarfs.length; i++) {
      const d = this.dwarfs[i];
      const a = d.ph + t * d.sp;
      const rr = cr * (1.25 + Math.abs(d.x) * 4.4);
      const x = c.x + Math.cos(a) * rr;
      const y = c.y + Math.sin(a) * rr * 0.72;
      if (this._inCover(x, y, 6)) continue;
      this._sprite(d.c, x, y, Math.max(12, d.r * cr * 22), 0.5);
      this._sprite('white', x, y, 2.8, 0.6);
    }

    this._blackHole(w * 0.86, h * 0.19, Math.min(w, h) * 0.042, 0.85, t * 0.28, true);
  };

  Cosmos.prototype._virgo = function () {
    const g = this.g, w = this.w, h = this.h, t = this.t, p = this.palette;
    const S = Math.min(w, h);
    const c = this.cover || { x: w * 0.5, y: h * 0.48, r: S * 0.24 };
    const mem = this.virgo.members;
    const px = function (m) { return { x: m.x * w, y: m.y * h }; };

    // 超星系团纤维
    g.globalCompositeOperation = 'lighter';
    g.lineCap = 'round';
    for (let i = 0; i < this.virgo.links.length; i++) {
      const link = this.virgo.links[i];
      const a = px(mem[link[0]]), b = px(mem[link[1]]);
      const mx = (a.x + b.x) / 2 - (b.y - a.y) * link[2];
      const my = (a.y + b.y) / 2 + (b.x - a.x) * link[2];
      g.globalAlpha = this._A * 0.17;
      g.strokeStyle = i % 3 ? p.violet : p.cool;
      g.lineWidth = 1.1;
      g.beginPath(); g.moveTo(a.x, a.y); g.quadraticCurveTo(mx, my, b.x, b.y); g.stroke();
      if (i % 2 === 0) {
        const q = (t * 0.03 + i * 0.17) % 1;
        const qx = (1 - q) * (1 - q) * a.x + 2 * (1 - q) * q * mx + q * q * b.x;
        const qy = (1 - q) * (1 - q) * a.y + 2 * (1 - q) * q * my + q * q * b.y;
        this._sprite('white', qx, qy, 2.6, 0.55);
      }
    }

    // 星系
    for (let i = 0; i < mem.length; i++) {
      const m = mem[i];
      if (m.core) continue;
      const x = m.x * w, y = m.y * h;
      if (this._inCover(x, y, 8)) continue;
      const R = m.r * S;
      this._sprite(m.c, x, y, Math.max(14, R * 15), 0.55);
      if (m.spiral) this._spiralGlow(x, y, R * 2.2, m.rot + t * m.spin, 0.75, 2);
      if (m.cloud) this._galaxyCloud(x, y, R * 1.5, m.rot + t * m.spin, 1, m.cloud, 0.55);
      g.globalCompositeOperation = 'lighter';
      this._sprite('white', x, y, Math.max(2.8, R * 1.1), 0.9);
    }

    // 中心巨椭圆 M87 与喷流（位于封面右上方，不被遮挡）
    const core = px(mem[0]);
    this._sprite('gold', core.x, core.y, S * 0.30, 0.5);
    this._sprite('violet', core.x, core.y, S * 0.58, 0.18);
    this._blackHole(core.x, core.y, S * 0.030, 0.98, t * 0.4, true);
    this._spectrumRing(core.x, core.y, S * 0.085, S * (0.12 + this.energy * 0.04), 0.8, t * 0.06);
    this._coverHalo(0.58, t * 0.05);

    this._blackHole(w * 0.14, h * 0.19, S * 0.032, 0.75, t * 0.24, false);
  };

  Cosmos.prototype._laniakea = function () {
    const g = this.g, w = this.w, h = this.h, t = this.t, p = this.palette;
    const S = Math.min(w, h);
    const c = this.cover || { x: w * 0.5, y: h * 0.48, r: S * 0.24 };
    const nodes = this.lania.nodes, edges = this.lania.edges;
    const ax = this.lania.attractor.x * w, ay = this.lania.attractor.y * h;

    g.globalCompositeOperation = 'lighter';
    this._sprite('violet', ax, ay, S * 1.5, 0.14 + this.energy * 0.07);
    this._sprite('cyan', ax, ay, S * 0.62, 0.12);

    // 宇宙网：节点之间的弯曲纤维
    for (let i = 0; i < edges.length; i++) {
      const e = edges[i];
      const a = nodes[e[0]], b = nodes[e[1]];
      const x1 = a.x * w, y1 = a.y * h, x2 = b.x * w, y2 = b.y * h;
      const mx = (x1 + x2) / 2 - (y2 - y1) * e[2];
      const my = (y1 + y2) / 2 + (x2 - x1) * e[2];
      g.globalAlpha = this._A * 0.30;
      g.strokeStyle = i % 4 === 0 ? p.main : (i % 3 ? p.violet : p.cool);
      g.lineWidth = 1.3 + (i % 5) * 0.22;
      g.beginPath(); g.moveTo(x1, y1); g.quadraticCurveTo(mx, my, x2, y2); g.stroke();

      // 沿纤维流向巨引源的星系流
      for (let k = 0; k < 2; k++) {
        const q = (t * 0.038 + e[3] + k / 2 + i * 0.01) % 1;
        const qx = (1 - q) * (1 - q) * x1 + 2 * (1 - q) * q * mx + q * q * x2;
        const qy = (1 - q) * (1 - q) * y1 + 2 * (1 - q) * q * my + q * q * y2;
        this._sprite(k ? 'cyan' : 'gold', qx, qy, 3.0 + this.high * 4, 0.65);
      }
    }

    // 从外圈指向巨引源的长流线：龙蛇一样的光带
    for (let i = 0; i < 12; i++) {
      const a = i / 12 * TAU + 0.2;
      const rr = 0.34 + (i % 3) * 0.07;
      const x1 = (0.5 + Math.cos(a) * rr) * w;
      const y1 = (0.52 + Math.sin(a) * rr * 0.78) * h;
      const mx = (x1 + ax) / 2 + Math.sin(a) * S * 0.16;
      const my = (y1 + ay) / 2 - Math.cos(a) * S * 0.12;
      g.globalAlpha = this._A * 0.34;
      g.strokeStyle = i % 2 ? p.cool : p.violet;
      g.lineWidth = 1.7;
      g.beginPath(); g.moveTo(x1, y1); g.quadraticCurveTo(mx, my, ax, ay); g.stroke();
      for (let k = 0; k < 3; k++) {
        const q = (t * 0.050 + i * 0.11 + k / 3) % 1;
        const qx = (1 - q) * (1 - q) * x1 + 2 * (1 - q) * q * mx + q * q * ax;
        const qy = (1 - q) * (1 - q) * y1 + 2 * (1 - q) * q * my + q * q * ay;
        this._sprite(k === 0 ? 'gold' : 'cyan', qx, qy, 3.0 + this.bass * 5, 0.62);
      }
    }

    // 一条横贯宇宙网的星系长河，像龙蛇一样缓慢游动
    g.globalAlpha = this._A * 0.16;
    g.strokeStyle = p.cool;
    g.lineWidth = 7;
    g.beginPath();
    for (let k = 0; k <= 40; k++) {
      const q = k / 40;
      const x = q * w;
      const y = h * (0.68 + 0.11 * Math.sin(q * 7.2 + t * 0.08));
      if (k === 0) g.moveTo(x, y); else g.lineTo(x, y);
    }
    g.stroke();
    g.globalAlpha = this._A * 0.30;
    g.lineWidth = 1.3;
    g.stroke();
    for (let k = 0; k < 34; k++) {
      const q = (k / 34 + t * 0.012) % 1;
      const x = q * w;
      const y = h * (0.68 + 0.11 * Math.sin(q * 7.2 + t * 0.08));
      if (this._inCover(x, y, 8)) continue;
      this._sprite(k % 3 ? 'cyan' : 'gold', x, y, 4 + (k % 5) * 1.8, 0.5);
    }

    // 节点星系团
    for (let i = 0; i < nodes.length; i++) {
      const nd = nodes[i];
      const x = nd.x * w, y = nd.y * h;
      if (this._inCover(x, y, 8)) continue;
      const rr = nd.r * S;
      this._sprite(nd.c, x, y, Math.max(14, rr * 14), 0.52);
      for (let k = 0; k < 5; k++) {
        const a = nd.ph + k * 1.7 + t * 0.03;
        this._sprite(k % 2 ? 'white' : nd.c, x + Math.cos(a) * rr * 0.9, y + Math.sin(a) * rr * 0.55, 3.4, 0.8);
      }
    }

    // 巨引源：拉尼亚凯亚引力中心
    this._spectrumRing(ax, ay, S * 0.11, S * (0.14 + this.energy * 0.04), 0.85, t * 0.09);
    this._sprite('gold', ax, ay, S * 0.26, 0.38);
    this._blackHole(ax, ay, S * 0.042, 1, t * 0.18, true);
    this._coverHalo(0.48, -t * 0.06);
    this._blackHole(w * 0.14, h * 0.19, S * 0.024, 0.62, t * 0.30, false);
  };

  Cosmos.prototype._drawHud = function (i, alpha) {
    if (alpha <= 0.02) return;
    const g = this.g, w = this.w, p = this.palette;
    const s = SCENES[i];
    if (w < 520 || this.h < 210) {
      if (w < 240 || this.h < 90) return;
      g.save();
      g.globalAlpha = this._A = alpha * 0.78;
      g.textAlign = 'right';
      g.fillStyle = p.cool;
      g.font = '600 9px ui-monospace, SFMono-Regular, Menlo, monospace';
      g.fillText('0' + (i + 1) + ' / 05  ' + s.name, w - 12, this.h - 9);
      g.restore();
      this._A = 1;
      return;
    }
    g.save();
    g.globalAlpha = this._A = alpha;
    g.textAlign = 'right';
    g.fillStyle = p.cool;
    g.font = '600 9.5px ui-monospace, SFMono-Regular, Menlo, monospace';
    g.fillText('0' + (i + 1) + ' / 05   ' + s.scale, w - 18, 20);
    g.fillStyle = p.hot;
    g.font = '700 16px -apple-system, BlinkMacSystemFont, "Segoe UI", sans-serif';
    g.fillText(s.name, w - 18, 42);
    g.fillStyle = rgba(p.cool, 0.52);
    g.font = '500 8.5px ui-monospace, SFMono-Regular, Menlo, monospace';
    g.fillText(s.en, w - 18, 56);
    g.restore();
    this._A = 1;
  };

  global.MPCosmos = { Cosmos: Cosmos, SCENES: SCENES };
})(window);

/* 防御性自注册：即使打包时漏掉 builtin-cosmos.js，宇宙渲染器也能出现在频谱列表里。 */
(function (global) {
  'use strict';
  if (!global.MPViz || global.MPViz.has('cosmos')) return;
  global.MPViz.register({
    id: 'cosmos',
    label: '宇宙星海',
    labelEn: 'Cosmic Ocean',
    group: '宇宙', groupEn: 'Cosmos', groupOrder: 10, order: 10,
    stageClass: 'viz-cosmos-on', source: 'builtin',
    description: '从太阳系到拉尼亚凯亚的宇宙旅程',
    create: function (el, n) { return new global.MPCosmos.Cosmos(el, n); }
  });
  if (!global.MPViz.defaultId) global.MPViz.setDefault('cosmos');
})(window);
