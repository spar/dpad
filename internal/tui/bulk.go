package tui

import (
	"context"
	"fmt"
	"maps"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
)

// bulkTarget is one marked row a bulk action applies to.
type bulkTarget struct {
	key   string
	cells []string // what the preview shows before RESULT
	id    string
	image docker.ImageRemoval
}

type bulkResultsMsg struct {
	view    *bulkView
	results []projectResult
	done    bool
}

// bulkView lists the marked rows, applies one action to all of them after a
// single confirmation and reports each result.
type bulkView struct {
	operation[bulkTarget]
	verb, noun string
	about      string // what the preview says the action does
	doneStatus string
	workers    int
	do         func(context.Context, bulkTarget) error
}

// bulkVerbs are the container actions, by key, and the status each reports.
var bulkVerbs = map[string]struct{ verb, done string }{
	"S": {"start", "started"},
	"x": {"stop", "stopped"},
	"R": {"restart", "restarted"},
	"P": {"pause", "paused"},
	"K": {"kill", "killed"},
	"D": {"remove", "removed"},
}

func newBulkView(ctx context.Context, c dockerClient, verb, noun string, headers []string, targets []bulkTarget, width, height int) *bulkView {
	v := &bulkView{operation: newOperation(ctx, c, func(t bulkTarget) string { return t.key }), verb: verb, noun: noun, workers: projectWorkers}
	for i, h := range headers {
		col := render.Column{Header: h, Max: 40}
		if i > 0 {
			col.Min = 8
		}
		v.columns = append(v.columns, col)
	}
	v.columns = append(v.columns, render.Column{Header: "RESULT", Min: 10})
	v.rows = func(r opRow[bulkTarget]) []row {
		status := r.status
		switch status {
		case "pending", "running", "cancelled":
		case "failed", "unknown":
			status = render.Error.Render(oneLine(status + ": " + r.detail))
		default:
			status = render.Accent.Render(status)
		}
		return []row{{key: r.target.key, cells: append(slices.Clone(r.target.cells), status)}}
	}
	v.empty = "nothing marked"
	v.SetSize(width, height)
	v.showTargets(targets)
	v.stage = stagePreview
	return v
}

// bulkContainers builds the action for the marked containers.
func bulkContainers(ctx context.Context, c dockerClient, key string, rows []row, items []container.Summary, width, height int) *bulkView {
	byID := map[string]container.Summary{}
	for _, it := range items {
		byID[it.ID] = it
	}
	targets := make([]bulkTarget, 0, len(rows))
	for _, r := range rows {
		it := byID[r.id]
		targets = append(targets, bulkTarget{key: r.key, id: r.id, cells: []string{r.name, string(it.State), it.Image}})
	}
	a := bulkVerbs[key]
	v := newBulkView(ctx, c, a.verb, "containers", []string{"CONTAINER", "STATE", "IMAGE"}, targets, width, height)
	do := map[string]func(context.Context, string) error{
		"start": c.Start, "stop": c.Stop, "restart": c.Restart, "pause": c.Pause, "kill": c.Kill, "remove": c.Remove,
	}[a.verb]
	v.do = func(ctx context.Context, t bulkTarget) error { return do(ctx, t.id) }
	v.doneStatus = a.done
	v.about = map[string]string{
		"start":   "Stopped containers start and paused ones resume.",
		"stop":    "Each container gets its stop signal, then SIGKILL after its timeout.",
		"restart": "Paused containers are resumed first.",
		"pause":   "Processes are frozen until started again with S.",
		"kill":    "SIGKILL ends each container at once, without a clean shutdown.",
		"remove":  "Running containers are killed first. Their anonymous volumes are kept.",
	}[a.verb]
	return v
}

