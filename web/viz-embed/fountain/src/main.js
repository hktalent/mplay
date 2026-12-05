/**
 * 5D FOUNTAIN SONG SHOW
 *
 *   AudioEngine -> TrackPlan + SongIdentity -> Score -> Scheduler -> Jets -> Stage
 *
 * The shape of this is different from a visualiser, and deliberately so. A
 * visualiser reads the current frame and draws it. This reads the whole song
 * first, writes a score, and then spends the performance firing water EARLY so
 * that it arrives on time — because water takes up to two and a half seconds to
 * get where it is going, and a fountain that launches on the beat is a fountain
 * that peaks a bar late.
 */

import * as THREE from 'three';
import { AudioEngine, computePeaks } from './audio/AudioEngine.js';
import { TrackPlan } from './show/TrackPlan.js';
import { SongIdentity } from './show/SongIdentity.js';
import { buildScore } from './show/Score.js';
import { Scheduler } from './show/Scheduler.js';
import { Rig, GROUP, NOZZLE } from './rig/Rig.js';
import { Jets } from './rig/Jets.js';
import { Streams } from './rig/Streams.js';
import { speedForHeight, G } from './rig/ballistics.js';
import { Stage } from './renderer/Stage.js';

const canvas = document.getElementById('stage');
const stage = new Stage(canvas);
const rig = new Rig();
// The body of the water is ribbons; points are kept only for what points are
// good at — the spray off the top and the haze at the base.
const streams = new Streams(stage.scene, 460);
const jets = new Jets(stage.scene, 60000);
jets.setPixelRatio(stage.pixelRatio);
if (/[?&]embed=1/.test(location.search)) jets.setSize(2.6);
stage.onResize = (pr) => jets.setPixelRatio(pr);

// The reflection: the same droplets, mirrored through the water line.
// Sharing the geometry means it cannot disagree with the real jets.
// The mirror. Still water gives back much of the light it is given, though not
// as much as the first pass here assumed: at 0.62 the reflection was as loud as
// the water itself, and with the camera near the surface the picture became a
// symmetric bow tie with the horizon dead across the middle — striking, and
// obviously a graphic rather than a place. It reads as water when it is clearly
// the quieter half. In the reference photographs the reflection is strong — it
// is
// half the image, not a hint.
const streamMirror = new THREE.Mesh(streams.mesh.geometry, streams.material.clone());
streamMirror.material.uniforms.uTime = streams.material.uniforms.uTime;
streamMirror.material.uniforms.uDim = { value: 0.34 };
streamMirror.scale.y = -1;
streamMirror.position.y = -0.05;
streamMirror.frustumCulled = false;
streamMirror.renderOrder = -1;
stage.scene.add(streamMirror);

const mirror = new THREE.Points(jets.points.geometry, jets.material.clone());
// Shares every uniform with the real jets EXCEPT its brightness, so it can
// never drift out of time with them while still reading as a reflection —
// still water gives back maybe half the light it is given.
for (const k of ['uTime', 'uSize', 'uPixelRatio']) {
  mirror.material.uniforms[k] = jets.material.uniforms[k];
}
mirror.material.uniforms.uDim.value = 0.42;
mirror.scale.y = -1;
mirror.position.y = -0.04;
mirror.frustumCulled = false;
mirror.renderOrder = -1;
stage.scene.add(mirror);

const engine = new AudioEngine();
const ui = {
  landing: document.getElementById('landing'),
  loading: document.getElementById('loading'),
  loadingLabel: document.getElementById('loadingLabel'),
  hud: document.getElementById('hud'),
  title: document.getElementById('title'),
  facts: document.getElementById('facts'),
  toast: document.getElementById('toast'),
  fileInput: document.getElementById('fileInput'),
};

document.body.classList.add('booted');

let identity = null;
let score = null;
let started = false;
let liveEnergy = 0;
let livePaused = false;
let liveTime = 0;

