/**
 * Score — turns a track that has already been read into a list of moments.
 *
 * Everything here happens once, before a drop of water moves, because the
 * scheduler has to know the future to fire into it. A cue says only "something
 * should be at the top of its arc at this instant, in this family, this big" —
 * it never says when to open a valve. That is the scheduler's arithmetic.
 *
 * The families are what make the show worth watching rather than merely
 * pretty. Each one owns a region of the rig, so when the bass leaves the second
 * verse a whole part of the fountain goes quiet, and when it comes back you see
 * it come back. You end up watching the arrangement rather than the volume.
 */

import { GROUP } from '../rig/Rig.js';

/** Bars are assumed to be four beats. Wrong for waltzes; right for almost everything else. */
const BEATS_PER_BAR = 4;

/**
 * The smallest a cue is ever allowed to be.
 *
 * Strength is multiplied again by the formation, which scales most of its
 * members below 1, and anything that comes out under 0.2 m is discarded as
 * invisible. Multiplying two small numbers is how a quiet verse became six lit
 * nozzles on an otherwise black stage. A floor cannot be multiplied away.
 */
const FLOOR = 0.34;

/**
 * The rate the front row actually wants to move at, in seconds between events.
 *
 * A show is watched in real time, not in beats, and the eye wants something
 * arriving every third of a second or so. A beat grid does not give you that:
 * at 62 BPM a beat is 0.97 s, so a ballad marked strictly on the beat is one
 * event per second on a stage 40 m wide — technically in time and visibly
 * dead. Gehra Hua looked exactly like that.
 *
 * So the grid is subdivided until the step lands in this window. At 62 BPM
 * that gives eighths, which is what you tap to on a slow track anyway; at 150
 * BPM the beat is already inside the window and nothing is added. Fast tracks
 * are untouched — they never had this problem.
 */
const STEP_MIN = 0.30;
const STEP_MAX = 0.62;

/** How many parts to cut a beat into so the step lands in the window above. */
function subdivision(period) {
  let div = 1;
  while (period / div > STEP_MAX && div < 4) div *= 2;
  return period / div < STEP_MIN ? Math.max(1, div / 2) : div;
}

/**
 * Where the pulse actually sits.
 *
 * A tempo alone is not a grid — it says how far apart the beats are, not where
 * they are. The first convincing rise in the level envelope is used as the
 * anchor, because a track almost always starts on one.
 */
function findPhase(plan, period) {
  let bestT = 0, best = -1;
  const limit = Math.min(plan.duration * 0.5, 30);
  for (let t = 0; t < limit; t += plan.binDur) {
    const r = plan.riseAt(t);
    if (r > best) { best = r; bestT = t; }
  }
  return bestT % period;
}

/**
 * @param {TrackPlan} plan
 * @param {SongIdentity} identity
 * @returns {{cues: Array, bpm: number, beats: number, bars: number}}
 */
