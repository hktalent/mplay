/* mplay · 太阳系 3D 漫游频谱插件（iframe 版）
 * 整合 solar-system-delta-three 的 Canvas 太阳系引擎，改成无 UI、全速、可拖拽。
 * 独立 iframe 是为了让原引擎的相机拖拽/缩放/点击不与播放器事件冲突。 */
(function (global) {
  'use strict';
  if (!global.MPViz) return;

  const VER = global.MPViz.pluginVersion ? global.MPViz.pluginVersion('solar') : 'dev';
  const SRC = '/solar-system/' + VER + '/index.html?embed=1&speed=4';

  function Solar(el, n) {
    this.el = el;
    this.n = n;
    this.playing = false;
    this.visible = true;
    this.ready = false;
    this.lastPost = 0;
    this.energy = 0;
    el.hidden = true;
    el.innerHTML = '';
    const frame = document.createElement('iframe');
    frame.className = 'solar-frame';
    frame.title = '太阳系 3D 漫游';
    frame.loading = 'eager';
    frame.setAttribute('scrolling', 'no');
    frame.setAttribute('allow', 'autoplay');
    frame.src = SRC;
    const self = this;
    frame.addEventListener('load', function () {
      self.ready = true;
      self._post({ playing: self.playing && self.visible, speed: 4 });
    });
    el.appendChild(frame);
    this.frame = frame;
  }

  Solar.prototype._post = function (extra) {
    if (!this.ready || !this.frame || !this.frame.contentWindow) return;
    const msg = Object.assign({ type: 'mp-solar' }, extra);
    try { this.frame.contentWindow.postMessage(msg, global.location.origin); } catch (e) { /* iframe 尚未就绪 */ }
  };

  Solar.prototype.setColor = function () {};
  Solar.prototype.setFake = function () {};
  Solar.prototype.clear = function () {};

  Solar.prototype.setVisible = function (v) {
    this.visible = !!v;
    this.el.hidden = !v;
    // 切走时暂停 iframe 内的 rAF，切回来再继续，避免后台空转。
    this._post({ playing: this.playing && this.visible });
  };

  Solar.prototype.setPlaying = function (p) {
    this.playing = !!p;
    this._post({ playing: this.playing && this.visible });
  };

  Solar.prototype.draw = function (levels, timeData, beat, features) {
    if (!this.playing) return;
    const now = global.performance ? performance.now() : Date.now();
    if (now - this.lastPost < 90) return;
    this.lastPost = now;
    let sum = 0;
    const lv = levels || [];
    for (let i = 0; i < lv.length; i++) sum += lv[i] || 0;
    this._post({
      energy: lv.length ? sum / lv.length : 0,
      kick: features && features.kick ? features.kick : 0
    });
  };

  Solar.prototype.resetScene = function () {
    this._post({ reset: true });
  };

  Solar.prototype.destroy = function () {
    this.ready = false;
    this.playing = false;
    if (this.frame) this.frame.remove();
    this.frame = null;
    if (this.el) this.el.innerHTML = '';
  };

  global.MPViz.register({
    id: 'solar',
    label: '太阳系 · 3D 漫游',
    labelEn: 'Solar System · 3D',
    group: '宇宙',
    groupEn: 'Cosmos',
    groupOrder: 10,
    order: 20,
    stageClass: 'viz-solar-on',
    source: 'builtin',
    description: '可拖拽、可滚轮缩放的太阳系，默认最高速度；音乐播放时行星运行，暂停时冻结',
    create: function (el, n) { return new Solar(el, n); }
  });

  // 默认频谱：太阳系 3D 漫游。
  global.MPViz.setDefault('solar');
})(window);
