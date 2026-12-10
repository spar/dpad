package tui

import (
	"context"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/config"
	"github.com/spar/dpad/internal/render"
)

// RunHosts starts the TUI on several daemons at once.
func RunHosts(ctx context.Context, hosts []HostSpec, cfg config.Config, cfgErr, themeErr error) error {
	return Run(ctx, newMultiClient(ctx, hosts), cfg, cfgErr, themeErr)
}

// showHosts turns on the multi-host parts of the tabs.
func (a *App) showHosts(m *multiClient) {
	a.hosts = m
	for _, t := range a.tabs {
		switch v := t.(type) {
		case *ContainersView:
			v.showHosts(m)
		case *StatsView:
			v.showHosts(m)
		case *ProjectsView:
			v.showHosts(m)
		case *EventsView:
			v.hosts = m
			v.SetSize(v.width, v.height)
		}
	}
}

// clientFor is the client of the host running container id: Compose,
// docker exec and ssh tunnels must run against that daemon.
func (a *App) clientFor(id string) (dockerClient, error) {
	if a.hosts == nil {
		return a.client, nil
	}
	return a.hosts.hostClient(id)
}

// projectClient is the client of the host a project runs on.
func (a *App) projectClient(p *composeProject) (dockerClient, error) {
	if a.hosts == nil || len(p.containers) == 0 {
		return a.client, nil
	}
	return a.hosts.hostClient(p.containers[0].ID)
}

// focusedClient is the host the single-host screens show.
func (a *App) focusedClient() dockerClient {
	if a.hosts == nil {
		return a.client
	}
	if c, err := a.hosts.focusedClient(); err == nil {
		return c
	}
	return a.client
}

// hostFlash says on the status line why an action has no host to run on.
func (a *App) hostFlash(err error) {
	a.flash, a.flashErr = err.Error(), true
}

// cycleHost is the H key: all hosts, then each one by itself.
func (a *App) cycleHost() tea.Cmd {
	if a.hosts == nil {
		a.flash, a.flashErr = "H picks a host when dp watches several: start it with -H more than once, hosts: in config.yaml, or mark contexts with space in c", false
		return nil
	}
	next := a.hosts.focusIndex() + 1
	if next >= len(a.hosts.hosts) {
		next = -1
	}
	a.hosts.setFocus(next)
	name := ""
	if next >= 0 {
		name = a.hosts.hosts[next].Name
	}
	for _, t := range a.tabs {
		switch v := t.(type) {
		case *StatsView:
			v.setHostFilter(name)
		case *EventsView:
			v.setHostFilter(name)
		}
	}
	if name == "" {
		a.flash, a.flashErr = "showing all hosts · Images, Volumes and Networks show "+a.hosts.focused().Name, false
	} else {
		a.flash, a.flashErr = "showing "+name+" only", false
	}
	a.resetSystem()
	a.layout()
	return tea.Batch(func() tea.Msg { return refreshMsg{} }, a.loadSystemInfo())
}

// resetSystem forgets the host panel's host when H picks another.
func (a *App) resetSystem() {
	s := &a.system
	if s.hostCancel != nil {
		s.hostCancel()
	}
	*s = systemState{infoGen: s.infoGen + 1, hostGen: s.hostGen + 1, hidden: s.hidden}
}

// singleHostNote names the host a screen or tab shows when it shows only
// one of several.
func (a *App) singleHostNote() string {
	if a.hosts == nil {
		return ""
	}
	single := false
	switch a.screen() {
	case nil:
		switch a.tabs[a.active].(type) {
		case *ImagesView, *VolumesView, *NetworksView:
			single = true
		}
	default:
		single = a.prune != nil || a.systemView != nil || a.mapView != nil || a.imageDetails != nil || a.layers != nil || a.volumeDetails != nil || a.networkDetails != nil
	}
	if !single {
		return ""
	}
	return " · host: " + render.Bold.Render(a.hosts.focused().Name) + render.Dim.Render(" (H)")
}

// hostsBar replaces the daemon line in a multi-host session: each host's
// state, the one H shows underlined.
func (a *App) hostsBar() string {
	focus, states := a.hosts.focusIndex(), a.hosts.states()
	c := &a.hostsBarCache
	if c.text != "" && c.width == a.width && c.focus == focus && c.theme == render.ThemeGeneration() && slices.EqualFunc(c.states, states, sameHostState) {
		return c.text
	}
	*c = hostsBarCache{width: a.width, focus: focus, theme: render.ThemeGeneration(), states: states, text: a.drawHostsBar(focus, states)}
	return c.text
}

// hostsBarCache keeps the host strip until a host's state, H, the width
// or the theme changes: styling it costs about as much as a table frame.
type hostsBarCache struct {
	width, focus, theme int
	states              []hostState
	text                string
}

func sameHostState(a, b hostState) bool {
	return a.name == b.name && a.up == b.up && a.connecting == b.connecting && errText(a.err) == errText(b.err)
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (a *App) drawHostsBar(focus int, states []hostState) string {
	parts := make([]string, 0, len(states))
	var problems []string
	for i, h := range states {
		dot := render.Success.Render("●")
		switch {
		case h.connecting:
			dot = render.Dim.Render("○")
		case !h.up:
			dot = render.Error.Render("○")
			if h.err != nil {
				msg := probeError(h.err)
				// "ssh tunnel to vps: ssh: connect to host vps…" names the host twice.
				if rest, ok := strings.CutPrefix(msg, "ssh tunnel to "); ok {
					if _, cause, found := strings.Cut(rest, ": "); found {
						msg = cause
					}
				}
				problems = append(problems, h.name+": "+oneLine(msg))
			}
		}
		name := a.hosts.hostCell(h.name)
		if i == focus {
			name = lipgloss.NewStyle().Underline(true).Render(name)
		} else if focus >= 0 {
			name = render.Dim.Render(h.name)
		}
		parts = append(parts, dot+" "+name)
	}
	showing := render.Bold.Render("all")
	if focus >= 0 {
		showing = render.Bold.Render(a.hosts.hosts[focus].Name)
	}
	text := "hosts: " + strings.Join(parts, "  ") + render.Dim.Render(" · showing ") + showing + render.Dim.Render(" (H)")
	if len(problems) > 0 {
		text += render.Dim.Render(" · ") + render.Error.Render(strings.Join(problems, "; "))
	}
	return ansi.Truncate(text, a.width, "…")
}
