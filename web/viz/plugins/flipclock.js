/* 翻页时钟 · 频谱
 *
 * 平板当钟用的实用型频谱：
 *   24 小时制 HH:MM:SS，翻页动画；
 *   公历 2026年12月13日 星期日；
 *   农历（Intl 中国历，含闰月）+ 今日节日 / 下一个节日倒计时；
 *   背景是一层很淡的频谱辉光，随音乐律动但不干扰读秒。
 *
 * 为什么时钟自己做定时器：频谱插件在暂停时会冻结 rAF，但钟必须一直走。
 * 所以时间用 setInterval（每 300ms 校一次，只在校时变化时改 DOM），
 * 背景频谱仍由播放器的 draw() 驱动 —— 暂停时背景静止，钟照走。
 */
(function (global) {
  'use strict';
  if (!global.MPViz) return;

  var DAY = 86400000;
  var WEEK = ['星期日', '星期一', '星期二', '星期三', '星期四', '星期五', '星期六'];

  /* ---------- 农历 ---------- */
  var lunarFmt = null;
  function lunarFormatter() {
    if (lunarFmt !== null) return lunarFmt;
    try {
      lunarFmt = new Intl.DateTimeFormat('zh-CN-u-ca-chinese', {
        year: 'numeric', month: 'long', day: 'numeric'
      });
    } catch (e) {
      lunarFmt = false;
    }
    return lunarFmt;
  }

  var CN_MONTH = {
    '正': 1, '一': 1, '二': 2, '三': 3, '四': 4, '五': 5, '六': 6,
    '七': 7, '八': 8, '九': 9, '十': 10, '十一': 11, '十二': 12,
    '冬': 11, '腊': 12, '子': 11, '丑': 12
  };

  function monthNum(name) {
    var s = String(name || '').replace(/^闰/, '').replace(/月$/, '');
    if (CN_MONTH[s]) return CN_MONTH[s];
    var n = parseInt(s, 10);
    return isFinite(n) ? n : 0;
  }

  var CN_D = ['', '一', '二', '三', '四', '五', '六', '七', '八', '九', '十'];
  function dayCN(d) {
    d = Number(d) || 0;
    if (d <= 0) return '';
    if (d <= 10) return '初' + CN_D[d];
    if (d < 20) return '十' + CN_D[d - 10];
    if (d === 20) return '二十';
    if (d < 30) return '廿' + CN_D[d - 20];
    return '三十';
  }

  function prettyMonth(name, num) {
    var s = String(name || '');
    if (s.indexOf('闰') === 0) return '闰' + prettyMonth(s.slice(1), num);
    if (num === 1) return '正月';
    if (num === 11) return '冬月';
    if (num === 12) return '腊月';
    return s || (num + '月');
  }

  /* 返回 {month, day, name, leap}；不支持 Intl 中国历时返回 null */
  function lunarOf(date) {
    var fmt = lunarFormatter();
    if (!fmt) return null;
    try {
      var parts = fmt.formatToParts(date);
      var monthName = '', day = 0;
      for (var i = 0; i < parts.length; i++) {
        if (parts[i].type === 'month') monthName = parts[i].value;
        else if (parts[i].type === 'day') day = parseInt(parts[i].value, 10) || 0;
      }
      var leap = /^闰/.test(monthName);
      var num = monthNum(monthName);
      if (!num || !day) return null;
      return {
        month: num,
        day: day,
        leap: leap,
        name: (leap ? '闰' : '') + prettyMonth(monthName, num) + dayCN(day)
      };
    } catch (e) {
      return null;
    }
  }

  /* ---------- 节日 ---------- */
  /* 农历节日：key = 月-日 */
  var LUNAR_FEST = {
    '1-1': '春节', '1-15': '元宵节', '2-2': '龙抬头',
    '5-5': '端午节', '7-7': '七夕', '7-15': '中元节',
    '8-15': '中秋节', '9-9': '重阳节', '10-1': '寒衣节',
    '10-15': '下元节', '12-8': '腊八节', '12-23': '小年'
  };
  /* 公历节日：key = 月-日 */
  var SOLAR_FEST = {
    '1-1': '元旦', '2-14': '情人节', '3-8': '妇女节', '3-12': '植树节',
    '4-1': '愚人节', '5-1': '劳动节', '5-4': '青年节', '6-1': '儿童节',
    '7-1': '建党节', '8-1': '建军节', '9-10': '教师节', '10-1': '国庆节',
    '12-24': '平安夜', '12-25': '圣诞节'
  };
  /* 法定放假的几个（只在名字后面加个标记，不猜调休安排） */
  var LEGAL = {
    '元旦': 1, '春节': 1, '清明节': 1, '劳动节': 1, '端午节': 1, '中秋节': 1, '国庆节': 1
  };

  /* 清明：21 世纪近似公式，误差最多一天，够日历用 */
  function qingmingDay(y) {
    var d = Math.floor((y % 100) * 0.2422 + 4.81) - Math.floor((y % 100) / 4);
    return d < 4 ? 4 : (d > 6 ? 6 : d);
  }

  function festOf(date, lunar) {
    var m = date.getMonth() + 1, d = date.getDate();
    var key = m + '-' + d;
    var solar = SOLAR_FEST[key] || '';
    if (m === 4 && d === qingmingDay(date.getFullYear())) solar = '清明节';
    var names = [];
    if (solar) names.push(solar);
    if (lunar) {
      var lk = lunar.month + '-' + lunar.day;
      var lf = LUNAR_FEST[lk];
      if (lf && !lunar.leap) names.push(lf);
      /* 除夕：明天是正月初一 */
      var tom = lunarOf(new Date(date.getTime() + DAY));
      if (tom && tom.month === 1 && tom.day === 1 && !tom.leap) names.push('除夕');
    }
    if (!names.length) return null;
    var legal = names.some(function (n) { return !!LEGAL[n]; });
    return { names: names, legal: legal, text: names.join(' · ') };
  }

  /* 往后找最近的节日（最多 120 天），返回 {name, days, legal} */
  function nextFest(from) {
    for (var i = 1; i <= 120; i++) {
      var d = new Date(from.getTime() + i * DAY);
      d.setHours(12, 0, 0, 0);
      var f = festOf(d, lunarOf(d));
      if (f) return { name: f.names[0], days: i, legal: f.legal };
    }
    return null;
  }

  /* ---------- 翻页数字 ---------- */
  function Unit(parent) {
    var el = document.createElement('div');
    el.className = 'mpfc-unit';
    el.innerHTML =
      '<div class="mpfc-card mpfc-upper"><span></span></div>' +
      '<div class="mpfc-card mpfc-lower"><span></span></div>' +
      '<div class="mpfc-card mpfc-flip-up"><span></span></div>' +
      '<div class="mpfc-card mpfc-flip-down"><span></span></div>';
    parent.appendChild(el);
    this.el = el;
    this.upper = el.querySelector('.mpfc-upper span');
    this.lower = el.querySelector('.mpfc-lower span');
    this.fu = el.querySelector('.mpfc-flip-up');
    this.fuS = this.fu.querySelector('span');
    this.fd = el.querySelector('.mpfc-flip-down');
    this.fdS = this.fd.querySelector('span');
    this.value = '';
    this._timer = 0;
  }

  Unit.prototype.set = function (v) {
    if (v === this.value) return;
    var old = this.value;
    this.value = v;
    this.upper.textContent = v;
    this.fdS.textContent = v;
    if (!old) {
      /* 第一次：直接显示，不做翻页 */
      this.lower.textContent = v;
      this.fuS.textContent = v;
      return;
    }
    this.fuS.textContent = old;
    var fu = this.fu, fd = this.fd, self = this;
    fu.style.animation = 'none';
    fd.style.animation = 'none';
    void fu.offsetWidth;
    fu.style.animation = '';
    fd.style.animation = '';
    clearTimeout(this._timer);
    /* 动画结束后把静态下层对齐到新值，下次翻页的起点才正确 */
    this._timer = setTimeout(function () { self.lower.textContent = self.value; }, 640);
  };

  Unit.prototype.destroy = function () {
    clearTimeout(this._timer);
    if (this.el && this.el.parentNode) this.el.parentNode.removeChild(this.el);
  };

  /* ---------- 样式（只注入一次） ---------- */
  var CSS = [
    '.mpfc{position:absolute;inset:0;display:flex;flex-direction:column;align-items:center;justify-content:center;/* 内容比容器高时靠上对齐，别把上面裁掉 */justify-content:safe center;background:radial-gradient(120% 90% at 50% 42%,#0d1526 0%,#070b14 55%,#03050a 100%);',
    'gap:calc(var(--u,40px) * .26);color:#fff;font-family:-apple-system,BlinkMacSystemFont,"SF Pro Display","Helvetica Neue","PingFang SC","Microsoft YaHei",sans-serif;',
    'pointer-events:none;user-select:none;-webkit-user-select:none;overflow:hidden}',
    '.mpfc-bg{position:absolute;inset:0;width:100%;height:100%;display:block;z-index:0}',
    '.mpfc-inner{position:relative;z-index:2;display:flex;flex-direction:column;align-items:center;gap:calc(var(--u,40px) * .22);max-width:100%;max-height:100%;box-sizing:border-box}',
    /* 全屏改由 canvas 画整块时钟（连数字卡一起）：Safari 16 的 top layer 里，
       DOM 只要有翻页这类重排，整层就停止合成 —— 表现成「秒一跳就没了」。
       全屏时 DOM 层彻底不动（也不隐藏成 0 尺寸，只是不显示），画面全靠 canvas 每帧重画。 */
    '.mpfc.is-canvas .mpfc-inner{opacity:0}',
    /* 真全屏（top layer）里老 Safari 对 inset 解析不稳，四边显式给一遍，避免容器只剩 0 高把日期/农历挤没 */
    '#stage:fullscreen .mpfc,#stage:-webkit-full-screen .mpfc{top:0;left:0;right:0;bottom:0;width:100%;height:100%}',
    /* 全屏里日期/农历改由 canvas 直接绘制：Safari 进全屏(top layer)后这些静态文字层经常
       不重绘（换一层、加动画都救不回来），画进每帧重绘的 canvas 才稳定可见。
       用 color:transparent 而不是 visibility:hidden —— 前者保持正常布局，
       老 Safari 对隐藏层的 getBoundingClientRect 有时会给 0，canvas 就再也算不出位置。 */
    '#stage:fullscreen .mpfc-date,#stage:-webkit-full-screen .mpfc-date,' +
      '#stage:fullscreen .mpfc-sub,#stage:-webkit-full-screen .mpfc-sub{color:transparent!important}',
    '#stage:fullscreen .mpfc-date *, #stage:-webkit-full-screen .mpfc-date *,' +
      '#stage:fullscreen .mpfc-sub *, #stage:-webkit-full-screen .mpfc-sub *{color:transparent!important}',
    '#stage:fullscreen .mpfc-inner,#stage:-webkit-full-screen .mpfc-inner{max-width:100%;max-height:100%}',
    '.mpfc-clock{display:flex;align-items:center;flex-wrap:nowrap;gap:calc(var(--u,40px) * .12)}',
    '.mpfc-unit{position:relative;width:var(--u,40px);height:calc(var(--u,40px) * 1.58);',
    'border-radius:calc(var(--u,40px) * .13);background:#0d1117;',
    'box-shadow:0 calc(var(--u,40px) * .06) calc(var(--u,40px) * .22) rgba(0,0,0,.55),0 0 0 1px rgba(255,255,255,.07),',
    '0 0 calc(var(--u,40px) * .5) rgba(var(--mpfc-rgb,120,190,255),.10)}',
    '.mpfc-card{position:absolute;left:0;width:100%;height:50%;overflow:hidden;',
    'background:linear-gradient(180deg,#1b2230,#141a25);backface-visibility:hidden;-webkit-backface-visibility:hidden}',
    '.mpfc-card span{position:absolute;left:0;width:100%;height:calc(var(--u,40px) * 1.58);',
    'line-height:calc(var(--u,40px) * 1.58);text-align:center;',
    'font-size:calc(var(--u,40px) * 1.06);font-weight:600;letter-spacing:-.02em;',
    'font-variant-numeric:tabular-nums;font-feature-settings:"tnum";',
    'color:#f2f6ff;text-shadow:0 0 calc(var(--u,40px) * .3) rgba(var(--mpfc-rgb,120,190,255),.28)}',
    '.mpfc-upper,.mpfc-flip-up{top:0;border-radius:calc(var(--u,40px) * .13) calc(var(--u,40px) * .13) 0 0}',
    '.mpfc-lower,.mpfc-flip-down{bottom:0;border-radius:0 0 calc(var(--u,40px) * .13) calc(var(--u,40px) * .13)}',
    '.mpfc-upper span,.mpfc-flip-up span{top:0}',
    '.mpfc-lower span,.mpfc-flip-down span{bottom:0}',
    '.mpfc-upper::after,.mpfc-flip-up::after{content:"";position:absolute;left:0;right:0;bottom:0;height:1px;background:rgba(0,0,0,.55)}',
    '.mpfc-flip-up{transform-origin:50% 100%;z-index:4;animation:mpfc-up .3s cubic-bezier(.4,0,.9,.45) forwards}',
    '.mpfc-flip-down{transform-origin:50% 0;z-index:3;transform:rotateX(90deg);animation:mpfc-down .3s .3s cubic-bezier(.1,.6,.6,1) forwards}',
    '@keyframes mpfc-up{0%{transform:rotateX(0)}100%{transform:rotateX(-90deg)}}',
    '@keyframes mpfc-down{0%{transform:rotateX(90deg)}100%{transform:rotateX(0)}}',
    '.mpfc-colon{display:flex;flex-direction:column;justify-content:center;gap:calc(var(--u,40px) * .18);',
    'width:calc(var(--u,40px) * .3);height:calc(var(--u,40px) * 1.58)}',
    '.mpfc-colon i{display:block;width:calc(var(--u,40px) * .11);height:calc(var(--u,40px) * .11);',
    'margin:0 auto;border-radius:50%;background:rgba(var(--mpfc-rgb,120,190,255),.75);',
    'box-shadow:0 0 calc(var(--u,40px) * .12) rgba(var(--mpfc-rgb,120,190,255),.55)}',
    '.mpfc-date{font-size:calc(var(--u,40px) * .32);letter-spacing:.04em;color:rgba(255,255,255,.9);text-align:center;white-space:nowrap}',
    '.mpfc-sub{font-size:calc(var(--u,40px) * .24);letter-spacing:.03em;color:rgba(var(--mpfc-rgb,120,190,255),.92);text-align:center;line-height:1.45;max-width:100%}',
    '.mpfc-sub b{color:#ffd479;font-weight:600}',
    '.mpfc-hint{font-size:calc(var(--u,40px) * .18);color:rgba(255,255,255,.34);letter-spacing:.08em}',
    '.mpfc-today{color:#ffd479}',
    '@media (max-width:520px){.mpfc-date{font-size:calc(var(--u,40px) * .42)}}'
  ].join('');

  function injectCSS() {
    if (global.document.getElementById('mpfc-style')) return;
    var s = global.document.createElement('style');
    s.id = 'mpfc-style';
    s.textContent = CSS;
    global.document.head.appendChild(s);
  }

  var RGB = {
    amber: '255,196,110',
    green: '110,255,190',
    blue: '120,190,255',
    white: '225,238,255'
  };

  /* ---------- 插件主体 ---------- */
  function FlipClock(el, n, ctx) {
    this.el = el;
    this.n = n || 48;
    this.ctx = ctx || {};
    this.playing = false;
    this.fake = false;
    this.color = 'blue';
    this.t = 0;
    this._lastTickAt = 0;
    this._lastSec = -1;
    this._lastDay = '';
    this.levels = new Array(this.n).fill(0);
    /* 全屏纯 canvas 时钟的状态：每格保存当前值、上一个值与翻页开始时间 */
    this.cells = [];
    for (var ci = 0; ci < 6; ci++) this.cells.push({ cur: '', prev: '', t0: 0 });
    this._dateTxt = '';
    this._subTxt = '';

    el.hidden = true;
    el.innerHTML = '';
    injectCSS();

    var root = document.createElement('div');
    root.className = 'mpfc';
    root.setAttribute('style', '--mpfc-rgb:' + (RGB[this.color] || RGB.blue));
    this.canvas = document.createElement('canvas');
    this.canvas.className = 'mpfc-bg';
    this.canvas.style.transform = 'translateZ(0)';
    this.canvas.style.willChange = 'transform';
    root.appendChild(this.canvas);

    var inner = document.createElement('div');
    inner.className = 'mpfc-inner';

    var clock = document.createElement('div');
    clock.className = 'mpfc-clock';
    inner.appendChild(clock);

    this.h1 = new Unit(clock);
    this.h2 = new Unit(clock);
    clock.appendChild(this._colon());
    this.m1 = new Unit(clock);
    this.m2 = new Unit(clock);
    clock.appendChild(this._colon());
    this.s1 = new Unit(clock);
    this.s2 = new Unit(clock);

    this.dateEl = document.createElement('div');
    this.dateEl.className = 'mpfc-date';
    inner.appendChild(this.dateEl);

    this.subEl = document.createElement('div');
    this.subEl.className = 'mpfc-sub';
    inner.appendChild(this.subEl);

    root.appendChild(inner);
    el.appendChild(root);
    this.root = root;
    this.g = this.canvas.getContext('2d');

    this.resize();
    if (global.ResizeObserver) {
      var self = this;
      this.ro = new ResizeObserver(function () { self.resize(); });
      this.ro.observe(el);
    }

    this.tick(true);
    var me = this;
    this.timer = setInterval(function () { me.tick(false); }, 300);
    /* 8 秒一次「重画布心跳」：Safari 全屏 top layer 里的 canvas 合成层会被回收，
       表现为跑一会之后秒、年月日、星期、农历一起消失。这里定期重建这一层。 */
    this.heart = setInterval(function () { me.hardRefresh(); }, 8000);
    /* 看门狗：全屏里 rAF 被停掉时，draw 不再跑，时钟就冻住。
       每秒查一次「上一次绘制超过 1.6 秒」，超了就自己 tick + 重画。 */
    this.watch = setInterval(function () {
      if (me.el.hidden || !me.g) return;
      if (Date.now() - (me._lastDrawAt || 0) < 1600) return;
      me.tick(true);
      me.redraw();
    }, 1000);

    /* 平板当钟：尽量别让屏幕睡过去。第一次触摸时申请，失败就算了。 */
    this._wake = function () { me.keepAwake(); };
    global.document.addEventListener('pointerdown', this._wake, { once: true, passive: true });
    this._vis = function () { if (!global.document.hidden) me.keepAwake(); };
    global.document.addEventListener('visibilitychange', this._vis);
    /* 进出全屏会重建合成层、尺寸也变了：重新量一次并强制刷一帧读数 */
    this._fs = function () {
      var d = global.document;
      if (!(d.fullscreenElement || d.webkitFullscreenElement)) {
        /* 退出全屏：DOM 冻结了一整段时间，必须整块刷新一次再显示 */
        if (me.root) me.root.classList.remove('is-canvas');
        me._lastDay = '';
        me.tick(true);
        me.redraw();
        return;
      }
      /* 全屏过渡有动画，第一次量到的常是中间态：0ms / 60 / 140 / 320 / 700ms 各补一次，
         尺寸一旦稳定就以最后一次为准。 */
      var n = 0;
      var again = function () {
        me.resize();
        me.tick(true);
        n++;
        if (n === 1) setTimeout(again, 60);
        else if (n === 2) setTimeout(again, 140);
        else if (n === 3) setTimeout(again, 320);
        else if (n === 4) setTimeout(again, 700);
      };
      again();
    };
    global.document.addEventListener('fullscreenchange', this._fs);
    global.document.addEventListener('webkitfullscreenchange', this._fs);
  }

  FlipClock.prototype._colon = function () {
    var c = document.createElement('div');
    c.className = 'mpfc-colon';
    c.innerHTML = '<i></i><i></i>';
    return c;
  };

  FlipClock.prototype.keepAwake = function () {
    var nav = global.navigator;
    if (!nav || !nav.wakeLock || !nav.wakeLock.request) return;
    if (this._lock) return;
    var self = this;
    try {
      nav.wakeLock.request('screen').then(function (l) {
        self._lock = l;
        l.addEventListener('release', function () { self._lock = null; });
      }).catch(function () {});
    } catch (e) { /* 不支持就不强求 */ }
  };

  FlipClock.prototype.resize = function () {
    /* 用 clientWidth/Height：创建时元素可能还没进入布局，getBoundingClientRect
       会拿到未裁剪的父容器尺寸，算出来的字号偏大（直接被裁掉一行）。
       宽度按「6 个数字卡 + 2 个冒号 + 7 个间隙」≈ 7.7u，高度按整块 ≈ 3.2u 取小值。
       （时/分/秒各两位，每个位是一个独立的翻页卡，不是一卡两个数字。） */
    var vw = global.innerWidth || 0, vh = global.innerHeight || 0;
    var w = this.el.clientWidth || 0;
    var h = this.el.clientHeight || 0;
    /* Safari 进/出全屏时 clientWidth/Height 有几帧是过渡值，甚至会给到比视口还大的数。
       一旦读大会把整块时钟撑出容器：两侧裁掉秒位、下边裁掉年月日/农历/星期，
       表现就是「全屏后这些图层消失」。所以只要读数比视口大就按视口算。 */
    if (!w || (vw && w > vw + 2)) w = vw || 640;
    if (!h || (vh && h > vh + 2)) h = vh || 360;
    w = Math.max(140, w);
    h = Math.max(110, h);
    var u = Math.min((w * 0.88) / 7.7, (h * 0.80) / 3.2);
    // 再按视口封一次顶：不管容器怎么算，字号都不该超出一屏
    if (vw) u = Math.min(u, (vw * 0.88) / 7.7);
    if (vh) u = Math.min(u, (vh * 0.80) / 3.2);
    u = Math.max(12, Math.min(u, 190));
    u = Math.round(u * 10) / 10;
    this.root.style.setProperty('--u', u + 'px');
    this.u = u;
    this.w = w;
    this.h = h;
    var dpr = Math.min(2, global.devicePixelRatio || 1);
    this.dpr = dpr;
    this.canvas.width = Math.round(w * dpr);
    this.canvas.height = Math.round(h * dpr);
    this.canvas.style.width = w + 'px';
    this.canvas.style.height = h + 'px';
    if (this.g) this.g.setTransform(dpr, 0, 0, dpr, 0, 0);
    this.paintFull();
    /* 全屏下 DOM 是冻住的，尺寸变了必须让 canvas 立刻按新尺寸重画 */
    if (this._isFull()) this.redraw();
  };

  FlipClock.prototype._isFull = function () {
    var d = global.document;
    return !!(d.fullscreenElement || d.webkitFullscreenElement);
  };

  /* 全屏专用的绘制：深色底 + 年月日/星期 + 农历/节日。
     这几层在 Safari 全屏里 DOM 文字经常不重绘，改画在每帧刷新的 canvas 上就稳了。 */
  FlipClock.prototype.paintFull = function () {
    if (!this._isFull()) return;
    if (!this._dateTxt) this._setDateText(new Date());
    this.paintBg();
    this.paintClock();
  };

  FlipClock.prototype.paintBg = function () {
    var g = this.g;
    if (!g) return;
    var w = this.w, h = this.h;
    if (!w || !h) return;
    g.fillStyle = '#03050a';
    g.fillRect(0, 0, w, h);
    /* 每次现建渐变：canvas 尺寸被重置后，老 Safari 复用旧的 gradient 对象会画不出东西 */
    try {
      var grd = g.createRadialGradient(w / 2, h * 0.42, 0, w / 2, h * 0.42, Math.max(w, h) * 0.78);
      grd.addColorStop(0, '#0d1526');
      grd.addColorStop(0.55, '#070b14');
      grd.addColorStop(1, '#03050a');
      g.fillStyle = grd;
      g.fillRect(0, 0, w, h);
    } catch (e) { /* 渐变失败就留纯色底，别把后面的绘制一起带走 */ }
  };

  /* 全屏「跑一会之后秒 / 年月日 / 星期 / 农历消失」的兜底：
     Safari 16 的 top layer 里，canvas 的合成层跑久了会被系统回收或停止更新，
     画布内容看着“静止并逐渐变黑”。周期性重新分配画布 + 换一次 transform，
     强制 Safari 建一个新的合成层，同时把时间与文字重画一遍。 */
  FlipClock.prototype.hardRefresh = function () {
    if (!this.g || this.el.hidden) return;
    var w = this.w, h = this.h;
    if (!w || !h) { this.resize(); return; }
    /* 全屏时绝不能动 DOM（也不重建画布后备存储）：
       Safari 16 的 top layer 里，任何一次样式/布局变更都会让整层停止合成，
       而这里改 canvas.width 与 root.style.transform 正是最典型的两种。
       全屏只做“重画一帧”，其余靠每帧 draw 续命。 */
    if (this._isFull()) {
      this.tick(true);
      this.paintFull();
      return;
    }
    var dpr = this.dpr || 1;
    try {
      this.canvas.width = Math.round(w * dpr);
      this.canvas.height = Math.round(h * dpr);
      this.g.setTransform(dpr, 0, 0, dpr, 0, 0);
      var alt = this._alt = !this._alt;
      this.canvas.style.transform = alt ? 'translateZ(0) scale(1.0002)' : 'translateZ(0)';
      /* 数字卡是普通 DOM，同样会被 top layer 冻住：整块容器也换一次合成层 */
      if (this.root) this.root.style.transform = alt ? 'translateZ(0)' : 'translateZ(0) scale(1.0001)';
    } catch (e) {
      try { window.__mpMark && window.__mpMark('flipclock:hard-refresh-failed'); } catch (e2) {}
    }
    this.tick(true);
    this.redraw();
  };

  /* 用最近一帧的数据重画一次（心跳与全屏切回都用它，不需要等下一帧动画） */
  FlipClock.prototype.redraw = function () {
    if (!this.g) return;
    if (this._isFull()) { this.paintFull(); return; }
    this.draw(this.levels || [], null, 0, null);
  };

  /* ── 全屏纯 canvas 时钟 ──────────────────────────────
     Safari 16 的 top layer 里，DOM 一旦发生翻页这类重排，整层就停止合成：
     「秒一跳就没了、分一跳又没了」就是这么来的。所以全屏时 DOM 完全冻住，
     连数字卡一起画进 canvas —— canvas 每帧重画，不受重排影响。 */
  function roundPath(g, x, y, w, h, r) {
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

  FlipClock.prototype.paintClock = function () {
    var g = this.g, w = this.w, h = this.h;
    if (!g || !w || !h) return;
    var u = this.u || Math.min(w / 7.7, h / 3.2);
    var cw = u, chh = u * 1.58, gap = u * 0.12, colW = u * 0.3, rad = u * 0.13;
    var totalW = 6 * cw + 2 * colW + 7 * gap;
    var dateFs = u * 0.46, subFs = u * 0.34;
    var gapDate = u * 0.34, gapSub = u * 0.3;
    var blockH = chh + gapDate + dateFs + gapSub + subFs;
    var top = Math.max(8, (h - blockH) / 2);
    var x0 = (w - totalW) / 2;
    var half = chh / 2;
    var now = Date.now();
    var self = this;

    var xs = [];
    var x = x0;
    for (var i = 0; i < 6; i++) {
      xs.push(x);
      x += cw + gap;
      if (i === 1 || i === 3) x += colW + gap;
    }

    var paintDigit = function (px, py, text, clipY, clipH) {
      if (!text) return;
      g.save();
      if (clipH != null) {
        g.beginPath();
        g.rect(px, clipY, cw, clipH);
        g.clip();
      }
      g.fillStyle = '#f2f6ff';
      g.textAlign = 'center';
      g.textBaseline = 'middle';
      g.font = '600 ' + (u * 1.06).toFixed(1) + 'px -apple-system,"PingFang SC","Helvetica Neue",sans-serif';
      g.fillText(text, px + cw / 2, py + chh / 2 + chh * 0.012);
      g.restore();
    };

    for (var k = 0; k < 6; k++) {
      var cell = this.cells[k];
      var px = xs[k];
      var prog = cell.t0 ? (now - cell.t0) / 600 : 1;
      if (prog > 1) prog = 1;

      /* 卡片底 */
      roundPath(g, px, top, cw, chh, rad);
      g.fillStyle = '#151b26';
      g.fill();
      g.save();
      roundPath(g, px, top, cw, chh, rad);
      g.clip();
      g.fillStyle = 'rgba(255,255,255,.05)';
      g.fillRect(px, top, cw, half);
      g.restore();

      /* 当前值：整卡先画好，翻页时再局部覆盖 */
      paintDigit(px, top, cell.cur, null, null);

      if (prog < 1 && cell.prev && cell.prev !== cell.cur) {
        if (prog < 0.5) {
          /* 上半：旧数字的上半从下往上被折走，露出新数字的上半 */
          var hh = half * (1 - prog * 2);
          if (hh > 0.5) {
            g.save();
            g.beginPath();
            g.rect(px, top, cw, hh);
            g.clip();
            g.fillStyle = '#151b26';
            g.fillRect(px, top, cw, half);
            g.restore();
            paintDigit(px, top, cell.prev, top, half);
          }
        } else {
          /* 下半：旧数字的下半先留着，新数字的下半从上方展开 */
          var t2 = prog * 2 - 1;
          g.save();
          g.beginPath();
          g.rect(px, top + half, cw, half);
          g.clip();
          g.fillStyle = '#151b26';
          g.fillRect(px, top + half, cw, half);
          g.restore();
          paintDigit(px, top, cell.prev, top + half, half);

          g.save();
          g.beginPath();
          g.rect(px, top + half, cw, half * t2);
          g.clip();
          g.fillStyle = '#151b26';
          g.fillRect(px, top + half, cw, half);
          g.restore();
          paintDigit(px, top, cell.cur, top + half, half * t2);
        }
      }

      /* 中缝 */
      g.fillStyle = 'rgba(0,0,0,.55)';
      g.fillRect(px, top + half - 0.5, cw, 1);

      /* 卡片描边 */
      roundPath(g, px + 0.5, top + 0.5, cw - 1, chh - 1, rad);
      g.strokeStyle = 'rgba(255,255,255,.07)';
      g.lineWidth = 1;
      g.stroke();
    }

    /* 两个冒号 */
    var dotR = u * 0.055;
    var colonX = [xs[2] - gap - colW / 2, xs[4] - gap - colW / 2];
    for (var ci = 0; ci < 2; ci++) {
      var cx = colonX[ci];
      var cyMid = top + chh / 2;
      g.fillStyle = 'rgba(240,200,140,.9)';
      for (var dj = 0; dj < 2; dj++) {
        var cy = cyMid + (dj ? 1 : -1) * u * 0.26;
        g.beginPath();
        g.arc(cx, cy, dotR, 0, Math.PI * 2);
        g.fill();
      }
    }

    /* 年月日 / 星期 */
    var yDate = top + chh + gapDate + dateFs / 2;
    g.textAlign = 'center';
    g.textBaseline = 'middle';
    g.font = '600 ' + dateFs.toFixed(1) + 'px -apple-system,"PingFang SC","Microsoft YaHei",sans-serif';
    g.fillStyle = 'rgba(255,255,255,.92)';
    g.fillText(this._dateTxt || '', w / 2, yDate, w * 0.94);

    /* 农历 / 节假日 */
    var ySub = yDate + dateFs / 2 + gapSub + subFs / 2;
    g.font = '500 ' + subFs.toFixed(1) + 'px -apple-system,"PingFang SC","Microsoft YaHei",sans-serif';
    g.fillStyle = 'rgba(255,196,110,.92)';
    g.fillText(this._subTxt || '', w / 2, ySub, w * 0.94);
  };

  FlipClock.prototype.setColor = function (name) {
    if (!RGB[name]) return;
    this.color = name;
    this.root.setAttribute('style', '--mpfc-rgb:' + RGB[name]);
  };

  FlipClock.prototype.setVisible = function (v) {
    this.el.hidden = !v;
    if (v) {
      this._w = 0; this._h = 0; this.tick(true);
      /* 从别的插件切回来 / 退出再进入全屏时，canvas 合成层是旧的，补一次重建 */
      var self = this;
      setTimeout(function () { self.hardRefresh(); }, 60);
    }
  };
  FlipClock.prototype.setFake = function (fake) { this.fake = !!fake; };
  FlipClock.prototype.resetScene = function () { this.t = 0; };

  FlipClock.prototype.setPlaying = function (playing) {
    this.playing = !!playing;
    this.el.classList.toggle('is-playing', this.playing);
    if (this.playing) this.keepAwake();
  };

  FlipClock.prototype.clear = function () {
    if (!this.g) return;
    this.g.clearRect(0, 0, this.w, this.h);
  };

  /* 时间与日期只在变化时更新 DOM */
  FlipClock.prototype.tick = function (force) {
    this._lastTickAt = Date.now();
    var now = new Date();
    var cw = this.el.clientWidth || 0, ch = this.el.clientHeight || 0;
    if (cw && ch && (cw !== this._w || ch !== this._h)) {
      this._w = cw; this._h = ch;
      this.resize();
    }
    var hh = now.getHours(), mm = now.getMinutes(), ss = now.getSeconds();
    var sec = hh * 3600 + mm * 60 + ss;
    if (!force && sec === this._lastSec) return;
    this._lastSec = sec;

    var H = (hh < 10 ? '0' : '') + hh;
    var M = (mm < 10 ? '0' : '') + mm;
    var S = (ss < 10 ? '0' : '') + ss;

    var dayKey0 = now.getFullYear() + '-' + (now.getMonth() + 1) + '-' + now.getDate();
    var dateDirty = force || dayKey0 !== this._lastDay;
    this._lastDay = dayKey0;

    /* 全屏：DOM 一点都不动（连文本都不改），只把数字喂给 canvas。
       这是 Safari 16 top layer 的关键——DOM 一旦重排，整层就停止合成。 */
    if (this._isFull() && this.root) {
      /* 进场第一帧做一次收尾（之后再也不碰 DOM）：把上一次 hardRefresh 留在
         canvas / 容器上的 transform 清掉，让整块舞台进入完全静止状态。 */
      if (!this._fsClean) {
        this._fsClean = true;
        this.root.classList.add('is-canvas');
        this.root.style.transform = '';
        if (this.canvas) this.canvas.style.transform = '';
      }
      this._feedCells(H + M + S);
      if (dateDirty) this._setDateText(now);
      return;
    }
    this._fsClean = false;
    if (this.root && this.root.classList.contains('is-canvas')) this.root.classList.remove('is-canvas');

    this.h1.set(H.charAt(0));
    this.h2.set(H.charAt(1));
    this.m1.set(M.charAt(0));
    this.m2.set(M.charAt(1));
    this.s1.set(S.charAt(0));
    this.s2.set(S.charAt(1));

    if (dateDirty) this.renderDate(now);
  };

  /* 把 "HHMMSS" 喂进 6 个格子：值变化的那一格记下上一个值与翻页时刻 */
  FlipClock.prototype._feedCells = function (digits) {
    var now = Date.now();
    for (var i = 0; i < 6; i++) {
      var c = this.cells[i];
      var v = digits.charAt(i);
      if (c.cur === v) continue;
      c.prev = c.cur || v;
      c.cur = v;
      c.t0 = now;
    }
  };

  /* 纯文本版的日期/农历，供 canvas 绘制 */
  FlipClock.prototype._setDateText = function (now) {
    var y = now.getFullYear(), mo = now.getMonth() + 1, d = now.getDate();
    var wk = WEEK[now.getDay()];
    var lunar = lunarOf(now);
    var fest = festOf(now, lunar);
    this._dateTxt = y + '年' + mo + '月' + d + '日 ' + wk;
    var bits = [];
    bits.push(lunar ? ('农历 ' + lunar.name) : '农历 不可用');
    if (fest) bits.push('今日 ' + fest.text + (fest.legal ? '（法定假日）' : ''));
    var nf = nextFest(now);
    if (nf) bits.push('距离 ' + nf.name + ' 还有 ' + nf.days + ' 天');
    if (this.fake) bits.push('未在播放');
    this._subTxt = bits.join(' · ');
  };

  FlipClock.prototype.renderDate = function (now) {
    var y = now.getFullYear(), mo = now.getMonth() + 1, d = now.getDate();
    var wk = WEEK[now.getDay()];
    var lunar = lunarOf(now);
    var fest = festOf(now, lunar);

    this.dateEl.innerHTML =
      y + '年' + mo + '月' + d + '日 <span class="mpfc-today">' + wk + '</span>';

    var bits = [];
    bits.push(lunar ? ('农历 ' + lunar.name) : '农历 不可用');
    if (fest) {
      bits.push('<b>今日 ' + fest.text + (fest.legal ? '（法定假日）' : '') + '</b>');
    }
    var nf = nextFest(now);
    if (nf) {
      bits.push('距离 <b>' + nf.name + '</b> 还有 ' + nf.days + ' 天');
    }
    if (this.fake) bits.push('未在播放');
    this.subEl.innerHTML = bits.join(' · ');
  };

  /* 背景：低频辉光 + 一圈很淡的频谱，节拍时轻轻一亮 */
  FlipClock.prototype.draw = function (levels, timeData, beat, features) {
    /* Safari 全屏时 setInterval 会被节流甚至停摆（老机器 + 省电更明显），
       表现就是「进了全屏表盘冻住」。draw 由播放器每帧调用，拿它兜底校时：
       两个定时源谁活着都能把秒推上去，两个都停才真的不动。 */
    if (Date.now() - this._lastTickAt > 850) this.tick(false);
    var g = this.g;
    if (!g) return;
    var w = this.w, h = this.h;
    this._lastDrawAt = Date.now();
    if (levels && levels.length) this.levels = levels;
    var punch = (features && features.punch) || 0;
    var kick = (features && features.kick) || 0;
    this.t += 0.01;
    g.clearRect(0, 0, w, h);
    var fsNow = this._isFull();
    if (fsNow) this.paintBg();

    var rgb = RGB[this.color] || RGB.blue;

    /* 中央柔光，随整体响度呼吸 */
    var r0 = Math.min(w, h) * (0.42 + punch * 0.12);
    var grd = g.createRadialGradient(w / 2, h / 2, 0, w / 2, h / 2, r0);
    grd.addColorStop(0, 'rgba(' + rgb + ',' + (0.10 + punch * 0.10).toFixed(3) + ')');
    grd.addColorStop(0.55, 'rgba(' + rgb + ',0.035)');
    grd.addColorStop(1, 'rgba(' + rgb + ',0)');
    g.fillStyle = grd;
    g.fillRect(0, 0, w, h);

    /* 底部频谱：对称、很矮，只当氛围 */
    var n = this.n;
    var bw = w / (n * 2);
    var baseY = h * 0.94;
    for (var i = 0; i < n; i++) {
      var v = Math.max(0, Math.min(1, levels[i] || 0));
      var vv = Math.pow(v, 1.35);
      var bh = Math.max(2, vv * h * 0.10 * (1 + kick * 0.6));
      var a = 0.10 + v * 0.22;
      g.fillStyle = 'rgba(' + rgb + ',' + a.toFixed(3) + ')';
      var x1 = (n - 1 - i) * bw;
      var x2 = (n + i) * bw;
      g.fillRect(x1, baseY - bh, Math.max(1.5, bw * 0.5), bh);
      g.fillRect(x2, baseY - bh, Math.max(1.5, bw * 0.5), bh);
    }
    if (fsNow) {
      if (!this._dateTxt) this._setDateText(new Date());
      this.paintClock();
    }
  };

  FlipClock.prototype.destroy = function () {
    clearInterval(this.timer);
    clearInterval(this.heart);
    clearInterval(this.watch);
    if (this.ro) { this.ro.disconnect(); this.ro = null; }
    if (this._wake) global.document.removeEventListener('pointerdown', this._wake);
    if (this._vis) global.document.removeEventListener('visibilitychange', this._vis);
    if (this._fs) {
      global.document.removeEventListener('fullscreenchange', this._fs);
      global.document.removeEventListener('webkitfullscreenchange', this._fs);
    }
    try { if (this._lock && this._lock.release) this._lock.release(); } catch (e) {}
    this._lock = null;
    [this.h1, this.h2, this.m1, this.m2, this.s1, this.s2].forEach(function (u) {
      if (u) u.destroy();
    });
    this.g = null;
    if (this.el) this.el.innerHTML = '';
  };

  global.MPViz.register({
    id: 'flipclock',
    label: '翻页时钟 · 农历 / 节假日',
    labelEn: 'Flip Clock · Lunar & Holidays',
    group: '时钟',
    groupEn: 'Clock',
    groupOrder: 5,
    order: 10,
    stageClass: 'viz-flipclock-on',
    description: '24 小时制翻页时钟：年月日时分秒、星期、农历、今日节日与倒计时，平板当钟用；背景带一层轻微频谱律动',
    create: function (el, n, ctx) { return new FlipClock(el, n, ctx); }
  });
})(window);