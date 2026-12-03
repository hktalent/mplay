/* mplay · WebGL 全屏频谱（v2.4.3）
 *
 * 不引入 three.js：一个全屏三角形 + 一个 fragment shader，把 48 段频谱
 * 压成 16 段 uniform，实时驱动 7 个场景。这样单文件、离线、零依赖，
 * 桌面壳和浏览器都能跑；WebGL2 不可用时由 Spectrum.build 回退到 Neon。
 *
 * 场景：
 *   wspark    节奏跳舞 1 · 霓虹舞台
 *   wwater    节奏跳舞 2 · 水光舞台
 *   worb      酷波球 · 流体球
 *   wfog      节奏云雾 · 体积雾
 *   wbloomsel 选择性辉光
 *   wbloom    电影泛光
 *   wlinks    粒子链 · 连动星链
 */
(function (global) {
  'use strict';

  const STYLES = ['wspark', 'wwater', 'worb', 'wfog', 'wbloomsel', 'wbloom', 'wlinks'];
  const BANDS = 16;

  const VERT = `#version 300 es
in vec2 aPos;
out vec2 vUv;
void main() {
  vUv = aPos * 0.5 + 0.5;
  gl_Position = vec4(aPos, 0.0, 1.0);
}`;

  const FRAG = `#version 300 es
precision highp float;
in vec2 vUv;
out vec4 fragColor;

uniform vec2  uRes;
uniform float uTime;
uniform float uMode;
uniform float uEnergy;
uniform float uPeak;
uniform float uBeat;
uniform float uKick;
uniform float uSnare;
uniform float uHat;
uniform float uPunch;
uniform float uFlux;
uniform float uBands[16];
uniform vec3  uC1;
uniform vec3  uC2;

float hash21(vec2 p) {
  p = fract(p * vec2(123.34, 456.21));
  p += dot(p, p + 45.32);
  return fract(p.x * p.y);
}

float noise(vec2 p) {
  vec2 i = floor(p);
  vec2 f = fract(p);
  f = f * f * (3.0 - 2.0 * f);
  float a = hash21(i);
  float b = hash21(i + vec2(1.0, 0.0));
  float c = hash21(i + vec2(0.0, 1.0));
  float d = hash21(i + vec2(1.0, 1.0));
  return mix(mix(a, b, f.x), mix(c, d, f.x), f.y);
}

float fbm(vec2 p) {
  float v = 0.0;
  float a = 0.5;
  mat2 rot = mat2(0.80, 0.60, -0.60, 0.80);
  for (int i = 0; i < 5; i++) {
    v += a * noise(p);
    p = rot * p * 2.03 + 11.7;
    a *= 0.5;
  }
  return v;
}

vec3 pal(float t) {
  return mix(uC1, uC2, clamp(t, 0.0, 1.0));
}

float sdCircle(vec2 p, float r) {
  return length(p) - r;
}

float lineDist(vec2 p, vec2 a, vec2 b) {
  vec2 pa = p - a;
  vec2 ba = b - a;
  float h = clamp(dot(pa, ba) / max(dot(ba, ba), 1e-5), 0.0, 1.0);
  return length(pa - ba * h);
}

float glow(float d, float k) {
  return exp(-max(d, 0.0) * k);
}

vec3 danceStage(vec2 uv, float asp) {
  vec2 p = (uv - 0.5) * vec2(asp, 1.0);
  p.x += sin(uTime * 0.32) * 0.018;
  float horizon = -0.055;
  float beat = uEnergy;

  vec3 col = mix(vec3(0.006, 0.004, 0.018), vec3(0.035, 0.008, 0.070), uv.y);
  col += pal(0.55) * 0.012;

  vec2 sunP = vec2(0.0, 0.085);
  float sunR = 0.155 + 0.032 * beat + 0.10 * uBeat + 0.022 * uPunch;
  float dSun = length(p - sunP);
  float sun = smoothstep(sunR, sunR - 0.012, dSun);
  float stripes = step(0.48, fract((p.y - sunP.y + sunR) * 32.0 - uTime * 0.35));
  sun *= mix(1.0, stripes, smoothstep(0.20, -0.02, p.y));
  vec3 sunCol = mix(vec3(1.0, 0.30, 0.10), vec3(1.0, 0.90, 0.45), smoothstep(-0.05, 0.25, p.y - sunP.y));
  col += sunCol * sun * (1.4 + 0.8 * uPeak);
  col += pal(0.9) * glow(dSun - sunR, 5.0) * (0.15 + 0.45 * uPeak);

  // 围绕太阳的环形频谱
  vec2 ap = p - sunP;
  float ang = atan(ap.y, ap.x);
  float sector = floor((ang + 3.1415926) / 6.2831853 * 16.0);
  float band = uBands[int(clamp(sector, 0.0, 15.0))];
  float lr = sunR + 0.018 + band * 0.24;
  float ringBar = smoothstep(0.012, 0.0, abs(ang - 1.5707963)) * 0.0;
  float radial = step(sunR + 0.01, length(ap)) * step(length(ap), lr);
  float angLine = abs(fract((ang + 3.1415926) / 6.2831853 * 16.0) - 0.5);
  col += pal(0.95) * radial * smoothstep(0.48, 0.5, angLine) * (0.18 + band * 0.95 + 0.25 * uPunch);

  // 地面透视网格
  if (p.y < horizon) {
    float depth = max(horizon - p.y, 0.002);
    float z = (1.0 + 0.28 * uBeat + 0.08 * uPunch) / (depth + 0.018);
    float x = p.x * z * 1.25;
    float lx = abs(fract(x * 1.1 + 0.5) - 0.5);
    float lz = abs(fract(z * 0.72 - uTime * 0.28) - 0.5);
    float w = 0.018 + depth * 0.02;
    float grid = smoothstep(w, 0.0, lx) + smoothstep(w, 0.0, lz);
    float fade = smoothstep(0.0, 0.20, depth) * (1.0 - smoothstep(0.16, 0.42, depth));
    vec3 gc = mix(pal(0.1), pal(0.95), smoothstep(horizon, -0.35, p.y));
    col += gc * grid * fade * (0.45 + 1.15 * beat + 0.55 * uPunch);
  }

  float hz = smoothstep(0.018, 0.0, abs(p.y - horizon));
  col += pal(0.9) * hz * (0.5 + 2.2 * beat + 0.9 * uKick);
  col += pal(0.2) * glow(abs(p.y - horizon), 16.0) * 0.35;

  // 前景光带：随低频向上扫
  float lowBand = uBands[0] + uBands[1] + uBands[2];
  col += pal(0.0) * smoothstep(0.55, 0.0, abs(uv.y - (0.78 - lowBand * 0.25))) * 0.08;

  col *= 1.0 - 0.32 * length(uv - 0.5);
  return col;
}

vec3 waterStage(vec2 uv, float asp) {
  // uv.y 在 WebGL 里是下 0 上 1；水面应该在下方，这里先翻成数学坐标
  vec2 p = vec2((uv.x - 0.5) * asp, 0.5 - uv.y);
  float horizon = -0.02;
  float beat = uEnergy;
  vec3 col = mix(vec3(0.004, 0.006, 0.020), vec3(0.020, 0.018, 0.060), uv.y);

  if (p.y > horizon) {
    // 水面：多层噪声波纹 + 镜面竖光
    float depth = p.y - horizon;
    vec2 q = vec2(p.x * (1.0 + depth * 0.5), depth * 8.0 - uTime * 0.9);
    float n1 = fbm(q * 2.4);
    float n2 = fbm(q * 4.8 + vec2(17.0, -uTime * 0.4));
    float wave = sin(depth * 40.0 + n1 * 7.0 + uTime * 2.2) * 0.5 + 0.5;
    float ripple = smoothstep(0.58, 0.92, n1 * 0.55 + n2 * 0.45 + beat * 0.22 + uPunch * 0.05);
    vec3 deep = mix(vec3(0.005, 0.016, 0.045), pal(0.0) * 0.22, 0.35);
    vec3 shallow = mix(vec3(0.015, 0.040, 0.080), pal(0.9), 0.50);
    col = mix(deep, shallow, smoothstep(0.0, 0.55, depth));
    col += pal(0.95) * ripple * (0.18 + 0.55 * wave) * (0.45 + beat + 0.55 * uPunch);
    float glint = pow(max(0.0, 1.0 - abs(abs(p.x) - 0.06 - 0.02 * sin(uTime * 1.3)) ), 8.0);
    col += pal(0.0) * glint * (0.2 + 0.9 * uPeak) * smoothstep(0.0, 0.5, depth);
    // 太阳在水面的倒影柱 + 横向波带
    float refl = exp(-abs(p.x) * 16.0) * (0.35 + 0.25 * sin(depth * 38.0 - uTime * 2.0));
    col += mix(vec3(1.0, 0.30, 0.08), pal(0.9), 0.35) * refl * (0.22 + 0.35 * uPeak);
    float waveBand = smoothstep(0.72, 0.98, sin(depth * 52.0 + n1 * 4.8 + uTime * 1.7) * 0.5 + 0.5);
    col += pal(0.95) * waveBand * 0.06 * smoothstep(0.0, 0.35, depth);
  } else {
    // 天空 + 远处频带灯柱
    vec2 sunW = vec2(-0.02, horizon + 0.025);
    float sunD = length(p - sunW);
    float sun = 1.0 - smoothstep(0.105 + 0.030 * uBeat, 0.130 + 0.030 * uBeat, sunD);
    col += mix(vec3(1.0, 0.28, 0.08), vec3(1.0, 0.86, 0.42), smoothstep(-0.06, 0.12, p.y - horizon)) * sun * (0.75 + 0.35 * uPeak);
    col += pal(0.9) * glow(sunD, 5.0) * (0.18 + 0.35 * uPeak);
    for (int i = 0; i < 16; i++) {
      float x = -0.46 + float(i) * 0.061;
      float h = 0.02 + uBands[i] * 0.30;
      float d = abs(p.x - x);
      float pillar = smoothstep(0.012, 0.0, d) * smoothstep(horizon, horizon - h, p.y);
      col += pal(float(i) / 15.0) * pillar * (0.15 + uBands[i] * 0.75);
    }
    vec2 sunP = vec2(0.0, -0.005);
    col += pal(0.1) * glow(length(p - sunP), 4.0) * (0.15 + 0.55 * uPeak);
    col += pal(0.9) * smoothstep(0.20, 0.0, abs(p.y - horizon)) * 0.25;
  }

  float hz = smoothstep(0.012 + 0.010 * uBeat, 0.0, abs(p.y - horizon));
  col += pal(0.95) * hz * (0.4 + 1.8 * beat + 1.4 * uBeat + 0.7 * uPunch);
  col *= 1.0 - 0.30 * length(uv - 0.5);
  return col;
}

vec3 orbStage(vec2 uv, float asp) {
  vec2 p = (uv - 0.5) * vec2(asp, 1.0);
  float beat = uEnergy;
  vec3 col = vec3(0.004, 0.004, 0.012);
  col += pal(0.6) * glow(length(p), 3.5) * (0.10 + 0.35 * beat);

  vec2 c = vec2(0.0, 0.015);
  vec2 q = p - c;
  float baseR = 0.285 + 0.018 * uPeak + 0.008 * sin(uTime * 1.7) + 0.055 * uBeat + 0.018 * uPunch;
  float r = length(q);
  float z = sqrt(max(0.0, 1.0 - (r * r) / (baseR * baseR)));

  if (r < baseR) {
    float a = atan(q.y, q.x);
    float swirl = a + uTime * 0.22 + fbm(q * 7.0 + uTime * 0.18) * 2.4;
    vec2 sp = vec2(cos(swirl), sin(swirl)) * (r / baseR * 2.3);
    float n = fbm(sp * 2.2 + vec2(uTime * 0.12, -uTime * 0.18));
    float n2 = fbm(sp * 5.0 - vec2(uTime * 0.30, uTime * 0.10));
    float bands = uBands[int(clamp((a + 3.1415926) / 6.2831853 * 16.0, 0.0, 15.0))];
    vec3 body = mix(vec3(0.010, 0.008, 0.030), pal(0.055), 0.55 + n * 0.40);
    body = mix(body, pal(0.965), pow(n2, 2.0) * (0.45 + bands * 0.45));
    body += pal(0.08) * pow(max(0.0, 1.0 - r / baseR), 3.0) * 0.18;
    float light = 0.35 + 0.65 * max(0.0, q.x * 0.55 - q.y * 0.42 + z * 0.90);
    float spec = pow(max(0.0, q.x * 0.22 - q.y * 0.30 + z * 0.92), 18.0);
    col = body * (0.28 + 0.95 * light) * (0.70 + 0.55 * beat + 0.25 * uPunch);
    col += pal(0.965) * spec * (0.55 + 0.45 * uPeak);
    col += pal(0.0) * pow(z, 3.0) * (0.06 + 0.16 * uPeak);
  }

  float rim = smoothstep(0.020, 0.0, abs(r - baseR));
  col += pal(0.95) * rim * (0.45 + 0.65 * beat + 0.30 * uPunch);
  col += pal(0.2) * glow(abs(r - baseR), 9.0) * (0.16 + 0.30 * uPeak);

  // 轨道粒子：半径和亮度吃频谱
  for (int i = 0; i < 16; i++) {
    float fi = float(i);
    float a = fi * 0.3927 + uTime * (0.18 + 0.05 * fi / 16.0);
    float rr = baseR + 0.055 + uBands[i] * 0.12 + 0.015 * sin(uTime + fi) + 0.012 * uKick;
    vec2 pp = c + vec2(cos(a), sin(a)) * rr;
    float d = length(p - pp);
    float pglow = (0.0006 + uBands[i] * 0.0010) / (d * d + 0.0024);
    col += pal(float(i) / 15.0) * min(pglow, 0.34);
  }

  col *= 1.0 - 0.30 * length(uv - 0.5);
  return col;
}

vec3 fogStage(vec2 uv, float asp) {
  vec2 p = (uv - 0.5) * vec2(asp, 1.0);
  float beat = uEnergy;
  vec3 col = vec3(0.003, 0.005, 0.012);

  // 4 层伪体积雾：每层不同相位，合成厚度
  float acc = 0.0;
  for (int i = 0; i < 4; i++) {
    float fi = float(i);
    vec2 q = p * (1.4 + fi * 0.18) + vec2(-uTime * 0.035, uTime * 0.02);
    q.y += fi * 0.12;
    float n = fbm(q * 2.0 + fi * 3.7);
    float layer = smoothstep(0.36, 0.78, n + 0.18 * beat + 0.05 * uBeat + 0.03 * uPunch - 0.04 * fi);
    acc += layer * (1.0 - fi / 5.0) * 0.62;
  }
  float cloud = min(acc, 1.0);

  vec2 c = vec2(0.05, 0.10);
  col += pal(0.5) * glow(length(p - c), 3.0) * (0.10 + 0.35 * beat);
  col += pal(0.9) * cloud * (0.18 + 0.75 * beat + 0.35 * uPunch);
  col += pal(0.0) * pow(cloud, 3.0) * 0.35;
  // 节拍不是把整片雾提亮，而是在雾心打一束脉冲光
  col += pal(0.95) * exp(-length(p - vec2(0.0, 0.12)) * 2.2) * (uBeat * 0.42 + uPunch * 0.12);

  // 顶部斜射光
  float shaft = 0.0;
  for (int i = 0; i < 4; i++) {
    float fi = float(i);
    float x = -0.40 + fi * 0.26 + sin(uTime * 0.2 + fi) * 0.04;
    shaft += glow(abs(p.x - x + p.y * 0.45), 18.0) * (0.25 + 0.22 * uBands[i * 3]);
  }
  col += pal(0.95) * shaft * (0.25 + 0.35 * uPeak);

  float low = uBands[0] + uBands[1] + uBands[2];
  col += pal(0.1) * smoothstep(0.42, 0.0, abs(uv.y - (0.68 - low * 0.25))) * 0.08;
  col *= 1.0 - 0.34 * length(uv - 0.5);
  return col;
}

vec3 bloomSelective(vec2 uv, float asp) {
  vec2 p = (uv - 0.5) * vec2(asp, 1.0);
  float beat = uEnergy;
  vec3 col = vec3(0.002, 0.003, 0.007);
  col += pal(0.6) * 0.02;

  // 只给主环和月牙加辉光，背景几何保持干净
  vec2 c0 = vec2(-0.10, 0.02);
  vec2 c1 = vec2(0.16, -0.05);
  float r0 = 0.17 + 0.02 * uPeak + 0.040 * uBeat + 0.012 * uPunch;
  float r1 = 0.10 + 0.02 * uBands[5];

  float d0 = abs(length(p - c0) - r0);
  float ring0 = smoothstep(0.004, 0.0, d0);
  col += pal(0.95) * ring0 * (1.4 + 0.9 * uPeak);
  col += pal(0.9) * glow(d0, 22.0) * (0.55 + 1.6 * beat + 1.2 * uBeat + 0.6 * uPunch);

  float d1 = abs(length(p - c1) - r1);
  float ring1 = smoothstep(0.003, 0.0, d1);
  col += pal(0.2) * ring1 * 1.2;
  // 第二环只给一点边缘光，不参与大范围 bloom
  col += pal(0.2) * glow(d1, 55.0) * 0.22;

  // 月牙
  vec2 q = p - vec2(0.10, 0.18);
  float outer = length(q) - 0.105;
  float inner = length(q - vec2(0.035, -0.010)) - 0.098;
  float moon = smoothstep(0.003, 0.0, abs(max(outer, -inner)));
  col += pal(0.0) * moon * 0.9;

  // 星点
  for (int i = 0; i < 18; i++) {
    float fi = float(i);
    vec2 sp = vec2(cos(fi * 2.2 + uTime * 0.03), sin(fi * 1.7 - uTime * 0.05)) * (0.25 + 0.13 * fract(fi * 0.618));
    float d = length(p - sp);
    col += pal(fract(fi * 0.37)) * 0.0008 / (d * d + 0.0008) * (0.3 + uBands[i % 16]);
  }

  // 横向光斑：only one streak
  float streak = smoothstep(0.010, 0.0, abs(p.y - c0.y - 0.01)) * smoothstep(0.36, 0.0, abs(p.x - c0.x));
  col += pal(0.1) * streak * 0.14 * (0.4 + uPeak);

  col *= 1.0 - 0.30 * length(uv - 0.5);
  return col;
}

vec3 bloomStage(vec2 uv, float asp) {
  vec2 p = (uv - 0.5) * vec2(asp, 1.0);
  float beat = uEnergy;
  vec3 col = vec3(0.004, 0.003, 0.012);

  // 8 个漂浮光团：面积随频带呼吸，软焦 + 亮核 + 大范围 halation
  // 噪声场只算一次，各光团复用不同相位，避免 8 次 fbm
  float field = fbm(p * 3.6 + vec2(0.0, uTime * 0.10));
  for (int i = 0; i < 8; i++) {
    float fi = float(i);
    vec2 c = vec2(
      0.34 * sin(uTime * (0.10 + fi * 0.012) + fi * 1.63),
      0.20 * cos(uTime * (0.08 + fi * 0.016) + fi * 2.17) + 0.02
    );
    float r = 0.055 + uBands[i * 2] * 0.075 + 0.012 * sin(uTime * 0.9 + fi) + 0.035 * uBeat + 0.014 * uPunch;
    float d = length(p - c);
    float n = field;
    vec3 bc = mod(fi, 2.0) < 1.0 ? pal(0.04) : pal(0.965);
    float body = smoothstep(r + 0.035, r - 0.015, d) * (0.30 + 0.70 * n);
    float core = glow(d, 38.0) * (0.35 + 0.75 * beat + 0.60 * uBeat + 0.40 * uPunch);
    float halo = glow(d - r, 3.6) * 0.20;
    col += bc * (body * (0.34 + 0.75 * beat + 0.30 * uPunch) + core * 0.55 + halo * (0.25 + 0.55 * beat));
  }

  // 频谱只保留很低的丝带，别抢光团
  for (int i = 0; i < 16; i++) {
    float x = -0.44 + float(i) * 0.0587;
    float h = 0.015 + uBands[i] * 0.16;
    float d = abs(p.x - x);
    float ribbon = smoothstep(0.011, 0.0, d) * smoothstep(0.0, -h, p.y - 0.30);
    vec3 rc = mod(float(i), 2.0) < 1.0 ? pal(0.04) : pal(0.965);
    col += rc * ribbon * (0.04 + uBands[i] * 0.10);
  }

  // 横向镜头光斑
  float flare = smoothstep(0.34, 0.0, abs(p.x - 0.05)) * glow(abs(p.y + 0.02), 18.0);
  col += pal(0.96) * flare * (0.18 + 0.35 * uPeak);

  col *= 1.0 - 0.34 * length(uv - 0.5);
  return col;
}

vec2 linkNode(float fi, float t, float beat) {
  float a = fi * 0.5236 + t * 0.08;
  float rr = 0.22 + 0.09 * sin(t * 0.5 + fi * 1.3) + 0.090 * beat + 0.025 * uPunch;
  return vec2(cos(a), sin(a)) * rr + vec2(0.0, 0.015);
}

vec3 linksStage(vec2 uv, float asp) {
  vec2 p = (uv - 0.5) * vec2(asp, 1.0);
  float t = uTime;
  float beat = uEnergy;
  vec3 col = vec3(0.003, 0.004, 0.010);
  col += pal(0.5) * glow(length(p), 3.0) * (0.08 + 0.25 * beat);

  const int N = 12;
  for (int i = 0; i < N; i++) {
    float fi = float(i);
    vec2 a = linkNode(fi, t, beat);
    vec2 b = linkNode(mod(fi + 1.0, 12.0), t, beat);
    float dBand = uBands[i];
    float seg = lineDist(p, a, b);
    float line = smoothstep(0.007, 0.0015, seg);
    float spark = 0.0;
    float travel = fract(t * 0.55 + fi * 0.083);
    vec2 s = mix(a, b, travel);
    spark = glow(length(p - s), 34.0) * (0.4 + dBand * 1.2);
    col += pal(float(i) / 11.0) * line * (0.25 + dBand * 0.9 + 0.2 * uPunch);
    col += pal(0.95) * spark * 0.55;

    float dNode = length(p - a);
    float nodeR = 0.008 + dBand * 0.012 + 0.022 * uBeat + 0.008 * uPunch;
    col += pal(float(i) / 11.0) * smoothstep(nodeR, 0.0, dNode) * (0.8 + uPeak);
    col += pal(0.95) * glow(dNode - nodeR, 26.0) * (0.20 + dBand * 0.55 + 0.15 * uPunch);
  }

  // 星尘：小点，而不是一块块方格
  vec2 g = p * 92.0;
  vec2 gf = fract(g) - 0.5;
  float star = hash21(floor(g));
  float sd = length(gf);
  col += pal(0.2) * step(0.978, star) * smoothstep(0.48, 0.06, sd) * 0.30;

  col *= 1.0 - 0.32 * length(uv - 0.5);
  return col;
}

void main() {
  float asp = uRes.x / max(uRes.y, 1.0);
  vec3 col;
  if (uMode < 0.5) col = danceStage(vUv, asp);
  else if (uMode < 1.5) col = waterStage(vUv, asp);
  else if (uMode < 2.5) col = orbStage(vUv, asp);
  else if (uMode < 3.5) col = fogStage(vUv, asp);
  else if (uMode < 4.5) col = bloomSelective(vUv, asp);
  else if (uMode < 5.5) col = bloomStage(vUv, asp);
  else col = linksStage(vUv, asp);

  // 全局鼓点：所有场景共享同一层冲击，不靠每个场景各自写死
  col *= 1.0 + 0.30 * uPunch;
  col += pal(0.95) * (0.045 * uKick + 0.018 * uFlux);

  // 胶片颗粒 + 轻微暗角，压住纯色区域的色带
  float grain = (hash21(vUv * uRes + uTime * 0.07) - 0.5) * 0.035;
  col += grain;
  col = max(col, 0.0);
  col = col / (1.0 + col * 1.10);
  fragColor = vec4(col, 1.0);
}`;

  const PALETTES = {
    amber: [[1.0, 0.28, 0.06], [0.30, 0.92, 1.0]],
    green: [[0.10, 1.0, 0.38], [0.72, 1.0, 0.92]],
    blue: [[0.10, 0.45, 1.0], [0.68, 0.38, 1.0]],
    white: [[1.0, 0.97, 0.92], [0.55, 0.82, 1.0]]
  };

  function compile(gl, type, src) {
    const sh = gl.createShader(type);
    gl.shaderSource(sh, src);
    gl.compileShader(sh);
    if (!gl.getShaderParameter(sh, gl.COMPILE_STATUS)) {
      const log = gl.getShaderInfoLog(sh);
      gl.deleteShader(sh);
      throw new Error(log || 'shader compile failed');
    }
    return sh;
  }

  function buildProgram(gl) {
    const vs = compile(gl, gl.VERTEX_SHADER, VERT);
    const fs = compile(gl, gl.FRAGMENT_SHADER, FRAG);
    const p = gl.createProgram();
    gl.attachShader(p, vs);
    gl.attachShader(p, fs);
    gl.linkProgram(p);
    gl.deleteShader(vs);
    gl.deleteShader(fs);
    if (!gl.getProgramParameter(p, gl.LINK_STATUS)) {
      const log = gl.getProgramInfoLog(p);
      gl.deleteProgram(p);
      throw new Error(log || 'program link failed');
    }
    return p;
  }

  function WebGLViz(el, n, style) {
    this.el = el;
    this.n = n;
    this.style = style || 'wspark';
    this.mode = Math.max(0, STYLES.indexOf(this.style));
    this.palette = PALETTES.amber;
    this.playing = false;
    this.fake = false;
    this.raf = 0;
    this.last = new Array(n).fill(0);
    this.beat = 0;
    this.features = { kick: 0, snare: 0, hat: 0, punch: 0, flux: 0 };
    this.t0 = performance.now();
    this.ok = false;

    el.hidden = true;
    el.className = el.className.split(/\s+/).filter(function (c) {
      return c && c.indexOf('viz-') !== 0 && c !== 'viz' && c !== 'art-viz';
    }).join(' ') + ' viz art-viz viz-webgl viz-' + this.style;
    const cv = document.createElement('canvas');
    cv.className = 'viz-canvas';
    el.innerHTML = '';
    el.appendChild(cv);
    this.cv = cv;

    let gl = null;
    try {
      gl = cv.getContext('webgl2', {
        alpha: false,
        antialias: false,
        depth: false,
        stencil: false,
        premultipliedAlpha: false,
        powerPreference: 'high-performance',
        preserveDrawingBuffer: false
      });
    } catch (e) { gl = null; }
    if (!gl) {
      this.failed = true;
      el.hidden = false;
      return;
    }

    try {
      this.program = buildProgram(gl);
    } catch (e) {
      this.failed = true;
      if (global.console && console.error) console.error('[mplay/viz3d]', e);
      return;
    }
    this.gl = gl;
    const vao = gl.createVertexArray();
    gl.bindVertexArray(vao);
    const buf = gl.createBuffer();
    gl.bindBuffer(gl.ARRAY_BUFFER, buf);
    gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 3, -1, -1, 3]), gl.STATIC_DRAW);
    const loc = gl.getAttribLocation(this.program, 'aPos');
    gl.enableVertexAttribArray(loc);
    gl.vertexAttribPointer(loc, 2, gl.FLOAT, false, 0, 0);
    this.vao = vao;

    this.u = {};
    ['uRes', 'uTime', 'uMode', 'uEnergy', 'uPeak', 'uBeat', 'uKick', 'uSnare', 'uHat', 'uPunch', 'uFlux', 'uBands', 'uC1', 'uC2'].forEach(function (k) {
      this.u[k] = gl.getUniformLocation(this.program, k);
    }, this);

    this.resize();
    this.ok = true;
    this.render(this.last);
    const self = this;
    if (global.ResizeObserver) {
      this.ro = new ResizeObserver(function () { self.resize(); });
      this.ro.observe(el);
    }
  }

  WebGLViz.STYLES = STYLES;

  WebGLViz.prototype.resize = function () {
    if (!this.gl || this.failed) return;
    const r = this.el.getBoundingClientRect();
    const dpr = Math.min(1.5, global.devicePixelRatio || 1);
    const w = Math.max(80, Math.round(r.width));
    const h = Math.max(40, Math.round(r.height));
    let scale = dpr;
    const maxPixels = 1100000;
    if (w * h * scale * scale > maxPixels) scale = Math.sqrt(maxPixels / (w * h));
    const cw = Math.max(1, Math.round(w * scale));
    const ch = Math.max(1, Math.round(h * scale));
    if (this.cv.width !== cw || this.cv.height !== ch) {
      this.cv.width = cw;
      this.cv.height = ch;
      this.gl.viewport(0, 0, cw, ch);
    }
    this.w = w; this.h = h; this.cw = cw; this.ch = ch;
    this.render(this.last);
  };

  WebGLViz.prototype.setStyle = function () {};
  WebGLViz.prototype.draw = function (levels, timeData, beat, features) {
    if (typeof beat === 'number') this.beat = beat;
    if (features) this.features = features;
    this.render(levels);
  };
  WebGLViz.prototype.setColor = function (name) {
    this.palette = PALETTES[name] || PALETTES.amber;
    this.render(this.last);
  };
  WebGLViz.prototype.setVisible = function (v) {
    this.el.hidden = !v;
    if (!v) { this.stopFake(); return; }
    this.resize();
    if (!this.playing) this.render(this.last);
  };
  WebGLViz.prototype.setPlaying = function (p) {
    this.playing = !!p;
    if (!p) {
      this.stopFake();
      this.render(this.last);
    } else if (this.fake) {
      this.startFake();
    }
  };
  WebGLViz.prototype.setFake = function (f) {
    this.fake = !!f;
    if (!this.fake) this.stopFake();
    else if (this.playing) this.startFake();
  };
  WebGLViz.prototype.clear = function () {
    this.last = new Array(this.n).fill(0);
    this.beat = 0;
    this.features = { kick: 0, snare: 0, hat: 0, punch: 0, flux: 0 };
    this.render(this.last);
  };

  WebGLViz.prototype.startFake = function () {
    if (this.raf || this.failed) return;
    const self = this;
    const loop = function (t) {
      if (!self.fake || !self.playing || self.el.hidden) { self.raf = 0; return; }
      self.raf = requestAnimationFrame(loop);
      const n = self.n;
      const lv = new Array(n);
      const ph = t / 1000;
      for (let i = 0; i < n; i++) {
        const b = 0.22 + 0.22 * Math.sin(ph * 2.1 + i * 0.55);
        lv[i] = Math.max(0.04, Math.min(1, b + 0.38 * Math.abs(Math.sin(ph * 3.1 + i * 0.9))));
      }
      self.last = lv;
      self.beat = Math.pow(Math.max(0, Math.sin(ph * Math.PI * 2 * 1.25)), 3);
      self.render(lv);
    };
    this.raf = requestAnimationFrame(loop);
  };

  WebGLViz.prototype.stopFake = function () {
    if (this.raf) { cancelAnimationFrame(this.raf); this.raf = 0; }
  };

  WebGLViz.prototype.render = function (levels) {
    const gl = this.gl;
    if (!gl || this.failed) return;
    const src = levels && levels.length ? levels : this.last;
    const bands = new Float32Array(BANDS);
    let energy = 0, peak = 0;
    for (let i = 0; i < BANDS; i++) {
      const lo = Math.floor(i * src.length / BANDS);
      const hi = Math.max(lo + 1, Math.floor((i + 1) * src.length / BANDS));
      let sum = 0, c = 0;
      for (let j = lo; j < hi && j < src.length; j++) { sum += src[j]; c++; }
      const v = c ? sum / c : 0;
      bands[i] = v;
      energy += v;
      if (v > peak) peak = v;
    }
    energy /= BANDS;
    this.last = src;
    gl.useProgram(this.program);
    gl.bindVertexArray(this.vao);
    gl.uniform2f(this.u.uRes, this.cw, this.ch);
    gl.uniform1f(this.u.uTime, (performance.now() - this.t0) / 1000);
    gl.uniform1f(this.u.uMode, this.mode);
    gl.uniform1f(this.u.uEnergy, energy);
    gl.uniform1f(this.u.uPeak, peak);
    gl.uniform1f(this.u.uBeat, this.beat || 0);
    const f = this.features || {};
    gl.uniform1f(this.u.uKick, f.kick || 0);
    gl.uniform1f(this.u.uSnare, f.snare || 0);
    gl.uniform1f(this.u.uHat, f.hat || 0);
    gl.uniform1f(this.u.uPunch, f.punch || 0);
    gl.uniform1f(this.u.uFlux, Math.min(1, (f.flux || 0) * 4));
    gl.uniform1fv(this.u.uBands, bands);
    gl.uniform3fv(this.u.uC1, this.palette[0]);
    gl.uniform3fv(this.u.uC2, this.palette[1]);
    gl.drawArrays(gl.TRIANGLES, 0, 3);
  };

  global.MPWebGLViz = WebGLViz;
})(window);
