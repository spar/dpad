import * as THREE from "three";
import { RoundedBoxGeometry } from "three/examples/jsm/geometries/RoundedBoxGeometry.js";
import * as T from "./term.js";
const V3 = THREE.Vector3,
  { sin, cos, PI, min, max, abs, floor, exp, pow } = Math;
const q = new URLSearchParams(location.search),
  WID = +(q.get("w") || 1920),
  HEI = +(q.get("h") || 1080),
  TS = +(q.get("ts") || 1);
// name, sheet edge colour, background
const THEMES = [
  ["dracula", "#c3a6f5", "#FF79C6"],
  ["gruvbox", "#e0a93a", "#D2542C"],
  ["matrix", "#23272a", "#0B6B32"],
  ["nord", "#9fd0de", "#5E81AC"],
  ["catppuccin-mocha", "#f5cfe8", "#8B6CE0"],
  ["amber", "#ffb52e", "#6B3600"],
  ["paper", "#fbfaf6", "#F2542D"],
  ["high-contrast", "#17181b", "#FFC400"],
];
// icon in the Nerd Font, platform, prompt, command
const INSTALL = [
  ["\uF179", "macOS", "$", "brew install spar/tap/dpad"],
  ["\uF17A", "Windows", ">", "winget install spar.dpad"],
  ["\uF17C", "Linux", "$", "curl -fsSL https://dpad.sh/install | sh"],
];
// ---------- helpers
const cl = (x, a = 0, b = 1) => min(b, max(a, x)),
  lerp = (a, b, u) => a + (b - a) * u,
  pr = (t, a, b) => cl((t - a) / (b - a));
const io = (u) => (u < 0.5 ? 4 * u * u * u : 1 - pow(-2 * u + 2, 3) / 2),
  out = (u) => 1 - pow(1 - u, 3),
  inn = (u) => u * u * u;
const back = (u, s = 1.7) => 1 + (s + 1) * pow(u - 1, 3) + s * pow(u - 1, 2);
const spring = (x, f = 3, d = 5) => (x <= 0 ? 0 : 1 - exp(-d * x) * cos(2 * PI * f * x));
const kick = (x, d = 9) => (x < 0 ? 0 : exp(-d * x) * sin(min(x * 40, PI / 2)));
function keys(t, K) {
  if (t <= K[0][0]) return K[0][1];
  for (let i = 1; i < K.length; i++)
    if (t < K[i][0]) {
      const a = K[i - 1],
        b = K[i],
        u = (b[2] || io)((t - a[0]) / (b[0] - a[0]));
      return a[1].map((v, j) => lerp(v, b[1][j], u));
    }
  return K.at(-1)[1];
}
// ---------- renderer
const canvas = document.getElementById("c");
const R = new THREE.WebGLRenderer({ canvas, antialias: false, preserveDrawingBuffer: true });
R.setSize(WID, HEI, false);
R.shadowMap.enabled = true;
R.shadowMap.type = THREE.PCFShadowMap;
const scene = new THREE.Scene(),
  cam = new THREE.PerspectiveCamera(30, WID / HEI, 0.1, 200);
{
  const s = new THREE.Scene();
  s.background = new THREE.Color(0.62, 0.62, 0.63);
  const box = (x, y, z, w, h, i, c = "#fff") => {
    const m = new THREE.Mesh(
      new THREE.PlaneGeometry(w, h),
      new THREE.MeshBasicMaterial({ color: new THREE.Color(c).multiplyScalar(i), side: 2 }),
    );
    m.position.set(x, y, z);
    m.lookAt(0, 0, 0);
    s.add(m);
  };
  box(-4, 5, 8, 9, 4, 4);
  box(9, 2, 5, 3, 8, 2.4);
  box(-10, -2, 4, 2, 8, 2);
  box(0, -9, 2, 14, 3, 1.2);
  box(0, 0, -9, 20, 20, 0.5);
  scene.environment = new THREE.PMREMGenerator(R).fromScene(s, 0.03).texture;
}
const sun = new THREE.DirectionalLight("#fff", 2),
  SUN = new V3(-9, 10, 17);
