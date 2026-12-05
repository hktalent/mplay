/**
 * Stage — a black lake at night, and the light on it.
 *
 * Two decisions carry most of the look.
 *
 * The background is genuinely black. Every reference show is shot at night
 * against nothing, and that is not an accident of photography: water lit from
 * below only reads as luminous if there is nothing else competing. Any ambient
 * light at all turns bright water grey.
 *
 * The reflection is not optional. In every one of those photographs the still
 * water doubles the entire show, and losing it costs about half the image. It
 * is done here by drawing the same droplets a second time, mirrored through
 * y = 0 and dimmed — which is exact, costs one more draw call, and cannot drift
 * out of step with the real jets because it IS the real jets.
 */

import * as THREE from 'three';
import { EffectComposer } from 'three/addons/postprocessing/EffectComposer.js';
import { RenderPass } from 'three/addons/postprocessing/RenderPass.js';
import { UnrealBloomPass } from 'three/addons/postprocessing/UnrealBloomPass.js';
import { ShaderPass } from 'three/addons/postprocessing/ShaderPass.js';

const GRADE = {
  uniforms: {
    tDiffuse: { value: null },
    uVignette: { value: 0.55 },
    uGrain: { value: 0.035 },
    uTime: { value: 0 },
    uExposure: { value: 0.86 },
  },
  vertexShader: `varying vec2 vUv; void main(){ vUv = uv;
    gl_Position = projectionMatrix * modelViewMatrix * vec4(position,1.0); }`,
  fragmentShader: /* glsl */`
    precision highp float;
    varying vec2 vUv;
    uniform sampler2D tDiffuse;
    uniform float uVignette, uGrain, uTime, uExposure;

    // ACES, so the brightest water rolls off instead of clipping to a flat
    // white disc — which is what makes cheap bloom look like a blown highlight.
    vec3 aces(vec3 x){
      x *= uExposure;
      return clamp((x*(2.51*x+0.03))/(x*(2.43*x+0.59)+0.14), 0.0, 1.0);
    }
    float hash(vec2 p){ return fract(sin(dot(p, vec2(127.1,311.7))) * 43758.5453); }

    void main(){
      vec3 c = texture2D(tDiffuse, vUv).rgb;
      c = aces(c);
      vec2 d = vUv - 0.5;
      c *= 1.0 - uVignette * dot(d, d) * 1.4;
      c += (hash(vUv * 1024.0 + uTime) - 0.5) * uGrain;
      gl_FragColor = vec4(c, 1.0);
    }`,
};

export class Stage {
  constructor(canvas) {
    this.canvas = canvas;
    this.renderer = new THREE.WebGLRenderer({
      canvas, antialias: false, alpha: false, powerPreference: 'high-performance',
      // Off by default: keeping the buffer costs performance on every frame,
      // and nothing in the show reads it back. ?capture=1 turns it on so a
      // frame can be saved to disk at full resolution — without it toBlob
      // hands back a cleared buffer, which is a solid black PNG every time.
      preserveDrawingBuffer: /[?&]capture=1/.test(location.search),
    });
    this.renderer.setClearColor(0x000000, 1);
    this.pixelRatio = Math.min(window.devicePixelRatio || 1, 2);
    this.renderer.setPixelRatio(this.pixelRatio);

    this.scene = new THREE.Scene();
    this.scene.background = new THREE.Color(0x000000);

    this.camera = new THREE.PerspectiveCamera(56, 1, 0.5, 500);
    // Front-on and LOW, the way these shows are always photographed. Low is the
    // whole trick: a shallow angle is what turns the pool into a mirror and
    // gives the tall jets something to tower over. Framed from further back and
    // higher up, the same rig read as a row of stubs at the bottom of a very
    // large black rectangle.
    // Framed on the reference: waterline just below the middle, so the
    // reflection owns the lower half of the picture the way it does in the
    // photograph. Low and wide, dead centre on the axis of symmetry.
    // Framed so the water and its reflection together fill the frame.
    //
    // Aimed high, the picture was a band of water across the middle with black
    // above it and the mirror cropped away; the reflection is half the image in
    // every reference photograph and it has to be in shot. Sitting just above
    // the surface and looking barely upward puts the tallest jet near the top
    // edge and its reflection near the bottom.
    this.camera.position.set(0, 7.0, 66);
    this.camera.lookAt(0, 10.5, -3);
    if (/[?&]embed=1/.test(location.search)) {
      this.camera.position.set(0, 8.5, 48);
      this.camera.lookAt(0, 13.0, -3);
    }

    this._buildWater();

    this.composer = new EffectComposer(this.renderer);
    this.composer.addPass(new RenderPass(this.scene, this.camera));
    // Strength down and threshold up from the first pass, which glowed so hard
    // that every jet dissolved into the same soft blob. In the reference shows
    // the glow surrounds a jet you can still see the edges of — the halo is the
    // effect, the column is the subject, and losing the column loses the shape.
    this.bloom = new UnrealBloomPass(new THREE.Vector2(1, 1), 0.30, 0.50, 0.70);
    this.composer.addPass(this.bloom);
    this.grade = new ShaderPass(GRADE);
    this.grade.renderToScreen = true;
    this.composer.addPass(this.grade);

    this.onResize = null;
    window.addEventListener('resize', () => this.resize());
    if (window.ResizeObserver) {
      this._ro = new ResizeObserver(() => this.resize());
      this._ro.observe(canvas);
    }
    this.resize();
  }

  /**
   * The pool. Almost black, very slightly blue, and just glossy enough that the
   * mirrored droplets look like they are sitting on something.
   */
  _buildWater() {
    const g = new THREE.PlaneGeometry(400, 400);
    // Depth-write off, or the pool hides the very reflection it is supposed to
    // be carrying: the mirrored droplets live below y = 0, and an opaque plane
    // at the water line was quietly occluding every one of them.
    const m = new THREE.MeshBasicMaterial({
      color: 0x00030a, depthWrite: false, transparent: true, opacity: 0.86,
    });
    const plane = new THREE.Mesh(g, m);
    plane.rotation.x = -Math.PI / 2;
    plane.position.y = -0.015;
    plane.renderOrder = -2;
    this.scene.add(plane);
    this.water = plane;
  }

  resize() {
    const w = this.canvas.clientWidth || window.innerWidth;
    const h = this.canvas.clientHeight || window.innerHeight;
    this.camera.aspect = w / h;
    this.camera.updateProjectionMatrix();
    this.renderer.setSize(w, h, false);
    this.composer.setSize(w, h);
    this.bloom.setSize(w, h);
    if (this.onResize) this.onResize(this.pixelRatio);
  }

  render(dt) {
    this.grade.uniforms.uTime.value += dt;
    this.composer.render();
  }
}
