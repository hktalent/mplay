/* 示例：环形频谱插件。
 * 复制到 web/viz/plugins/my-ring.js 后重新构建即可出现在频谱下拉框里。 */
(function (global) {
  'use strict';
  if (!global.MPViz) return;

  const COLORS = {
    amber: [255, 181, 71],
    green: [80, 255, 170],
    blue: [80, 180, 255],
    white: [230, 245, 255]
  };

  function Ring(el, n) {
    this.el = el;
    this.n = n;
    this.playing = false;
    this.fake = false;
    this.color = COLORS.amber;
    this.levels = new Array(n).fill(0);
    this.t = 0;
    el.hidden = true;
    el.innerHTML = '';
    this.cv = document.createElement('canvas');
    this.cv.className = 'viz-canvas';
    el.appendChild(this.cv);
    this.g = this.cv.getContext('2d');
    const self = this;
    this.resize();
    if (global.ResizeObserver) {
      this.ro = new ResizeObserver(function () { self.resize(); });
      this.ro.observe(el);
    }
  }

  Ring.prototype.resize = function () {
    const r = this.el.getBoundingClientRect();
    const dpr = Math.min(2, global.devicePixelRatio || 1);
    this.w = Math.max(80, Math.round(r.width));
    this.h = Math.max(60, Math.round(r.height));
    this.cv.width = Math.round(this.w * dpr);
    this.cv.height = Math.round(this.h * dpr);
    this.g.setTransform(dpr, 0, 0, dpr, 0, 0);
    this.clear();
  };

  Ring.prototype.setColor = function (name) {
    this.color = COLORS[name] || COLORS.amber;
  };

  Ring.prototype.setVisible = function (v) { this.el.hidden = !v; };
  Ring.prototype.setFake = function (fake) { this.fake = !!fake; };

  Ring.prototype.setPlaying = function (playing) {
    this.playing = !!playing;
    this.el.classList.toggle('is-playing', this.playing);
  };

  Ring.prototype.clear = function () {
    if (!this.g) return;
    this.g.clearRect(0, 0, this.w, this.h);
  };

  Ring.prototype.draw = function (levels, timeData, beat, features) {
    const g = this.g;
    if (!g) return;
    const w = this.w, h = this.h;
    const cx = w / 2, cy = h / 2;
    const base = Math.min(w, h) * 0.18;
    const max = Math.min(w, h) * 0.42;
    const punch = features && features.punch ? features.punch : 0;
    this.t += 0.008 + (features && features.kick ? features.kick * 0.02 : 0);
    g.clearRect(0, 0, w, h);

    // 中心呼吸球
    const rgb = this.color;
    const glow = g.createRadialGradient(cx, cy, 0, cx, cy, base * (1.8 + punch * 0.8));
    glow.addColorStop(0, 'rgba(' + rgb.join(',') + ',0.95)');
    glow.addColorStop(0.45, 'rgba(' + rgb.join(',') + ',0.28)');
    glow.addColorStop(1, 'rgba(' + rgb.join(',') + ',0)');
    g.fillStyle = glow;
    g.beginPath();
    g.arc(cx, cy, base * (1.8 + punch * 0.8), 0, Math.PI * 2);
    g.fill();

    // 环形频谱：对数对称，低频在正上方两侧
    g.save();
    g.translate(cx, cy);
    g.rotate(this.t);
    g.lineCap = 'round';
    for (let i = 0; i < this.n; i++) {
      const v = Math.max(0, Math.min(1, levels[i] || 0));
      const a = (i / this.n) * Math.PI * 2 - Math.PI / 2;
      const r0 = base * 1.35;
      const r1 = r0 + 6 + v * (max - r0) * (0.65 + punch * 0.35);
      g.strokeStyle = 'rgba(' + rgb.join(',') + ',' + (0.35 + v * 0.65).toFixed(2) + ')';
      g.lineWidth = Math.max(1.5, (Math.PI * 2 * r0 / this.n) * 0.55);
      g.beginPath();
      g.moveTo(Math.cos(a) * r0, Math.sin(a) * r0);
      g.lineTo(Math.cos(a) * r1, Math.sin(a) * r1);
      g.stroke();
    }
    g.restore();
  };

  Ring.prototype.resetScene = function () {
    this.t = Math.random() * Math.PI * 2;
    this.clear();
  };

  Ring.prototype.destroy = function () {
    if (this.ro) { this.ro.disconnect(); this.ro = null; }
    this.levels = [];
    this.g = null;
    if (this.el) this.el.innerHTML = '';
  };

  global.MPViz.register({
    id: 'example-ring',
    label: '示例 · 环形频谱',
    labelEn: 'Example Ring',
    group: '自定义插件',
    groupEn: 'Custom Plugins',
    groupOrder: 90,
    order: 10,
    description: '复制到 web/viz/plugins/ 即可启用',
    create: function (el, n) { return new Ring(el, n); }
  });
})(window);
