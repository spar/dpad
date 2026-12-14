package tui

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortslice"
)

// volumeAccess is how the Files screen reads a volume: through a running
// container that mounts it at root, or through a helper container dp starts
// with the volume at docker.HelperMount.
type volumeAccess struct {
	name     string
	root     string
	readOnly bool // the container mounts it read-only
	helper   bool
	image    string // the helper's image
	askPull  bool   // no helper image here: waiting for y to pull one

	mu         sync.Mutex
	closed     bool
	stopHelper func()
}

// keep holds on to a started helper's stop, or reports false when the
// screen closed while it started, so the caller stops it.
func (va *volumeAccess) keep(stop func()) bool {
	va.mu.Lock()
	defer va.mu.Unlock()
	if va.closed {
		return false
	}
	va.stopHelper = stop
	return true
}

// stop removes the helper, if one runs, without holding up the screen.
func (va *volumeAccess) stop() {
	va.mu.Lock()
	stop := va.stopHelper
	va.closed, va.stopHelper = true, nil
	va.mu.Unlock()
	if stop != nil {
		go stop()
	}
}

func (va *volumeAccess) status(via string) string {
	switch {
	case va.name == "":
		return ""
	case va.helper:
		return " · via a read-only helper"
	case va.readOnly:
		return " · via " + via + ":" + va.root + " (read-only)"
	}
	return " · via " + via + ":" + va.root
}

// rel shows a path in a volume from the volume's root.
func (v *filesView) rel(p string) string {
	root := v.vol.root
	switch {
	case root == "":
		return p
	case p == root:
		return "/"
	}
	if rest, ok := strings.CutPrefix(p, root+"/"); ok {
		return "/" + rest
	}
	return p
}

// volumeMount is a running container that mounts a volume, and where.
type volumeMount struct {
	id, name, dest string
	readOnly       bool
}

// volumeMounts lists the running containers that mount volume, read-write
// mounts first so uploads work.
func volumeMounts(containers []container.Summary, volume string) []volumeMount {
	var out []volumeMount
	for _, c := range containers {
		if c.State != container.StateRunning {
			continue
		}
		for _, m := range c.Mounts {
			if m.Type == mount.TypeVolume && m.Name == volume {
				out = append(out, volumeMount{c.ID, docker.ContainerName(c.Names), m.Destination, !m.RW})
			}
		}
	}
	sortslice.Stable(out, func(a, b volumeMount) int { return cmp.Compare(boolInt(a.readOnly), boolInt(b.readOnly)) })
	return out
}

// subpathMount reports whether the container mounts only part of volume at
// dest, which would hide the rest.
func subpathMount(info container.InspectResponse, volume, dest string) bool {
	if info.HostConfig == nil {
		return false
	}
	for _, m := range info.HostConfig.Mounts {
		if m.Type == mount.TypeVolume && m.Source == volume && m.Target == dest && m.VolumeOptions != nil && m.VolumeOptions.Subpath != "" {
			return true
		}
	}
	return false
}

// volumeRouteMsg says how to read a volume: through mount, else a helper
// from image, else image is "" and one must be pulled.
type volumeRouteMsg struct {
	v     *filesView
	gen   int
	mount *volumeMount
	image string
	err   error
}

type volumeHelperMsg struct {
	v   *filesView
	gen int
	id  string
	err error
}

type volumePullMsg struct {
	v   *filesView
	gen int
	err error
}

