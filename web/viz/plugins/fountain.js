/* 5D 粒子喷泉：本地 iframe，音频能量驱动机群喷射。 */
(function (global) {
  'use strict';
  if (!global.MPViz || !global.MPVizEmbed) return;
  global.MPViz.register({
    id: 'fountain',
    label: '5D 粒子喷泉 · 水舞',
    labelEn: '5D Fountain',
    group: '整合引擎',
    groupEn: 'Integrated Engines',
    groupOrder: 15,
    order: 10,
    stageClass: 'viz-embed-on',
    source: 'builtin',
    description: '频谱能量驱动喷泉机群，节拍越强水柱越高、喷射越密；可鼠标拖拽视角',
    create: function (el) {
      return global.MPVizEmbed.create(el, {
        type: 'mp-fountain',
        title: '5D 粒子喷泉',
        src: '/viz-embed/' + global.MPViz.pluginVersion('fountain') + '/fountain/index.html?embed=1'
      });
    }
  });
})(window);
