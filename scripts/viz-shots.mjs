// 频谱插件缩略图 / README 大图生成器（开发用，不进运行时）。
//
//   npm i -D playwright-core           # 只需要一次性装
//   node scripts/viz-shots.mjs --out /tmp/viz-shots          # 每个插件截 3 帧，挑细节最多的一帧
//   node scripts/viz-shots.mjs --write                       # 直接覆盖 web/viz/previews/<id>.jpg
//   node scripts/viz-shots.mjs --wall docs/images/viz-wall.webp   # 顺便重拼 README 那张图（需要 imagemagick）
//
// 前置：本机正在跑 mplay（默认 http://127.0.0.1:8737）。
//
// 平时其实不需要它——播放器自己会在插件被选中、画起来的时候截一帧回传给
// /api/viz/preview，缩略图就自动更新了。这个脚本是用来一次性铺全部插件、
// 或者重新生成 README 大图的。
import { createRequire } from 'node:module';
import fs from 'node:fs';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const require = createRequire(import.meta.url);
const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const BASE = process.env.MPLAY_BASE || 'http://127.0.0.1:8737/';
const HEAVY = new Set(['solar', 'fountain', 'fluid', 'water', 'ocean', 'aquarium', 'galaxy', 'cosmos']);
// 这两类插件的画面来自用户自己的本地相册/视频，不能拿真实素材进仓库
const LOCAL_MEDIA = { photos: '/api/photos/list', vizvideo: '/api/viz/videos' };

const argv = process.argv.slice(2);
const arg = (name, def) => {
  const i = argv.indexOf('--' + name);
  return i >= 0 ? (argv[i + 1] || true) : def;
};
const OUT = String(arg('out', '/tmp/viz-shots'));
const WRITE = !!arg('write', false);
const WALL = arg('wall', '');
const ONLY = arg('only', '');

const HIDE_CSS = [
  '#mini', '#viz-tip', '#vf-hint', '.mp-ov', '.art-caption',
  '#stage-badges', '.stage-msg', '#art-inner', '#listen-chip', '.chat-chip'
].map(s => s + '{display:none!important}').join('');

let chromium;
try {
  ({ chromium } = require('playwright-core'));
} catch (e) {
  console.error('缺 playwright-core：先跑 npm i -D playwright-core');
  process.exit(1);
}

const ids = JSON.parse(fs.readFileSync(path.join(ROOT, 'web/viz-manifest.json'), 'utf8'))
  .map(p => p.id)
  .filter(id => !ONLY || String(ONLY).split(',').includes(id));

fs.mkdirSync(OUT, { recursive: true });

const browser = await chromium.launch({
  channel: 'chrome', headless: true,
  args: ['--autoplay-policy=no-user-gesture-required', '--mute-audio']
});
const page = await browser.newPage({ viewport: { width: 1440, height: 860 } });
const clear = () => page.evaluate(() => document.querySelectorAll('.mp-ov').forEach(e => e.remove()));

await page.goto(BASE, { waitUntil: 'networkidle' });
await clear();
// 本地相册/视频一律给空清单，只留下「选目录」卡片，避免把私人素材带进仓库
for (const [id, api] of Object.entries(LOCAL_MEDIA)) {
  await page.route('**' + api, r => r.fulfill({ status: 200, contentType: 'application/json', body: id === 'photos' ? '{"photos":[]}' : '{"videos":[]}' }));
}
await page.evaluate(() => { location.hash = '#/library'; });
await page.waitForTimeout(1200);
await clear();
// 挑一首真能放的歌：频谱要有能量，画面才不是一片黑
let playing = false;
for (let i = 0; i < 6 && !playing; i++) {
  await page.evaluate(i => { const b = document.querySelectorAll('.track-row .play-btn')[i]; if (b) b.click(); }, i);
  await page.waitForTimeout(2000);
  playing = await page.evaluate(() => { const a = document.querySelector('audio'); return !!a && !a.paused && a.currentTime > 0.4; });
}
if (!playing) console.warn('没找到可播放的曲子，画面可能是静止帧');
await page.evaluate(() => { location.hash = '#/player'; });
await page.waitForTimeout(1000);
await clear();
await page.addStyleTag({ content: HIDE_CSS });

for (const id of ids) {
  await page.evaluate(id => {
    const s = document.querySelector('#in-viz');
    s.value = id;
    s.dispatchEvent(new Event('change', { bubbles: true }));
  }, id);
  await page.waitForTimeout(HEAVY.has(id) ? 5200 : 2400);
  for (let k = 0; k < 3; k++) {
    if (k) await page.waitForTimeout(1700);
    try {
      fs.writeFileSync(path.join(OUT, `${id}-${k + 1}.jpg`),
        await page.locator('#viz').screenshot({ type: 'jpeg', quality: 90 }));
    } catch (e) { /* 这一帧没抢到，下一帧再说 */ }
  }
  console.log('shot', id);
}
await browser.close();

// 挑标准差最大的一帧：细节最多、最不像空帧
const best = [];
for (const id of ids) {
  let pick = null, score = -1;
  for (let k = 1; k <= 3; k++) {
    const f = path.join(OUT, `${id}-${k}.jpg`);
    if (!fs.existsSync(f)) continue;
    const v = Number(execFileSync('magick', ['identify', '-format', '%[fx:standard_deviation]', f]).toString().trim()) || 0;
    if (v > score) { score = v; pick = f; }
  }
  if (!pick) { console.warn('miss', id); continue; }
  const dest = path.join(ROOT, 'web/viz/previews', id + '.jpg');
  if (WRITE) execFileSync('magick', [pick, '-resize', '480x', '-strip', '-quality', '85', dest]);
  best.push({ id, pick, score });
  console.log('pick', id, path.basename(pick), score.toFixed(3));
}

if (WALL) {
  const man = JSON.parse(fs.readFileSync(path.join(ROOT, 'web/viz-manifest.json'), 'utf8'));
  const args = ['montage'];
  for (const p of man) {
    args.push('-label', (p.labelEn || p.id).split(' · ')[0], path.join(ROOT, 'web/viz/previews', p.id + '.jpg'));
  }
  args.push('-tile', '6x', '-geometry', '320x215+7+7', '-background', '#0a0e13',
    '-fill', '#93a7bb', '-font', 'Helvetica', '-pointsize', '14', '-quality', '88', '/tmp/viz-wall.png');
  execFileSync('magick', args);
  execFileSync('magick', ['/tmp/viz-wall.png', '-resize', '1400x', '-quality', '84', path.resolve(ROOT, WALL)]);
  console.log('wall', WALL);
}
