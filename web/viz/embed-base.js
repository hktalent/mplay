/* mplay · 外部视觉引擎 iframe 插件基座
 *
 * 重型 WebGL 引擎（Three.js / 流体 / 水面）放在独立页面里，通过 iframe
 * 按需加载：只有用户选中该频谱时，create() 才会创建 iframe 并设置 src。
 * 父页面只把 48 段频谱、能量和底鼓通过 postMessage 送进去，不共享主线程。
 */
(function (global) {
  'use strict';

  function EmbedViz(el, opts) {
    this.el = el;
    this.opts = opts || {};
    this.type = String(this.opts.type || 'mp-embed');
    this.playing = false;
    this.visible = true;
    this.ready = false;
    this.lastPost = 0;
    this.energy = 0;

    el.hidden = true;
    el.innerHTML = '';
    const frame = document.createElement('iframe');
    frame.className = 'embed-frame';
    frame.title = this.opts.title || '频谱视觉引擎';
    frame.loading = 'lazy';
    frame.setAttribute('scrolling', 'no');
    frame.setAttribute('allow', 'autoplay');
    frame.dataset.src = this.opts.src;
    const self = this;
    frame.addEventListener('load', function () {
      self.ready = true;
      self._post({ playing: self.playing && self.visible });
    });
    el.appendChild(frame);
    this.frame = frame;
    this._mounted = false;

    // 关键：等宿主舞台真正有尺寸再挂 src。
    // 在曲库页选频谱时 #viz 还是 0×0，如果此时加载，Three.js / 流体 / 水面
    // 会按 0 尺寸初始化 renderer，等用户打开播放页后画布虽然被 CSS 拉大，
    // 内部缓冲区仍是 0，画面要么全黑要么糊成一块。ResizeObserver 等舞台
    // 第一次拿到宽高后再加载，同时也保留了“选中才加载”的按需语义。
    const mount = function () {
      if (self._mounted || !frame) return;
      if (el.clientWidth < 8 || el.clientHeight < 8) return;
      self._mounted = true;
      if (frame.dataset.src) {
        frame.src = frame.dataset.src;
        frame.dataset.src = '';
      }
    };
    if (global.ResizeObserver) {
      this._ro = new ResizeObserver(mount);
      this._ro.observe(el);
    }
    const raf = global.requestAnimationFrame || function (fn) { return setTimeout(fn, 16); };
    raf(mount);
    setTimeout(mount, 120);
  }

  EmbedViz.prototype._post = function (extra) {
    if (!this.ready || !this.frame || !this.frame.contentWindow) return;
    const msg = Object.assign({ type: this.type }, extra);
    try { this.frame.contentWindow.postMessage(msg, global.location.origin); } catch (e) { /* iframe 尚未就绪 */ }
  };

  EmbedViz.prototype.setColor = function () {};
  EmbedViz.prototype.setFake = function () {};
  EmbedViz.prototype.clear = function () { this._post({ reset: true }); };

  EmbedViz.prototype.setVisible = function (v) {
    this.visible = !!v;
    this.el.hidden = !v;
    this._post({ playing: this.playing && this.visible });
  };

  EmbedViz.prototype.setPlaying = function (p) {
    this.playing = !!p;
    this._post({ playing: this.playing && this.visible });
  };

  EmbedViz.prototype.draw = function (levels, timeData, beat, features) {
    if (!this.playing || !this.visible) return;
    const now = global.performance ? performance.now() : Date.now();
    if (now - this.lastPost < 90) return;
    this.lastPost = now;

    let sum = 0;
    const lv = levels || [];
    const out = new Array(lv.length);
    for (let i = 0; i < lv.length; i++) {
      const v = Math.max(0, Math.min(1, Number(lv[i]) || 0));
      // 频谱的算术平均天然偏低（大部分频段接近 0），直接送进重型引擎会
      // 让喷泉只有几根小水柱、流体几乎没有爆发。这里做一次视觉增益：
      // 保留相对形状，但把中低段抬到看得见的范围。
      out[i] = Math.min(1, Math.pow(v, 0.58) * 1.35);
      sum += out[i];
    }
    this.energy = lv.length ? sum / lv.length : 0;
    const rawKick = features && typeof features.kick === 'number' ? features.kick : 0;
    this._post({
      levels: out,
      energy: this.energy,
      kick: Math.min(1, Math.pow(Math.max(0, rawKick), 0.6) * 1.6)
    });
  };

  EmbedViz.prototype.resetScene = function () { this._post({ reset: true }); };

  EmbedViz.prototype.destroy = function () {
    this.ready = false;
    this.playing = false;
    if (this._ro) { this._ro.disconnect(); this._ro = null; }
    if (this.frame) this.frame.remove();
    this.frame = null;
    if (this.el) this.el.innerHTML = '';
  };

  global.MPVizEmbed = {
    create: function (el, opts) { return new EmbedViz(el, opts); }
  };
})(window);
