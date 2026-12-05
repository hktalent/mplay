/**
 * Rig — the stage. Fixed, symmetric, and the same every night.
 *
 * A real fountain in a real park does not rearrange itself between songs, and
 * that is precisely why you can read what it is doing tonight: you already know
 * the shape, so the only new information is the choreography. A layout that
 * changed per song would make every show its own unlearnable language.
 *
 * ---------------------------------------------------------------------------
 * SYMMETRY IS THE GRAMMAR
 *
 * Every real show is mirrored about its centre line — that is what makes water
 * read as architecture rather than as spray. So nozzles are declared for the
 * right-hand side only and mirrored, and every mirrored pair shares an id. A
 * formation addresses PAIRS, which makes symmetry the default and asymmetry a
 * deliberate act rather than an accident of authoring.
 *
 * ---------------------------------------------------------------------------
 * GROUPS ARE THE POINT
 *
 * Each nozzle belongs to an instrument family, and each family owns real estate
 * you can point at. When the bass drops out of the second verse a whole region
 * of the fountain goes quiet; when the strings enter under the last chorus the
 * wings wake up. That is the difference between decoration and hearing more
 * than you did before — and it is the one thing a single water surface cannot
 * do, because a surface sums everything into one shape.
 *
 * ---------------------------------------------------------------------------
 * HEIGHT IS MUSICAL HIERARCHY, AND PHYSICS DECIDED THAT
 *
 * A 10 m jet takes 1.43 s to reach its apex — at 174 BPM that is 4.1 beats of
 * lead. Tall water therefore cannot mark individual beats on fast music; there
 * is not enough time between them. So the tall nozzles mark structure (bars,
 * drops, entrances) and the short ones mark the pulse. This was not a taste
 * decision; it fell out of the ballistics and the rig is built around it.
 */

/** Instrument families. Each owns a region, and the regions do not overlap. */
export const GROUP = {
  KICK: 'kick',        // the pulse, front and low — short flight, lands on time
  PERC: 'perc',        // hats and snare, outer front
  BASS: 'bass',        // wide and low, inner
  VOICE: 'voice',      // the centre column, tallest, most reserved
  HARMONY: 'harmony',  // the wings, arcs that cross
  AIR: 'air',          // mist and the water screen
};

/** What a nozzle can physically do. */
export const NOZZLE = {
  JET: 'jet',          // straight up; height is the whole vocabulary
  SWING: 'swing',      // aims across the stage — the woven X patterns
  FAN: 'fan',          // a flat sheet, builds the peacock tail
  CANNON: 'cannon',    // one hard shot, centre, reserved for the biggest moment
  MIST: 'mist',        // atomised; this is what catches the light and glows
  FLAME: 'flame',      // fire, on accents only
};

/**
 * The right-hand half of the rig, in metres, centre line at x = 0.
 * `z` is depth: positive is toward the viewer.
 *
 * Layered deliberately — a dense low front row, arcs crossing in the middle,
 * tall jets at the back — because that is what gives the reference shows their
 * sense of a foreground and a distance, and because it lets a family own DEPTH
 * as well as left-and-right.
 */
/**
 * ---------------------------------------------------------------------------
 * SCALE
 *
 * The first version of this rig topped out around 17 m and typically ran at 3,
 * and against a camera 38 m back that produced a row of glowing shuttles along
 * the bottom of the frame with two thirds of the picture empty. It was in time
 * and it was correctly coloured and it did not look like a fountain, because
 * the thing that makes a real one overwhelming is that the water goes far
 * higher than anything near it.
 *
 * So the hierarchy is now steep on purpose: the pulse stays low and busy in the
 * foreground, the structure climbs behind it, and the centre column is allowed
 * to be genuinely tall. Height is the rig's loudest instrument and it was being
 * whispered.
 *
 * The profile across the stage matters as much as the peak. The front row is
 * the widest family and by far the most-fired, so when it was a flat row of 7 m
 * jets under a 36 m centre, almost everything on screen at any moment was short
 * — a thin band of water with one spike behind it. Every family now falls away
 * from the centre at its own rate, so the rig is a single graduated arch and
 * the silhouette holds even when only one family is playing.
 *
 * The width matters just as much and was easier to get wrong. Pushed to 55 m
 * tall on a 34 m span, the rig read as a single spike: the centre column threw
 * so much light that the tonemapper crushed the entire front row to black, and
 * a stage full of water looked like one jet. Every fountain worth looking at is
 * far wider than it is tall, so the span is now roughly twice the height and
 * the tallest jets have come down to meet it.
 */
const HALF = [];

/** The arch profile of each family, so lean can be derived from height. */
const FRONT_H = (i) => 19.0 - i * 1.05 + (i % 3) * 1.6;
const BASS_H  = (i) => 23.0 - i * 1.2;
const WING_H  = (i) => 24.0 - i * 1.6;
const VOICE_H = (i) => 30.0 - i * 5.0;

