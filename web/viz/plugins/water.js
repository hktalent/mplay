/* WebGL Water：按音频强度随机落点、随机方向砸出水波。 */
(function (global) {
  'use strict';
  if (!global.MPViz || !global.MPVizEmbed) return;
  global.MPViz.register({
    id: 'water',
    label: '水面 · 音频涟漪',
    labelEn: 'Water Ripples',
    group: '整合引擎',
    groupEn: 'Integrated Engines',
    groupOrder: 15,
    order: 40,
    stageClass: 'viz-embed-on',
    source: 'builtin',
    description: '频谱与底鼓在水面随机位置、随机方向砸出大涟漪；可拖拽旋转视角',
    create: function (el) {
      return global.MPVizEmbed.create(el, {
        type: 'mp-water',
        title: '水面 · 音频涟漪',
        src: '/viz-embed/' + global.MPViz.pluginVersion('water') + '/water/index.html?embed=1'
      });
    }
  });
})(window);
