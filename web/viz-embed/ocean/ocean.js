/* mplay · Three.js 海洋频谱海浪
 * 海面是自定义多频波形着色器；频谱能量与 8 段频带直接驱动浪高、浪速和浪尖泡沫，
 * 不再生成任何箱子。 */
(function () {
  'use strict';
  const canvas = document.getElementById('ocean');
  const renderer = new THREE.WebGLRenderer({ canvas: canvas, antialias: true, alpha: false });
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
  renderer.setSize(window.innerWidth, window.innerHeight);
  if (renderer.outputEncoding !== undefined) renderer.outputEncoding = THREE.sRGBEncoding;
  renderer.toneMapping = THREE.ACESFilmicToneMapping;
  renderer.toneMappingExposure = 0.92;

  const scene = new THREE.Scene();
  scene.background = new THREE.Color(0x061521);
  scene.fog = new THREE.FogExp2(0x061521, 0.0042);

  const camera = new THREE.PerspectiveCamera(55, window.innerWidth / window.innerHeight, 0.5, 12000);
  const target = new THREE.Vector3(0, 3, 0);
  let radius = 46, theta = 0.30, phi = 1.24;

  function placeCamera() {
    camera.position.set(
      target.x + radius * Math.sin(phi) * Math.sin(theta),
      target.y + radius * Math.cos(phi),
      target.z + radius * Math.sin(phi) * Math.cos(theta)
    );
    camera.lookAt(target);
  }
  placeCamera();

  // ── 天空穹顶 ──────────────────────────────────────────────
  const skyMat = new THREE.ShaderMaterial({
    side: THREE.BackSide,
    depthWrite: false,
    uniforms: { uSun: { value: new THREE.Vector3(0.35, 0.55, 0.75).normalize() } },
    vertexShader: `varying vec3 vDir; void main(){ vDir = normalize(position); gl_Position = projectionMatrix * modelViewMatrix * vec4(position,1.0); }`,
    fragmentShader: `
      varying vec3 vDir; uniform vec3 uSun;
      void main(){
        float h = clamp(vDir.y * 0.5 + 0.5, 0.0, 1.0);
        vec3 low = vec3(0.015,0.055,0.095);
        vec3 mid = vec3(0.055,0.19,0.30);
        vec3 high= vec3(0.008,0.025,0.065);
        vec3 col = mix(low, mid, smoothstep(0.0,0.55,h));
        col = mix(col, high, smoothstep(0.55,1.0,h));
        float sun = pow(max(dot(normalize(vDir), uSun),0.0), 220.0);
        float halo= pow(max(dot(normalize(vDir), uSun),0.0), 9.0);
        col += vec3(1.0,0.82,0.52) * sun * 1.8;
        col += vec3(0.9,0.55,0.25) * halo * 0.10;
        gl_FragColor = vec4(col, 1.0);
      }`
  });
  const sky = new THREE.Mesh(new THREE.SphereGeometry(7000, 32, 20), skyMat);
  scene.add(sky);

  const sunDir = new THREE.Vector3(0.35, 0.55, 0.75).normalize();
  const sun = new THREE.DirectionalLight(0xffe0b0, 1.15);
  sun.position.copy(sunDir.clone().multiplyScalar(1000));
  scene.add(sun);
  scene.add(new THREE.AmbientLight(0x8fb7d8, 0.36));

  // ── 海面 ──────────────────────────────────────────────────
  const BANDS = 8;
  const uniforms = {
    uTime: { value: 0 },
    uAmp: { value: 0.45 },
    uKick: { value: 0 },
    uBands: { value: new Array(BANDS).fill(0) },
    uSun: { value: sunDir },
    uDeep: { value: new THREE.Color(0x00131f) },
    uShallow: { value: new THREE.Color(0x005062) },
    uSky: { value: new THREE.Color(0x2e6f92) }
  };
  const oceanMat = new THREE.ShaderMaterial({
    uniforms: uniforms,
    vertexShader: `
      uniform float uTime; uniform float uAmp; uniform float uKick;
      uniform float uBands[8];
      varying vec3 vWorld; varying vec3 vNormal; varying float vH;
      float wave(vec2 p){
        float t = uTime;
        float h = 0.0;
        /* 长涌浪：低频段直接抬浪高，但波长压到几十米，避免整屏丘陵。 */
        h += sin(p.x * 0.105 + t * 0.85) * (0.34 + uBands[0] * 0.62);
        h += sin(p.y * 0.132 - t * 1.02) * (0.26 + uBands[1] * 0.52);
        h += sin((p.x + p.y) * 0.082 + t * 1.18) * (0.24 + uBands[2] * 0.58);
        h += sin((p.x - p.y) * 0.205 + t * 1.65) * (0.12 + uBands[4] * 0.26);
        /* 细碎风浪：让海面有连续的短波和碎光。 */
        h += sin((p.x * 0.52 + p.y * 0.27) + t * 2.60) * (0.050 + uBands[6] * 0.090);
        h += sin((p.x * -0.33 + p.y * 0.61) - t * 2.95) * (0.032 + uBands[7] * 0.065);
        h *= uAmp;
        h += sin(length(p) * 0.055 - t * 1.25) * uKick * 0.35;
        return h;
      }
      void main(){
        vec3 p = position;
        float h = wave(p.xy);
        p.z += h;
        float e = 1.6;
        float hx = wave(p.xy + vec2(e,0.0));
        float hy = wave(p.xy + vec2(0.0,e));
        vec3 n = normalize(vec3(-(hx-h)/e, -(hy-h)/e, 1.0));
        vNormal = normalize(normalMatrix * n);
        vec4 wp = modelMatrix * vec4(p,1.0);
        vWorld = wp.xyz;
        vH = h;
        gl_Position = projectionMatrix * viewMatrix * wp;
      }`,
    fragmentShader: `
      uniform vec3 uSun, uDeep, uShallow, uSky;
      uniform float uTime;
      varying vec3 vWorld; varying vec3 vNormal; varying float vH;
      void main(){
        vec3 n = normalize(vNormal);
        if (!gl_FrontFacing) n = -n;
        vec3 v = normalize(cameraPosition - vWorld);
        float fres = pow(1.0 - max(dot(n, v), 0.0), 3.0);
        float diff = max(dot(n, uSun), 0.0);
        vec3 col = mix(uDeep, uShallow, smoothstep(0.02, 0.75, diff));
        col += uShallow * 0.35;
        /* 高频法线：几何网格撑不住的细浪，在片元里补出来。 */
        vec2 q = vWorld.xz;
        float t = uTime;
        float d1 = sin(q.x * 0.62 + q.y * 0.31 + t * 3.1);
        float d2 = sin(q.x * -0.27 + q.y * 0.74 - t * 2.6);
        float d3 = sin(q.x * 1.15 + q.y * -0.48 + t * 4.2);
        n = normalize(n + vec3(d1 * 0.10 + d2 * 0.07, 0.0, d2 * 0.09 + d3 * 0.05));
        float shade = smoothstep(-7.0, 3.5, vH);
        col *= 0.62 + shade * 0.66;
        vec3 h = normalize(uSun + v);
        float spec = pow(max(dot(n, h), 0.0), 96.0);
        col += vec3(1.0,0.94,0.78) * spec * 2.4;
        col = mix(col, uSky, fres * 0.55);
        float crest = smoothstep(0.55, 1.75, vH + (d1 + d2) * 0.35);
        col = mix(col, vec3(0.80,0.94,0.98), crest * 0.48);
        float dist = length(vWorld - cameraPosition);
        col = mix(col, vec3(0.02,0.06,0.09), smoothstep(220.0, 760.0, dist));
        gl_FragColor = vec4(col, 1.0);
      }`
  });
  const ocean = new THREE.Mesh(new THREE.PlaneGeometry(1200, 1200, 320, 320), oceanMat);
  ocean.rotation.x = -Math.PI / 2;
  ocean.position.y = 0;
  scene.add(ocean);

  let levels = new Array(48).fill(0);
  let targetBands = new Array(BANDS).fill(0);
  let energy = 0;
  let kick = 0;
  let playing = true;
  let paused = false;
  let elapsed = 0;
  let last = performance.now();

  function animate(now) {
    requestAnimationFrame(animate);
    const dt = Math.min(0.05, (now - last) / 1000);
    last = now;
    if (paused) return;
    elapsed += dt;

    // 48 段频谱折成 8 段，低频段给更高权重；平滑后写入着色器。
    for (let b = 0; b < BANDS; b++) {
      let sum = 0;
      const from = Math.floor(b * levels.length / BANDS);
      const to = Math.floor((b + 1) * levels.length / BANDS);
      for (let i = from; i < to; i++) sum += levels[i] || 0;
      let v = sum / Math.max(1, to - from);
      if (b < 2) v = Math.min(1, v * 1.35);
      targetBands[b] = v;
      const cur = uniforms.uBands.value[b];
      uniforms.uBands.value[b] = cur + (v - cur) * Math.min(1, dt * 7.5);
    }

    const ampTarget = 0.45 + energy * 1.15 + kick * 0.30;
    uniforms.uAmp.value += (ampTarget - uniforms.uAmp.value) * Math.min(1, dt * 2.2);
    uniforms.uKick.value += (kick - uniforms.uKick.value) * Math.min(1, dt * 9);
    uniforms.uTime.value = elapsed;
    renderer.render(scene, camera);
  }
  requestAnimationFrame(animate);

  // ── 鼠标拖拽 / 滚轮（只控相机，海面没有箱子） ──────────────
  let dragging = false, px = 0, py = 0;
  canvas.addEventListener('pointerdown', function (e) { dragging = true; px = e.clientX; py = e.clientY; canvas.setPointerCapture(e.pointerId); });
  canvas.addEventListener('pointerup', function (e) { dragging = false; try { canvas.releasePointerCapture(e.pointerId); } catch (err) {} });
  canvas.addEventListener('pointermove', function (e) {
    if (!dragging) return;
    theta -= (e.clientX - px) * 0.004;
    phi = Math.max(0.35, Math.min(1.48, phi - (e.clientY - py) * 0.003));
    px = e.clientX; py = e.clientY;
    placeCamera();
  });
  canvas.addEventListener('wheel', function (e) {
    e.preventDefault();
    radius = Math.max(24, Math.min(170, radius + e.deltaY * 0.06));
    placeCamera();
  }, { passive: false });

  function resize() {
    const w = canvas.clientWidth || window.innerWidth;
    const h = canvas.clientHeight || window.innerHeight;
    camera.aspect = w / h;
    camera.updateProjectionMatrix();
    renderer.setSize(w, h);
  }
  window.addEventListener('resize', resize);
  if (window.ResizeObserver) new ResizeObserver(resize).observe(canvas);

  // ── 父页面桥接 ────────────────────────────────────────────
  window.addEventListener('message', function (e) {
    if (e.origin !== location.origin) return;
    const d = e.data;
    if (!d || d.type !== 'mp-ocean') return;
    if (Array.isArray(d.levels)) {
      for (let i = 0; i < Math.min(levels.length, d.levels.length); i++) {
        levels[i] = Math.max(0, Math.min(1, Number(d.levels[i]) || 0));
      }
    }
    if (typeof d.energy === 'number') energy = Math.max(0, Math.min(1, d.energy));
    if (typeof d.kick === 'number') kick = Math.max(0, Math.min(1, d.kick));
    if (typeof d.playing === 'boolean') {
      playing = d.playing;
      paused = !d.playing;
      if (playing && !last) last = performance.now();
    }
    if (d.reset) {
      levels.fill(0);
      targetBands.fill(0);
      uniforms.uBands.value.fill(0);
      energy = 0;
      kick = 0;
    }
  });
  window.__oceanEmbed = { uniforms: uniforms, bands: targetBands, levels: levels };
})();
