// The live demo on /try/: dpad compiled to WebAssembly, drawn by xterm.js.
// It starts on load, unless the browser asks to save data: then it waits
// for Start.
(function () {
  "use strict";
  var box = document.querySelector(".term");
  if (!box) return;
  var screen = document.getElementById("term");
  var start = box.querySelector(".start");
  var ended = box.querySelector(".term-ended");
  var term, fit, running = false;

  var palette = ["#1d2130", "#f2777a", "#8fd18b", "#f6c177", "#7aa2f7", "#c49cf2", "#6fd3e3", "#c7ccd8",
    "#5c6377", "#ff8f92", "#a6e3a1", "#f9d58e", "#94b6ff", "#d6b4fa", "#8be4f0", "#eef1f6"];
  var names = ["black", "red", "green", "yellow", "blue", "magenta", "cyan", "white"];
  var theme = { background: "#141721", foreground: "#d8dee9", cursor: "#141721", selectionBackground: "#2d3550" };
  names.forEach(function (n, i) {
    theme[n] = palette[i];
    theme["bright" + n[0].toUpperCase() + n.slice(1)] = palette[i + 8];
  });

  // Big enough that the Containers tab fills about 34 rows, so a wide
  // window isn't mostly empty, but never under 80 columns.
  function fontSize() {
    var w = screen.clientWidth, h = screen.clientHeight;
    var px = Math.min(w / (80 * 0.6), h / (34 * 1.5));
    return Math.max(6, Math.min(24, Math.floor(px)));
  }

  // The page fills the window below wherever the header ends.
  var main = box.closest(".try");
  function fitPage() {
    main.style.height = Math.max(420, window.innerHeight - main.getBoundingClientRect().top - window.scrollY) + "px";
  }
  fitPage();
  window.addEventListener("resize", fitPage);

  function size() {
    if (term.options.fontSize !== fontSize()) term.options.fontSize = fontSize();
    fit.fit();
    return [term.cols, term.rows];
  }

  window.dpadPage = {
    icons: "off",
    write: function (bytes) { term.write(bytes); },
    size: size,
    exited: function () {
      running = false;
      term.reset();
      ended.hidden = false;
    },
  };

  function send(s) {
    if (!window.dpad) return;
    if (!running) { running = true; ended.hidden = true; }
    window.dpad.input(s);
  }

  function begin() {
    if (term) return;
    start.disabled = true;
    start.textContent = "Loading…";
    term = new Terminal({
      fontFamily: '"JetBrains Mono", ui-monospace, Menlo, Consolas, monospace',
      fontSize: 14, lineHeight: 1.15, theme: theme, cursorBlink: false,
      scrollback: 0, macOptionIsMeta: true,
      // Dim grey text in the TUI palette falls under 4.5:1 on the dark
      // background; xterm lightens such text until it reads.
      minimumContrastRatio: 4.5,
      // Bubble Tea sees no tty here, so it writes \n where a raw terminal
      // would need \r\n.
      convertEol: true,
    });
    fit = new FitAddon.FitAddon();
    term.loadAddon(fit);
    box.dataset.state = "loading";
    term.open(screen);
    size();
    term.onData(send);
    term.onBinary(send);
    term.onResize(function (s) { if (window.dpad) window.dpad.resize(s.cols, s.rows); });
    new ResizeObserver(function () { size(); }).observe(screen);

    var go = new Go();
    WebAssembly.instantiateStreaming(fetch("/demo/dpad.wasm"), go.importObject).then(function (r) {
      box.dataset.state = "running";
      running = true;
      term.focus();
      go.run(r.instance);
    }).catch(function (err) {
      box.dataset.state = "idle";
      term.dispose();
      term = null;
      start.disabled = false;
      start.textContent = "Could not load the demo: " + err.message;
    });
  }
  start.addEventListener("click", begin);
  if (!(navigator.connection && navigator.connection.saveData)) begin();

  document.querySelectorAll(".pad button").forEach(function (b) {
    b.addEventListener("click", function () {
      send(b.dataset.key);
      if (term && !matchMedia("(pointer: coarse)").matches) term.focus();
    });
  });
})();