/**
 * Colour, spent on the song's mood rather than on a rainbow.
 *
 * ---------------------------------------------------------------------------
 * WHY THE RAINBOW HAD TO GO
 *
 * The previous version spread hue by up to 240 degrees to EACH SIDE of the
 * centre line — 480 degrees across the rig, more than a full turn of the colour
 * wheel. Every song therefore rendered as the same rainbow, and a viewer could
 * not have told a funeral from a party by looking at it. Worse, SongIdentity
 * had already done the hard work: hue from valence, saturation from arousal,
 * a lime guard so water never goes olive, and a luminance compensation so a
 * gold track does not blow out where a blue one reads fine. All of it was
 * being painted over.
 *
 * So the rig now shows ONE mood. The song's own hue sits at the centre and the
 * spread is narrow — a still, brooding record moves barely 30 degrees across
 * the whole stage, a driving one closer to 110. That is enough for the rig to
 * be many-coloured, which is the thing a field of nozzles can do that a single
 * water surface cannot, without abandoning what the colour is supposed to say.
 *
 * ---------------------------------------------------------------------------
 * HEIGHT CARRIES THE ACCENT
 *
 * The second axis is size. The song's deep colour is spent on the low busy
 * water and its hot one on the tallest jets, so a peak does not merely reach
 * further up the frame — it arrives in a brighter, hotter colour than anything
 * around it. That is how a real show marks its biggest moment, and it means the
 * climax reads as a climax even in a still frame.
 */
const tint = new THREE.Color();
const _hsl = { h: 0, s: 0, l: 0 };
let _palOf = null, _pal = null;

function palette() {
  // Keyed on the identity object itself. Snapshotting a palette once was a real
  // bug in the sister project: the colour physically could not change when the
  // song did, and nobody noticed for weeks because it still looked plausible.
  if (_palOf !== identity) {
    _palOf = identity;
    const h = identity.hue, s = identity.sat, l = identity.light;

    // Which way this song is allowed to travel around the wheel.
    //
    // Yellow-green is the one arc water never occupies — indigo, cyan, emerald
    // and gold are all real water, the lime between emerald and gold is
    // antifreeze — and SongIdentity guards its own hue against it. Every offset
    // added here escaped that guard: a gold track at hue 51 had its hot colour
    // pushed to 69 and its far edge to 91, so the loudest, tallest water in the
    // show came out olive. Travelling away from lime instead keeps warm songs
    // moving toward amber and red, and cool ones toward teal and indigo.
    const toLime = (((112 - h) % 360) + 540) % 360 - 180;   // signed, -180..180
    const away = toLime > 0 ? -1 : 1;

    _pal = {
      away,
      // Low water: the song's colour, deepened but never near black — additive
      // blending turns anything under about 0.16 lightness into nothing at all.
      lowH: h - 7, lowS: Math.min(1, s * 1.10),
      lowL: Math.max(0.26, Math.min(0.50, l * 0.88)),
      // Tall water: hotter, but it must NOT bleach. Additive blending and bloom
      // both add light on top of whatever is chosen here, so a value that looks
      // like a bright teal in isolation arrives on screen as white — and then
      // every song's biggest moment is the same colour, which is exactly the
      // moment the colour most needs to mean something. Saturation is held up
      // and lightness kept well short of the top to leave the bloom room.
      hotH: h + away * 16, hotS: Math.max(0.60, s * 0.98),
      hotL: Math.max(0.40, Math.min(0.58, l + 0.16)),
      // How far the stage is allowed to travel from the song's own hue.
      half: 15 + identity.arousal * 40,
    };
  }
  return _pal;
}

