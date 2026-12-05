/**
 * Jets — every droplet in the air, drawn in one pass.
 *
 * A show fires constantly, and each launch is thousands of droplets that then
 * follow a parabola for two or three seconds. Stepping all of that on the CPU
 * would spend the frame budget on arithmetic the GPU can do for free.
 *
 * So a droplet is written ONCE, at launch, with everything needed to know where
 * it will ever be: where it started, which way it went, how fast, and when. The
 * vertex shader evaluates the same ballistics the scheduler used —
 *
 *     p = origin + dir * v0 * t  -  ½ g t² ŷ
 *
 * — so what you see is guaranteed to agree with what was scheduled. There is no
 * second simulation to drift out of step with the first.
 *
 * The pool is a ring. Old droplets are overwritten rather than removed, which
 * means the cost is fixed no matter how busy the show gets: a finale cannot
 * stall the frame, it just recycles faster.
 */

import * as THREE from 'three';
import { G } from './ballistics.js';

const VERT = /* glsl */`
  attribute vec3  aOrigin;
  attribute vec3  aDir;
  attribute float aV0;
  attribute float aT0;
  attribute float aLife;
  attribute vec3  aTint;
  attribute float aSeed;
  attribute float aGrav;   // this droplet's own gravity — see ballistics.js

  uniform float uTime;
  uniform float uSize;
  uniform float uPixelRatio;
  uniform float uDim;      // 1 for the real jets, less for their reflection

  varying vec3  vTint;
  varying float vFade;
  varying float vSeed;

  void main() {
    float t = uTime - aT0;
    // Not launched yet, or long since fallen: park it far away rather than
    // branching, so every vertex costs the same.
    if (t < 0.0 || t > aLife) {
      gl_Position = vec4(2.0, 2.0, 2.0, 1.0);
      gl_PointSize = 0.0;
      vFade = 0.0;
      return;
    }

    vec3 p = aOrigin + aDir * aV0 * t;
    p.y -= 0.5 * aGrav * t * t;

    // A droplet that has fallen below the pool has hit the water.
    if (p.y < 0.0) {
      gl_Position = vec4(2.0, 2.0, 2.0, 1.0);
      gl_PointSize = 0.0;
      vFade = 0.0;
      return;
    }

    float age = t / aLife;
    // Bright on the way up, thinning as it falls — water breaks into finer
    // droplets the longer it has been in the air, and finer water catches more
    // light and holds less of it.
    vFade = smoothstep(0.0, 0.06, age) * (1.0 - smoothstep(0.55, 1.0, age)) * uDim;
    vTint = aTint;
    vSeed = aSeed;

    vec4 mv = modelViewMatrix * vec4(p, 1.0);
    gl_Position = projectionMatrix * mv;
    gl_PointSize = uSize * uPixelRatio * (1.0 + aSeed * 0.6) / max(0.5, -mv.z) * 40.0;
  }
`;

const FRAG = /* glsl */`
  precision highp float;
  varying vec3  vTint;
  varying float vFade;
  varying float vSeed;

  void main() {
    if (vFade <= 0.0) discard;
    vec2 d = gl_PointCoord - 0.5;
    float r = dot(d, d);
    if (r > 0.25) discard;
    // Soft core, no hard edge — a droplet is a point of light, not a disc.
    float a = (1.0 - r * 4.0);
    a *= a;
    gl_FragColor = vec4(vTint * (0.55 + vSeed * 0.45), a * vFade);
  }
`;

export class Jets {
  /** @param {number} capacity droplets held in flight at once */
  constructor(scene, capacity = 60000) {
    this.capacity = capacity;
    this.cursor = 0;
    this.launched = 0;

    const g = new THREE.BufferGeometry();
    const f = (n) => new THREE.BufferAttribute(new Float32Array(capacity * n), n);
    this.aPos = f(3);                        // unused by the shader; keeps three happy
    g.setAttribute('position', this.aPos);
    g.setAttribute('aOrigin', (this.aOrigin = f(3)));
    g.setAttribute('aDir', (this.aDir = f(3)));
    g.setAttribute('aV0', (this.aV0 = f(1)));
    g.setAttribute('aT0', (this.aT0 = f(1)));
    g.setAttribute('aLife', (this.aLife = f(1)));
    g.setAttribute('aTint', (this.aTint = f(3)));
    g.setAttribute('aSeed', (this.aSeed = f(1)));
    g.setAttribute('aGrav', (this.aGrav = f(1)));
    // Everything starts already expired.
    this.aLife.array.fill(-1);
    g.boundingSphere = new THREE.Sphere(new THREE.Vector3(0, 8, 0), 90);

    this.material = new THREE.ShaderMaterial({
      vertexShader: VERT,
      fragmentShader: FRAG,
      uniforms: {
        uTime: { value: 0 },
        uSize: { value: 1.5 },
        uPixelRatio: { value: 1 },
        uDim: { value: 1.0 },
      },
      transparent: true,
      depthWrite: false,
      blending: THREE.AdditiveBlending,
    });

    this.points = new THREE.Points(g, this.material);
    this.points.frustumCulled = false;
    scene.add(this.points);
    this._dirty = false;
  }