// bulkImages removes the marked tags one at a time, in list order. An image
// whose tags are all marked goes with its last one; tags is each image's tag
// count, which tells which removal that is.
func bulkImages(ctx context.Context, c dockerClient, rows []row, tags map[string]int, sizes map[string]int64, width, height int) *bulkView {
	left := maps.Clone(tags)
	targets := make([]bulkTarget, 0, len(rows))
	for _, r := range rows {
		removal := *r.image
		if removal.Reference != removal.ID {
			removal.UntagOnly = left[removal.ID] > 1
			left[removal.ID]--
		}
		targets = append(targets, bulkTarget{key: r.key, image: removal, cells: []string{removal.Reference, render.ShortID(removal.ID), render.Size(sizes[removal.ID])}})
	}
	v := newBulkView(ctx, c, "remove", "images", []string{"IMAGE", "ID", "SIZE"}, targets, width, height)
	v.workers, v.doneStatus = 1, "removed"
	v.do = func(ctx context.Context, t bulkTarget) error { return c.RemoveImage(ctx, t.image) }
	v.about = "Tags go one at a time and an image goes with its last tag. Images a container uses are kept."
	return v
}

// bulkResources removes the marked volumes or networks.
func bulkResources(ctx context.Context, c dockerClient, kind docker.PruneKind, targets []bulkTarget, width, height int) *bulkView {
	header := map[docker.PruneKind]string{docker.PruneVolumes: "VOLUME", docker.PruneNetworks: "NETWORK"}[kind]
	v := newBulkView(ctx, c, "remove", string(kind), []string{header, "DRIVER"}, targets, width, height)
	v.doneStatus = "removed"
	v.do = func(ctx context.Context, t bulkTarget) error {
		return c.PruneOne(ctx, kind, docker.PruneTarget{ID: t.id})
	}
	v.about = map[docker.PruneKind]string{
		docker.PruneVolumes:  "Their data is deleted. A volume a container mounts, even a stopped one, is kept.",
		docker.PruneNetworks: "A network with containers attached is kept, as are bridge, host and none.",
	}[kind]
	return v
}

func (v *bulkView) wait() tea.Cmd {
	return v.waitResults(func(batch []projectResult, done bool) tea.Msg {
		return bulkResultsMsg{view: v, results: batch, done: done}
	})
}

func (v *bulkView) Update(msg tea.Msg) tea.Cmd {
	msg2, ok := msg.(bulkResultsMsg)
	if !ok || msg2.view != v || v.ctx.Err() != nil {
		return nil
	}
	v.applyResults(msg2.results, msg2.done)
	if msg2.done {
		return func() tea.Msg { return refreshMsg{} }
	}
	return v.wait()
}

func (v *bulkView) HandleKey(key string) tea.Cmd {
	if (key == "y" || key == "Y") && v.stage == stagePreview && len(v.targets) > 0 {
		v.start(func(ctx context.Context) <-chan projectResult {
			return runTargets(ctx, v.ctx, slices.Clone(v.targets), v.workers, v.id, v.do, v.doneStatus,
				"the request may have applied, refresh to check", "Finished. Rows that remain stay marked until esc, for another action.")
		})
		return v.wait()
	}
	v.navigate(key)
	return nil
}

func (v *bulkView) View() string {
	title := fmt.Sprintf("%s %d %s", v.verb, len(v.targets), v.noun)
	note := v.note
	switch v.stage {
	case stagePreview:
		note = v.about
	case stageRunning:
		note = fmt.Sprintf("Working, up to %d at a time…", v.workers)
		if v.workers == 1 {
			note = "Working, one at a time…"
		}
	case stageCancelling:
		note = "Cancelling remaining work; waiting for in-flight requests…"
	}
	return v.frame(title, note, v.view)
}

func (v *bulkView) Status() string {
	counts := v.counts()
	return fmt.Sprintf("%s · %d %s · %d failed · %d unknown · %d cancelled", v.stage, counts[v.doneStatus], v.doneStatus, counts["failed"], counts["unknown"], counts["cancelled"])
}

func (v *bulkView) Footer() string {
	if v.busy() {
		return hints("esc", "cancel remaining", "↑↓/pgup/pgdn", "results")
	}
	if v.stage == stagePreview && len(v.targets) > 0 {
		return hints("y", fmt.Sprintf("%s %d", v.verb, len(v.targets)), "esc", "back", "↑↓/pgup/pgdn", "targets")
	}
	return hints("esc", "back", "↑↓/pgup/pgdn", "results")
}

