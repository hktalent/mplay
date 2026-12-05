/* mplay · Three.js 海洋频谱箱浪
 * 海面为自定义 Gerstner 风格波形着色器；频谱驱动多个箱子从水面随机弹出、跳动。 */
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
  scene.fog = new THREE.FogExp2(0x061521, 0.0045);

  const camera = new THREE.PerspectiveCamera(55, window.innerWidth / window.innerHeight, 0.5, 12000);
  const target = new THREE.Vector3(0, 8, 0);
  let radius = 95, theta = 0.30, phi = 1.10;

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
  const uniforms = {
    uTime: { value: 0 },
    uAmp: { value: 1 },
    uSun: { value: sunDir },
    uDeep: { value: new THREE.Color(0x00131f) },
    uShallow: { value: new THREE.Color(0x005062) },
    uSky: { value: new THREE.Color(0x2e6f92) }
  };
  const oceanMat = new THREE.ShaderMaterial({
    uniforms: uniforms,
    vertexShader: `
      uniform float uTime; uniform float uAmp;
      varying vec3 vWorld; varying vec3 vNormal;
      float wave(vec2 p){
        float t = uTime;
        return sin(p.x * 0.105 + t * 1.05) * 1.10
             + sin(p.y * 0.135 + t * 1.35) * 0.72
             + sin((p.x + p.y) * 0.075 + t * 0.72) * 1.35;
      }
      void main(){
        vec3 p = position;
        float h = wave(p.xy) * uAmp;
        p.z += h;
        float e = 1.6;
        float hx = wave(p.xy + vec2(e,0.0)) * uAmp;
        float hy = wave(p.xy + vec2(0.0,e)) * uAmp;
        vec3 n = normalize(vec3(-(hx-h)/e, -(hy-h)/e, 1.0));
        vNormal = normalize(normalMatrix * n);
        vec4 wp = modelMatrix * vec4(p,1.0);
        vWorld = wp.xyz;
        gl_Position = projectionMatrix * viewMatrix * wp;
      }`,
    fragmentShader: `
      uniform vec3 uSun, uDeep, uShallow, uSky;
      varying vec3 vWorld; varying vec3 vNormal;
      void main(){
        vec3 n = normalize(vNormal);
        if (!gl_FrontFacing) n = -n;
        vec3 v = normalize(cameraPosition - vWorld);
        float fres = pow(1.0 - max(dot(n, v), 0.0), 3.0);
        float diff = max(dot(n, uSun), 0.0);
        vec3 col = mix(uDeep, uShallow, smoothstep(0.02, 0.75, diff));
        col += uShallow * 0.35;
        vec3 h = normalize(uSun + v);
        float spec = pow(max(dot(n, h), 0.0), 180.0);
        col += vec3(1.0,0.92,0.72) * spec * 2.2;
        col = mix(col, uSky, fres * 0.58);
        float dist = length(vWorld - cameraPosition);
        col = mix(col, vec3(0.02,0.06,0.09), smoothstep(220.0, 760.0, dist));
        gl_FragColor = vec4(col, 1.0);
      }`
  });
  const ocean = new THREE.Mesh(new THREE.PlaneGeometry(1800, 1800, 180, 180), oceanMat);
  ocean.rotation.x = -Math.PI / 2;
  ocean.position.y = 0;
  scene.add(ocean);

  // 海面波高与着色器保持一致，箱子贴着水面。
  function waveHeight(x, z, t, amp) {
    return (Math.sin(x * 0.105 + t * 1.05) * 1.10
          + Math.sin(z * 0.135 + t * 1.35) * 0.72
          + Math.sin((x + z) * 0.075 + t * 0.72) * 1.35) * amp;
  }

  // ── 频谱箱子池 ────────────────────────────────────────────
  const BOX_COUNT = 64;
  const boxGeo = new THREE.BoxGeometry(6.2, 6.2, 6.2);
  const boxes = [];
  const boxGroup = new THREE.Group();
  scene.add(boxGroup);

  for (let i = 0; i < BOX_COUNT; i++) {
    const col = new THREE.Color().setHSL((i / BOX_COUNT) * 0.82 + 0.02, 0.92, 0.50);
    const mat = new THREE.MeshStandardMaterial({
      color: col,
      emissive: col.clone().multiplyScalar(0.55),
      metalness: 0.35,
      roughness: 0.22
    });
    const mesh = new THREE.Mesh(boxGeo, mat);
    const edges = new THREE.LineSegments(new THREE.EdgesGeometry(boxGeo), new THREE.LineBasicMaterial({ color: 0xffffff, transparent: true, opacity: 0.28 }));
    mesh.add(edges);
    mesh.visible = false;
    mesh.position.set(0, -10, 0);
    boxGroup.add(mesh);
    boxes.push({
      mesh: mesh,
      col: col,
      x: 0, z: 0, y: -10, vy: 0,
      active: false, level: 0,
      phase: Math.random() * Math.PI * 2,
      spin: (Math.random() - 0.5) * 0.03
    });
  }

  let levels = new Array(48).fill(0);
  let energy = 0;
  let kick = 0;
  let playing = true;
  let paused = false;
  let elapsed = 0;
  let spawnClock = 0;
  let last = performance.now();

  function easeOut(t) { return 1 - Math.pow(1 - t, 3); }

  function activate(b) {
    const a = Math.random() * Math.PI * 2;
    const r = 8 + Math.random() * 32;
    b.x = Math.cos(a) * r;
    b.z = Math.sin(a) * r;
    b.y = waveHeight(b.x, b.z, elapsed, uniforms.uAmp.value);
    b.vy = 0;
    b.active = true;
    b.mesh.visible = true;
    b.mesh.scale.setScalar(0.001);
  }

  function updateBoxes(dt, t) {
    const amp = uniforms.uAmp.value;
    const avg = energy;
    const targetActive = Math.max(6, Math.min(BOX_COUNT, Math.round(8 + avg * 40 + kick * 16)));
    let activeCount = 0;
    for (let i = 0; i < boxes.length; i++) if (boxes[i].active) activeCount++;

    spawnClock += dt;
    if (playing && !paused && spawnClock > 0.10) {
      spawnClock = 0;
      if (activeCount < targetActive) {
        // 随机挑一个尚未出现的箱子，制造“不断产生”的感觉。
        for (let tries = 0; tries < 8; tries++) {
          const b = boxes[(Math.random() * boxes.length) | 0];
          if (!b.active) { activate(b); break; }
        }
      }
    }

    for (let i = 0; i < boxes.length; i++) {
      const b = boxes[i];
      if (!b.active) continue;
      const band = i % levels.length;
      const lv = Math.max(0, Math.min(1, levels[band] || 0));
      b.level += (lv - b.level) * Math.min(1, dt * 12);
      b.mesh.scale.x += (1 - b.mesh.scale.x) * Math.min(1, dt * 10);
      b.mesh.scale.y = b.mesh.scale.x;
      b.mesh.scale.z = b.mesh.scale.x;

      const floor = waveHeight(b.x, b.z, t, amp);
      // 频谱越强，上冲越大；底鼓额外给一次冲量。
      const drive = 5 + b.level * 15 + kick * 9;
      b.vy += drive * dt * 3.2;
      b.vy -= 26 * dt;                 // 重力
      b.vy *= Math.pow(0.988, dt * 60);
      b.y += b.vy * dt;
      if (b.y < floor + 0.8) {
        b.y = floor + 0.8;
        b.vy = Math.max(0, b.vy) * 0.28;
      }
      const maxY = floor + 22;
      if (b.y > maxY) { b.y = maxY; b.vy = Math.min(0, b.vy); }

      b.mesh.position.set(b.x, b.y, b.z);
      b.mesh.rotation.y += b.spin * (1 + b.level * 4);
      b.mesh.rotation.x = Math.sin(t * 0.8 + b.phase) * 0.18;
      b.mesh.rotation.z = Math.cos(t * 0.7 + b.phase) * 0.18;
      const glow = 0.35 + b.level * 0.9 + kick * 0.35;
      b.mesh.material.emissive.copy(b.col).multiplyScalar(Math.min(1.6, glow));
    }

    // 播放停止或长时间安静时，箱子慢慢收回水面下。
    if (!playing || avg < 0.008) {
      for (let i = 0; i < boxes.length; i++) {
        const b = boxes[i];
        if (!b.active) continue;
        b.mesh.scale.multiplyScalar(Math.pow(0.35, dt));
        if (b.mesh.scale.x < 0.02) {
          b.active = false;
          b.mesh.visible = false;
          b.mesh.position.y = -10;
        }
      }
    }
  }

  function animate(now) {
    requestAnimationFrame(animate);
    const dt = Math.min(0.05, (now - last) / 1000);
    last = now;
    if (paused) return;
    elapsed += dt;
    uniforms.uTime.value = elapsed;
    uniforms.uAmp.value += (1 + energy * 0.9 - uniforms.uAmp.value) * Math.min(1, dt * 2.2);
    updateBoxes(dt, elapsed);
    renderer.render(scene, camera);
  }
  requestAnimationFrame(animate);

  // ── 鼠标拖拽 / 滚轮 ───────────────────────────────────────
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
      for (let i = 0; i < boxes.length; i++) {
        boxes[i].active = false;
        boxes[i].mesh.visible = false;
        boxes[i].mesh.position.y = -10;
      }
    }
  });
  window.__oceanEmbed = { boxes: boxes, uniforms: uniforms };
})();
