/* mplay · 交互鱼缸（Boids 鱼群）
 *
 * 一缸真水：玻璃缸体、水面、沙床、水草，一群自己游的鱼。
 * 行为模型参考 https://github.com/vibe-motion/threejs-boids（分离 / 对齐 / 聚合 +
 * 转向限制 + 缸壁避让），鱼的建模、着色器与交互按频谱容器的需求重写，
 * 不依赖 GLB 之类的外部资源。
 *
 * 交互：鼠标靠近鱼群会散开 · 点击投食，鱼围过来抢 · 拖动转视角 · 双击整缸受惊。
 * 音乐：能量推高流速、光柱与水面波动；底鼓一响鱼群炸开、气泡上涌。
 * 尺寸：缸体按容器宽高比反算，铺满这个频谱 div。
 */
(function () {
  'use strict';

  const canvas = document.getElementById('tank');
  const hint = document.getElementById('hint');
  const clamp = function (v, a, b) { return v < a ? a : (v > b ? b : v); };
  const rnd = function (a, b) { return a + Math.random() * (b - a); };

  const renderer = new THREE.WebGLRenderer({ canvas: canvas, antialias: true, powerPreference: 'high-performance' });
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
  if (renderer.outputEncoding !== undefined) renderer.outputEncoding = THREE.sRGBEncoding;
  renderer.toneMapping = THREE.ACESFilmicToneMapping;
  renderer.toneMappingExposure = 1.14;

  const scene = new THREE.Scene();
  scene.background = new THREE.Color(0x0a1118);

  const camera = new THREE.PerspectiveCamera(42, 1, 0.1, 500);
  const cam = { dist: 46, yaw: 0, pitch: 0.05, tyaw: 0, tpitch: 0.05 };

  const tank = { hx: 12, hy: 7, hz: 7 };
  const FISH_MIN = 18, FISH_MAX = 70;
  let fishCount = 40;
  let fishScale = 1;

  let levels = new Array(48).fill(0);
  let targetEnergy = 0, energy = 0, kickEnv = 0, kickPrev = 0;
  let playing = false, paused = true, elapsed = 0, last = 0;

  // ── 灯光 ──────────────────────────────────────────────────
  scene.add(new THREE.AmbientLight(0x6f9fb8, 0.78));
  const key = new THREE.DirectionalLight(0xdff4ff, 1.0);
  key.position.set(-14, 26, 18);
  scene.add(key);
  const fill = new THREE.DirectionalLight(0x2f7f96, 0.8);
  fill.position.set(12, -8, 12);
  scene.add(fill);
  const topLight = new THREE.PointLight(0xd9f8ff, 1.1, 140);
  topLight.position.set(0, 20, 4);
  scene.add(topLight);

  // ── 通用贴图 / uniform ────────────────────────────────────
  function glowTexture() {
    const c = document.createElement('canvas');
    c.width = c.height = 128;
    const g = c.getContext('2d');
    const rg = g.createRadialGradient(64, 64, 2, 64, 64, 62);
    rg.addColorStop(0, 'rgba(220,250,255,0.95)');
    rg.addColorStop(0.5, 'rgba(150,225,245,0.22)');
    rg.addColorStop(1, 'rgba(120,200,230,0)');
    g.fillStyle = rg;
    g.beginPath(); g.arc(64, 64, 62, 0, Math.PI * 2); g.fill();
    return new THREE.CanvasTexture(c);
  }

  const waterUniforms = { uTime: { value: 0 }, uEnergy: { value: 0 }, uKick: { value: 0 } };

  // ── 水面 ──────────────────────────────────────────────────
  const surfaceMat = new THREE.ShaderMaterial({
    transparent: true,
    depthWrite: false,
    side: THREE.DoubleSide,
    uniforms: waterUniforms,
    vertexShader: `
      varying vec2 vUv;
      uniform float uTime, uEnergy;
      void main(){
        vUv = uv;
        vec3 p = position;
        p.z += sin(uv.x * 12.0 + uTime * 1.3) * 0.04 * (0.4 + uEnergy)
             + sin(uv.y * 9.0 - uTime * 1.1) * 0.03;
        gl_Position = projectionMatrix * modelViewMatrix * vec4(p, 1.0);
      }`,
    fragmentShader: `
      precision highp float;
      varying vec2 vUv;
      uniform float uTime, uEnergy, uKick;
      void main(){
        float r = sin(vUv.x * 34.0 + uTime * 1.4) * sin(vUv.y * 26.0 - uTime * 1.1);
        float r2 = sin((vUv.x + vUv.y) * 18.0 + uTime * 0.8);
        float shine = smoothstep(0.1, 0.95, r * 0.5 + 0.5) * 0.55 + smoothstep(0.55, 1.0, r2) * 0.28;
        vec3 col = mix(vec3(0.05, 0.24, 0.30), vec3(0.45, 0.88, 0.94), shine);
        float a = 0.16 + shine * (0.22 + uEnergy * 0.18) + uKick * 0.06;
        gl_FragColor = vec4(col, a);
      }`
  });
  const surface = new THREE.Mesh(new THREE.PlaneGeometry(1, 1), surfaceMat);
  surface.rotation.x = -Math.PI / 2;
  scene.add(surface);

  // ── 后墙：深水 + 光柱 ─────────────────────────────────────
  const backMat = new THREE.ShaderMaterial({
    transparent: true,
    depthWrite: false,
    uniforms: waterUniforms,
    vertexShader: 'varying vec2 vUv; void main(){ vUv=uv; gl_Position=projectionMatrix*modelViewMatrix*vec4(position,1.0); }',
    fragmentShader: `
      precision highp float;
      varying vec2 vUv;
      uniform float uTime, uEnergy, uKick;
      void main(){
        vec3 deep = vec3(0.014, 0.052, 0.070);
        vec3 mid  = vec3(0.030, 0.120, 0.155);
        vec3 top  = vec3(0.080, 0.265, 0.295);
        float h = vUv.y;
        vec3 col = mix(deep, mid, smoothstep(0.0, 0.62, h));
        col = mix(col, top, smoothstep(0.55, 1.0, h));
        float shafts = 0.0;
        for (int i = 0; i < 4; i++) {
          float fi = float(i);
          float cx = 0.18 + fi * 0.22 + sin(uTime * 0.17 + fi * 2.3) * 0.04;
          shafts += smoothstep(0.09, 0.0, abs(vUv.x - cx)) * (0.6 + 0.4 * sin(uTime * 0.7 + fi));
        }
        col += vec3(0.11, 0.33, 0.35) * shafts * smoothstep(0.0, 0.95, h) * (0.16 + uEnergy * 0.5 + uKick * 0.3);
        col += vec3(0.10, 0.28, 0.30) * smoothstep(0.85, 1.0, h) * (0.35 + uEnergy * 0.4);
        gl_FragColor = vec4(col, 0.97);
      }`
  });
  const backWall = new THREE.Mesh(new THREE.PlaneGeometry(1, 1), backMat);
  scene.add(backWall);

  // 左右侧壁：同一套水色 shader，把缸内两侧补满，避免看到空黑
  const sideMat = backMat.clone();
  sideMat.uniforms = waterUniforms;
  sideMat.side = THREE.DoubleSide;
  const sideL = new THREE.Mesh(new THREE.PlaneGeometry(1, 1), sideMat);
  sideL.rotation.y = Math.PI / 2;
  const sideR = new THREE.Mesh(new THREE.PlaneGeometry(1, 1), sideMat);
  sideR.rotation.y = -Math.PI / 2;
  scene.add(sideL, sideR);

  // ── 沙床 ──────────────────────────────────────────────────
  const floorMat = new THREE.ShaderMaterial({
    transparent: true,
    uniforms: waterUniforms,
    vertexShader: 'varying vec2 vUv; void main(){ vUv=uv; gl_Position=projectionMatrix*modelViewMatrix*vec4(position,1.0); }',
    fragmentShader: `
      precision highp float;
      varying vec2 vUv;
      uniform float uTime, uEnergy, uKick;
      float hash(vec2 p){ return fract(sin(dot(p, vec2(127.1, 311.7))) * 43758.5453); }
      void main(){
        vec3 sand = vec3(0.175, 0.160, 0.132);
        float c = 0.0;
        vec2 p = vUv * vec2(10.0, 6.0);
        for (int i = 0; i < 3; i++) {
          float fi = float(i);
          float a = sin(p.x * (1.0 + fi * 0.55) + uTime * (0.5 + fi * 0.18));
          float b = sin(p.y * (1.35 + fi * 0.5) - uTime * (0.4 + fi * 0.26));
          c += pow(abs(a * b), 1.7);
        }
        c /= 3.0;
        sand += vec3(0.30, 0.44, 0.40) * c * (0.5 + uEnergy * 1.3 + uKick * 0.45);
        sand += (hash(floor(vUv * vec2(420.0, 220.0))) - 0.5) * 0.05;
        gl_FragColor = vec4(sand, 0.98);
      }`
  });
  const floor = new THREE.Mesh(new THREE.PlaneGeometry(1, 1), floorMat);
  floor.rotation.x = -Math.PI / 2;
  scene.add(floor);

  // ── 玻璃 ──────────────────────────────────────────────────
  const glassMat = new THREE.MeshBasicMaterial({
    color: 0xa8e6f2, transparent: true, opacity: 0.04, depthWrite: false, side: THREE.DoubleSide
  });
  // 缸外桌面：让缸体下方不再直接露出纯黑
  const deskMat = new THREE.ShaderMaterial({
    vertexShader: 'varying vec2 vUv; void main(){ vUv=uv; gl_Position=projectionMatrix*modelViewMatrix*vec4(position,1.0); }',
    fragmentShader: `precision highp float; varying vec2 vUv;
      void main(){ float d = length(vUv - vec2(0.5)) * 1.6;
        vec3 c = mix(vec3(0.030,0.045,0.052), vec3(0.008,0.013,0.017), smoothstep(0.15, 1.0, d));
        gl_FragColor = vec4(c, 1.0); }`
  });
  const desk = new THREE.Mesh(new THREE.PlaneGeometry(1, 1), deskMat);
  desk.rotation.x = -Math.PI / 2;
  scene.add(desk);

  const glass = new THREE.Mesh(new THREE.BoxGeometry(1, 1, 1), glassMat);
  scene.add(glass);
  const edgeMat = new THREE.LineBasicMaterial({ color: 0x9fdcec, transparent: true, opacity: 0.32 });
  const edges = new THREE.LineSegments(new THREE.EdgesGeometry(new THREE.BoxGeometry(1, 1, 1)), edgeMat);
  scene.add(edges);

  // 前玻璃的斜向高光
  const sheenMat = new THREE.ShaderMaterial({
    transparent: true, depthWrite: false, blending: THREE.AdditiveBlending, side: THREE.DoubleSide,
    uniforms: { uTime: waterUniforms.uTime },
    vertexShader: 'varying vec2 vUv; void main(){ vUv=uv; gl_Position=projectionMatrix*modelViewMatrix*vec4(position,1.0); }',
    fragmentShader: `
      precision highp float;
      varying vec2 vUv;
      uniform float uTime;
      void main(){
        float t = fract(vUv.x * 0.7 + vUv.y * 0.55 + uTime * 0.01);
        float band = smoothstep(0.44, 0.47, t) * smoothstep(0.55, 0.52, t);
        float a = band * 0.05;
        gl_FragColor = vec4(vec3(0.75, 0.95, 1.0) * a, a);
      }`
  });
  const sheen = new THREE.Mesh(new THREE.PlaneGeometry(1, 1), sheenMat);
  scene.add(sheen);

  // ── 岩石（带接地阴影） ────────────────────────────────────
  const rockMat = new THREE.ShaderMaterial({
    uniforms: waterUniforms,
    vertexShader: `varying vec3 vN; varying vec3 vP;
      void main(){ vN = normalize(normalMatrix * normal); vec4 mv = modelViewMatrix * vec4(position,1.0); vP = mv.xyz; gl_Position = projectionMatrix * mv; }`,
    fragmentShader: `precision highp float;
      varying vec3 vN; varying vec3 vP; uniform float uTime, uEnergy, uKick;
      void main(){
        vec3 n = normalize(vN);
        float up = clamp(n.y * 0.5 + 0.5, 0.0, 1.0);
        vec3 base = mix(vec3(0.008,0.013,0.016), vec3(0.040,0.062,0.070), up * up);
        float rim = pow(1.0 - clamp(dot(n, normalize(-vP)), 0.0, 1.0), 2.5);
        vec3 col = base + vec3(0.085,0.215,0.235) * rim * (0.22 + uEnergy * 0.35 + uKick * 0.2);
        col += vec3(0.035,0.095,0.105) * smoothstep(0.7, 1.0, up) * 0.55;
        gl_FragColor = vec4(col, 1.0);
      }`
  });
  const shadowTex = glowTexture();
  const rocks = new THREE.Group();
  scene.add(rocks);
  function buildRocks() {
    while (rocks.children.length) rocks.remove(rocks.children[0]);
    for (let i = 0; i < 5; i++) {
      const s = Math.min(tank.hy, tank.hx) * rnd(0.07, 0.13);
      const m = new THREE.Mesh(new THREE.IcosahedronGeometry(s, 0), rockMat);
      m.position.set(rnd(-0.6, 0.6) * tank.hx, -tank.hy + s * 0.35, rnd(-0.78, 0.2) * tank.hz);
      m.rotation.set(Math.random() * 3, Math.random() * 3, Math.random() * 3);
      m.scale.set(1, 0.62 + Math.random() * 0.28, 1);
      rocks.add(m);
      const sh = new THREE.Mesh(new THREE.PlaneGeometry(s * 4.2, s * 4.2), new THREE.MeshBasicMaterial({
        map: shadowTex, color: 0x000000, transparent: true, opacity: 0.5, depthWrite: false
      }));
      sh.rotation.x = -Math.PI / 2;
      sh.position.set(m.position.x, -tank.hy + 0.014, m.position.z);
      rocks.add(sh);
    }
  }

  // ── 水草 ──────────────────────────────────────────────────
  const weedUniforms = { uTime: { value: 0 }, uEnergy: { value: 0 } };
  const weedMat = new THREE.ShaderMaterial({
    transparent: true, side: THREE.DoubleSide, depthWrite: false, uniforms: weedUniforms,
    vertexShader: `
      uniform float uTime, uEnergy;
      varying float vY;
      void main(){
        vY = uv.y;
        vec3 p = position;
        float k = uv.y;
        p.x += (sin(uTime * 1.1 + k * 2.6 + p.x * 0.9) * 0.16
             + sin(uTime * 0.53 + k * 1.2) * 0.10) * k * k * (0.75 + uEnergy * 1.2);
        p.z += cos(uTime * 0.87 + k * 1.8) * 0.07 * k;
        gl_Position = projectionMatrix * modelViewMatrix * vec4(p, 1.0);
      }`,
    fragmentShader: `
      varying float vY;
      void main(){
        vec3 base = vec3(0.030, 0.105, 0.070);
        vec3 tip  = vec3(0.120, 0.290, 0.160);
        vec3 col = mix(base, tip, vY);
        float a = smoothstep(0.0, 0.14, vY) * 0.9;
        gl_FragColor = vec4(col, a);
      }`
  });
  const weeds = new THREE.Group();
  scene.add(weeds);
  function bladeGeometry(w, h, seg) {
    const g = new THREE.PlaneGeometry(w, h, 1, seg);
    const p = g.attributes.position;
    for (let i = 0; i < p.count; i++) {
      const k = (p.getY(i) + h / 2) / h;
      p.setX(i, p.getX(i) * (0.14 + 0.88 * Math.pow(1 - k, 0.75)));
      p.setZ(i, Math.sin(k * 1.4) * h * 0.045);
    }
    g.computeVertexNormals();
    return g;
  }
  function buildWeeds() {
    while (weeds.children.length) weeds.remove(weeds.children[0]);
    for (let c = 0; c < 4; c++) {
      const cx = rnd(-0.7, 0.7) * tank.hx;
      const cz = -tank.hz * rnd(0.5, 0.9);
      const blades = 3 + ((Math.random() * 3) | 0);
      for (let i = 0; i < blades; i++) {
        const h = tank.hy * rnd(0.45, 0.95);
        const w = tank.hx * rnd(0.014, 0.028);
        const m = new THREE.Mesh(bladeGeometry(w, h, 8), weedMat);
        m.position.set(cx + rnd(-0.05, 0.05) * tank.hx, -tank.hy + h * 0.5, cz + rnd(-0.05, 0.05) * tank.hz);
        m.rotation.y = rnd(-0.9, 0.9);
        m.rotation.z = rnd(-0.14, 0.14);
        weeds.add(m);
      }
    }
  }

  // ── 气泡 ──────────────────────────────────────────────────
  const BUBBLES = 90;
  const bubblePos = new Float32Array(BUBBLES * 3);
  const bubbleVel = new Float32Array(BUBBLES);
  const bubbleSeed = new Float32Array(BUBBLES);
  for (let i = 0; i < BUBBLES; i++) {
    bubblePos[i * 3] = rnd(-1, 1) * 10;
    bubblePos[i * 3 + 1] = rnd(-7, 7);
    bubblePos[i * 3 + 2] = rnd(-1, 1) * 7;
    bubbleVel[i] = rnd(0.5, 1.4);
    bubbleSeed[i] = Math.random() * 6.28;
  }
  const bubbleGeo = new THREE.BufferGeometry();
  bubbleGeo.setAttribute('position', new THREE.BufferAttribute(bubblePos, 3));
  const bubbleMat = new THREE.PointsMaterial({
    size: 0.3, map: glowTexture(), transparent: true, opacity: 0.5,
    blending: THREE.AdditiveBlending, depthWrite: false, sizeAttenuation: true
  });
  const bubbles = new THREE.Points(bubbleGeo, bubbleMat);
  scene.add(bubbles);

  // ── 鱼 ────────────────────────────────────────────────────
  function mergeGeoms(list) {
    const pos = [], nor = [];
    list.forEach(function (g) {
      const ng = g.index ? g.toNonIndexed() : g;
      const p = ng.attributes.position.array, n = ng.attributes.normal.array;
      for (let i = 0; i < p.length; i++) { pos.push(p[i]); nor.push(n[i]); }
    });
    const out = new THREE.BufferGeometry();
    out.setAttribute('position', new THREE.Float32BufferAttribute(pos, 3));
    out.setAttribute('normal', new THREE.Float32BufferAttribute(nor, 3));
    return out;
  }

  // 鱼身：球体压扁拉长、尾端收窄，侧面看是纺锤而不是薄片
  const bodyGeo = (function () {
    const body = new THREE.SphereGeometry(0.2, 12, 9);
    const pos = body.attributes.position;
    for (let i = 0; i < pos.count; i++) {
      const z = pos.getZ(i) / 0.2;
      const taper = 1 - Math.max(0, -z) * 0.6;
      pos.setX(i, pos.getX(i) * 0.66 * taper);
      pos.setY(i, pos.getY(i) * 0.78 * taper);
      pos.setZ(i, pos.getZ(i) * 2.9);
    }
    body.computeVertexNormals();
    return mergeGeoms([body]);
  })();
  // 尾鳍：后掠的三角
  const tailGeo = (function () {
    const fin = new THREE.PlaneGeometry(0.30, 0.34, 1, 1);
    const p = fin.attributes.position;
    for (let i = 0; i < p.count; i++) {
      if (p.getX(i) > 0) p.setY(i, p.getY(i) * 0.2);
      if (p.getX(i) < 0) p.setY(i, p.getY(i) * 1.3);
    }
    fin.computeVertexNormals();
    fin.rotateY(Math.PI / 2);
    fin.translate(0, 0, -0.26);
    return mergeGeoms([fin]);
  })();

  const bodyMat = new THREE.MeshStandardMaterial({ roughness: 0.62, metalness: 0.1 });
  const tailMat = new THREE.MeshStandardMaterial({
    roughness: 0.5, metalness: 0.05, side: THREE.DoubleSide, transparent: true, opacity: 0.82
  });
  let bodyMesh = null, tailMesh = null;

  const PALETTE = [0xd7e7f0, 0xa9c6d6, 0xe9c39b, 0xd6a077, 0x8fc4d8, 0xc8d8e2];
  const F = {
    px: new Float32Array(FISH_MAX), py: new Float32Array(FISH_MAX), pz: new Float32Array(FISH_MAX),
    vx: new Float32Array(FISH_MAX), vy: new Float32Array(FISH_MAX), vz: new Float32Array(FISH_MAX),
    roll: new Float32Array(FISH_MAX), phase: new Float32Array(FISH_MAX), size: new Float32Array(FISH_MAX)
  };
  const Z_AXIS = new THREE.Vector3(0, 0, 1);
  const tmpV = new THREE.Vector3(), tmpQ = new THREE.Quaternion(), tmpM = new THREE.Matrix4();
  const tmpM2 = new THREE.Matrix4(), tmpM3 = new THREE.Matrix4(), tmpQ2 = new THREE.Quaternion();
  const tmpS = new THREE.Vector3(), tmpP = new THREE.Vector3(), Y_AXIS = new THREE.Vector3(0, 1, 0);

  function spawnFish(i) {
    F.px[i] = rnd(-0.85, 0.85) * tank.hx;
    F.py[i] = rnd(-0.8, 0.8) * tank.hy;
    F.pz[i] = rnd(-0.8, 0.8) * tank.hz;
    const a = Math.random() * 6.28;
    const sp = rnd(2, 3.6);
    F.vx[i] = Math.cos(a) * sp;
    F.vy[i] = rnd(-0.5, 0.5) * sp;
    F.vz[i] = Math.sin(a) * sp;
    F.roll[i] = 0;
    F.phase[i] = Math.random() * 6.28;
    F.size[i] = rnd(0.82, 1.35);
  }

  function buildFish(n) {
    fishCount = clamp(Math.round(n), FISH_MIN, FISH_MAX);
    if (bodyMesh) scene.remove(bodyMesh);
    if (tailMesh) scene.remove(tailMesh);
    for (let i = 0; i < fishCount; i++) spawnFish(i);
    bodyMesh = new THREE.InstancedMesh(bodyGeo, bodyMat, fishCount);
    tailMesh = new THREE.InstancedMesh(tailGeo, tailMat, fishCount);
    bodyMesh.instanceMatrix.setUsage(THREE.DynamicDrawUsage);
    tailMesh.instanceMatrix.setUsage(THREE.DynamicDrawUsage);
    bodyMesh.frustumCulled = false;
    tailMesh.frustumCulled = false;
    for (let i = 0; i < fishCount; i++) {
      const c = new THREE.Color(PALETTE[(Math.random() * PALETTE.length) | 0]);
      c.multiplyScalar(rnd(0.85, 1.05));
      if (bodyMesh.setColorAt) bodyMesh.setColorAt(i, c);
      if (tailMesh.setColorAt) tailMesh.setColorAt(i, c.clone().multiplyScalar(0.95));
    }
    if (bodyMesh.instanceColor) bodyMesh.instanceColor.needsUpdate = true;
    if (tailMesh.instanceColor) tailMesh.instanceColor.needsUpdate = true;
    scene.add(bodyMesh);
    scene.add(tailMesh);
    applyFish(elapsed);
  }

  // ── 投食 / 涟漪 ───────────────────────────────────────────
  const foods = [];
  const rippleTex = (function () {
    const c = document.createElement('canvas');
    c.width = c.height = 128;
    const g = c.getContext('2d');
    g.strokeStyle = 'rgba(205,248,255,0.95)'; g.lineWidth = 4;
    g.beginPath(); g.arc(64, 64, 50, 0, Math.PI * 2); g.stroke();
    g.strokeStyle = 'rgba(150,230,250,0.35)'; g.lineWidth = 11;
    g.beginPath(); g.arc(64, 64, 45, 0, Math.PI * 2); g.stroke();
    return new THREE.CanvasTexture(c);
  })();
  const ripples = [];
  for (let i = 0; i < 8; i++) {
    const m = new THREE.Sprite(new THREE.SpriteMaterial({
      map: rippleTex, transparent: true, depthWrite: false, blending: THREE.AdditiveBlending, opacity: 0
    }));
    m.visible = false;
    scene.add(m);
    ripples.push({ sprite: m, life: 0 });
  }
  function addRipple(x, y, z) {
    for (let i = 0; i < ripples.length; i++) {
      if (ripples[i].life <= 0) {
        const r = ripples[i];
        r.life = 1;
        r.sprite.visible = true;
        r.sprite.position.set(x, y, z);
        r.sprite.scale.setScalar(fishScale * 0.7);
        return;
      }
    }
  }
  const foodMat = new THREE.MeshBasicMaterial({ color: 0xffdca8 });
  const foodGeo = new THREE.SphereGeometry(0.055, 6, 5);
  function dropFood(x, y, z, n) {
    for (let i = 0; i < (n || 1); i++) {
      const m = new THREE.Mesh(foodGeo, foodMat);
      m.position.set(x + rnd(-0.45, 0.45), y + rnd(-0.35, 0.35), z + rnd(-0.45, 0.45));
      scene.add(m);
      foods.push({ mesh: m, vy: -rnd(0.1, 0.3), life: 16 });
    }
    addRipple(x, y, z);
  }

  // ── 指针 ──────────────────────────────────────────────────
  const pointer = { x: 0, y: 0, active: false, down: false, drag: false, sx: 0, sy: 0 };
  function toWorld(cx, cy) {
    const r = canvas.getBoundingClientRect();
    const nx = ((cx - r.left) / Math.max(1, r.width)) * 2 - 1;
    const ny = -(((cy - r.top) / Math.max(1, r.height)) * 2 - 1);
    const halfH = Math.tan(THREE.MathUtils.degToRad(camera.fov / 2)) * cam.dist;
    const halfW = halfH * camera.aspect;
    return { x: nx * halfW, y: ny * halfH + tank.hy * 0.1 };
  }
  canvas.addEventListener('pointermove', function (e) {
    const w = toWorld(e.clientX, e.clientY);
    pointer.x = w.x; pointer.y = w.y; pointer.active = true;
    if (pointer.down) {
      pointer.drag = true;
      cam.tyaw = clamp(cam.tyaw + (e.clientX - pointer.sx) * 0.0022, -0.5, 0.5);
      cam.tpitch = clamp(cam.tpitch + (e.clientY - pointer.sy) * 0.0014, -0.10, 0.30);
      pointer.sx = e.clientX; pointer.sy = e.clientY;
    }
    hideHint();
  });
  canvas.addEventListener('pointerdown', function (e) {
    pointer.down = true; pointer.drag = false;
    pointer.sx = e.clientX; pointer.sy = e.clientY;
    try { canvas.setPointerCapture(e.pointerId); } catch (err) { /* 老浏览器 */ }
  });
  canvas.addEventListener('pointerup', function (e) {
    const wasDrag = pointer.drag;
    pointer.down = false; pointer.drag = false;
    try { canvas.releasePointerCapture(e.pointerId); } catch (err) { /* ignore */ }
    if (wasDrag) return;
    const w = toWorld(e.clientX, e.clientY);
    dropFood(clamp(w.x, -tank.hx * 0.9, tank.hx * 0.9), clamp(w.y, -tank.hy * 0.85, tank.hy * 0.85), rnd(-0.2, 0.2) * tank.hz, 3);
    pokeFish(w.x, w.y, Math.min(tank.hx, tank.hy) * 0.3, 0.9);
  });
  canvas.addEventListener('pointerleave', function () { pointer.active = false; });
  canvas.addEventListener('dblclick', function () { scare(1.0); });

  let hintHidden = false;
  function hideHint() {
    if (hintHidden || !hint) return;
    hintHidden = true;
    hint.style.opacity = '0';
    setTimeout(function () { if (hint) hint.style.display = 'none'; }, 700);
  }
  setTimeout(hideHint, 9000);

  function pokeFish(x, y, radius, power) {
    for (let i = 0; i < fishCount; i++) {
      const dx = F.px[i] - x, dy = F.py[i] - y, dz = F.pz[i];
      const d2 = dx * dx + dy * dy + dz * dz * 0.4;
      if (d2 > radius * radius) continue;
      const d = Math.sqrt(d2) || 1;
      const f = power * (1 - d / radius) * 10;
      F.vx[i] += (dx / d) * f;
      F.vy[i] += (dy / d) * f;
    }
  }
  function scare(power) {
    for (let i = 0; i < fishCount; i++) {
      const a = Math.random() * 6.28, b = (Math.random() - 0.5) * 2;
      const s = power * rnd(4, 9);
      F.vx[i] += Math.cos(a) * s;
      F.vy[i] += b * s * 0.5;
      F.vz[i] += Math.sin(a) * s * 0.7;
    }
    for (let i = 0; i < 18; i++) {
      const idx = (Math.random() * BUBBLES) | 0;
      bubblePos[idx * 3] = rnd(-0.8, 0.8) * tank.hx;
      bubblePos[idx * 3 + 1] = -tank.hy * 0.85;
      bubblePos[idx * 3 + 2] = rnd(-0.6, 0.6) * tank.hz;
      bubbleVel[idx] = rnd(2.2, 4.2);
    }
    kickEnv = Math.min(1.4, kickEnv + power * 0.9);
  }

  // ── 布局：缸体铺满容器 ────────────────────────────────────
  function layout() {
    const w = canvas.clientWidth || window.innerWidth;
    const h = canvas.clientHeight || window.innerHeight;
    camera.aspect = w / Math.max(1, h);
    camera.updateProjectionMatrix();
    renderer.setSize(w, h, false);

    // 缸体要「铺满这个 div」：按缸体前表面（z=+hz）那个距离的视锥来反算，
    // 透视下前壁本来就被放大，用中心平面算会小一圈。
    const tanHalf = Math.tan(THREE.MathUtils.degToRad(camera.fov / 2));
    let hy = tanHalf * cam.dist * 0.5;
    let hz = hy * 1.1;
    for (let it = 0; it < 3; it++) {
      const distFront = Math.max(4, cam.dist - hz);
      hy = tanHalf * distFront * 1.12;
      hz = hy * 1.12;
    }
    const distFront = Math.max(4, cam.dist - hz);
    tank.hy = hy;
    tank.hz = hz;
    tank.hx = tanHalf * distFront * camera.aspect * 1.06;

    surface.scale.set(tank.hx * 2, tank.hz * 2, 1);
    surface.position.set(0, tank.hy, 0);
    backWall.scale.set(tank.hx * 2, tank.hy * 2, 1);
    backWall.position.set(0, 0, -tank.hz);
    sideL.scale.set(tank.hz * 2, tank.hy * 2, 1);
    sideL.position.set(-tank.hx, 0, 0);
    sideR.scale.set(tank.hz * 2, tank.hy * 2, 1);
    sideR.position.set(tank.hx, 0, 0);
    floor.scale.set(tank.hx * 2, tank.hz * 2, 1);
    floor.position.set(0, -tank.hy, 0);
    desk.scale.set(tank.hx * 12, tank.hz * 14, 1);
    desk.position.set(0, -tank.hy - 0.35, tank.hz * 1.5);
    glass.scale.set(tank.hx * 2, tank.hy * 2, tank.hz * 2);
    edges.scale.set(tank.hx * 2, tank.hy * 2, tank.hz * 2);
    sheen.scale.set(tank.hx * 2.02, tank.hy * 2.02, 1);
    sheen.position.set(0, 0, tank.hz * 0.999);

    fishScale = Math.min(tank.hy, tank.hx) / 8.5;
    bubbleMat.size = Math.max(0.14, fishScale * 0.2);

    const area = (w * h) / (1280 * 720);
    if (bodyMesh) {
      const want = clamp(Math.round(40 * clamp(area, 0.5, 1.6)), FISH_MIN, FISH_MAX);
      if (Math.abs(want - fishCount) > 6) buildFish(want);
    }
    buildRocks();
    buildWeeds();
    for (let i = 0; i < fishCount; i++) {
      F.px[i] = clamp(F.px[i], -tank.hx * 0.9, tank.hx * 0.9);
      F.py[i] = clamp(F.py[i], -tank.hy * 0.85, tank.hy * 0.85);
      F.pz[i] = clamp(F.pz[i], -tank.hz * 0.9, tank.hz * 0.9);
    }
    placeCamera();
  }

  function placeCamera() {
    const d = cam.dist;
    camera.position.set(
      Math.sin(cam.yaw) * d,
      Math.sin(cam.pitch) * d + tank.hy * 0.06,
      Math.cos(cam.yaw) * Math.cos(cam.pitch) * d
    );
    camera.lookAt(0, 0, 0);
  }

  // ── 鱼群模拟 ──────────────────────────────────────────────
  function stepFish(dt) {
    const n = fishCount;
    const e = energy;
    const unit = Math.min(tank.hx, tank.hy);
    const baseSpeed = unit * (0.30 + e * 0.34) + 0.4;
    const minSpeed = baseSpeed * 0.5;
    const maxSpeed = baseSpeed * 1.75;
    const perception = unit * (0.34 + (1 - e) * 0.06);
    const avoidance = unit * 0.11;
    const p2 = perception * perception, a2 = avoidance * avoidance;
    const marginX = tank.hx * 0.14, marginY = tank.hy * 0.16, marginZ = tank.hz * 0.16;
    const fearR = unit * 0.34;
    const foodR = unit * 1.1;

    for (let i = 0; i < n; i++) {
      let ax = 0, ay = 0, az = 0;
      let cx = 0, cy = 0, cz = 0, hx = 0, hy = 0, hz = 0, nbr = 0;

      for (let j = 0; j < n; j++) {
        if (i === j) continue;
        const dx = F.px[j] - F.px[i], dy = F.py[j] - F.py[i], dz = F.pz[j] - F.pz[i];
        const d2 = dx * dx + dy * dy + dz * dz;
        if (d2 < p2) {
          nbr++;
          const iv = 1 / (Math.sqrt(F.vx[j] * F.vx[j] + F.vy[j] * F.vy[j] + F.vz[j] * F.vz[j]) || 1);
          hx += F.vx[j] * iv; hy += F.vy[j] * iv; hz += F.vz[j] * iv;
          cx += dx; cy += dy; cz += dz;
          if (d2 < a2) {
            const d = Math.sqrt(d2) || 0.001;
            const w = 1 - d / avoidance;
            ax -= dx / d * w; ay -= dy / d * w; az -= dz / d * w;
          }
        }
      }
      if (nbr > 0) {
        ax += (hx / nbr) * 0.85; ay += (hy / nbr) * 0.85; az += (hz / nbr) * 0.85;
        ax += (cx / nbr) * 0.5; ay += (cy / nbr) * 0.5; az += (cz / nbr) * 0.5;
      }
      ax *= 2.0; ay *= 2.0; az *= 1.8;

      // 缸壁避让
      if (F.px[i] > tank.hx - marginX) ax -= (F.px[i] - (tank.hx - marginX)) * 3.6;
      if (F.px[i] < -tank.hx + marginX) ax += ((-tank.hx + marginX) - F.px[i]) * 3.6;
      if (F.py[i] > tank.hy - marginY) ay -= (F.py[i] - (tank.hy - marginY)) * 3.6;
      if (F.py[i] < -tank.hy + marginY) ay += ((-tank.hy + marginY) - F.py[i]) * 3.6;
      if (F.pz[i] > tank.hz * 0.42) az -= (F.pz[i] - tank.hz * 0.42) * 3.0;
      if (F.pz[i] < -tank.hz + marginZ) az += ((-tank.hz + marginZ) - F.pz[i]) * 3.0;

      // 鼠标：靠近就散开
      if (pointer.active) {
        const dx = F.px[i] - pointer.x, dy = F.py[i] - pointer.y, dz = F.pz[i];
        const d2 = dx * dx + dy * dy + dz * dz * 0.5;
        if (d2 < fearR * fearR) {
          const d = Math.sqrt(d2) || 0.001;
          const f = (1 - d / fearR) * unit * 3.2;
          ax += (dx / d) * f; ay += (dy / d) * f; az += (dz / d) * f * 0.6;
        }
      }

      // 食物：最近的颗粒把鱼拽过去
      let best = Infinity, bx = 0, by = 0, bz = 0;
      for (let k = 0; k < foods.length; k++) {
        const m = foods[k].mesh.position;
        const dx = m.x - F.px[i], dy = m.y - F.py[i], dz = m.z - F.pz[i];
        const d2 = dx * dx + dy * dy + dz * dz;
        if (d2 < best) { best = d2; bx = dx; by = dy; bz = dz; }
      }
      if (best < foodR * foodR) {
        const d = Math.sqrt(best) || 0.001;
        const f = (1 - d / foodR) * unit * 2.6;
        ax += (bx / d) * f; ay += (by / d) * f; az += (bz / d) * f;
      }

      const alen = Math.sqrt(ax * ax + ay * ay + az * az) || 1;
      const amax = maxSpeed * 3.2;
      if (alen > amax) { ax *= amax / alen; ay *= amax / alen; az *= amax / alen; }

      F.vx[i] += ax * dt; F.vy[i] += ay * dt; F.vz[i] += az * dt;
      let sp = Math.sqrt(F.vx[i] * F.vx[i] + F.vy[i] * F.vy[i] + F.vz[i] * F.vz[i]) || 0.0001;
      const tgt = clamp(sp, minSpeed, maxSpeed);
      if (Math.abs(tgt - sp) > 0.001) {
        F.vx[i] *= tgt / sp; F.vy[i] *= tgt / sp; F.vz[i] *= tgt / sp;
        sp = tgt;
      }

      F.px[i] = clamp(F.px[i] + F.vx[i] * dt, -tank.hx, tank.hx);
      F.py[i] = clamp(F.py[i] + F.vy[i] * dt, -tank.hy, tank.hy);
      F.pz[i] = clamp(F.pz[i] + F.vz[i] * dt, -tank.hz, tank.hz);

      // 转弯时侧倾，游起来才像鱼
      const turnAmt = ((F.vx[i] * az - F.vz[i] * ax) / (sp * sp + 1)) * 0.55;
      F.roll[i] += (clamp(turnAmt, -0.55, 0.55) - F.roll[i]) * Math.min(1, dt * 6);

      // 吃到食物
      if (best < 0.36 && foods.length) {
        for (let k = 0; k < foods.length; k++) {
          const m = foods[k].mesh.position;
          const dx = m.x - F.px[i], dy = m.y - F.py[i], dz = m.z - F.pz[i];
          if (dx * dx + dy * dy + dz * dz < 0.5) {
            scene.remove(m);
            foods.splice(k, 1);
            addRipple(F.px[i], F.py[i], F.pz[i]);
            break;
          }
        }
      }
    }
  }

  function applyFish(t) {
    if (!bodyMesh || !tailMesh) return;
    for (let i = 0; i < fishCount; i++) {
      tmpV.set(F.vx[i], F.vy[i], F.vz[i]);
      if (tmpV.lengthSq() < 0.0001) tmpV.set(0, 0, 1);
      tmpV.normalize();
      tmpQ.setFromUnitVectors(Z_AXIS, tmpV);
      if (F.roll[i]) {
        tmpQ2.setFromAxisAngle(Z_AXIS, F.roll[i]);
        tmpQ.multiply(tmpQ2);
      }
      const s = F.size[i] * fishScale;
      tmpP.set(F.px[i], F.py[i], F.pz[i]);
      tmpS.set(s, s, s);
      tmpM.compose(tmpP, tmpQ, tmpS);
      bodyMesh.setMatrixAt(i, tmpM);

      const wag = Math.sin(t * (5.4 + F.size[i]) + F.phase[i]) * 0.45;
      tmpM3.makeTranslation(0, 0, -0.34);
      tmpM2.copy(tmpM).multiply(tmpM3);
      tmpQ2.setFromAxisAngle(Y_AXIS, wag);
      tmpM3.makeRotationFromQuaternion(tmpQ2);
      tmpM2.multiply(tmpM3);
      tailMesh.setMatrixAt(i, tmpM2);
    }
    bodyMesh.instanceMatrix.needsUpdate = true;
    tailMesh.instanceMatrix.needsUpdate = true;
  }

  // ── 主循环 ────────────────────────────────────────────────
  function tick(now) {
    requestAnimationFrame(tick);
    if (!last) last = now;
    let dt = (now - last) / 1000;
    last = now;
    if (!(dt > 0)) dt = 0.016;
    dt = Math.min(dt, 0.05);
    if (document.hidden) return;

    elapsed += dt;
    const step = dt * (paused ? 0.22 : 1);

    energy += (targetEnergy - energy) * Math.min(1, dt * 3);
    kickEnv *= Math.max(0, 1 - dt * 2.6);

    cam.yaw += (cam.tyaw - cam.yaw) * Math.min(1, dt * 4);
    cam.pitch += (cam.tpitch - cam.pitch) * Math.min(1, dt * 4);
    placeCamera();

    const sub = Math.min(3, Math.max(1, Math.ceil(step / 0.02)));
    for (let s = 0; s < sub; s++) stepFish(step / sub);
    applyFish(elapsed);

    for (let i = foods.length - 1; i >= 0; i--) {
      const f = foods[i];
      f.mesh.position.y -= f.vy * dt * 5;
      f.mesh.rotation.y += dt * 2;
      if (Math.random() < dt * 1.6) {
        const idx = (Math.random() * BUBBLES) | 0;
        bubblePos[idx * 3] = f.mesh.position.x;
        bubblePos[idx * 3 + 1] = f.mesh.position.y;
        bubblePos[idx * 3 + 2] = f.mesh.position.z;
        bubbleVel[idx] = rnd(1.2, 2.2);
      }
      f.life -= dt;
      if (f.life <= 0 || f.mesh.position.y < -tank.hy) {
        scene.remove(f.mesh);
        foods.splice(i, 1);
      }
    }

    const bSpeed = 0.5 + energy * 1.3 + kickEnv * 2.0;
    for (let i = 0; i < BUBBLES; i++) {
      bubblePos[i * 3 + 1] += bubbleVel[i] * bSpeed * dt;
      bubblePos[i * 3] += Math.sin(elapsed * 1.5 + bubbleSeed[i]) * dt * 0.22;
      if (bubblePos[i * 3 + 1] > tank.hy) {
        bubblePos[i * 3] = rnd(-0.9, 0.9) * tank.hx;
        bubblePos[i * 3 + 1] = -tank.hy;
        bubblePos[i * 3 + 2] = rnd(-0.8, 0.8) * tank.hz;
        bubbleVel[i] = rnd(0.5, 1.5);
      }
    }
    bubbleGeo.attributes.position.needsUpdate = true;

    for (let i = 0; i < ripples.length; i++) {
      const r = ripples[i];
      if (r.life <= 0) continue;
      r.life -= dt * 1.6;
      const p = 1 - Math.max(0, r.life);
      r.sprite.scale.setScalar((0.7 + p * 2.4) * fishScale);
      r.sprite.material.opacity = Math.max(0, r.life) * 0.7;
      if (r.life <= 0) r.sprite.visible = false;
    }

    waterUniforms.uTime.value = elapsed;
    waterUniforms.uEnergy.value = energy;
    waterUniforms.uKick.value = kickEnv;
    weedUniforms.uTime.value = elapsed;
    weedUniforms.uEnergy.value = energy;

    key.intensity = 1.1 + energy * 0.55;
    topLight.intensity = 0.9 + energy * 0.9 + kickEnv * 0.5;
    edgeMat.opacity = 0.26 + energy * 0.2;

    renderer.render(scene, camera);
  }

  // ── 与父页面通讯 ──────────────────────────────────────────
  function setLevels(arr) {
    let sum = 0;
    const n = Math.min(levels.length, arr.length);
    for (let i = 0; i < n; i++) {
      const v = clamp(Number(arr[i]) || 0, 0, 1);
      levels[i] = v;
      sum += v;
    }
    targetEnergy = clamp(sum / Math.max(1, n), 0, 1);
  }
  window.addEventListener('message', function (e) {
    if (e.origin !== location.origin) return;
    const d = e.data;
    if (!d || d.type !== 'mp-aquarium') return;
    if (Array.isArray(d.levels)) setLevels(d.levels);
    if (typeof d.energy === 'number') targetEnergy = clamp(d.energy, 0, 1);
    if (typeof d.kick === 'number') {
      const k = clamp(d.kick, 0, 1);
      if (k > 0.55 && k > kickPrev + 0.12) scare(0.5 + k * 0.6);
      kickPrev = k;
    }
    if (typeof d.playing === 'boolean') {
      playing = d.playing;
      paused = !d.playing;
      if (playing) last = 0;
    }
    if (d.reset) {
      targetEnergy = 0; kickEnv = 0; kickPrev = 0;
      foods.splice(0).forEach(function (f) { scene.remove(f.mesh); });
    }
  });

  // ── 启动 ──────────────────────────────────────────────────
  buildFish(40);
  buildRocks();
  buildWeeds();
  layout();
  applyFish(0);
  if (window.ResizeObserver) new ResizeObserver(function () { layout(); }).observe(canvas);
  window.addEventListener('resize', layout);
  requestAnimationFrame(tick);

  window.__aquarium = {
    scene: scene, camera: camera, tank: tank, fish: F, foods: foods,
    drop: dropFood, scare: scare, layout: layout
  };
})();
