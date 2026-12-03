/* mplay · 背景色驱动的动态色盘
   只给一个背景色，其余颜色全部按明度/对比度计算；默认「湖泊夜色」。
   目标：任何可读背景色下正文、次级文字、浮层提示、按钮都保持可读。 */
(function () {
  'use strict';

  var DEFAULT_BG = '#0b1c25';
  var PRESETS = [
    { bg: '#0b1c25', name: '湖泊夜色' },
    { bg: '#061321', name: '深海夜' },
    { bg: '#0e1b15', name: '松林夜' },
    { bg: '#1a1024', name: '暮紫夜' },
    { bg: '#21130f', name: '陶土夜' },
    { bg: '#eef2f8', name: '晨雾白' },
    { bg: '#f2ebdd', name: '沙丘白' },
    { bg: '#e8f2ec', name: '雾绿白' }
  ];

  function clamp(n, a, b) { return Math.min(b, Math.max(a, n)); }
  function hexToRgb(hex) {
    var h = String(hex || '').trim().replace('#', '');
    if (h.length === 3) h = h[0] + h[0] + h[1] + h[1] + h[2] + h[2];
    if (!/^[0-9a-f]{6}$/i.test(h)) return null;
    return { r: parseInt(h.slice(0, 2), 16), g: parseInt(h.slice(2, 4), 16), b: parseInt(h.slice(4, 6), 16) };
  }
  function normHex(hex) {
    var c = hexToRgb(hex);
    return c ? '#' + [c.r, c.g, c.b].map(function (v) { return ('0' + v.toString(16)).slice(-2); }).join('') : DEFAULT_BG;
  }
  function rgbStr(c) { return 'rgb(' + Math.round(c.r) + ',' + Math.round(c.g) + ',' + Math.round(c.b) + ')'; }
  function rgbList(c) { return Math.round(c.r) + ',' + Math.round(c.g) + ',' + Math.round(c.b); }
  function rgba(c, a) { return 'rgba(' + rgbList(c) + ',' + a + ')'; }
  function toHex(c) { return '#' + [c.r, c.g, c.b].map(function (v) { var s = Math.round(clamp(v, 0, 255)).toString(16); return s.length === 1 ? '0' + s : s; }).join(''); }

  function rgbToHsl(c) {
    var r = c.r / 255, g = c.g / 255, b = c.b / 255;
    var max = Math.max(r, g, b), min = Math.min(r, g, b), d = max - min;
    var h = 0, s = 0, l = (max + min) / 2;
    if (d) {
      s = l > 0.5 ? d / (2 - max - min) : d / (max + min);
      if (max === r) h = (g - b) / d + (g < b ? 6 : 0);
      else if (max === g) h = (b - r) / d + 2;
      else h = (r - g) / d + 4;
      h *= 60;
    }
    return { h: h, s: s * 100, l: l * 100 };
  }
  function hslToRgb(h, s, l) {
    h = ((h % 360) + 360) % 360; s = clamp(s, 0, 100) / 100; l = clamp(l, 0, 100) / 100;
    var c = (1 - Math.abs(2 * l - 1)) * s;
    var x = c * (1 - Math.abs((h / 60) % 2 - 1));
    var m = l - c / 2, r = 0, g = 0, b = 0;
    if (h < 60) { r = c; g = x; } else if (h < 120) { r = x; g = c; } else if (h < 180) { g = c; b = x; }
    else if (h < 240) { g = x; b = c; } else if (h < 300) { r = x; b = c; } else { r = c; b = x; }
    return { r: (r + m) * 255, g: (g + m) * 255, b: (b + m) * 255 };
  }

  function lum(c) {
    var ch = [c.r, c.g, c.b].map(function (v) {
      v = v / 255;
      return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
    });
    return 0.2126 * ch[0] + 0.7152 * ch[1] + 0.0722 * ch[2];
  }
  function contrast(a, b) {
    var x = lum(a), y = lum(b);
    return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
  }
  function mix(a, b, t) {
    t = clamp(t, 0, 1);
    return { r: a.r + (b.r - a.r) * t, g: a.g + (b.g - a.g) * t, b: a.b + (b.b - a.b) * t };
  }
  var WHITE = { r: 255, g: 255, b: 255 }, BLACK = { r: 0, g: 0, b: 0 };

  /* 从前景色向白/黑迭代，直到达到目标对比度。 */
  function ensure(fg, bg, target, towardWhite) {
    var out = { r: fg.r, g: fg.g, b: fg.b }, targetRgb = towardWhite ? WHITE : BLACK;
    // 80 步足够把任意前景推到该背景能达到的最大对比度；背景本身太亮/太暗时
    // 目标会被上限截断，不会出现“算不出来还硬混到白”的过冲。
    for (var i = 0; i < 80 && contrast(out, bg) < target - 0.005; i++) out = mix(out, targetRgb, 0.045);
    return out;
  }

  function makePalette(bgHex) {
    var bg = hexToRgb(bgHex) || hexToRgb(DEFAULT_BG);
    var hsl = rgbToHsl(bg);
    var h = hsl.h, baseS = hsl.s, l = hsl.l;
    var maxWhite = contrast(WHITE, bg), maxBlack = contrast(BLACK, bg);
    var onDark = maxWhite >= maxBlack;
    var maxFg = onDark ? maxWhite : maxBlack;
    var text = hslToRgb(h, clamp(baseS * 0.32, 8, 24), onDark ? 94 : 11);
    text = ensure(text, bg, Math.min(7.5, maxFg), onDark);
    var muted = mix(text, bg, onDark ? 0.56 : 0.58);
    muted = ensure(muted, bg, Math.min(4.5, maxFg), onDark);
    var dim = mix(text, bg, 0.66);
    dim = ensure(dim, bg, Math.min(4.2, maxFg), onDark);
    var fgMid = ensure(mix(text, bg, 0.34), bg, Math.min(5.2, maxFg), onDark);
    var fgSoft = ensure(mix(text, bg, 0.48), bg, Math.min(4.5, maxFg), onDark);
    var fgFaint = ensure(mix(text, bg, 0.61), bg, Math.min(3.6, maxFg), onDark);
    var fgHover = ensure(mix(text, bg, 0.16), bg, Math.min(7.0, maxFg), onDark);

    var sat = clamp(baseS, 20, 62);
    // 卡片必须朝“远离文字”的方向走：浅字配深卡、深字配浅卡。
    // 这里用 mix 而不是换 HSL 明度：直接混黑/混白保证亮度朝正确方向走，
    // 避免亮黄、橄榄这类高饱和背景去饱和后反而变暗，把黑字埋掉。
    var deepBase = l < 20;
    var panel, panel2, bg2;
    if (onDark) {
      if (deepBase) {
        panel = hslToRgb(h, sat, l + 5);
        panel2 = hslToRgb(h, sat * 0.9, l + 9);
        bg2 = hslToRgb(h, sat, l + 2.5);
      } else {
        panel = mix(bg, BLACK, 0.16);
        panel2 = mix(bg, BLACK, 0.25);
        bg2 = mix(bg, BLACK, 0.06);
      }
    } else {
      panel = mix(bg, WHITE, 0.18);
      panel2 = mix(bg, WHITE, 0.10);
      bg2 = mix(bg, WHITE, 0.14);
    }

    var accent = hslToRgb(h + 2, baseS < 8 ? 10 : 82, onDark ? 58 : 44);
    accent = ensure(accent, bg, 4.5, onDark);
    var accentDeep = hslToRgb(h + 2, baseS < 8 ? 12 : 84, onDark ? 45 : 32);
    var accent2 = hslToRgb(h + 182, 62, onDark ? 62 : 40);
    accent2 = ensure(accent2, bg, 4.5, onDark);
    var accentWhite = contrast(WHITE, accent), accentBlack = contrast(BLACK, accent);
    var onAccent = accentWhite >= accentBlack ? WHITE : BLACK;
    onAccent = ensure(onAccent, accent, Math.min(4.5, Math.max(accentWhite, accentBlack)), accentWhite >= accentBlack);

    var danger = hslToRgb(356, 72, onDark ? 68 : 43);
    danger = ensure(danger, bg, 4.5, onDark);
    var info = hslToRgb(212, 74, onDark ? 70 : 40);
    info = ensure(info, bg, 4.5, onDark);
    var ok = hslToRgb(154, 62, onDark ? 66 : 36);
    ok = ensure(ok, bg, 4.5, onDark);
    var fav = hslToRgb(344, 72, onDark ? 70 : 42);
    fav = ensure(fav, bg, 4.5, onDark);

    var shadow = onDark ? { r: 0, g: 0, b: 0 } : mix(bg, BLACK, 0.55);
    var ink = text;
    var floatRgb = bg;
    var line = rgba(ink, onDark ? 0.14 : 0.16);
    var lineStrong = rgba(ink, onDark ? 0.28 : 0.28);
    var coverDim = rgba(text, 0.74);

    return {
      bg: toHex(bg), bgRgb: rgbList(bg), text: toHex(text), textRgb: rgbList(text),
      muted: toHex(muted), dim: toHex(dim), panel: toHex(panel), panel2: toHex(panel2), bg2: toHex(bg2),
      fgMid: toHex(fgMid), fgSoft: toHex(fgSoft), fgFaint: toHex(fgFaint), fgHover: toHex(fgHover),
      accent: toHex(accent), accentRgb: rgbList(accent), accentDeep: toHex(accentDeep),
      accent2: toHex(accent2), accent2Rgb: rgbList(accent2), accentSoft: rgba(accent, 0.16),
      danger: toHex(danger), dangerRgb: rgbList(danger), info: toHex(info), infoRgb: rgbList(info),
      ok: toHex(ok), okRgb: rgbList(ok), fav: toHex(fav), favRgb: rgbList(fav),
      line: line, lineStrong: lineStrong, inkRgb: rgbList(ink), shadowRgb: rgbList(shadow),
      floatRgb: rgbList(floatRgb), knob: toHex(text), onAccent: toHex(onAccent),
      coverText: toHex(text), coverDim: coverDim,
      textContrast: contrast(text, bg).toFixed(1), mutedContrast: contrast(muted, bg).toFixed(1),
      onDark: onDark
    };
  }

  function apply(bgHex, persist) {
    var p = makePalette(bgHex);
    var root = document.documentElement;
    var vars = {
      '--bg': p.bg, '--bg2': p.bg2, '--panel': p.panel, '--panel2': p.panel2,
      '--text': p.text, '--muted': p.muted, '--dim': p.dim,
      '--accent': p.accent, '--accent-rgb': p.accentRgb, '--accent-deep': p.accentDeep,
      '--accent2': p.accent2, '--accent2-rgb': p.accent2Rgb, '--accent-soft': p.accentSoft,
      '--danger': p.danger, '--danger-rgb': p.dangerRgb, '--info': p.info, '--info-rgb': p.infoRgb,
      '--ok': p.ok, '--ok-rgb': p.okRgb, '--fav': p.fav, '--fav-rgb': p.favRgb,
      '--line': p.line, '--line-strong': p.lineStrong, '--ink-rgb': p.inkRgb,
      '--shadow-rgb': p.shadowRgb, '--float-rgb': p.floatRgb,
      '--knob': p.knob, '--on-accent': p.onAccent, '--cover-text': p.coverText, '--cover-dim': p.coverDim,
      '--fg': p.text
    };
    Object.keys(vars).forEach(function (k) { root.style.setProperty(k, vars[k]); });
    root.dataset.theme = 'palette';
    root.dataset.tone = p.onDark ? 'dark' : 'light';
    root.style.colorScheme = p.onDark ? 'dark' : 'light';
    if (persist) {
      try { localStorage.setItem('mplay.bg', JSON.stringify(p.bg)); localStorage.setItem('mplay.theme', JSON.stringify('palette')); } catch (e) {}
    }

    var meta = document.querySelector('meta[name="theme-color"]');
    if (meta) meta.setAttribute('content', p.bg);
    var input = document.getElementById('theme-bg');
    if (input) input.value = p.bg;
    var hex = document.getElementById('theme-bg-hex');
    if (hex) hex.textContent = p.bg.toUpperCase();
    var ctext = document.getElementById('theme-contrast');
    if (ctext) {
      var T = (window.MPI && window.MPI.T) || function (s) { return s; };
      ctext.textContent = T('正文对比度') + ' ' + p.textContrast + ':1 · ' + T('次级文字') + ' ' + p.mutedContrast + ':1';
    }
    var presets = document.querySelectorAll('.theme-swatch');
    Array.prototype.forEach.call(presets, function (b) {
      var q = makePalette(b.getAttribute('data-bg') || DEFAULT_BG);
      b.style.setProperty('--sw-bg', q.bg);
      b.style.setProperty('--sw-accent', q.accent);
      b.style.setProperty('--sw-text', q.text);
      b.style.setProperty('--sw-accent2', q.accent2);
      b.classList.toggle('is-on', q.bg === p.bg);
    });
    try { window.dispatchEvent(new CustomEvent('mplay:palette', { detail: p })); } catch (e) {}
    return p;
  }

  function boot() {
    var saved = '';
    try { saved = JSON.parse(localStorage.getItem('mplay.bg') || '""'); } catch (e) {}
    // 旧三套主题不再迁移：这是一次色盘改版，首次打开统一落在「湖泊夜色」；
    // 用户之后自选的背景色存在 mplay.bg 里，会一直跟随。
    apply(saved || DEFAULT_BG, false);
  }

  window.MPPalette = { DEFAULT_BG: DEFAULT_BG, PRESETS: PRESETS, apply: apply, boot: boot, makePalette: makePalette };
})();
