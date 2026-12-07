#!/usr/bin/env python3
"""Measure idle CPU and memory of dp builds against a running daemon.

    scripts/perf/idle.py BASE_BINARY HEAD_BINARY [--seconds 45] [--rounds 2]

Each binary runs in a 140x40 tmux session with an empty config, on the
Containers tab, for a warm-up and then the measured window. CPU comes from
/proc for every process in dp's session (dp plus the host usage loop), memory
is dp's resident set at the end. The builds alternate so drift hits both.
Linux only; needs tmux and a daemon with containers (make demo-up).
"""
import argparse
import os
import statistics
import subprocess
import tempfile
import time

SESSION = "dpad-perf-idle"


def stat(pid):
    with open(f"/proc/{pid}/stat") as f:
        s = f.read()
    return s[s.rindex(")") + 2:].split()


def session_ticks(sid):
    total = 0
    for p in os.listdir("/proc"):
        if not p.isdigit():
            continue
        try:
            f = stat(p)
        except OSError:
            continue
        if f[3] == sid:  # utime, stime, cutime, cstime
            total += sum(int(x) for x in f[11:15])
    return total


def measure(binary, seconds, warmup):
    cfg = tempfile.mkdtemp()
    os.makedirs(os.path.join(cfg, "dpad"))
    open(os.path.join(cfg, "dpad", "config.yaml"), "w").close()
    env = dict(os.environ, XDG_CONFIG_HOME=cfg, XDG_STATE_HOME=tempfile.mkdtemp())
    subprocess.run(["tmux", "kill-session", "-t", SESSION], stderr=subprocess.DEVNULL)
    subprocess.run(["tmux", "new-session", "-d", "-s", SESSION, "-x", "140", "-y", "40", binary], env=env, check=True)
    try:
        time.sleep(warmup)
        pid = subprocess.check_output(["tmux", "list-panes", "-t", SESSION, "-F", "#{pane_pid}"]).split()[0].decode()
        sid = stat(pid)[3]
        hz = os.sysconf("SC_CLK_TCK")
        a, t0 = session_ticks(sid), time.time()
        time.sleep(seconds)
        b, t1 = session_ticks(sid), time.time()
        with open(f"/proc/{pid}/status") as f:
            rss = next(int(l.split()[1]) for l in f if l.startswith("VmRSS:"))
        screen = subprocess.check_output(["tmux", "capture-pane", "-t", SESSION, "-p"]).decode()
        if "disconnected" in screen or "Cannot connect" in screen:
            raise SystemExit(f"{binary} could not reach the daemon:\n{screen}")
        return 100 * (b - a) / hz / (t1 - t0), rss / 1024
    finally:
        subprocess.run(["tmux", "kill-session", "-t", SESSION], stderr=subprocess.DEVNULL)


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("base")
    ap.add_argument("head")
    ap.add_argument("--seconds", type=int, default=45)
    ap.add_argument("--warmup", type=int, default=15)
    ap.add_argument("--rounds", type=int, default=2)
    args = ap.parse_args()
    results = {"base": [], "head": []}
    for i in range(args.rounds):
        order = ["base", "head"] if i % 2 == 0 else ["head", "base"]
        for side in order:
            results[side].append(measure(getattr(args, side), args.seconds, args.warmup))
    print("## Idle with the TUI open\n")
    print(f"Containers tab, {args.seconds} s after {args.warmup} s of warm-up, median of {args.rounds}.\n")
    print("| | CPU (one core) | Resident memory |")
    print("|---|---:|---:|")
    for side in ("base", "head"):
        cpu = statistics.median(r[0] for r in results[side])
        rss = statistics.median(r[1] for r in results[side])
        print(f"| {side.capitalize()} | {cpu:.2f}% | {rss:.1f} MiB |")
    print()


if __name__ == "__main__":
    main()
