/**
 * Formations — the shapes a fountain makes, as opposed to the notes it plays.
 *
 * A cue says only "the bass should land here, this big". A formation decides
 * what that looks like ACROSS the rig: which nozzles take part, how tall each
 * one goes, and how the shape arrives — all at once, or running out from the
 * centre, or sweeping down the line.
 *
 * This is where the reference shows actually live. A row of independent jets
 * answering a beat is a meter. The same row shaped into a graduated fan, or a
 * travelling wave, or a wall of crossing arcs, is architecture — and it is the
 * difference between watching a level and watching a performance.
 *
 * Everything here is symmetric by construction, because every real show is:
 * a formation is written in terms of distance from the centre line, so both
 * sides get the same instruction and mirror each other for free.
 *
 * A formation returns, per nozzle: { height, delay, hold }.
 *   height — metres at the apex
 *   delay  — seconds AFTER the cue's own moment; the shape's internal timing
 *   hold   — how long the valve stays open, which is what makes a column
 */

const clamp01 = (v) => (v < 0 ? 0 : v > 1 ? 1 : v);

/**
 * All together. The plainest statement a rig can make, and the right one for a
 * downbeat: the whole family arrives as one object.
 */
function bloom(nozzles, strength) {
  return nozzles.map(n => ({
    height: n.maxHeight * strength,
    delay: 0,
    hold: 0.16 + strength * 0.30,
  }));
}

/**
 * A graduated fan — the peacock. Tall at the centre falling away to the edges,
 * which is the silhouette in half the reference photographs.
 */
function peacock(nozzles, strength, rig) {
  return nozzles.map(n => {
    const span = rig.spanOf(n);                   // 0 centre .. 1 edge
    const shape = Math.cos(span * Math.PI * 0.5); // 1 at the middle, 0 at the tips
    return {
      height: n.maxHeight * strength * (0.30 + shape * 0.85),
      // Opening outward from the centre is what makes it read as unfolding
      // rather than as a shape that was simply switched on.
      delay: span * 0.30,
      hold: 0.28 + strength * 0.42,
    };
  });
}

/** The inverse: low in the middle, tall at the wings. Frames the centre. */
function gate(nozzles, strength, rig) {
  return nozzles.map(n => {
    const span = rig.spanOf(n);
    return {
      height: n.maxHeight * strength * (0.22 + span * 0.95),
      delay: (1 - span) * 0.22,
      hold: 0.26 + strength * 0.36,
    };
  });
}

/**
 * A wave running out from the centre line to the tips.
 *
 * Delays are in real seconds, so on a fast track the wave is a snap and on a
 * ballad it is a slow unfurl — the same formation, paced by the song.
 */
function wave(nozzles, strength, rig, beat) {
  const span = Math.min(0.55, beat * 0.75);
  return nozzles.map(n => ({
    height: n.maxHeight * strength * (0.55 + 0.45 * Math.sin(rig.spanOf(n) * Math.PI)),
    delay: rig.spanOf(n) * span,
    hold: 0.14 + strength * 0.22,
  }));
}

/** A runner: one nozzle after another along the family's own order. */
function chase(nozzles, strength, rig, beat) {
  const n0 = Math.max(1, nozzles.length / 2);
  return nozzles.map(n => ({
    height: n.maxHeight * strength * 0.85,
    delay: ((n.order % 8) / 8) * Math.min(0.6, beat * 1.6),
    hold: 0.10 + strength * 0.16,
  }));
}

/**
 * Alternating tall and short — a comb. Reads as detail rather than as a
 * statement, so it suits busy passages where a solid wall would just smear.
 */
function comb(nozzles, strength) {
  return nozzles.map(n => ({
    height: n.maxHeight * strength * (n.order % 2 === 0 ? 1 : 0.34),
    delay: n.order % 2 === 0 ? 0 : 0.06,
    hold: 0.12 + strength * 0.20,
  }));
}

/**
 * Everything, held long, tallest at the middle. The finale shape — reserved,
 * because a rig that does this often has nothing left to say.
 */
function finale(nozzles, strength, rig) {
  return nozzles.map(n => {
    const span = rig.spanOf(n);
    return {
      height: n.maxHeight * Math.max(strength, 0.92) * (0.55 + Math.cos(span * 1.35) * 0.6),
      delay: span * 0.16,
      hold: 0.55 + strength * 0.7,
    };
  });
}

/** A low, wide curtain — mist and the fans, for a wall rather than a spike. */
function curtain(nozzles, strength) {
  return nozzles.map(n => ({
    height: n.maxHeight * strength * 0.75,
    delay: 0,
    hold: 0.9 + strength * 1.1,       // mist has to hang to be worth having
  }));
}

export const FORMATIONS = {
  bloom, peacock, gate, wave, chase, comb, finale, curtain,
};

/**
 * Pick the shape for a moment.
 *
 * Chosen from what the music is doing rather than at random, and stable within
 * a passage — a formation that changed every bar would read as noise, and the
 * whole point is that the second chorus rhymes with the first so you can hear
 * that it IS the same.
 */
export function chooseFormation(cue, energy, phrase) {
  switch (cue.kind) {
    case 'drop':   return energy > 0.85 ? 'finale' : 'peacock';
    case 'phrase': return phrase % 2 === 0 ? 'peacock' : 'gate';
    case 'bar':    return energy > 0.62 ? 'wave' : 'bloom';
    case 'lift':   return 'peacock';
    case 'swell':  return 'curtain';
    case 'off':    return 'comb';
    case 'beat':   return energy > 0.7 ? 'chase' : 'bloom';
    default:       return 'bloom';
  }
}

/**
 * How height is spent against strength.
 *
 * Linear was wrong, and wrong in the direction that matters most. Cues carry a
 * floor so a quiet passage still has water in it, and strength is stretched
 * against the track's own range so a ballad fills the stage — both necessary,
 * and together they squeezed the whole show into a 3:1 band. Every moment came
 * out roughly the same size, so the loudest bar of the song looked like the
 * second verse and there was nothing left to spend on the climax.
 *
 * A curve fixes it without undoing either. Peaks stay at full height while
 * everything below is pushed further down, so the range opens to about 5:1 and
 * the song's biggest moment is unmistakably its tallest. This is the difference
 * between a fountain that is playing the song and one that is merely running.
 */
const HEIGHT_CURVE = 1.5;

/**
 * Apply a formation to a family.
 * @returns {Array<{nozzle, height, delay, hold}>}
 */
export function shape(name, nozzles, strength, rig, beat) {
  const fn = FORMATIONS[name] || FORMATIONS.bloom;
  // Timing is left linear on purpose: how a shape unfolds should not change
  // just because it happens to be a loud one.
  const s = Math.pow(clamp01(strength), HEIGHT_CURVE);
  const out = fn(nozzles, s, rig, beat || 0.5);
  for (let i = 0; i < out.length; i++) out[i].nozzle = nozzles[i];
  return out;
}