function tintFor(nozzle, height) {
  if (!identity) { tint.setHSL(0.55, 0.85, 0.55); return tint; }
  const p = palette();

  // How big this moment is for THIS nozzle, so a front-row jet at full stretch
  // reads as hot even though it is shorter than a lazy centre column.
  const t = Math.max(0, Math.min(1, height / Math.max(0.001, nozzle.maxHeight)));
  const ramp = t * t * (3 - 2 * t);            // ease, so mid sizes stay mid

  // Lateral drift depends on distance from the centre line and NOT on which
  // side of it a nozzle sits.
  //
  // Sending the two halves opposite ways round the wheel put orange at one edge
  // and green at the other, which quietly broke the one rule the whole rig is
  // built on: it is mirrored, so a pair must match. Every reference show reads
  // as architecture precisely because both sides say the same thing at the same
  // time, and a pair in two different colours reads as a fault.
  let h = p.lowH + (p.hotH - p.lowH) * ramp
        + p.away * rig.spanOf(nozzle) * p.half;

  // The families are separated by a few degrees each, which is enough to read
  // the arrangement in the colour without breaking the single-mood palette.
  if (nozzle.group === GROUP.VOICE) h -= 10;
  else if (nozzle.group === GROUP.BASS) h -= 5;
  else if (nozzle.group === GROUP.KICK || nozzle.group === GROUP.PERC) h += 8;

  tint.setHSL(
    (((h % 360) + 360) % 360) / 360,
    p.lowS + (p.hotS - p.lowS) * ramp,
    p.lowL + (p.hotL - p.lowL) * ramp,
  );
  return tint;
}

const UP = { x: 0, y: 1, z: 0 };
const dir = { x: 0, y: 1, z: 0 };

const scheduler = new Scheduler(rig, (cue, nozzle, height, at) => {
  // The scheduler already solved the arc — speed AND gravity — so the apex
  // lands when the music wants it, at whatever height the moment deserves.
  const v0 = cue.v0 || speedForHeight(height);
  const grav = cue.grav || G;

  // Anything with a reach leans, not only the swings.
  //
  // Restricting this to the swing family left ten pairs leaning and sixty
  // firing dead vertical, and vertical jets photograph as a row of bars: the
  // crossing is the whole reason a fountain reads as woven rather than as a
  // graph. Reach is mirrored with the nozzle, so a positive reach means
  // "toward the centre line" on both sides and the pattern stays symmetric.
  if (nozzle.reach) {
    const t = 2 * (v0 / grav);
    // Reach is quoted for the nozzle at FULL height, so a quiet moment that
    // fires it at a third of that has to lean a third as far. Without this the
    // angle grows as the jet shrinks, and the softest passages — exactly where
    // the water should look calmest — throw the flattest, most lobbed arcs.
    const scale = nozzle.maxHeight > 0 ? Math.min(1.4, height / nozzle.maxHeight) : 1;
    const across = -nozzle.reach * scale / Math.max(0.001, t);
    const inv = 1 / Math.hypot(across, v0);
    dir.x = across * inv; dir.y = v0 * inv; dir.z = 0;
  } else if (nozzle.type === NOZZLE.FAN) {
    dir.x = (Math.random() - 0.5) * 0.5; dir.y = 1; dir.z = 0;
    const inv = 1 / Math.hypot(dir.x, dir.y, dir.z);
    dir.x *= inv; dir.y *= inv;
  } else {
    dir.x = UP.x; dir.y = UP.y; dir.z = UP.z;
  }

  const big = cue.kind === 'drop';
  // A jet held open twice as long needs twice the water, or the column thins
  // out into a dotted line the longer it runs.
  const holdScale = 0.55 + (cue.hold || 0.15) * 2.4;
  const count = nozzle.type === NOZZLE.MIST ? Math.round(420 * holdScale)
    : nozzle.type === NOZZLE.CANNON ? 900
    : Math.round((260 + height * 58) * holdScale);
  const spread = nozzle.type === NOZZLE.MIST ? 0.62
    : nozzle.type === NOZZLE.FAN ? 0.34 : 0.022;

  const hold = cue.hold || 0.15;
  const tintv = tintFor(nozzle, height);

  // Mist stays a particle effect — a haze has no body to draw.
  if (nozzle.type !== NOZZLE.MIST) {
    const width = nozzle.type === NOZZLE.CANNON ? 0.42
      : nozzle.type === NOZZLE.FAN ? 0.30
      : 0.13 + height * 0.006;
    streams.launch(nozzle, v0, dir, grav, at, hold, tintv, width);
  }

  // Far fewer points now: they are spray on top of a solid jet, not the jet.
  //
  // Kept low deliberately. At 22% they still lined up into a visible dotted
  // column beside each ribbon, which read as a rendering artefact rather than
  // as spray; the ribbon is the jet and the points only have to break up its
  // edge. Mist is the exception — a haze genuinely has no body to draw.
  jets.launch(nozzle, height, v0, dir, at, tintv,
              nozzle.type === NOZZLE.MIST ? count : Math.round(count * 0.20),
              nozzle.type === NOZZLE.MIST ? spread : spread * 3.2, grav, hold);
});

