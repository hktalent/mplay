import { chromium } from 'playwright-core';
const b = await chromium.launch({ channel: 'chrome', args: ['--autoplay-policy=no-user-gesture-required'] });
const p = await b.newPage({ viewport: { width: 1280, height: 860 } });
p.on('pageerror', e => console.log('PAGEERR', e.message));
await p.goto('http://127.0.0.1:8737/', { waitUntil: 'networkidle' });
await p.evaluate(() => document.querySelectorAll('.mp-ov').forEach(e => e.remove()));
const info = await p.evaluate(async () => {
  const S = MPApp.state();
  // 直接用当前库队列：拿第一个列表
  const lists = await MPApp.api('/api/lists');
  return { keys: Object.keys(lists || {}).slice(0, 4), first: JSON.stringify(lists).slice(0, 300) };
});
console.log('LISTS', JSON.stringify(info));
await b.close();
