// node render.js --music stay.mp3 [--out FILE] [--4k] [--size WxH] [--fps N] [--samples N] [--frame SECONDS]
// node render.js --loop [--out FILE]
const fs = require("fs");
const http = require("http");
const os = require("os");
const path = require("path");
const { once } = require("events");
const { execFileSync, spawn } = require("child_process");
const { parseArgs } = require("util");
const esbuild = require("esbuild");
const { chromium } = require("playwright-core");

const BPM = 118; // tempo of the music; every cut in main.js is timed in beats
const BEATS = 80;
const MUSIC_START = 12.234; // seconds into the track, so its drop lands on beat 8
const SECONDS = (BEATS * 60) / BPM;
const FRAMES_PER_BROWSER = 600;

// The README's silent loop: the start and end of each shot, in beats. It starts
// on the full terminal, because that is what shows while the page loads, and
// ends on the typed command that leads back to it.
const LOOP_SHOTS = [
  [7.6, 16],
  [27.3, 34.6],
  [37, 48.1],
  [50, 59.1],
  [1.6, 7.6],
];
const LOOP_FPS = 15;
const LOOP_QUALITY = 50;

const { values: args } = parseArgs({
  options: {
    music: { type: "string" },
    out: { type: "string" },
    loop: { type: "boolean", default: false },
    "4k": { type: "boolean", default: false },
    size: { type: "string" },
    fps: { type: "string", default: "60" },
    samples: { type: "string" },
    frame: { type: "string" },
  },
});
// The README column is 838 pixels wide, so the loop is twice that for sharp
// text on high-density screens.
const size = args.loop ? "1680x945" : args["4k"] ? "3840x2160" : "1920x1080";
const out = args.out ?? (args.loop ? path.join(__dirname, "../../docs/images/promo.webp") : "dpad-promo.mp4");
const [width, height] = (args.size ?? size).split("x").map(Number);
const fps = Number(args.fps);
const samples = Number(args.samples ?? (width > 1920 ? 48 : 24));
const textScale = width > 1920 ? 3 : 1;

const types = { ".html": "text/html", ".js": "text/javascript", ".json": "application/json" };

async function serve() {
  const built = await esbuild.build({
    entryPoints: [path.join(__dirname, "main.js")],
    bundle: true,
    format: "esm",
    target: "es2022",
    write: false,
  });
  const page =
    '<!doctype html><meta charset="utf-8"><canvas id="c"></canvas><script type="module" src="bundle.js"></script>';
  const server = http.createServer((req, res) => {
    const name = decodeURIComponent(new URL(req.url, "http://localhost").pathname);
    const file = path.join(__dirname, path.normalize(name));
    res.setHeader("content-type", types[path.extname(name)] ?? "application/octet-stream");
    if (name === "/index.html") return res.end(page);
    if (name === "/bundle.js") return res.end(built.outputFiles[0].contents);
    if (!/^\/(clips|fonts)\//.test(name) || !fs.existsSync(file)) return res.writeHead(404).end();
    fs.createReadStream(file).pipe(res);
  });
  server.listen(0, "127.0.0.1");
  await once(server, "listening");
  return server;
}

async function open(port) {
  const gpu = process.platform === "darwin" ? ["--use-angle=metal"] : [];
  const browser = await chromium.launch({
    ...(process.env.CHROME ? { executablePath: process.env.CHROME } : { channel: "chrome" }),
    args: [...gpu, "--enable-gpu", "--ignore-gpu-blocklist", "--enable-unsafe-swiftshader"],
  });
  const page = await browser.newPage();
  const failed = new Promise((_, reject) => page.on("pageerror", reject));
  await page.goto(`http://127.0.0.1:${port}/index.html?bpm=${BPM}&w=${width}&h=${height}&ts=${textScale}`);
  await Promise.race([page.waitForFunction("window.ready", null, { timeout: 120000 }), failed]);
  failed.catch(() => {});
  return { browser, page };
}

async function draw(page, seconds, type = "image/jpeg") {
  const data = await page.evaluate(
    ([t, n, f, type]) => {
      renderAt(t, n, f);
      return lost() ? null : grab(type, 0.97);
    },
    [seconds, samples, fps, type],
  );
  if (!data) throw new Error(`the browser lost its GPU context at ${seconds.toFixed(2)}s`);
  return Buffer.from(data, "base64");
}

function encoder() {
  const fade = (3 * 60) / BPM;
  const audio = `volume=0.4dB,alimiter=limit=.89:level=false,aresample=48000,afade=t=out:st=${SECONDS - fade}:d=${fade}`;
  const bt709 = ["-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709"];
  return spawn(
    "ffmpeg",
    [
      ...["-y", "-v", "error", "-f", "image2pipe", "-c:v", "mjpeg", "-framerate", fps, "-i", "-"],
      ...(args.music ? ["-ss", MUSIC_START, "-i", args.music, "-map", "0:v", "-map", "1:a", "-af", audio] : []),
      ...["-t", SECONDS, "-vf", "scale=out_color_matrix=bt709:out_range=tv,format=yuv420p"],
      ...["-c:v", "libx264", "-preset", "slow", "-crf", "18", ...bt709],
      ...["-c:a", "aac", "-b:a", "256k", "-movflags", "+faststart", out],
    ].map(String),
    { stdio: ["pipe", "inherit", "inherit"] },
  );
}

async function loop(port) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "promo-loop-"));
  const { browser, page } = await open(port);
  const beat = 60 / BPM;
  const times = LOOP_SHOTS.flatMap(([from, to]) =>
    Array.from({ length: Math.round((to - from) * beat * LOOP_FPS) }, (_, i) => from * beat + i / LOOP_FPS),
  );
  const files = [];
  for (const [i, seconds] of times.entries()) {
    files.push(path.join(dir, `${String(i).padStart(4, "0")}.png`));
    fs.writeFileSync(files[i], await draw(page, seconds, "image/png"));
  }
  await browser.close();
  // -kmax 1 stores every frame whole. Frames stored as changes leave faint
  // boxes behind in the plain background.
  const frame = ["-lossy", "-q", LOOP_QUALITY, "-m", 6, "-d", Math.round(1000 / LOOP_FPS)];
  execFileSync("img2webp", ["-loop", 0, "-kmin", 0, "-kmax", 1, "-sharp_yuv", ...frame, ...files, "-o", out].map(String));
  fs.rmSync(dir, { recursive: true });
}

async function main() {
  const server = await serve();
  const { port } = server.address();
  if (args.frame) {
    const { browser, page } = await open(port);
    fs.writeFileSync(out, await draw(page, Number(args.frame)));
    await browser.close();
    server.close();
    return;
  }

  if (args.loop) {
    await loop(port);
    server.close();
    return;
  }

  const total = Math.round(SECONDS * fps);
  const ffmpeg = encoder();
  const done = once(ffmpeg, "close");
  // A single browser can run out of GPU memory partway through a long 4K
  // render and return black frames, so start a fresh one every few seconds.
  for (let first = 0; first < total; first += FRAMES_PER_BROWSER) {
    const { browser, page } = await open(port);
    const end = Math.min(total, first + FRAMES_PER_BROWSER);
    for (let i = first; i < end; i++) {
      if (!ffmpeg.stdin.write(await draw(page, i / fps))) await once(ffmpeg.stdin, "drain");
    }
    await browser.close();
    console.log(`${end}/${total} frames`);
  }
  ffmpeg.stdin.end();
  const [code] = await done;
  server.close();
  if (code !== 0) throw new Error(`ffmpeg exited with ${code}`);
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