// openVolumeFiles opens the Files screen on a volume of the focused host.
// containers is the Volumes tab's list, which finds the ones mounting it.
func (a *App) openVolumeFiles(volume string, containers []container.Summary) tea.Cmd {
	c := a.focusedClient()
	var mounts []volumeMount
	for _, m := range volumeMounts(containers, volume) {
		if a.hosts != nil {
			if hc, err := a.hosts.hostClient(m.id); err != nil || hc != c {
				continue
			}
		}
		mounts = append(mounts, m)
	}
	v := a.newFilesView(c, "", volume)
	v.vol.name = volume
	v.loading = "opening volume " + volume + "…"
	ctx, _, gen, tick := v.start("opening volume "+volume, 0)
	return tea.Batch(tick, func() tea.Msg {
		for _, m := range mounts {
			// A container without find and stat would read the volume as
			// one archive, and one that mounts a subpath shows only part.
			if _, err := c.Output(ctx, m.id, []string{"find", m.dest, "-maxdepth", "0", "-exec", "stat", "-c", "%f", "{}", "+"}); err != nil {
				continue
			}
			if info, err := c.Inspect(ctx, m.id); err == nil && !subpathMount(info, volume, m.dest) {
				return volumeRouteMsg{v: v, gen: gen, mount: &m}
			}
		}
		image, err := c.HelperImage(ctx)
		return volumeRouteMsg{v: v, gen: gen, image: image, err: err}
	})
}

// updateVolume handles the steps that open a volume.
func (v *filesView) updateVolume(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case volumeRouteMsg:
		if msg.v != v || msg.gen != v.gen {
			return nil, true
		}
		v.stop()
		switch {
		case msg.err != nil:
			v.show("/", nil, msg.err, "")
		case msg.mount != nil:
			v.id, v.name = msg.mount.id, msg.mount.name
			v.vol.root, v.vol.readOnly = msg.mount.dest, msg.mount.readOnly
			return v.load(msg.mount.dest, ""), true
		case msg.image != "":
			v.vol.image = msg.image
			return v.startHelper(), true
		default:
			v.vol.askPull = true
		}
	case volumePullMsg:
		if msg.v != v || msg.gen != v.gen {
			return nil, true
		}
		v.stop()
		if msg.err != nil {
			v.show("/", nil, fmt.Errorf("pull %s: %w", v.vol.image, msg.err), "")
			return nil, true
		}
		return v.startHelper(), true
	case volumeHelperMsg:
		if msg.v != v || msg.gen != v.gen {
			return nil, true
		}
		v.stop()
		if msg.err != nil {
			v.show("/", nil, fmt.Errorf("start a helper container: %w", msg.err), "")
			return nil, true
		}
		v.id, v.vol.root = msg.id, docker.HelperMount
		return v.load(docker.HelperMount, ""), true
	default:
		return nil, false
	}
	return nil, true
}

func (v *filesView) pullHelper() tea.Cmd {
	v.vol.askPull = false
	v.vol.image = docker.HelperPullImage
	ctx, progress, gen, tick := v.start("pulling "+docker.HelperPullImage, 0)
	return tea.Batch(tick, func() tea.Msg {
		return volumePullMsg{v: v, gen: gen, err: v.client.PullImage(ctx, docker.HelperPullImage, progress)}
	})
}

func (v *filesView) startHelper() tea.Cmd {
	v.vol.helper = true
	ctx, _, gen, tick := v.start("starting a "+v.vol.image+" helper container", 0)
	return tea.Batch(tick, func() tea.Msg {
		id, stop, err := v.client.StartVolumeHelper(ctx, v.vol.name, v.vol.image, true)
		if err == nil && !v.vol.keep(stop) {
			stop()
			err = context.Canceled
		}
		return volumeHelperMsg{v: v, gen: gen, id: id, err: err}
	})
}

// pullView asks before pulling a helper image.
func (v *filesView) pullView() string {
	width := max(v.width, 20)
	return strings.Join([]string{
		render.Header.Render("Browse volume " + v.vol.name),
		"",
		ansi.Wrap("No running container mounts "+v.vol.name+", so dp reads it through a helper container that mounts it read-only, with no network, and removes the helper when you leave this screen.", width, ""),
		"",
		ansi.Wrap("The helper needs a busybox or alpine image, and this host has neither. Pull "+render.Bold.Render(docker.HelperPullImage)+"?", width, ""),
	}, "\n")
}
