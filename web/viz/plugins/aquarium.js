/* 交互鱼缸：Boids 鱼群 + 鼠标躲闪 / 投食 / 拖动转视角。
 * 重型 Three.js 场景放在独立 iframe 里按需加载，父页面只送频谱与节拍。 */
(function (global) {
  'use strict';
  if (!global.MPViz || !global.MPVizEmbed) return;
  global.MPViz.register({
    id: 'aquarium',
    label: '交互鱼缸 · Boids 鱼群',
    labelEn: 'Interactive Aquarium · Boids',
    group: '整合引擎',
    groupEn: 'Integrated Engines',
    groupOrder: 15,
    order: 60,
    stageClass: 'viz-embed-on',
    source: 'plugin',
    description: '鱼群自己游：鼠标靠近散开、点击投食围过来、拖动转视角；音乐能量推高流速与光束，底鼓一响整缸受惊',
    create: function (el) {
      return global.MPVizEmbed.create(el, {
        type: 'mp-aquarium',
        title: '交互鱼缸 · Boids 鱼群',
        src: '/viz-embed/' + global.MPViz.pluginVersion('aquarium') + '/aquarium/index.html?embed=1'
      });
    }
  });
})(window);