sun.castShadow = true;
sun.shadow.mapSize.set(TS > 1 ? 3072 : 1536, TS > 1 ? 3072 : 1536);
Object.assign(sun.shadow.camera, { left: -13, right: 13, top: 12, bottom: -12, near: 1, far: 50 });
sun.shadow.bias = -0.0008;
sun.shadow.normalBias = 0.03;
scene.add(sun, sun.target);
const glow = new THREE.PointLight("#8fb0ff", 0, 30, 1.6);
glow.position.set(0, -4.5, 3.2);
scene.add(glow);
const mat = (c, o = {}) => new THREE.MeshStandardMaterial({ color: c, roughness: 0.5, ...o });
const table = new THREE.Mesh(new THREE.PlaneGeometry(240, 240), mat("#E4E3DF", { roughness: 0.95 }));
table.receiveShadow = true;
scene.add(table);
const face = async (n, u, w) => {
  const f = new FontFace(n, `url(${u})`, w ? { weight: w } : {});
  await f.load();
  document.fonts.add(f);
};
await Promise.all([
  face("ID", "fonts/InterDisplay-SemiBold.otf", "600"),
  face("ID", "fonts/InterDisplay-Bold.otf", "700"),
  face("NF", "fonts/SymbolsNerdFontMono-Regular.ttf"),
  face("JetBrains Mono", "fonts/JetBrainsMono-Medium.ttf", "500"),
  face("JetBrains Mono", "fonts/JetBrainsMono-Bold.ttf", "700"),
  face("JetBrains Mono", "fonts/JetBrainsMono-ExtraBold.ttf", "800"),
]);
// ---------- geometry
function rrect(w, h, r) {
  const s = new THREE.Shape(),
    x = -w / 2,
    y = -h / 2;
  s.moveTo(x + r, y);
  s.lineTo(x + w - r, y);
  s.absarc(x + w - r, y + r, r, -PI / 2, 0);
  s.lineTo(x + w, y + h - r);
  s.absarc(x + w - r, y + h - r, r, 0, PI / 2);
  s.lineTo(x + r, y + h);
  s.absarc(x + r, y + h - r, r, PI / 2, PI);
  s.lineTo(x, y + r);
  s.absarc(x + r, y + r, r, PI, 1.5 * PI);
  return s;
}
const ext = (s, d, b, seg = 5, cs = 20) => {
  const e = new THREE.ExtrudeGeometry(s, {
    depth: d - 2 * b,
    bevelEnabled: true,
    bevelThickness: b,
    bevelSize: b,
    bevelOffset: -b,
    bevelSegments: seg,
    curveSegments: cs,
  });
  e.translate(0, 0, -d / 2 + b);
  return e;
};
const add = (p, g, m, x = 0, y = 0, z = 0) => {
  const o = new THREE.Mesh(g, m);
  o.position.set(x, y, z);
  o.castShadow = o.receiveShadow = true;
  p.add(o);
  return o;
};
// ---------- the screen texture
const scr = document.createElement("canvas");
scr.width = T.W * TS;
scr.height = T.H * TS;
const sg = scr.getContext("2d");
sg.scale(TS, TS);
const stx = new THREE.CanvasTexture(scr);
stx.colorSpace = "srgb";
stx.anisotropy = TS > 1 ? 16 : 8;
stx.minFilter = THREE.LinearMipmapLinearFilter;
const scrM = new THREE.MeshBasicMaterial({ map: stx }),
  rowM = mat("#0b0f2b", { roughness: 0.6 });
const SW = 9.5,
  SH = (SW * T.H) / T.W,
  u2w = SW / T.W;
const cellX = (c) => (T.PAD + c * T.CW) * u2w - SW / 2,
  cellY = (r) => SH / 2 - (T.PAD + (r + 0.5) * T.CH) * u2w;
// ---------- floating terminal window
const win = new THREE.Group();
scene.add(win);
add(win, ext(rrect(SW + 0.5, SH + 0.5, 0.38), 0.26, 0.07), rowM, 0, 0, -0.14);
const winP = new THREE.Mesh(new THREE.PlaneGeometry(SW, SH), scrM);
winP.position.z = 0.004;
win.add(winP);
const rowsG = new THREE.Group();
win.add(rowsG);
const slabs = [];
for (let i = 0; i < T.ROWS; i++) {
  const y0 = T.PAD + i * T.CH,
    h = T.CH * u2w,
    g = new THREE.PlaneGeometry(SW, h),
    uv = g.attributes.uv;
  for (let k = 0; k < 4; k++) uv.setY(k, 1 - (y0 + (k < 2 ? 0 : T.CH)) / T.H);
  const s = new THREE.Group();
  s.position.y = cellY(i);
  const p = new THREE.Mesh(g, scrM);
  p.position.z = 0.035;
  const bx = new THREE.Mesh(new RoundedBoxGeometry(SW + 0.06, h * 0.97, 0.06, 2, 0.02), rowM);
  bx.castShadow = true;
  s.add(p, bx);
  rowsG.add(s);
  slabs.push(s);
}
// ---------- CPU and memory bars
const bars = new THREE.Group();
win.add(bars);
const barL = [];
const CC = [new THREE.Color("#2fd382"), new THREE.Color("#FFC02E"), new THREE.Color("#ff4055")],
  lvl = (v) => (v > 80 ? 2 : v > 50 ? 1 : 0);
