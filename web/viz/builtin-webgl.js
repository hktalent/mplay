/* mplay · WebGL 3D 频谱插件（音频驱动） */
(function (global) {
  'use strict';
  if (!global.MPViz) return;

  const GROUP = 'WebGL 3D';
  const GROUP_EN = 'WebGL 3D';
  const GROUP_ORDER = 20;

  function add(id, label, labelEn, order, desc) {
    global.MPViz.register({
      id: id,
      label: label,
      labelEn: labelEn,
      group: GROUP,
      groupEn: GROUP_EN,
      groupOrder: GROUP_ORDER,
      order: order,
      stageClass: 'viz-3d-on',
      source: 'builtin',
      description: desc,
      create: function (el, n) {
        if (!global.MPWebGLViz) return null;
        const r = new global.MPWebGLViz(el, n, id);
        return r && !r.failed ? r : null;
      }
    });
  }

  add('wspark', '节奏跳舞 1 · 霓虹舞台', 'Neon Stage', 10, '霓虹舞台随底鼓与拍手迸发');
  add('wwater', '节奏跳舞 2 · 水光舞台', 'Water Stage', 20, '水光舞台随低频起伏');
  add('worb', '酷波球 · 流体球', 'Fluid Orb', 30, '流体球随频谱呼吸与扭曲');
  add('wfog', '节奏云雾 · 体积雾', 'Volume Fog', 40, '体积雾随节拍翻涌');
  add('wbloomsel', '选择性辉光', 'Selective Bloom', 50, '选择性辉光勾勒频谱结构');
  add('wbloom', '电影泛光', 'Cinematic Bloom', 60, '电影级泛光与光晕');
  add('wlinks', '粒子链 · 连动星链', 'Particle Links', 70, '粒子链随高频连动');
})(window);
