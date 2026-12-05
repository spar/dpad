package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
)

// processesInterval is how often the Processes screen asks the daemon again.
const processesInterval = 2 * time.Second

type processesMsg struct {
	v     *processesView
	gen   int
	procs docker.Processes
	err   error
}

type processesTickMsg struct {
	v   *processesView
	gen int
}

// processesView is the T screen: the processes running in one container, as
// docker top lists them, read again every processesInterval while it is open.
type processesView struct {
	ctx           context.Context
	cancel        context.CancelFunc
	client        dockerClient
	id, name      string
	width, height int
	gen           int
	loaded        bool
	err           error
	readAt        time.Time
	rows          int
	table         *render.PreparedTable
	top           int
}

func (a *App) openProcesses(id, name string) tea.Cmd {
	ctx, cancel := context.WithCancel(a.ctx)
	a.processes = &processesView{ctx: ctx, cancel: cancel, client: a.client, id: id, name: name}
	a.processes.SetSize(a.width, a.bodyHeight())
	return a.processes.load()
}

func (v *processesView) load() tea.Cmd {
	v.gen++
	gen := v.gen
	return func() tea.Msg {
		procs, err := v.client.Processes(v.ctx, v.id)
		return processesMsg{v: v, gen: gen, procs: procs, err: err}
	}
}

func (v *processesView) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case processesMsg:
		if msg.v != v || msg.gen != v.gen || v.ctx.Err() != nil {
			return nil
		}
		v.loaded, v.err, v.readAt = true, msg.err, time.Now()
		if msg.err == nil {
			v.rows = len(msg.procs.Rows)
			v.table = render.Table{Columns: processColumns(msg.procs.Titles), Rows: msg.procs.Rows, Width: v.width}.Prepare()
			v.clampTop()
		}
		// Keep asking after an error too: a stopped container may start again.
		gen := v.gen
		return tea.Tick(processesInterval, func(time.Time) tea.Msg { return processesTickMsg{v: v, gen: gen} })
	case processesTickMsg:
		if msg.v != v || msg.gen != v.gen || v.ctx.Err() != nil {
			return nil
		}
		return v.load()
	}
	return nil
}

// processColumns lays out whatever columns the daemon's ps returned. Known
// numeric columns align right, the command shrinks before anything else,
// and the least useful -ef columns go first on a narrow terminal.
func processColumns(titles []string) []render.Column {
	cols := make([]render.Column, len(titles))
	for i, t := range titles {
		c := render.Column{Header: t}
		switch strings.ToUpper(t) {
		case "PID", "PPID", "C", "%CPU", "%MEM", "VSZ", "RSS":
			c.Align = render.Right
		}
		switch strings.ToUpper(t) {
		case "CMD", "COMMAND", "ARGS":
			c.Min = 12
		case "STIME", "START":
			c.Drop = 1
		case "TTY", "TT":
			c.Drop = 2
		case "C":
			c.Drop = 3
		case "PPID":
			c.Drop = 4
		}
		cols[i] = c
	}
	return cols
}

func (v *processesView) SetSize(width, height int) {
	v.width, v.height = width, height
	if v.table != nil {
		v.table.Width = width
	}
	v.clampTop()
}

func (v *processesView) page() int { return max(v.height-1, 1) }

func (v *processesView) clampTop() {
	v.top = max(min(v.top, v.rows-v.page()), 0)
}

func (v *processesView) View() string {
	switch {
	case !v.loaded:
		return render.Dim.Render("reading processes…")
	case v.err != nil:
		return render.Error.Render("error: " + oneLine(connectionError(v.err)))
	case v.rows == 0:
		return render.Dim.Render("no processes")
	}
	return v.table.WindowFrom(-1, v.height, v.top)
}

func (v *processesView) Status() string {
	s := "processes: " + render.Accent.Render(v.name)
	switch {
	case !v.loaded:
		return s + " · loading…"
	case v.err != nil:
		return s + fmt.Sprintf(" · retrying every %s", processesInterval)
	}
	noun := "processes"
	if v.rows == 1 {
		noun = "process"
	}
	s += fmt.Sprintf(" · %d %s · every %s · read %s", v.rows, noun, processesInterval, v.readAt.Format("15:04:05"))
	if v.rows > v.page() {
		s += fmt.Sprintf(" · rows %d-%d", v.top+1, min(v.top+v.page(), v.rows))
	}
	return s
}

func (v *processesView) Footer() string {
	return hints("esc", "back", "↑↓/pgup/pgdn", "scroll", "g/G", "top/bottom", "ctrl+r", "refresh", "enter", "logs", "d", "details")
}

func (v *processesView) handleKey(a *App, msg tea.KeyPressMsg) tea.Cmd {
	switch key := msg.String(); key {
	case "esc", "q", "T":
		v.cancel()
		a.processes = nil
	case "ctrl+r":
		return v.load()
	case "enter":
		var cmd tea.Cmd
		a.logs, cmd = NewLogsView(a.ctx, a.client, v.id, v.name, a.width, a.bodyHeight())
		return cmd
	case "d":
		v.cancel()
		a.processes = nil
		if a.details == nil {
			var cmd tea.Cmd
			a.details, cmd = NewDetailsView(a.ctx, a.client, v.id, v.name, a.width, a.bodyHeight())
			return cmd
		}
	case "up", "k":
		v.top--
	case "down", "j":
		v.top++
	case "pgup", "b":
		v.top -= v.page()
	case "pgdown", "space", "f":
		v.top += v.page()
	case "g", "home":
		v.top = 0
	case "G", "end":
		v.top = v.rows
	}
	v.clampTop()
	return nil
}
