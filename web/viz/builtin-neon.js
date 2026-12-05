/* mplay · 霓虹光晕频谱插件 */
(function (global) {
  'use strict';
  if (!global.MPViz) return;

  global.MPViz.register({
    id: 'neon',
    label: '霓虹光晕',
    labelEn: 'Neon Glow',
    group: 'Canvas',
    groupOrder: 30,
    order: 10,
    source: 'builtin',
    description: '发光竖条、峰值点与随响度呼吸的背景光晕',
    create: function (el, n) {
      const R = global.MPPlay && global.MPPlay.VizRenderers;
      return R ? new R.Neon(el, n) : null;
    }
  });
})(window);
