/* mplay · 沙盘 / 克拉尼沙纹频谱插件 */
(function (global) {
  'use strict';
  if (!global.MPViz) return;

  global.MPViz.register({
    id: 'sand',
    label: '沙盘 · 克拉尼沙纹',
    labelEn: 'Chladni Sand',
    group: 'Canvas',
    groupOrder: 30,
    order: 100,
    stageClass: 'viz-sand-on',
    source: 'builtin',
    description: '频谱质心驱动克拉尼图形，沙粒随节拍跳动成线',
    create: function (el, n) {
      const R = global.MPPlay && global.MPPlay.VizRenderers;
      return R ? new R.Sand(el, n) : null;
    }
  });
})(window);
