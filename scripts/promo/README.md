# Promo video

[`dpad-promo.mp4`](dpad-promo.mp4) is the 41-second promo: 1920x1080 at 60 fps,
with music. This folder also holds the code that renders it, so a new cut can
change a caption, a screen or an install command without starting again.

## Rebuild it

You need Node.js, Google Chrome and `ffmpeg`.

1. Put these files in `scripts/promo/fonts/` (ignored by git):
   - `InterDisplay-SemiBold.otf` and `InterDisplay-Bold.otf` from
     [Inter 4](https://github.com/rsms/inter/releases)
   - `JetBrainsMono-Medium.ttf`, `JetBrainsMono-Bold.ttf` and
     `JetBrainsMono-ExtraBold.ttf` from
     [JetBrains Mono](https://github.com/JetBrains/JetBrainsMono/releases)
   - `SymbolsNerdFontMono-Regular.ttf` from Nerd Fonts'
     [symbols-only font](https://github.com/ryanoasis/nerd-fonts/releases/latest)
2. Download the music, "Stay" by Mauro Urbina, from
   [Mixkit's disco tracks](https://mixkit.co/free-stock-music/disco/).
3. Render:

```bash
cd scripts/promo
npm ci
node render.js --music stay.mp3          # dpad-promo.mp4, 1080p at 60 fps
node render.js --music stay.mp3 --4k --out dpad-promo-4k.mp4
node render.js --frame 33 --out still.jpg  # one frame, 33 seconds in
```

On an M2 Pro, 1080p takes about two minutes and 4K about six. Set `CHROME` to
the browser's path if it isn't Google Chrome in its usual place.

## The README loop

`docs/images/promo.webp`, at the top of the README, is a silent 21-second loop
of the video's main shots, because GitHub doesn't play README videos on its own.
It is rendered straight from the scene at twice the README's width, so the
terminal text is sharp on high-density screens. Cutting it from the 1080p video
looks soft. It needs `img2webp` (`brew install webp`):

```bash
node render.js --loop
```

Readers who ask their system for reduced motion see
`docs/images/promo-still.webp` instead.

## How it works

- `main.js` draws the scene with [three.js](https://threejs.org/). Every cut is
  timed in beats of the music, so a different track needs its own `BPM` and
  `MUSIC_START` in `render.js`.
- `term.js` turns terminal output into the textures on the screens.
- `clips/` holds that output: real `dp` frames recorded from the demo data, as
  `[seconds, text]` pairs. The install commands on the end card are in
  `INSTALL` in `main.js`.
- `render.js` steps through the video in headless Chrome and pipes the frames
  to `ffmpeg`.

The 4K file is not in the repository because of its size.

## Music licence

The music is used under the
[Mixkit Stock Music Free License](https://mixkit.co/license/), which allows it
in videos on web and social media platforms, but not in TV or radio broadcasts,
video games, CDs or DVDs. It is not covered by this repository's licence. Don't
add the track itself to the repository or take it out of the video.
