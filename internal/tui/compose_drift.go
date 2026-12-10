package tui

import (
	"context"
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/compose"
	"github.com/spar/dpad/internal/config"
	"github.com/spar/dpad/internal/debuglog"
	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
)

// driftWorkers bounds the Compose CLI runs in flight; each check is two.
const driftWorkers = 4

// composeDrift holds, per project, the configuration hash Compose computes
// for each service from the files as they are now. A container whose
// config-hash label differs is out of date: the next `up -d` recreates it.
//
// Checks start once the Projects tab has been shown, then rerun when a
// project's containers or labels change, on ctrl+r and after a Compose edit is
// saved in dpad. Edits made elsewhere show after ctrl+r; there is no timer.
type composeDrift struct {
	enabled bool
	results map[string]driftResult
	running map[string]bool
	slots   chan struct{}
	hashes  func(context.Context, []string, compose.Project, compose.Lookup) (map[string]string, error)
}

type driftResult struct {
	key    string // driftKey of the containers the check ran for
	hashes map[string]string
	err    error
}

type composeDriftMsg struct {
	project, key string
	hashes       map[string]string
	err          error
}

func newComposeDrift() *composeDrift {
	return &composeDrift{results: map[string]driftResult{}, running: map[string]bool{}, slots: make(chan struct{}, driftWorkers), hashes: compose.ConfigHashes}
}

func (d *composeDrift) drifted(c container.Summary) bool {
	if d == nil {
		return false
	}
	r, ok := d.results[hostQualified(c, c.Labels[composeProjectLabel])]
	return ok && r.err == nil && compose.Drifted(c, r.hashes)
}

// marker is drawn after a service's name when the Compose file changed it.
func (d *composeDrift) marker(c container.Summary) string {
	if d.drifted(c) {
		return " " + render.Warn.Render("≠")
	}
	return ""
}

// services lists the project's services whose containers are out of date.
func (d *composeDrift) services(cs []container.Summary) []string {
	var out []string
	for _, c := range cs {
		if d.drifted(c) {
			out = append(out, c.Labels[composeServiceLabel])
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// driftKey changes whenever a check could give another answer without the
// files changing: containers recreated, added or removed, or other files used.
func driftKey(cs []container.Summary) string {
	parts := make([]string, 0, len(cs))
	for _, c := range cs {
		parts = append(parts, c.ID+"="+c.Labels[compose.ConfigHashLabel]+"@"+c.Labels[docker.ComposeWorkingDirLabel]+"|"+c.Labels[docker.ComposeConfigLabel])
	}
	slices.Sort(parts)
	return strings.Join(parts, "\n")
}

// checkDrift starts a check for each project whose containers changed since
// its last check, or for every project (or only the one named) when forced.
func (a *App) checkDrift(items []container.Summary, force bool, only string) tea.Cmd {
	d := a.drift
	if d == nil || !d.enabled {
		return nil
	}
	// Projects are keyed by name, with the host in front when there are
	// several, since two hosts may run projects of the same name.
	byProject := map[string][]container.Summary{}
	for _, c := range items {
		if name := c.Labels[composeProjectLabel]; name != "" {
			if key := hostQualified(c, name); only == "" || key == only {
				byProject[key] = append(byProject[key], c)
			}
		}
	}
	for name := range d.results {
		if only == "" && byProject[name] == nil && !d.running[name] {
			delete(d.results, name)
		}
	}
	var cmds []tea.Cmd
	for _, name := range slices.Sorted(maps.Keys(byProject)) {
		cs := byProject[name]
		key := driftKey(cs)
		if d.running[name] || !force && d.results[name].key == key {
			continue
		}
		d.running[name] = true
		cmds = append(cmds, a.driftCheck(name, key, cs))
	}
	return tea.Batch(cmds...)
}

func (a *App) driftCheck(project, key string, cs []container.Summary) tea.Cmd {
	d, ctx, cfg := a.drift, a.ctx, a.composeProjects
	name := cs[0].Labels[composeProjectLabel]
	client, err := a.clientFor(cs[0].ID)
	if err != nil {
		return func() tea.Msg { return composeDriftMsg{project: project, key: key, err: err} }
	}
	return func() tea.Msg {
		select {
		case d.slots <- struct{}{}:
		case <-ctx.Done():
			return composeDriftMsg{project: project, key: key, err: ctx.Err()}
		}
		defer func() { <-d.slots }()
		p := compose.Discover(cs, name)[0]
		addConfigEnv(&p, cfg)
		hashes, err := d.hashes(ctx, client.CLIEnvironment(), p, containerEnvLookup(ctx, client, cs))
		if err != nil {
			debuglog.Info("compose drift not checked", "project", name, "err", err)
		}
		return composeDriftMsg{project: project, key: key, hashes: hashes, err: err}
	}
}

// addConfigEnv adds the variables config.yaml sets for the project.
func addConfigEnv(p *compose.Project, projectConfig map[string]config.ComposeProject) {
	values := projectConfig[p.Name].Env
	for _, name := range slices.Sorted(maps.Keys(values)) {
		p.Env = append(p.Env, name+"="+values[name])
		p.EnvSources = append(p.EnvSources, name+"="+values[name]+" from config.yaml")
	}
}

func (a *App) updateDrift(msg tea.Msg) tea.Cmd {
	if a.drift == nil {
		return nil
	}
	switch msg := msg.(type) {
	case composeDriftMsg:
		delete(a.drift.running, msg.project)
		a.drift.results[msg.project] = driftResult{key: msg.key, hashes: msg.hashes, err: msg.err}
		// The containers may have changed while Compose was running.
		return a.checkDrift(a.containers().items, false, msg.project)
	case containersMsg:
		if msg.err == nil {
			return a.checkDrift(msg.items, false, "")
		}
	}
	return nil
}

// enableDrift starts drift checks the first time the Projects tab is shown,
// so dpad runs no Compose commands for people who never open it.
func (a *App) enableDrift() tea.Cmd {
	if a.drift == nil || a.drift.enabled {
		return nil
	}
	a.drift.enabled = true
	return a.checkDrift(a.containers().items, false, "")
}

// driftedServices lists the out-of-date services of each project of host,
// which is empty unless there are several.
func (a *App) driftedServices(host string) map[string][]string {
	out := map[string][]string{}
	for _, t := range a.tabs {
		if v, ok := t.(*ProjectsView); ok {
			for _, p := range v.items {
				if p.host != host {
					continue
				}
				if services := a.drift.services(p.containers); len(services) > 0 {
					out[p.name] = services
				}
			}
		}
	}
	return out
}