func (v *bulkView) handleKey(a *App, msg tea.KeyPressMsg) tea.Cmd {
	if cancelKey(msg.String()) {
		if dismiss(v) {
			a.bulk = nil
		}
		return nil
	}
	return v.HandleKey(msg.String())
}

// marks is what the list tabs that take marks share.
type marks interface {
	toggleMark()
	markShown()
	clearMarks()
	markCount() int
	markedRows() []row
}

// markTab returns the active tab when it takes marks: Containers, Images,
// Volumes and Networks. Projects and Stats use space to expand rows.
func (a *App) markTab() (marks, bool) {
	switch t := a.tabs[a.active].(type) {
	case *ContainersView, *ImagesView, *VolumesView, *NetworksView:
		return t.(marks), true
	}
	return nil, false
}

// bulkKey handles marking keys and, while rows are marked, the actions that
// apply to all of them. It reports whether it handled key.
func (a *App) bulkKey(key string) (tea.Cmd, bool) {
	m, ok := a.markTab()
	if !ok {
		return nil, false
	}
	switch key {
	case "space":
		m.toggleMark()
		return nil, true
	case "ctrl+a":
		m.markShown()
		return nil, true
	case "esc":
		if m.markCount() == 0 {
			return nil, false
		}
		m.clearMarks()
		return nil, true
	}
	rows := m.markedRows()
	w, h := a.width, a.bodyHeight()
	switch t := a.tabs[a.active].(type) {
	case *ContainersView:
		if _, ok := bulkVerbs[key]; ok && len(rows) > 0 {
			a.bulk = bulkContainers(a.ctx, a.client, key, rows, t.items, w, h)
			return nil, true
		}
	case *ImagesView:
		if key == "x" && len(rows) > 0 {
			tags, sizes := map[string]int{}, map[string]int64{}
			for _, img := range t.items {
				tags[img.ID], sizes[img.ID] = len(img.RepoTags), img.Size
			}
			a.bulk = bulkImages(a.ctx, a.client, rows, tags, sizes, w, h)
			return nil, true
		}
	case *VolumesView:
		if key == "D" {
			if len(rows) == 0 {
				rows = t.selectedRows()
			}
			drivers := map[string]string{}
			for _, vol := range t.items {
				drivers[vol.Name] = vol.Driver
			}
			targets := make([]bulkTarget, 0, len(rows))
			for _, r := range rows {
				targets = append(targets, bulkTarget{key: r.key, id: r.key, cells: []string{r.key, drivers[r.key]}})
			}
			if len(targets) > 0 {
				a.bulk = bulkResources(a.ctx, a.client, docker.PruneVolumes, targets, w, h)
			}
			return nil, true
		}
	case *NetworksView:
		if key == "D" {
			if len(rows) == 0 {
				rows = t.selectedRows()
			}
			drivers := map[string]string{}
			for _, n := range t.items {
				drivers[n.ID] = n.Driver
			}
			targets := make([]bulkTarget, 0, len(rows))
			for _, r := range rows {
				targets = append(targets, bulkTarget{key: r.key, id: r.key, cells: []string{r.name, drivers[r.key]}})
			}
			if len(targets) > 0 {
				a.bulk = bulkResources(a.ctx, a.client, docker.PruneNetworks, targets, w, h)
			}
			return nil, true
		}
	}
	return nil, false
}

// bulkHints are the footer's keys while rows are marked on the active tab.
func (a *App) bulkHints() []string {
	m, ok := a.markTab()
	if !ok || m.markCount() == 0 {
		return nil
	}
	keys := []string{render.Accent.Render(fmt.Sprintf("%d marked", m.markCount())), ""}
	switch a.tabs[a.active].(type) {
	case *ContainersView:
		keys = append(keys, "S/x/R", "start/stop/restart", "P/K/D", "pause/kill/remove")
	case *ImagesView:
		keys = append(keys, "x", "remove")
	default:
		keys = append(keys, "D", "remove")
	}
	return append(keys, "esc", "clear", "space", "mark", "ctrl+a", "all", "?", "help", "q", "quit")
}