function readStats(rows) {
  const M = {};
  rows.forEach((row, y) => {
    if (y < 3 || y > 15) return;
    const s = row.map((c) => c.c).join(""),
      m = [...s.matchAll(/(\d+\.\d+)%/g)];
    if (m.length < 2) return;
    const n = s.trim().split(/\s+/)[1];
    m.slice(0, 2).forEach(
      (k, j) => (M[n + j] = { y, v: +k[1], x: cellX([...s.slice(0, k.index)].length + k[0].length - 7.3) }),
    );
  });
  return M;
}
const barMap = {};
function buildBars(frames) {
  const w = 7.2 * T.CW * u2w,
    hh = T.CH * u2w * 0.84;
  for (const f of frames)
    for (const [k, d] of Object.entries(f))
      if (!barMap[k]) {
        const g = new RoundedBoxGeometry(w, hh, 1, 3, 0.04);
        g.translate(0, 0, 0.5);
        const o = add(bars, g, mat("#2fd382", { roughness: 0.35, emissiveIntensity: 0.55 }));
        o.userData = { name: k.slice(0, -1), j: +k.at(-1), d: d.y * 0.03 + +k.at(-1) * 0.2 };
        barMap[k] = o;
        barL.push(o);
      }
}
function setBars(t) {
  const ct = t - 14,
    c = clips.stats;
  let i = 0;
  while (i + 1 < c.length && c[i + 1][0] <= ct) i++;
  const A = statF[max(0, i - 1)],
    Z = statF[i],
    u = io(pr(ct, c[i][0], c[i][0] + 0.3));
  for (const [k, o] of Object.entries(barMap)) {
    const g = o.userData,
      a = A[k] || Z[k],
      z = Z[k] || a;
    if (!a || !z) {
      o.visible = false;
      continue;
    }
    const v = (g.v = lerp(a.v, z.v, u)),
      x = t - 14.5 - g.d;
    o.position.set(z.x + (7.2 * T.CW * u2w) / 2, lerp(cellY(a.y), cellY(z.y), u), 0);
    o.material.color.copy(CC[lvl(v)]);
    o.material.emissive.copy(CC[lvl(v)]);
    o.scale.z = max(0.002, max(0.05, (v / 100) * 4.4) * max(0.002, spring(x, 1.4, 5)) * (1 + 0.03 * kick(t % 0.5, 7)));
    o.visible = x > 0;
  }
}
// ---------- clips
const clips = {};
await Promise.all(
  ["cont", "stats", "logs", "proj", ...THEMES.map((t) => "th_" + t[0])].map(async (n) => {
    clips[n] = await (await fetch(`clips/${n}.json`)).json();
  }),
);
let lastKey = "";
const THC = {
  th_dracula: ["#282a36", "#f8f8f2"],
  th_gruvbox: ["#282828", "#ebdbb2"],
  th_matrix: ["#000000", "#00cc33"],
  th_nord: ["#2e3440", "#d8dee9"],
  "th_catppuccin-mocha": ["#1e1e2e", "#cdd6f4"],
  th_amber: ["#140c00", "#ffb000"],
  th_paper: ["#fbfaf6", "#1f2328"],
  "th_high-contrast": ["#000000", "#ffffff"],
};
const pc = {};
function frameOf(n, ct) {
  const c = clips[n];
  let i = 0;
  while (i + 1 < c.length && c[i + 1][0] <= ct) i++;
  const k = n + i;
  return [k, (pc[k] ??= T.parse(c[i][1]))];
}
const statF = clips.stats.map((c) => readStats(T.parse(c[1])));
buildBars(statF);
// ---------- flat type on top
const ov = document.createElement("canvas");
ov.width = WID;
ov.height = HEI;
const og = ov.getContext("2d"),
  otx = new THREE.CanvasTexture(ov);
