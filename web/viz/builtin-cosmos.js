/* mplay · 宇宙星海频谱插件（默认）
 * 渲染器本体在 web/cosmos.js；这里只把宇宙场景注册成标准频谱插件。 */
(function (global) {
  'use strict';
  if (!global.MPViz) return;

  global.MPViz.register({
    id: 'cosmos',
    label: '宇宙星海（默认）· 太阳系到拉尼亚凯亚',
    labelEn: 'Cosmic Ocean · Solar System to Laniakea',
    group: '宇宙',
    groupEn: 'Cosmos',
    groupOrder: 10,
    order: 10,
    stageClass: 'viz-cosmos-on',
    source: 'builtin',
    description: '太阳系、银河系、本星系群、室女座超星系团、拉尼亚凯亚五层级随机宇宙',
    create: function (el, n) {
      if (!global.MPCosmos || !global.MPCosmos.Cosmos) return null;
      return new global.MPCosmos.Cosmos(el, n);
    }
  });
  global.MPViz.setDefault('cosmos');
})(window);
