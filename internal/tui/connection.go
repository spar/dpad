package tui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/debuglog"
	"github.com/spar/dpad/internal/render"
)

type daemonConnection struct {
	label                              string
	connected, everConnected, inFlight bool
	err                                error
	generation                         uint64
	delay                              time.Duration
	hostsUp                            uint64 // multiClient.upGen at the last probe
}
type daemonProbeMsg struct {
	generation uint64
	err        error
}
type daemonProbeTickMsg struct{ generation uint64 }

var credentialURL = regexp.MustCompile(`([a-zA-Z][a-zA-Z0-9+.-]*://)[^/\s"@]+@`)

func connectionError(err error) string {
	if err == nil {
		return ""
	}
	if u, ok := errors.AsType[*url.Error](err); ok {
		err = u.Err
	}
	return strings.Join(strings.Fields(credentialURL.ReplaceAllString(err.Error(), "${1}")), " ")
}

func (a *App) probeDaemon() tea.Cmd {
	if a.client == nil || a.daemon.inFlight || a.ctx.Err() != nil {
		return nil
	}
	a.daemon.inFlight = true
	a.daemon.generation++
	gen := a.daemon.generation
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(a.ctx, 2*time.Second)
		defer cancel()
		return daemonProbeMsg{generation: gen, err: a.client.Ping(ctx)}
	}
}

func (a *App) applyDaemonProbe(msg daemonProbeMsg) tea.Cmd {
	if msg.generation != a.daemon.generation || a.ctx.Err() != nil {
		return nil
	}
	a.daemon.inFlight = false
	recovered := !a.daemon.connected
	if a.hosts != nil {
		// Another host coming up reloads the lists too.
		if gen := a.hosts.upGen.Load(); gen != a.daemon.hostsUp {
			a.daemon.hostsUp, recovered = gen, true
		}
	}
	switch {
	case msg.err != nil && (a.daemon.connected || a.daemon.err == nil):
		debuglog.Warn("daemon unreachable", "endpoint", a.daemon.label, "err", msg.err)
	case msg.err == nil && recovered:
		debuglog.Info("daemon reachable", "endpoint", a.daemon.label)
	}
	a.daemon.err = msg.err
	delay := 2 * time.Second
	if msg.err == nil {
		a.daemon.connected, a.daemon.everConnected = true, true
		a.daemon.delay = time.Second
	} else {
		a.daemon.connected = false
		delay = a.daemon.delay
		if delay == 0 {
			delay = time.Second
		}
		a.daemon.delay = min(delay*2, 5*time.Second)
	}
	gen := a.daemon.generation
	cmds := []tea.Cmd{tea.Tick(delay, func(time.Time) tea.Msg { return daemonProbeTickMsg{generation: gen} })}
	if a.unreachable() {
		cmds = append(cmds, a.searchEngines())
	}
	if msg.err == nil && recovered {
		cmds = append(cmds, func() tea.Msg { return refreshMsg{} }, a.loadSystemInfo())
		if a.details != nil {
			cmds = append(cmds, a.details.load())
		}
		if a.imageDetails != nil {
			cmds = append(cmds, a.imageDetails.load())
		}
		if a.layers != nil {
			cmds = append(cmds, a.layers.load())
		}
		if a.volumeDetails != nil {
			cmds = append(cmds, a.volumeDetails.load())
		}
		if a.networkDetails != nil {
			cmds = append(cmds, a.networkDetails.load())
		}
	}
	return tea.Batch(cmds...)
}

func (a *App) connectionBar() string {
	if a.hosts != nil {
		return a.hostsBar()
	}
	label := a.daemon.label
	if label == "" {
		label = "docker"
	}
	state := render.Dim.Render("connecting")
	if a.daemon.connected {
		state = render.Success.Render("● connected")
	} else if a.daemon.err != nil {
		if a.daemon.everConnected {
			state = render.Warn.Render("reconnecting")
		} else {
			state = render.Error.Render("disconnected; retrying")
		}
	}
	text := fmt.Sprintf("daemon: %s · %s", label, state)
	if a.daemon.err != nil {
		text += " · " + connectionError(a.daemon.err)
	}
	return ansi.Truncate(text, a.width, "…")
}

// withDaemonState ends the tab bar with the daemon's state, its context and
// engine version as room allows. With several hosts the hosts line says it.
func (a *App) withDaemonState(bar string) string {
	if a.hosts != nil {
		return bar
	}
	dot := render.Dim.Render("◌")
	word := "connecting"
	switch {
	case a.daemon.connected:
		dot, word = render.Success.Render("●"), ""
	case a.daemon.err != nil && a.daemon.everConnected:
		dot, word = render.Warn.Render("◌"), "reconnecting"
	case a.daemon.err != nil:
		dot, word = render.Error.Render("✗"), "disconnected"
	}
	name, _, _ := strings.Cut(a.daemon.label, " @ ")
	if name == "" {
		name = "docker"
	}
	parts := []string{name}
	if word != "" {
		parts = append(parts, word)
	} else if i := a.system.info; i != nil && i.Info.ServerVersion != "" {
		parts = append(parts, i.Engine()+" "+i.Info.ServerVersion)
	}
	room := a.width - ansi.StringWidth(bar) - 2
	for n := len(parts); n >= 0; n-- {
		text := dot
		if n > 0 {
			text += " " + render.Dim.Render(strings.Join(parts[:n], " · "))
		}
		if w := ansi.StringWidth(text); w <= room {
			return bar + strings.Repeat(" ", a.width-ansi.StringWidth(bar)-w) + text
		}
	}
	return bar
}