// ---------------------------------------------------------------------------
// Loading a track
// ---------------------------------------------------------------------------
const nextFrame = () => new Promise(r => {
  let done = false;
  const go = () => { if (!done) { done = true; r(); } };
  requestAnimationFrame(go);
  setTimeout(go, 120);
});

function toast(msg) {
  ui.toast.textContent = msg;
  ui.toast.classList.add('on');
  clearTimeout(toast._t);
  toast._t = setTimeout(() => ui.toast.classList.remove('on'), 3800);
}

async function begin(loader, label) {
  ui.loading.classList.add('on');
  ui.loadingLabel.textContent = label;
  try {
    await engine.resume();
    await loader();
  } catch (err) {
    console.error(err);
    ui.loading.classList.remove('on');
    toast('COULD NOT READ THAT FILE');
    return;
  }

  ui.loadingLabel.textContent = 'READING THE LEVELS';
  await nextFrame();
  const env = computePeaks(engine.buffer);
  const plan = new TrackPlan(env, env.refRms, engine.duration);

  ui.loadingLabel.textContent = 'FINDING THE KEY AND THE PULSE';
  await nextFrame();
  identity = new SongIdentity(engine.buffer, env);
  identity._recompute();

  ui.loadingLabel.textContent = 'WRITING THE SHOW';
  await nextFrame();
  score = buildScore(plan, identity);
  const valves = scheduler.setScore(score.cues, score.period);

  ui.loading.classList.remove('on');
  ui.landing.classList.add('gone');
  ui.hud.classList.add('on');
  ui.title.textContent = engine.title;
  const card = identity.card();
  ui.facts.textContent = [
    card.mood, card.key || '', score.bpm + ' BPM', card.colour,
    score.bars + ' BARS', score.drops + ' DROPS',
    valves.toLocaleString() + ' LAUNCHES',
  ].filter(Boolean).join('   ·   ');

  jets.clear();
  streams.clear();
  started = true;
  engine.play();
}

ui.fileInput.addEventListener('change', () => {
  const f = ui.fileInput.files && ui.fileInput.files[0];
  ui.fileInput.value = '';
  if (!f) return;
  engine.ensureContext();
  begin(() => engine.loadFile(f), 'READING ' + f.name.slice(0, 30).toUpperCase());
});
document.getElementById('dropTarget').addEventListener('click', () => ui.fileInput.click());
window.addEventListener('dragover', e => e.preventDefault());
window.addEventListener('drop', e => {
  e.preventDefault();
  const f = e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files[0];
  if (!f) return;
  engine.ensureContext();
  begin(() => engine.loadFile(f), 'READING ' + f.name.slice(0, 30).toUpperCase());
});

for (const btn of document.querySelectorAll('[data-demo]')) {
  btn.addEventListener('click', () => {
    engine.ensureContext();
    const file = btn.dataset.demo;
    begin(async () => {
      const res = await fetch('./demo-audio/' + file + '.mp3');
      if (!res.ok) throw new Error('demo missing');
      await engine.loadArrayBuffer(await res.arrayBuffer(), btn.textContent.trim());
    }, 'LOADING ' + btn.textContent.trim().toUpperCase());
  });
}

