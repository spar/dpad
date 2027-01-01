#!/usr/bin/env python3
"""loop.py [VIDEO] [OUT]: cut the README's silent loop from the promo video."""

import subprocess
import sys
import tempfile
from pathlib import Path

from PIL import Image

HERE = Path(__file__).resolve().parent
BEAT = 60 / 118
FPS = 15

# Start and end of each shot, in beats. The loop starts on the full terminal,
# because that is what shows while the page loads, and ends on the typed
# command that leads back to it.
SHOTS = [(7.6, 16), (27.3, 34.6), (37, 48.1), (50, 59.1), (1.6, 7.6)]


def main():
    video = sys.argv[1] if len(sys.argv) > 1 else HERE / "dpad-promo.mp4"
    out = sys.argv[2] if len(sys.argv) > 2 else HERE.parents[1] / "docs/images/promo.webp"

    cuts = "".join(
        f"[0:v]trim={a * BEAT:.4f}:{b * BEAT:.4f},setpts=PTS-STARTPTS[s{i}];"
        for i, (a, b) in enumerate(SHOTS)
    )
    labels = "".join(f"[s{i}]" for i in range(len(SHOTS)))
    graph = f"{cuts}{labels}concat=n={len(SHOTS)},fps={FPS},scale=1000:-2:flags=lanczos[loop]"

    with tempfile.TemporaryDirectory() as tmp:
        subprocess.run(
            ["ffmpeg", "-v", "error", "-i", video, "-filter_complex", graph,
             "-map", "[loop]", f"{tmp}/%04d.png"],
            check=True,
        )
        first, *rest = [Image.open(p) for p in sorted(Path(tmp).glob("*.png"))]
        # kmax=1 stores every frame whole. Frames stored as changes leave faint
        # boxes behind in the plain background.
        first.save(out, save_all=True, append_images=rest, duration=round(1000 / FPS),
                   loop=0, quality=40, method=6, kmin=0, kmax=1)


if __name__ == "__main__":
    main()
