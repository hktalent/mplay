/* Three.js Ocean：频谱驱动海面浪高、浪速与浪尖泡沫。 */
(function (global) {
  'use strict';
  if (!global.MPViz || !global.MPVizEmbed) return;
  global.MPViz.register({
    id: 'ocean',
    label: '海洋 · 频谱海浪',
    labelEn: 'Ocean Spectrum Waves',
    group: '整合引擎',
    groupEn: 'Integrated Engines',
    groupOrder: 15,
    order: 50,
    stageClass: 'viz-embed-on',
    source: 'plugin',
    description: 'Three.js 波形海面，8 段频谱直接驱动浪高、浪速和浪尖泡沫，低频与底鼓推高海浪',
    create: function (el) {
      return global.MPVizEmbed.create(el, {
        type: 'mp-ocean',
        title: '海洋 · 频谱海浪',
        src: '/viz-embed/' + global.MPViz.pluginVersion('ocean') + '/ocean/index.html?embed=1'
      });
    }
  });
})(window);