window.addEventListener('keydown', (e) => {
  if (!started) return;
  if (e.code === 'Space') { e.preventDefault(); engine.toggle(); }
  else if (e.key === 'ArrowRight') engine.seek(engine.currentTime + 5);
  else if (e.key === 'ArrowLeft') engine.seek(engine.currentTime - 5);
});

// ---------------------------------------------------------------------------
// The show clock
// ---------------------------------------------------------------------------
let last = performance.now();
function frame(now) {
  requestAnimationFrame(frame);
  try {
  const dt = Math.min(0.05, (now - last) / 1000);
  last = now;
  if (livePaused) return;
  liveEnergy = Math.max(liveEnergy * Math.exp(-dt * 2.4), 0);

  // Everything is driven by the AUDIO clock, never by accumulated frame time.
  // A dropped frame must not move the water off the beat, and after a seek the
  // show has to be where the song is rather than where it had got to.
  // A live clock for the embed bridge. Without a loaded song there is no
  // engine.currentTime, and passing t=0 into jets.update() reset the shader
  // clock on every frame: droplets kept being written with a launch time of
  // ~0 and the shader time was also reset to ~0, so every droplet was
  // permanently newborn at the nozzle. That is why the stage looked black.
  const t = started ? engine.currentTime : (liveTime += dt);
  if (started) scheduler.update(t);
  streams.update(t);
  jets.update(t);

  // Idle breathing before anything is loaded, so the stage is not dead.
  if (!started) {
    const s = now / 1000;
    const interval = 0.55 - Math.min(0.32, liveEnergy * 0.32);
    if (!frame._idle || s - frame._idle > interval) {
      frame._idle = s;
      const count = 1 + Math.round(liveEnergy * 5);
      for (let k = 0; k < count; k++) {
        const n = rig.nozzles[(Math.random() * rig.count) | 0];
        if (n.type === NOZZLE.JET) {
          const h = 6 + Math.random() * 4 + liveEnergy * (10 + Math.random() * 12);
          const v = speedForHeight(h);
          const at = jets.material.uniforms.uTime.value;
          const c = new THREE.Color().setHSL(0.53, 0.85, 0.45);
          const width = 0.32 + liveEnergy * 0.30 + Math.random() * 0.10;
          // 只用粒子：ribbon 在这个低机位下会形成明显的“胶囊/圆盘”轮廓，
          // 而 5D 喷泉的观感本来就该是发光水粒，不是霓虹管。
          jets.launch(n, h, v, UP, at, c, 150 + Math.round(liveEnergy * 130), 0.075, G, 0.22);
        }
      }
    }
  }

  stage.render(dt);
  } catch (err) {
    window.__frameError = (err && err.stack) || String(err);
  }
}
requestAnimationFrame(frame);

window.__show = {
  rig, jets, streams, scheduler, engine,
  get score() { return score; },
  get identity() { return identity; },
  // Load any URL the server can reach. Used by the test harness to run the
  // real pipeline over a real track without a file picker.
  load: (url, label) => begin(async () => {
    const res = await fetch(url);
    if (!res.ok) throw new Error(url + ' -> ' + res.status);
    await engine.loadArrayBuffer(await res.arrayBuffer(), label || url);
  }, 'LOADING ' + (label || '').toUpperCase()),
};


// mplay 父页面桥接：实时频谱驱动喷泉，不再需要拖入歌曲。
window.addEventListener('message', function (e) {
  if (e.origin !== window.location.origin) return;
  const d = e.data;
  if (!d || d.type !== 'mp-fountain') return;
  if (typeof d.energy === 'number') liveEnergy = Math.max(liveEnergy, Math.max(0, Math.min(1, d.energy)));
  if (typeof d.kick === 'number' && d.kick > 0.18) liveEnergy = Math.max(liveEnergy, Math.min(1, d.kick));
  if (typeof d.playing === 'boolean') livePaused = !d.playing;
  if (d.reset && window.__fountainLive) {
    try { jets.clear(); streams.clear(); liveEnergy = 0; liveTime = 0; frame._idle = 0; } catch (err) {}
  }
});
window.__fountainLive = { get energy() { return liveEnergy; } };
