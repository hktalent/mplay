/* mplay · 极光粒子圣诞树（xmas）
 *
 * 灵感来自 GPU 粒子圣诞树那类作品：一棵立着的圆锥形粒子树，枝条沿螺旋缠绕，
 * 顶上五角星，树身挂着会呼吸的装饰球，天上极光、地上雪、空中落雪。
 *
 * 为什么是 Canvas 2D 而不是 Three.js：
 *   - 这个插件要能在老 Safari 16 / 老 iPad 上跑，WebGL 版本要么起不来、要么掉帧；
 *   - 粒子全部走「预渲染光斑贴图 + drawImage」，不用 shadowBlur、不用逐帧建渐变，
 *     每帧只做一次深度排序 + 一次贴图，2000 多粒子也能稳在 60fps；
 *   - 不占一个 iframe，切走就停，切回来重建场景。
 *
 * 跟音乐的对应关系：
 *   频谱分 6 层，每层管树的一段半径 → 声音一来，整棵树由下往上鼓起来；
 *   底鼓 → 树整体弹跳 + 地面光晕扩散；节拍 → 自转加速；踩镲 → 雪下落更快。
 */
(function (global) {
  'use strict';
  if (!global.MPViz) return;

  var TAU = Math.PI * 2;

  // 极光色带：青绿 → 冰蓝 → 紫 → 品红 → 暖金；索引按离树顶的远近取
  var AURORA = [
    [70, 255, 200],
    [96, 210, 255],
    [150, 138, 255],
    [255, 128, 208],
    [255, 216, 138]
  ];
  var BALLS = [
    [255, 92, 92],
    [255, 206, 96],
    [120, 220, 255],
    [190, 130, 255]
  ];

  var TIERS = 6;          // 树分层：频谱也按这 6 层分配
  var SPRITE = 32;        // 预渲染光斑边长（像素）

  function clamp(v, a, b) { return v < a ? a : (v > b ? b : v); }
  function rnd(a, b) { return a + Math.random() * (b - a); }

  // 一张「白心 + 颜色光晕」的光斑，之后所有粒子都靠 drawImage 缩放贴它
  function makeSprite(rgb, hot) {
    var c = document.createElement('canvas');
    c.width = c.height = SPRITE;
    var g = c.getContext('2d');
    var r = SPRITE / 2;
    var grd = g.createRadialGradient(r, r, 0, r, r, r);
    // hot=1 时核心接近白（树顶星、装饰球），普通粒子只把颜色提亮一点
    var k = hot ? 0.86 : 0.24;
    var core = [
      Math.round(rgb[0] + (255 - rgb[0]) * k),
      Math.round(rgb[1] + (255 - rgb[1]) * k),
      Math.round(rgb[2] + (255 - rgb[2]) * k)
    ];
    var c1 = rgb.join(',');
    grd.addColorStop(0, 'rgba(' + core.join(',') + ',0.98)');
    grd.addColorStop(0.16, 'rgba(' + c1 + ',0.92)');
    grd.addColorStop(0.42, 'rgba(' + c1 + ',0.44)');
    grd.addColorStop(1, 'rgba(' + c1 + ',0)');
    g.fillStyle = grd;
    g.fillRect(0, 0, SPRITE, SPRITE);
    return c;
  }

  function Xmas(el, n, ctx) {
    this.el = el;
    this.n = n || 48;
    this.t = 0;
    this.yaw = 0;
    this.kick = 0;
    this.beat = 0;
    this.hat = 0;
    this.snare = 0;
    this.playing = false;
    this.fake = false;
    this.enabled = true;
    this.tierE = [];
    for (var i = 0; i < TIERS; i++) this.tierE.push(0);

    var p = (ctx && ctx.params) || {};
    this.pSp = clamp(Number(p.spin) || 1, 0.15, 3);
    this.pDensity = clamp(Number(p.density) || 1, 0.4, 2);
    this.pSnow = clamp(p.snow == null ? 1 : Number(p.snow), 0, 2);
    this.pStars = clamp(p.stars == null ? 1 : Number(p.stars), 0, 2);

    this.sprites = [];
    for (var s = 0; s < AURORA.length; s++) this.sprites.push(makeSprite(AURORA[s], 0));
    this.ballSprites = [];
    for (var b = 0; b < BALLS.length; b++) this.ballSprites.push(makeSprite(BALLS[b], 1));
    this.white = makeSprite([255, 250, 232], 1);

    el.hidden = true;
    el.innerHTML = '';
    var cv = document.createElement('canvas');
    cv.className = 'viz-canvas';
    el.appendChild(cv);
    this.cv = cv;
    this.g = cv.getContext('2d');

    this.build();
    var self = this;
    // 拖一下就能自己转树：鼠标和触摸都走 pointer 事件，不碰摄像头、不要权限
    var drag = null;
    cv.addEventListener('pointerdown', function (ev) {
      drag = { x: ev.clientX, yaw: self.yaw };
      if (cv.setPointerCapture) { try { cv.setPointerCapture(ev.pointerId); } catch (e) {} }
    });
    cv.addEventListener('pointermove', function (ev) {
      if (!drag) return;
      self.yaw = drag.yaw + (ev.clientX - drag.x) * 0.012;
    });
    var end = function () { drag = null; };
    cv.addEventListener('pointerup', end);
    cv.addEventListener('pointercancel', end);
    cv.addEventListener('pointerleave', end);
    if (global.ResizeObserver) {
      this.ro = new ResizeObserver(function () { self.build(); });
      this.ro.observe(el);
    }
  }

  /* ── 建场景 ─────────────────────────────────────────────
     全部几何一次算好存进 typed array，每帧只做「绕 Y 转 + 投影 + 贴图」。
     粒子数按容器面积给，手机上少、大屏多，避免小框里堆几千个白点。 */
  Xmas.prototype.build = function () {
    var r = this.el.getBoundingClientRect();
    var dpr = Math.min(2, global.devicePixelRatio || 1);
    var w = Math.max(80, Math.round(r.width));
    var h = Math.max(60, Math.round(r.height));
    this.w = w; this.h = h; this.dpr = dpr;
    this.cv.width = Math.round(w * dpr);
    this.cv.height = Math.round(h * dpr);
    this.g.setTransform(dpr, 0, 0, dpr, 0, 0);

    var cx = w / 2;
    this.cx = cx;
    this.ground = h * 0.9;
    this.treeH = Math.min(h * 0.70, w * 0.98);   // 窄框里靠宽度收一点，树不会被压成一根针
    this.R = Math.min(w * 0.33, h * 0.345);
    this.fov = this.R * 2.9;

    var area = w * h;
    var budget = clamp(Math.round(area / 780), 780, 2600) * this.pDensity;
    var branchCount = Math.round(budget * 0.86);
    var ribbonCount = Math.round(clamp(budget * 0.26, 220, 760));
    this.ballCount = 18;
    this.snowCount = Math.round(clamp(area / 9000, 40, 140) * this.pSnow);
    this.starCount = Math.round(70 * this.pStars);

    this.branch = [];
    var i, hh, ang, rad;
    for (i = 0; i < branchCount; i++) {
      hh = Math.pow(Math.random(), 0.62);                 // 下密上疏
      var tier = Math.min(TIERS - 1, Math.floor(hh * TIERS));
      var tierT = hh * TIERS - tier;
      // 圆锥包络：每层收一下，剪影带点「裙边」才像树
      var env = Math.pow(1 - hh, 1.02) * (0.95 - 0.07 * Math.sin(tierT * Math.PI));
      // 20% 贴在包络线上当轮廓，其余填进内部——
      // 之前所有点都沿同一条角度爬坡，剪影就成了一根绳，这里必须打散角度
      var shell = Math.random() < 0.44;
      var fill = shell ? rnd(0.98, 1.02) : 0.42 + 0.56 * Math.sqrt(Math.random());
      rad = env * fill;
      ang = Math.random() * TAU;
      this.branch.push({
        h: hh,
        a: ang,
        r: clamp(rad, 0.02, 1),
        tier: tier,
        size: rnd(2.4, 4.2) * (0.8 + 0.34 * (1 - hh)),
        bright: rnd(0.62, 1),
        tw: rnd(0, TAU),
        tws: rnd(0.6, 1.9)
      });
    }

    // 螺旋灯带：一圈圈往上绕的亮灯，跟着时间快速爬坡
    this.ribbon = [];
    for (i = 0; i < ribbonCount; i++) {
      hh = i / (ribbonCount - 1);
      this.ribbon.push({
        h: hh,
        a: hh * 6.4 * TAU,
        r: Math.pow(1 - hh, 1.04) * 0.99,
        size: rnd(1.5, 2.3),
        hue: hh
      });
    }

    // 装饰球：固定挂在树身表面，响度/军鼓来了会亮一下
    this.balls = [];
    for (i = 0; i < this.ballCount; i++) {
      hh = rnd(0.08, 0.93);
      this.balls.push({
        h: hh,
        a: rnd(0, TAU),
        r: Math.pow(1 - hh, 1.1) * rnd(0.86, 0.99),
        size: rnd(3.6, 6.0),
        spr: i % BALLS.length,
        ph: rnd(0, TAU)
      });
    }

    // 雪：三层视差，靠 size/alpha/speed 拉开
    this.snow = [];
    for (i = 0; i < this.snowCount; i++) {
      this.snow.push({
        x: Math.random() * w,
        y: Math.random() * h,
        z: rnd(0.35, 1),
        sp: rnd(7, 26),
        ph: rnd(0, TAU),
        sw: rnd(0.4, 1.6)
      });
    }

    // 星空
    this.stars = [];
    for (i = 0; i < this.starCount; i++) {
      this.stars.push({
        x: Math.random() * w,
        y: Math.random() * h * 0.72,
        s: rnd(0.5, 1.5),
        ph: rnd(0, TAU)
      });
    }

    // 每帧要排序，索引和缓冲都复用，不在帧里分配
    var total = this.branch.length + this.ribbon.length + this.balls.length + 120;
    this.order = new Int32Array(total);
    this.depth = new Float32Array(total);
    this.sortBuf = new Int32Array(total);

    this.bg = null;
    this.aurora = this.buildAurora(w, h);
  };

  // 极光底：一张半屏离屏图，每帧只做整体平移 + 呼吸透明度，不逐帧建渐变
  Xmas.prototype.buildAurora = function (w, h) {
    var cw = Math.max(32, Math.round(w / 4));
    var ch = Math.max(24, Math.round(h / 4));
    var c = document.createElement('canvas');
    c.width = cw; c.height = ch;
    var g = c.getContext('2d');
    g.clearRect(0, 0, cw, ch);
    var bands = [
      [0.28, 0.30, [60, 255, 190], 0.55],
      [0.62, 0.42, [80, 170, 255], 0.42],
      [0.44, 0.60, [150, 110, 255], 0.30]
    ];
    for (var i = 0; i < bands.length; i++) {
      var b = bands[i];
      var x = cw * b[0], y = ch * b[1], rr = Math.max(cw, ch) * 0.55;
      var grd = g.createRadialGradient(x, y, 0, x, y, rr);
      var col = b[2];
      grd.addColorStop(0, 'rgba(' + col[0] + ',' + col[1] + ',' + col[2] + ',' + b[3] + ')');
      grd.addColorStop(0.45, 'rgba(' + col[0] + ',' + col[1] + ',' + col[2] + ',' + (b[3] * 0.32) + ')');
      grd.addColorStop(1, 'rgba(' + col[0] + ',' + col[1] + ',' + col[2] + ',0)');
      g.fillStyle = grd;
      g.fillRect(0, 0, cw, ch);
    }
    return c;
  };

  /* ── 生命周期（框架约定） ───────────────────────────── */
  Xmas.prototype.setVisible = function (v) { this.el.hidden = !v; this.enabled = !!v; };
  Xmas.prototype.setFake = function (f) { this.fake = !!f; };
  Xmas.prototype.setPlaying = function (p) {
    this.playing = !!p;
    this.el.classList.toggle('is-playing', this.playing);
  };
  Xmas.prototype.clear = function () {
    this.g.clearRect(0, 0, this.w, this.h);
  };
  Xmas.prototype.resetScene = function () {
    this.yaw = Math.random() * TAU;
    this.t = 0;
    this.build();
  };
  Xmas.prototype.destroy = function () {
    if (this.ro) { this.ro.disconnect(); this.ro = null; }
    this.branch = this.ribbon = this.balls = this.snow = this.stars = null;
    this.g = null;
    if (this.el) this.el.innerHTML = '';
  };

  /* ── 每帧 ───────────────────────────────────────────── */
  Xmas.prototype.draw = function (levels, timeData, beat, features) {
    var g = this.g;
    if (!g || !this.w) return;
    var w = this.w, h = this.h, self = this;

    // 帧率无关：按真实时间推进，掉帧时动画不会变慢
    var now = performance.now();
    var dt = this.last ? Math.min(0.05, (now - this.last) / 1000) : 0.016;
    this.last = now;
    this.t += dt;

    var feat = features || {};
    this.kick = this.kick * 0.82 + (feat.kick || 0) * 0.5;
    this.beat = this.beat * 0.86 + (feat.beat || 0) * 0.5;
    this.hat = this.hat * 0.80 + (feat.hat || 0) * 0.4;
    this.snare = this.snare * 0.84 + (feat.snare || 0) * 0.4;

    // 没有真实信号（暂停 / 装饰模式 / 分析拿不到数据）也要活着：
    // 自己合成一条慢呼吸的频谱，不然整块区域看起来就是死了。
    var energy = 0;
    if (levels && levels.length) {
      for (var q = 0; q < levels.length; q += 4) energy += levels[q] || 0;
      energy /= Math.max(1, Math.ceil(levels.length / 4));
    }
    var synth = energy < 0.03;
    var lv = this.lvBuf && this.lvBuf.length === TIERS ? this.lvBuf : (this.lvBuf = new Array(TIERS));
    for (var t0 = 0; t0 < TIERS; t0++) {
      var v;
      if (synth) {
        v = 0.30 + 0.20 * Math.sin(this.t * 1.7 + t0 * 0.9) + 0.12 * Math.sin(this.t * 0.9 - t0);
      } else {
        // 每层取自己那一段频带的均值：低频在下面，高频在上面
        var a = Math.floor(levels.length * (t0 / TIERS));
        var b = Math.max(a + 1, Math.floor(levels.length * ((t0 + 1) / TIERS)));
        var sum = 0, c = 0;
        for (var k = a; k < b; k++) { sum += levels[k] || 0; c++; }
        v = c ? sum / c : 0;
      }
      lv[t0] = v;
      this.tierE[t0] = this.tierE[t0] * 0.76 + v * 0.24;
    }
    var kick = synth ? 0.35 + 0.35 * Math.sin(this.t * 1.6) : this.kick;
    var beat = synth ? 0.3 + 0.3 * Math.sin(this.t * 1.35) : this.beat;

    this.yaw += dt * (0.30 + beat * 1.1) * this.pSp;

    /* 背景 */
    if (!this.bg) {
      var bg = g.createLinearGradient(0, 0, 0, h);
      bg.addColorStop(0, '#02040a');
      bg.addColorStop(0.45, '#04101a');
      bg.addColorStop(1, '#010308');
      this.bg = bg;
    }
    g.globalCompositeOperation = 'source-over';
    g.globalAlpha = 1;
    g.fillStyle = this.bg;
    g.fillRect(0, 0, w, h);

    // 极光
    if (this.aurora) {
      var ax = Math.sin(this.t * 0.13) * w * 0.06;
      var ay = Math.cos(this.t * 0.17) * h * 0.03;
      g.globalCompositeOperation = 'lighter';
      g.globalAlpha = 0.22 + kick * 0.20;
      g.drawImage(this.aurora, ax - w * 0.04, ay - h * 0.02, w * 1.08, h * 1.04);
      g.globalAlpha = 1;
    }

    // 星空
    g.globalCompositeOperation = 'lighter';
    for (var i = 0; i < this.stars.length; i++) {
      var st = this.stars[i];
      var tw = 0.35 + 0.45 * (0.5 + 0.5 * Math.sin(this.t * 1.3 + st.ph));
      g.globalAlpha = tw * 0.8;
      g.fillStyle = '#cfe4ff';
      g.fillRect(st.x, st.y, st.s, st.s);
    }

    // 地面光晕
    var gy = this.ground;
    var glowR = this.R * (2.6 + kick * 0.5);
    g.globalAlpha = 0.24;
    g.drawImage(this.white, this.cx - glowR, gy - glowR * 0.26, glowR * 2, glowR * 0.52);
    g.globalAlpha = 1;

    /* 树：先把所有粒子投影到屏幕并按 z 排序，远的先画 */
    var R = this.R, fov = this.fov, cx = this.cx;
    var bounce = 1 + kick * 0.05;
    var baseY = gy - kick * h * 0.012;
    var list = this.order, dep = this.depth;
    var total = list.length;
    var n = 0;

    var writeP = function (hFrac, ang, rad, size, alpha, spr) {
      var a = ang + self.yaw;
      var x3 = Math.cos(a) * rad * R;
      var z3 = Math.sin(a) * rad * R;
      var p = fov / (fov + z3);
      var px = cx + x3 * p;
      var py = baseY - hFrac * self.treeH * bounce * p - (1 - p) * self.treeH * 0.02;
      var s = size * p;
      dep[n] = z3;
      list[n] = n;
      var slot = self.drawBuf && self.drawBuf[n] ? self.drawBuf[n] : (self.drawBuf[n] = {});
      slot.x = px; slot.y = py; slot.s = s; slot.a = alpha; slot.spr = spr;
      n++;
    };
    if (!this.drawBuf) this.drawBuf = [];
    this.drawBuf.length = total;

    // 枝条
    for (i = 0; i < this.branch.length; i++) {
      var br = this.branch[i];
      var te = this.tierE[br.tier];
      var twk = 0.78 + 0.22 * Math.sin(this.t * br.tws + br.tw);
      var sz = br.size * (0.85 + te * 0.75) * twk;
      var al = br.bright * (0.72 + te * 0.5) * twk;
      // 树尖几层偏暖金，下面偏青绿，剪影更有层次
      var ci = clamp(Math.floor(br.h * (AURORA.length - 1) + rnd(-0.45, 0.45)), 0, AURORA.length - 1);
      writeP(br.h, br.a, br.r * (1 + te * 0.075), sz, clamp(al, 0, 1), this.sprites[ci]);
    }

    // 每层裙边的一圈细点：让剪影读成一层层枝条，而不是一团雾
    for (var tr = 0; tr < TIERS; tr++) {
      var th = (tr + 0.06) / TIERS;
      var tenv = Math.pow(1 - th, 1.02) * 0.95;
      var tcount = 14 + tr * 3;
      for (i = 0; i < tcount; i++) {
        writeP(th + rnd(-0.004, 0.004), (i / tcount) * TAU + this.yaw * 0, tenv * rnd(0.96, 1.02),
          rnd(1.2, 1.9) * (0.9 + this.tierE[tr] * 0.45), 0.45 + this.tierE[tr] * 0.35,
          this.sprites[clamp(tr, 0, AURORA.length - 1)]);
      }
    }

    // 螺旋灯带（爬坡的亮灯，跟着节拍往前跑）
    var spin2 = this.t * (0.9 + beat * 1.6);
    for (i = 0; i < this.ribbon.length; i++) {
      var rb = this.ribbon[i];
      // 几何位置只用静态的 rb.h / rb.r；hf 只负责「光沿灯带往上爬」的颜色与亮度。
      // 之前拿 hf 当高度用，跑到顶部时半径还是底部的大值，会在树顶外甩出一圈珠子。
      var hf = (rb.h + spin2 * 0.10) % 1;
      var ci2 = clamp(Math.floor(hf * (AURORA.length - 1)), 0, AURORA.length - 1);
      var glow = Math.exp(-Math.pow((rb.h - hf) * 6.0, 2));   // 爬坡亮点
      var pulse = 0.5 + 0.5 * Math.sin(this.t * 3.1 - rb.h * 12);
      writeP(rb.h, rb.a + spin2 * 0.35, rb.r, rb.size * (0.9 + beat * 0.5) * (0.8 + glow * 0.5),
        0.30 + glow * 0.55 + pulse * 0.12, this.sprites[glow > 0.55 ? ci2 : clamp(Math.floor(rb.h * 4), 0, 4)]);
    }

    // 装饰球
    for (i = 0; i < this.balls.length; i++) {
      var bl = this.balls[i];
      var pulse2 = 0.6 + 0.4 * Math.sin(this.t * 2.2 + bl.ph);
      writeP(bl.h, bl.a, bl.r, bl.size * (1 + this.snare * 0.45 + kick * 0.2),
        (0.55 + pulse2 * 0.45) * (0.75 + this.snare * 0.6), this.ballSprites[bl.spr]);
    }

    // 深度排序：z 小的（远）先画
    var sortBuf = this.sortBuf;
    for (i = 0; i < n; i++) sortBuf[i] = i;
    // 只对真正画的那一段排序，避免整块缓冲参与
    sortBuf.subarray(0, n).sort(function (a1, b1) { return dep[a1] - dep[b1]; });
    g.globalCompositeOperation = 'lighter';
    for (i = 0; i < n; i++) {
      var d = this.drawBuf[sortBuf[i]];
      if (!d || d.s <= 0) continue;
      g.globalAlpha = clamp(d.a, 0, 1);
      var ss = d.s * 3.4;     // 光斑比粒子本体大一圈，靠贴图自带衰减做发光
      g.drawImage(d.spr, d.x - ss / 2, d.y - ss / 2, ss, ss);
    }
    g.globalAlpha = 1;

    /* 树顶星 */
    var topY = baseY - this.treeH * bounce * 1.02;
    var starS = this.R * (0.20 + kick * 0.07);
    g.globalCompositeOperation = 'lighter';
    g.globalAlpha = 0.95;
    g.drawImage(this.white, cx - starS * 1.15, topY - starS * 1.15, starS * 2.3, starS * 2.3);
    g.globalAlpha = 1;
    g.save();
    g.translate(cx, topY);
    g.rotate(this.t * 0.5);
    g.strokeStyle = 'rgba(255,244,214,0.92)';
    g.lineWidth = Math.max(1.0, this.R * 0.012);
    g.globalAlpha = 0.8;
    for (i = 0; i < 5; i++) {
      var a2 = -Math.PI / 2 + (i / 5) * TAU;
      g.beginPath();
      g.moveTo(Math.cos(a2) * starS * 0.28, Math.sin(a2) * starS * 0.28);
      g.lineTo(Math.cos(a2) * starS, Math.sin(a2) * starS);
      g.stroke();
    }
    // 十字星芒
    g.globalAlpha = 0.5 + kick * 0.4;
    g.beginPath();
    g.moveTo(-starS * 1.9, 0); g.lineTo(starS * 1.9, 0);
    g.moveTo(0, -starS * 1.6); g.lineTo(0, starS * 1.6);
    g.stroke();
    g.restore();
    g.globalAlpha = 1;

    /* 雪 */
    if (this.snow.length) {
      var fall = 1 + this.hat * 2.2 + kick * 0.6;
      for (i = 0; i < this.snow.length; i++) {
        var sn = this.snow[i];
        sn.y += sn.sp * dt * fall * sn.z;
        sn.x += Math.sin(this.t * 0.7 + sn.ph) * sn.sw * dt * 14;
        if (sn.y > h + 6) { sn.y = -6; sn.x = Math.random() * w; }
        var sz2 = 1.1 + sn.z * 1.9;
        g.globalAlpha = 0.18 + sn.z * 0.5;
        g.fillStyle = '#dceaff';
        g.beginPath();
        g.arc(sn.x, sn.y, sz2, 0, TAU);
        g.fill();
      }
      g.globalAlpha = 1;
    }

    g.globalCompositeOperation = 'source-over';
  };

  global.MPViz.register({
    id: 'xmas',
    label: '极光粒子圣诞树',
    labelEn: 'Aurora Particle Tree',
    group: '节日',
    groupEn: 'Festive',
    groupOrder: 7,
    order: 10,
    source: 'plugin',
    stageClass: 'viz-xmas-on',
    description: '螺旋枝条 + 爬坡灯带的粒子圣诞树：低频鼓点让整棵树弹跳、节拍带它自转、踩镲加速落雪，顶上五角星随底鼓放大',
    params: [
      { key: 'spin', label: '自转速度', type: 'range', default: 1, min: 0.15, max: 3, step: 0.05 },
      { key: 'density', label: '粒子密度', type: 'range', default: 1, min: 0.4, max: 2, step: 0.05,
        help: '默认按容器面积自动给量，这里再乘一个系数；老机型觉得卡就往下调。' },
      { key: 'snow', label: '落雪', type: 'range', default: 1, min: 0, max: 2, step: 0.1 },
      { key: 'stars', label: '星空', type: 'range', default: 1, min: 0, max: 2, step: 0.1 }
    ],
    create: function (el, n, ctx) { return new Xmas(el, n, ctx); }
  });
})(window);