  setPixelRatio(pr) { this.material.uniforms.uPixelRatio.value = pr; }
  setSize(s) { this.material.uniforms.uSize.value = s; }

  /**
   * Open a valve.
   *
   * A launch is a burst of droplets sharing an origin and a moment, spread in
   * speed and direction so the jet has a body rather than being a line. The
   * spread in speed is what gives a real jet its plume: the fastest water is
   * still climbing while the slowest is already falling.
   */
  /**
   * Open a valve for a LENGTH OF TIME.
   *
   * The first version emitted every droplet at one instant, which is a spark,
   * not a fountain — the reference shows are full of continuous columns, and a
   * column only exists because the valve stays open while the earliest water is
   * already high and the newest is still at the nozzle. Spreading the launch
   * times across `hold` is the whole difference between a puff and a jet.
   *
   * @param {number} v0    launch speed
   * @param {number} grav  this jet's own gravity, so height and timing can be
   *                       chosen independently
   * @param {number} at    when the FIRST droplet leaves
   * @param {number} hold  how long the valve stays open
   */
  launch(nozzle, height, v0, dir, at, tint, count, spread, grav, hold) {
    const n = count | 0;
    const gg = grav || G;
    const open = hold || 0;
    const life = 2 * (v0 / gg) + 0.5 + open;
    for (let i = 0; i < n; i++) {
      const k = this.cursor;
      this.cursor = (this.cursor + 1) % this.capacity;
      const i3 = k * 3;

      // A little scatter at the mouth, so the jet has a source rather than a point
      const rx = (Math.random() - 0.5) * 0.07;
      const rz = (Math.random() - 0.5) * 0.07;
      this.aOrigin.array[i3] = nozzle.x + rx;
      this.aOrigin.array[i3 + 1] = nozzle.y + 0.05;
      this.aOrigin.array[i3 + 2] = nozzle.z + rz;

      const s = spread || 0.05;
      const dx = dir.x + (Math.random() - 0.5) * s;
      const dy = dir.y + (Math.random() - 0.5) * s * 0.25;
      const dz = dir.z + (Math.random() - 0.5) * s;
      const inv = 1 / Math.hypot(dx, dy, dz);
      this.aDir.array[i3] = dx * inv;
      this.aDir.array[i3 + 1] = dy * inv;
      this.aDir.array[i3 + 2] = dz * inv;

      this.aTint.array[i3] = tint.r;
      this.aTint.array[i3 + 1] = tint.g;
      this.aTint.array[i3 + 2] = tint.b;

      // The plume: most droplets near full speed, a tail of slower ones.
      const slow = Math.pow(Math.random(), 2.2) * 0.30;
      this.aV0.array[k] = v0 * (1 - slow);
      // Emitted across the time the valve is open, so the jet is a continuous
      // stream rather than a single shell. The rise is front-loaded so the
      // column establishes fast and then feeds, which is how a real valve
      // behaves and what stops the base looking hollow.
      this.aT0.array[k] = at + open * Math.pow(i / Math.max(1, n - 1), 0.75);
      this.aLife.array[k] = life;
      this.aSeed.array[k] = Math.random();
      this.aGrav.array[k] = gg;
    }
    this.launched += n;
    this._dirty = true;
  }

  update(showTime) {
    this.material.uniforms.uTime.value = showTime;
    if (!this._dirty) return;
    // One upload per frame however many valves opened in it.
    for (const a of [this.aOrigin, this.aDir, this.aV0, this.aT0, this.aLife,
                     this.aTint, this.aSeed, this.aGrav]) a.needsUpdate = true;
    this._dirty = false;
  }

  clear() {
    this.aLife.array.fill(-1);
    this.aLife.needsUpdate = true;
    this.cursor = 0;
  }
}