otx.generateMipmaps = false;
otx.minFilter = THREE.LinearFilter;
otx.premultiplyAlpha = true;
const K = WID / 1920;
// words rise and sharpen one by one, then blur away
function type(
  s,
  x,
  y,
  size,
  t,
  a,
  b,
  { col = "#1b1b1d", w = 600, al = "left", st = 0.06, font = "ID", ls = -0.025 } = {},
) {
  if (t < a || t > b + 0.3) return 0;
  og.font = `${w} ${size}px ${font}`;
  og.letterSpacing = `${ls * size}px`;
  og.textBaseline = "alphabetic";
  og.textAlign = "left";
  og.fillStyle = col;
  const ws = s.split(" "),
    sp = og.measureText(" ").width,
    W = og.measureText(s).width;
  let X = al === "center" ? x - W / 2 : x;
  ws.forEach((v, i) => {
    const u = out(pr(t, a + i * st, a + i * st + 0.42)),
      o = pr(t, b, b + 0.25);
    og.globalAlpha = u * (1 - o);
    const bl = (1 - u) * size * 0.16 + o * size * 0.12;
    og.filter = bl > 0.3 ? `blur(${bl * K}px)` : "none";
    og.fillText(v, X - o * size * 0.35, y + (1 - u) * size * 0.42);
    X += og.measureText(v).width + sp;
  });
  og.filter = "none";
  og.globalAlpha = 1;
  return W;
}
function pill(x, y, s, col, u, { size = 30, mono = true } = {}) {
  if (u <= 0) return;
  og.save();
  og.translate(x, y);
  og.scale(u, u);
  og.font = `${mono ? 700 : 600} ${size}px ${mono ? '"JetBrains Mono"' : "ID"}`;
  og.letterSpacing = "0px";
  const w = og.measureText(s).width + size * 1.1,
    h = size * 1.75;
  og.shadowColor = "rgba(0,0,0,.22)";
  og.shadowBlur = 18 * K;
  og.shadowOffsetY = 6 * K;
  og.fillStyle = col;
  og.beginPath();
  og.roundRect(0, -h / 2, w, h, h * 0.24);
  og.fill();
  og.shadowColor = "transparent";
  og.fillStyle = "#fff";
  og.textBaseline = "middle";
  og.textAlign = "left";
  og.fillText(s, size * 0.55, size * 0.04);
  og.restore();
}
function project(v) {
  const p = v.clone().project(cam);
  return [(p.x * 0.5 + 0.5) * 1920, (-p.y * 0.5 + 0.5) * 1080];
}
const INK = "#F4F6FF";
function logo(cx, cy, s, t, a) {
  // the real dpad mark, drawn from its green dot outwards
  const r = pr(t, a, a + 0.01),
    ring = io(pr(t, a + 0.15, a + 0.7)),
    stem = back(pr(t, a + 0.5, a + 0.9), 1.2);
  og.save();
  og.translate(cx, cy);
  og.scale(s, s);
  og.lineCap = "butt";
  og.strokeStyle = INK;
  og.lineWidth = 54;
  if (ring > 0) {
    og.beginPath();
    og.arc(0, 0, 92, 0, -2 * PI * ring, true);
    og.stroke();
  }
  if (stem > 0) {
    og.fillStyle = INK;
    const h = 315 * stem;
    og.beginPath();
    og.roundRect(65, 119 - h, 54, h, 27);
    og.fill();
  }
  og.fillStyle = "#34D27B";
  const g = lerp(1, 1, r);
  og.beginPath();
  og.arc(0, 0, 30 * g, 0, 2 * PI);
  og.fill();
  og.restore();
}
function lockup(cx, cy, s0, s, t, a, mv, dx = 0) {
  const sz = 436 * s;
  og.font = `700 ${sz}px ID`;
  og.letterSpacing = `${-0.03 * sz}px`;
  const w = og.measureText("pad").width - 0.0 * sz,
    gap = 20 * s,
    tot = 238 * s + gap + w,
    u = io(pr(t, mv, mv + 0.6)),
    sc = s0(t),
    x = lerp(cx, cx - tot / 2 + 119 * s, u) + dx;
  logo(x, lerp(540, cy, u), sc, t, a);
  og.save();
  og.textAlign = "left";
  og.textBaseline = "alphabetic";
  og.fillStyle = INK;
  const z2 = 436 * sc;
  og.font = `700 ${z2}px ID`;
  og.letterSpacing = `${-0.03 * z2}px`;
  ["p", "a", "d"].forEach((c, i) => {
    const k = out(pr(t, mv + 0.32 + i * 0.1, mv + 0.72 + i * 0.1));
    if (k > 0) {
      og.globalAlpha = cl(k * 1.5);
      og.fillText(
        c,
        x + 119 * sc + gap + og.measureText("pad".slice(0, i)).width,
        lerp(540, cy, u) + 119 * sc + (1 - k) * 70,
      );
    }
  });
  og.restore();
}
// ---------- accumulate
const mk = (d) => new THREE.WebGLRenderTarget(WID, HEI, { type: THREE.HalfFloatType, depthBuffer: d });
const rtA = mk(true),
  rtB = mk(false);
const fq = new THREE.Mesh(new THREE.PlaneGeometry(2, 2)),
  fs = new THREE.Scene(),
  fc = new THREE.OrthographicCamera(-1, 1, 1, -1, 0, 1);
fs.add(fq);
fq.frustumCulled = false;
const vs = "varying vec2 v;void main(){v=uv;gl_Position=vec4(position.xy,0.,1.);}";
const addM = new THREE.ShaderMaterial({
  vertexShader: vs,
  fragmentShader:
    "varying vec2 v;uniform sampler2D m;uniform float k;void main(){gl_FragColor=vec4(min(texture2D(m,v).rgb,vec3(5.))*k,1.);}",
  uniforms: { m: { value: rtA.texture }, k: { value: 1 } },
  blending: THREE.CustomBlending,
  blendSrc: THREE.OneFactor,
  blendDst: THREE.OneFactor,
  depthTest: false,
  depthWrite: false,
  transparent: true,
});
const outM = new THREE.ShaderMaterial({
  vertexShader: vs,
  fragmentShader: `varying vec2 v;uniform sampler2D m,o;uniform float vig;
vec3 neutral(vec3 c){float s=.76,d=.15;float x=min(c.r,min(c.g,c.b));float f=x<.08?x-6.25*x*x:.04;c-=f;float p=max(c.r,max(c.g,c.b));if(p<s)return c;float dd=1.-s;float np=1.-dd*dd/(p+dd-s);c*=np/p;float g=1.-1./(d*(p-np)+1.);return mix(c,vec3(np),g);}
float h(vec2 p){return fract(sin(dot(p,vec2(12.9898,78.233)))*43758.5453);}
void main(){vec3 c=neutral(texture2D(m,v).rgb);vec2 q=v-.5;c*=1.-vig*dot(q,q);c=mix(12.92*c,1.055*pow(max(c,vec3(0.)),vec3(1./2.4))-.055,step(.0031308,c));vec4 t=texture2D(o,v);c=c*(1.-t.a)+t.rgb;c+=(h(gl_FragCoord.xy)-.5)/255.;gl_FragColor=vec4(c,1.);}`,
  uniforms: { m: { value: rtB.texture }, o: { value: otx }, vig: { value: 0.5 } },
  depthTest: false,
});
// Times below are in beats.
const BPM = +(q.get("bpm") || 118),
  BT = 60 / BPM,
  LEN = 80;
