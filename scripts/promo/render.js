// node render.js --music stay.mp3 [--out FILE] [--4k] [--size WxH] [--fps N] [--samples N] [--frame SECONDS]
const fs = require("fs");
const http = require("http");
const path = require("path");
const { once } = require("events");
const { spawn } = require("child_process");
const { parseArgs } = require("util");
const esbuild = require("esbuild");
const { chromium } = require("playwright-core");

const BPM = 118; // tempo of the music; every cut in main.js is timed in beats
const BEATS = 80;
const MUSIC_START = 12.234; // seconds into the track, so its drop lands on beat 8
const SECONDS = (BEATS * 60) / BPM;
const FRAMES_PER_BROWSER = 600;

const { values: args } = parseArgs({
  options: {
    music: { type: "string" },
    out: { type: "string", default: "dpad-promo.mp4" },
    "4k": { type: "boolean", default: false },
    size: { type: "string" },
    fps: { type: "string", default: "60" },
    samples: { type: "string" },
    frame: { type: "string" },
  },
});
const [width, height] = (args.size ?? (args["4k"] ? "3840x2160" : "1920x1080")).split("x").map(Number);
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

async function draw(page, seconds) {
  const data = await page.evaluate(
    ([t, n, f]) => {
      renderAt(t, n, f);
      return lost() ? null : grab("image/jpeg", 0.97);
    },
    [seconds, samples, fps],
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
      ...["-c:a", "aac", "-b:a", "256k", "-movflags", "+faststart", args.out],
    ].map(String),
    { stdio: ["pipe", "inherit", "inherit"] },
  );
}

async function main() {
  const server = await serve();
  const { port } = server.address();
  if (args.frame) {
    const { browser, page } = await open(port);
    fs.writeFileSync(args.out, await draw(page, Number(args.frame)));
    await browser.close();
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
