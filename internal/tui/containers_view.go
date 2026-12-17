package tui

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortx"
)

type (
	containersMsg struct {
		items []container.Summary
		// pods is nil unless the daemon is Podman.
		pods []docker.Pod
		err  error
	}
	// containerTimesMsg carries start and finish times read with inspect.
	containerTimesMsg         struct{ times map[string]containerTimes }
	containersTickMsg         struct{}
	containersEventRefreshMsg struct{ generation uint64 }
	// refreshMsg asks list tabs to reload now (e.g. after start/stop).
	refreshMsg struct{}
)

// ContainersView lists all containers with state colors.
type ContainersView struct {
	list[container.Summary]
	loader
	ctx             context.Context
	client          dockerClient
	eventPending    bool
	eventGeneration uint64
	// usage supplies the CPU and memory columns from the Stats tab's stream;
	// graph is the CPU graph style, or render.GraphOff to hide both.
	usage *StatsView
	graph string
	// cells caches each container's columns other than CPU and MEM, so a
	// stats tick only draws those two; it is reset with the item list and
	// the theme.
	cells      map[string][]string
	cellsTheme int
	// usageGen counts stats updates; drawnGen holds the one each row's CPU
	// and MEM cells were drawn at, so only rows on screen are redrawn.
	usageGen uint64
	drawnGen map[string]uint64
	// times holds each container's start, finish and restart count, read
	// once with inspect and again after an event for it, since docker's
	// status text only says "Up 4 days".
	times        map[string]containerTimes
	timesLoading bool
	updates      *imageUpdates
	narrowGraphs bool
	// pods is the last pod list, for when listing pods fails. Only load
	// uses it, and loads don't overlap.
	pods []docker.Pod
	// hosts is set in a multi-host session, which adds a HOST column.
	hosts *multiClient
}

type containerTimes struct {
	started, finished time.Time
	restarts          int
}

func NewContainersView(ctx context.Context, c dockerClient) *ContainersView {
	v := &ContainersView{ctx: ctx, client: c, graph: render.GraphOff, list: list[container.Summary]{
		columns: render.ContainerViewColumns,
		keys:    sortx.ContainerKeys,
		sortCol: map[sortx.Key]int{sortx.Name: 1, sortx.Status: 2},
		key:     sortx.Status,
		match: func(c container.Summary, f string) bool {
			return matches(f, docker.ContainerName(c.Names), c.Image, c.ID, string(c.State), hostName(c))
		},
		sort:      sortx.Containers,
		loading:   "loading…",
		empty:     "No containers here yet",
		emptyHint: "start one with  docker run -d nginx  · c switches context",
	}}
	v.rows = v.containerRows
	v.refresh = v.refreshUsage
	return v
}

func (v *ContainersView) containerRows(c container.Summary) []row {
	if v.cells == nil || v.cellsTheme != render.ThemeGeneration() {
		v.cells, v.cellsTheme = map[string][]string{}, render.ThemeGeneration()
		v.drawnGen = map[string]uint64{}
	}
	cells, ok := v.cells[c.ID]
	if !ok {
		t, ok := v.times[c.ID]
		if !ok {
			t.restarts = -1
		}
		cells = render.ContainerViewRow(c, t.started, t.finished, t.restarts, time.Now())
		if m := v.updates.marker(c); m != "" {
			cells[1] += m
		}
		v.cells[c.ID] = cells
	}
	if v.showUsage() {
		cpu, mem := v.usageCells(c.ID, time.Now())
		cells = slices.Insert(slices.Clip(cells), 2, cpu, mem)
		v.drawnGen[c.ID] = v.usageGen
	}
	if v.hosts != nil {
		cells = slices.Insert(slices.Clip(cells), 1, v.hosts.hostCell(hostName(c)))
	}
	return []row{{key: c.ID, cells: cells, id: c.ID, name: docker.ContainerName(c.Names)}}
}

// refreshUsage redraws a row's CPU and MEM cells if stats changed since
// they were drawn. Usage doesn't change the sort order, so the rows stay.
func (v *ContainersView) refreshUsage(r row) []string {
	at := 2
	if v.hosts != nil {
		at++
	}
	if !v.showUsage() || v.drawnGen[r.id] == v.usageGen || len(r.cells) < at+2 {
		return nil
	}
	cells := slices.Clone(r.cells)
	cells[at], cells[at+1] = v.usageCells(r.id, time.Now())
	v.drawnGen[r.id] = v.usageGen
	return cells
}

func (v *ContainersView) showUsage() bool { return v.usage != nil && v.graph != render.GraphOff }

func (v *ContainersView) usageCells(id string, now time.Time) (string, string) {
	s, ok := v.usage.data[id]
	h := v.usage.history[id]
	if !ok || h == nil || v.usage.health[id].err != nil {
		return "", ""
	}
	cpu, mem, present := h.recent(h.endSecond(now), render.GraphSamples)
	width := render.GraphWidth
	if v.narrowGraphs {
		width = render.NarrowGraphWidth
	}
	return render.CPUGraph(v.graph, cpu, present, width), render.MemGraph(v.graph, mem, present, s.MemLimit, width)
}

// narrowGraphWidth is the terminal width below which the CPU and memory
// graphs shrink, so state and uptime still fit at 80 columns.
const narrowGraphWidth = 110

func (v *ContainersView) SetSize(width, height int) {
	v.list.SetSize(width, height)
	if narrow := width < narrowGraphWidth; narrow != v.narrowGraphs {
		v.narrowGraphs, v.rowCache = narrow, nil
	}
}

