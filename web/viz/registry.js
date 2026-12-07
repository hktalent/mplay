/* mplay · 频谱插件注册表
 *
 * 一个频谱 = 一个插件。播放器只负责分析音频、把 48 段频谱和节拍特征
 * 交给当前插件；插件自己决定用 Canvas、WebGL、DOM 还是别的方式画。
 *
 * 第三方插件只要在播放器初始化后调用：
 *   window.MPViz.register({
 *     id: 'my-viz',
 *     label: '我的频谱',
 *     group: '自定义插件',
 *     create: function (el, n, ctx) { return renderer; }
 *   });
 * 下拉框会收到 mpviz:change 事件并自动刷新。
 */
(function (global) {
  'use strict';

  const API_VERSION = 1;
  const BUILD = String(global.MPVIZ_BUILD || 'dev');
  const PLUGIN_VERSIONS = global.MPVIZ_PLUGIN_VERSIONS || Object.create(null);
  const PLUGIN_CHUNKS = global.MPVIZ_PLUGIN_CHUNKS || Object.create(null);
  const MANIFEST = Array.isArray(global.MPVIZ_MANIFEST) ? global.MPVIZ_MANIFEST : [];
  const CUSTOM_GROUP = '自定义插件';
  const PARAM_KEY = 'mpviz.params.v1';
  const plugins = Object.create(null);
  const chunkLoading = Object.create(null);
  const listeners = [];
  let defaultId = '';

  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  function fail(msg) { throw new Error('[MPViz] ' + msg); }

  /* 每个插件可以声明自己的参数：设置页按这份 schema 自动生成控件，
     值存在 localStorage，创建插件时通过 ctx.params 传进去，改完实时 setParam。 */
  function normalizeParams(arr) {
    if (!Array.isArray(arr)) return [];
    const types = { range: 1, number: 1, select: 1, switch: 1, text: 1, dir: 1 };
    const out = [];
    arr.forEach(function (d) {
      if (!d || d.key == null || d.key === '') return;
      const key = String(d.key);
      if (out.some(function (x) { return x.key === key; })) return;
      out.push({
        key: key,
        label: String(d.label || key),
        type: types[d.type] ? d.type : 'text',
        default: d.default,
        min: d.min == null ? 0 : Number(d.min),
        max: d.max == null ? 100 : Number(d.max),
        step: Number(d.step) || 1,
        unit: String(d.unit || ''),
        help: String(d.help || ''),
        // type=dir 的参数落在服务端配置里（例如视频目录），config 指明 /api/config 的字段名。
        config: d.config ? String(d.config) : '',
        placeholder: String(d.placeholder || ''),
        options: Array.isArray(d.options) ? d.options.map(function (o) {
          return { value: String(o && o.value), label: String((o && o.label) || (o && o.value)) };
        }) : []
      });
    });
    return out;
  }

  function readStore() {
    try {
      const raw = global.localStorage && global.localStorage.getItem(PARAM_KEY);
      const obj = raw ? JSON.parse(raw) : null;
      return (obj && typeof obj === 'object') ? obj : Object.create(null);
    } catch (e) {
      return Object.create(null);
    }
  }

  function writeStore(data) {
    try {
      if (global.localStorage) global.localStorage.setItem(PARAM_KEY, JSON.stringify(data));
    } catch (e) { /* 隐私模式下写不进去就算了 */ }
  }

  function params(id) {
    const p = get(id);
    return (p && p.params) || [];
  }

  function paramValues(id) {
    const saved = readStore()[id] || {};
    const out = Object.create(null);
    params(id).forEach(function (d) {
      out[d.key] = saved[d.key] === undefined ? d.default : saved[d.key];
    });
    return out;
  }

  function setParams(id, patch) {
    if (!has(id) || !patch || typeof patch !== 'object') return paramValues(id);
    const store = readStore();
    store[id] = Object.assign({}, store[id] || {}, patch);
    writeStore(store);
    const values = paramValues(id);
    emit('params', get(id), values);
    return values;
  }

  function normalize(def) {
    if (!def || typeof def !== 'object') fail('插件必须是对象');
    const id = String(def.id || '').trim();
    if (!/^[a-z0-9][a-z0-9._-]*$/i.test(id)) fail('非法插件 id：' + id);
    if (typeof def.create !== 'function') fail('插件 ' + id + ' 缺少 create(el, n, ctx)');
    return {
      id: id,
      label: String(def.label || id),
      labelEn: String(def.labelEn || ''),
      group: String(def.group || CUSTOM_GROUP),
      groupEn: String(def.groupEn || ''),
      groupOrder: Number(def.groupOrder) || 900,
      order: Number(def.order) || 1000,
      stageClass: String(def.stageClass || ''),
      description: String(def.description || ''),
      author: String(def.author || ''),
      version: String(def.version || ''),
      icon: String(def.icon || ('/viz/icons/' + id + '.webp')),
      source: def.source === 'builtin' ? 'builtin' : 'plugin',
      params: normalizeParams(def.params),
      create: def.create
    };
  }

  function compare(a, b) {
    return (a.groupOrder - b.groupOrder) || (a.order - b.order) || a.label.localeCompare(b.label);
  }

  /* 构建清单只带元数据：启动时下拉框、图标、分组即可用，插件代码等真正
     选中时才从 /viz-plugin/<内容哈希>/ 拉取，避免 28 个插件一次性下载。 */
  MANIFEST.forEach(function (m) {
    if (!m || !m.id) return;
    const id = String(m.id);
    plugins[id] = {
      id: id,
      label: String(m.label || id),
      labelEn: String(m.labelEn || ''),
      group: String(m.group || CUSTOM_GROUP),
      groupEn: String(m.groupEn || ''),
      groupOrder: Number(m.groupOrder) || 900,
      order: Number(m.order) || 1000,
      stageClass: String(m.stageClass || ''),
      description: String(m.description || ''),
      author: String(m.author || ''),
      version: String(m.version || ''),
      icon: String(m.icon || ('/viz/icons/' + id + '.webp')),
      source: m.source === 'builtin' ? 'builtin' : 'plugin',
      chunk: String(m.chunk || ''),
      params: [],
      lazy: true,
      create: null
    };
    if (m.default && !defaultId) defaultId = id;
  });
  defaultId = String(global.MPVIZ_DEFAULT || defaultId || 'solar');
  if (!plugins[defaultId]) defaultId = Object.keys(plugins)[0] || '';

  function list() {
    return Object.keys(plugins).map(function (k) { return plugins[k]; }).sort(compare);
  }

  function has(id) { return !!(id && plugins[id]); }
  function get(id) { return (id && plugins[id]) || null; }
  function resolve(id) { return get(id) || get(defaultId) || list()[0] || null; }

  function emit(type, plugin, values) {
    const detail = { type: type, plugin: plugin, list: list(), defaultId: defaultId };
    if (values) detail.values = values;
    for (let i = 0; i < listeners.length; i++) {
      try { listeners[i](detail); } catch (e) { /* 单个订阅者出错不影响其它人 */ }
    }
    try {
      global.document.dispatchEvent(new CustomEvent('mpviz:' + type, { detail: detail }));
    } catch (e) { /* 老浏览器 / 无 DOM */ }
  }

  /* 按需加载一个插件自己的代码文件。一个插件一个 URL，只插一次 script。 */
  function ensure(id) {
    const p = get(id);
    if (!p) return Promise.resolve(null);
    if (typeof p.create === 'function') return Promise.resolve(p);
    const url = p.chunk ? String(PLUGIN_CHUNKS[p.chunk] || '') : '';
    if (!url || !global.document) return Promise.resolve(null);
    if (!chunkLoading[url]) {
      chunkLoading[url] = new Promise(function (resolve, reject) {
        const s = global.document.createElement('script');
        s.src = url;
        s.async = true;
        s.onload = function () {
          const loaded = get(id);
          if (loaded && typeof loaded.create === 'function') resolve(loaded);
          else reject(new Error('[MPViz] 插件块未注册 ' + id));
        };
        s.onerror = function () {
          delete chunkLoading[url];
          reject(new Error('[MPViz] 插件块加载失败 ' + url));
        };
        global.document.head.appendChild(s);
      });
    }
    return chunkLoading[url];
  }

  function register(def) {
    const p = normalize(def);
    const replaced = !!plugins[p.id];
    plugins[p.id] = p;
    if (!defaultId) defaultId = p.id;
    emit('change', p);
    if (replaced) emit('replace', p);
    return p;
  }

  /* 每插件独立文件在清单占位之后调用：只补 create，不覆盖清单里的元数据。 */
  function registerFactory(id, create) {
    id = String(id || '').trim();
    if (typeof create !== 'function') fail('插件 ' + id + ' 缺少 create 工厂');
    const p = plugins[id];
    if (!p) fail('未知插件：' + id);
    p.create = create;
    p.lazy = false;
    emit('change', p);
    emit('replace', p);
    return p;
  }

  function unregister(id) {
    if (!plugins[id]) return false;
    delete plugins[id];
    if (defaultId === id) defaultId = '';
    emit('change', null);
    return true;
  }

  function setDefault(id) {
    if (!has(id)) return false;
    defaultId = id;
    emit('default', plugins[id]);
    return true;
  }

  function label(id, lang) {
    const p = get(id);
    if (!p) return id || '';
    if (lang && String(lang).indexOf('en') === 0 && p.labelEn) return p.labelEn;
    return p.label;
  }

  function groups(lang) {
    const out = [];
    const by = Object.create(null);
    list().forEach(function (p) {
      const name = (lang && String(lang).indexOf('en') === 0 && p.groupEn) ? p.groupEn : p.group;
      if (!by[name]) {
        by[name] = { name: name, order: p.groupOrder, items: [] };
        out.push(by[name]);
      }
      by[name].order = Math.min(by[name].order, p.groupOrder);
      by[name].items.push(p);
    });
    out.sort(function (a, b) { return a.order - b.order; });
    return out;
  }

  function optionsHtml(selected, opts) {
    opts = opts || {};
    const lang = opts.lang || '';
    const tr = typeof opts.translate === 'function' ? opts.translate : function (s) { return s; };
    const cur = resolve(selected);
    const curId = cur ? cur.id : '';
    return groups(lang).map(function (g) {
      const items = g.items.map(function (p) {
        return '<option value="' + esc(p.id) + '"' + (p.id === curId ? ' selected' : '') + '>' +
          esc(tr(p.label)) + '</option>';
      }).join('');
      return '<optgroup label="' + esc(tr(g.name)) + '">' + items + '</optgroup>';
    }).join('');
  }

  function fillSelect(el, selected, opts) {
    if (!el) return null;
    el.innerHTML = optionsHtml(selected, opts);
    const p = resolve(selected);
    if (p) el.value = p.id;
    if (el.__vizPicker) el.__vizPicker.rebuild();
    return p;
  }

  /* 把原生 select 增强成带预览缩略图的自定义下拉。原生 select 保留在 DOM 里，
     value / change 事件照旧可用，其它代码不需要改。 */
  function enhanceSelect(el, opts) {
    if (!el || !global.document) return null;
    if (el.__vizPicker) return el.__vizPicker;
    const doc = global.document;
    const wrap = doc.createElement('div');
    wrap.className = 'viz-select';
    el.parentNode.insertBefore(wrap, el);
    wrap.appendChild(el);
    el.classList.add('viz-select-native');

    const btn = doc.createElement('button');
    btn.type = 'button';
    btn.className = 'viz-select-btn';
    btn.setAttribute('aria-haspopup', 'listbox');
    btn.setAttribute('aria-expanded', 'false');
    btn.innerHTML = '<img class="viz-select-thumb" alt="" width="40" height="26" decoding="async">' +
      '<span class="viz-select-label"></span><span class="viz-select-arrow" aria-hidden="true">▾</span>';
    wrap.appendChild(btn);

    const thumb = btn.querySelector('.viz-select-thumb');
    const label = btn.querySelector('.viz-select-label');
    const menu = doc.createElement('div');
    menu.className = 'viz-select-menu';
    menu.hidden = true;
    menu.setAttribute('role', 'listbox');
    doc.body.appendChild(menu);

    let destroyed = false;

    function close() {
      if (menu.hidden) return;
      menu.hidden = true;
      btn.setAttribute('aria-expanded', 'false');
      wrap.classList.remove('is-open');
    }

    function place() {
      const r = btn.getBoundingClientRect();
      const width = Math.max(248, Math.min(380, r.width));
      menu.style.width = width + 'px';
      menu.style.left = Math.max(8, Math.min(r.left, global.innerWidth - width - 8)) + 'px';
      const below = global.innerHeight - r.bottom - 12;
      const above = r.top - 12;
      if (below < 190 && above > below) {
        menu.style.top = 'auto';
        menu.style.bottom = (global.innerHeight - r.top + 6) + 'px';
        menu.style.maxHeight = Math.min(360, Math.max(160, above)) + 'px';
      } else {
        menu.style.bottom = 'auto';
        menu.style.top = (r.bottom + 6) + 'px';
        menu.style.maxHeight = Math.min(360, Math.max(160, below)) + 'px';
      }
    }

    function sync() {
      const opt = el.selectedIndex >= 0 ? el.options[el.selectedIndex] : null;
      const id = opt ? opt.value : '';
      label.textContent = opt ? opt.textContent : '';
      thumb.src = id ? '/viz/previews/' + encodeURIComponent(id) + '.jpg' : '';
      thumb.alt = opt ? opt.textContent : '';
      thumb.style.visibility = id ? 'visible' : 'hidden';
      Array.prototype.forEach.call(menu.querySelectorAll('[data-viz-id]'), function (row) {
        const on = row.getAttribute('data-viz-id') === id;
        row.classList.toggle('is-on', on);
        row.setAttribute('aria-selected', on ? 'true' : 'false');
      });
    }

    function rowList() {
      return Array.prototype.slice.call(menu.querySelectorAll('[data-viz-id]'));
    }

    function apply(id) {
      if (!id) return;
      el.value = id;
      sync();
      el.dispatchEvent(new Event('change', { bubbles: true }));
    }

    function choose(id) {
      if (!id) return;
      apply(id);
      close();
      btn.focus();
    }

    function selectedIndex() {
      const list = rowList();
      for (let i = 0; i < list.length; i++) {
        if (list[i].classList.contains('is-on')) return i;
      }
      return -1;
    }

    /* 只滚菜单自身，绝不调用 scrollIntoView：后者会把整个页面一起滚动，
       滚动事件又反过来把下拉关掉，表现就是“无故自动关闭”。 */
    /* 只滚菜单自身，并且不把焦点移到行上：切换样式会重建菜单，
       焦点跟着被删的行一起丢掉，后续上下键就失效了。焦点始终留在触发按钮。 */
    function scrollRow(index) {
      const list = rowList();
      if (!list.length) return;
      const i = ((index % list.length) + list.length) % list.length;
      const row = list[i];
      const top = row.offsetTop;
      const h = row.offsetHeight;
      if (top < menu.scrollTop) menu.scrollTop = top;
      else if (top + h > menu.scrollTop + menu.clientHeight) menu.scrollTop = top + h - menu.clientHeight;
    }

    /* 上下键直接切换频谱效果；菜单打开时保持打开，连续按可连续换。 */
    function step(dir) {
      const list = rowList();
      if (!list.length) return;
      let i = selectedIndex();
      if (i < 0) i = dir > 0 ? -1 : 0;
      i = (i + dir + list.length) % list.length;
      const id = list[i].getAttribute('data-viz-id');
      apply(id);
      if (!menu.hidden) scrollRow(i);
      if (doc.activeElement !== btn) btn.focus({ preventScroll: true });
    }

    function openMenu(dir) {
      if (!menu.hidden) return;
      rebuild();
      menu.hidden = false;
      btn.setAttribute('aria-expanded', 'true');
      wrap.classList.add('is-open');
      place();
      let i = selectedIndex();
      if (i < 0) i = dir < 0 ? rowList().length - 1 : 0;
      scrollRow(i);
    }

    function rebuild() {
      menu.innerHTML = '';
      const groups = el.querySelectorAll('optgroup');
      if (!groups.length) {
        const head = doc.createElement('div');
        head.className = 'viz-select-group';
        head.textContent = '';
        menu.appendChild(head);
        Array.prototype.forEach.call(el.options, function (o) { addRow(o); });
      } else {
        Array.prototype.forEach.call(groups, function (g) {
          const head = doc.createElement('div');
          head.className = 'viz-select-group';
          head.textContent = g.label || '';
          menu.appendChild(head);
          Array.prototype.forEach.call(g.querySelectorAll('option'), function (o) { addRow(o); });
        });
      }
      sync();
    }

    function addRow(o) {
      const row = doc.createElement('button');
      row.type = 'button';
      row.className = 'viz-select-row';
      row.setAttribute('role', 'option');
      row.setAttribute('tabindex', '-1');
      row.setAttribute('data-viz-id', o.value);
      row.innerHTML = '<img src="/viz/previews/' + encodeURIComponent(o.value) + '.jpg" alt="" width="44" height="28" loading="lazy" decoding="async">' +
        '<span class="viz-select-row-txt">' + esc(o.textContent) + '</span>' +
        '<span class="viz-select-check" aria-hidden="true">✓</span>';
      row.addEventListener('click', function () { choose(o.value); });
      menu.appendChild(row);
    }

    function toggle() {
      if (menu.hidden) openMenu(0);
      else close();
    }

    function onDocClick(e) {
      if (menu.hidden) return;
      if (wrap.contains(e.target) || menu.contains(e.target)) return;
      close();
    }
    /* 菜单打开时在文档层接管键盘：不依赖焦点停在按钮或某一行上，
       因为切换样式会重建菜单，焦点很容易丢。 */
    function onKey(e) {
      if (menu.hidden || e.defaultPrevented) return;
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault();
        step(e.key === 'ArrowDown' ? 1 : -1);
      } else if (e.key === 'Home' || e.key === 'End') {
        e.preventDefault();
        const list = rowList();
        const i = e.key === 'Home' ? 0 : list.length - 1;
        if (list[i]) {
          apply(list[i].getAttribute('data-viz-id'));
          scrollRow(i);
        }
      } else if (e.key === 'Enter' || e.key === ' ') {
        e.preventDefault();
        const i = selectedIndex();
        if (i >= 0) choose(rowList()[i].getAttribute('data-viz-id'));
      } else if (e.key === 'Escape') {
        close();
        btn.focus();
      }
    }
    function onTriggerKey(e) {
      if (menu.hidden && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
        e.preventDefault();
        step(e.key === 'ArrowDown' ? 1 : -1);
      }
    }
    function onResize() { if (!menu.hidden) close(); }
    function onScroll(e) {
      if (menu.hidden || menu.contains(e.target)) return;
      const r = btn.getBoundingClientRect();
      if (r.bottom < 0 || r.top > global.innerHeight) { close(); return; }
      place();
    }

    btn.addEventListener('click', toggle);
    btn.addEventListener('keydown', onTriggerKey);
    doc.addEventListener('click', onDocClick, true);
    doc.addEventListener('keydown', onKey);
    doc.addEventListener('scroll', onScroll, true);
    global.addEventListener('resize', onResize);

    const picker = {
      rebuild: rebuild,
      sync: sync,
      close: close,
      open: toggle,
      destroy: function () {
        if (destroyed) return;
        destroyed = true;
        close();
        doc.removeEventListener('click', onDocClick, true);
        doc.removeEventListener('keydown', onKey);
        doc.removeEventListener('scroll', onScroll, true);
        global.removeEventListener('resize', onResize);
        if (menu.parentNode) menu.parentNode.removeChild(menu);
        delete el.__vizPicker;
      }
    };
    el.__vizPicker = picker;
    rebuild();
    return picker;
  }

  function syncSelect(el) {
    if (el && el.__vizPicker) el.__vizPicker.sync();
  }

  function destroySelect(el) {
    if (el && el.__vizPicker) el.__vizPicker.destroy();
  }

  function onChange(fn) {
    if (typeof fn !== 'function') return function () {};
    listeners.push(fn);
    return function () {
      const i = listeners.indexOf(fn);
      if (i >= 0) listeners.splice(i, 1);
    };
  }

  // 缩略图被重截后，把选择器按钮和下拉行里的 old 图换成新图（服务端是 no-cache，
  // 加个时间戳保证不会命中内存里的旧帧）。
  function refreshThumbs(id) {
    if (!id) return;
    const path = '/viz/previews/' + encodeURIComponent(id) + '.jpg';
    const bust = path + '?t=' + Date.now();
    document.querySelectorAll('img').forEach(function (img) {
      const src = (img.getAttribute('src') || '').split('?')[0];
      if (src === path) img.src = bust;
    });
  }

  const MPViz = {
    apiVersion: API_VERSION,
    customGroup: CUSTOM_GROUP,
    register: register,
    registerFactory: registerFactory,
    ensure: ensure,
    unregister: unregister,
    setDefault: setDefault,
    list: list,
    groups: groups,
    get: get,
    has: has,
    resolve: resolve,
    label: label,
    icon: function (id) { const p = get(id); return p ? p.icon : ''; },
    pluginVersion: function (id) { return String(PLUGIN_VERSIONS[id] || BUILD); },
    optionsHtml: optionsHtml,
    fillSelect: fillSelect,
    enhanceSelect: enhanceSelect,
    syncSelect: syncSelect,
    refreshThumbs: refreshThumbs,
    destroySelect: destroySelect,
    onChange: onChange,
    params: params,
    paramValues: paramValues,
    setParams: setParams,
    esc: esc
  };
  Object.defineProperty(MPViz, 'defaultId', {
    enumerable: true,
    get: function () { return defaultId; }
  });
  Object.defineProperty(MPViz, 'build', {
    enumerable: true,
    get: function () { return BUILD; }
  });
  Object.defineProperty(MPViz, 'version', {
    enumerable: true,
    get: function () { return API_VERSION; }
  });

  global.MPViz = MPViz;
})(window);