window.DUR = LEN * BT;
function texOf(rows, ...th) {
  const c = document.createElement("canvas"),
    g = c.getContext("2d"),
    z = min(2, TS);
  c.width = T.W * z;
  c.height = T.H * z;
  g.scale(z, z);
  T.draw(g, rows, ...th);
  const t = new THREE.CanvasTexture(c);
  t.colorSpace = "srgb";
  t.anisotropy = TS > 1 ? 16 : 8;
  t.minFilter = THREE.LinearMipmapLinearFilter;
  return t;
}
const at = (n, ct) => frameOf(n, ct)[1];
function show(s, t) {
  let key;
  if (s.shell != null) {
    const bl = t % 0.9 < 0.55 || s.shell > 0 ? 1 : 0;
    key = "sh" + s.shell + bl;
    if (key === lastKey) return;
    const base = "#0b0f2b";
    sg.globalAlpha = 1;
    sg.fillStyle = base;
    sg.fillRect(0, 0, T.W, T.H);
    rowM.color.set(base);
    sg.font = '800 230px "JetBrains Mono"';
    sg.textAlign = "left";
    sg.textBaseline = "alphabetic";
    sg.fillStyle = "#3ee089";
    sg.fillText("$", 620, 710);
    sg.fillStyle = "#fff";
    sg.fillText("dp".slice(0, s.shell), 896, 710);
    if (bl) {
      sg.fillStyle = "#34D27B";
      sg.fillRect(896 + 138 * s.shell + 14, 520, 22, 230);
    }
  } else {
    const [k, rows] = frameOf(s.clip, s.ct);
    key = k;
    if (key === lastKey) return;
    rowM.color.set(T.draw(sg, rows, ...(THC[s.clip] || [])));
  }
  lastKey = key;
  stx.needsUpdate = true;
}
const night = { bg: "#5B5FE0", env: 0.5, sun: 1.5, sc: "#e6e9ff" };
scene.fog = { isFog: true, name: "", color: new THREE.Color("#000"), near: 34, far: 75 };
table.scale.set(6, 6, 1);
function setLight(l) {
  scene.background.set(l.bg);
  scene.fog.color.set(l.bg);
  table.material.color.set(l.bg);
  scene.environmentIntensity = l.env;
  sun.intensity = l.sun;
  sun.color.set(l.sc);
}
win.visible = false;
scene.background = new THREE.Color("#000");
const cap = (s, bt, a, b, o = {}) =>
  type(s, o.x || 960, o.y || 132, o.size || 84, bt * BT, a * BT, b * BT, { al: "center", ...o });
const side = (ls, bt, a, b, o = {}) =>
  ls.forEach((s, i) =>
    type(s, 130, 540 + (i - (ls.length - 1) / 2) * 114 + 34, 96, bt * BT, (a + i * 0.5) * BT, b * BT, o),
  );
