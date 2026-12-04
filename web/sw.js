/* mplay 离线壳：公网/隧道首次加载后，后续打开直接走本地缓存。
   - 只缓存应用壳（/、带版本号的 JS/CSS、图标），不缓存 API 和音频流。
   - 版本号从注册 URL 的 ?v= 取，发版时随 index.html 一起变，旧缓存自动清掉。
*/
const CACHE = 'mplay-shell-v1';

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
  const html = await res.text();
  const cache = await caches.open(CACHE);
  await cache.put('/', res.clone()).catch(() => {});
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
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim())
  );
});

async function put(request, response) {
  if (!response || !response.ok) return;
  const cache = await caches.open(CACHE);
  await cache.put(request, response.clone());
}

self.addEventListener('fetch', (event) => {
  const req = event.request;
  if (req.method !== 'GET') return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;

  // 页面导航：先给缓存里的应用壳，后台再拉新版本覆盖。
  if (req.mode === 'navigate') {
    event.respondWith((async () => {
      const cache = await caches.open(CACHE);
      const hit = await cache.match('/');
      const network = fetch(req).then(async (res) => {
        if (res.ok) {
          const html = await res.clone().text();
          await cache.put('/', res.clone()).catch(() => {});
          await Promise.all(assetUrls(html).map((u) => cache.add(u).catch(() => {})));
        }
        return res;
      }).catch(() => hit);
      return hit || network;
    })());
    return;
  }

  // 静态资源：缓存优先；未命中再请求并写入。
  if (/\.(?:js|css|png|svg|woff2?)$/i.test(url.pathname)) {
    event.respondWith((async () => {
      const cache = await caches.open(CACHE);
      const hit = await cache.match(req);
      if (hit) return hit;
      const res = await fetch(req);
      if (res.ok) put(req, res);
      return res;
    })());
  }
});
