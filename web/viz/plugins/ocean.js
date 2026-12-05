/* Three.js Ocean：频谱驱动多个箱子从海面随机弹出、跳动。 */
(function (global) {
  'use strict';
  if (!global.MPViz || !global.MPVizEmbed) return;
  global.MPViz.register({
    id: 'ocean',
    label: '海洋 · 频谱箱浪',
    labelEn: 'Ocean Spectrum Boxes',
    group: '整合引擎',
    groupEn: 'Integrated Engines',
    groupOrder: 15,
    order: 50,
    stageClass: 'viz-embed-on',
    source: 'builtin',
    description: 'Three.js 波形海面，频谱分段控制多个箱子从水面弹出，低频与底鼓决定跳动幅度',
    create: function (el) {
      return global.MPVizEmbed.create(el, {
        type: 'mp-ocean',
        title: '海洋 · 频谱箱浪',
        src: '/viz-embed/' + global.MPViz.pluginVersion('ocean') + '/ocean/index.html?embed=1'
      });
    }
  });
})(window);
