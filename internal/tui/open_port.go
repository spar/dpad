package tui

import (
	"io"
	"os/exec"
	"runtime"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortx"
)

// openURL hands a URL to the desktop's browser. A variable so tests don't
// open one.
var openURL = func(u string) error {
	var c *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		c = exec.Command("open", u)
	case "windows":
		c = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		c = exec.Command("xdg-open", u)
	}
	c.Stdout, c.Stderr = io.Discard, io.Discard
	if err := c.Start(); err != nil {
		return err
	}
	go func() { _ = c.Wait() }()
	return nil
}

type portURLMsg struct {
	url    string
	err    error
	copy   bool
	tunnel bool
}

// portPicker lists a container's published TCP ports when it has more than
// one, or when one has an open tunnel that x can close.
type portPicker struct {
	list[docker.WebPort]
	subject string
	remote  string // the SSH host, or "" when no tunnel is possible
	client  dockerClient
}

// openPort opens the container's only published TCP port, or a picker for several.
func (a *App) openPort(name string, ports []docker.WebPort) tea.Cmd {
	switch len(ports) {
	case 0:
		a.flash, a.flashErr = name+" has no published TCP ports", true
		return nil
	case 1:
		if _, open := a.client.Tunnel(ports[0]); !open {
			return a.startPortURL(ports[0], false, false)
		}
	}
	p := &portPicker{subject: name, remote: a.client.RemoteHost(), client: a.client}
	p.list = list[docker.WebPort]{
		columns: []render.Column{{Header: "PORT"}, {Header: "CONTAINER"}, {Header: "BOUND TO"}},
		keys:    []sortx.Key{sortx.Name}, key: sortx.Name,
		match: func(wp docker.WebPort, f string) bool { return matches(f, strconv.Itoa(int(wp.Public))) },
		sort:  func([]docker.WebPort, sortx.Key, bool) {},
		rows: func(wp docker.WebPort) []row {
			return []row{{key: strconv.Itoa(int(wp.Public)), cells: []string{strconv.Itoa(int(wp.Public)), strconv.Itoa(int(wp.Private)) + "/tcp", p.boundTo(wp)}}}
		},
		empty: "no published TCP ports",
	}
	p.setItems(ports, nil)
	p.SetSize(a.width, a.bodyHeight())
	a.portPicker = p
	return nil
}

func (p *portPicker) boundTo(wp docker.WebPort) string {
	where := "all addresses"
	if wp.HostIP.IsValid() && !wp.HostIP.IsUnspecified() {
		where = wp.HostIP.String()
	}
	switch local, open := p.client.Tunnel(wp); {
	case open:
		where += render.Accent.Render(" · tunnel open on " + local)
	case p.remote != "" && wp.Loopback():
		where += render.Dim.Render(" · ssh tunnel")
	}
	return where
}

// startPortURL works out the URL off the UI loop, since a tunnel waits for ssh.
func (a *App) startPortURL(wp docker.WebPort, tunnel, copy bool) tea.Cmd {
	if host := a.client.RemoteHost(); host != "" && (tunnel || wp.Loopback()) {
		a.flash, a.flashErr = "forwarding port "+strconv.Itoa(int(wp.Public))+" from "+host+" over ssh…", false
	}
	ctx, c := a.ctx, a.client
	a.actionsInFlight++
	return func() tea.Msg {
		u, err := c.PortURL(ctx, wp, tunnel)
		_, open := c.Tunnel(wp)
		return portURLMsg{url: u, err: err, copy: copy, tunnel: open && (tunnel || wp.Loopback())}
	}
}

func (a *App) portURLDone(msg portURLMsg) tea.Cmd {
	switch {
	case msg.err != nil:
		a.flash, a.flashErr = "open port: "+msg.err.Error(), true
	case msg.copy:
		a.flash, a.flashErr = "copied "+msg.url, false
		return copyText(msg.url)
	default:
		if err := openURL(msg.url); err != nil {
			a.flash, a.flashErr = "couldn't open "+msg.url+": "+err.Error(), true
			return nil
		}
		// Shown so a URL the browser can't reach is easy to spot.
		a.flash, a.flashErr = "opened "+msg.url, false
		if msg.tunnel {
			a.flash += " through an ssh tunnel (w, then x closes it)"
		}
	}
	return nil
}

func (p *portPicker) selected() (docker.WebPort, bool) {
	rows, keys := p.visible()
	if len(rows) == 0 {
		return docker.WebPort{}, false
	}
	key := keys[p.cur.index(keys)]
	for _, wp := range p.items {
		if strconv.Itoa(int(wp.Public)) == key {
			return wp, true
		}
	}
	return docker.WebPort{}, false
}

func (p *portPicker) Status() string {
	return "Open a port of " + render.Accent.Render(p.subject) + " in the browser"
}

func (p *portPicker) Footer() string {
	keys := []string{"↑↓/j/k", "move", "enter/w", "open"}
	if p.remote != "" {
		keys = append(keys, "t", "open via tunnel")
	}
	if wp, ok := p.selected(); ok {
		if _, open := p.client.Tunnel(wp); open {
			keys = append(keys, "x", "close tunnel")
		}
	}
	return hints(append(keys, "y", "copy URL", "esc", "cancel")...)
}

func (p *portPicker) Update(tea.Msg) tea.Cmd { return nil }

func (p *portPicker) handleKey(a *App, msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	switch key {
	case "esc", "q":
		a.portPicker = nil
		return nil
	case "x":
		if wp, ok := p.selected(); ok && p.client.CloseTunnel(wp) {
			p.rowCache = nil
			a.flash, a.flashErr = "closed the ssh tunnel to port "+strconv.Itoa(int(wp.Public)), false
		}
		return nil
	case "enter", "w", "t", "y":
		if key == "t" && p.remote == "" {
			return nil
		}
		wp, ok := p.selected()
		if !ok {
			return nil
		}
		a.portPicker = nil
		return a.startPortURL(wp, key == "t", key == "y")
	}
	return p.HandleKey(key)
}

// openPortForTab opens a port of the selected container on the current tab.
func (a *App) openPortForTab() tea.Cmd {
	id, name, ok := a.tabs[a.active].Selected()
	if !ok {
		return nil
	}
	for _, c := range a.containers().items {
		if c.ID == id {
			return a.openPort(name, docker.WebPorts(c.Ports))
		}
	}
	return nil
}
