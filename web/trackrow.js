/* mplay · 全站统一的歌曲行
 *
 * 曲库、发现、收藏、播放列表详情、搜索结果都只通过这里生成歌曲行。
 * 行结构固定为：封面 + 标题/副标题 + 右侧时长/动作/播放。
 * 各页面只负责把数据折成字段、把点击接到自己的播放/下载逻辑上，
 * 不再各写一套 DOM，避免改一处漏三处。
 */
(function (global) {
  'use strict';

  const TR = (global.MPTrackRow = global.MPTrackRow || {});

  const ICONS = {
    play: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M8 5l11 7-11 7z" fill="currentColor" stroke="none"/></svg>',
    heart: '<svg viewBox="0 0 24 24"><path d="M12 20s-7-4.4-7-9.4A4 4 0 0 1 12 6a4 4 0 0 1 7 4.6c0 5-7 9.4-7 9.4z"/></svg>',
    download: '<svg viewBox="0 0 24 24"><path d="M12 4v10M8 11l4 4 4-4"/><path d="M5 18h14"/></svg>',
    list: '<svg viewBox="0 0 24 24"><path d="M5 7h14M5 12h14M5 17h9"/></svg>',
    remove: '<svg viewBox="0 0 24 24"><path d="M6 6l12 12M18 6l-12 12"/></svg>'
  };

  function el(tag, cls, text) {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (text != null) node.textContent = text;
    return node;
  }

  function actionButton(a) {
    const b = document.createElement('button');
    b.type = 'button';
    b.className = a.className || 'ico';
    const label = a.label || '';
    b.setAttribute('aria-label', label);
    b.setAttribute('title', label);
    if (a.icon) b.innerHTML = a.icon;
    if (a.text) b.textContent = a.text;
    if (a.attrs) {
      Object.keys(a.attrs).forEach(function (k) {
        if (a.attrs[k] != null) b.setAttribute(k, String(a.attrs[k]));
      });
    }
    if (a.dataset) {
      Object.keys(a.dataset).forEach(function (k) {
        if (a.dataset[k] != null) b.dataset[k] = String(a.dataset[k]);
      });
    }
    b.addEventListener('click', function (ev) {
      ev.stopPropagation();
      if (a.onClick) a.onClick(ev, b);
    });
    return b;
  }

  function fallbackThumb(title, seed) {
    const thumb = el('div', 'thumb');
    const ph = el('div', 'ph');
    const raw = String(title || '').trim();
    ph.textContent = Array.from(raw)[0] ? Array.from(raw)[0].toUpperCase() : '♪';
    thumb.appendChild(ph);
    return thumb;
  }

  /* opt:
   *  id, title, sub, durationText, cover, seed, kind
   *  index / rank（封面左上角序号）, indexTop（前三名高亮）
   *  badgesHTML / badges（标题后面的徽标）
   *  classes, playing, missing, remoteOffline, picked
   *  actions: [{ label, icon, className, attrs, dataset, onClick }]
   *  playLabel, onPlay, onPlayDblClick
   *  onClick, onDblClick, onContextMenu
   *  draggable, onDragStart, onDragEnd
   *  pick: { checked, label, onChange }
   *  sideText（例如榜单的播放次数）
   */
  TR.create = function (opt) {
    opt = opt || {};
    const row = el('div', 'track-row');
    if (opt.classes) opt.classes.split(/\s+/).forEach(function (c) { if (c) row.classList.add(c); });
    if (opt.playing) row.classList.add('is-playing');
    if (opt.missing) row.classList.add('is-missing');
    if (opt.remoteOffline) row.classList.add('is-remote-offline');
    if (opt.picked) row.classList.add('is-picked');
    if (opt.id != null) row.dataset.id = String(opt.id);
    if (opt.attrs) {
      Object.keys(opt.attrs).forEach(function (k) {
        if (opt.attrs[k] != null) row.setAttribute(k, String(opt.attrs[k]));
      });
    }

    const thumb = global.MPThumb
      ? global.MPThumb.make({ title: opt.title, cover: opt.cover || '', seed: opt.seed || opt.id })
      : fallbackThumb(opt.title, opt.id);

    const idxVal = opt.index != null ? opt.index : opt.rank;
    if (idxVal != null && idxVal !== '') {
      const idx = el('span', 'pl-idx' + (opt.indexTop ? ' is-top' : ''), String(idxVal));
      thumb.appendChild(idx);
    }
    if (opt.kind) thumb.appendChild(el('span', 'kind', String(opt.kind)));

    const meta = el('div', 'track-meta');
    const title = el('div', 'track-title');
    title.appendChild(document.createTextNode(opt.title || ''));
    if (opt.badgesHTML) {
      const wrap = el('span', 'badge-wrap');
      wrap.innerHTML = opt.badgesHTML;
      title.appendChild(wrap);
    } else if (opt.badges && opt.badges.length) {
      const wrap = el('span', 'badge-wrap');
      opt.badges.forEach(function (b) {
        if (typeof b === 'string') wrap.insertAdjacentHTML('beforeend', b);
        else if (b && b.nodeType) wrap.appendChild(b);
      });
      title.appendChild(wrap);
    }
    meta.appendChild(title);

    let subText = opt.sub;
    if (Array.isArray(subText)) subText = subText.filter(Boolean).join(' · ');
    if (subText) meta.appendChild(el('div', 'track-sub', String(subText)));

    const side = el('div', 'track-side');
    if (opt.durationText) side.appendChild(el('span', 'track-dur', String(opt.durationText)));
    if (opt.sideText) side.appendChild(el('span', 'track-side-text', String(opt.sideText)));

    if (opt.actions && opt.actions.length) {
      const acts = el('div', 'track-acts');
      opt.actions.forEach(function (a) { if (a) acts.appendChild(actionButton(a)); });
      side.appendChild(acts);
    }

    if (opt.onPlay) {
      const play = document.createElement('button');
      play.type = 'button';
      play.className = 'play-btn';
      play.setAttribute('aria-label', opt.playLabel || '播放');
      play.innerHTML = ICONS.play;
      play.addEventListener('click', function (ev) {
        ev.stopPropagation();
        if (ev.detail > 1) return;
        opt.onPlay(ev, play);
      });
      if (opt.onPlayDblClick) {
        play.addEventListener('dblclick', function (ev) {
          ev.stopPropagation();
          opt.onPlayDblClick(ev, play);
        });
      }
      side.appendChild(play);
    }

    row.appendChild(thumb);
    row.appendChild(meta);
    row.appendChild(side);

    if (opt.onClick) row.addEventListener('click', opt.onClick);
    if (opt.onDblClick) row.addEventListener('dblclick', opt.onDblClick);
    if (opt.onContextMenu) row.addEventListener('contextmenu', opt.onContextMenu);

    if (opt.draggable) {
      row.draggable = true;
      if (opt.onDragStart) row.addEventListener('dragstart', opt.onDragStart);
      if (opt.onDragEnd) row.addEventListener('dragend', opt.onDragEnd);
    }

    if (opt.pick) {
      const pick = el('label', 'pick');
      pick.title = opt.pick.label || '';
      const cb = document.createElement('input');
      cb.type = 'checkbox';
      cb.checked = !!opt.pick.checked;
      cb.setAttribute('aria-label', (opt.pick.label || '选择') + ' ' + (opt.title || ''));
      const dot = el('span');
      pick.appendChild(cb);
      pick.appendChild(dot);
      pick.addEventListener('click', function (ev) { ev.stopPropagation(); });
      cb.addEventListener('change', function (ev) {
        ev.stopPropagation();
        if (opt.pick.onChange) opt.pick.onChange(cb.checked, ev);
      });
      row.appendChild(pick);
    }

    return row;
  };

  TR.icons = ICONS;
})(window);
