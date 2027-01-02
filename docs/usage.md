# Using dpad

The full reference for the `dp` terminal UI and its connection handling. For an
overview, installation and screenshots, see the [README](../README.md).

- [Keys](#keys)
- [Mouse](#mouse)
- [Containers](#containers): live CPU and memory, [host panel and System screen](#host-panel-and-system-screen), icons, details, shells, [files](#files), [copy](#copy-to-the-clipboard), [marking rows](#mark-rows-and-act-on-them-all)
- [Logs](#logs): regex filter, wrap, timestamps, saving to a file
- [Projects](#projects): grouped view, [compose down](#take-a-project-down), project logs, start/stop/restart, [newer images](#newer-images), [Compose drift](#compose-drift), [image updates](#update-compose-projects), [editing a Compose file](#edit-a-compose-file)
- [Images](#images): details, [layers](#image-layers), removal
- [Events](#events)
- [Volumes](#volumes)
- [Networks](#networks)
- [Map](#map): proxy routes, Compose projects and shared networks, `dp graph`
- [Prune](#prune): stopped containers, unused images, volumes, networks and build cache, or a whole system prune
- [Stats](#stats): Compose grouping, history sparklines, I/O rates, stream recovery
- [Custom commands](#custom-commands): the config file, key bindings, templates
- [Narrow terminals](#narrow-terminals)
- [Responsiveness](#responsiveness)
- [Colors](#colors): themes, `NO_COLOR`
- [Daemon connection](#daemon-connection): contexts, remote daemons over SSH, connection status, switching contexts, several hosts at once
- [Debug log](#debug-log): an opt-in local log for bug reports


## Keys

| Key | Action |
|---|---|
| `tab` / `shift+tab` / `1-7` | switch tab |
| `↑↓` `j k` `pgup pgdn` `g G` | move |
| `/` | filter the current tab (`enter` keeps, `esc` clears) |
| `s` / `r` | cycle sort key / reverse |
| `t` (Stats) | toggle network/disk rates and cumulative totals; sorting follows the mode |
| `v` (Stats) | toggle Compose projects / flat containers |
| `space` / `enter` (Stats project) | expand/collapse a project; `space` on a member returns to its project |
| `d` | open details of the selected container or image (`esc` back) |
| `w` | open the selected container's published TCP port in the browser (`open`, `xdg-open` or the Windows URL handler). With several ports a picker lists them: `enter`/`w` open, `t` open through an SSH tunnel (`ssh://` daemons only), `y` copy the URL, `x` close the port's open tunnel. A local daemon opens `localhost`, a `tcp://` daemon its host name, and an `ssh://` daemon the SSH host; a port bound to `127.0.0.1` on the server goes through `ssh -L` to a free local port, which stays open until `dp` exits or you close it: a port with an open tunnel always opens the picker, which shows the tunnel's local address, and `x` closes it. The status line shows the URL tried. Also from details |
| `T` | show the processes running in the selected container, as `docker top` lists them, read again every 2 seconds; also from details (`enter` logs, `d` details, `esc` back) |
| `F` | [browse the selected container's files](#files): read text files, download to this computer (`ctrl+s`) or upload from it (`u`); also from details |
| `e` | choose a shell executable for the selected container (`enter` opens, `esc` cancels) |
| `y` | [copy](#copy-to-the-clipboard) the selected row's name, ID, image, IP or path, or a value in details; `y` again copies the first |
| `enter` | follow logs of the selected container (`esc` back) |
| `space` (Projects) | expand/collapse the selected project |
| `enter` (project row) | follow logs across the selected project (`esc` back) |
| `enter` (Images) | inspect the selected image |
| `d` / `enter` (Events) | inspect the event's container |
| `d` / `enter` (Volumes) | inspect the selected volume and its container references |
| `F` (Volumes) | [browse the selected volume's files](#volume-files), through a running container that mounts it or a short-lived helper container; also from volume details |
| `d` / `enter` (Networks) | inspect the selected network |
| `tab` (network details) | switch metadata / endpoints; `d` or `enter` on an endpoint opens container details |
| `r` / `g` (Events) | reverse time order / return to newest and follow arrivals |
| `L` (Images) or `enter`/`L` (image details) | [layers](#image-layers): each build step's size, age and command; `enter` shows a step's whole command |
| `x` (Images or image details) | confirm removal of the selected tag or image |
| `S` / `x` / `R` | start (or unpause) / stop / restart (asks y/N) |
| `P` / `K` / `D` | pause / kill (SIGKILL) / remove, killing a running container first (asks y/N) |
| `space` / `ctrl+a` (Containers, Images, Volumes, Networks) | mark the selected row / every shown row for a bulk action; `esc` clears the marks |
| `S` `x` `R` `P` `K` `D` with marked containers | preview the marked containers, then `y` acts on all of them and shows each result |
| `x` with marked images | remove the marked tags one at a time; an image goes with its last tag, one a container uses is kept |
| `D` (Volumes, Networks) | remove the selected volume or network, or every marked one, after a preview and `y` |
| `e` (Projects, on a project row) | edit one of the project's Compose files in your editor, then review, save and update |
| `D` (Projects, on a project row) | preview `docker compose down` (or `podman-compose down`) for the project; `v` also deletes its volumes |
| `u` / `U` (Projects) | preview image updates for the selected project / all discovered projects |
| `N` | [check registries for newer images](#newer-images) now, without pulling |
| `X` | preview a prune of stopped containers or unused images, volumes, networks or build cache, or a `docker system prune -a` (asks y) |
| `ctrl+r` | refresh |
| `c` (list tabs) | choose a Docker context for this session; `space` marks several to [watch at once](#several-hosts-at-once) |
| `H` | with [several hosts](#several-hosts-at-once): show all of them, then each one by itself |
| `C` | choose a color theme; the screen previews each one (`enter` keeps it and saves it to `config.yaml`, `esc` cancels) |
| `o` | settings: shows the theme, Docker context, editor, CPU graph, host panel, proxy config, update check, alerts, tips, icons, mouse setting and config file location; `enter` on a row opens its picker, or cycles the CPU graph style, host panel, proxy config, update check, alerts, tips or icon mode |
| `t` (Containers) | show or hide the [host panel](#host-panel-and-system-screen) |
| `I` | the [System screen](#host-panel-and-system-screen): the daemon's host, engine versions, usage and `docker system df` |
| `M` | the [Map](#map): which domains reach which containers through reverse proxies, and the networks that join them |
| `:` / `ctrl+p` | [command palette](#command-palette): search the actions of the current view and run one |
| `?` | help |
| `q` | quit |

Keys you bind in the [config file](#custom-commands) appear in `?` help and the
command palette for the tabs they apply to. When help is taller than the
window, `↑`/`↓` and `pgup`/`pgdn` scroll it and any other key closes it.
Help ends with the dpad logo and the version you're running; the settings
screen shows them too, under its rows, when the window has room.

### Command palette

`:` or `ctrl+p` on a tab, in the log viewer or in the Map opens a list of every
action `?` help lists there, with its key: the tab's own actions, the global
ones (switching tabs, settings, themes, contexts, the System screen and the
Map, prune) and your custom commands. Type to search it. Words match by their
start or as a run of letters, so `pr img` finds "prune … images" and `rest`
finds "restart". Typing an action's exact key, such as `M`, puts it first.
`↑`/`↓` (or `ctrl+p`/`ctrl+n`) choose, `enter` runs the action as if its key
was pressed, and `esc` closes the palette. Help and the palette read one list,
so an action in one is always in the other.

The footer lists the keys for the selected row first, then the tab's own, then
the general ones (`/`, sort, `tab`), which a narrow terminal leaves out first.
`o settings`, `: commands`, `? help` and `q quit` stay at its right edge; below
80 columns `o` makes way. The right end of the tab bar shows the daemon's
context and engine version, or that dp is connecting or reconnecting.

A finished action shows what dp did and the docker command that does the same,
such as "✓ restarted web in 1.2s · docker restart web". Results clear after a
few seconds; errors stay until the next key.

The first time dp runs, the status line welcomes you and names `:`, `?` and
`C`. Moving the selection keeps it; any other key hides it for good. After that,
the right end of the status line shows a tip: a key worth knowing on the tab
you're on, or in the log viewer, such as "tip: w opens a container's port in the
browser". Each run shows the next one, and a tip only appears when it fits next
to the counts. Turn both off with `o` → Tips, or `tips: off` in `config.yaml`.
dp counts its runs in `state.yaml`, next to `config.yaml`, so the config file
isn't rewritten on every start.

The selected row is a faint tint of the terminal's own colors, with a mark in
the tab's color at its left edge, so its status and usage colors stay readable.
Terminals that don't report their colors get a solid bar in the tab's color.

## Mouse

Click a tab to switch to it, or a row to select it. Double-click a row to do
what `enter` does there: follow logs, open details, or expand a Stats project.
The wheel moves the selection in lists and scrolls logs, details and previews.
Clicking anywhere closes help.

While `dp` has the mouse, selecting text with the terminal usually needs a
modifier key, such as `shift` in most Linux and Windows terminals or `option` in
iTerm2; Terminal.app can switch mouse reporting off from its View menu. To leave
the mouse to the terminal entirely, set `mouse: false` in the
[config file](#custom-commands).

## Containers

Each row shows the container ID, its name, CPU and memory graphs, its state,
its uptime, ports and image. A dot before the name shows health for a
container with a healthcheck: green when healthy, yellow while starting, red
when unhealthy; there is no dot without a healthcheck. UPTIME shows how long a
running or paused container has been up, such as `4d 3h`, and how long ago a
stopped one exited. Exact times come from inspecting each container once, and
again after an event for it; until then UPTIME rounds as `docker ps` does
(`4d`). RESTARTS is the restart count from the same inspect: how many times
the restart policy has restarted the container since it was last started by
hand. It is yellow above zero, and the first column to go on narrow terminals
after the container ID.

### Live CPU and memory

Running containers show a CPU graph and a memory graph with the latest values,
updated every second, and the status line adds the totals. The values come
from the same stats stream as the Stats tab, which starts the first time either
tab is shown, so opening Containers adds no requests beyond what Stats makes.
On a remote daemon that is one stream per running container.

`o` → CPU graph cycles the style of both graphs, and the choice is saved as
`cpuGraph:` in the [config file](#custom-commands):

| Style | Draws |
|---|---|
| `braille` (default) | the last 24 seconds, two per cell |
| `bars` | the last 12 seconds; older bars dimmed, the last three in usage colors |
| `meter` | the latest value as a bar, with an arrow for its direction |
| `off` | nothing: the CPU and MEM columns are hidden and no stream is opened for this tab |

The graph uses a square-root scale, so 2% is visible next to 40%. Under 0.5% a
second draws as idle (a dim baseline or dot), and anything above 100% (more
than one core) fills the cell. Colors follow the theme's usage roles, like the
Stats bars.

The memory graph is a share of the container's memory limit, or of the host's
memory when it has none, on the same square-root scale and colors, so a
container close to its limit fills up and turns red. Any memory in use draws
at least the lowest level. Below 110 columns both graphs narrow to 7 cells so
state and uptime still fit at 80 columns.

### Host panel and System screen

Above the list, the Containers tab shows three or four rows about the machine
Docker runs on:

| Row | Shows |
|---|---|
| System | the host's name, its CPU use across all cores and its memory use |
| Docker | the Docker version, and the CPU and memory all containers use together |
| Host | the OS, the load average and the uptime |
| Temp | the CPU temperature, and the GPU's (or the hottest drive's) when the host has one; only on hosts with temperature sensors |

Over `ssh://` this is the remote server. Its name, cores, memory, OS and Docker
version come from the daemon's `/info`. The host's own CPU, memory, load and
uptime are read from `/proc` every two seconds by one long-running command: run
locally for a local Linux daemon, and over a single `ssh` connection for an
`ssh://` daemon. Docker Desktop runs Docker in a VM, and `tcp://` daemons give no
shell, so there the System row says host usage isn't available and the Docker
row still shows the containers. The Docker row comes from the same stats stream
as the CPU graph, so it needs a CPU graph style other than `off`. Its memory
leaves out page cache, as the System row does, so it can be lower than the sum
of the MEM column, which follows `docker stats` and keeps recently used cache.
Against Podman the row is labelled Podman. Wider
terminals add network rates, swap, the running count, the kernel, the
architecture, and the drive and motherboard temperatures and fan speeds. Below 80 columns or 20 rows, or when the daemon is unreachable,
the panel is left out.

Temperatures come from `/sys/class/hwmon`, the files `sensors` from lm-sensors
reads, by the same command and over the same connection, so they need no root
and nothing installed. NVIDIA GPUs are read with `nvidia-smi` every 10 seconds
when it is installed; AMD GPUs come from hwmon. The CPU reading is Intel's
package sensor (`coretemp`), AMD's `Tdie` or `Tctl` (`k10temp`), a single-board
computer's `cpu_thermal`, or the ACPI zone. A reading is yellow within 15°C of
the limit its chip reports and red past it; without one, 95°C counts as hot for
a CPU, 90°C for a GPU and 70°C for a drive. Hosts without sensors, such as most
cloud VMs, and those where `/proc` can't be read show no Temp row.

`t` hides the panel and shows it again; the choice is saved as
`hostPanel: off` in the [config file](#custom-commands).

`I` opens the System screen from any tab: the host and engine details (OS,
kernel, hardware, uptime, load, Docker or Podman and API version, runtime,
containerd (conmon on Podman), storage driver, cgroup and logging driver), CPU, memory and disk usage for the
host and its containers, what `docker system df` reports for images,
containers, volumes and build cache, the host's sensors (each temperature with
its chip and limits, the CPU cores as a range, GPU load and memory, and fan
speeds), and any warnings the daemon gives. Disk
usage is read when the screen opens and with `r`, since it can take a while on
a busy host.

### Icons

Containers, Stats and Projects can show an icon for the image before each
container name, such as the PostgreSQL elephant for `postgres:16` or the Pi-hole
logo for `pihole/pihole`. The icons are [Nerd Font](https://www.nerdfonts.com/)
glyphs, so they need a terminal font that has them; without one each name
starts with a box. Images without an icon of their own get a dim cube, so names
stay aligned.

`o` → Icons cycles the mode, saved as `icons:` in the
[config file](#custom-commands):

| Mode | Icons |
|---|---|
| `auto` (default) | on in terminals that ship Nerd Font symbols themselves: Ghostty, WezTerm and kitty 0.36 or later. Off elsewhere, including inside tmux and screen, which hide the terminal behind them |
| `nerd` | always on; pick this if your terminal uses a Nerd Font, for example in iTerm2, Windows Terminal or tmux |
| `off` | never |

The settings row shows what `auto` chose. Icons appear only in the TUI, never
in `dp ps` output.

### Details

Container details turn `docker inspect` into sections:

- **Overview**: image, command, working directory, user, restart policy and
  count, CPU and memory limits, start time, and for a stopped container its exit
  code, OOM status and error. Compose containers add the project, service,
  directory, Compose files and dependencies.
- **Network**: each network with the container's IP, gateway, DNS names, the
  aliases you configured and MAC address, plus custom DNS servers and extra
  hosts; then published and exposed ports.
- **Environment**: the variables the container sets, then the ones it kept from
  its image, dimmed. Values whose names look secret (`PASSWORD`, `SECRET`,
  `TOKEN`, `CREDENTIAL`, `PRIVATE`, `AUTH`, `DSN`, or ending in `KEY`, `_PASS`,
  `_PWD`) and passwords inside URLs show as `••••`; press `s` to show or hide them.
  The check goes by name only, so a secret under another name stays visible.
- **Labels**: yours, then the image's, then the `com.docker.compose.*` ones.
- **Mounts** and **Health**: the health check command, schedule and its recent
  results.

At 120 columns or wider every section is on one page in two columns, and the
Compose labels are folded into one line (`L` shows them). Narrower terminals show
one section at a time: `tab` / `shift+tab` move between them, and each tab shows
a count. Long values wrap. Scroll with `↑↓` / `j k`, `pgup` / `pgdn`, or `g` /
`G`, and press `ctrl+r` to refresh the snapshot. Press `enter` to follow logs,
then `esc` to return to details. From details, `esc` or `q` returns to the list
with its filter, sort, and selection preserved. Opening details inspects the
container and its image.

### Shells

Press `e` from a container row in Containers, Stats, or Projects, or from its
details pane, to open a shell. The prompt defaults to `/bin/sh`; replace it with
an executable available in the container, such as `/bin/bash` or `powershell.exe`.
Enter only the executable, without arguments. The docker CLI (or, without it,
podman) must be installed in PATH, and the container must be running and not
paused or restarting. This runs `docker exec -it CONTAINER EXECUTABLE` with the
dashboard's bound daemon endpoint and startup environment, or `podman exec -it`
with `CONTAINER_HOST` set to that endpoint. Switching the Docker CLI's current context while `dp`
is open does not redirect shells to another daemon. Images without a shell need
an executable they actually contain.

The shell takes over the terminal. Type `exit` or press `ctrl+d` to return to the
same dashboard view, filter, sort, and selection; container lists and open details
refresh afterward. Errors appear in the status, including recent Docker stderr
when the process fails. Cancelling the prompt leaves the dashboard unchanged.

### Files

Press `F` on a container row, or in its details, to browse the container's
files, starting at `/`. Directories come first and end in `/`; links end in
`@`, or show their target when it is known. `s` sorts by name, size or
modified time and `r` reverses.

| Key | Action |
|---|---|
| `enter` / `→` | open a directory, follow a link, or show a file as text |
| `←` / `backspace` | go up a directory |
| `p` | go to a path; a file path opens the file |
| `ctrl+s` | download the selected file or directory to this computer |
| `u` | upload a file or directory from this computer into the shown directory |
| `y` | copy the path, name or directory |
| `ctrl+r` | read the directory again |
| `esc` | back (stops a running read or copy first) |

The text view shows the first 1 MiB with line numbers and wrapped lines.
A file with a NUL byte in its first 8 KB is reported as binary; `ctrl+s` still
downloads it.

Downloads ask for a path, starting with `./NAME` in the directory `dp` runs in.
As with `docker cp`, an existing directory receives the copy inside it and a
path ending in `/` is created as a directory; any other path is the new name.
A download never replaces a file that exists, and a stopped or failed one
removes what it wrote. Uploads show what will be written first and wait for
`y`: a file of the same name is replaced and a directory merges into one of the
same name. Uploaded files belong to root, as with `docker cp`. Over `ssh://`,
both go through the SSH connection; the status line shows the bytes copied.

A directory is listed by running `find` and `stat` in the container, without a
shell. When that fails, because the image has neither (distroless images) or
the container is stopped, `dp` reads the directory's archive from the Engine
API instead and the status line says "read from archive". The archive holds
everything below that directory, so a big one such as `/` takes longer, but
moving into its subdirectories then needs no new read. Downloads, uploads and
the text view always use the archive endpoints, which work on stopped
containers too.

### Volume files

Press `F` on the Volumes tab, or in a volume's details, to open the same Files
screen on the volume. Paths start at the volume's root, and `←` stops there.

When a running container mounts the volume, `dp` reads it through that
container, at the path it mounts it, and the status line names both, such as
`via db:/var/lib/postgresql/data`. It prefers a read-write mount, so uploads
work, and skips a container without `find` and `stat` or one that mounts only
a subpath of the volume.

Otherwise `dp` starts a helper container from a local `busybox` image, or
`alpine` when there is no busybox. The helper mounts the volume read-only at
`/volume`, has no network, and runs `cat` on standard input that `dp` holds
open: when the screen closes, or `dp` exits or is killed, its input ends and
the engine removes it. It is named `dp-files-VOLUME-XXXXXX` and labelled
`sh.dpad.helper`, and `dp` removes any stopped helpers it finds before starting
a new one. With neither image on the host, `dp` asks before pulling
`docker.io/library/busybox:latest`; `n` or `esc` leaves without pulling.

An upload through a helper starts a second one that mounts the volume
read-write, copies the files in and is removed straight away. Uploads through
a container that mounts the volume read-only fail, as the upload preview warns.
Helpers work the same over `ssh://`, with Podman, and on the host `H` picks
when `dp` shows several.

### Copy to the clipboard

Press `y` on a row to open a short list of its values and copy one. On a
container (Containers, Stats, Projects or Events) it offers the name, full ID,
image, an IP address for each network, and the Compose project and service. A
project row offers the project name, its directory and Compose file paths; an
image its reference and ID; a volume its name and mountpoint; a network its
name, ID, subnet and gateway. The name is first, so `y` `y` copies it.

In container details, `y` lists everything worth pasting elsewhere: the name,
ID, image, command, working directory, Compose files, IPs, each environment
variable, each label, and each mount's source and volume name. Type `/` to
filter the list, for example by a variable's name. Secret-looking variables
stay masked and copy only after `s` reveals them, in the list or in details;
the status line names a copied secret without showing its value.

`enter` or `y` copies the highlighted value and the status line shows what was
copied. dp sends the value to the terminal with OSC 52, which also works over
SSH, and when it runs on your machine it also uses the system clipboard
(`pbcopy`, the Windows clipboard, or `wl-copy`, `xclip` or `xsel` on Linux).
Over SSH the copy depends on OSC 52 alone: your terminal must support it, and
some terminals ask you to allow it first, such as iTerm2's "Applications in
terminal may access clipboard" setting. Inside tmux, run
`tmux set -s set-clipboard on` (or add it to `~/.tmux.conf`), because tmux's
default ignores clipboard requests from programs.

### Mark rows and act on them all

On Containers, Images, Volumes and Networks, `space` marks the selected row and
moves to the next one, and `ctrl+a` marks every row the filter shows (again
unmarks them). Marked rows get a `✓` in front. Marks stay through refreshes and
filter changes; a row that disappears loses its mark, and `esc` clears them all
(a second `esc` clears the filter). Projects and Stats keep `space` for
expanding rows.

While rows are marked, the action keys apply to all of them. On Containers,
`S` `x` `R` `P` `K` `D` open a preview of the marked containers; `y` runs the
action, up to four at a time, and each row shows its own result. On Images, `x`
removes the marked tags one at a time: an image goes with its last tag, and one
a container uses is kept. On Volumes and Networks, `D` removes the marked ones,
or the selected one when none is marked, after the same preview. The marks stay
after a run, so you can check the results and clear them with `esc`.

## Logs

In the log viewer, press `/` to search and filter buffered logs with a regular
expression. Matches are highlighted and only matching lines are shown, including
new lines as they arrive. Use `(?i)` for case-insensitive matching, for example
`(?i)error|timeout`. Press `enter` to keep the filter, `esc` while editing to
cancel changes, or `ctrl+l` outside the prompt to clear it. Invalid expressions
show an error and keep the last valid results. Filtering searches the current
buffer (up to 5,000 lines); it does not fetch older logs. `esc` or `q` outside
the prompt returns to the previous view.

Long lines are cut at the edge and `←→` pans across them; press `w` to wrap them
instead. `t` shows each line's timestamp in local time, and `?` lists the log
viewer's keys.

Only the level word is colored, so an error line stays readable, and in
logfmt lines the `key=` part is dimmed so the values stand out. A line that is
a JSON object is shown like a plain log line: its time (`ts`, `time`,
`timestamp` or `@timestamp`, as epoch seconds, milliseconds or RFC 3339) in
local time, the level, the message, then the other fields as `key=value` in
their original order, for example
`08:44:36.864 ERROR payment gateway timeout  order_id=97 amount=383.74`.
Press `J` to see the JSON as written. The filter matches either form, so
`"level":"error"` still finds those lines, and copies and saves take the lines
as they appear on screen.

`ctrl+s` saves the lines on screen to a new file as plain text: only the lines
the filter keeps, with container name prefixes in project logs and timestamps
if `t` shows them. Only the buffer (the last 5,000 lines) is saved. The file is
named `<name>-<YYYYMMDD-HHMMSS>.log` and goes in the directory dp was started
in, or in `logsDir` from `config.yaml` (a leading `~` is your home directory).
Over SSH the file is written on your machine. The status line shows the path.

To copy lines instead, press `y`. A cursor appears on the newest line on screen
and new lines stop scrolling the view while you choose. `↑↓` (or `j` `k`, the
page keys, `g` and `G`) move it; `v` marks where a range starts, and
`shift+↑↓` extends a range a line at a time. `y` or `enter` copies the
highlighted lines, so `y` `y` copies the newest line, and `esc` cancels. With
mouse support on, a click puts the cursor on a line and dragging selects a
range; `y` then copies it. `Y` copies every line the filter shows without
choosing.

Copies are plain text like `ctrl+s`: colors are left out, project logs keep the
container name prefix, and timestamps are included when `t` shows them. They go
to the clipboard the same way as the [copy menu](#copy-to-the-clipboard), with
OSC 52 and, when dp runs locally, the system clipboard. Some terminals drop
OSC 52 text larger than about 75 KB, so over SSH the status line warns about a
copy that size; `ctrl+s` saves it to a file instead. After copying, the viewer
follows new lines again if it was following before.

## Projects

The Projects tab groups containers by their Compose project and service labels,
with a running/total count and an unhealthy count for each project. Project state
is `running` when all containers run, `partial` when some run, and `inactive`
when none run. Containers without Compose project labels remain in Containers.
Project lists update with Docker events and the regular container refresh.
Filtering by a project, service, container name/ID, image, or state keeps the full
matching project visible so its counts and log targets stay consistent.

A strip under the list shows where the highlighted project's Compose files are,
read from the labels Compose puts on its containers: the first file with the
names of any others, the working directory, env files and when the oldest
container was created. On a local daemon, files that no longer exist are marked
`✗ not found`. On an SSH daemon the strip names the host instead, since the
paths are on that machine.

### Podman pods

On Podman, pods are listed on the Projects tab too, marked `pod`, with the
pod's own state (`running`, `degraded`, `exited` and so on) and a running/total
count of its containers. Each container is shown by its image name, and the
pod's infra container is dimmed at the end and left out of the counts. dpad
reads pods from Podman's own API (`/libpod/pods/json`) on the same socket,
since the Docker-compatible API has none. A pod podman-compose made is not
listed separately: its containers are already in the Compose project.

`enter` on a pod follows the logs of all its containers except the infra
container. `S`, `x` and `R` preview the containers affected, then run
`podman pod start`, `stop` or `restart` through the API, so the infra container
and the pod's shared namespaces go with them. Paused containers are resumed
first, because Podman's pod start fails on them and pod stop and restart skip
them. `e`, `D` and `u` work only on Compose projects.

### Take a project down

`D` on a project row previews `docker compose down`: the project's containers
and networks that will be removed, and its volumes, which are kept unless you
press `v`. Press `y` to run it. dpad runs
`docker compose --project-name NAME down` (with `--volumes` after `v`) on this
machine against the current daemon, from an empty folder, so it needs no
Compose files. That makes it the way to clear out a project whose folder you
moved or deleted. On an SSH daemon Compose reaches the host through
`DOCKER_HOST`; no shell on the server is needed. If this machine has no Compose
CLI, dpad runs the same command on the SSH host instead, which then needs a
POSIX shell and Compose there. Afterwards each row says
whether the resource is gone, kept, or still there. Compose files are never
touched. `D` on a container row still removes just that container.

Projects that podman-compose started (their containers carry
`io.podman.compose.version`) are taken down with
`podman-compose --project-name NAME --file ... down` in the project's folder,
because podman-compose needs the Compose files. When the files or
podman-compose aren't on this machine, dpad removes the project's containers
and networks (and volumes after `v`) through the engine API instead; a pod
podman-compose made is left empty.

### Project logs

Press `space` on a project row to collapse or expand it, or `enter` to follow its
containers' logs with colored name prefixes. Lines appear as they arrive; regex
filtering and scrolling work as in single-container logs. Each container starts
with its last 500 lines, sharing the 5,000-line viewer buffer.

When one container drowns out the rest, press `H` for the list of containers in
the logs, noisiest in the last minute first, with how many lines each has in the
buffer. `space` hides or shows the selected one, `a` shows all of them again and
`esc` returns to the logs. To hide the container a line came from without the
list, put the cursor on the line with `y` or a click and press `H`; as `y` starts
on the newest line on screen, `y` `H` hides whatever just logged. The status
line counts the hidden containers. They stay hidden, by name, when they are
recreated, until you close the viewer. Copying and saving leave hidden lines
out. Their lines are still buffered, so showing a container brings back what it
logged, but they are the first to go when the buffer is full and never push out
the lines of the other containers.

Project log sessions
follow Compose labels as containers are added, scaled down, recreated, or
restarted. The existing Docker event subscription and ten-second polling fallback
update membership. Empty projects stay open waiting for new containers.

Interrupted project sources reconnect with backoff of 1, 2, 4, then at most 5
seconds, resuming from the last daemon timestamp. Bounded fingerprint matching
suppresses replay at that timestamp while preserving new lines with the same
timestamp. Recovery depends on logs Docker still retains; replay suppression
tracks up to 256 records at the last timestamp per source. After a successful
history read, stopped sources wait for a restart. Source counts, joins, leaves, retries,
and errors appear in the status while healthy sources continue. A failed
container-list refresh retains known sources until discovery recovers.

Membership changes and reconnects preserve the filter, buffered logs, and paused
scroll position while those lines remain in the buffer. Closing the viewer
cancels all readers and pending retries. One timer serves retry scheduling for
the session; snapshots and status updates coalesce, and log batches retain the
existing redraw limit. Colors are stable by container name across recreation.

### Start, stop and restart a project

Select an individual container row for details, logs, or confirmed lifecycle
actions. On a project header in Projects, `S`, `x`, and `R` open a scrollable
start, stop, or restart preview. Press `y` to confirm, or `esc` to return.
Start targets created, exited, and paused containers (unpausing the latter);
stop targets running, paused, and restarting containers; restart targets running
containers only. Other states are skipped. Targets are read again before work
begins; changed names, IDs, services, or states require a new confirmation.

The `S`/`x`/`R` project controls use existing containers through the Docker Engine
API. They do not create or recreate services, apply Compose files, or order dependencies.
Up to four requests run at once, each with a 45-second timeout. The progress
view shows per-container results; navigate to a failed row for its error.
`esc` during work cancels remaining requests and keeps partial results visible.
An interrupted in-flight request is marked `unknown` because Docker may already
have applied it. Closing the completed view returns to the same project filter
and selection; container lists refresh when work finishes.

### Newer images

A `↑` after a service or container name means the registry has a newer image
for its tag than the one the container runs; a project row shows how many, such
as `↑2`. `u` then pulls it. dpad asks the registry for the tag's digest with a
`HEAD` request from this machine, using the login `docker login` saved (in
`~/.docker/config.json` or its credential helper), and compares it with the
image's digests. Docker Hub doesn't count `HEAD` requests against its pull rate
limit. When the registry can't be reached from here, dpad asks the daemon
instead (`GET /distribution/{name}/json`), which Docker Hub does count as a
pull.

The check runs when dp starts, then every 6 hours, and checks images it
hasn't seen, such as ones `u` just pulled, on the next refresh. `N` checks every
image now and lists the newer ones in the status line. Images pinned by digest,
built locally or not found in the registry get no marker. Turn the background
check off with `o` → Update check, or `updateCheck: off` in `config.yaml`; `N`
still works.

### Compose drift

A `≠` after a service name means the service's definition in the Compose file
differs from the one its containers were created with, so the next `up -d`
recreates it. A project row shows how many services, such as `≠2`, the strip
under the list names them, and the `u` preview says `file changed` with their
names. dpad runs `docker compose config --hash "*"` on the host where the
project's files are and compares each service's hash with the
`com.docker.compose.config-hash` label on its containers.

Checks start the first time Projects is opened, then run again when a project's
containers change, after a Compose file is saved in dpad, and on `ctrl+r`. Files
aren't watched, so press `ctrl+r` after editing one elsewhere. Compose leaves
build settings, pull policy, scale, `depends_on` and profiles out of the hash,
and image updates are the `↑` marker. podman-compose has no `config --hash`, so
its projects get no marker.

### Update Compose projects

This is the TUI version of running `docker compose pull` and then
`docker compose up -d` in each project's folder. From Projects, press `u` on a
project or one of its containers to update that project, or `U` to update all
discovered projects on the current daemon. The Projects footer lists both
keys. The all-project preview includes projects hidden by the list
filter and stopped projects that still have containers. Projects with no
containers cannot be discovered from daemon labels.

The preview lists the projects straight away and reads their Compose files in
the background, four at a time, with an elapsed timer. When reading finishes,
each row says `ready` or why it is blocked. Press `y` to start, from the list or
from the `enter` details page, which shows the execution host, working
directory, Compose files, env files, services, and image tags. Updating can
recreate or start services. Missing or inconsistent Compose labels, unavailable
files, or invalid configuration block that project. Valid projects can still be
started.

Each project runs Compose `pull --include-deps`, followed by
`up -d --no-build --pull never` only if the pull succeeds. Projects run one at a
time. Before each step dpad reads the project's configuration again; if it no
longer matches the preview, that project fails with a message and nothing is
pulled or recreated for it.

Pressing `y` opens live progress straight away. When several projects update,
the top half lists every project with its current step and elapsed time
(`checking configuration`, `pulling images`, `recreating services`), and the
bottom half shows the active project's progress, laid out like
`docker compose pull`: one row per image with its layer count and bytes, and
the layers still downloading or extracting listed under it with a bar. Finished
layers are counted, not listed. When a project has more than eight images or
containers, the finished ones collapse into one line so the view fits the
screen. With Compose 2.32 or later dpad reads Compose's JSON progress, which
says which image each layer belongs to; older versions show layers as one
group. Press `l` to switch between compact progress and the raw multiline log, `↑↓` or
`pgup`/`pgdn` to read scrollback, `G` to follow the active project again,
`[`/`]` to inspect another project's output, and `tab` for the full summary
table. The raw log retains the latest 32 KiB per project.

When the update finishes, each project's RESULT says what happened:
`updated, N recreated`, `already up to date`, or `failed:` with Compose's error
message. A bulk update ends on this summary table with the first failed project
selected; `enter` opens its full output. Closing the view shows the totals in
the Projects status bar. A failed
project does not stop the remaining projects. The update uses the tags already
in the Compose files; it does not upgrade pinned versions (press `e` to edit them), edit files, build
images, run `down`, prune images, or remove volumes. Services without profiles,
services selected by `COMPOSE_PROFILES`, active non-one-off services, and their
Compose dependencies are included. Existing profiled services can therefore be
updated without enabling unrelated profiles.

Source paths come from Compose's `project.working_dir`, `project.config_files`,
and `project.environment_file` container labels. Accessible local files run with
the dashboard's bound Docker endpoint. Otherwise, an `ssh://` endpoint can run
Compose in the labeled directory on that SSH host, including rootless socket
paths. The preview states which machine will execute the update. Press `h` in
the preview to toggle local/SSH execution for a project when both machines have
matching paths. Remote execution requires a POSIX shell, Compose v2 or later,
and SSH key/agent authentication
without interactive prompts. Local execution supports either `docker compose`
or standalone Compose v2 (`docker-compose`). TCP-only remote daemons require the
files to be available locally.

Compose uses the labeled env-file overrides, or its normal `.env` discovery
when no override was recorded. Docker does not record shell variables that a
wrapper script exported when it ran Compose (for example `RUNNER_STACK` set by
`./runners <stack>`). When the Compose files need such a variable, dpad looks
for it in the environment of the project's containers and uses it if every
container that sets it agrees on one value. The preview row then says
`ready · sets RUNNER_STACK`, and `enter` shows the value and where it came
from. Variables Compose would leave blank are shown as `left blank` so a
missing value is not applied silently.

When a required variable cannot be recovered, the project is blocked with
Compose's own hint, such as `needs RUNNER_STACK: Run this through ./runners
<stack> so RUNNER_STACK is set`, and `enter` shows how to set it in
`config.yaml`:

```yaml
composeProjects:
  expense-tracker-runner:   # Compose project name
    env:
      RUNNER_STACK: expense-tracker
```

Values from `config.yaml` take precedence over recovered ones. Unrecorded
launch flags cannot be recovered. Resolved configuration is rechecked before
pulling and again before `up`; a change fails that project and needs a fresh
preview. Configuration values are
hashed rather than displayed or retained as logs.

Press `esc` from the live console or project list to cancel remaining work. In-flight
recreation may already have applied, and an SSH command may still be finishing;
interrupted `up` is marked `unknown`. Each project has a 20-minute timeout.
Return to the same filtered Projects view after completion to see refreshed state.

Projects that podman-compose started are updated with podman-compose, which
dpad finds on the execution host like Docker Compose: `podman-compose pull`,
then `podman-compose up -d --no-build`, with the project's `--file` and
`--env-file` flags, run in the project's folder. podman-compose 1.0.6 or later
works. dpad sets `CONTAINER_HOST` to the daemon it is connected to, so podman
uses the same engine. podman-compose prints no JSON progress and doesn't say
which services it recreated, so the result reads "updated". It can't enable
every profile at once, so a running service whose profile isn't active is
left out of the update. Editing a Compose file checks it with
`podman-compose config`.

### Edit a Compose file

For a quick change, such as bumping an image tag, press `e` on a project row in
Projects. (On a container row `e` still opens a shell.) dpad finds the file from
the same `project.config_files` label the update uses; when the project has
several files, it asks which one. It then opens a copy of the file in dpad's
built-in editor, or suspends the TUI and opens the copy in your own editor if
you have one set.

The built-in editor needs nothing installed. It colors the YAML with the
theme's colors, checks it as you type and marks the line the YAML parser
rejects (sometimes the parser names the line that opens the block). It has no
modes; the keys are:

| Key | Action |
|---|---|
| arrows, `home`/`end`, `pgup`/`pgdown` | move (`ctrl+a`/`ctrl+e` also go to the start and end of the line) |
| `ctrl+left`/`ctrl+right` (or `alt+`) | move by word |
| `ctrl+home` / `ctrl+end` | first line / last line |
| `ctrl+g` | go to a line; `$` is the last line |
| `ctrl+f`, then `ctrl+n` / `ctrl+p` | find (ignores case), next match, previous match |
| `tab` / `shift+tab` | indent / outdent by 2 spaces (YAML does not allow tabs) |
| `enter` | new line, keeping the indent, one level deeper after a `key:` |
| `ctrl+k` | delete the line |
| `ctrl+z` / `ctrl+y` | undo / redo |
| `ctrl+s` | save the copy and check it |
| `esc` | close; with unsaved changes, press it twice |

To choose another editor, open settings with `o` and press `enter` on Editor.
The picker lists `built-in`, then the editors it finds on your `PATH` (nano, vim, Neovim, vi, Emacs,
micro, Helix, VS Code, Cursor, Zed, Sublime Text and Notepad) and saves your
choice as `editor:` in the [config file](#custom-commands). Any other command
can be set there by hand, with flags, for example `editor: code --wait`. Editors
that open a window need their wait flag, or dpad sees the edit end at once; the
picker adds it for the editors it lists. VS Code only appears once its `code`
command is on your `PATH` (in VS Code, run "Shell Command: Install 'code'
command in PATH" on macOS).

Without an `editor:` setting dpad uses `$VISUAL`, else `$EDITOR`, else the
built-in editor. `editor: builtin` picks the built-in editor even when those are
set. Choosing `$VISUAL / $EDITOR` in the picker removes the setting.

When you save in the built-in editor, or your own editor closes, dpad checks the copy with `docker compose config`, with
the copy standing in for the original and the project's other files and env
files as they are. The original is not touched until you save:

- If Compose rejects the edit, its error is shown. `e` reopens the editor with
  your changes kept; `esc` twice discards them.
- If the edit is valid, dpad shows what it changes in the running project (for
  example `web: nginx:1.27 → nginx:1.28`, or services added and removed) and a
  diff of the file. `enter` saves and opens the update preview for the project,
  `s` only saves, `e` edits again and `esc` twice discards.

Saving writes a temporary file beside the original and renames it over it, with
the original's permissions, so a failed write leaves the original as it was. No
backup is kept; keep Compose files in version control. If the file changed on
disk while you were editing, dpad refuses to overwrite it.

Projects on an `ssh://` context whose files are on the SSH host are edited the
same way, over the SSH connection the update uses: dpad reads the file with
`cat`, you edit it in dpad or your local editor, the check runs Compose on the SSH host
with the copy beside the original, and saving renames a temporary file over it
there. The title says `SSH host` when this happens. It needs the same key or
agent authentication as remote updates, `sha256sum` or `shasum`, and write
access to the file's directory for the SSH user; dpad does not use `sudo`.
`tcp://` and TLS contexts give no way to reach files, so their projects can only
be edited when the files are on this machine.

## Images

The Images list loads at startup and reloads when the tab is opened or with
`ctrl+r`. The usage column counts containers by image ID, including stopped
containers. `unused` means none reference the image; a failed usage refresh shows
`unknown`, not `unused`. Press `d` or `enter` for tags, digests, creation date,
OS/architecture, size, configuration, labels, and the names/states of containers
using the image, then its layers. Environment variables are omitted. Scroll and
pan as in container details, `ctrl+r` refreshes, and `esc` or `q` returns to
Images.

### Image layers

Image details end with the image's history, the same data `docker history`
prints: one row per build step, newest first, with its size, its share of the
layers' total, its age and a shortened command (`/bin/sh -c`, `#(nop)` and
BuildKit's `# buildkit` marker are dropped, so rows read like a Dockerfile).
The up to three biggest layers that each hold at least a tenth of the total
are highlighted, and steps that add no files, such as `ENV` or `CMD`, show `0B`
dimmed.

Press `L` on an image row, or `enter` or `L` in image details, for the Layers
screen. `s` sorts by step or by size, `r` reverses, and `enter` shows the
selected step's whole command with each continuation line on its own line,
plus its creation time and builder comment. There `←`/`→` move to the previous
or next step and `esc` returns to the list. `y` copies the command, the command
exactly as recorded, or the step's image ID when the daemon has one (pulled
images show `<missing>` for all but the last step). Layer sizes are
uncompressed and can add up to less than the image's size on daemons that also
count compressed content.

Press `x` on an image row or in image details to remove the selected reference,
then `y` to confirm. With multiple tags, this removes only the selected tag and
keeps other tags and image data. Removing the last tag or an untagged image may
delete image data; the confirmation states which operation will happen. Deletion
is refused while any running or stopped container references the image. Tag
removal from a multi-tag image still follows Docker's normal conflict checks.
Image identity and tag state are rechecked after confirmation; changes require
a refresh and a new confirmation. Removal never forces deletion or prunes parent
images. Success returns to the refreshed list with the same filter/sort and
selection, or the adjacent row when the selected reference was removed. Image
sizes include shared layers and are not a guarantee of disk space reclaimed.

## Events

The Events tab (`5`) records container lifecycle and health events from TUI
startup, including create, start, stop, restart, die, destroy, pause/unpause,
rename, update, kill, OOM, and health changes. Rows show local timestamps,
container names, Compose project/service labels, and exit codes, signals, or
image names when available. No per-event container inspection is needed; names
and project labels come from the event itself. Noisy exec events are excluded.

Use `/` for a case-insensitive substring filter by container name/ID, project,
service, event type, or image. Newest arrivals appear first; navigating keeps
the selected event fixed while new events arrive. `r` reverses order, and `g`
returns to the newest event and follows arrivals. `d` or `enter` opens current
container details; `esc` returns with the timeline filter/order/selection intact.
Destroyed containers can still have events in the timeline, but their details
are unavailable. Shell and lifecycle actions are offered on the current
container lists, rather than historical event rows.

The session keeps the latest 1,000 records in a fixed ring, replacing the oldest
as new records arrive. Collection shares the container-list event subscription,
uses bounded queues, and batches updates at most ten times per second.

Interrupted subscriptions retry with one-to-five-second backoff, retaining the
buffer and view settings. A `stream gap` record marks an interruption: events
missed during disconnection are not replayed. Filters also apply to these gap
records; clear the filter or search `stream gap` to see them. This is an in-memory
session timeline, not a persistent audit log or historical event fetch.

### Alerts

While `dp` is open, it watches the same events for three problems and rings the
terminal bell with a line in the status bar:

- a container's healthcheck turns unhealthy (not one that was already
  unhealthy when `dp` started);
- a container runs out of memory (`oom`);
- a container crash loops: it exits 3 times within 5 minutes. Exits that follow
  a kill, such as `docker stop`, `docker restart` or `compose down`, don't count.

The status line keeps the alert, with its time, until the next key. Each
container alerts once per problem every 10 minutes, and the bell rings at most
every 30 seconds, so a crash loop doesn't ring on every exit. The Events tab
keeps the full history.

`o` → Alerts cycles `on` (bell and status line), `notify` (also a desktop
notification) and `off`. `o` → Alert projects marks the Compose projects to
alert for (`space` marks, `ctrl+a` marks all, `enter` saves); with none marked,
every container alerts. Both are saved as `alerts:` and `alertProjects:` in
`config.yaml`.

Desktop notifications use OSC 9, which iTerm2, kitty, WezTerm and Ghostty show,
or OSC 777 in foot. Terminals without either ignore it and still ring the bell.
Inside tmux or screen the notification usually doesn't reach the outer
terminal; the bell does.

This is not a monitoring service: nothing is watched while `dp` is closed, and
events missed during a `stream gap` are not replayed. For alerts around the
clock, use a monitor such as Uptime Kuma.

## Volumes

The Volumes tab (`6`) lists named and anonymous volumes with driver,
Compose project, and container usage. It loads on opening the tab and refreshes
when revisited or with `ctrl+r`. Filter with `/` by volume name, driver, project,
or the name/ID of a referencing container. Names sort alphabetically; `r` reverses
the order. In narrow terminals, the project column hides while project filtering
remains available.

Usage counts running and stopped containers reported by the selected daemon.
A container mounting the same volume at several paths counts once, and bind
mounts/tmpfs are excluded. `unreferenced` means no references were reported;
failed container lookups show `unknown`. Usage describes container references,
not disk space, and does not include references on other daemon hosts. Driver
warnings remain visible in the status.

Press `d` or `enter` for driver, scope, creation time, mountpoint, labels, and each
referencing container's state and mount destinations (`ro`/`rw`). Mountpoints are
paths on the daemon host. Scroll/pan as in other details panes; `ctrl+r` refreshes
metadata and shared container usage, and `esc` returns with filter, order, and
selection preserved. `F` opens the volume's [files](#volume-files); `D`
removes volumes after a preview, and `X` prunes them.

The tab reuses the dashboard's container lookup and builds a volume-to-container
index once per container refresh. Opening details adds one volume inspection,
without per-volume container scans, disk-size requests, or extra event streams.

## Networks

The read-only Networks tab (`7`) lists network name, driver, scope, Compose
project, and attached/configured container counts. `/` filters by network name/ID,
driver, scope, project, or a configured container's name/ID; `r` reverses name
order. In narrow terminals, scope/project columns hide while filtering still
includes those fields.

Counts reuse the dashboard's container data: attached means a nonempty endpoint
ID was reported, while configured also includes stopped/created containers with
network references. Failed container lookups show `unknown`, not zero. These are
snapshots from the selected daemon, not cluster-wide totals; host/none networks
may have configured containers without ordinary attached endpoints.

Press `d` or `enter` for ID, creation time, internal/attachable/ingress flags,
IPv4/IPv6 settings, IPAM subnets/gateways/ranges, and labels. `tab` switches to
the endpoint table with container names and IP/MAC addresses. At narrow widths,
the selected endpoint's IPv6 address appears below the table. Move with the
usual navigation keys and press `d` or `enter` for its container details. `esc`
returns to the same endpoint selection, then to the filtered network list.
Endpoints that have disappeared or do not identify a local container can report
an inspection error.

Network lists load on first opening, tab revisits, and `ctrl+r`; details make one
network inspection request and remain a snapshot until refreshed with `ctrl+r`
(also refreshing shared container data). Metadata scrolls and pans like other
details panes. No per-network container scans or extra event subscriptions are
added. Creating/removing networks and connecting/disconnecting containers are not
offered in the TUI.

## Map

`M` opens the Map from any tab, on the graph. It has three views; `tab` switches between them:

| View | Shows |
|---|---|
| graph | domains, proxies, Compose projects and shared networks as boxes joined by wires. `t` traces the selected container's routes and networks and dims the rest. It needs 120 columns; narrower terminals show one container at a time with its routes, networks, addresses and peers |
| routes | each reverse proxy, the domains it serves, and the container, port, state and shared network each domain reaches. Below that, ports published on the host (with a warning when a routed container is also reachable on a host port, which skips the proxy) and the containers reachable neither way |
| networks | a grid of containers by project against every user-defined network, with a panel for the network chosen with `←`/`→`: driver, subnet, who created it, containers that joined from other projects, and the DNS names on it |

`↑`/`↓` move between containers in every view, `enter` or `d` inspects the
selected one, and `r` reads everything again.

Routes are found for these proxies, by image name:

| Proxy | Where routes come from |
|---|---|
| Caddy | the admin API (`wget -qO- localhost:2019/config/` in the container, or the address in `CADDY_ADMIN`), else `caddy adapt` on the Caddyfile |
| caddy-docker-proxy | `caddy` and `caddy.reverse_proxy` labels on the routed containers |
| Traefik | `traefik.http.routers.*.rule` labels; file provider routes through its API when `--api.insecure` is on |
| Nginx Proxy Manager, SWAG, nginx | `nginx -T` in the container, following includes, `set` variables and `upstream` blocks; SWAG's `name.*` server names use its `URL`, and its auto-proxy `swag` labels count too |
| nginx-proxy | `VIRTUAL_HOST`, `VIRTUAL_PORT` and `VIRTUAL_PATH` on the routed containers |

Reading a proxy's own config means running those read-only commands in its
running container. Turn that off with `o` → Proxy config, saved as
`proxyConfig: off`; the Map then reads only labels and environment variables.
A proxy whose config can't be read is listed with the reason under the view.
A plain nginx container counts as a proxy only once its config shows a
`proxy_pass` to somewhere other than itself.

`dp graph` writes the same map outside the TUI. With no flags at a terminal it
saves a self-contained web page to a temporary file and opens it in the browser:
click a domain, proxy, container or network to trace its paths. `-o FILE`
writes to a file, `-f mermaid|d2|dot|json` picks a text format for other
tools, and `--no-proxy-config` skips the commands in proxy containers.

## Prune

Press `X` to preview a prune. It opens on the kind that matches the tab
(Images, Volumes or Networks) and on stopped containers elsewhere; `tab` and
`shift+tab` move between kinds. Nothing is removed until you press `y`.

| Kind | Preview lists | `a` adds |
|---|---|---|
| containers | exited, created and dead containers | |
| images | untagged images no container uses | tagged images no container uses |
| volumes | anonymous volumes no container mounts | named volumes no container mounts |
| networks | user-defined networks no container uses | |
| build cache | build cache records not in use | |
| system | all of the above except volumes, with every unused image, tagged or not | |

"No container" includes stopped containers, so an image or volume that a
stopped container still references stays. The defaults match `docker container
prune`, `docker image prune`, `docker volume prune`, `docker network prune` and
`docker builder prune --all`; `a` matches `docker image prune --all` and
`docker volume prune --all`. Sizes are shown for images (including shared layers)
and build cache.

`system` matches `docker system prune --all`: stopped containers, then the
networks and images (tagged or not) that no remaining container uses, then unused
build cache. Because the stopped containers go first, an image or network that
only they used is listed too. Volumes are kept, as without `--volumes`. The title
counts each kind, and a `TYPE` column says what each row is. Removal runs the
kinds in that order, so containers are gone before their networks and images. It
is one `shift+tab` from stopped containers.

After `y`, the list is read again. If it changed, the new preview is shown and
needs another `y`. Otherwise `dp` removes exactly the previewed resources, one
request each and without forcing, so anything that became used in the meantime
fails with Docker's error instead of being removed. Containers, volumes and
networks are removed four at a time. Images go one at a time, newest first, and
each tag is removed in turn; untagged parent images go with them, as with
`docker image prune`. Container removal keeps anonymous volumes. Each row shows
`removed`, `failed` or `unknown` (the request was interrupted and may have
applied); select a failed row to read the error. `esc` during removal cancels the
rest.

Build cache is pruned in one request, because Docker has no call to remove a
single record. Rows the daemon kept are marked `kept`, and records created after
the preview that were also removed are counted in the summary along with the
space reclaimed.

## Stats

### Compose projects

The TUI Stats tab opens with collapsed Compose projects, making large container
lists easier to navigate. Project rows summarize CPU, memory usage, I/O, and PIDs;
`space` or `enter` expands a project into service/container rows. Containers without
Compose labels stay visible as individual rows. Press `v` for the flat view and
again to return to projects. Sorting applies to project summaries and to the
containers within each expanded project; expansion and selection survive updates.

`/` matches project, service, container name, or ID. A matching member keeps its
whole project visible, including its summary and other members. This keeps totals
consistent while making a project easy to find. Individual rows retain details,
logs, shells, confirmed actions, and history; project headers only expand/collapse.

The count on each project is available/tracked containers. Active Compose members
waiting for their first sample are shown as unavailable. If any member's sample
is missing or stale, the project summary shows `—` rather than a partial total.
Network/disk rates require valid rates from every member for that component.
Project memory shows summed usage only: limits and percentages are omitted because
containers can share the same host memory limit. I/O values sum container counters
or rates, including traffic between members. Summaries use current samples, not
synchronized measurements. Stopped containers leave as discovery/streams update.

Grouping reuses the dashboard's container labels and existing batched stats stream;
it adds no Docker requests, streams, or per-project history buffers. Failed label
refreshes retain known grouping and mark Compose metadata stale. Standalone
`dp stats`, snapshots, and piped output keep their existing flat behavior.

### History sparklines

The TUI Stats tab also shows CPU and memory sparklines for the selected container,
with average and peak usage over the last two minutes of received samples.
History starts when Stats is first opened and stays in memory for this session.
Each container has 120 fixed one-second buckets; samples within a second are
aggregated, and compressed chart columns retain their peaks so short spikes stay
visible. Blank columns mean no samples in that interval; dots mean measured zero.
CPU scales to at least 100% and expands for multi-core usage; memory scales to its
recent peak. Both scales are shown below the charts. Averages use received
samples and do not fill missing intervals. Restarted/reconnected streams start
fresh history, and stopped containers' history is discarded.

The panel follows selection through sorting/filtering. It hides automatically
below 80 columns or 10 body rows. Standalone `dp stats`, snapshots, and piped
output omit history storage. History uses
about 6 KiB per tracked container plus map overhead, adds no Docker requests,
and retains the existing batched stats redraws; only the selected container's
chart is rendered.

### Network and disk rates

Live Stats shows network RX/TX and disk read/write throughput in bytes/sec.
Press `t` to toggle cumulative byte totals; `dp stats --totals` starts standalone
live stats in totals mode. `n` and `i` sort by combined network/disk throughput
in rates mode, or cumulative bytes in totals mode. Unavailable rates sort after
measured rates even when sorting is reversed. Snapshots (`--no-stream`) and piped
output always show and sort by totals because throughput requires two samples.

Rates are interval averages from daemon timestamps and counter differences, not
lifetime totals divided by uptime. First samples, missing timestamps/counters,
counter resets, changes in the number of interfaces or disk counters, and gaps
over ten seconds show
`—` while establishing a new baseline. Non-increasing timestamps are ignored for
rate calculation. A valid idle interval shows `0B/s`; unavailable network or disk
counters remain `—`. Each new stats stream starts fresh. Calculation adds no
Docker requests, timers, or growing buffers.

### Stream recovery

Live Stats retries failed startup and interrupted container streams automatically,
also with one-to-five-second backoff. Samples that stop advancing for five seconds
show `—` and lose their old rates/history; the summary counts available streams
and excludes unavailable values. One shared watchdog restarts streams with no
progress for ten seconds. Recovered streams establish fresh rate/history
baselines. This applies to both the Stats tab and standalone `dp stats`, where
`ctrl+r` retries a failed watcher immediately. Quitting cancels background work.

## Custom commands

Bind your own commands to keys in `~/.config/dpad/config.yaml`
(`$XDG_CONFIG_HOME/dpad/config.yaml` if set, `%AppData%\dpad\config.yaml` on
Windows, or any path in `DPAD_CONFIG`). The file is read when `dp` starts.

```yaml
customCommands:
  - name: restart unless stopped
    key: A
    command: docker update --restart unless-stopped {{.ID}}
  - name: bash
    key: b
    attach: true
    command: docker exec -it {{.ID}} bash
  - name: rebuild
    key: B
    scope: project
    confirm: true
    command: docker compose --project-directory {{.WorkingDir}} up -d --build

# mouse: false   # leave the mouse to the terminal
# theme: matrix   # see docs/themes.md
# editor: nano    # for Compose edits, or builtin; see "Edit a Compose file"
# cpuGraph: bars  # braille, bars, meter or off; see "Live CPU and memory"
# icons: nerd     # auto, nerd or off; see "Icons"
# hostPanel: off  # hide the host panel; see "Host panel and System screen"
# proxyConfig: off  # read proxy routes from labels and env only; see "Map"
# updateCheck: off  # only N checks registries; see "Newer images"
# logsDir: ~/dp-logs  # where ctrl+s in logs saves; see "Logs"
# alerts: notify  # on, notify or off; see "Alerts"
# tips: off      # no first-run welcome or status line tips; see "Command palette"
# alertProjects: [bookshop, monitoring]  # only these projects alert; see "Alerts"
# hosts:          # watch several daemons at once; see "Several hosts at once"
#   - context: colima
#   - name: nas
#     host: ssh://me@nas
```

| Field | Meaning |
|---|---|
| `name` | shown in help, confirmations and the status line |
| `key` | a key `dp` doesn't already use, such as `b`, `A`, `B` or `ctrl+o` |
| `scope` | `container` (default): a container row in Containers, Stats, Projects or Events. `project`: a project row in Projects |
| `command` | run by `/bin/sh -c` (PowerShell on Windows) |
| `attach` | `true` hands the terminal to the command, for interactive commands; `dp` comes back when it exits |
| `confirm` | `true` asks `y/N` first |

Placeholders in the command are filled in when it runs. Container commands can
use `{{.ID}}`, `{{.Name}}`, `{{.Image}}`, `{{.Project}}`, `{{.Service}}` and
`{{.WorkingDir}}` (the Compose project directory); project commands can use
`{{.Project}}` and `{{.WorkingDir}}`. Values are inserted already quoted as
single words, so don't add quotes around them. A value `dp` doesn't know, such
as the project of a container outside Compose, is an empty word. Placeholders
are the only thing `{{ }}` can hold: Go template actions such as `{{if}}`
aren't supported.

Commands run with the same daemon as the dashboard: `DOCKER_HOST` is set to its
endpoint, as for shells. Without `attach`, a command runs in the background and
its last line of output, or its error, appears in the status line; use `attach`
when you want to read all of it, for example `docker logs {{.ID}} | less`.
Context switching waits for background commands to finish.

Problems in the file, such as a key `dp` already uses, a duplicate key or an
unknown placeholder, are shown in the status line at startup; the other commands
still load.

## Narrow terminals

Tables fit the terminal width instead of running off the right edge. Long
names, images and ports shrink with a `…`, and when that isn't enough the
least useful columns are hidden:

| Tab | Hidden first |
|---|---|
| Containers | container ID, then image, then ports; with a CPU graph on, then memory and CPU |
| Images | image ID, then created |
| Stats | disk I/O, memory bar, PIDS, CPU bar, network, memory usage |

Widen the terminal and they come back. Volumes and Networks switch to a compact
column set below 100 columns, and Events below 110.

## Responsiveness

The TUI renders at up to 120 frames per second, so a keypress reaches the
terminal within about 8 ms; unchanged frames write nothing.
Over SSH, event updates batch at most four times per second and log updates at
most ten times per second; log paging moves immediately without animation.
Each keypress still makes a round trip over the SSH connection; for the
smoothest navigation, run `dp` locally against the remote daemon (see
[Remote daemons over SSH](#remote-daemons-over-ssh)).
SSH detection uses `SSH_CONNECTION`, `SSH_CLIENT`, or `SSH_TTY`. Table layouts
are reused while navigating and across refreshes whose visible cells and columns
are unchanged. Lists scroll when the selection leaves the visible page, keeping
the viewport stable when moving within it. Automatic container-list refreshes
coalesce Docker event bursts into at most one request per second; manual refresh
and subscription recovery remain immediate.

## Colors

Colors come from the active theme: press `C` to pick one, or set `theme:` in
`config.yaml`, `--theme` or `DPAD_THEME`. [Themes](themes.md) has the gallery
and the theme file format. Output is plain when piped, when `NO_COLOR` is set,
or with `--no-color`.

## Daemon connection

`dp` honors `DOCKER_HOST`, `DOCKER_CONTEXT`, and the current docker context
(`docker context use …`), so it talks to the same daemon as `docker`. That
includes colima, Docker Desktop, and remote contexts.

`-H`/`--host` (`dp -H unix:///run/podman/podman.sock`) sets `DOCKER_HOST` for
this run, including commands passed through to `docker`. `DOCKER_HOST` takes
precedence over context selection. When it is unset, `DOCKER_CONTEXT` overrides
the saved current context. A missing or invalid selected context returns an
error instead of connecting to the default daemon.

The `default` context uses Podman's `CONTAINER_HOST` when it is set, then
Docker's default socket. On Linux, when `/var/run/docker.sock` doesn't
exist, it uses a Podman socket: rootless
(`$XDG_RUNTIME_DIR/podman/podman.sock`) first, then rootful
(`/run/podman/podman.sock`). With systemd, start the socket with
`systemctl --user enable --now podman.socket` (rootless) or
`sudo systemctl enable --now podman.socket` (rootful).

### Remote daemons over SSH

Run `dp` on your laptop and point it at a server's daemon:

```sh
DOCKER_HOST=ssh://me@server dp
# or, with the docker CLI installed locally:
docker context create home --docker host=ssh://me@server
docker context use home
dp
```

The TUI then draws locally, so moving through lists doesn't wait on a network
round trip per keypress; only data loads travel over SSH, in the background.
This is smoother than running `dp` inside an SSH session.

`dp` starts one `ssh` process that forwards a private local socket to the
server's `/var/run/docker.sock` by default. Your `~/.ssh/config`, agent, and
known hosts apply, and password or host-key prompts appear before the TUI opens.
Your user on the server needs access to the socket (typically through the
`docker` group for a rootful daemon). If the
connection drops, `dp` starts a new one without prompting, so key-based or
agent authentication is needed for automatic recovery.

The [host panel](#host-panel-and-system-screen) and System screen read the
server's `/proc` and its temperature sensors in `/sys` through a second `ssh`
connection that runs a small shell loop (shell builtins, `df` and `sleep`, plus
`nvidia-smi` where it is installed) until `dp` exits. It starts only when
one of them is shown, uses `BatchMode` so it never prompts, and if it fails the
panel says so and it is retried every 15 seconds.

For rootless Docker or another socket location, append the absolute remote
socket path to the SSH endpoint:

```sh
DOCKER_HOST=ssh://me@server/run/user/1000/docker.sock dp
# or save it in a Docker context:
docker context create rootless --docker host=ssh://me@server/run/user/1000/docker.sock
docker context use rootless
dp
```

Replace `1000` with the remote user's UID (`ssh me@server id -u`) and make sure
their rootless daemon is running. The SSH user needs access to that socket;
rootless Docker does not require membership in the `docker` group. The path is
preserved when the tunnel reconnects. Paths must name an absolute socket file;
use URL encoding for spaces, `#`, or `?`. Shell variables and `~` are not expanded
on the remote host; use the actual path. `${...}` and NUL/newline characters are
rejected because OpenSSH interprets environment expansions locally.

Passthrough commands and the `e` shell run the local `docker` CLI, which
handles `ssh://` endpoints itself; on macOS `brew install docker` is enough
(no Docker Desktop needed).

On Windows, where OpenSSH can't take a `C:\...` socket path, `dp` forwards a
random port on `127.0.0.1` instead. Other users signed in to the
same Windows machine could connect to that port while `dp` runs. Set the
endpoint in PowerShell with `$env:DOCKER_HOST = "ssh://me@server"`.

### Connection status

The TUI shows its bound context/endpoint and connection state below the tabs;
on the Containers tab the [host panel](#host-panel-and-system-screen) takes
that row while the daemon is reachable.
A single daemon ping runs every two seconds with a two-second timeout. Failed
probes retry with backoff from one to five seconds; recovery refreshes lists and
open details without resetting filters or selection. In list tabs, `ctrl+r` refreshes and
requests an immediate connection check. Changing the Docker CLI's current context
outside `dp` leaves this dashboard bound to its existing daemon.

### When no daemon answers

If the local daemon `dp` starts with doesn't answer (a Unix socket or Windows
named pipe), `dp` looks for other container engines on the machine and says how
to use them. It only checks files, saved contexts and Podman's own machine list;
it never connects to anything it finds.

- Colima profiles in `$COLIMA_HOME`, `~/.colima` or `~/.config/colima`
  (`<profile>/docker.sock`), skipping profiles set to the containerd or incus
  runtime. A profile without a socket is shown as not running, with
  `colima start [profile]`.
- Rancher Desktop (`~/.rd/docker.sock`, else `rdctl start`), OrbStack on macOS
  (`~/.orbstack/run/docker.sock`, else `orb start`) and Docker Desktop
  (`~/.docker/run/docker.sock` on macOS, `~/.docker/desktop/docker.sock` on
  Linux; its `desktop-linux` context with no socket means
  `docker desktop start`).
- On Linux: Docker Engine (`systemctl start docker` when `dockerd` is installed
  but its socket is missing), rootless Docker (`$XDG_RUNTIME_DIR/docker.sock`)
  and Podman (`systemctl --user enable --now podman.socket` when `podman` is
  installed without an API socket).
- On macOS and Windows: Podman machines from `podman machine list`, with
  `podman machine start` for a stopped one and the API socket of a running one.
- Every other saved Docker context, by name and endpoint.

`dp ps`, `dp images`, `dp stats`, `dp logs` and `dp graph` print the list under
the error, with `docker context use <name>` or `export DOCKER_HOST=...` to reach
each engine. In the TUI the list fills the body until the daemon first answers,
with `c` to pick a context or `dp -H <endpoint>` to start on a socket that has
none; it looks again every 15 seconds while `dp` keeps retrying. A daemon that
answered once and then drops shows its last lists and `reconnecting` instead.
Remote endpoints (`ssh://`, `tcp://`) get no list, because their failure says
nothing about this machine.

### Switching contexts

Press `c` from a list tab to choose a saved Docker context. Use the usual navigation
keys or `/` to filter by context name or endpoint, then `enter` to switch; `esc`
cancels.

When the picker opens it checks every context's daemon at once, with a
five-second limit each. The STATUS column shows `checking…`, `● reachable` or
`● unreachable`, and ENGINE shows Docker or Podman and its version for the ones that
answer. With an unreachable context highlighted, the status line says why, such
as a stopped Colima VM's missing socket. You can still switch to it. SSH contexts
are checked without prompts (`BatchMode=yes`), so only the SSH agent or keys
without a passphrase are tried; one that needs a passphrase shows as unreachable
here and prompts as usual when you switch to it. Closing the picker stops any
check still running. The selection overrides `DOCKER_HOST` and `DOCKER_CONTEXT` for this `dp`
session without changing the Docker CLI's saved current context. The `default`
choice uses the platform's default Docker socket.

Switching cancels the old daemon's requests, stats and event subscriptions, closes
its connection, and opens fresh views on the selected daemon. The active tab is
kept, while filters, selections, cached resources, stats history, and the event
timeline reset. Finish pending container actions and close details/logs before
opening the picker. SSH authentication prompts appear between dashboard sessions.
If opening the selected context fails, the previous daemon reopens with fresh
views and an error message. An unreachable daemon shows the existing disconnected
state and retry behavior after selection.

### Several hosts at once

The TUI can watch several daemons in one list, such as a laptop, a home server
and a VPS. Start it one of three ways:

```sh
dp -H unix:///var/run/docker.sock -H ssh://me@nas -H ssh://root@vps
```

- `-H` more than once. Each host is named after its host name (`nas`, `vps`), or
  `local` for a socket on this machine.
- `hosts:` in `config.yaml`, used when `dp` starts without `-H`, `DOCKER_HOST`
  or `DOCKER_CONTEXT`. Each entry is a saved `context:` or an endpoint in
  `host:`, with an optional `name:` for the HOST column:

  ```yaml
  hosts:
    - context: colima
    - name: nas
      host: ssh://me@nas
    - name: vps
      host: ssh://root@203.0.113.7
  ```

- In the context picker (`c`), `space` marks contexts and `enter` watches the
  marked ones. Contexts being watched say so in the list.

Containers, Stats, Projects and Events merge every host's containers and add a
HOST column. Stopping, logs, a shell, files, ports and Compose edits, updates
and `down` go to the daemon the container or project runs on. Two hosts' projects
of the same name stay apart, and `/` filters match host names too.

`H` shows all hosts, then each host by itself, then all again. Images, Volumes,
Networks, the System screen (`I`), the Map (`M`) and prune (`X`) show one host:
the one `H` picked, or the first one connected while `H` shows all. The status
line names it. The host panel on Containers appears once `H` picks a host.
`U` (update all projects) also needs a host picked with `H`.

The line under the tabs lists every host: `●` connected, `○` connecting or
down, with the reason for each one that is down. Every host has its own
connection, stats streams and event subscription. A host that stops answering
drops out of the lists and the others carry on; its containers come back when
it answers again. Each host is checked every two seconds, like a single daemon.

SSH hosts connect without prompts (`BatchMode=yes`), so they need your SSH
agent or a key without a passphrase, as in the context picker. `dp ps`, `dp
stats` and the other CLI commands use the last `-H`.

## Debug log

When something is slow or keeps failing, especially over SSH, run `dp` with a
debug log and attach it to the bug report:

```sh
dp --debug-log ~/dp-debug.log        # or DPAD_DEBUG_LOG=~/dp-debug.log dp
```

The file is appended to and only readable by you. It records the dpad and Go
versions, each Engine API request with its status and how long the daemon took
to answer, the SSH tunnel starting, exiting (with ssh's error output) and
restarting, stats streams that end and when they retry, the Compose and ssh
commands dpad runs, the daemon becoming unreachable or reachable again, and any
frame that takes longer than 16 ms to draw. It doesn't record container
environment, log lines, file contents or query strings, and the scripts sent
over ssh are logged only by size, since they can carry `composeProjects` env
values. Container names, image names, paths and host names do appear, so look
it over before sharing. Nothing is logged unless you ask for a file, and
nothing is ever sent anywhere.
