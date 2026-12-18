/* mplay · 音效与频谱面板（v2.1.0）
 *
 * 播放器上的 EQ 按钮弹出这一层：全部是「全局」参数（跟着这台设备走，
 * 不跟单曲走），所以和设置页里的音效卡片共用同一份状态与同一个应用函数。
 * 面板每次打开都从当前状态重建，避免两份 UI 各存一个过期值。
 */
(function (global) {
  'use strict';
  const MPFX = (global.MPFX = global.MPFX || {});
  let B = null;
  const T = function (s) { return B ? B.T(s) : s; };
  const esc = function (s) { return B ? B.esc(s) : String(s == null ? '' : s); };

  MPFX.boot = function (bridge) { B = bridge; };

  const EQ_PRESETS = {
    '平坦': { low: 0, mid: 0, high: 0 },
    '人声': { low: -1, mid: 3, high: 1 },
    '低音增强': { low: 5, mid: 0, high: -2 },
    '空气感': { low: 0, mid: 1, high: 4 },
    '夜间': { low: -4, mid: 1, high: -2 }
  };
  const COLORS = ['amber', 'green', 'blue', 'white'];
  const COLOR_LABEL = { amber: '琥珀（默认）', green: '荧光绿', blue: '电光蓝', white: '冷白' };
  const SPACE_LABEL = {
    off: '关闭（原声）', room: '录音棚', ktv: 'KTV', hall: '音乐厅',
    mall: '商场', square: '广场', stadium: '体育场'
  };

  function vizApi() { return window.MPViz || null; }
  function vizOptions(selected) {
    const V = vizApi();
    if (!V) return '';
    return V.optionsHtml(selected, {
      translate: T,
      lang: window.MPI && window.MPI.getLang ? window.MPI.getLang() : ''
    });
  }
  function vizPreviewHtml(selected) {
    const V = vizApi();
    const p = V && V.resolve(selected);
    if (!p) return '';
    const lang = window.MPI && window.MPI.getLang ? window.MPI.getLang() : '';
    const name = String(lang).indexOf('en') === 0 && p.labelEn ? p.labelEn : p.label;
    const desc = p.description || p.group || '';
    return '<div class="viz-preview" id="fx-viz-preview">' +
      '<img class="viz-preview-img" src="/viz/previews/' + encodeURIComponent(p.id) + '.jpg" alt="" loading="lazy" decoding="async">' +
      '<div class="viz-preview-copy"><b>' + esc(name) + '</b><span>' + esc(desc) + '</span></div></div>';
  }

  function row(label, control) {
    return '<div class="field-row fx-row"><label>' + esc(label) + '</label>' + control + '</div>';
  }

  function range(id, min, max, step, val, unit) {
    return '<span class="fx-range"><input type="range" id="' + id + '" min="' + min + '" max="' + max +
      '" step="' + step + '" value="' + val + '"><b id="' + id + '-num">' + val + (unit || '') + '</b></span>';
  }

  function sw(id, on) {
    return '<label class="switch"><input type="checkbox" id="' + id + '"' + (on ? ' checked' : '') +
      '><i></i></label>';
  }

  MPFX.open = function () {
    const S = B.state();
    const fx = B.player().getFx ? B.player().getFx() : (S.fx || {});
    const lufs = B.player().getLufs ? B.player().getLufs() : 0;
    const vol = Math.round((B.player()._volume || 0) * 100);
    const eq = S.eq || { low: 0, mid: 0, high: 0 };
    const html =
      '<div class="fx-panel">' +
      '<div class="fx-meter"><span class="fx-meter-label">' + esc(T('当前响度')) + '</span>' +
      '<b id="fx-lufs">' + (lufs > -60 && lufs !== 0 ? lufs.toFixed(1) : '—') + '</b><span class="tiny">LUFS · ' +
      esc(T('目标 -14')) + '</span></div>' +

      row(T('主音量（100% 以上为增益）'), range('fx-vol', 0, 500, 5, vol, '%')) +
      '<p class="tiny">' + esc(T('超过 100% 会经限制器，不会直接削波；跨域音源只能用原生音量（最高 100%）')) + '</p>' +

      '<div class="fx-sec"><h3>' + esc(T('均衡器 EQ')) + '</h3>' +
      '<div class="fx-presets">' + Object.keys(EQ_PRESETS).map(function (k) {
        return '<button class="btn ghost tiny-btn" type="button" data-eq-preset="' + k + '">' + esc(T(k)) + '</button>';
      }).join('') + '</div>' +
      row(T('低频'), range('fx-eq-low', -12, 12, 0.5, eq.low, ' dB')) +
      row(T('中频'), range('fx-eq-mid', -12, 12, 0.5, eq.mid, ' dB')) +
      row(T('高频'), range('fx-eq-high', -12, 12, 0.5, eq.high, ' dB')) + '</div>' +

      '<div class="fx-sec"><h3>' + esc(T('音质增强')) + '</h3>' +
      row(T('激励器 4× 超采样'), sw('fx-up', fx.upsample === true)) +
      '<p class="tiny">' + esc(T('仅在开启激励器时减少谐波混叠；音频上下文始终跟随输出设备采样率。')) + '</p>' +
      row(T('响度归一化（LUFS）'), sw('fx-loud', fx.loudness === true)) +
      row(T('多段压缩（低/中/高）'), sw('fx-comp', fx.comp === true)) +
      row(T('噪声门（压制编码底噪）'), sw('fx-gate', fx.gate === true)) +
      row(T('高清激励器（空气感）'), range('fx-exciter', 0, 100, 1, fx.exciter || 0, '%')) +
      row(T('立体声拓宽（耳机）'), range('fx-widen', 0, 100, 1, fx.widen || 0, '%')) +
      '</div>' +

      (window.MPSink && window.MPSink.ok() ?
        '<div class="fx-sec"><h3>' + esc(T('输出设备')) + '</h3>' +
        row(T('音频输出'), '<select id="fx-sink" class="select"><option value="">' +
          esc(T('跟随系统默认')) + '</option></select>') +
        '<p class="tiny">' + esc(T('只影响本机播放；开了 EQ / 空间音效时会自动设在音频上下文上')) + '</p>' +
        '<div class="row end"><button class="mini-btn" id="fx-sink-pick" type="button">' +
        esc(T('列出全部设备…')) + '</button></div></div>' : '') +

      '<div class="fx-sec"><h3>' + esc(T('空间与频谱')) + '</h3>' +
      row(T('空间音效'), '<select id="fx-space" class="select">' +
        Object.keys(SPACE_LABEL).map(function (k) {
          return '<option value="' + k + '"' + (S.space === k ? ' selected' : '') + '>' + esc(T(SPACE_LABEL[k])) + '</option>';
        }).join('') + '</select>') +
      row(T('频谱配色'), '<select id="fx-viz-color" class="select">' +
        COLORS.map(function (k) {
          return '<option value="' + k + '"' + (S.vizColor === k ? ' selected' : '') + '>' + esc(T(COLOR_LABEL[k])) + '</option>';
        }).join('') + '</select>') +
      row(T('频谱样式'), '<select id="fx-viz" class="select">' + vizOptions(S.vizStyle) + '</select>') +
      vizPreviewHtml(S.vizStyle) +
      '<p class="tiny">' + esc(T('频谱上双击也能循环切换样式')) + '</p>' +
      '</div>' +

      '<div class="row end fx-actions"><span class="tiny fx-live">' +
      esc(T('所有修改即时生效，并永久保存在当前浏览器')) +
      '</span><button class="btn ghost" id="fx-reset" type="button">' + esc(T('恢复默认')) + '</button></div>' +
      '</div>';

    const oldViz = document.getElementById('fx-viz');
    if (oldViz && window.MPViz && window.MPViz.destroySelect) window.MPViz.destroySelect(oldViz);
    B.openModal(T('音效与频谱'), html);
    bind();
    const vizSel = document.getElementById('fx-viz');
    if (vizSel && window.MPViz && window.MPViz.enhanceSelect) {
      window.MPViz.enhanceSelect(vizSel, {
        translate: T,
        lang: window.MPI && window.MPI.getLang ? window.MPI.getLang() : ''
      });
    }
    MPFX._timer = setInterval(function () {
      const el = document.getElementById('fx-lufs');
      if (!el) { clearInterval(MPFX._timer); return; }
      const l = B.player().getLufs ? B.player().getLufs() : 0;
      el.textContent = l > -60 && l !== 0 ? l.toFixed(1) : '—';
    }, 400);
  };

  function bind() {
    const $ = function (id) { return document.getElementById(id); };
    const player = B.player();

    const vol = $('fx-vol');
    if (vol) vol.addEventListener('input', function () {
      const v = Number(this.value) / 100;
      player.setVolume(v);
      B.saveVolume(v);
      $('fx-vol-num').textContent = this.value + '%';
    });

    ['low', 'mid', 'high'].forEach(function (band) {
      const el = $('fx-eq-' + band);
      if (!el) return;
      el.addEventListener('input', function () {
        const eq = Object.assign({ low: 0, mid: 0, high: 0 }, B.state().eq);
        eq[band] = Number(this.value);
        player.setEQ(eq);
        B.saveEQ(eq);
        $('fx-eq-' + band + '-num').textContent = this.value + ' dB';
      });
    });

    const toggle = function (id, key) {
      const el = $(id);
      if (!el) return;
      el.addEventListener('change', function () {
        const fx = Object.assign({}, player.getFx(), { [key]: !!el.checked });
        player.setFx(fx);
        B.saveFx(fx);
      });
    };
    toggle('fx-up', 'upsample');
    toggle('fx-loud', 'loudness');
    toggle('fx-comp', 'comp');
    toggle('fx-gate', 'gate');

    const exc = $('fx-exciter');
    if (exc) exc.addEventListener('input', function () {
      const fx = Object.assign({}, player.getFx(), { exciter: Number(this.value) });
      player.setFx(fx);
      B.saveFx(fx);
      $('fx-exciter-num').textContent = this.value + '%';
    });
    const wid = $('fx-widen');
    if (wid) wid.addEventListener('input', function () {
      const fx = Object.assign({}, player.getFx(), { widen: Number(this.value) });
      player.setFx(fx);
      B.saveFx(fx);
      $('fx-widen-num').textContent = this.value + '%';
    });

    const space = $('fx-space');
    if (space) space.addEventListener('change', function () {
      player.setSpace(this.value);
      B.saveSpace(this.value);
    });
    document.querySelectorAll('[data-eq-preset]').forEach(function (b) {
      b.addEventListener('click', function () {
        const p = EQ_PRESETS[this.getAttribute('data-eq-preset')];
        if (!p) return;
        B.saveEQ(p);
        MPFX.open();
      });
    });
    const viz = $('fx-viz');
    if (viz) viz.addEventListener('change', function () {
      const box = $('fx-viz-preview');
      if (box) box.outerHTML = vizPreviewHtml(this.value);
      B.setVizStyle(this.value);
    });
    // v2.2.4：面板里的配色下拉漏了监听，选了不生效。和设置页共用 setVizColor。
    const vizColor = $('fx-viz-color');
    if (vizColor) vizColor.addEventListener('change', function () {
      B.setVizColor(this.value);
    });

    const sink = $('fx-sink');
    if (sink && window.MPSink) {
      const M = window.MPSink;
      const fill = function () {
        M.list().then(function (devs) {
          const opts = ['<option value="">' + esc(T('跟随系统默认')) + '</option>'];
          devs.forEach(function (d) {
            opts.push('<option value="' + esc(d.id) + '">' + esc(d.label) + '</option>');
          });
          const cur = M.current();
          if (cur && !devs.some(function (d) { return d.id === cur; })) {
            opts.push('<option value="' + esc(cur) + '">' +
              esc(M.currentLabel() || T('已选设备（当前未连接）')) + '</option>');
          }
          sink.innerHTML = opts.join('');
          sink.value = cur;
        });
      };
      fill();
      sink.addEventListener('change', function () {
        const v = this.value;
        const label = v && this.selectedOptions[0] ? this.selectedOptions[0].textContent : '';
        M.set(v, label).then(function () {
          B.toast(v ? T('输出设备：') + label : T('已切回系统默认输出'));
        }).catch(function (err) {
          B.toast((err && err.name === 'NotAllowedError')
            ? T('缺少音频输出权限，请先点「系统选择器…」授权')
            : (err && err.message) || String(err), true);
          fill();
        });
      });
      const pick = $('fx-sink-pick');
      if (pick) pick.addEventListener('click', function () {
        M.pick().then(function (r) {
          if (Array.isArray(r)) { B.toast(T('这个浏览器没有系统选择器'), true); return; }
          fill();
          B.toast(T('输出设备：') + (r.label || ''));
        }).catch(function () { /* 用户取消选择，不提示 */ });
      });
    }

    const reset = $('fx-reset');
    if (reset) reset.addEventListener('click', function () {
      const def = Object.assign({}, window.MPPlay.FX_DEFAULTS);
      player.setFx(def);
      B.saveFx(def);
      const eq = { low: 0, mid: 0, high: 0 };
      player.setEQ(eq);
      B.saveEQ(eq);
      player.setSpace('off');
      B.saveSpace('off');
      B.setVizStyle(window.MPViz ? window.MPViz.defaultId : 'cosmos');
      B.toast(T('已恢复默认音效'));
      MPFX.open();
    });

    // v2.2.3：不再有“完成”按钮。滑杆/开关改动即写 localStorage 并立刻作用于播放，
    // 关闭面板（右上角 × / Esc）不会丢任何设置。
  }

  MPFX.label = function (style) {
    const V = vizApi();
    return V ? V.label(style) : style;
  };
  Object.defineProperty(MPFX, 'STYLES', {
    enumerable: true,
    get: function () {
      const V = vizApi();
      return V ? V.list().map(function (p) { return p.id; }) : [];
    }
  });
})(window);
