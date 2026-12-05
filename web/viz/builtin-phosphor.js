/* mplay · Phosphor 风格频谱插件（示波器 / LED / 瀑布 / 雷达 / VU / 李萨如 / 涟漪 / 双音箱） */
(function (global) {
  'use strict';
  if (!global.MPViz) return;

  const GROUP = 'Canvas';
  const GROUP_ORDER = 30;

  function add(id, label, labelEn, order, desc) {
    global.MPViz.register({
      id: id,
      label: label,
      labelEn: labelEn,
      group: GROUP,
      groupOrder: GROUP_ORDER,
      order: order,
      source: 'builtin',
      description: desc,
      create: function (el, n) {
        const R = global.MPPlay && global.MPPlay.VizRenderers;
        return R ? new R.Phosphor(el, n, id) : null;
      }
    });
  }

  add('scope', '示波器 · 真实波形', 'Oscilloscope', 20, '荧光余辉 CRT 波形');
  add('led', 'LED · 峰值保持', 'LED Peaks', 30, 'LED 点阵与缓慢落下的峰值');
  add('waterfall', '频谱瀑布', 'Waterfall', 40, '滚动频谱瀑布');
  add('radar', '雷达扫描', 'Radar', 50, '圆形频谱与扫描线');
  add('vu', 'VU 指针表', 'VU Meters', 60, '双指针 VU 表');
  add('lissajous', '李萨如', 'Lissajous', 70, '左右声道相位图形');
  add('ripples', '涟漪', 'Ripples', 80, '低频驱动的同心涟漪');
  add('speaker', '双音箱 · 一拖二', 'Speakers', 90, '两只音箱随频谱跳动');
})(window);
