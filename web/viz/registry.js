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
  const CUSTOM_GROUP = '自定义插件';
  const plugins = Object.create(null);
  const listeners = [];
  let defaultId = '';

  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  function fail(msg) { throw new Error('[MPViz] ' + msg); }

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
      source: def.source === 'builtin' ? 'builtin' : 'plugin',
      create: def.create
    };
  }

  function compare(a, b) {
    return (a.groupOrder - b.groupOrder) || (a.order - b.order) || a.label.localeCompare(b.label);
  }

  function list() {
    return Object.keys(plugins).map(function (k) { return plugins[k]; }).sort(compare);
  }

  function has(id) { return !!(id && plugins[id]); }
  function get(id) { return (id && plugins[id]) || null; }
  function resolve(id) { return get(id) || get(defaultId) || list()[0] || null; }

  function emit(type, plugin) {
    const detail = { type: type, plugin: plugin, list: list(), defaultId: defaultId };
    for (let i = 0; i < listeners.length; i++) {
      try { listeners[i](detail); } catch (e) { /* 单个订阅者出错不影响其它人 */ }
    }
    try {
      global.document.dispatchEvent(new CustomEvent('mpviz:' + type, { detail: detail }));
    } catch (e) { /* 老浏览器 / 无 DOM */ }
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
    return p;
  }

  function onChange(fn) {
    if (typeof fn !== 'function') return function () {};
    listeners.push(fn);
    return function () {
      const i = listeners.indexOf(fn);
      if (i >= 0) listeners.splice(i, 1);
    };
  }

  const MPViz = {
    apiVersion: API_VERSION,
    customGroup: CUSTOM_GROUP,
    register: register,
    unregister: unregister,
    setDefault: setDefault,
    list: list,
    groups: groups,
    get: get,
    has: has,
    resolve: resolve,
    label: label,
    optionsHtml: optionsHtml,
    fillSelect: fillSelect,
    onChange: onChange,
    esc: esc
  };
  Object.defineProperty(MPViz, 'defaultId', {
    enumerable: true,
    get: function () { return defaultId; }
  });
  Object.defineProperty(MPViz, 'version', {
    enumerable: true,
    get: function () { return API_VERSION; }
  });

  global.MPViz = MPViz;
})(window);