// loadTimes inspects the containers whose start or finish isn't known yet.
func (v *ContainersView) loadTimes() tea.Cmd {
	if v.timesLoading {
		return nil
	}
	var ids []string
	for _, c := range v.items {
		if _, ok := v.times[c.ID]; !ok && c.State != container.StateCreated {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	v.timesLoading = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(v.ctx, 10*time.Second)
		defer cancel()
		var mu sync.Mutex
		times := map[string]containerTimes{}
		var wg sync.WaitGroup
		sem := make(chan struct{}, 8)
		for _, id := range ids {
			wg.Go(func() {
				sem <- struct{}{}
				defer func() { <-sem }()
				in, err := v.client.Inspect(ctx, id)
				if err != nil || in.State == nil {
					return
				}
				mu.Lock()
				times[id] = containerTimes{started: dockerTime(in.State.StartedAt), finished: dockerTime(in.State.FinishedAt), restarts: in.RestartCount}
				mu.Unlock()
			})
		}
		wg.Wait()
		return containerTimesMsg{times}
	}
}

// dockerTime parses an inspect timestamp; docker writes the zero time as
// 0001-01-01 for a container that never started or never stopped.
func dockerTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || t.Year() <= 1 {
		return time.Time{}
	}
	return t
}

// setGraph switches the CPU graph style; watchUsage starts the stream it needs.
func (v *ContainersView) setGraph(style string) {
	v.graph = style
	v.setColumns()
}

func (v *ContainersView) setColumns() {
	v.columns, v.sortCol = render.ContainerViewColumns, map[sortx.Key]int{sortx.Name: 1, sortx.Status: 2}
	if v.showUsage() {
		v.columns, v.sortCol[sortx.Status] = render.ContainerViewUsageColumns, 4
	}
	if v.hosts != nil {
		v.columns, v.sortCol = v.hosts.withHostColumn(v.columns, 1), shiftSortCols(v.sortCol, 1)
	}
	v.rowCache = nil
}

// showHosts adds the HOST column of a multi-host session.
func (v *ContainersView) showHosts(m *multiClient) {
	v.hosts = m
	v.setColumns()
}

func (v *ContainersView) watchUsage() tea.Cmd {
	if !v.showUsage() {
		return nil
	}
	return v.usage.Focus()
}

func (v *ContainersView) Title() string { return "Containers" }

func (v *ContainersView) Help() []action {
	return append(v.list.Help(), keyAction("t", "show or hide the host panel: the host's and the containers' CPU and memory"))
}

func (v *ContainersView) load() tea.Cmd {
	v.eventPending = false
	v.eventGeneration++

	if !v.begin() {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(v.ctx, 5*time.Second)
		defer cancel()
		items, err := v.client.Containers(ctx, true)
		msg := containersMsg{items: items, err: err}
		if err == nil {
			pods, err := v.client.Pods(ctx)
			if err != nil {
				// Keep the last grouping rather than flash pods apart.
				pods = v.pods
			}
			v.pods = pods
			msg.pods = pods
		}
		return msg
	}
}

// Event batches from EventsView also refresh this list, sharing its subscription.
func (v *ContainersView) Init() tea.Cmd { return tea.Batch(v.load(), tick(containersTickMsg{})) }

func (v *ContainersView) Focus() tea.Cmd { return v.watchUsage() }

func (v *ContainersView) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case containersMsg:
		again := v.end()
		v.cells = nil
		v.setItems(msg.items, msg.err)
		if again {
			return v.load()
		}
		if msg.err == nil {
			live := make(map[string]containerTimes, len(msg.items))
			for _, c := range msg.items {
				if t, ok := v.times[c.ID]; ok {
					live[c.ID] = t
				}
			}
			v.times = live
			return v.loadTimes()
		}
	case containerTimesMsg:
		v.timesLoading = false
		if v.times == nil {
			v.times = map[string]containerTimes{}
		}
		maps.Copy(v.times, msg.times)
		v.cells, v.rowCache = nil, nil
	case eventsBatchMsg:
		for _, u := range msg.updates {
			delete(v.times, u.Event.ID)
		}
		for _, u := range msg.updates {
			if u.Subscribed {
				return v.load()
			}
		}
		if !v.eventPending {
			for _, u := range msg.updates {
				if u.Event.ID != "" {
					v.eventPending = true
					v.eventGeneration++
					gen := v.eventGeneration
					return tea.Tick(time.Second, func(time.Time) tea.Msg { return containersEventRefreshMsg{generation: gen} })
				}
			}
		}
	case containersEventRefreshMsg:
		if v.eventPending && msg.generation == v.eventGeneration && v.ctx.Err() == nil {
			return v.load()
		}
	case containersTickMsg:
		return tea.Batch(v.load(), tick(containersTickMsg{}))
	case refreshMsg:
		return v.load()
	case imageUpdatesMsg:
		v.cells, v.rowCache = nil, nil
	case statsSourceBatchMsg, statsTickMsg, statsStartedMsg, statsClosedMsg, statsErrMsg:
		// View redraws the rows on screen with the samples StatsView takes
		// from the same message.
		v.usageGen++
	}
	return nil
}

func (v *ContainersView) Status() string {
	running := 0
	for _, c := range v.items {
		if c.State == container.StateRunning {
			running++
		}
	}
	status := fmt.Sprintf("%d containers · %d running", len(v.items), running)
	if v.showUsage() && len(v.usage.data) > 0 {
		var cpu float64
		var mem uint64
		for id, s := range v.usage.data {
			if v.usage.health[id].err == nil && v.usage.hostShown(id) {
				cpu += s.CPUPercent
				mem += s.MemUsage
			}
		}
		status += fmt.Sprintf(" · CPU %.1f%% · MEM %s", cpu, render.BinSize(mem))
	}
	return status + " · " + sortLabel(v.key, v.reverse)
}