function endCard(bt, a) {
  const t = bt * BT,
    A = a * BT;
  og.fillStyle = "#4147C4";
  og.fillRect(0, 0, 1920, 1080);
  lockup(960, 222, (t2) => lerp(1.6, 0.45, io(pr(t2, A + 0.6, A + 1.15))), 0.45, t, A, A + 0.6);
  INSTALL.forEach(([icon, os, prompt, command], i) => {
    const t0 = A + 1.2 + i * BT * 0.5,
      p = back(pr(t, t0, t0 + 0.4), 1.3);
    if (p <= 0) return;
    const n = floor(cl((t - t0 - 0.25) / 0.8) * command.length);
    og.save();
    og.translate(960, 450 + i * 148);
    og.scale(p, p);
    og.globalAlpha = cl(p * 2);
    og.shadowColor = "rgba(0,0,0,.35)";
    og.shadowBlur = 40 * K;
    og.shadowOffsetY = 14 * K;
    og.fillStyle = "#12163A";
    og.beginPath();
    og.roundRect(-770, -60, 1540, 120, 28);
    og.fill();
    og.shadowColor = "transparent";
    og.fillStyle = "#262C63";
    og.beginPath();
    og.roundRect(-770, -60, 350, 120, [28, 0, 0, 28]);
    og.fill();
    og.textBaseline = "middle";
    og.textAlign = "center";
    og.letterSpacing = "0px";
    og.fillStyle = "#fff";
    og.font = "62px NF";
    og.fillText(icon, -700, 3);
    og.textAlign = "left";
    og.font = "600 46px ID";
    og.fillText(os, -646, 4);
    og.font = '700 44px "JetBrains Mono"';
    // any letter spacing turns off the ligature that squashes "://"
    og.letterSpacing = ".01px";
    og.fillStyle = "#34D27B";
    og.fillText(prompt, -380, 4);
    og.fillStyle = "#fff";
    og.fillText(command.slice(0, n), -326, 4);
    if (n < command.length) {
      og.fillStyle = "#34D27B";
      og.fillRect(-326 + 26.4 * n + 5, -27, 5, 54);
    }
    og.restore();
  });
  type("Free and open source, for Docker and Podman", 960, 920, 44, t, A + 2.9, 99, {
    al: "center",
    col: "#DFE2FF",
    ls: -0.01,
    st: 0.04,
  });
  type("dpad.sh", 960, 1000, 54, t, A + 3.2, 99, { al: "center", col: INK, w: 700 });
}
function makeScene() {
  const sheet = (t, body = "#4a5490") => {
    const g = new THREE.Group();
    const m = mat(body, { roughness: 0.3, metalness: 0.3 });
    add(g, ext(rrect(SW + 0.4, SH + 0.4, 0.34), 0.14, 0.05), m, 0, 0, -0.08);
    const p = new THREE.Mesh(new THREE.PlaneGeometry(SW, SH), new THREE.MeshBasicMaterial({ map: t }));
    p.position.z = 0.006;
    g.add(p);
    g.userData.m = m;
    scene.add(g);
    return g;
  };
  const sh = [
    [texOf(at("cont", 0.5)), "containers", "#0E8FA3"],
    [texOf(at("stats", 3)), "stats", "#A87B00"],
    [texOf(at("proj", 1)), "projects", "#B0307F"],
    [texOf(at("logs", 4.24)), "logs", "#17935A"],
  ].map(([t, n, c]) => ({ g: sheet(t), n, c }));
  const fan = THEMES.map((t) => {
    const g = sheet(texOf(at("th_" + t[0], 2), ...THC["th_" + t[0]]), t[1]);
    return { g, t };
  });
  const CAM = [
    [
      0,
      [
        [0, [-4.4, -3.6, 4.4, -1.1, -0.15, 0, 0.4, 0.05, 0, 0]],
        [5, [-2.2, -2.6, 6.2, -0.5, -0.1, 0, 0.25, 0.05, 0, 0]],
        [7.6, [0, -0.6, 15.2, 0, 0, 0, 0, 0.04, 0, 0]],
        [8, [0, -0.6, 15.2, 0, 0, 0, 0, 0.04, 0, 0]],
      ],
    ],
    [
      8,
      [
        [8, [0, -0.6, 15.2, 0, 0, 0, 0, 0.04, 0, 0]],
        [10.5, [-8, -22, 16.5, 0, 0, 3.7, 1, 0.06, 0.215, 0]],
        [18, [-5, -23.5, 16.5, 0, 0, 3.7, 1, 0.06, 0.215, 0]],
      ],
    ],
    [
      18,
      [
        [18, [-3.2, -7.5, 18, 0, 0, 0, 0.3, 0.05, 0.225, 0]],
        [21.2, [-3.8, -7, 17.6, 0, 0, 0, 0.3, 0.05, 0.225, 0]],
        [23.2, [-3.4, -5.6, 6.6, -1.5, -0.35, 0, 0.3, 0.055, 0, 0]],
        [27, [0.6, -5.8, 6.4, -0.1, -0.9, 0, 0.3, 0.055, 0, 0]],
      ],
    ],
    [
      27,
      [
        [27, [3, -12, 15, 0, 0, 0.5, 0.6, 0.05, 0.1, 0]],
        [29.5, [9, -14.8, 12.3, 0.2, 0, 1.4, 1, 0.06, 0.185, 0]],
        [37, [12.2, -12.8, 10.8, 0.2, 0, 1.5, 1, 0.06, 0.185, 0]],
      ],
    ],
    [
      37,
      [
        [37, [-2, -6, 17, 0, 0, 0, 0.3, 0.05, 0.1, 0]],
        [39, [-8.5, -11.5, 15, 0.3, 0, 0.6, 0.9, 0.06, 0.21, 0]],
        [42.6, [-10.5, -10, 14.5, 0.3, 0, 0.6, 0.9, 0.06, 0.21, 0]],
        [44.4, [-1.5, -5.5, 16.8, 0, 0, 0, 0, 0.04, 0, -0.06]],
        [49, [1.2, -4.4, 16.2, 0, 0, 0, 0, 0.04, 0, -0.06]],
      ],
    ],
    [
      49,
      [
        [49, [-2, -3.5, 23, 0, 0, 0, 0, 0.07, 0, -0.055]],
        [60, [2, -3.5, 22, 0, 0, 0, 0, 0.07, 0, -0.055]],
      ],
    ],
  ];
  const base = SUN.clone();
  return {
    flat: (bt) => bt >= 60,
    cuts: [0, 8, 18, 27, 37, 49, 60],
    CAM,
    screen(bt) {
      if (bt < 6) return { shell: bt < 2 ? 0 : bt < 3 ? 1 : 2 };
      if (bt < 18) return { clip: "cont", ct: 0.5 };
      if (bt < 27) return { clip: "cont", ct: max(0.5, 1 + (bt - 19.5) * 0.5 + 0.02) };
      if (bt < 37) return { clip: "stats", ct: (bt - 27) * BT };
      if (bt < 43) return { clip: "logs", ct: 1.3 + (bt - 37) * BT };
      if (bt < 49) return { clip: "logs", ct: 5.05 + (bt - 43) * BT };
      return { clip: "cont", ct: 0.5 };
    },
    pose(bt) {
      const c = [0, 8, 18, 27, 37, 49].findLastIndex((x) => bt >= x);
      setLight(night);
      win.visible = c !== 1 && c !== 5;
      win.position.set(0, 0, c === 0 ? 0.35 * kick((bt - 6) * BT, 6) : 0);
      table.position.set(0, 0, [-1.6, -1.6, -1.6, -1.2, -2.4, -6][c]);
      sh.forEach((s, i) => {
        s.g.visible = c === 1;
        const u = spring((bt - 9.2 - i * 0.12) * BT, 1.1, 4.2);
        s.g.position.set((i - 1.5) * 0.55 * u, 0, (3 - i) * lerp(0.02, 2.5 + 0.06 * sin(bt * 0.7 + i), u));
      });
      bars.visible = c === 3;
      if (bars.visible) setBars(14 + max(0, bt - 27) * BT);
      rowsG.visible = c === 4;
      if (rowsG.visible) {
        const t = bt * BT,
          e = spring((bt - 38) * BT, 0.9, 3.6) * (1 - io(pr(bt, 42.6, 44.2)));
        slabs.forEach((s, i) => {
          const b = i >= 2 && i < 21,
            f = b ? 1 + 0.8 * sin(i * 0.42 + t * 1.6) + 0.25 * sin(i * 1.9 - t) : 0;
          s.visible = b;
          s.position.z = e * max(0, f) + 0.003;
          s.position.x = e * (b ? 0.3 * sin(i * 0.9 + t) : 0);
        });
      }
      if (c === 5) {
        const p = max(0, min(7, floor(bt - 50) + (bt >= 50 ? io(pr(bt % 1, 0, 0.55)) - 1 : 0)));
        fan.forEach((f, i) => {
          const o = i - p,
            a = max(-1, min(1, o));
          f.g.visible = abs(o) < 4.6;
          f.g.position.set(
            a * 6.2 + (o - a) * 2.3,
            0,
            1.2 - abs(a) * 3.2 + (abs(a) < 0.5 ? 0.25 * kick((bt % 1) * BT - 0.2, 8) : 0),
          );
          f.g.rotation.set(0, -a * 1.02, 0);
        });
        setLight({ ...night, bg: THEMES[Math.round(p)][2] });
        sun.intensity = 1.9;
        scene.environmentIntensity = 0.6;
      } else fan.forEach((f) => (f.g.visible = false));
      return keys(bt, CAM[c][1]);
    },
    text(bt) {
      const w = { col: "#fff" };
      if (bt >= 8 && bt < 18) {
        side(["One terminal for", "containers, stats,", "projects and logs"], bt, 9.6, 17.4, w);
        if (bt > 9)
          sh.forEach((s, i) => {
            const [x, y] = project(new V3(s.g.position.x + SW / 2 - 1.9, -SH / 2 - 0.2, s.g.position.z));
            pill(x, y, s.n, s.c, back(pr(bt, 11 + i * 0.5, 11.7 + i * 0.5)) * (1 - inn(pr(bt, 17.2, 17.7))));
          });
      }
      if (bt < 27 && bt >= 18) side(["All your", "containers", "in one list"], bt, 18.3, 21.3, w);
      if (bt >= 27 && bt < 37) {
        side(["Live CPU", "and memory"], bt, 28.8, 36.4, w);
        if (bt > 29)
          barL
            .filter((o) => o.userData.v > 80)
            .forEach((o, i) => {
              const g = o.userData,
                [x, y] = project(new V3(o.position.x, o.position.y, o.scale.z + 0.35)),
                s = `${g.name.replace(/^bookshop-|-1$/g, "")} ${Math.round(g.v)}% ${g.j ? "memory" : "CPU"}`;
              og.font = '700 30px "JetBrains Mono"';
              og.letterSpacing = "0px";
              pill(
                g.j ? x - 34 : x - (og.measureText(s).width + 33) / 2,
                y - 10,
                s,
                "#E12B45",
                back(pr(bt, 30.5 + i * 0.5, 31.2 + i * 0.5)) * (1 - inn(pr(bt, 36.3, 36.8))),
              );
            });
      }
      if (bt >= 37 && bt < 49) {
        side(["Logs from a", "whole project", "in one stream"], bt, 38.3, 42.3, w);
        cap("Filter them with a regex", bt, 44.2, 48.5, { ...w, y: 150 });
        const s = "/error|warn".slice(0, 1 + floor(cl(((bt - 43.6) * BT) / 0.6) * 10)),
          u = back(pr(bt, 43, 43.6)) * (1 - inn(pr(bt, 48.3, 48.7)));
        og.font = '700 38px "JetBrains Mono"';
        og.letterSpacing = "0px";
        pill(960 - ((og.measureText("/error|warn").width + 42) / 2) * u, 1012, s, "#B0307F", u, { size: 38 });
      }
      if (bt >= 49 && bt < 60) {
        const n = THEMES[max(0, min(7, floor(bt - 50.27)))][0];
        cap("11 built-in themes", bt, 49.2, 59.3, { size: 92, col: n === "high-contrast" ? "#1b1b1d" : "#fff" });
        if (bt > 50) {
          og.font = '700 34px "JetBrains Mono"';
          og.letterSpacing = "0px";
          pill(960 - og.measureText(n).width / 2 - 18.7, 985, n, "#1b1b1d", 1 - 0.12 * kick((bt % 1) * BT, 12), {
            size: 34,
          });
        }
      }
      if (bt >= 60) endCard(bt, 60);
    },
  };
}
const V = makeScene();
Object.assign(sun.shadow.camera, { left: -14, right: 14, top: 13, bottom: -13 });
sun.shadow.camera.updateProjectionMatrix();
window.renderAt = (t, N = 8, fps = 30) => {
  const bt = t / BT;
  let c;
  if (!V.flat(bt)) {
    R.setRenderTarget(rtB);
    R.setClearColor(0, 1);
    R.clear();
    show(V.screen(bt), t);
    const ci = V.cuts.findLastIndex((x) => bt >= x),
      lo = V.cuts[ci] * BT,
      hi = (V.cuts[ci + 1] ?? LEN) * BT - 1e-4,
      st = N % 7 ? 7 : 5;
    const place = (c) => {
      cam.position.set(c[0], c[1], c[2]);
      return { t: new V3(c[3], c[4], c[5]), up: new V3(0, 1 - c[6], c[6]).normalize(), ap: c[7], sx: c[8], sy: c[9] };
    };
    for (let s = 0; s < N; s++) {
      const a = (((s * st) % N) + 0.5) / N,
        U = place(V.pose(min(hi, max(lo, t + ((a - 0.5) * 0.5) / fps)) / BT)),
        r1 = Math.sqrt((s + 0.5) / N),
        an = s * 2.39996;
      const f = new V3().subVectors(U.t, cam.position).normalize(),
        rt = new V3().crossVectors(f, U.up).normalize(),
        up = new V3().crossVectors(rt, f);
      cam.position.addScaledVector(rt, cos(an) * r1 * U.ap).addScaledVector(up, sin(an) * r1 * U.ap);
      cam.up.copy(U.up);
      cam.lookAt(U.t);
      cam.setViewOffset(
        WID,
        HEI,
        ((s * 0.754877) % 1) - 0.5 - U.sx * WID,
        ((s * 0.56984) % 1) - 0.5 + U.sy * HEI,
        WID,
        HEI,
      );
      const lk = (s * (N % 5 ? 5 : 3) + 2) % N,
        lr = Math.sqrt((lk + 0.5) / N) * 2.1,
        la = lk * 2.39996 + 1;
      sun.position.copy(SUN).add(new V3(cos(la) * lr, sin(la) * lr, 0));
      R.setRenderTarget(rtA);
      R.render(scene, cam);
      addM.uniforms.k.value = 1 / N;
      fq.material = addM;
      R.autoClear = false;
      R.setRenderTarget(rtB);
      R.render(fs, fc);
      R.autoClear = true;
    }
    const U = place(V.pose(bt));
    cam.up.copy(U.up);
    cam.lookAt(U.t);
    cam.setViewOffset(WID, HEI, -U.sx * WID, U.sy * HEI, WID, HEI);
    cam.updateMatrixWorld();
  }
  og.setTransform(1, 0, 0, 1, 0, 0);
  og.clearRect(0, 0, WID, HEI);
  og.setTransform(K, 0, 0, K, 0, 0);
  V.text(bt);
  otx.needsUpdate = true;
  outM.uniforms.vig.value = V.flat(bt) ? 0 : 0.45;
  fq.material = outM;
  R.setRenderTarget(null);
  R.render(fs, fc);
};
window.lost = () => R.getContext().isContextLost();
window.grab = (type = "image/jpeg", ql = 0.95) => canvas.toDataURL(type, ql).split(",")[1];
window.ready = true;
