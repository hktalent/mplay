/**
 * Streams — a jet as a continuous body of water, not a cloud of dots.
 *
 * ---------------------------------------------------------------------------
 * WHY THIS REPLACED THE PARTICLE VERSION
 *
 * The first renderer drew every launch as a burst of points. It was cheap, it
 * was physically honest, and it could never have looked right: a real jet is a
 * CONTINUOUS stream, and separate dots read as spray or as a dotted line no
 * matter how many of them there are or how hard they glow. Comparing it with
 * the reference photographs, the difference was not brightness or density — it
 * was that those jets are solid objects with edges and these were not.
 *
 * So each jet is now a ribbon: a strip of quads following its own parabola,
 * always turned to face the camera, bright in the middle and soft at the sides.
 * Points are still used, but only for what points are actually good at — the
 * spray coming off the top and the haze at the base.
 *
 * ---------------------------------------------------------------------------
 * HOW THE RIBBON KNOWS ITS SHAPE
 *
 * A jet is a valve that opens at t0 and stays open for `hold`. At any moment,
 * the water in the air is everything emitted between t0 and now — so the strip
 * runs from the newest water (still at the nozzle) to the oldest (highest up).
 *
 * Segment s in [0,1] maps to a parcel that has been flying for
 *
 *     flight = (now - t0) - s * emitted        emitted = clamp(now - t0, 0, hold)
 *
 * and sits at the same parabola the scheduler solved. Once the valve closes,
 * `emitted` stops growing and the whole slug rises and falls together, which is
 * exactly how a pulse of water behaves and why a fountain looks like it is
 * throwing objects rather than streaming continuously.
 *
 * Everything is evaluated in the vertex shader from the same ballistics the
 * scheduler used, so the picture cannot disagree with the schedule.
 */

import * as THREE from 'three';
import { G } from './ballistics.js';

const SEGMENTS = 26;                 // cross-sections along one jet
const VERTS_PER_JET = (SEGMENTS + 1) * 2;

const VERT = /* glsl */`
  attribute float aSeg;      // 0 = oldest water (top)  ..  1 = at the nozzle
  attribute float aSide;     // -1 / +1 across the ribbon
  attribute vec3  aOrigin;
  attribute vec3  aDir;
  attribute float aV0;
  attribute float aGrav;
  attribute float aT0;
  attribute float aHold;
  attribute float aWidth;
  attribute vec3  aTint;

  uniform float uTime;
  uniform float uDim;

  varying vec3  vTint;
  varying float vAlpha;
  varying float vAcross;

  void main() {
    float age = uTime - aT0;
    float emitted = clamp(age, 0.0, aHold);
    float flight = age - aSeg * emitted;

    // Before it opened, or this parcel has not left yet.
    if (age < 0.0 || flight < 0.0) {
      gl_Position = vec4(2.0, 2.0, 2.0, 1.0); vAlpha = 0.0; return;
    }

    vec3 p = aOrigin + aDir * aV0 * flight;
    p.y -= 0.5 * aGrav * flight * flight;
    if (p.y < -0.6) { gl_Position = vec4(2.0,2.0,2.0,1.0); vAlpha = 0.0; return; }

    // Velocity along the arc, so the ribbon can be laid across it.
    vec3 vel = aDir * aV0;
    vel.y -= aGrav * flight;

    // Billboard: across = travel x (toward camera).
    vec3 toCam = normalize(cameraPosition - p);
    vec3 across = normalize(cross(normalize(vel), toCam));

    // A jet leaves narrow and coherent and broadens as it breaks up, so width
    // grows with how long this parcel has been in the air.
    float grow = 1.0 + flight * 0.85;

    // The two ends of the slug have to be soft or the jet reads as a capsule.
    //
    // The taper used to key off absolute flight time, which meant a short jet
    // never reached the part of the curve that fades: the oldest water was
    // still at full width and full alpha, so every jet ended in a flat bright
    // bar with a hard edge, and the whole rig looked like rows of pills rather
    // than water. Keying it to POSITION ALONG THE SLUG instead makes the head
    // break up and the tail thin out at every size.
    float head = smoothstep(0.0, 0.30, aSeg);        // 0 at the oldest water
    float tail = smoothstep(0.0, 0.10, 1.0 - aSeg);  // 0 at the nozzle
    float w = aWidth * grow * (0.30 + head * 0.70);

    p += across * aSide * w;

    // Past the apex the jet stops being a jet.
    //
    // A stream is coherent on the way up and disintegrates at the top; what
    // comes down is droplets. Drawn as a solid ribbon the whole way, a leaning
    // jet's rise and fall sat side by side and closed into a bright hairpin
    // loop, and a stage of those looked like neon tubing. Fading the ribbon out
    // through the apex hands the descent over to the point spray, which is what
    // falling water actually is — and it is why the points exist at all.
    // The break-up starts just BEFORE the top, not at it. Fading only from the
    // apex still left about a twentieth of the ribbon on the way down, and
    // additive blending under bloom turns a twentieth into a visible line: the
    // rise and the fall closed into a thin bright loop, and the reflection
    // closed it again underneath. Water does not draw ellipses.
    float apexT = max(0.001, aV0 * max(aDir.y, 0.05) / aGrav);
    float past = clamp((flight - apexT * 0.80) / (apexT * 0.55), 0.0, 1.0);

    // Broken water is wider and dimmer than the column it came from. Kept
    // modest: widening hard while the ribbon was still bright flared the top of
    // every jet into a little bracket, which reads as a fitting rather than as
    // water leaving one.
    p += across * aSide * w * past * 0.9;

    vAlpha = uDim * (1.0 - past) * (1.0 - past * 0.6);
    vAlpha *= smoothstep(0.0, 0.05, flight) * head * (0.35 + tail * 0.65);
    vTint = aTint;
    vAcross = aSide;

    gl_Position = projectionMatrix * modelViewMatrix * vec4(p, 1.0);
  }
`;

