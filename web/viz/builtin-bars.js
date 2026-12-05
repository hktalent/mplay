/* mplay · 基础条形频谱插件（bars / mirror / dots / bands3）
 * 每个 register 是一个独立频谱；共用 Renderer 里的 Bars 绘制引擎。 */
(function (global) {
  'use strict';
  if (!global.MPViz) return;
  const GROUP = '基础';
  const GROUP_EN = 'Basic';
  const GROUP_ORDER = 40;

  function renderer() {
    return global.MPPlay && global.MPPlay.VizRenderers;
  }

  function add(id, label, labelEn, order, style, desc) {
    global.MPViz.register({
      id: id,
      label: label,
      labelEn: labelEn,
      group: GROUP,
      groupEn: GROUP_EN,
      groupOrder: GROUP_ORDER,
      order: order,
      source: 'builtin',
      description: desc,
      create: function (el, n) {
        const R = renderer();
        return R ? new R.Bars(el, n, style) : null;
      }
    });
  }

  add('bars', '竖条', 'Bars', 10, 'bars', '低频在左、高频在右的经典竖条');
  add('mirror', '镜像 · 从中间向上下', 'Mirror', 20, 'mirror', '从水平中线向上下对称生长');
  add('dots', '圆点 · 呼吸感', 'Dots', 30, 'dots', '一排随响度呼吸的圆点');
  add('bands3', '三段 · 低 / 中 / 高', '3 Bands', 40, 'bands3', '只显示低、中、高三段总能量');
})(window);
