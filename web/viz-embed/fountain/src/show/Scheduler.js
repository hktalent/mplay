/**
 * Scheduler — fires water early so it arrives on time.
 *
 * This is the piece the whole project rests on. Water is slow: a 10 m jet takes
 * 1.43 s to reach its apex, which at 174 BPM is more than a bar. A fountain
 * that launches on the beat therefore peaks a bar late and reads as lagging the
 * music, no matter how good everything else is.
 *
 * So nothing here reacts. A cue says "be at the top of your arc at 1:18.400",
 * and the scheduler works backwards through the ballistics to decide when to
 * open the valve — which for a tall jet may be two bars earlier.
 *
 * That is only possible because the track is read before a note is played. It
 * is also why this cannot work honestly on a live input: there is no future to
 * read, so live has to use short jets whose flight fits inside a beat, and it
 * will always be the weaker mode.
 */

import { solveArc, leadFor } from '../rig/ballistics.js';
import { shape, chooseFormation } from './Formations.js';

/**
 * How long a valve stays open, as a fraction of the climb to the apex.
 *
 * This is the difference between a fountain and a firework, and it was the
 * single biggest thing wrong with the picture. A formation asked for a hold in
 * absolute seconds — around 0.2 s — while the climb took 0.5 to 1.9 s, so what
 * actually left the nozzle was a SHORT SLUG of water that then flew up on its
 * own: on screen, a row of little glowing darts crossing a black stage, which
 * is what tracer fire looks like and not what water looks like.
 *
 * A real jet is open for the whole climb, so at the top of the arc the water
 * makes one unbroken column from the nozzle to the apex. Anything less than the
 * full climb and the slug DETACHES: the tail passes the nozzle while the head
 * is still rising, and what is left hanging in the air is a bright crescent
 * with a gap beneath it. A stage full of those looks like confetti, and it is
 * the second thing that made this read as fireworks rather than water.
 *
 * So nothing holds for less than its climb. The pulse holds for exactly its
 * climb and the structural moments hold past it, which is what lets a phrase
 * stand as a column while the beat underneath it still reads as separate hits.
 */
const HOLD_OF_CLIMB = { beat: 1.0, off: 0.88, swell: 1.15 };
const HOLD_DEFAULT = 1.35;

export class Scheduler {
  /**
   * @param {Rig} rig
   * @param {(cue, nozzle, height, at) => void} launch  called when a valve opens
   */
  constructor(rig, launch) {
    this.rig = rig;
    this.launch = launch;
    this.reset();
  }

  reset() {
    this.cues = [];        // sorted by fireAt
    this._next = 0;        // index of the first cue not yet fired
    this.time = -1;
    this.fired = 0;
    this.missed = 0;       // cues whose fire time had already passed when loaded
  }

  /**
   * Load a score.
   *
   * Each cue is { at, group, kind, strength } where `at` is when the water
   * should be at the TOP of its arc — never when the valve opens. A cue is
   * expanded through a FORMATION, which decides what the family does across the
   * rig: how tall each nozzle goes, how the shape unfolds in time, and how long
   * each valve holds open.
   */
  setScore(cues, beatPeriod) {
    this.reset();
    this.beat = beatPeriod || 0.5;
    const out = [];
    let phrase = 0;

    for (const cue of cues) {
      const ids = this.rig.byGroup[cue.group] || [];
      if (!ids.length) continue;
      if (cue.kind === 'phrase') phrase++;

      const strength = cue.strength == null ? 1 : cue.strength;
      const name = cue.formation || chooseFormation(cue, strength, phrase);
      const parts = shape(name, ids.map(i => this.rig.nozzles[i]),
                          strength, this.rig, this.beat);

      // How much room the MUSIC wants to give this. Height no longer dictates
      // it — each jet carries its own gravity instead — so a tall moment on a
      // fast track stays tall rather than being cut down to fit the lead.
      const lead = leadFor(this.beat, strength);

      for (const part of parts) {
        if (part.height < 0.2) continue;
        const apexAt = cue.at + part.delay;
        let L = lead;
        let fireAt = apexAt - L;
        if (fireAt < 0) { L = Math.max(0.12, apexAt); fireAt = apexAt - L; }

        const arc = solveArc(part.height, L);
        // The formation's own hold is a floor, not the answer: a curtain that
        // asked to hang for a second still hangs for a second.
        const frac = HOLD_OF_CLIMB[cue.kind] != null
          ? HOLD_OF_CLIMB[cue.kind] : HOLD_DEFAULT;
        const hold = Math.max(part.hold, L * frac);
        out.push({
          fireAt, apexAt,
          nozzle: part.nozzle.id,
          height: part.height,
          v0: arc.v0,
          grav: arc.g,
          hold,
          kind: cue.kind,
          formation: name,
          strength,
          cue,
        });
      }
    }
    out.sort((a, b) => a.fireAt - b.fireAt);
    this.cues = out;
    return out.length;
  }

  /**
   * Advance to `t` (seconds into the track) and open every valve now due.
   *
   * Seeking backwards rewinds the cue pointer; seeking forwards skips what was
   * missed rather than firing a burst of stale cues all at once, which would
   * empty the whole rig into the air the moment someone drags the scrubber.
   */
  update(t) {
    // A SEEK is a discontinuity in the song's clock; a slow frame is not.
    //
    // These were originally told apart by asking whether each individual cue
    // was late, which quietly threw away music: a browser tab that drops to a
    // few frames a second advances the clock in visible steps, every cue inside
    // a step looks late, and the show empties out for no reason. Measured on a
    // real track that was 197 discarded cues against 21 fired.
    //
    // The jump itself is the signal. Anything under a second is the machine
    // struggling and the water should still be fired — slightly late water is
    // vastly better than no water. Anything more is somebody dragging the
    // scrubber, and firing the intervening minutes at once would empty the
    // entire rig into the air.
    const jumped = this.time >= 0 && (t < this.time || t - this.time > 1.0);
    if (t < this.time) this._rewindTo(t);
    this.time = t;

    while (this._next < this.cues.length && this.cues[this._next].fireAt <= t) {
      const c = this.cues[this._next++];
      if (jumped && t - c.fireAt > 0.35) { this.missed++; continue; }
      // Fire at the cue's own time, not at `now`, so the shader places the
      // droplets exactly where they would have been had the frame arrived on
      // time. A late frame costs smoothness, never sync.
      this.launch(c, this.rig.nozzles[c.nozzle], c.height, c.fireAt);
      this.fired++;
    }
  }

  _rewindTo(t) {
    let i = 0;
    while (i < this.cues.length && this.cues[i].fireAt < t) i++;
    this._next = i;
  }

  /** For the diagnostics overlay: what is about to happen. */
  upcoming(t, within = 4) {
    const out = [];
    for (let i = this._next; i < this.cues.length; i++) {
      if (this.cues[i].fireAt > t + within) break;
      out.push(this.cues[i]);
    }
    return out;
  }
}
