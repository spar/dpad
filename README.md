<div align="center">

<img src="docs/images/logo.svg" alt="dpad logo" width="112">

# dpad

### Stop juggling `docker ps`, `stats` and `logs`.

One screen to rule them all, for Docker and Podman.

`dp` adds live stats with sparklines, multi-container logs, Compose project controls,<br>
a map of your reverse proxy routes and networks, and a full-screen terminal UI.<br>
Anything it doesn't enhance goes straight to `docker`, or to `podman` where Docker isn't installed.

[![Latest release](https://img.shields.io/github/v/release/spar/dpad)](https://github.com/spar/dpad/releases/latest)
[![CI](https://github.com/spar/dpad/actions/workflows/ci.yml/badge.svg)](https://github.com/spar/dpad/actions/workflows/ci.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/spar/dpad/badge)](https://scorecard.dev/viewer/?uri=github.com/spar/dpad)
![macOS, Linux and Windows](https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20Windows-informational)
[![Works with Docker and Podman](https://img.shields.io/badge/works%20with-Docker%20%7C%20Podman-informational)](#with-podman)
[![GPL-3.0 license](https://img.shields.io/badge/license-GPL--3.0-blue)](LICENSE)
[![Built with Bubble Tea](https://img.shields.io/badge/built%20with-Bubble%20Tea-ff5f87)](https://github.com/charmbracelet/bubbletea)
[![Sponsor](https://img.shields.io/github/sponsors/spar?label=sponsor&logo=githubsponsors&color=ea4aaa)](https://github.com/sponsors/spar)

```sh
brew install spar/tap/dpad
```

<sub>No Homebrew, or on Windows? [Install](#install) has a one-line command for every platform.</sub>

**[Install](#install) · [Quick start](#quick-start) · [Features](#features) · [Commands](#commands) · [Compared with other tools](#compared-with-other-tools) · [Docs](#documentation)**

<picture>
  <source media="(prefers-reduced-motion: reduce)" srcset="docs/images/promo-still.webp">
  <img src="docs/images/promo.webp" alt="Animated tour of the dp terminal UI: all containers in one list, the Containers, Stats, Projects and Logs tabs as floating layers, CPU and memory as 3D bars, a Compose project's logs filtered by regex, and the built-in themes" width="100%">
</picture>

</div>

## Install

dpad needs a running Docker engine or Podman. It uses the `docker` CLI when
it's installed and `podman` otherwise. Homebrew, Scoop and the install scripts
add both `dpad` and the short `dp` command; winget adds `dp` only. Pick one line:

| Platform | Method | Command |
| --- | --- | --- |
| macOS, Linux | [Homebrew](#homebrew) | `brew install spar/tap/dpad` |
| macOS, Linux, WSL2 | [Install script](#install-scripts) | `curl -fsSL https://dpad.sh/install \| sh` |
| Windows | [winget](#winget) | `winget install spar.dpad` |
| Windows | [Scoop](#scoop) | `scoop bucket add spar https://github.com/spar/scoop-bucket; scoop install spar/dpad` |
| Windows | [PowerShell script](#install-scripts) | `irm https://dpad.sh/install.ps1 \| iex` |
| Any | [Release archive](#release-archives), [`go install`](#from-source) or [source](#from-source) | see below |

Then run `dp`. To check the install, run `dp --version`.

### Homebrew

```sh
brew install spar/tap/dpad
```

Upgrade with `brew upgrade dpad`.

### winget

```powershell
winget install spar.dpad
```

Upgrade with `winget upgrade spar.dpad`. Microsoft reviews each version before
it appears, so winget can be a few releases behind. If your shell can't find
`dp` after installing, open a new terminal.

### Scoop

```powershell
scoop bucket add spar https://github.com/spar/scoop-bucket
scoop install spar/dpad
```

Upgrade with `scoop update dpad`.

### Install scripts

For machines without a package manager. Run the same command again to upgrade.
The scripts detect amd64 or arm64, check the download against the release's
SHA-256 checksum, and install for your user only.

```sh
# macOS, Linux or WSL2: installs into ~/.local/bin
curl -fsSL https://dpad.sh/install | sh
```

```powershell
# Windows PowerShell: installs into %LOCALAPPDATA%\Programs\dpad and adds it to your PATH
irm https://dpad.sh/install.ps1 | iex
```

`dpad.sh/install` and `dpad.sh/install.ps1` redirect to
[`scripts/install.sh`](scripts/install.sh) and
[`scripts/install.ps1`](scripts/install.ps1) in this repository, so you can
read them first. If your shell can't find `dp` after the macOS or Linux script,
add `export PATH="$HOME/.local/bin:$PATH"` to your shell profile.

### Release archives

Download the archive for your OS and CPU from
[GitHub Releases](https://github.com/spar/dpad/releases/latest)
(`.tar.gz` for macOS and Linux, `.zip` for Windows), check it against
`SHA256SUMS` and put the `dpad` binary on your PATH.

Releases also carry signed build provenance. With the GitHub CLI you can
check that an archive was built by this repository's release workflow:

```sh
gh attestation verify dpad-linux-amd64.tar.gz --repo spar/dpad
```

### From source

To build from source with **Go 1.26.7+**, run:

```sh
git clone https://github.com/spar/dpad.git
cd dpad
make install
```

Or install the latest release with Go. This puts only the `dpad` command in
`$(go env GOPATH)/bin`, so add `alias dp=dpad` to your shell profile:

```sh
go install github.com/spar/dpad@latest
```

Shell completion, other install locations and troubleshooting are covered in
[Running locally](docs/local-development.md).

## Quick start

```bash
dp                    # full-screen TUI
dp ps -a              # colored, sortable ps
dp stats --sort mem   # live stats, biggest memory users first
dp logs -f api worker # Compose services or containers, one stream
```

Want something to look at? `make demo-up` starts four demo Compose projects
(a web shop, a monitoring stack and a homelab behind Traefik and Caddy, about
20 containers) that exercise every feature (busy CPUs, memory near its limit,
health checks, crash loops, JSON and logfmt logs, proxy routes).
`make demo-down` removes them.

### With Podman

`dp` works with Podman through its Docker-compatible API socket, rootful or
rootless, locally or over SSH. On Linux, enable the socket once and run `dp`;
it finds the Podman socket by itself when there is no Docker one:

```sh
systemctl --user enable --now podman.socket
dp
```

On a Mac, Podman runs in a `podman machine` VM. Point `dp` at its socket:

```sh
export DOCKER_HOST=unix://$(podman machine inspect --format '{{.ConnectionInfo.PodmanSocket.Path}}')
dp
```

Projects started with podman-compose are updated, edited and taken down with
podman-compose. Pods are listed on the Projects tab next to Compose projects,
with pod start, stop, restart and logs. To run the demo on Podman, start each
project with it:

```sh
for p in edge bookshop monitoring homelab; do (cd testenv/$p && podman-compose up -d); done
```

Rootful sockets, SSH servers and the differences from Docker are in
[Using dpad with Podman](https://dpad.sh/docs/podman/).

## Why dp

`docker ps` and `docker stats` are fine for a quick look. Once you run more than
a handful of containers, you start piping through `grep`, opening one terminal
per `docker logs -f`, and re-running commands to see what changed. `dp` keeps
the commands you already know and fills those gaps:

| | `docker` | `dp` |
|---|:---:|:---:|
| Colored container states and a health column | | ✓ |
| Sort `ps`, `images` and `stats` by any column | | ✓ |
| Live CPU and memory graphs on every running container in the list | | ✓ |
| CPU and memory bars, plus two-minute sparklines | | ✓ |
| Network and disk throughput per second | totals only | ✓ |
| Logs from several containers interleaved, with level highlighting | one container¹ | ✓ |
| Regex filter over buffered logs, with match highlighting, and saving what you see to a file | | ✓ |
| Compose projects: grouped stats, project logs, start/stop/restart, image updates | per project dir¹ | ✓ |
| Marks on services whose image has a newer version in the registry, or whose Compose file changed since they were created | | ✓ |
| Edit a Compose file, check it and review the diff before saving, also over SSH | | ✓ |
| Map of which domains reach which containers through Caddy, Traefik or nginx, and the networks between them | | ✓ |
| Container details with environment (secrets masked), DNS names, aliases and labels | raw JSON | ✓ |
| Events timeline, volume and network usage, container shells, processes, files, image layers | separate commands | ✓ in one UI |
| A bell, status line or desktop notification when a container turns unhealthy, runs out of memory or crash loops, while dp is open | | ✓ |
| Copy a name, ID, IP or env value; open a published port in the browser, also over SSH | | ✓ |
| Mark several containers, images, volumes or networks and act on them at once | | ✓ |
| Prune with a list of exactly what will be removed, up to a full `system prune -a` | | ✓ |
| Your own commands on a key, mouse support | | ✓ |
| Every other command and flag | ✓ | ✓ passed through |

<sub>¹ `docker compose logs` and `docker compose up` cover one project at a time, from its directory.</sub>

`dp` talks to the Docker Engine API directly and uses your existing contexts and
`DOCKER_HOST`. Podman serves the same API, so the same features work there. Switching contexts inside `dp` does not change the Docker CLI's
saved current context.

## Features

### Live stats you can sort and read at a glance

<img src="docs/images/stats.svg" alt="Stats tab: containers sorted by CPU with usage bars, network rates, PIDs and a CPU and memory history panel for the selected container" width="100%">

- CPU and memory bars that turn yellow and red as usage climbs.
- Network RX/TX and disk read/write as **rates per second**; press `t` for cumulative totals.
- Sort by CPU, memory, network, disk, PIDs or name with `s`, reverse with `r`.
- CPU and memory **sparklines** for the selected container, with average and peak over the last two minutes.
- Compose projects collapse into one summary row (`v` toggles the flat view).
- Streams that stall or drop reconnect on their own; stale values show `—` instead of old numbers.

### Logs from a whole project in one stream

<img src="docs/images/logs.svg" alt="Project log viewer following 18 containers, filtered with the regex (?i)error|warn and highlighting the matches" width="100%">

- Follow one container, several (`dp logs a b c`), or a whole Compose project (`enter` on a project row, or `dp logs <project>`).
- `dp logs` accepts container names and IDs, Compose service and project names, and unique name prefixes, so `dp logs web` works without typing `myapp-web-1`.
- Every container gets a stable color; stderr lines are marked with `┃`.
- Log levels are highlighted in plain text, JSON, logfmt and nginx formats.
- Press `/` to filter by regular expression. Matches are highlighted and new lines are filtered as they arrive.
- In project logs, `H` lists the containers, noisiest first, and `space` hides one that drowns out the rest.
- `w` wraps long lines and `t` shows timestamps.
- `y` puts a cursor on the newest line: `y` again copies it, `v` or `shift+↑↓` selects a range, and a mouse click or drag works too. `Y` copies every line the filter shows.
- `ctrl+s` saves the lines on screen, filter applied, to a plain text file for a bug report.
- Project logs follow containers as they are scaled, recreated or restarted, and resume from the last timestamp after a reconnect.

### See how traffic reaches your containers

<img src="docs/images/map.svg" alt="Map screen: domains on the left wired to the Caddy and Traefik proxies, then to containers in the bookshop, monitoring and homelab Compose projects, with the shared edge and bookshop_default networks on the right" width="100%">

- `M` opens the Map: domains, reverse proxies, Compose projects and the networks they share, joined by wires.
- Routes are read from Caddy, Traefik, caddy-docker-proxy, Nginx Proxy Manager, SWAG, nginx-proxy and plain nginx, from labels or from the proxy's own config.
- `t` traces the selected container's routes and networks. `tab` switches to a routes list, which warns when a routed container is also published on a host port, and to a grid of containers by network.
- Narrower than 120 columns, the Map shows one container at a time with its routes, networks, addresses and peers.

`dp graph` saves the same map as one self-contained web page and opens it in your
browser. Click a domain, proxy, container or network to trace its paths.
`-f mermaid|d2|dot|json` writes it for other tools instead.

<img src="docs/images/graph.png" alt="dp graph web page: domains, proxies, Compose projects and networks laid out in columns with the paths from one domain highlighted" width="100%">

### Everything else in one place

<table>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/images/containers.svg" alt="Containers tab with the host panel above the list, including CPU and GPU temperatures, then braille CPU and memory graphs, colored states, uptime and a health dot for each container" width="100%"><br>
      <b>Containers</b><br>
      <sub>The host panel on top shows the machine's CPU, memory, load, uptime and, where it has sensors, CPU and GPU temperatures next to what Docker uses (<code>t</code> hides it). Below it, live CPU and memory graphs for each running container, then state, uptime and ports in color, with a dot before the name for health. Start, stop, restart, pause, kill and remove with a confirmation; <code>e</code> opens a shell.</sub>
    </td>
    <td width="50%" valign="top">
      <img src="docs/images/projects.svg" alt="Projects tab grouping containers by Compose project and service" width="100%"><br>
      <b>Compose projects</b><br>
      <sub>Grouped by project and service, with running and unhealthy counts. <code>↑</code> marks a service whose image has a newer version in the registry, and <code>≠</code> one whose Compose file changed since it was created. <code>u</code> previews and runs <code>pull</code> + <code>up -d</code>; <code>D</code> previews <code>compose down</code>.</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/images/details.svg" alt="Container details: overview, Compose info, networks with IPs and DNS names, environment with secrets masked, labels" width="100%"><br>
      <b>Details</b><br>
      <sub><code>d</code> turns <code>docker inspect</code> into sections: state, Compose info, each network with its IP, DNS names and aliases, ports, environment with secrets masked (<code>s</code> reveals them), labels, mounts and health checks. Two columns in a wide terminal, section tabs in a narrow one.</sub>
    </td>
    <td width="50%" valign="top">
      <img src="docs/images/events.svg" alt="Events tab showing kill, stop, start, pause and restart events" width="100%"><br>
      <b>Events</b><br>
      <sub>A live timeline of lifecycle and health events, filterable by container, project, service or event type.</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/images/prune.svg" alt="Prune preview listing the stopped demo containers that would be removed" width="100%"><br>
      <b>Prune</b><br>
      <sub><code>X</code> lists the stopped containers, unused images, volumes, networks or build cache a prune would remove, or all of them at once like <code>docker system prune -a</code>, then removes exactly those after <code>y</code>.</sub>
    </td>
    <td width="50%" valign="top">
      <img src="docs/images/compose-edit.svg" alt="Reviewing an edit to the demo Compose file: valid, the image change it makes, and a diff" width="100%"><br>
      <b>Edit Compose files</b><br>
      <sub><code>e</code> on a project opens its Compose file in the built-in editor, with YAML colors, find and go to line, or in your own editor. dpad checks the result with <code>docker compose config</code>, shows what changes and a diff, then saves it and can go straight on to an update. Works for projects on an SSH host too.</sub>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/images/settings.svg" alt="Settings screen listing the theme, Docker context, editor, CPU graph style, host panel, alerts, tips, icons, mouse setting and config file" width="100%"><br>
      <b>Settings</b><br>
      <sub><code>o</code> lists the theme, Docker context, editor, CPU graph style (braille, bars, meter or off), host panel, proxy config, update check, alerts, tips, icons, mouse setting and config file. <code>enter</code> on a row opens its picker or cycles the graph style, host panel, proxy config, update check, alerts, tips or icon mode. Theme, editor, graph style, host panel, proxy config, update check, alerts, tips and icons are saved to <code>config.yaml</code>; a context choice lasts for the session.</sub>
    </td>
    <td width="50%" valign="top">
      <img src="docs/images/system.svg" alt="System screen with host and engine details, CPU, memory and disk usage, a docker system df table and the host's temperature sensors" width="100%"><br>
      <b>System</b><br>
      <sub><code>I</code> shows the daemon's host and engine: OS, kernel, cores, memory, uptime and load, Docker and API versions, runtime, storage and cgroup drivers, CPU, memory and disk usage, every temperature sensor and fan, and what <code>docker system df</code> reports, with reclaimable space. Over SSH it describes the server.</sub>
    </td>
  </tr>
  <tr>
    <td colspan="2" valign="top">
      <b>Keys on the selected row</b><br>
      <sub><code>y</code> copies its name, ID, image, IP or path, or any value in details, also over SSH. <code>w</code> opens a published port in the browser, through an SSH tunnel when the port is bound to the server's <code>127.0.0.1</code>. <code>T</code> lists the container's processes. <code>F</code> browses its files, even without a shell, and copies them in or out; on a volume it browses the volume. <code>L</code> shows an image's layers with each build step's size and command. <code>space</code> and <code>ctrl+a</code> mark rows, so one key starts, stops or removes all of them after a single preview.</sub>
    </td>
  </tr>
  <tr>
    <td colspan="2" valign="top">
      <b>Custom commands and mouse</b><br>
      <sub>Bind your own commands to keys in <code>~/.config/dpad/config.yaml</code>, run against the selected container or Compose project. Click tabs and rows, double-click to open, scroll with the wheel. See <a href="docs/usage.md#custom-commands">Custom commands</a>.</sub>
    </td>
  </tr>
</table>

The **Images**, **Volumes** and **Networks** tabs show which containers, running
or stopped, use each image, volume or network. Press `c` to switch to another
Docker context for the current session; the picker shows which contexts are
reachable and whether each runs Docker or Podman. To watch several hosts in one
list, pass `-H` once per host, list them under `hosts:` in `config.yaml`, or
mark contexts with `space` in the picker; a HOST column appears and `H` shows
one host at a time. See [Several hosts at once](docs/usage.md#several-hosts-at-once).

### A better `docker` for everyday commands

<img src="docs/images/cli.svg" alt="dp ps -a sorted by status, and dp logs interleaving three containers with highlighted log levels" width="100%">

The CLI commands keep Docker's flags and add sorting and color. Output stays plain
when piped, when `NO_COLOR` is set, or with `--no-color`, so scripts keep working.

### Remote daemons over SSH

```bash
DOCKER_HOST=ssh://me@server dp
```

`dp` opens one SSH tunnel to the remote socket and draws the UI locally, so
moving through lists doesn't wait on the network. Your `~/.ssh/config`, agent and
known hosts apply, rootless sockets work (`ssh://me@server/run/user/1000/docker.sock`),
dropped connections reconnect in the background, and `e` edits a project's
Compose file on the server through the same connection. The host panel and
System screen read the server's `/proc` and `/sys` over SSH, so they show the
server's CPU, memory, load, disk and temperatures, not your laptop's. Details are in
[Daemon connection](docs/usage.md#daemon-connection).

### Themes

<img src="docs/images/themes/matrix.svg" alt="The Containers tab in the matrix theme: green text on black" width="100%">

dpad ships eleven color themes, from the default that follows your terminal's
palette to matrix, amber CRT, black and white, high contrast and two light
themes, including ink, black on white like an e-ink screen.
Press `C` (or open settings with `o`) to preview them live and save your pick, or set `theme: matrix` in `config.yaml`. A
theme is one YAML file, so you can write your own or contribute one. See the
[gallery and theme guide](docs/themes.md).

<sub>All screenshots are real, unedited output from the bundled demo environment (`make demo-up`), captured with `make screenshots`.</sub>

## Commands

| Command | What it adds over docker |
|---|---|
| `dp` | Full-screen TUI: Containers, Images, Stats, Projects, Events, Volumes and Networks tabs, with filtering, details, logs, shells and confirmed actions, plus the Map, System and Prune screens |
| `dp ps [-a] [-f name=value...] [--sort name\|created\|status] [-r]` | State colors (running, exited ok/error, paused, restarting), a health badge, and compact `8080→80/tcp` ports |
| `dp images [--sort size\|created\|name] [-r]` | Human sizes and a total-size footer; dangling images are dimmed |
| `dp stats [--sort cpu\|mem\|net\|io\|pids\|name] [-r] [--no-stream] [--totals]` | Live sorting, CPU/memory bars, network/disk throughput; `t` toggles rates and totals |
| `dp graph [-f html\|mermaid\|d2\|dot\|json] [-o FILE]` | Maps Compose projects, shared networks and reverse proxy routes (Caddy, Traefik, Nginx Proxy Manager, SWAG, nginx-proxy, nginx) as a self-contained web page, or as a graph for other tools. `M` shows the same map in the TUI |
| `dp themes` | Lists the color themes with a swatch of each; pick one with `--theme`, `DPAD_THEME` or `theme:` in `config.yaml` |
| `dp logs [-f] [-n N] [-t] [--since T] [--grep RE] TARGET...` | Accepts containers, Compose services and projects, and unique name prefixes. Interleaves containers with colored name prefixes, highlights log levels, marks stderr with `┃`, highlights `--grep` matches |

Sorts default to the natural direction for each key: biggest first for numbers,
A to Z for names. `-r` reverses.

**Passthrough.** These go to `docker` unchanged, so you can type `dp` wherever you
would type `docker`:

- Commands `dp` doesn't implement: `dp network ls`, `dp exec -it web sh`
- Flags `dp` doesn't implement: `dp ps --format '{{.Names}}'`, `dp ps -q`
- Docker global flags: `dp --context prod ps`
- `dp stats web db`, because docker already handles selecting containers

### Main TUI keys

| Key | Action |
|---|---|
| `tab` / `1`–`7` | switch tab |
| `↑↓` `j k` `pgup pgdn` `g G` | move |
| `/` | filter the current tab |
| `s` / `r` | cycle sort key / reverse |
| `enter` | follow logs of the selected container or Compose project |
| `d` | details |
| `e` | open a shell in the container |
| `w` | open the container's published port in the browser; over `ssh://` it uses the server's address, or an SSH tunnel for ports bound to `127.0.0.1`, which `x` in the picker closes (also from details) |
| `T` | the container's processes, like `docker top`, refreshed every 2 seconds (also from details) |
| `F` | browse the container's files, read text files, download them (`ctrl+s`) or upload from this computer (`u`); works without a shell in the container (also from details). On the Volumes tab, browse the volume's files |
| `L` | an image's layers: each build step's size, share and command, `enter` for the whole command (Images tab, also from image details) |
| `y` | copy the row's name, ID, image, IP or path, or a value in details, to the clipboard (works over SSH with OSC 52) |
| `S` / `x` / `R` | start / stop / restart, after a `y/N` confirmation |
| `P` / `K` / `D` | pause / kill / remove (`S` resumes a paused container) |
| `space` / `ctrl+a` | mark rows on Containers, Images, Volumes or Networks; the action keys then preview and act on all marked rows (`D` removes volumes and networks) |
| `e` on a project | edit its Compose file in the built-in editor or your own, check it, then save and update (Projects tab) |
| `D` on a project | preview and run `docker compose down`, keeping volumes unless you press `v` (Projects tab) |
| `u` / `U` | update the selected / all Compose projects: `pull`, then `up -d`, with live progress (Projects tab) |
| `N` | check registries for newer images now; `↑` marks them (dp also checks at start and every 6 hours) |
| `M` | the Map: proxy routes, Compose projects and shared networks |
| `I` | the System screen: host, engine and `docker system df` |
| `X` | preview a prune, then remove exactly what it lists |
| `c` | choose a Docker context |
| `C` | choose a color theme, previewed live |
| `o` | settings: theme, Docker context, editor, CPU graph style, host panel, proxy config, update check, alerts, tips, icons, mouse, config file location |
| `ctrl+r` | refresh, and recheck Compose drift |
| `:` / `ctrl+p` | command palette: search every action of the current view and run it |
| `?` / `q` | help for the current view / quit |

The full key list and the behavior of each tab are in [docs/usage.md](docs/usage.md).

## Performance

`dp` is built to stay responsive with hundreds of containers and to cost little
while it sits open in a terminal tab.

**How it stays light**

- One Docker event subscription drives the container lists, Projects and the Events timeline. Bursts of events are coalesced into at most one list refresh per second.
- Stats updates are batched before redrawing, and the Containers tab redraws its CPU and memory graphs only for the rows on screen. Project grouping, rates and sparklines are computed from the same stream and add no Docker requests.
- Buffers have fixed limits: 5,000 log lines, 1,000 events, and 120 one-second history buckets (about 6 KiB) per container.
- The TUI renders at up to 120 frames per second, and frames that haven't changed write nothing. Over SSH, event and log redraws are batched further.

**Measured with the demo running (18 containers)**

| | Result |
|---|---|
| Binary | 13.8 MiB on linux/amd64, static and stripped (`CGO_ENABLED=0`) |
| Memory | about 28.5 MiB resident with the TUI open and live stats streaming |
| CPU | about 2% of one core in the same state, including the host usage rows (30-second average) |
| `dp ps -a` | 101 to 103 ms, against 126 to 132 ms for `docker ps -a` (mean of 50 runs) |
| `dp images` | 211 to 235 ms, against 226 to 246 ms for `docker images` (mean of 50 runs) |

**Microbenchmarks with 1,000 containers** (`go test -bench`)

| Operation | Time per op |
|---|---|
| Move the selection and redraw the Containers tab (140×40 terminal) | 0.09 ms |
| Move the selection and redraw the Projects tab (100 projects) | 0.13 ms |
| Apply a stats tick to the Containers tab with CPU and memory graphs, then redraw | 0.23 ms |
| Redraw the Stats tab | 0.04 ms |
| Apply a stats batch for 1,000 containers, then redraw (100 collapsed projects) | 1.4 ms |
| Apply a stats batch for 1,000 containers, then redraw (flat view) | 4.6 ms |
| Record one sparkline sample | 14 ns, 0 allocations |
| Compute network and disk rates for one sample | 40 ns, 0 allocations |

<sub>Measured on a 4-vCPU Intel Xeon @ 2.30 GHz Linux VM with Docker Engine 29.9 and Go 1.27.4, on 7 December 2026. Your numbers will differ; reproduce the benchmarks with
<code>go test -run '^$' -bench . -benchmem ./internal/...</code>, or compare with an earlier release on your machine with <code>make perf BASE=&lt;tag&gt;</code>.</sub>

## Compared with other tools

[lazydocker](https://github.com/jesseduffield/lazydocker),
[dry](https://github.com/moncho/dry), [ctop](https://github.com/bcicen/ctop),
[oxker](https://github.com/mrjackwills/oxker) and
[dtop](https://github.com/amir20/dtop) are all good terminal tools for Docker.
This table covers where they differ from `dp`:

| | dpad | lazydocker | dry | ctop | oxker | dtop |
|---|:---:|:---:|:---:|:---:|:---:|:---:|
| Also replaces `docker` commands in the shell | ✓ | | | | | |
| Compose projects view | ✓ | ✓ | ✓ | | | column only |
| Logs from several containers in one stream | any mix of containers, services and projects | per service or project | per service or project | | | |
| Search or filter logs | live regex filter | | search | | search | |
| Save logs to a file | ✓ | | | | ✓ | |
| Events timeline | ✓ filterable | | last 10 events | | | |
| Prune | ✓ with a preview | ✓ | ✓ | | | |
| Act on several containers at once | ✓ marked rows | bulk commands | | | | ✓ |
| Image layer history | ✓ | ✓ | ✓ | | | |
| Compose drift (file changed since the containers were created) | ✓ | | ✓ | | | |
| Newer image in the registry | ✓ | | | | | |
| Custom commands | ✓ | ✓ | | | | |
| Several hosts in one view | | | | | | ✓ |
| Podman, including podman-compose projects and pods | ✓ | | | | | |
| Docker Swarm | | | ✓ | | | |

<sub>Based on each project's README, docs and release notes as of 24 November 2026 (the Podman row as of 2 December 2026, the rows for saving logs, several containers, layers, drift and newer images as of 7 December 2026). An empty cell means the feature isn't documented there, not that it can't be done another way.</sub>

Each of them also does things `dp` doesn't. lazydocker has the largest community,
attaches to containers and lets you replace the command behind each Compose
action. dry manages Swarm. dtop watches several hosts in one table. ctop is a minimal `top` for containers, though
its last release was v0.7.7 in March 2022. More tools are listed in
[Awesome Docker](https://github.com/veggiemonk/awesome-docker#terminal).

## Documentation

Task guides and comparisons are on the website: [dpad.sh/docs](https://dpad.sh/docs/) and [dpad.sh/compare](https://dpad.sh/compare/). The reference lives here:

- **[Using dpad](docs/usage.md):** every tab, key and action, Compose updates, stats details, contexts and SSH.
- **[Themes](docs/themes.md):** the built-in themes, choosing one, writing your own, and the theme file format.
- **[Running locally](docs/local-development.md):** prerequisites for macOS, Linux and Windows, building, installing, troubleshooting.
- **[Demo environment](testenv/README.md):** what each demo container shows, plus a guided feature tour.
- **[Self-hosted CI runners](docs/self-hosted-runner.md):** running CI on your own Docker hosts with the shared runners from gh-private-runners.
- **[Package managers](docs/package-managers.md):** how releases update the Homebrew tap, Scoop bucket and winget package (and the AUR package once it is set up), and their one-time setup.

## Contributing

Issues and pull requests are welcome. Before opening a pull request:

```bash
make test vet lint
```

Tests use fakes rather than a live Docker daemon, so they run anywhere. Commit
messages follow [Conventional Commits](https://www.conventionalcommits.org/)
(`fix(stats): ...`, `feat(tui): ...`). [CONTRIBUTING.md](CONTRIBUTING.md) has
the checklist, including how to add a theme, and [AGENTS.md](AGENTS.md)
describes the code layout and conventions in more detail.

| Path | Contents |
|---|---|
| `cmd/` | cobra commands and passthrough routing |
| `internal/config/` | the optional `config.yaml`: settings and custom commands |
| `internal/docker/` | Engine API client, contexts, stats math, events, log streaming |
| `internal/render/` | styles from the active theme, ANSI-aware table, formatters, log-level highlighting |
| `internal/theme/` | loads and validates theme files |
| `internal/passthrough/` | runs the real `docker` (or `podman`) binary |
| `internal/sortx/` | sort keys shared by the CLI and the TUI |
| `internal/topology/` | the Map and `dp graph`: proxy routes, projects and networks |
| `themes/` | the built-in themes, one YAML file each |
| `internal/tui/` | the Bubble Tea app and its views |
| `testenv/` | demo Compose environment |
| `scripts/screenshots/` | regenerates the README images from the demo environment |
| `website/` | the dpad.sh site; edit `website/pages/` and run `make website` |

## Sponsoring

If dpad saves you time, you can support its development through
[GitHub Sponsors](https://github.com/sponsors/spar).

## Acknowledgements

`dp` is built on [Bubble Tea](https://github.com/charmbracelet/bubbletea),
[Bubbles](https://github.com/charmbracelet/bubbles) and
[Lip Gloss](https://github.com/charmbracelet/lipgloss) from Charm,
[Cobra](https://github.com/spf13/cobra), and the
[Moby](https://github.com/moby/moby) Engine API client.

## License

dpad is free software under the [GNU General Public License v3.0](LICENSE)
(GPL-3.0-only), with the attribution and naming terms in [NOTICE](NOTICE). You
can use, modify, fork and sell it, but anything you distribute that is based on
dpad must be released under the same license with its source, keep the
attribution, and use a different name. Earlier versions were published under
the MIT License.
