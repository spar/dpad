package tui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
)

// engineSearch holds the engines found while the daemon dp started with
// hasn't answered yet.
type engineSearch struct {
	found     []docker.FoundEngine
	searched  time.Time
	searching bool
}

type enginesFoundMsg struct{ found []docker.FoundEngine }

// findEngines would only be wrong about this machine for a remote
// daemon. It looks again every 15s, so an engine the user starts shows up.
var findEngines = docker.FindEngines

func (a *App) searchEngines() tea.Cmd {
	endpoint := a.client.Endpoint()
	if a.engines.searching || !time.Now().After(a.engines.searched.Add(15*time.Second)) || !docker.IsLocalEndpoint(endpoint) {
		return nil
	}
	a.engines.searching = true
	ctx := a.ctx
	return func() tea.Msg { return enginesFoundMsg{findEngines(ctx, endpoint)} }
}

func (a *App) applyEngines(msg enginesFoundMsg) {
	a.engines.searching, a.engines.searched, a.engines.found = false, time.Now(), msg.found
}

// unreachable is true until the daemon dp started with first answers. Once
// it has, a drop shows the last lists and "reconnecting" instead.
// With several hosts, the host strip says which ones don't answer instead.
func (a *App) unreachable() bool {
	return a.hosts == nil && !a.daemon.everConnected && a.daemon.err != nil && docker.IsConnectionFailed(a.daemon.err)
}

func (a *App) unreachableView() string {
	width := max(a.width-2, 20)
	wrap := func(s string, indent int) []string {
		return strings.Split(ansi.Wrap(s, max(width-indent, 10), ""), "\n")
	}
	lines := []string{"", " " + render.Error.Render("No daemon answers at "+a.client.Endpoint())}
	for _, l := range wrap(connectionError(a.daemon.err), 0) {
		lines = append(lines, " "+render.Dim.Render(l))
	}
	lines = append(lines, "")
	switch {
	case a.engines.searched.IsZero():
		lines = append(lines, " "+render.Dim.Render("Looking for other container engines…"))
	case len(a.engines.found) == 0:
		lines = append(lines, " "+render.Dim.Render("No other container engine found (looked for Docker Desktop, Colima, OrbStack, Rancher Desktop and Podman)."))
	default:
		lines = append(lines, " "+render.Header.Render("Container engines on this machine"))
		nameWidth := 0
		for _, f := range a.engines.found {
			nameWidth = max(nameWidth, ansi.StringWidth(f.Name))
		}
		nameWidth = min(nameWidth, width/3)
		for _, f := range a.engines.found {
			dot := render.Success.Render("●")
			switch {
			case f.Unchecked:
				dot = render.Dim.Render("·")
			case f.Start != "":
				dot = render.Warn.Render("○")
			}
			name := ansi.Truncate(f.Name, nameWidth, "…")
			indent := 3 + nameWidth + 2
			pad := strings.Repeat(" ", indent)
			for i, l := range wrap(f.Detail, indent) {
				if i == 0 {
					lines = append(lines, " "+dot+" "+render.Bold.Render(name)+strings.Repeat(" ", nameWidth-ansi.StringWidth(name)+2)+l)
				} else {
					lines = append(lines, pad+l)
				}
			}
			for _, l := range wrap(engineAdvice(f), indent) {
				lines = append(lines, pad+render.Accent.Render(l))
			}
		}
	}
	lines = append(lines, "", " "+render.Dim.Render("dp keeps retrying. c picks another context, q quits."))
	return strings.Join(lines, "\n")
}

func engineAdvice(f docker.FoundEngine) string {
	var steps []string
	if f.Start != "" {
		steps = append(steps, "run "+f.Start)
	}
	switch {
	case f.Selected:
		steps = append(steps, "dp connects once it answers")
	case f.Context != "":
		steps = append(steps, "press c and pick "+f.Context)
	case f.Host != "":
		steps = append(steps, "quit and run dp -H "+f.Host)
	}
	return strings.Join(steps, ", then ")
}
