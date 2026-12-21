import { chromium } from 'playwright-core';
const b = await chromium.launch({ channel: 'chrome', args: ['--autoplay-policy=no-user-gesture-required'] });
const p = await b.newPage({ viewport: { width: 1280, height: 860 } });
p.on('pageerror', e => console.log('PAGEERR', e.message));
await p.goto('http://127.0.0.1:8737/', { waitUntil: 'networkidle' });
await p.evaluate(() => document.querySelectorAll('.mp-ov').forEach(e => e.remove()));
await p.evaluate(() => MPApp.go('#library'));
await p.waitForFunction(() => MPApp.state().lib.items.length > 3, null, { timeout: 30000 });
const r1 = await p.evaluate(async () => {
  const items = MPApp.state().lib.items.map(MPApp.itemFromEntry);
  MPApp.playItem(items[0], items, 0);
  return { n: items.length };
});
await p.waitForTimeout(7000);
const st = await p.evaluate(() => ({ pre: window.MPPRE.state(), cur: MPApp.state().current && MPApp.state().current.title,
  src: (MPApp.player().el.currentSrc || '').slice(0, 40), rs: MPApp.player().el.readyState }));
console.log('AFTER-PLAY', JSON.stringify(st, null, 1));
// 切换：计时到能出声
const sw = await p.evaluate(async () => {
  const el = MPApp.player().el;
  const t0 = performance.now();
  MPApp.next(1, true);
  const t1 = performance.now();
  let blobAt = -1, playAt = -1;
  await new Promise(res => {
    const iv = setInterval(() => {
      const src = el.currentSrc || '';
      if (blobAt < 0 && src.startsWith('blob:')) blobAt = performance.now() - t0;
      if (!el.paused && el.readyState >= 2) { playAt = performance.now() - t0; clearInterval(iv); res(); }
      if (performance.now() - t0 > 8000) { clearInterval(iv); res(); }
    }, 10);
  });
  return { nextCost: Math.round(t1 - t0), blobAt: Math.round(blobAt), playAt: Math.round(playAt), src: (el.currentSrc||'').slice(0,40), paused: el.paused, rs: el.readyState };
});
console.log('SWITCH', JSON.stringify(sw));
await p.waitForTimeout(5000);
console.log('PRE-AFTER', JSON.stringify(await p.evaluate(() => window.MPPRE.state())));
await b.close();
