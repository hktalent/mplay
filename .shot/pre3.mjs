import { chromium } from 'playwright-core';
const b = await chromium.launch({ channel: 'chrome', args: ['--autoplay-policy=no-user-gesture-required'] });
const p = await b.newPage({ viewport: { width: 1280, height: 860 } });
p.on('pageerror', e => console.log('PAGEERR', e.message));
let ids = [];
await p.route('**/api/stats/plays', async route => {
  const body = JSON.parse(route.request().postData() || '{}');
  ids = body.ids || [];
  // 造一份「第 5 首听得最多、第 3 首第二多」的假数据，验证 hot 槽位选择
  const plays = {};
  if (ids[4]) plays[ids[4]] = 41;
  if (ids[2]) plays[ids[2]] = 17;
  if (ids[6]) plays[ids[6]] = 5;
  await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ plays }) });
});
await p.goto('http://127.0.0.1:8737/', { waitUntil: 'domcontentloaded' });
await p.waitForFunction(() => window.MPApp, null, { timeout: 30000 });
await p.evaluate(() => document.querySelectorAll('.mp-ov').forEach(e => e.remove()));
await p.evaluate(() => MPApp.go('#library'));
await p.waitForFunction(() => MPApp.state().lib.items.length > 8, null, { timeout: 30000 });
await p.evaluate(() => {
  const items = MPApp.state().lib.items.map(MPApp.itemFromEntry);
  MPApp.playItem(items[0], items, 0);
});
await p.waitForTimeout(8000);
const out = await p.evaluate(() => ({ pre: window.MPPRE.state(), queue: MPApp.state().queue.length, qi: MPApp.state().qi }));
console.log('ids', ids.length, 'idx0', ids[0]);
console.log(JSON.stringify(out, null, 1));
// 直接点播 hot 那首，验证命中 blob
const hit = await p.evaluate(() => {
  const S = MPApp.state();
  const h = window.MPPRE.state().hot;
  if (!h) return { skip: true };
  const idx = S.queue.findIndex(x => (x.mediaId || '') === h.id);
  const t0 = performance.now();
  MPApp.playItem(S.queue[idx], S.queue, idx);
  const el = MPApp.player().el;
  return new Promise(res => {
    const iv = setInterval(() => {
      if (!el.paused && el.readyState >= 2) { clearInterval(iv); res({ idx, ms: Math.round(performance.now() - t0), blob: (el.currentSrc || '').startsWith('blob:') }); }
      if (performance.now() - t0 > 5000) { clearInterval(iv); res({ idx, timeout: true, src: (el.currentSrc || '').slice(0, 30) }); }
    }, 10);
  });
});
console.log('HOT-PLAY', JSON.stringify(hit));
await b.close();