const FRAG = /* glsl */`
  precision highp float;
  varying vec3  vTint;
  varying float vAlpha;
  varying float vAcross;

  void main() {
    if (vAlpha <= 0.001) discard;
    // Bright core, soft shoulders: this is what makes a stream read as a lit
    // body of water rather than as a flat coloured band.
    float edge = 1.0 - abs(vAcross);
    float core = pow(edge, 0.55);
    vec3 c = vTint * (0.55 + core * 1.9);
    // The hot centre line keeps most of the jet's own colour. Pure white here
    // was a third contributor to the bleaching — additive blending, bloom, and
    // this — and together they made every song's tall water the same white.
    c += mix(vTint, vec3(1.0), 0.5) * pow(edge, 9.0) * 0.26;
    gl_FragColor = vec4(c, vAlpha * (0.25 + core * 0.9));
  }
`;

export class Streams {
  constructor(scene, maxJets = 420) {
    this.max = maxJets;
    this.cursor = 0;
    this.launched = 0;

    const n = maxJets * VERTS_PER_JET;
    const g = new THREE.BufferGeometry();
    const f = (size) => new THREE.BufferAttribute(new Float32Array(n * size), size);

    const seg = f(1), side = f(1);
    for (let j = 0; j < maxJets; j++) {
      for (let s = 0; s <= SEGMENTS; s++) {
        for (let k = 0; k < 2; k++) {
          const v = j * VERTS_PER_JET + s * 2 + k;
          seg.array[v] = s / SEGMENTS;
          side.array[v] = k === 0 ? -1 : 1;
        }
      }
    }
    g.setAttribute('position', f(3));           // unused; three wants it
    g.setAttribute('aSeg', seg);
    g.setAttribute('aSide', side);
    g.setAttribute('aOrigin', (this.aOrigin = f(3)));
    g.setAttribute('aDir', (this.aDir = f(3)));
    g.setAttribute('aV0', (this.aV0 = f(1)));
    g.setAttribute('aGrav', (this.aGrav = f(1)));
    g.setAttribute('aT0', (this.aT0 = f(1)));
    g.setAttribute('aHold', (this.aHold = f(1)));
    g.setAttribute('aWidth', (this.aWidth = f(1)));
    g.setAttribute('aTint', (this.aTint = f(3)));
    this.aT0.array.fill(-1e6);                  // everything starts long expired

    const idx = [];
    for (let j = 0; j < maxJets; j++) {
      const base = j * VERTS_PER_JET;
      for (let s = 0; s < SEGMENTS; s++) {
        const a = base + s * 2;
        idx.push(a, a + 1, a + 2, a + 1, a + 3, a + 2);
      }
    }
    g.setIndex(idx);
    g.boundingSphere = new THREE.Sphere(new THREE.Vector3(0, 10, 0), 140);

    this.material = new THREE.ShaderMaterial({
      vertexShader: VERT, fragmentShader: FRAG,
      uniforms: { uTime: { value: 0 }, uDim: { value: 1 } },
      transparent: true, depthWrite: false, side: THREE.DoubleSide,
      blending: THREE.AdditiveBlending,
    });

    this.mesh = new THREE.Mesh(g, this.material);
    this.mesh.frustumCulled = false;
    scene.add(this.mesh);
    this._dirty = false;
  }

  /** Open a valve. One ribbon per launch. */
  launch(nozzle, v0, dir, grav, at, hold, tint, width) {
    const j = this.cursor;
    this.cursor = (this.cursor + 1) % this.max;
    const base = j * VERTS_PER_JET;

    for (let v = base; v < base + VERTS_PER_JET; v++) {
      const v3 = v * 3;
      this.aOrigin.array[v3] = nozzle.x;
      this.aOrigin.array[v3 + 1] = nozzle.y + 0.05;
      this.aOrigin.array[v3 + 2] = nozzle.z;
      this.aDir.array[v3] = dir.x;
      this.aDir.array[v3 + 1] = dir.y;
      this.aDir.array[v3 + 2] = dir.z;
      this.aTint.array[v3] = tint.r;
      this.aTint.array[v3 + 1] = tint.g;
      this.aTint.array[v3 + 2] = tint.b;
      this.aV0.array[v] = v0;
      this.aGrav.array[v] = grav || G;
      this.aT0.array[v] = at;
      this.aHold.array[v] = hold;
      this.aWidth.array[v] = width;
    }
    this.launched++;
    this._dirty = true;
  }

  update(showTime) {
    this.material.uniforms.uTime.value = showTime;
    if (!this._dirty) return;
    for (const a of [this.aOrigin, this.aDir, this.aV0, this.aGrav,
                     this.aT0, this.aHold, this.aWidth, this.aTint]) a.needsUpdate = true;
    this._dirty = false;
  }

  clear() {
    this.aT0.array.fill(-1e6);
    this.aT0.needsUpdate = true;
    this.cursor = 0;
  }
}

export { VERTS_PER_JET, SEGMENTS };
