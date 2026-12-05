/**
 * ballistics — how long water takes to get anywhere.
 *
 * This is the whole project's central constraint, and it is the reason a
 * fountain show is a SCHEDULER rather than a visualiser.
 *
 * A jet leaving a nozzle is a thrown object. To reach 10 m it has to leave at
 * about 14 m/s, and it takes ~1.43 s to get there. At 120 BPM that is nearly a
 * full bar. So a fountain that launches on the beat puts its water at the top
 * of the arc a bar LATE, and the whole show reads as lagging the music — which
 * is exactly what cheap fountain shows look like.
 *
 * Everything here exists so the show can fire EARLY by precisely the right
 * amount: you throw the ball before the person arrives, not when they do.
 *
 * Units are metres and seconds throughout. Nothing here knows about rendering.
 */

/** Earth. Deliberately real — invented gravity makes water look like cloth. */
export const G = 9.81;

/** Launch speed needed to reach a given apex height. */
export function speedForHeight(h) {
  return Math.sqrt(2 * G * Math.max(0, h));
}

/** Apex height reached by a given launch speed. */
export function heightForSpeed(v) {
  return (v * v) / (2 * G);
}

/**
 * Seconds from leaving the nozzle to the top of the arc.
 *
 * This is the number the scheduler subtracts from every musical moment.
 */
export function timeToApex(h) {
  return speedForHeight(h) / G;
}

/** Seconds from leaving the nozzle to falling back to nozzle height. */
export function flightTime(h) {
  return 2 * timeToApex(h);
}

/**
 * Position of a parcel of water launched at `v0` (m/s) along `dir`, after `t`
 * seconds. `dir` is a unit vector; gravity is applied to y only.
 *
 * Drag is deliberately omitted. Real droplets do decelerate, but a coherent jet
 * of water behaves close enough to a parabola over the first couple of seconds
 * that adding a drag term would change the arc less than it would change the
 * timing — and the timing is the thing this project cannot get wrong.
 */
export function positionAt(out, origin, dir, v0, t) {
  out.x = origin.x + dir.x * v0 * t;
  out.y = origin.y + dir.y * v0 * t - 0.5 * G * t * t;
  out.z = origin.z + dir.z * v0 * t;
  return out;
}

/**
 * How high a jet has to be launched so its apex lands on a beat that is
 * `lead` seconds away, or null when there is not enough time.
 *
 * Used the other way round from `timeToApex`: sometimes the schedule knows how
 * long it has and needs to know what will fit.
 */
export function heightForLead(lead) {
  if (!(lead > 0)) return 0;
  const v = lead * G;
  return heightForSpeed(v);
}

/**
 * A launch angle, in radians from vertical, that lands the water `reach`
 * metres away while still peaking at roughly `h`.
 *
 * Arcs that cross the stage — the woven X patterns in every real show — are
 * this, mirrored. Kept shallow: past about 40 degrees the water spends so long
 * travelling that the apex timing stops being controllable.
 */
export function tiltForReach(h, reach) {
  const t = timeToApex(h);
  const horizontal = reach / Math.max(0.001, 2 * t);   // m/s needed sideways
  const vertical = speedForHeight(h);
  return Math.atan2(horizontal, Math.max(0.001, vertical));
}

/**
 * ---------------------------------------------------------------------------
 * BENDING IT ON PURPOSE
 *
 * Everything above is real gravity, and real gravity chains height to timing:
 * a 26 m jet needs 2.3 s of lead whether the music has 2.3 s to give or not.
 * That constraint starts fighting the song — fast tracks lose their tall water
 * entirely, because there is never enough room before the next hit.
 *
 * So each jet gets its own gravity. The music chooses when the apex should land
 * and how big it should look, and these solve for the launch that does both.
 * The arc stays a clean parabola and still peaks exactly on the beat; it simply
 * falls a little faster or slower than a real one would.
 *
 * This is the one place the physics is deliberately not honest, and it buys the
 * thing that matters: the show can be as tall as the moment deserves and still
 * be locked to it.
 */

/** Launch speed and gravity that put the apex at `h` metres after `T` seconds. */
export function solveArc(h, T) {
  const t = Math.max(0.12, T);
  return { v0: (2 * h) / t, g: (2 * h) / (t * t) };
}

/**
 * How long a jet should hang, given how much room the music leaves.
 *
 * Long enough to read as a column rather than a spark, short enough that the
 * stage has cleared before the next hit lands on top of it.
 */
export function leadFor(beatPeriod, weight) {
  const musical = beatPeriod * (weight >= 1 ? 2 : weight >= 0.6 ? 1 : 0.5);
  return Math.max(0.34, Math.min(1.9, musical));
}
