/* WebGL Fluid：按音频强度随机位置、随机方向爆发，幅度大。 */
(function (global) {
  'use strict';
  if (!global.MPViz || !global.MPVizEmbed) return;
  global.MPViz.register({
    id: 'fluid',
    label: '流体 · 音频爆发',
    labelEn: 'Fluid Burst',
    group: '整合引擎',
    groupEn: 'Integrated Engines',
    groupOrder: 15,
    order: 30,
    stageClass: 'viz-embed-on',
    source: 'builtin',
    description: '底鼓与频谱强度触发随机方向、大幅度流体喷发；鼠标划过也会扰动',
    create: function (el) {
      return global.MPVizEmbed.create(el, {
        type: 'mp-fluid',
        title: '流体 · 音频爆发',
        src: '/viz-embed/' + global.MPViz.pluginVersion('fluid') + '/fluid/index.html?embed=1'
      });
    }
  });
})(window);
