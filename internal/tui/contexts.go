package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"syscall"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortslice"
	"github.com/spar/dpad/internal/sortx"
)

// contextProbeTimeout bounds each context's check. A local socket answers at
// once; an offline server or a slow ssh login shows as unreachable instead
// of keeping the picker waiting.
const contextProbeTimeout = 5 * time.Second

// probeContext is replaced in tests.
var probeContext = docker.ProbeContext

type contextPicker struct {
	list[docker.Context]
	search    textinput.Model
	filtering bool
	probes    map[string]contextProbeMsg // by context name, once answered
	ctx       context.Context            // bounds the checks; cancelled when the picker closes
	cancel    context.CancelFunc
}

type contextsMsg struct {
	picker *contextPicker
	items  []docker.Context
	err    error
}

type contextProbeMsg struct {
	picker *contextPicker
	name   string
	engine docker.Engine
	err    error
}

func (a *App) openContextPicker() tea.Cmd {
	if a.contextPicker != nil {
		a.contextPicker.cancel()
	}
	p := &contextPicker{search: textinput.New(), probes: map[string]contextProbeMsg{}}
	p.ctx, p.cancel = context.WithCancel(a.ctx)
	p.search.Prompt = "/"
	p.list = list[docker.Context]{
		columns: []render.Column{
			{Header: "CONTEXT", Min: 10}, {Header: "STATUS"}, {Header: "ENGINE", Drop: 1}, {Header: "ENDPOINT", Min: 12},
		},
		keys: []sortx.Key{sortx.Name}, key: sortx.Name,
		match: func(c docker.Context, f string) bool { return matches(f, c.Name, c.Endpoint) },
		sort: func(items []docker.Context, _ sortx.Key, _ bool) {
			sortslice.Func(items, func(a, b docker.Context) int { return strings.Compare(a.Name, b.Name) })
		},
		rows: func(c docker.Context) []row {
			name := c.Name
			if c.Name+" @ "+c.Endpoint == a.daemon.label {
				name += " (current)"
			} else if a.hosts != nil && slices.ContainsFunc(a.hosts.hosts, func(h *remoteHost) bool { return h.Context == c.Name }) {
				name += " (watching)"
			}
			status, engine := render.Dim.Render("checking…"), ""
			if probe, ok := p.probes[c.Name]; ok {
				if probe.err != nil {
					status = render.Error.Render("● unreachable")
				} else {
					status = render.Success.Render("● reachable")
					engine = strings.TrimSpace(probe.engine.Name + " " + probe.engine.Version)
				}
			}
			return []row{{key: c.Name, cells: []string{name, status, engine, c.Endpoint}}}
		},
		loading: "loading Docker contexts…", empty: "no matching contexts",
	}
	p.SetSize(a.width, a.bodyHeight())
	a.contextPicker = p
	return func() tea.Msg {
		items, err := docker.Contexts()
		return contextsMsg{picker: p, items: items, err: err}
	}
}

// probeAll checks every context at once.
func (p *contextPicker) probeAll(items []docker.Context) tea.Cmd {
	cmds := make([]tea.Cmd, 0, len(items))
	for _, c := range items {
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(p.ctx, contextProbeTimeout)
			defer cancel()
			engine, err := probeContext(ctx, c.Name)
			return contextProbeMsg{picker: p, name: c.Name, engine: engine, err: err}
		})
	}
	return tea.Batch(cmds...)
}

func (p *contextPicker) Status() string {
	if rows, keys := p.visible(); p.loaded && p.err == nil && len(rows) > 0 {
		name := keys[p.cur.index(keys)]
		if probe, ok := p.probes[name]; ok && probe.err != nil {
			return fmt.Sprintf("%s is unreachable: %s · you can still switch to it", name, probeError(probe.err))
		}
	}
	if n := p.markCount(); n > 0 {
		return fmt.Sprintf("%d marked · enter watches them all at once, with a HOST column and H to pick one", n)
	}
	return "Choose a Docker context for this session · space marks several to watch at once · switching clears resource data"
}

func probeError(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("no answer within %s", contextProbeTimeout)
	}
	// The client wraps a refused or missing socket in advice about starting
	// the daemon; the cause alone fits the status line.
	if errno, ok := errors.AsType[syscall.Errno](err); ok {
		return errno.Error()
	}
	return connectionError(err)
}

func (p *contextPicker) Footer() string {
	if p.filtering {
		return p.search.View() + " " + render.Dim.Render("enter keep filter · esc cancel filter")
	}
	if p.markCount() > 0 {
		return hints("↑↓/j/k", "move", "space", "mark", "enter", "watch marked", "esc", "cancel")
	}
	return hints("↑↓/j/k", "move", "/", "filter", "space", "mark several", "enter", "switch context", "esc", "cancel")
}

func (p *contextPicker) Update(msg tea.Msg) tea.Cmd {
	if !p.filtering {
		return nil
	}
	var cmd tea.Cmd
	p.search, cmd = p.search.Update(msg)
	return cmd
}

func (p *contextPicker) handleKey(a *App, msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	if p.filtering {
		switch key {
		case "enter":
			p.filtering = false
			p.search.Blur()
		case "esc":
			p.filtering = false
			p.search.Blur()
			p.search.SetValue("")
			p.SetFilter("")
		default:
			var cmd tea.Cmd
			p.search, cmd = p.search.Update(msg)
			p.SetFilter(p.search.Value())
			return cmd
		}
		return nil
	}
	switch key {
	case "esc", "q":
		p.cancel()
		a.contextPicker = nil
	case "/":
		p.filtering = true
		return p.search.Focus()
	case "space":
		p.toggleMark()
	case "enter":
		if !p.loaded || p.err != nil {
			return nil
		}
		if rows := p.markedRows(); len(rows) > 0 {
			for _, r := range rows {
				a.nextContexts = append(a.nextContexts, r.key)
			}
			if len(a.nextContexts) == 1 {
				a.nextContext, a.nextContexts = a.nextContexts[0], nil
			}
			return tea.Quit
		}
		_, keys := p.visible()
		if len(keys) > 0 {
			a.nextContext = keys[p.cur.index(keys)]
			return tea.Quit
		}
	default:
		return p.HandleKey(key)
	}
	return nil
}
