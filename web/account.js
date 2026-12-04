/* mplay · 账号面板（v3.4.0）
 *
 * 独立于 app.js：不依赖它的内部状态，只用公开的 HTTP API + #video 元素。
 * 这样 app.js 那 4600 行一行都不用动，账号功能也能单独维护。
 *
 * 能力：
 *   - 登录 / 注册 / 退出 / 改密码；
 *   - 「我的目录」（多用户模式下每人一套私有曲库）；
 *   - 最近播放与「继续收听」（点了直接跳到上次的位置）；
 *   - 播放进度自动上报（每 10 秒一次 + 暂停/切歌时补一次）。
 */
(function () {
  'use strict';

  var Z = (document.documentElement.lang || '').toLowerCase().indexOf('zh') === 0;
  function t(zh, en) { return Z ? zh : en; }

  var status = null;      // /api/auth/status 的返回
  var me = null;          // 当前账号
  var lastPlayed = {};    // 已上报过「开始播放」的曲目，避免重复计次
  var lastPost = 0;
  var resumed = {};

  /* ── 通用请求（带短缓存，避免反复点账号/我的页重复打接口）──── */
  var acctCache = new Map();
  var acctInflight = new Map();
  var ACCT_TTL = 30000;

  function acctClone(data) {
    if (data == null || typeof data !== 'object') return data;
    try { return typeof structuredClone === 'function' ? structuredClone(data) : JSON.parse(JSON.stringify(data)); }
    catch (e) { return data; }
  }

  function acctClear(prefix) {
    var p = prefix || '';
    Array.from(acctCache.keys()).forEach(function (k) {
      if (!p || k.indexOf(p) >= 0) acctCache.delete(k);
    });
  }

  function api(path, opts) {
    opts = opts || {};
    var method = String(opts.method || 'GET').toUpperCase();
    var cacheable = method === 'GET' && opts.cache !== false && path.indexOf('/api/') === 0 &&
      !/^\/api\/(auth\/logout|auth\/status)/.test(path);
    var key = method + ' ' + path;

    if (cacheable) {
      var hit = acctCache.get(key);
      if (hit && Date.now() - hit.at < hit.ttl) return Promise.resolve(acctClone(hit.data));
      if (hit) acctCache.delete(key);
      if (acctInflight.has(key)) return acctInflight.get(key).then(acctClone);
    }

    var init = { method: method, credentials: 'same-origin', headers: {} };
    if (opts.body !== undefined) {
      init.headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(opts.body);
    }

    var run = fetch(path, init).then(function (res) {
      return res.text().then(function (txt) {
        var data = null;
        try { data = txt ? JSON.parse(txt) : null; } catch (e) { data = null; }
        if (!res.ok) {
          var err = new Error((data && data.error) || ('HTTP ' + res.status));
          err.status = res.status;
          err.payload = data;
          throw err;
        }
        return data;
      });
    });

    if (!cacheable) {
      return run.then(function (data) {
        if (method !== 'GET') acctClear();
        return data;
      });
    }

    var guarded = run.then(function (data) {
      acctCache.set(key, { at: Date.now(), ttl: ACCT_TTL, data: acctClone(data) });
      return data;
    }).finally(function () { acctInflight.delete(key); });
    acctInflight.set(key, guarded);
    return guarded;
  }

  // 登录状态变化后通知页面其它模块重新拉取「按用户隔离」的数据：
  // 收藏、播放列表、私有曲库、续播。否则这些模块会一直停在匿名时的空状态，
  // 用户必须手动刷新整页才恢复。
  function announce(action) {
    try {
      window.dispatchEvent(new CustomEvent('mplay:account', {
        detail: { action: action, user: me || null }
      }));
    } catch (e) { /* 老浏览器没有 CustomEvent 也不影响登录本身 */ }
  }

  function toast(msg, bad) {
    var el = document.getElementById('toast');
    if (!el) { return; }
    el.textContent = msg;
    el.classList.toggle('is-err', !!bad);
    el.hidden = false;
    clearTimeout(toast._t);
    toast._t = setTimeout(function () { el.hidden = true; }, 3200);
  }

  /* ── 样式（不引外部文件，避免再改 style.css）────────── */
  var CSS = [
    '.mp-acct-fab{position:fixed;right:14px;bottom:' + 'calc(150px + env(safe-area-inset-bottom));z-index:40;',
    'width:44px;height:44px;border-radius:50%;border:1px solid var(--line,#2a3b46);',
    'background:var(--card,#111e26);color:var(--fg,#e8f1f6);display:flex;align-items:center;justify-content:center;',
    'font-size:18px;box-shadow:0 6px 18px rgba(0,0,0,.35);cursor:pointer}',
    '.mp-acct-fab:hover{border-color:var(--accent,#4cc9f0)}',
    '.mp-acct-fab .badge{position:absolute;top:-4px;right:-4px;min-width:16px;height:16px;border-radius:8px;',
    'background:var(--accent,#4cc9f0);color:#04222e;font-size:10px;line-height:16px;text-align:center;padding:0 3px}',
    '.mp-ov{position:fixed;inset:0;z-index:60;background:rgba(4,12,16,.72);backdrop-filter:blur(3px);',
    'display:flex;align-items:center;justify-content:center;padding:16px}',
    '.mp-panel{background:var(--card,#101c24);border:1px solid var(--line,#2a3b46);border-radius:14px;',
    'width:min(560px,100%);max-height:88vh;overflow:auto;color:var(--fg,#e8f1f6);box-shadow:0 20px 60px rgba(0,0,0,.5)}',
    '.mp-hd{display:flex;align-items:center;gap:8px;padding:14px 16px;border-bottom:1px solid var(--line,#2a3b46)}',
    '.mp-hd h2{margin:0;font-size:16px;flex:1}',
    '.mp-x{background:none;border:0;color:var(--muted,#8ba3b1);font-size:20px;cursor:pointer;line-height:1}',
    '.mp-bd{padding:14px 16px;font-size:13px;line-height:1.6}',
    '.mp-row{display:flex;gap:8px;align-items:center;margin:6px 0}',
    '.mp-col{display:flex;flex-direction:column;gap:6px;margin:10px 0}',
    '.mp-in{flex:1;min-width:0;background:var(--bg,#0b1c25);border:1px solid var(--line,#2a3b46);border-radius:9px;',
    'color:var(--fg,#e8f1f6);padding:9px 11px;font-size:13px}',
    '.mp-btn{background:var(--accent,#4cc9f0);color:#04222e;border:0;border-radius:9px;padding:9px 14px;',
    'font-size:13px;font-weight:600;cursor:pointer}',
    '.mp-btn.ghost{background:none;color:var(--fg,#e8f1f6);border:1px solid var(--line,#2a3b46)}',
    '.mp-btn.danger{background:#e2504c;color:#fff}',
    '.mp-btn:disabled{opacity:.5;cursor:default}',
    '.mp-sec{margin-top:16px;padding-top:12px;border-top:1px solid var(--line,#2a3b46)}',
    '.mp-sec h3{margin:0 0 6px;font-size:13px;color:var(--muted,#8ba3b1);font-weight:600;letter-spacing:.04em}',
    '.mp-item{display:flex;gap:8px;align-items:center;padding:7px 0;border-bottom:1px dashed rgba(255,255,255,.06)}',
    '.mp-item .grow{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}',
    '.mp-item .sub{color:var(--muted,#8ba3b1);font-size:11px}',
    '.mp-tag{display:inline-block;padding:1px 6px;border-radius:6px;background:rgba(76,201,240,.16);',
    'color:var(--accent,#4cc9f0);font-size:11px;margin-left:6px}',
    '.mp-track{position:relative;height:3px;background:rgba(255,255,255,.12);border-radius:2px;margin-top:4px}',
    '.mp-track i{position:absolute;left:0;top:0;bottom:0;background:var(--accent,#4cc9f0);border-radius:2px}',
    '.mp-note{color:var(--muted,#8ba3b1);font-size:12px}',
    '.mp-tabs{display:flex;gap:6px;margin-bottom:10px}',
    '.mp-tabs button{flex:1;padding:8px;border-radius:9px;border:1px solid var(--line,#2a3b46);background:none;',
    'color:var(--fg,#e8f1f6);font-size:13px;cursor:pointer}',
    '.mp-tabs button.on{background:rgba(76,201,240,.16);border-color:var(--accent,#4cc9f0);color:var(--accent,#4cc9f0)}',
  ].join('');

  function ensureCSS() {
    if (document.getElementById('mp-acct-css')) { return; }
    var s = document.createElement('style');
    s.id = 'mp-acct-css';
    s.textContent = CSS;
    document.head.appendChild(s);
  }

  /* ── 弹层 ─────────────────────────────────────────── */
  function openPanel(title, bodyHTML) {
    closePanel();
    var ov = document.createElement('div');
    ov.className = 'mp-ov';
    ov.id = 'mp-acct-ov';
    ov.innerHTML = '<div class="mp-panel" role="dialog" aria-modal="true">' +
      '<div class="mp-hd"><h2></h2><button class="mp-x" aria-label="close">×</button></div>' +
      '<div class="mp-bd"></div></div>';
    ov.querySelector('h2').textContent = title;
    ov.querySelector('.mp-bd').innerHTML = bodyHTML;
    ov.querySelector('.mp-x').onclick = closePanel;
    ov.addEventListener('click', function (e) { if (e.target === ov) { closePanel(); } });
    document.body.appendChild(ov);
    return ov;
  }
  function closePanel() {
    var ov = document.getElementById('mp-acct-ov');
    if (ov) { ov.remove(); }
  }

  /* ── 登录 / 注册 ──────────────────────────────────── */
  function gate(tab) {
    tab = tab || 'login';
    var first = status && status.userCount === 0;
    var ov = openPanel(first ? t('创建账号', 'Create account') : t('登录', 'Sign in'), '');
    var bd = ov.querySelector('.mp-bd');

    function draw(which) {
      var head = first ? '' :
        '<div class="mp-tabs">' +
        '<button data-tab="login" class="' + (which === 'login' ? 'on' : '') + '">' + t('登录', 'Sign in') + '</button>' +
        '<button data-tab="register" class="' + (which === 'register' ? 'on' : '') + '">' + t('注册', 'Register') + '</button>' +
        '</div>';
      bd.innerHTML = head +
        '<div class="mp-col">' +
        '<input class="mp-in" id="mp-name" placeholder="' + t('用户名（字母数字，2-32 位）', 'Username (2-32 chars)') + '" autocomplete="username">' +
        '<input class="mp-in" id="mp-pass" type="password" placeholder="' + t('密码（至少 6 位）', 'Password (min 6 chars)') + '" autocomplete="' + (which === 'login' ? 'current-password' : 'new-password') + '">' +
        (which === 'register' ? '<input class="mp-in" id="mp-display" placeholder="' + t('昵称（可选）', 'Display name (optional)') + '">' : '') +
        '</div>' +
        '<div class="mp-row"><button class="mp-btn" id="mp-go">' + t(which === 'login' ? '登录' : '注册', which === 'login' ? 'Sign in' : 'Register') + '</button>' +
        '<button class="mp-btn ghost" id="mp-skip">' + t('先不登录，只听歌', 'Just listen for now') + '</button></div>' +
        '<p class="mp-note">' + (first
          ? t('第一个注册的账号是管理员，之后可以给家人各建一个账号，收藏和曲库互不干扰。',
            'The first account becomes admin. Later accounts get their own favorites and library.')
          : t('登录后才有「我的收藏 / 我的列表 / 续播」。不登录也能听共享曲库。',
            'Sign in to get your own favorites, playlists and resume. Browsing works without it.')) + '</p>';

      bd.querySelectorAll('.mp-tabs button').forEach(function (b) {
        b.onclick = function () { draw(b.getAttribute('data-tab')); };
      });
      bd.querySelector('#mp-skip').onclick = function () {
        try { sessionStorage.setItem('mplay.acctSkip', '1'); } catch (e) { }
        closePanel();
      };
      var nameEl = bd.querySelector('#mp-name');
      var passEl = bd.querySelector('#mp-pass');
      nameEl.focus();
      function submit() {
        var name = nameEl.value.trim();
        var pass = passEl.value;
        if (!name || !pass) { toast(t('用户名和密码都要填', 'Username and password required'), true); return; }
        var btn = bd.querySelector('#mp-go');
        btn.disabled = true;
        var body = { name: name, password: pass };
        var disp = bd.querySelector('#mp-display');
        if (disp && disp.value.trim()) { body.display = disp.value.trim(); }
        api(which === 'login' ? '/api/auth/login' : '/api/auth/register', { method: 'POST', body: body })
          .then(function (d) {
            status = status || {};
            status.multiUser = true;
            status.loginRequired = false;
            status.user = d.user;
            me = d.user;
            closePanel();
            toast(d.note || t('已登录', 'Signed in'));
            renderFab();
            announce('login');
            refreshMe();
          })
          .catch(function (err) { btn.disabled = false; toast(err.message || String(err), true); });
      }
      bd.querySelector('#mp-go').onclick = submit;
      passEl.onkeydown = function (e) { if (e.key === 'Enter') { submit(); } };
    }
    draw(tab);
  }

  /* ── 账号面板 ─────────────────────────────────────── */
  function panel() {
    if (!status || (!status.user && status.multiUser)) { gate('login'); return; }
    var ov = openPanel(t('我的账号', 'My account'), '<p class="mp-note">' + t('加载中…', 'Loading…') + '</p>');
    Promise.all([
      api('/api/me').catch(function () { return null; }),
      api('/api/me/roots').catch(function () { return null; }),
      api('/api/me/recent?limit=12&unfinished=1').catch(function () { return null; }),
    ]).then(function (res) {
      renderPanel(ov, res[0], res[1], res[2]);
    });
  }

  function renderPanel(ov, m, r, recent) {
    var bd = ov.querySelector('.mp-bd');
    me = (m && m.user) || me || {};
    var name = me.display || me.name || t('访客', 'Guest');
    var anon = !me.name;
    var head = '<div class="mp-row"><strong style="font-size:15px">' + esc(name) + '</strong>' +
      (me.admin ? '<span class="mp-tag">' + t('管理员', 'admin') + '</span>' : '') +
      (anon ? '<span class="mp-tag">' + t('单人模式', 'single user') + '</span>' : '') +
      '</div>';

    if (anon) {
      head += '<p class="mp-note">' + t('现在没有账号，所有收藏/列表都属于这台设备。注册一个账号就进入多用户模式。',
        'No account yet — everything belongs to this device. Register to enable multi-user.') + '</p>' +
        '<div class="mp-row"><button class="mp-btn" id="mp-reg">' + t('注册账号', 'Create account') + '</button></div>';
    }

    var stats = '<div class="mp-row" style="gap:16px;margin-top:10px">' +
      '<span>' + t('收藏', 'Favorites') + ' <strong>' + num(m && m.favorites) + '</strong></span>' +
      '<span>' + t('列表', 'Playlists') + ' <strong>' + num(m && m.playlists) + '</strong></span>' +
      '<span>' + t('续播', 'Progress') + ' <strong>' + num(m && m.progress) + '</strong></span></div>';

    var rootsHTML = '<div class="mp-sec"><h3>' + t('我的目录（只有我看得见）', 'My folders (private to me)') + '</h3>';
    var priv = (r && r.private) || [];
    var shared = (r && r.shared) || [];
    if (priv.length) {
      rootsHTML += priv.map(function (p) {
        return '<div class="mp-item"><span class="grow" title="' + esc(p) + '">' + esc(p) + '</span>' +
          '<button class="mp-btn ghost mp-rm" data-dir="' + esc(p) + '">' + t('移除', 'Remove') + '</button></div>';
      }).join('');
    } else {
      rootsHTML += '<p class="mp-note">' + t(anon ? '单人模式下所有目录都是共享的。' : '还没有私有目录，现在看到的是共享曲库。',
        anon ? 'In single-user mode every folder is shared.' : 'No private folder yet — you see the shared library.') + '</p>';
    }
    if (!anon) {
      rootsHTML += '<div class="mp-row" style="margin-top:8px"><input class="mp-in" id="mp-root-in" placeholder="' +
        t('服务器上的绝对路径，例如 /Volumes/Music', 'Absolute path on the server, e.g. /Volumes/Music') + '">' +
        '<button class="mp-btn" id="mp-root-add">' + t('加入', 'Add') + '</button></div>';
    }
    if (shared.length) {
      rootsHTML += '<p class="mp-note" style="margin-top:10px">' + t('共享曲库：', 'Shared: ') + esc(shared.join('、')) + '</p>';
    }
    rootsHTML += '</div>';

    var recentHTML = '<div class="mp-sec"><h3>' + t('继续收听', 'Continue listening') + '</h3>';
    var items = (recent && recent.items) || [];
    if (!items.length) {
      recentHTML += '<p class="mp-note">' + t('还没有听了一半的歌。', 'Nothing half-played yet.') + '</p>';
    } else {
      recentHTML += items.map(function (it) {
        var pct = Math.max(0, Math.min(100, it.percent || 0));
        return '<div class="mp-item"><div class="grow">' +
          '<div class="grow" title="' + esc(it.title) + '">' + esc(it.title) + '</div>' +
          '<div class="sub">' + esc(it.artist || '') + ' · ' + fmtTime(it.pos) + ' / ' + fmtTime(it.dur) + '</div>' +
          '<div class="mp-track"><i style="width:' + pct.toFixed(1) + '%"></i></div></div>' +
          (it.inLibrary ? '<button class="mp-btn ghost mp-cont" data-id="' + esc(it.id) + '" data-pos="' + Math.floor(it.pos) + '">' +
            t('继续', 'Resume') + '</button>' : '') +
          '</div>';
      }).join('');
    }
    recentHTML += '</div>';

    var ops = '';
    if (!anon) {
      ops = '<div class="mp-sec"><h3>' + t('账号操作', 'Account') + '</h3>' +
        '<div class="mp-row"><input class="mp-in" id="mp-newpass" type="password" placeholder="' +
        t('设置新密码（至少 6 位）', 'New password (min 6)') + '">' +
        '<button class="mp-btn ghost" id="mp-passset">' + t('改密码', 'Change') + '</button></div>' +
        '<div class="mp-row"><input class="mp-in" id="mp-sonic" type="password" placeholder="' +
        t('Subsonic 专用密码（客户端用，≥4 位）', 'Subsonic app password (min 4)') + '">' +
        '<button class="mp-btn ghost" id="mp-sonicset">' + t('设定', 'Set') + '</button></div>' +
        '<div class="mp-row"><button class="mp-btn ghost" id="mp-logout">' + t('退出登录', 'Sign out') + '</button></div>' +
        (me.admin ? '<div class="mp-row"><button class="mp-btn ghost" id="mp-users">' + t('管理账号', 'Manage accounts') + '</button></div>' : '') +
        '</div>';
    }

    bd.innerHTML = head + stats + rootsHTML + recentHTML + ops;

    if (bd.querySelector('#mp-reg')) {
      bd.querySelector('#mp-reg').onclick = function () { gate('register'); };
    }
    bd.querySelectorAll('.mp-cont').forEach(function (b) {
      b.onclick = function () {
        // 走 app.js 自己的深链接：会加载曲目并从指定秒数开始
        location.hash = '#/player?play=' + encodeURIComponent(b.getAttribute('data-id')) +
          '&t=' + encodeURIComponent(b.getAttribute('data-pos'));
        closePanel();
      };
    });
    bd.querySelectorAll('.mp-rm').forEach(function (b) {
      b.onclick = function () {
        api('/api/me/roots?dir=' + encodeURIComponent(b.getAttribute('data-dir')), { method: 'DELETE' })
          .then(function () { toast(t('已移除，正在重新扫描', 'Removed, rescanning')); panel(); })
          .catch(function (e) { toast(e.message, true); });
      };
    });
    if (bd.querySelector('#mp-root-add')) {
      bd.querySelector('#mp-root-add').onclick = function () {
        var v = bd.querySelector('#mp-root-in').value.trim();
        if (!v) { return; }
        api('/api/me/roots', { method: 'POST', body: { dir: v } })
          .then(function (d) { toast(d.note || t('已加入', 'Added')); panel(); })
          .catch(function (e) { toast(e.message, true); });
      };
    }
    if (bd.querySelector('#mp-passset')) {
      bd.querySelector('#mp-passset').onclick = function () {
        var v = bd.querySelector('#mp-newpass').value;
        api('/api/auth/password', { method: 'POST', body: { password: v } })
          .then(function (d) {
            closePanel();
            toast(d.note || t('密码已更新', 'Password updated'));
            if (d.relogin) { status.user = null; me = null; renderFab(); announce('logout'); gate('login'); }
          })
          .catch(function (e) { toast(e.message, true); });
      };
    }
    if (bd.querySelector('#mp-sonicset')) {
      bd.querySelector('#mp-sonicset').onclick = function () {
        var v = bd.querySelector('#mp-sonic').value;
        api('/api/auth/subsonic', { method: 'POST', body: { password: v } })
          .then(function (d) {
            toast(d.hasPassword
              ? t('Subsonic 密码已设定，客户端里用同一用户名 + 这把密码', 'Subsonic password set')
              : t('Subsonic 密码已清除', 'Subsonic password cleared'));
            bd.querySelector('#mp-sonic').value = '';
          })
          .catch(function (e) { toast(e.message, true); });
      };
    }
    if (bd.querySelector('#mp-logout')) {
      bd.querySelector('#mp-logout').onclick = function () {
        api('/api/auth/logout', { method: 'POST' }).then(function () {
          status.user = null; me = null; closePanel(); renderFab();
          announce('logout');
          toast(t('已退出', 'Signed out'));
        });
      };
    }
    if (bd.querySelector('#mp-users')) {
      bd.querySelector('#mp-users').onclick = usersPanel;
    }
  }

  function usersPanel() {
    api('/api/auth/users').then(function (d) {
      var ov = openPanel(t('账号管理', 'Accounts'), '');
      var bd = ov.querySelector('.mp-bd');
      var list = (d && d.items) || [];
      bd.innerHTML = list.map(function (u) {
        return '<div class="mp-item"><div class="grow">' + esc(u.display || u.name) +
          (u.admin ? '<span class="mp-tag">' + t('管理员', 'admin') + '</span>' : '') +
          (u.disabled ? '<span class="mp-tag">' + t('已停用', 'disabled') + '</span>' : '') +
          '<div class="sub">' + esc(u.name) + ' · ' + t('目录', 'folders') + ' ' + ((u.roots || []).length) + '</div></div>' +
          '<button class="mp-btn ghost" data-dis="' + esc(u.id) + '" data-on="' + (u.disabled ? '0' : '1') + '">' +
          (u.disabled ? t('启用', 'Enable') : t('停用', 'Disable')) + '</button>' +
          (me && me.admin && u.id !== me.id ? '<button class="mp-btn danger" data-del="' + esc(u.id) + '">' + t('删除', 'Delete') + '</button>' : '') +
          '</div>';
      }).join('') || '<p class="mp-note">' + t('还没有账号', 'No accounts yet') + '</p>';

      bd.querySelectorAll('[data-dis]').forEach(function (b) {
        b.onclick = function () {
          api('/api/auth/users/' + encodeURIComponent(b.getAttribute('data-dis')), {
            method: 'POST', body: { disabled: b.getAttribute('data-on') !== '1' }
          }).then(function () { toast(t('已更新', 'Updated')); usersPanel(); })
            .catch(function (e) { toast(e.message, true); });
        };
      });
      bd.querySelectorAll('[data-del]').forEach(function (b) {
        b.onclick = function () {
          if (!confirm(t('删除这个账号？它名下的收藏和列表会留在磁盘上但不再显示。',
            'Delete this account? Its favorites stay on disk but are no longer shown.'))) { return; }
          api('/api/auth/users/' + encodeURIComponent(b.getAttribute('data-del')), { method: 'DELETE' })
            .then(function () { toast(t('已删除', 'Deleted')); usersPanel(); })
            .catch(function (e) { toast(e.message, true); });
        };
      });
    }).catch(function (e) { toast(e.message, true); });
  }

  /* ── 悬浮入口 ─────────────────────────────────────── */
  function renderFab() {
    var fab = document.getElementById('mp-acct-fab');
    if (!fab) {
      fab = document.createElement('button');
      fab.id = 'mp-acct-fab';
      fab.className = 'mp-acct-fab';
      fab.type = 'button';
      fab.onclick = panel;
      document.body.appendChild(fab);
    }
    var label = (me && (me.display || me.name)) || '';
    fab.title = label || t('账号', 'Account');
    fab.innerHTML = (label ? esc(label.slice(0, 1).toUpperCase()) : '👤') +
      (status && status.userCount > 0 ? '<span class="badge">' + status.userCount + '</span>' : '');
  }

  /* ── 进度上报 ─────────────────────────────────────── */
  function trackID() {
    var v = document.getElementById('video');
    if (!v) { return ''; }
    var src = v.currentSrc || v.src || '';
    var m = src.match(/\/media\/([^/?#]+)/);
    return m ? decodeURIComponent(m[1]) : '';
  }

  function report(pos, dur, played) {
    var id = trackID();
    if (!id) { return; }
    if (status && status.multiUser && !status.user) { return; } // 没登录不上报
    api('/api/me/progress', {
      method: 'POST',
      body: { id: id, pos: Math.round(pos * 10) / 10, dur: Math.round(dur * 10) / 10, played: !!played }
    }).catch(function () { /* 进度是锦上添花，失败不打扰用户 */ });
  }

  // 无缝播放会把「正在播的元素」换成另一个 <audio>（id 也随之搬过去），
  // 换了之后原来的监听就全在旧元素上了，得重新挂一遍。
  window.addEventListener('mplay:element', function () {
    var v = document.getElementById('video');
    if (!v || v.__mpBound) { return; }
    bindVideo();
  });

  function bindVideo() {
    var v = document.getElementById('video');
    if (!v) { setTimeout(bindVideo, 800); return; }
    if (v.__mpBound) { return; }
    v.__mpBound = true;

    v.addEventListener('play', function () {
      var id = trackID();
      if (id && !lastPlayed[id]) {
        lastPlayed[id] = 1;
        report(v.currentTime || 0, v.duration || 0, true);
      }
    });
    v.addEventListener('loadedmetadata', function () {
      var id = trackID();
      if (!id || resumed[id]) { return; }
      resumed[id] = 1;
      if (status && status.multiUser && !status.user) { return; }
      api('/api/me/progress/' + encodeURIComponent(id)).then(function (d) {
        if (!d || !d.found) { return; }
        var rec = d.record || {};
        // 只在「听了一半」时自动跳，听完了/刚开头就别折腾用户
        if (rec.pos > 5 && (!rec.dur || rec.pos < rec.dur - 3) && !rec.done && v.currentTime < 3) {
          v.currentTime = rec.pos;
          toast(t('从上次听到的 ', 'Resumed at ') + fmtTime(rec.pos));
        }
      }).catch(function () { });
    });
    v.addEventListener('timeupdate', function () {
      var now = Date.now();
      if (now - lastPost < 10000) { return; }
      lastPost = now;
      report(v.currentTime || 0, v.duration || 0, false);
    });
    v.addEventListener('pause', function () { report(v.currentTime || 0, v.duration || 0, false); });
    v.addEventListener('ended', function () { report(v.duration || 0, v.duration || 0, false); });
    window.addEventListener('pagehide', function () {
      var v2 = document.getElementById('video');
      if (!v2) { return; }
      var id = trackID();
      if (!id) { return; }
      var body = JSON.stringify({ id: id, pos: v2.currentTime || 0, dur: v2.duration || 0 });
      try { navigator.sendBeacon('/api/me/progress', new Blob([body], { type: 'application/json' })); } catch (e) { }
    });
  }

  /* ── 小工具 ───────────────────────────────────────── */
  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }
  function num(n) { return typeof n === 'number' ? n : 0; }
  function fmtTime(s) {
    s = Math.max(0, Math.floor(s || 0));
    var m = Math.floor(s / 60), r = s % 60;
    return m + ':' + (r < 10 ? '0' : '') + r;
  }

  function refreshMe() {
    api('/api/me').then(function (d) { me = d.user || null; renderFab(); }).catch(function () { });
  }

  /* ── 启动 ─────────────────────────────────────────── */
  function boot() {
    ensureCSS();
    api('/api/auth/status').then(function (d) {
      status = d;
      me = d.user || null;
      renderFab();
      bindVideo();
      if (d.loginRequired) {
        // 多用户且没登录：弹一次登录框。用户可以选择先不登录继续听歌。
        var dismissed = false;
        try { dismissed = sessionStorage.getItem('mplay.acctSkip') === '1'; } catch (e) { }
        if (!dismissed) { gate('login'); }
      }
    }).catch(function () {
      renderFab();
      bindVideo();
    });
  }

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', boot);
  } else {
    boot();
  }

  // 暴露给库管理面板用（同一套请求封装/弹层/样式）
  window.MPAccount = {
    api: api, toast: toast, openPanel: openPanel, closePanel: closePanel,
    esc: esc, t: t, status: function () { return status; },
    refreshFab: function () { renderFab(); }
  };
})();
