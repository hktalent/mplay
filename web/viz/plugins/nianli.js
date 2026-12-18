/* 万年历 · 频谱
 *
 * 把「万年历」搬进频谱区：
 *   公历 年月日 / 星期，大字农历（闰月、月建），干支年 + 生肖 + 时干支；
 *   今日节气与下一个节气倒计时，今日节日 / 民俗节日；
 *   今日宜忌（黄历）；
 *   当月日历网格（公历日 + 农历日，节气与节日高亮，今天描金）；
 *   底部一层随音乐律动的 48 段频谱。
 *
 * 农历数据来自 lunar-javascript（MIT，见 web/viz/vendor/lunar-LICENSE.txt），
 * 打包时与插件同块输出，运行期从 window.Solar 取。
 *
 * 整块画面只画 canvas、不写 DOM：Safari 16 的真全屏（top layer）里
 * DOM 一旦重排这一层就停止合成，纯画布最稳（翻页时钟踩过的坑）。
 */
(function (global) {
  'use strict';
  if (!global.MPViz || !global.MPViz.register) return;

  var DAY = 86400000;
  var WEEK_CN = ['日', '一', '二', '三', '四', '五', '六'];

  var C = {
    bg0: '#080d16',
    bg1: '#04070d',
    ink: '#f2f6ff',
    dim: 'rgba(226,236,255,.62)',
    faint: 'rgba(200,215,240,.34)',
    gold: 'rgba(255,196,110,.95)',
    goldSoft: 'rgba(255,196,110,.55)',
    green: 'rgba(120,224,160,.95)',
    red: 'rgba(255,132,112,.95)',
    line: 'rgba(255,255,255,.07)'
  };

  function clamp(v, a, b) { return v < a ? a : (v > b ? b : v); }
  function pad2(n) { return (n < 10 ? '0' : '') + n; }

  /* 自适应字号：按容器高度给字号，再夹到可读区间 */
  function fs(h, k, min, max) { return clamp(h * k, min, max); }

  function fitText(g, text, maxW) {
    if (!text) return '';
    if (g.measureText(text).width <= maxW) return text;
    var s = text;
    while (s.length > 1 && g.measureText(s + '…').width > maxW) s = s.slice(0, -1);
    return s + '…';
  }

  function roundRect(g, x, y, w, h, r) {
    r = Math.min(r, w / 2, h / 2);
    g.beginPath();
    g.moveTo(x + r, y);
    g.lineTo(x + w - r, y);
    g.arcTo(x + w, y, x + w, y + r, r);
    g.lineTo(x + w, y + h - r);
    g.arcTo(x + w, y + h, x + w - r, y + h, r);
    g.lineTo(x + r, y + h);
    g.arcTo(x, y + h, x, y + h - r, r);
    g.lineTo(x, y + r);
    g.arcTo(x, y, x + r, y, r);
    g.closePath();
  }

  /* ---------- 数据：一天算一次，缓存起来 ---------- */
  function lib() { return global; }

  function festivalsOf(solar, lunar) {
    var out = [];
    try {
      var a = lunar.getFestivals() || [];
      var b = lunar.getOtherFestivals() || [];
      var c = solar.getFestivals() || [];
      var d = solar.getOtherFestivals() || [];
      out = a.concat(b, c, d);
    } catch (e) { /* 老版本库没有这些接口就算 */ }
    return out;
  }

  function jieQiOf(lunar) {
    try { return lunar.getJieQi() || ''; } catch (e) { return ''; }
  }

  /* 当月网格：{ cells: [...], rows, todayIndex } */
  function buildMonth(y, m, todayYmd) {
    var cells = [];
    var out = { cells: cells, rows: 6, todayIndex: -1, lead: 0 };
    var SM = global.SolarMonth;
    if (!SM || !SM.fromYm) return out;
    var days;
    try { days = SM.fromYm(y, m).getDays(); } catch (e) { return out; }
    if (!days || !days.length) return out;
    var lead = 0;
    try { lead = days[0].getWeek(); } catch (e) { lead = 0; }
    out.lead = lead;
    for (var i = 0; i < lead; i++) cells.push(null);
    for (var k = 0; k < days.length; k++) {
      var s = days[k];
      var cell = {
        day: 0, lday: '', fest: '', jq: '', today: false, ymd: ''
      };
      try {
        cell.day = s.getDay();
        cell.ymd = s.toYmd();
        var l = s.getLunar();
        cell.lday = l.getDayInChinese();
        if (l.getDay() === 1) cell.lday = l.getMonthInChinese() + '月';
        cell.jq = jieQiOf(l);
        var f = festivalsOf(s, l);
        if (f.length) cell.fest = f[0];
      } catch (e) { /* 单日算不出来就留空 */ }
      cell.today = cell.ymd === todayYmd;
      if (cell.today) out.todayIndex = cells.length;
      cells.push(cell);
    }
    out.rows = Math.ceil(cells.length / 7);
    return out;
  }

  function dayInfo(now) {
    var y = now.getFullYear(), m = now.getMonth() + 1, d = now.getDate();
    var ymd = y + '-' + pad2(m) + '-' + pad2(d);
    var info = {
      ymd: ymd, y: y, m: m, d: d,
      week: WEEK_CN[now.getDay()],
      lunarText: '', gzYear: '', shengXiao: '', gzMonth: '', gzDay: '',
      timeZhi: '', gzTime: '', jieQi: '', nextName: '', nextDays: 0,
      festivals: [], yi: [], ji: [], month: null, ok: false
    };
    var Solar = global.Solar;
    if (!Solar || !Solar.fromDate) {
      info.month = buildMonth(0, 0, ymd);
      return info;
    }
    try {
      var s = Solar.fromDate(now);
      var l = s.getLunar();
      info.ok = true;
      info.lunarText = (l.getMonthInChinese() || '') + '月' + (l.getDayInChinese() || '');
      info.gzYear = l.getYearInGanZhi() || '';
      info.shengXiao = l.getYearShengXiao() || '';
      info.gzMonth = l.getMonthInGanZhi ? l.getMonthInGanZhi() : '';
      info.gzDay = l.getDayInGanZhi ? l.getDayInGanZhi() : '';
      info.timeZhi = l.getTimeZhi ? l.getTimeZhi() : '';
      info.gzTime = l.getTimeInGanZhi ? l.getTimeInGanZhi() : '';
      info.jieQi = jieQiOf(l);
      info.festivals = festivalsOf(s, l);
      try { info.yi = (l.getDayYi() || []).slice(0, 8); } catch (e) { info.yi = []; }
      try { info.ji = (l.getDayJi() || []).slice(0, 8); } catch (e) { info.ji = []; }
      try {
        var nj = l.getNextJieQi();
        if (nj) {
          info.nextName = nj.getName() || '';
          var ns = nj.getSolar();
          var t0 = new Date(y, m - 1, d).getTime();
          var t1 = new Date(ns.getYear(), ns.getMonth() - 1, ns.getDay()).getTime();
          info.nextDays = Math.round((t1 - t0) / DAY);
        }
      } catch (e) { /* 忽略 */ }
    } catch (e) {
      info.ok = false;
    }
    info.month = buildMonth(y, m, ymd);
    return info;
  }

  /* ---------- 插件主体 ---------- */
  function NianLi(el, n, ctx) {
    this.el = el;
    this.n = n || 48;
    this.ctx = ctx || {};
    this.playing = false;
    this.fake = false;
    this.w = 0;
    this.h = 0;
    this.dpr = 1;
    this.t = 0;
    this.punch = 0;
    this.levels = new Array(this.n).fill(0);
    this._lastDrawAt = 0;
    this._day = '';
    this._hour = -1;
    this.info = null;

    el.hidden = true;
    el.innerHTML = '';

    this.canvas = document.createElement('canvas');
    this.canvas.className = 'mpnl-canvas';
    this.canvas.style.cssText = 'display:block;width:100%;height:100%';
    el.appendChild(this.canvas);
    this.g = this.canvas.getContext('2d');

    this.resize();
    if (global.ResizeObserver) {
      var self = this;
      this.ro = new ResizeObserver(function () { self.resize(); });
      this.ro.observe(el);
    }
    /* 日历自己走：频谱插件暂停时 rAF 会停，但日期/时辰必须照常更新 */
    var me = this;
    this.timer = setInterval(function () { me.tick(); }, 1000);
    this.watch = setInterval(function () {
      if (me.el.hidden || !me.g) return;
      if (Date.now() - (me._lastDrawAt || 0) < 1600) return;
      me.tick();
      me.redraw();
    }, 1000);
  }

  NianLi.prototype.info_ = function (force) {
    var now = new Date();
    var key = now.getFullYear() + '-' + (now.getMonth() + 1) + '-' + now.getDate();
    if (force || !this.info || key !== this._day) {
      this._day = key;
      this.info = dayInfo(now);
    }
    return this.info;
  };

  NianLi.prototype.tick = function () {
    var now = new Date();
    this._hour = now.getHours();
    this.info_(false);
    /* 只有内容真的变了才主动重画，别跟播放器的每帧 draw 抢 */
    if (!this.playing) this.redraw();
  };

  NianLi.prototype.resize = function () {
    var vw = global.innerWidth || 0, vh = global.innerHeight || 0;
    var w = this.el.clientWidth || 0;
    var h = this.el.clientHeight || 0;
    /* 全屏过渡期会读到比视口还大的中间值，超了就按视口算 */
    if (!w || (vw && w > vw + 2)) w = vw || 640;
    if (!h || (vh && h > vh + 2)) h = vh || 360;
    w = Math.max(120, w);
    h = Math.max(80, h);
    var dpr = Math.min(global.devicePixelRatio || 1, 2);
    this.w = w; this.h = h; this.dpr = dpr;
    if (this.canvas) {
      this.canvas.width = Math.round(w * dpr);
      this.canvas.height = Math.round(h * dpr);
      if (this.g) this.g.setTransform(dpr, 0, 0, dpr, 0, 0);
    }
    this.redraw();
  };

  NianLi.prototype.redraw = function () {
    this.draw(this.levels, null, 0, { punch: this.punch, kick: 0 });
  };

  NianLi.prototype.draw = function (levels, timeData, beat, features) {
    this._lastDrawAt = Date.now();
    var g = this.g;
    if (!g) return;
    var w = this.w, h = this.h;
    if (!w || !h) { this.resize(); return; }
    if (levels && levels.length) this.levels = levels;
    this.punch = (features && features.punch) || 0;
    this.t += 0.016;

    var info = this.info_(!this.info);
    /* 一帧只用同一个时刻：时钟、时辰、日期不能在跨秒时对不上 */
    this.now = new Date();
    g.clearRect(0, 0, w, h);

    /* 底 */
    g.fillStyle = C.bg1;
    g.fillRect(0, 0, w, h);
    try {
      var grd = g.createRadialGradient(w * 0.34, h * 0.42, 0, w * 0.34, h * 0.42, Math.max(w, h) * 0.8);
      grd.addColorStop(0, 'rgba(24,40,66,' + (0.9 + this.punch * 0.1).toFixed(2) + ')');
      grd.addColorStop(0.55, '#070c15');
      grd.addColorStop(1, '#04070d');
      g.fillStyle = grd;
      g.fillRect(0, 0, w, h);
    } catch (e) { /* 老引擎渐变失败就留纯色 */ }

    var compact = (w < 620 || h < 320);
    if (compact) this.paintCompact(g, w, h, info);
    else this.paintFull(g, w, h, info);

    this.paintSpectrum(g, w, h);
  };

  /* 底部频谱：很低，只当氛围 */
  NianLi.prototype.paintSpectrum = function (g, w, h) {
    var n = this.n, lv = this.levels, bw = w / (n * 2);
    var base = h;
    for (var i = 0; i < n; i++) {
      var v = clamp(lv[i] || 0, 0, 1);
      var bh = Math.max(1.5, Math.pow(v, 1.3) * h * 0.085);
      var x1 = (n - 1 - i) * bw, x2 = (n + i) * bw;
      g.fillStyle = 'rgba(255,196,110,' + (0.08 + v * 0.20).toFixed(3) + ')';
      g.fillRect(x1, base - bh, Math.max(1.2, bw * 0.5), bh);
      g.fillRect(x2, base - bh, Math.max(1.2, bw * 0.5), bh);
    }
  };

  var MONO = 'ui-monospace,SFMono-Regular,Menlo,Consolas,monospace';

  /* 时分秒占多宽：主串按满宽数字量，秒段按 0.6 倍字号另测 */
  NianLi.prototype.clockW = function (g, fT) {
    g.font = '600 ' + fT.toFixed(1) + 'px ' + MONO;
    var w = g.measureText('00:00').width;
    g.font = '600 ' + (fT * 0.6).toFixed(1) + 'px ' + MONO;
    return w + g.measureText(':00').width;
  };

  /* 时分秒：主串白、秒数金色，返回整体宽度。基线对齐，调用方给 baseline。 */
  NianLi.prototype.paintClock = function (g, x, y, fT, now) {
    var hh = pad2(now.getHours()), mm = pad2(now.getMinutes()), ss = pad2(now.getSeconds());
    var mono = MONO;
    g.textAlign = 'left';
    g.textBaseline = 'alphabetic';
    g.font = '600 ' + fT.toFixed(1) + 'px ' + mono;
    g.fillStyle = C.ink;
    var main = hh + ':' + mm;
    g.fillText(main, x, y);
    var wMain = g.measureText(main).width;
    var fS = fT * 0.6;
    g.font = '600 ' + fS.toFixed(1) + 'px ' + mono;
    g.fillStyle = C.gold;
    var sec = ':' + ss;
    g.fillText(sec, x + wMain, y - fT * 0.06);
    return wMain + g.measureText(sec).width;
  };

  /* 小尺寸：公历 + 农历 + 星期 + 节气，两行 */
  NianLi.prototype.paintCompact = function (g, w, h, info) {
    var pad = Math.max(10, w * 0.035);
    var f1 = fs(h, 0.26, 15, 46);
    var f2 = fs(h, 0.2, 12, 34);
    var f3 = fs(h, 0.14, 10, 20);

    g.textAlign = 'left';
    g.textBaseline = 'alphabetic';
    g.fillStyle = C.ink;
    g.font = '600 ' + f1.toFixed(1) + 'px -apple-system,"PingFang SC","Microsoft YaHei",sans-serif';
    var lineA = info.m + '月' + info.d + '日';
    g.fillText(lineA, pad, pad + f1);
    var wA = g.measureText(lineA).width;
    g.font = '500 ' + f3.toFixed(1) + 'px -apple-system,"PingFang SC",sans-serif';
    g.fillStyle = C.dim;
    var subA = info.y + '年 · 周' + info.week;
    var wSub = g.measureText(subA).width;
    g.fillText(subA, pad + wA + f3 * 0.6, pad + f1 - f3 * 0.15);

    /* 首行右侧的时分秒：按剩余宽度缩字号，实在放不下就不画，绝不压到日期 */
    var now = this.now || new Date();
    var clockF = clamp(f1 * 0.92, 12, 42);
    var edge = pad + wA + f3 * 0.6 + wSub + f3 * 0.8;   /* 已画内容的右边界 */
    var need = this.clockW(g, clockF);
    var cg = 0;
    while (need > (w - pad - edge) && clockF > 10 && cg++ < 30) {
      clockF *= 0.92;
      need = this.clockW(g, clockF);
    }
    if (need <= (w - pad - edge)) this.paintClock(g, w - pad - need, pad + f1, clockF, now);

    g.font = '600 ' + f2.toFixed(1) + 'px -apple-system,"PingFang SC",sans-serif';
    g.fillStyle = C.gold;
    var sub = info.lunarText || '农历不可用';
    g.fillText(fitText(g, sub, w - pad * 2), pad, pad + f1 + f2 * 1.05);

    var tail = [];
    if (info.jieQi) tail.push('今日 ' + info.jieQi);
    else if (info.nextName) tail.push(info.nextName + ' ' + info.nextDays + ' 天');
    if (info.festivals && info.festivals.length) tail.push(info.festivals[0]);
    if (info.timeZhi) tail.push(info.timeZhi + '时');
    if (tail.length) {
      g.font = '500 ' + f3.toFixed(1) + 'px -apple-system,"PingFang SC",sans-serif';
      g.fillStyle = 'rgba(190,208,232,.72)';
      g.fillText(fitText(g, tail.join(' · '), w - pad * 2), pad, pad + f1 + f2 * 1.05 + f3 * 1.3);
    }
  };

  /* 大尺寸：左栏黄历信息 + 右栏当月网格，整块纵向居中 */
  NianLi.prototype.paintFull = function (g, w, h, info) {
    var pad = Math.max(16, Math.min(w, h) * 0.05);
    var headerF = 13;

    /* 网格先定尺寸，左栏才拿得到可用宽度 */
    var cell = Math.min((w * 0.40) / 7, (h - pad * 2) / 7.2);
    cell = Math.max(18, cell);
    var gridW = cell * 7;
    var mRows = (info.month && info.month.rows) ? info.month.rows : 6;
    var gridH = cell * mRows + headerF * 1.6;
    var gap = Math.max(16, pad * 0.9);
    var leftW = Math.max(120, w - pad * 2 - gridW - gap);

    /* 字号：既跟高度走，也不超过左栏宽度；公历日期不截断，放不下就缩字号 */
    var fDate = clamp(Math.min(h * 0.125, leftW * 0.19), 20, 84);
    g.font = '600 ' + fDate.toFixed(1) + 'px -apple-system,"PingFang SC","Microsoft YaHei",sans-serif';
    var dateTxt = info.y + '年' + info.m + '月' + info.d + '日';
    var bw = fDate * 1.9;                       /* 星期徽标要占的宽度 */
    var guard = 0;
    while (g.measureText(dateTxt).width > leftW - bw && fDate > 16 && guard++ < 30) {
      fDate *= 0.94;
      g.font = '600 ' + fDate.toFixed(1) + 'px -apple-system,"PingFang SC","Microsoft YaHei",sans-serif';
    }
    var fLunar = clamp(Math.min(h * 0.185, leftW * 0.26), 24, 112);
    g.font = '700 ' + fLunar.toFixed(1) + 'px -apple-system,"PingFang SC","Microsoft YaHei",sans-serif';
    guard = 0;
    while (g.measureText(info.lunarText || '').width > leftW && fLunar > 18 && guard++ < 30) {
      fLunar *= 0.94;
      g.font = '700 ' + fLunar.toFixed(1) + 'px -apple-system,"PingFang SC","Microsoft YaHei",sans-serif';
    }
    var fSmall = clamp(Math.min(h * 0.052, leftW * 0.045), 11, 24);
    /* 宜 / 忌 要分行排，字大了「宜」一条就吃掉两行，把「忌」整个挤没。
       这里先缩到两组各占一行（最多再缩 24 次），缩不下去才允许折行。 */
    var yTry = 0;
    while (yTry++ < 24 && fSmall > 9 &&
      this.wrapYiJi(g, info, leftW, fSmall, 99).length > 2) {
      fSmall *= 0.93;
    }

    /* 时分秒：整块里最上面一行，跟着秒跳 */
    var fTime = clamp(Math.min(h * 0.118, leftW * 0.135), 24, 84);
    var timeH = fTime * 1.06;

    /* 纵向居中：先把整块高度算出来 */
    var gzLine = fSmall * 1.7;
    var jqLine = fSmall * 1.75;
    var yiLines = this.wrapYiJi(g, info, leftW, fSmall, 2);
    var yiH = yiLines.length * fSmall * 1.62;
    var blockH = timeH + fDate + fLunar * 1.06 + gzLine + jqLine + yiH;

    /* 加了时钟以后整块更高：装不进舞台就整体等比缩，别让「忌」被裁在下面 */
    var availH = h - pad * 1.2;
    if (blockH > availH) {
      var k = availH / blockH;
      fTime = Math.max(16, fTime * k);
      timeH = fTime * 1.06;
      fDate = Math.max(14, fDate * k);
      fLunar = Math.max(16, fLunar * k);
      fSmall = Math.max(9, fSmall * k);
      gzLine = fSmall * 1.7;
      jqLine = fSmall * 1.75;
      yiLines = this.wrapYiJi(g, info, leftW, fSmall, 2);
      yiH = yiLines.length * fSmall * 1.62;
      blockH = timeH + fDate + fLunar * 1.06 + gzLine + jqLine + yiH;
    }
    var top = Math.max(pad * 0.4, (h - blockH) / 2);

    /* ---- 时分秒 ---- */
    var ty = top + fTime;
    this.paintClock(g, pad, ty, fTime, this.now || new Date());

    /* ---- 公历年月日 + 星期 ---- */
    g.textAlign = 'left';
    g.textBaseline = 'alphabetic';
    var dy = ty + timeH * 0.42 + fDate;
    g.fillStyle = C.ink;
    g.font = '600 ' + fDate.toFixed(1) + 'px -apple-system,"PingFang SC","Microsoft YaHei",sans-serif';
    g.fillText(dateTxt, pad, dy);
    var dW = g.measureText(dateTxt).width;

    var badgeH = Math.max(18, fDate * 0.46);
    var fBadge = Math.max(11, badgeH * 0.62);
    var badgeTxt = '星期' + info.week;
    g.font = '600 ' + fBadge.toFixed(1) + 'px -apple-system,"PingFang SC",sans-serif';
    var badgeW = g.measureText(badgeTxt).width + badgeH * 1.1;
    var bx = pad + dW + fDate * 0.28;
    if (bx + badgeW > pad + leftW) bx = pad + leftW - badgeW;
    var byTop = dy - badgeH * 0.98;
    g.fillStyle = 'rgba(255,196,110,.15)';
    roundRect(g, bx, byTop, badgeW, badgeH, badgeH * 0.26);
    g.fill();
    g.fillStyle = C.gold;
    g.textAlign = 'center';
    g.textBaseline = 'middle';
    g.fillText(badgeTxt, bx + badgeW / 2, byTop + badgeH / 2 + 0.5);
    g.textAlign = 'left';
    g.textBaseline = 'alphabetic';

    /* ---- 农历大字 ---- */
    var ly = dy + fLunar * 1.02;
    g.font = '700 ' + fLunar.toFixed(1) + 'px -apple-system,"PingFang SC","Microsoft YaHei",sans-serif';
    g.shadowColor = 'rgba(255,196,110,.38)';
    g.shadowBlur = fLunar * 0.30;
    g.fillStyle = '#fff5e2';
    g.fillText(info.lunarText || '农历不可用', pad, ly);
    g.shadowBlur = 0;

    /* ---- 干支 · 生肖 · 时辰 ---- */
    var gzBits = [];
    if (info.gzYear) gzBits.push(info.gzYear + '年');
    if (info.shengXiao) gzBits.push('属' + info.shengXiao);
    if (info.gzMonth) gzBits.push(info.gzMonth + '月');
    if (info.gzDay) gzBits.push(info.gzDay + '日');
    if (info.timeZhi) gzBits.push(info.timeZhi + '时' + (info.gzTime ? ' ' + info.gzTime : ''));
    var gy = ly + gzLine;
    g.font = '500 ' + fSmall.toFixed(1) + 'px -apple-system,"PingFang SC",sans-serif';
    g.fillStyle = 'rgba(214,226,246,.80)';
    g.fillText(fitText(g, gzBits.join(' · '), leftW), pad, gy);

    /* ---- 节气 / 节日 ---- */
    var jy = gy + jqLine;
    var jBits = [];
    if (info.jieQi) jBits.push('今日 ' + info.jieQi);
    else if (info.nextName) jBits.push(info.nextName + ' 还有 ' + info.nextDays + ' 天');
    if (info.festivals && info.festivals.length) jBits.push(info.festivals.slice(0, 2).join(' / '));
    if (jBits.length) {
      g.font = '600 ' + fSmall.toFixed(1) + 'px -apple-system,"PingFang SC",sans-serif';
      g.fillStyle = 'rgba(255,196,110,.94)';
      g.fillText(fitText(g, jBits.join(' · '), leftW), pad, jy);
    }

    /* ---- 宜 / 忌（放不下就按行折行，最多两行）---- */
    if (yiLines.length) {
      var yy = jy + fSmall * 1.35;
      for (var i = 0; i < yiLines.length; i++) {
        var row = yiLines[i];
        g.font = '700 ' + (fSmall * 1.02).toFixed(1) + 'px -apple-system,"PingFang SC",sans-serif';
        g.fillStyle = row.color;
        g.fillText(row.label, pad, yy + i * fSmall * 1.62);
        var lw = g.measureText(row.label).width;
        g.font = '500 ' + fSmall.toFixed(1) + 'px -apple-system,"PingFang SC",sans-serif';
        g.fillStyle = 'rgba(216,228,246,.74)';
        g.fillText(row.text, pad + lw + fSmall * 0.7, yy + i * fSmall * 1.62);
      }
    }

    /* ---- 右栏：当月网格（与左栏垂直居中） ---- */
    this.paintMonth(g, w - pad - gridW, Math.max(pad * 0.4, (h - gridH) / 2), gridW, cell, info);
  };

  /* 把「宜 / 忌」折成最多 n 行，超出的截断（返回 [{label,color,text}]） */
  NianLi.prototype.wrapYiJi = function (g, info, maxW, fSmall, maxRows) {
    var out = [];
    var groups = [];
    if (info.yi && info.yi.length) groups.push({ label: '宜', color: C.green, items: info.yi });
    if (info.ji && info.ji.length) groups.push({ label: '忌', color: C.red, items: info.ji });
    if (!groups.length) return out;
    var labelW = fSmall * 2.0;
    for (var gi = 0; gi < groups.length && out.length < maxRows; gi++) {
      var gp = groups[gi];
      g.font = '500 ' + fSmall.toFixed(1) + 'px -apple-system,"PingFang SC",sans-serif';
      var avail = maxW - labelW;
      var joined = gp.items.join(' ');
      if (g.measureText(joined).width <= avail) {
        out.push({ label: gp.label, color: gp.color, text: joined });
        continue;
      }
      /* 折两行：按能放下的字数切 */
      var cut = joined.length;
      while (cut > 1 && g.measureText(joined.slice(0, cut)) .width > avail) cut--;
      var head = joined.slice(0, cut);
      var tail = joined.slice(cut).replace(/^\s+/, '');
      out.push({ label: gp.label, color: gp.color, text: head });
      if (tail && out.length < maxRows) {
        out.push({ label: '', color: gp.color, text: fitText(g, tail, avail) });
      }
    }
    return out;
  };

  NianLi.prototype.paintMonth = function (g, x0, y0, gridW, cell, info) {
    var month = info.month;
    if (!month || !cell) return;
    var fHead = clamp(cell * 0.34, 8, 15);
    var fDay = clamp(cell * 0.42, 9, 20);
    var fLunar = clamp(cell * 0.26, 7, 12);
    var headY = y0 + fHead;
    var ws = ['日', '一', '二', '三', '四', '五', '六'];
    g.textAlign = 'center';
    g.textBaseline = 'middle';
    g.font = '600 ' + fHead.toFixed(1) + 'px -apple-system,"PingFang SC",sans-serif';
    for (var i = 0; i < 7; i++) {
      g.fillStyle = (i === 0 || i === 6) ? 'rgba(255,160,140,.66)' : 'rgba(190,206,232,.5)';
      g.fillText(ws[i], x0 + cell * (i + 0.5), headY);
    }
    var rows = month.rows || 6;
    for (var r = 0; r < rows; r++) {
      for (var c = 0; c < 7; c++) {
        var idx = r * 7 + c;
        var cellData = month.cells[idx];
        if (!cellData) continue;
        var cx = x0 + cell * (c + 0.5);
        var cy = headY + cell * (r + 0.62);
        var isJq = !!cellData.jq;
        if (cellData.today) {
          g.beginPath();
          g.arc(cx, cy, cell * 0.44, 0, Math.PI * 2);
          g.fillStyle = 'rgba(255,196,110,.20)';
          g.fill();
          g.lineWidth = 1.2;
          g.strokeStyle = 'rgba(255,196,110,.85)';
          g.stroke();
        }
        g.font = (cellData.today ? '700 ' : '500 ') + fDay.toFixed(1) + 'px -apple-system,"PingFang SC",sans-serif';
        g.fillStyle = cellData.today ? '#fff6e4'
          : ((c === 0 || c === 6) ? 'rgba(255,168,148,.9)' : 'rgba(233,240,252,.9)');
        g.fillText(String(cellData.day), cx, cy - cell * 0.14);

        var sub = cellData.jq || cellData.lday || '';
        if (sub === '初一' || sub === '初十' || sub.charAt(sub.length - 1) === '十') { /* 保留 */ }
        g.font = '500 ' + fLunar.toFixed(1) + 'px -apple-system,"PingFang SC",sans-serif';
        g.fillStyle = isJq ? 'rgba(255,196,110,.95)'
          : (cellData.today ? 'rgba(255,224,178,.9)' : 'rgba(176,192,216,.6)');
        g.fillText(fitText(g, sub, cell * 0.92), cx, cy + cell * 0.26);
      }
    }
    g.textAlign = 'left';
    g.textBaseline = 'alphabetic';
  };

  NianLi.prototype.setVisible = function (v) {
    this.el.hidden = !v;
    if (v) {
      this._w = 0; this._h = 0;
      var self = this;
      setTimeout(function () { self.resize(); }, 40);
    }
  };
  NianLi.prototype.setFake = function (fake) { this.fake = !!fake; };
  NianLi.prototype.setPlaying = function (p) { this.playing = !!p; };
  NianLi.prototype.resetScene = function () { this.t = 0; };
  NianLi.prototype.clear = function () {
    if (this.g) this.g.clearRect(0, 0, this.w, this.h);
  };

  NianLi.prototype.destroy = function () {
    clearInterval(this.timer);
    clearInterval(this.watch);
    if (this.ro) { this.ro.disconnect(); this.ro = null; }
    this.g = null;
    if (this.el) this.el.innerHTML = '';
  };

  global.MPViz.register({
    id: 'nianli',
    label: '万年历 · 农历 / 宜忌 / 月历',
    labelEn: 'Perpetual Calendar · Lunar & Almanac',
    group: '时钟',
    groupEn: 'Clock',
    groupOrder: 5,
    order: 20,
    stageClass: 'viz-nianli-on',
    description: '频谱区显示万年历：公历星期、大字农历、干支生肖、节气与节日、今日宜忌、当月日历网格，底部一层随歌律动的频谱',
    create: function (el, n, ctx) { return new NianLi(el, n, ctx); }
  });
})(window);