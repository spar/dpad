#!/usr/bin/env bash
# Regenerates the README screenshots and demo GIF from the running demo
# environment. See scripts/screenshots/README.md.
#
# usage: scripts/screenshots/capture.sh [OUT_DIR]   (default: docs/images)
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
out="${1:-$root/docs/images}"

for tool in python3 node npm docker; do
	command -v "$tool" >/dev/null || { echo "capture: $tool is required" >&2; exit 1; }
done
python3 -c 'import fontTools, brotli' 2>/dev/null || { echo "capture: fonttools is required (pip install 'fonttools[woff]')" >&2; exit 1; }
if [ -z "$(docker ps -q --filter label=com.docker.compose.project=bookshop)" ]; then
	echo "capture: the demo environment isn't running; start it with make demo-up" >&2
	exit 1
fi
[ -d "$here/node_modules" ] || npm --prefix "$here" ci --no-audit --no-fund

mkdir -p "$out"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
# Stand-in temperature sensors, so the host panel shows its Temp row
# wherever this runs; dp reads them instead of /sys.
"$here/sensors.sh" "$work/sensors"
export PATH="$work/sensors/bin:$PATH"
dp="$work/dpad"
make -C "$root" --no-print-directory build BIN="$dp" EXTRA_LDFLAGS="-X github.com/spar/dpad/internal/docker.sysfsRoot=$work/sensors/sys"
# Icons on, whatever the terminal: the images embed the Nerd Font glyphs.
# The settings screen gets the default config, past the first-run welcome;
# the other shots leave tips out so their status lines stay the same.
echo 'icons: nerd' > "$work/icons.yaml"
mkdir -p "$work/home/.config/dpad"
cp "$work/icons.yaml" "$work/home/.config/dpad/config.yaml"
echo 'launches: 1' > "$work/home/.config/dpad/state.yaml"
echo 'tips: off' >> "$work/icons.yaml"

echo "capture: recording the TUI (about 100 seconds; restarts, pauses and stops a few demo containers)"
# The stand-in editor gives the Compose edit review a diff; the scenario discards it.
DPAD_CONFIG="$work/icons.yaml" VISUAL="$here/editor.sh" python3 "$here/drive.py" "$work/raw" 150 30 "$here/tui.json" -- "$dp"
echo "capture: recording the theme gallery"
# Not the user's config, so the picker lists only the built-in themes.
DPAD_CONFIG="$work/icons.yaml" DPAD_THEME=default python3 "$here/drive.py" "$work/raw" 150 30 "$here/themes.json" -- "$dp"
echo "capture: recording the Map"
# Taller than the other screens, so the whole graph and its legend fit.
DPAD_CONFIG="$work/icons.yaml" DPAD_THEME=default python3 "$here/drive.py" "$work/raw" 150 41 "$here/map.json" -- "$dp"
echo "capture: recording the settings screen"
# A fresh HOME, so settings shows the default config path and a plain $EDITOR;
# DOCKER_CONFIG keeps your Docker contexts.
env -u DPAD_CONFIG -u XDG_CONFIG_HOME DOCKER_CONFIG="${DOCKER_CONFIG:-$HOME/.docker}" HOME="$work/home" EDITOR=vim VISUAL= DPAD_THEME=default python3 "$here/drive.py" "$work/raw" 120 19 "$here/settings.json" -- "$dp"
echo "capture: recording the TUI and settings in the ink theme, for the website's light mode"
DPAD_CONFIG="$work/icons.yaml" VISUAL="$here/editor.sh" DPAD_THEME=ink python3 "$here/drive.py" "$work/ink" 150 30 "$here/tui.json" -- "$dp"
env -u DPAD_CONFIG -u XDG_CONFIG_HOME DOCKER_CONFIG="${DOCKER_CONFIG:-$HOME/.docker}" HOME="$work/home" EDITOR=vim VISUAL= DPAD_THEME=ink python3 "$here/drive.py" "$work/ink" 120 19 "$here/settings.json" -- "$dp"
DPAD_CONFIG="$work/icons.yaml" DPAD_THEME=ink python3 "$here/drive.py" "$work/ink" 150 41 "$here/map.json" -- "$dp"
echo "capture: recording CLI commands"
python3 "$here/drive.py" "$work/raw" 160 39 "$here/cli.json" -- bash "$here/cli.sh" "$dp"

echo "capture: rendering"
for name in containers stats projects compose-edit logs details events prune system; do
	node "$here/svg.js" 150 30 dp "$out/$name.svg" "$work/raw/$name.bin"
done
node "$here/svg.js" 150 41 dp "$out/map.svg" "$work/raw/map.bin"
node "$here/svg.js" 120 19 dp "$out/settings.svg" "$work/raw/settings.bin"
mkdir -p "$out/themes"
for snap in "$work"/raw/theme-*.bin; do
	name="$(basename "$snap" .bin)"
	node "$here/svg.js" 150 30 dp "$out/themes/${name#theme-}.svg" "$snap"
done
node "$here/svg.js" 160 39 '~/app' "$out/cli.svg" "$work/raw/cli.bin"
node "$here/svg.js" --anim 10 150 30 dp "$out/demo.svg" "$work"/raw/tour-*.bin
mkdir -p "$out/light"
for name in containers stats projects compose-edit logs details events prune system; do
	node "$here/svg.js" 150 30 dp "$out/light/$name.svg" "$work/ink/$name.bin"
done
node "$here/svg.js" 150 41 dp "$out/light/map.svg" "$work/ink/map.bin"
node "$here/svg.js" 120 19 dp "$out/light/settings.svg" "$work/ink/settings.bin"
node "$here/svg.js" --anim 10 150 30 dp "$out/light/demo.svg" "$work"/ink/tour-*.bin
if node -e "require('playwright')" 2>/dev/null; then
	"$dp" graph -o "$work/graph.html"
	node "$here/graph.js" "$work/graph.html" "$out/graph.png" c:caddy
else
	echo "capture: skipping graph.png, which needs Playwright with Chromium" >&2
fi
python3 "$here/font.py" "$out"/*.svg "$out"/themes/*.svg "$out"/light/*.svg
echo "capture: wrote $out"
