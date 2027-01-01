// Draws tmux captures (ANSI) of the real dp TUI onto a canvas.
export const COLS = 84,
  ROWS = 24,
  CW = 24,
  CH = 50,
  PAD = 24;
export const W = COLS * CW + PAD * 2,
  H = ROWS * CH + PAD * 2;
const PAL = [
  "#1a2150",
  "#ff5d6c",
  "#3ee089",
  "#ffd046",
  "#6f95ff",
  "#ff7ad9",
  "#3fdcf0",
  "#d5dbf5",
  "#6b77ad",
  "#ff8791",
  "#7cf0ae",
  "#ffe07a",
  "#9db7ff",
  "#ffa3e6",
  "#8aecf8",
  "#ffffff",
];
const BG = "#0b0f2b",
  FG = "#e3e8ff";
const hex = (r, g, b) => "#" + [r, g, b].map((v) => (+v).toString(16).padStart(2, "0")).join("");
function c256(n) {
  if (n < 16) return PAL[n];
  if (n > 231) {
    const v = 8 + (n - 232) * 10;
    return hex(v, v, v);
  }
  n -= 16;
  const f = (v) => (v ? 55 + v * 40 : 0);
  return hex(f((n / 36) | 0), f(((n / 6) | 0) % 6), f(n % 6));
}
export function parse(s) {
  const rows = [];
  let st = { fg: null, bg: null, b: 0, d: 0, r: 0, u: 0 };
  for (const line of s.split("\n").slice(0, ROWS)) {
    const row = [];
    let i = 0;
    while (i < line.length) {
      if (line[i] === "\x1b") {
        const m = /^\x1b\[([0-9;:]*)m/.exec(line.slice(i));
        if (m) {
          i += m[0].length;
          const p = m[1].split(/[;:]/).map(Number);
          for (let k = 0; k < p.length; k++) {
            const v = p[k];
            if (v === 0) st = { fg: null, bg: null, b: 0, d: 0, r: 0, u: 0 };
            else if (v === 1) st.b = 1;
            else if (v === 2) st.d = 1;
            else if (v === 4) st.u = 1;
            else if (v === 7) st.r = 1;
            else if (v === 22) st.b = st.d = 0;
            else if (v === 24) st.u = 0;
            else if (v === 27) st.r = 0;
            else if (v >= 30 && v < 38) st.fg = PAL[v - 30];
            else if (v >= 90 && v < 98) st.fg = PAL[v - 82];
            else if (v >= 40 && v < 48) st.bg = PAL[v - 40];
            else if (v >= 100 && v < 108) st.bg = PAL[v - 92];
            else if (v === 39) st.fg = null;
            else if (v === 49) st.bg = null;
            else if (v === 38 || v === 48) {
              let c;
              if (p[k + 1] === 2) {
                c = hex(p[k + 2], p[k + 3], p[k + 4]);
                k += 4;
              } else {
                c = c256(p[k + 2]);
                k += 2;
              }
              st[v === 38 ? "fg" : "bg"] = c;
            }
          }
          continue;
        }
        i++;
        continue;
      }
      const ch = String.fromCodePoint(line.codePointAt(i));
      i += ch.length;
      row.push({ c: ch, ...st });
    }
    rows.push(row);
  }
  return rows;
}
export function draw(g, rows, base = BG, ink = FG) {
  const light = parseInt(base.slice(1, 3), 16) > 140;
  g.globalAlpha = 1;
  g.fillStyle = base;
  g.fillRect(0, 0, W, H);
  g.textBaseline = "alphabetic";
  g.textAlign = "left";
  rows.forEach((row, y) =>
    row.forEach((c, x) => {
      let fg = c.fg || ink,
        bg = c.bg;
      if (c.r) {
        const t = fg;
        fg = bg || base;
        bg = t;
      }
      const X = PAD + x * CW,
        Y = PAD + y * CH;
      if (bg && bg !== base) {
        g.globalAlpha = 1;
        g.fillStyle = bg;
        g.fillRect(X, Y, CW + 0.5, CH + 0.5);
      }
      if (c.c === " ") return;
      g.fillStyle = fg;
      g.globalAlpha = c.d ? 0.6 : 1;
      const u = c.c.codePointAt(0);
      if (u >= 0x2800 && u < 0x2900) {
        const d = u - 0x2800,
          pos = [
            [0, 0],
            [0, 1],
            [0, 2],
            [1, 0],
            [1, 1],
            [1, 2],
            [0, 3],
            [1, 3],
          ];
        for (let b = 0; b < 8; b++)
          if ((d >> b) & 1) g.fillRect(X + 2 + pos[b][0] * 12, Y + 5 + pos[b][1] * 10.5, 8, 8);
        return;
      }
      if (u >= 0x2581 && u <= 0x2588) {
        const h = (CH * (u - 0x2580)) / 8;
        g.fillRect(X, Y + CH - h, CW + 0.5, h);
        return;
      }
      if (u === 0x258d) {
        g.fillRect(X, Y, (CW * 3) / 8, CH);
        return;
      }
      if (u === 0x2591) {
        g.globalAlpha = 0.22;
        g.fillRect(X, Y + 8, CW + 0.5, CH - 16);
        return;
      }
      if (u === 0x2500) {
        g.fillRect(X, Y + CH / 2 - 1.5, CW + 0.5, 3);
        return;
      }
      if (u === 0x2501) {
        g.fillRect(X, Y + CH / 2 - 4, CW + 0.5, 8);
        return;
      }
      if (u === 0x2502) {
        g.fillRect(X + CW / 2 - 1.5, Y, 3, CH + 0.5);
        return;
      }
      if (u === 0x2503) {
        g.fillRect(X + CW / 2 - 4, Y, 8, CH + 0.5);
        return;
      }
      if (u === 0x25a0) {
        g.fillRect(X + 2, Y + 14, CW - 4, CH - 26);
        return;
      }
      const pua = (u >= 0xe000 && u < 0xf900) || u > 0xf0000;
      if (pua) {
        g.font = "34px NF";
        g.textAlign = "center";
        g.fillText(c.c, X + CW / 2, Y + 37);
        g.textAlign = "left";
        return;
      }
      g.font = (c.b ? "800" : "500") + ' 39.5px "JetBrains Mono"';
      g.fillText(c.c, X, Y + 38.5);
      if (c.u) g.fillRect(X, Y + 44, CW, 2);
    }),
  );
  g.globalAlpha = 1;
  return base;
}