export function buildScore(plan, identity) {
  const bpm = identity.bpmOffline > 40 ? identity.bpmOffline : 110;
  const period = 60 / bpm;
  const phase = findPhase(plan, period);
  const duration = plan.duration;
  const cues = [];

  // How much to believe the grid. A tempo we do not trust should not be driving
  // a metronome across the whole rig, so a weak read leans on structure instead.
  const grid = identity.tempoConfidence;

  const div = subdivision(period);
  const step = period / div;

  let beat = 0, tick = 0;
  for (let t = phase; t < duration - 0.2; t += step, tick++) {
    beat = (tick / div) | 0;
    const onBeat = tick % div === 0;
    const lvl = plan.relLevelAt(t);          // 0..1 against this track's own range
    if (lvl < 0.06) continue;                 // genuinely silent: leave it silent

    // The subdivided ticks are the quiet ones between the beats: they keep a
    // slow song moving without ever competing with the beat itself, which is
    // the whole reason they can be added safely.
    if (!onBeat) {
      cues.push({
        at: t, group: GROUP.PERC, kind: 'off',
        strength: FLOOR + (0.16 + lvl * 0.34) * (1 - FLOOR),
      });
      continue;
    }

    const inBar = beat % BEATS_PER_BAR;
    const barStart = inBar === 0;
    const phraseStart = beat % (BEATS_PER_BAR * 4) === 0;

    // --- the pulse: short jets, front row, on every beat ------------------
    //
    // Confidence in the grid scales the pulse rather than switching it off.
    //
    // Gating it outright looked principled and emptied the stage: a sparse,
    // rubato or drone-like track scores near zero on pulse strength — Ossuary
    // returns exactly 0 — and gating meant those songs got no front row at all,
    // which is precisely the material that most needs something keeping time.
    // A tempo we half believe should give a gentle pulse, not silence.
    const pulse = 0.35 + grid * 0.65;
    cues.push({
      at: t, group: GROUP.KICK, kind: 'beat',
      strength: FLOOR + (0.30 + lvl * 0.62) * pulse * (1 - FLOOR),
    });
    // Offbeats only once there is enough going on to justify them, and only
    // where the grid is worth subdividing.
    if (lvl > 0.45 && !barStart && grid > 0.3) {
      cues.push({
        at: t + period * 0.5, group: GROUP.PERC, kind: 'off',
        strength: (0.22 + lvl * 0.4) * pulse,
      });
    }
    // Where the pulse is not trustworthy, the front row follows the music's own
    // movement instead of a metronome — a swell in the envelope is real even
    // when the tempo is not.
    if (grid < 0.35 && plan.riseAt(t) > 0.010) {
      cues.push({
        at: t, group: GROUP.PERC, kind: 'swell',
        strength: 0.3 + lvl * 0.5, spread: 0.5,
      });
    }

    // --- bass: the bar, wide and low --------------------------------------
    if (barStart) {
      cues.push({
        at: t, group: GROUP.BASS, kind: 'bar',
        strength: FLOOR + (0.4 + lvl * 0.6) * (1 - FLOOR), spread: 0.55,
      });
    }

    // --- harmony: the phrase, out on the wings ----------------------------
    //
    // The gate used to be lvl > 0.25, which emptied the wings for the whole of
    // a quiet song — a verse ended up as six lit nozzles on a black stage,
    // which is not restraint, it is an empty stage. Quiet is smaller, not
    // absent, and every second of a show still has to be worth watching.
    if (phraseStart) {
      cues.push({
        at: t, group: GROUP.HARMONY, kind: 'phrase',
        strength: FLOOR + (0.35 + lvl * 0.65) * (1 - FLOOR), spread: 0.7,
      });
    }
    // Half-phrase, so the wings are never still for sixteen bars at a time.
    if (beat % (BEATS_PER_BAR * 2) === 0 && !phraseStart) {
      cues.push({
        at: t, group: GROUP.HARMONY, kind: 'bar',
        strength: FLOOR + (0.22 + lvl * 0.5) * (1 - FLOOR), spread: 0.5,
      });
    }
  }

  // --- the voice: where the singer is actually working ---------------------
  //
  // The centre column is the most reserved part of the rig, so it is spent on
  // the moments the track itself says are peaks rather than on a schedule.
  // The thresholds are absolute, and a track that never gets loud never crosses
  // them — the centre column then stays shut for four minutes. So the bar is
  // lowered until the column speaks at a reasonable rate for THIS track, which
  // is the same relative-not-absolute lesson the level ranking already learned.
  const vStep = Math.max(plan.binDur, 0.25);
  const wanted = Math.max(4, Math.floor(duration / 14));
  let lifts = [];
  for (let pass = 0; pass < 4 && lifts.length < wanted; pass++) {
    const lvlGate = 0.68 - pass * 0.13;
    const riseGate = 0.012 - pass * 0.003;
    lifts = [];
    let lastVoice = -99;
    for (let t = 2; t < duration - 1; t += vStep) {
      const lvl = plan.relLevelAt(t);
      if (lvl > lvlGate && plan.riseAt(t) > riseGate && t - lastVoice > 3.2) {
        lifts.push({ at: t, group: GROUP.VOICE, kind: 'lift',
                     strength: 0.55 + lvl * 0.45 });
        lastVoice = t;
      }
    }
  }
  for (const l of lifts) cues.push(l);

  // --- drops: everything at once, and the cannon --------------------------
  //
  // The plan located these before playback, which is the entire reason the
  // fountain can lean into one instead of noticing it late.
  const drops = plan.drops || [];
  let biggest = -1, biggestLvl = -1;
  for (const d of drops) {
    const l = plan.levelAt(d);
    if (l > biggestLvl) { biggestLvl = l; biggest = d; }
  }
  for (const d of drops) {
    const isBiggest = d === biggest;

    // --- the run-up ------------------------------------------------------
    //
    // A peak that simply arrives is a loud moment. A peak you can SEE COMING
    // is the thing people actually feel, and it costs four bars of climbing
    // water: the rig reaches a little higher on each beat into the drop, so
    // the body braces for it before the ear has confirmed anything. This is
    // the single most effective thing in the whole score and it is nothing
    // more than a ramp.
    //
    // It is deliberately NOT gated on the run-up being loud. The most
    // powerful builds in music are the quiet ones, and a fountain that only
    // climbs when the track is already climbing adds nothing.
    const runBeats = isBiggest ? 8 : 5;
    for (let k = runBeats; k >= 1; k--) {
      const at = d - k * period;
      if (at < 0.2) continue;
      const climb = 1 - k / (runBeats + 1);            // 0 far out .. 1 at the drop
      cues.push({
        at, group: GROUP.KICK, kind: 'beat',
        strength: FLOOR + (0.30 + climb * 0.68) * (1 - FLOOR),
      });
      if (k <= runBeats - 1) {
        cues.push({
          at, group: GROUP.PERC, kind: 'off',
          strength: FLOOR + (0.20 + climb * 0.62) * (1 - FLOOR),
        });
      }
    }

    // --- the drop itself --------------------------------------------------
    //
    // Every family at once, including the front row: holding the pulse back
    // here made the biggest moment of the song thinner than the verse around
    // it, because the front row is most of what is on screen at any instant.
    cues.push({ at: d, group: GROUP.BASS, kind: 'drop', strength: 1 });
    cues.push({ at: d, group: GROUP.HARMONY, kind: 'drop', strength: 0.95, spread: 0.35 });
    cues.push({ at: d, group: GROUP.VOICE, kind: 'drop', strength: isBiggest ? 1 : 0.8 });
    cues.push({ at: d, group: GROUP.AIR, kind: 'drop', strength: 0.9 });
    cues.push({ at: d, group: GROUP.KICK, kind: 'drop', strength: isBiggest ? 1 : 0.86 });
    cues.push({ at: d, group: GROUP.PERC, kind: 'drop', strength: isBiggest ? 0.96 : 0.8 });

    // The biggest drop is the one moment the whole show has been for, so it
    // gets a second statement half a bar later — the rig answering itself
    // rather than falling straight back to the pulse.
    if (isBiggest) {
      const echo = d + period * 2;
      cues.push({ at: echo, group: GROUP.VOICE, kind: 'drop', strength: 1 });
      cues.push({ at: echo, group: GROUP.HARMONY, kind: 'drop', strength: 0.92, spread: 0.4 });
      cues.push({ at: echo, group: GROUP.AIR, kind: 'drop', strength: 0.9 });
    }
  }

  // --- dynamic range: fill the stage whatever the track's own loudness -----
  //
  // Strength up to here is measured against this track's level range, but a
  // quiet track still yields quiet numbers: Gehra Hua's beats sat near 0.5, so
  // its front row peaked at 3 m on nozzles rated for 7 and the entire show
  // hugged the bottom of the frame with black space above it.
  //
  // Loudness is the wrong axis to spend the rig's height on. The rig should be
  // as full for a ballad as for a banger; what should differ is how the ballad
  // moves, not how small it is. So the track's own strong moments are stretched
  // to the top of the range and everything else follows — relative, not
  // absolute, which is the same correction the level ranking makes one layer
  // down. Drops are left alone; they are already declared at full size.
  const spread = [];
  for (const c of cues) if (c.kind !== 'drop') spread.push(c.strength);
  spread.sort((a, b) => a - b);
  const p88 = spread.length ? spread[Math.floor(spread.length * 0.88)] : 1;
  const gain = Math.min(2.6, 0.94 / Math.max(0.20, p88));
  if (gain > 1.02) {
    for (const c of cues) if (c.kind !== 'drop') c.strength = Math.min(1, c.strength * gain);
  }

  cues.sort((a, b) => a.at - b.at);
  return {
    cues, bpm, period, phase, grid, div, gain,
    beats: beat,
    bars: Math.floor(beat / BEATS_PER_BAR),
    drops: drops.length,
    biggestDrop: biggest,
  };
}
