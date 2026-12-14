/* 视频频谱 · 本地视频轮播（vizvideo）
 *
 * 这个插件不画任何频谱图形：它把整块封面区交给本地视频，静音循环播放，
 * 「画面本身就是频谱效果」。声音永远来自播放器。
 *
 * 视频来源两条路：
 *   1. 设置 → 视频频谱素材 里配一个本地目录，服务端 /api/viz/videos 列出全部视频；
 *   2. 直接点画面里的「选择本地视频文件夹」，浏览器读目录给 blob，不依赖服务端。
 *
 * 参数（设置 → 频谱样式下方的「频谱参数」里可改）：
 *   fit   画面裁切：cover 铺满 / contain 完整
 *   fade  切换淡入时长（ms）
 *   order 播放顺序：name 文件名 / shuffle 随机
 */
(function (global) {
  'use strict';
  if (!global.MPViz) return;

  const DEFAULTS = { fit: 'cover', fade: 700, order: 'name' };
  const VIDEO_RE = /^(mp4|m4v|webm|ogv|ogg|mov|mkv)$/;

  function el(tag, css) {
    const d = document.createElement(tag);
    if (css) d.setAttribute('style', css);
    return d;
  }

  function VizVideo(el0, n, ctx) {
    this.el = el0;
    this.n = n || 48;
    this.playing = false;
    this.visible = true;
    this.fake = false;
    this.dead = false;

    this.p = Object.assign({}, DEFAULTS, (ctx && ctx.params) || {});
    if (!/^(cover|contain)$/.test(this.p.fit)) this.p.fit = DEFAULTS.fit;
    if (!/^(name|shuffle)$/.test(this.p.order)) this.p.order = DEFAULTS.order;
    this.p.fade = Math.max(0, Math.min(3000, Number(this.p.fade) || 0));

    this.list = [];
    this.idx = -1;
    this.cur = null;
    this.skip = 0;

    el0.hidden = true;
    el0.innerHTML = '';

    this.wrap = el('div', 'position:absolute;inset:0;overflow:hidden;background:#05060a;');
    this.vids = [0, 1].map(() => {
      const v = el('video',
        'position:absolute;inset:0;width:100%;height:100%;object-fit:' + this.p.fit + ';' +
        'opacity:0;transition:opacity ' + this.p.fade + 'ms ease;' +
        'background:#05060a;pointer-events:none;');
      // muted / volume 必须在设置 src 之前就位，否则 iOS/Safari 会按有声媒体处理，
      // 既拒绝自动播放，又可能真把播放器的声音抢掉。
      v.muted = true;
      v.defaultMuted = true;
      v.volume = 0;
      v.playsInline = true;
      v.setAttribute('playsinline', '');
      v.setAttribute('webkit-playsinline', '');
      v.setAttribute('muted', '');
      v.setAttribute('preload', 'auto');
      v.disablePictureInPicture = true;
      v.addEventListener('ended', () => { if (v === this.cur) this.advance(); });
      v.addEventListener('error', () => { if (v === this.cur) this.skipBad(); });
      this.wrap.appendChild(v);
      return v;
    });

    // 提示层：目录没配 / 读不出来时，这里给一个「选择本地视频文件夹」按钮。
    this.hint = el('div',
      'position:absolute;inset:0;display:flex;flex-direction:column;align-items:center;justify-content:center;' +
      'text-align:center;padding:24px;color:#9fb0c6;font-size:13px;line-height:1.7;z-index:2;');
    this.hint.style.display = 'none';
    this.wrap.appendChild(this.hint);

    const pick = document.createElement('input');
    pick.type = 'file';
    pick.multiple = true;
    pick.accept = 'video/*';
    pick.setAttribute('webkitdirectory', '');
    pick.setAttribute('directory', '');
    pick.style.display = 'none';
    pick.addEventListener('change', () => {
      const files = Array.prototype.slice.call(pick.files || []);
      pick.value = '';
      this.useFiles(files);
    });
    this.wrap.appendChild(pick);
    this.picker = pick;

    el0.appendChild(this.wrap);

    if (global.ResizeObserver) {
      this.ro = new ResizeObserver(() => { /* 纯视频，不需要按尺寸重绘 */ });
      this.ro.observe(el0);
    }
    // 参数面板里改目录（mpviz:reload）或老事件（mpviz:videos）都会立刻重拉清单。
    this.onCfg = (ev) => {
      const cfg = ev && ev.detail && ev.detail.config;
      if (cfg && cfg !== 'vizVideoDir') return;
      this.load();
    };
    document.addEventListener('mpviz:reload', this.onCfg);
    document.addEventListener('mpviz:videos', this.onCfg);

    this.load();
  }

  VizVideo.prototype.hintText = function (msg, withPicker) {
    this.hint.innerHTML = '';
    if (!msg) {
      this.hint.style.display = 'none';
      return;
    }
    const b = el('div');
    b.textContent = msg;
    this.hint.appendChild(b);
    if (withPicker) {
      const btn = el('button',
        'margin-top:14px;pointer-events:auto;cursor:pointer;border:1px solid rgba(255,255,255,.22);' +
        'background:rgba(255,255,255,.08);color:#eaf2ff;border-radius:10px;padding:8px 16px;font-size:13px;');
      btn.type = 'button';
      btn.textContent = '选择本地视频文件夹';
      btn.addEventListener('click', () => this.picker.click());
      this.hint.appendChild(btn);
    }
    this.hint.style.display = 'flex';
  };

  // 拉服务端清单（设置里的目录）。
  // 服务端在受 TCC 保护的目录上可能先返回 loading（后台还在扫），这里自动重试，
  // 不要一上来就提示「目录里没有视频」。
  VizVideo.prototype.load = function (retry) {
    if (this.dead) return;
    const n = retry || 0;
    fetch('/api/viz/videos', { cache: 'no-store' })
      .then((r) => {
        if (r.status === 403) {
          const e = new Error('lan-only');
          e.lanOnly = true;
          throw e;
        }
        return r.json();
      })
      .then((d) => {
        if (this.dead) return;
        const list = (d && d.videos) || [];
        if (d && d.loading) {
          if (!this.list.length) this.hintText('正在读取视频目录…', false);
          if (n < 40) this.retryTimer = setTimeout(() => this.load(n + 1), 1200);
          return;
        }
        if (!list.length) {
          this.hintText((d && d.error) || '视频目录里没有可用视频', true);
          return;
        }
        this.setList(list);
        this.hintText('');
        this.playFrom(true);
      })
      .catch((e) => this.hintText(e && e.lanOnly
        ? '本地视频只在本机或同一局域网里可见（公网域名访问时不提供）'
        : '读取视频清单失败：检查服务是否在运行；也可以直接选本地文件夹', true));
  };

  // 浏览器里直接选文件夹：blob 播放，完全不依赖服务端配置。
  VizVideo.prototype.useFiles = function (files) {
    if (this.dead) return;
    const items = files
      .filter((f) => VIDEO_RE.test((f.name.split('.').pop() || '').toLowerCase()))
      .sort((a, b) => (a.webkitRelativePath || a.name).localeCompare(b.webkitRelativePath || b.name, 'zh'))
      .map((f) => ({
        name: f.name.replace(/\.[^.]+$/, ''),
        rel: f.webkitRelativePath || f.name,
        url: URL.createObjectURL(f),
        blob: true
      }));
    if (!items.length) {
      this.hintText('这个文件夹里没有浏览器能播的视频（建议 mp4 / webm）', true);
      return;
    }
    this.revokeBlobs();
    this.setList(items);
    this.hintText('');
    this.playFrom(true);
  };

  VizVideo.prototype.revokeBlobs = function () {
    (this.list || []).forEach((it) => {
      if (it && it.blob && it.url) {
        try { URL.revokeObjectURL(it.url); } catch (e) { /* 忽略 */ }
      }
    });
  };

  VizVideo.prototype.setList = function (list) {
    this.list = list.slice();
    if (this.p.order === 'shuffle') this.shuffle();
    this.idx = -1;
    this.skip = 0;
  };

  VizVideo.prototype.shuffle = function () {
    for (let i = this.list.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      const t = this.list[i];
      this.list[i] = this.list[j];
      this.list[j] = t;
    }
  };

  VizVideo.prototype.reset = function () {
    this.idx = -1;
    if (this.cur) {
      try { this.cur.pause(); } catch (e) { /* 忽略 */ }
      this.cur.removeAttribute('src');
      try { this.cur.load(); } catch (e) { /* 忽略 */ }
      this.cur.style.opacity = '0';
    }
    this.cur = null;
  };

  VizVideo.prototype.advance = function () { this.playFrom(true); };

  // 解不了码（例如浏览器不支持 mkv / HEVC）就跳过；整轮都失败才停在提示上。
  VizVideo.prototype.skipBad = function () {
    this.skip++;
    if (this.skip > this.list.length) {
      this.hintText('这个目录里的视频都无法解码（建议 H.264 的 mp4 / webm）', true);
      return;
    }
    this.playFrom(true);
  };

  VizVideo.prototype.playFrom = function (autoplay) {
    if (this.dead || !this.list.length) return;
    this.idx = (this.idx + 1) % this.list.length;
    const item = this.list[this.idx];
    const a = this.vids[0];
    const b = this.vids[1];
    const prev = this.cur;
    const target = prev === a ? b : a;

    target.style.opacity = '0';
    target.src = item.url;
    target.dataset.name = item.name || '';

    const start = () => {
      if (this.dead) return;
      this.cur = target;
      const stopPrev = () => {
        if (prev && prev !== target) {
          prev.style.opacity = '0';
          setTimeout(() => {
            if (prev !== this.cur) {
              try { prev.pause(); } catch (e) { /* 忽略 */ }
              prev.removeAttribute('src');
              try { prev.load(); } catch (e) { /* 忽略 */ }
            }
          }, this.p.fade + 60);
        }
      };
      if (!autoplay) {
        try { target.pause(); } catch (e) { /* 忽略 */ }
        target.style.opacity = '1';
        stopPrev();
        return;
      }
      const p = target.play();
      if (p && p.catch) {
        p.then(() => {
          target.style.opacity = '1';
          this.skip = 0;
          stopPrev();
        }).catch(() => {
          // 静音视频理论上不会被拦；真被拦了就停在首帧，给个可点的提示。
          target.style.opacity = '1';
          this.hintText('浏览器拦截了自动播放，点一下播放按钮即可', false);
          stopPrev();
        });
      } else {
        target.style.opacity = '1';
        stopPrev();
      }
    };

    if (target.readyState >= 2) {
      start();
    } else {
      target.addEventListener('loadeddata', start, { once: true });
      target.addEventListener('canplay', start, { once: true });
      try { target.load(); } catch (e) { /* 忽略 */ }
    }
  };

  // 播放器状态只用来决定要不要继续播；暂停时画面留在最后一帧。
  VizVideo.prototype.setPlaying = function (p) {
    this.playing = !!p;
    if (!this.list.length || !this.visible) return;
    if (this.cur) {
      if (!p) return;
      if (this.cur.paused) {
        const r = this.cur.play();
        if (r && r.catch) r.catch(() => {});
      }
    } else {
      this.playFrom(true);
    }
  };

  VizVideo.prototype.setVisible = function (v) {
    this.visible = !!v;
    // 容器本身由播放器统一 hidden 控制；只藏内层的话 #viz 仍然是 display:none。
    this.el.hidden = !v;
    this.wrap.style.display = v ? '' : 'none';
    if (!v) {
      if (this.cur) {
        try { this.cur.pause(); } catch (e) { /* 忽略 */ }
      }
      return;
    }
    if (this.list.length && (!this.cur || this.cur.paused)) this.playFrom(true);
  };

  VizVideo.prototype.setFake = function (f) { this.fake = !!f; };

  // 参数热更新：裁切、淡入时长、播放顺序。
  VizVideo.prototype.setParam = function (key, val) {
    if (key === 'fit') {
      this.p.fit = (val === 'contain') ? 'contain' : 'cover';
      this.vids.forEach((v) => { v.style.objectFit = this.p.fit; });
      return;
    }
    if (key === 'fade') {
      this.p.fade = Math.max(0, Math.min(3000, Number(val) || 0));
      this.vids.forEach((v) => {
        v.style.transition = this.p.fade ? ('opacity ' + this.p.fade + 'ms ease') : 'none';
      });
      return;
    }
    if (key === 'order') {
      this.p.order = (val === 'shuffle') ? 'shuffle' : 'name';
      if (this.p.order === 'shuffle') this.shuffle();
      return;
    }
  };

  // 不画频谱：接口留着，播放器每帧调用也无副作用。
  VizVideo.prototype.draw = function () {};
  VizVideo.prototype.clear = function () {};
  VizVideo.prototype.setColor = function () {};
  VizVideo.prototype.resetScene = function () {
    this.reset();
    this.playFrom(true);
  };

  VizVideo.prototype.destroy = function () {
    this.dead = true;
    if (this.retryTimer) clearTimeout(this.retryTimer);
    if (this.ro) this.ro.disconnect();
    document.removeEventListener('mpviz:reload', this.onCfg);
    document.removeEventListener('mpviz:videos', this.onCfg);
    this.vids.forEach((v) => {
      try {
        v.pause();
        v.removeAttribute('src');
        v.load();
      } catch (e) { /* 忽略 */ }
    });
    this.revokeBlobs();
    this.el.innerHTML = '';
  };

  global.MPViz.register({
    id: 'vizvideo',
    label: '视频频谱 · 本地视频轮播',
    labelEn: 'Video Visualizer · Local Clips',
    group: '视频',
    groupEn: 'Video',
    groupOrder: 50,
    order: 10,
    stageClass: 'viz-video-on',
    description: '设置里指定本地视频目录，静音逐个播放，播完自动下一支，画面本身就是频谱',
    params: [
      { key: 'dir', label: '视频目录', type: 'dir', config: 'vizVideoDir', default: '',
        placeholder: '绝对路径，例如 /Users/you/Movies/风景',
        help: '按文件名顺序静音轮播这个目录（含三层子目录）里的视频。放「影片」目录最稳：下载 / 桌面 / 文稿受 macOS 隐私保护，后台服务读不到会被卡住。' },
      { key: 'fit', label: '画面裁切', type: 'select', default: 'cover',
        options: [{ value: 'cover', label: '铺满（裁切边缘）' }, { value: 'contain', label: '完整显示（留黑边）' }],
        help: '竖屏风景用「铺满」更满；宽画幅用「完整显示」不裁切。' },
      { key: 'fade', label: '切换淡入', type: 'range', default: 700, min: 0, max: 2000, step: 100, unit: 'ms' },
      { key: 'order', label: '播放顺序', type: 'select', default: 'name',
        options: [{ value: 'name', label: '按文件名' }, { value: 'shuffle', label: '随机' }] }
    ],
    create: function (el0, n, ctx) { return new VizVideo(el0, n, ctx); }
  });
})(window);
