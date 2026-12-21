/* mplay 离线壳：公网/隧道首次加载后，后续打开直接走本地缓存。
   - 只缓存应用壳（/、带版本号的 JS/CSS、图标），不缓存 API 和音频流。
   - 每次发版同步更新 CACHE 名；activate 会删掉旧缓存。
*/
const CACHE = 'mplay-shell-v94';
// 频谱引擎单独一个缓存：应用壳升级不会清掉它；插件版本号变化时 URL 变化，
// 新版本重新下载，旧版本留在缓存里也不会被用到。
const VIZ_CACHE = 'mplay-viz-v1';

function assetUrls(html) {
  const out = new Set();
  const re = /(?:src|href)="([^"]+\?v=[^"]+)"/g;
  let m;
  while ((m = re.exec(html))) {
    try {
      const u = new URL(m[1], self.location.origin);
      if (u.origin === self.location.origin) out.add(u.pathname + u.search);
    } catch (_) {}
  }
  return [...out];
}

async function cacheShell() {
  const res = await fetch('/', { cache: 'no-store' });
  if (!res.ok) return;
  const copy = res.clone();                 // 必须在读 body 前克隆，否则 clone() 会抛错
  const html = await res.text();
  const cache = await caches.open(CACHE);
  await cache.put('/', copy).catch(() => {});
  await Promise.all(assetUrls(html).map((u) => cache.add(u).catch(() => {})));
}

self.addEventListener('install', (event) => {
  event.waitUntil((async () => {
    // 单个资源失败不能拖垮整个 SW；版本从首页 HTML 的 ?v= 自动发现。
    await cacheShell().catch(() => {});
    await self.skipWaiting();
  })());
});

self.addEventListener('activate', (event) => {
  event.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(
        keys.filter((k) => k !== CACHE && k !== VIZ_CACHE).map((k) => caches.delete(k))
      ))
      .then(() => self.clients.claim())
  );
});

self.addEventListener('message', (event) => {
  // 强制刷新会暂时让当前文档脱离 SW 控制；页面加载后主动要求重新接管，
  // 这样随后按需拉取的频谱插件块仍然走本地缓存，不会重新下载。
  if (event.data && event.data.type === 'mplay-claim') {
    self.clients.claim();
  }
});

async function put(request, response) {
  if (!response || !response.ok) return;
  const cache = await caches.open(CACHE);
  await cache.put(request, response.clone());
}

function isVizAsset(url) {
  return url.pathname.startsWith('/viz-embed/') || url.pathname.startsWith('/solar-system/') ||
    url.pathname.startsWith('/viz-plugin/');
}

async function cacheFirst(req, cacheName) {
  const cache = await caches.open(cacheName);
  const hit = await cache.match(req);
  if (hit) return hit;
  const res = await fetch(req);
  if (res && res.ok) await cache.put(req, res.clone());
  return res;
}

self.addEventListener('fetch', (event) => {
  const req = event.request;
  if (req.method !== 'GET') return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;

  // 频谱引擎（含 iframe 子页面）缓存优先：URL 里带插件内容哈希，
  // 即使浏览器强制刷新也直接返回本地缓存；只有版本号变化才会请求新 URL。
  if (isVizAsset(url)) {
    event.respondWith(cacheFirst(req, VIZ_CACHE));
    return;
  }

  // 其他子页面不能被应用壳劫持，否则 iframe 里会套出第二个 mplay。
  if (req.mode === 'navigate' && (url.pathname !== '/' || req.destination === 'iframe')) {
    event.respondWith((async () => {
      try {
        const res = await fetch(req);
        if (res.ok) await put(req, res);
        return res;
      } catch (e) {
        const hit = await caches.match(req);
        if (hit) return hit;
        throw e;
      }
    })());
    return;
  }

  /* 应用首页导航：网络优先。
     以前是「缓存优先 + 后台刷新」，发版后第一次打开必然拿到上一版 HTML，
     于是跑的还是上一版 app.bundle.js，看起来像「刚编译的版本没生效」（频谱插件
     列表不更新就是这个原因）。服务就在本机/局域网，网络优先最省事；
     真的断网（隧道挂了、服务没起）再回退到缓存里的壳。 */
  if (req.mode === 'navigate') {
    // 先启动刷新，再同步注册 waitUntil：否则页面拿到缓存后事件结束，
    // SW 可能被回收，新版本只缓存了一半。
    event.respondWith((async () => {
      try {
        const res = await fetch(req, { cache: 'no-store' });
        // 拿到最新壳之后顺手更新缓存，断网时才有东西可用。
        // 这里必须 await（不能用 event.waitUntil）：等 fetch 回来时事件已经
        // 分发结束，迟到的 waitUntil 会被忽略，缓存就永远停在旧壳。
        if (res && res.ok) {
          try {
            const cache = await caches.open(CACHE);
            const html = await res.clone().text();
            await cache.put('/', res.clone());
            await Promise.all(assetUrls(html).map((u) => cache.add(u).catch(() => {})));
          } catch (e) {}
        }
        return res;
      } catch (e) {
        const hit = await caches.match('/');
        if (hit) return hit;
        throw e;
      }
    })());
    return;
  }

  // 静态资源：缓存优先；未命中再请求并写入。
  if (/\.(?:js|css|png|jpe?g|webp|svg|woff2?)$/i.test(url.pathname)) {
    event.respondWith((async () => {
      const cache = await caches.open(CACHE);
      const hit = await cache.match(req);
      if (hit) return hit;
      const res = await fetch(req);
      if (res.ok) await put(req, res);
      return res;
    })());
  }
});
