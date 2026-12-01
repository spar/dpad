# Screenshots

`capture.sh` regenerates the images in [docs/images](../../docs/images) from
real `dp` output, so the README stays accurate when the UI changes.

```bash
make demo-up
make screenshots
```

To write somewhere other than `docs/images`, run
`scripts/screenshots/capture.sh OUT_DIR`. A run takes about three minutes.

## Requirements

- Docker with the demo environment running (`make demo-up`)
- Go, to build `dp`
- Python 3 with [fonttools](https://pypi.org/project/fonttools/):
  `pip install 'fonttools[woff]'`
- Node.js and npm. The first run installs the pinned headless xterm.js into
  `node_modules` here.
- The [JetBrains Mono](https://www.jetbrains.com/lp/mono/) Regular and Bold
  TTF files, and `SymbolsNerdFontMono-Regular.ttf` from Nerd Fonts'
  [symbols-only font](https://github.com/ryanoasis/nerd-fonts/releases/latest)
  (`NerdFontsSymbolsOnly.zip`, or `brew install --cask font-symbols-only-nerd-font`)
  for the container icons. `font.py` looks in the usual font folders; set
  `DP_FONT_DIR` if they are elsewhere.

## How it works

1. `drive.py` runs `dp` in a pseudo-terminal at a fixed size, types the keys
   listed in a scenario (`tui.json`, `themes.json`, `map.json`, `settings.json`, `cli.json`) and saves everything `dp`
   writes at each `snap` step and, while recording, ten times a second.
   The TUI scenario restarts, pauses and stops a few demo containers so the
   Events tab has something to show; they are running again afterwards. It
   also opens the bookshop's Compose file with `editor.sh` as the editor, which
   changes an image tag and a memory limit so the edit review has a diff,
   and then discards the edit.
2. `svg.js` replays each saved stream in a headless
   [xterm.js](https://xtermjs.org/) terminal and writes the screen as SVG in
   a window frame. Text stays text, and bars, box lines and braille graphs are drawn as shapes, so the
   images are sharp at any size or zoom. The recorded frames become
   `demo.svg`, a looping CSS animation that draws each distinct row once.
3. `graph.js` opens the page `dp graph` writes in headless Chromium, with
   Caddy's routes traced, and saves it as `graph.png`. It needs
   [Playwright](https://playwright.dev/); without it the run keeps the
   existing `graph.png`.
4. `font.py` embeds the JetBrains Mono and Nerd Font glyphs each image uses,
   so the images look the same in every browser without the fonts installed.

Every run uses `icons: nerd`, whatever terminal you run it from.

The TUI and settings scenarios run a second time with `DPAD_THEME=ink`, into
`docs/images/light/`; the website shows those in its light mode.

The TUI scenario waits about a minute on the Stats tab first so the history
sparklines have data. To change what is captured, edit the scenario files;
the step types are described at the top of `drive.py`.

After a capture, run `make website` to copy the new images into the dpad.sh
website. `go test ./...` fails until you do.
