/* CosmosVault：锁定太阳系视图、5 倍全速、保留鼠标拖拽。 */
(function (global) {
  'use strict';
  if (!global.MPViz || !global.MPVizEmbed) return;
  global.MPViz.register({
    id: 'galaxy',
    label: '星系漫游 · 太阳系全速',
    labelEn: 'CosmosVault Solar Full Speed',
    group: '整合引擎',
    groupEn: 'Integrated Engines',
    groupOrder: 15,
    order: 20,
    stageClass: 'viz-embed-on',
    source: 'builtin',
    description: 'CosmosVault 太阳系视图，速度 5× 全开，鼠标拖拽旋转、滚轮缩放；暂停时冻结',
    create: function (el) {
      return global.MPVizEmbed.create(el, {
        type: 'mp-galaxy',
        title: '星系漫游 · 太阳系全速',
        src: '/viz-embed/' + global.MPViz.pluginVersion('galaxy') + '/galaxy/index.html?embed=1&speed=5'
      });
    }
  });
})(window);