// --- front row: the pulse. Short, so its flight time fits between beats. ----
for (let i = 0; i < 11; i++) {
  HALF.push({
    x: 2.2 + i * 2.60, z: 7.0, type: NOZZLE.JET,
    group: i % 3 === 0 ? GROUP.KICK : GROUP.PERC,
    // Height falls off with distance from the centre, so the family that
    // fires most often is itself an arch rather than a flat row.
    maxHeight: FRONT_H(i),
    // Lean is a FRACTION OF HEIGHT, never a fixed distance.
    //
    // Fixed reaches grew outward while the heights shrank, so the outermost
    // jets were throwing 8.5 m sideways while standing 9.5 m tall — a 45-degree
    // lob. Mirrored and reflected, each one closed into a full oval, and the
    // stage turned into a row of wire loops: a Lissajous figure, not water.
    // Tied to its own height, every jet leans by the same angle whatever size
    // the moment made it, and the row braids instead of looping.
    reach: FRONT_H(i) * 0.22,
    order: i,                       // position along the line, for travelling waves
  });
}

// --- inner run: bass. Wide, low, unhurried. --------------------------------
for (let i = 0; i < 7; i++) {
  HALF.push({
    x: 3.2 + i * 3.6, z: 2.5, type: NOZZLE.JET, group: GROUP.BASS,
    maxHeight: BASS_H(i), reach: BASS_H(i) * 0.20, order: i,
  });
}

// --- the wings: harmony. Arcs that lean in and cross the centre. -----------
for (let i = 0; i < 5; i++) {
  HALF.push({
    x: 12.0 + i * 4.2, z: -2.0, type: NOZZLE.SWING, group: GROUP.HARMONY,
    maxHeight: WING_H(i), reach: WING_H(i) * 0.46, order: i,
  });
}

// --- fans: the peacock tail, graduated outward -----------------------------
for (let i = 0; i < 4; i++) {
  HALF.push({
    x: 4.0 + i * 5.0, z: -5.0, type: NOZZLE.FAN, group: GROUP.HARMONY,
    maxHeight: 21.0 - i * 1.8, order: i,
  });
}

// --- the centre column: the singer. Tallest, and used most sparingly. ------
// Declared at x > 0 and mirrored like everything else, so the voice reads as a
// pair opening around the centre line rather than as one lonely spike.
for (let i = 0; i < 3; i++) {
  HALF.push({
    x: 1.2 + i * 2.2, z: -8.0, type: NOZZLE.JET, group: GROUP.VOICE,
    maxHeight: VOICE_H(i), reach: VOICE_H(i) * -0.07, order: i,
  });
}

// --- mist bar: the water screen, and the haze everything else glows through -
for (let i = 0; i < 6; i++) {
  HALF.push({
    x: 1.0 + i * 3.4, z: 4.4, type: NOZZLE.MIST, group: GROUP.AIR,
    maxHeight: 7.0, order: i,
  });
}

// --- flame pots: accents only ----------------------------------------------
for (let i = 0; i < 2; i++) {
  HALF.push({
    x: 8.0 + i * 9.5, z: 5.6, type: NOZZLE.FLAME, group: GROUP.AIR,
    maxHeight: 3.0, order: i,
  });
}

/**
 * Build the full rig by mirroring. The centre cannon is the one nozzle that
 * exists alone, because it IS the centre line.
 */
function build() {
  const nozzles = [];
  let pairId = 0;

  nozzles.push({
    id: nozzles.length, pair: -1, side: 0,
    x: 0, y: 0, z: -6.0,
    type: NOZZLE.CANNON, group: GROUP.VOICE,
    maxHeight: 36, reach: 0, order: 0,
  });

  for (const n of HALF) {
    const id = pairId++;
    for (const side of [1, -1]) {
      nozzles.push({
        id: nozzles.length,
        pair: id,
        side,                                   // +1 right, -1 left, 0 centre
        x: n.x * side, y: 0, z: n.z,
        type: n.type, group: n.group,
        maxHeight: n.maxHeight,
        reach: (n.reach || 0) * side,           // arcs lean toward the middle
        order: n.order,
      });
    }
  }
  return nozzles;
}

export class Rig {
  constructor() {
    this.nozzles = build();
    this.width = this.nozzles.reduce((m, n) => Math.max(m, Math.abs(n.x)), 0);
    this.depth = this.nozzles.reduce((m, n) => Math.max(m, Math.abs(n.z)), 0);

    /** Nozzle indices per family, so a formation can address "the bass". */
    this.byGroup = {};
    for (const g of Object.values(GROUP)) {
      this.byGroup[g] = this.nozzles.filter(n => n.group === g).map(n => n.id);
    }
    /** Pairs, so symmetry is the easy thing to write. */
    this.pairs = {};
    for (const n of this.nozzles) {
      if (n.pair < 0) continue;
      (this.pairs[n.pair] || (this.pairs[n.pair] = [])).push(n.id);
    }
  }

  get count() { return this.nozzles.length; }

  /** 0 at the centre line, 1 at the far edge — drives the colour gradient. */
  spanOf(n) { return Math.abs(n.x) / Math.max(0.001, this.width); }
}
