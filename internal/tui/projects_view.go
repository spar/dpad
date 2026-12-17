package tui

import (
	"cmp"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortslice"
	"github.com/spar/dpad/internal/sortx"
)

const (
	composeProjectLabel = docker.ComposeProjectLabel
	composeServiceLabel = docker.ComposeServiceLabel
)

// composeProject is a Compose project, or a Podman pod when pod is set.
type composeProject struct {
	name               string
	host               string // in a multi-host session
	containers         []container.Summary
	running, unhealthy int
	pod                *docker.Pod
	dir                string
	files, envFiles    []string
	created            int64    // the oldest container's creation time
	missing            []string // Compose files gone from this machine
	// sshHost names the SSH host the daemon runs on, where the Compose
	// paths are; local is set when the daemon shares this machine's files.
	sshHost string
	local   bool
}

// key identifies the project's header row; a pod may share a project's name.
func (p composeProject) key() string {
	name := p.qualified()
	if p.pod != nil {
		return "pod:" + name
	}
	return "project:" + name
}

// qualified is the name with its host in front in a multi-host session.
func (p composeProject) qualified() string {
	if p.host != "" {
		return p.host + "/" + p.name
	}
	return p.name
}

// members counts the containers, leaving out a pod's infra container.
func (p composeProject) members() int {
	if p.pod != nil && p.pod.InfraID != "" && slices.ContainsFunc(p.containers, func(c container.Summary) bool { return c.ID == p.pod.InfraID }) {
		return len(p.containers) - 1
	}
	return len(p.containers)
}

func (p composeProject) state() string {
	if p.pod != nil {
		return strings.ToLower(p.pod.Status)
	}
	if p.running == len(p.containers) {
		return "running"
	}
	if p.running == 0 {
		return "inactive"
	}
	return "partial"
}

// ProjectsView shares the Containers tab's live snapshot and event subscription.
type ProjectsView struct {
	list[composeProject]
	collapsed map[string]bool
	snapshot  []projectContainerSnapshot
	// sshHost names the SSH host the daemon runs on; Compose paths are there.
	sshHost string
	// localFiles is set when the daemon shares this machine's files, so a
	// missing Compose file can be reported.
	localFiles bool
	home       string
	updates    *imageUpdates
	drift      *composeDrift
	// hosts is set in a multi-host session, which adds a HOST column.
	hosts *multiClient
}

type projectContainerSnapshot struct {
	id, name, project, service, image, status, host string
	// pod is set for a pod's container, so a change to the pod redraws it.
	pod    *docker.Pod
	state  container.ContainerState
	health container.HealthStatus
}

func NewProjectsView() *ProjectsView {
	v := &ProjectsView{collapsed: make(map[string]bool)}
	v.list = list[composeProject]{
		columns: []render.Column{{Header: "PROJECT / SERVICE", Max: 35, Min: 16}, {Header: "CONTAINER", Max: 35, Min: 16}, {Header: "STATE"}, {Header: "HEALTH"}, {Header: "RUNNING"}},
		keys:    []sortx.Key{sortx.Name, sortx.Status},
		sortCol: map[sortx.Key]int{sortx.Name: 0, sortx.Status: 2},
		key:     sortx.Name,
		match: func(p composeProject, filter string) bool {
			if matches(filter, p.name, p.host) {
				return true
			}
			for _, c := range p.containers {
				if matches(filter, c.Labels[composeServiceLabel], docker.ContainerName(c.Names), c.ID, c.Image, string(c.State)) {
					return true
				}
			}
			return false
		},
		sort: func(items []composeProject, key sortx.Key, reverse bool) {
			sortslice.Func(items, func(a, b composeProject) int {
				order := 0
				if key == sortx.Status {
					order = cmp.Compare(a.state(), b.state())
				}
				order = cmp.Or(order, cmp.Compare(a.name, b.name), cmp.Compare(a.key(), b.key()))
				if reverse {
					return -order
				}
				return order
			})
		},
		rows:      v.projectRows,
		loading:   "loading…",
		empty:     "No Compose projects running",
		emptyHint: "run  docker compose up -d  in a project folder and it shows here",
	}
	return v
}

// showHosts adds the HOST column of a multi-host session.
func (v *ProjectsView) showHosts(m *multiClient) {
	v.hosts = m
	v.columns = v.hosts.withHostColumn(v.columns, 1)
	v.sortCol = shiftSortCols(v.sortCol, 1)
}

func (v *ProjectsView) projectRows(p composeProject) []row {
	rows := v.groupRows(p)
	if v.hosts != nil {
		for i := range rows {
			host := ""
			if i == 0 {
				host = v.hosts.hostCell(p.host)
			}
			rows[i].cells = slices.Insert(rows[i].cells, 1, host)
		}
	}
	return rows
}

func (v *ProjectsView) groupRows(p composeProject) []row {
	marker := "▾ "
	if v.collapsed[p.key()] {
		marker = "▸ "
	}
	if p.pod != nil {
		return v.podRows(p, marker)
	}
	health := ""
	if p.unhealthy > 0 {
		health = render.Error.Render(fmt.Sprintf("%d unhealthy", p.unhealthy))
	}
	name := render.Bold.Render(marker + p.name)
	if n := v.updates.count(p.containers); n > 0 {
		name += " " + render.Accent.Render(fmt.Sprintf("↑%d", n))
	}
	if n := len(v.drift.services(p.containers)); n > 0 {
		name += " " + render.Warn.Render(fmt.Sprintf("≠%d", n))
	}
	rows := []row{{key: p.key(), cells: []string{
		name, fmt.Sprintf("%d containers", len(p.containers)),
		p.state(), health, fmt.Sprintf("%d/%d", p.running, len(p.containers)),
	}}}
	if v.collapsed[p.key()] {
		return rows
	}
	for _, c := range p.containers {
		name := docker.ContainerName(c.Names)
		service := c.Labels[composeServiceLabel]
		if service == "" {
			service = "(no service)"
		}
		health := ""
		if c.Health != nil {
			health = render.HealthBadge(string(c.Health.Status))
		}
		rows = append(rows, row{key: c.ID, id: c.ID, name: name, cells: []string{
			"  " + render.ImageIcon(c.Image) + service + v.updates.marker(c) + v.drift.marker(c), name, render.StateStyle(string(c.State), render.ExitCode(c.Status)).Render(string(c.State)), health, "",
		}})
	}
	return rows
}

// podRows draws a Podman pod like a project: its containers take the
// service column's place by image, and the infra container is dimmed.
func (v *ProjectsView) podRows(p composeProject, marker string) []row {
	health := ""
	if p.unhealthy > 0 {
		health = render.Error.Render(fmt.Sprintf("%d unhealthy", p.unhealthy))
	}
	name := render.Bold.Render(marker+p.name) + render.Dim.Render(" pod")
	if n := v.updates.count(p.containers); n > 0 {
		name += " " + render.Accent.Render(fmt.Sprintf("↑%d", n))
	}
	rows := []row{{key: p.key(), cells: []string{
		name, plural(p.members(), "container"), p.state(), health, fmt.Sprintf("%d/%d", p.running, p.members()),
	}}}
	if v.collapsed[p.key()] {
		return rows
	}
	for _, c := range p.containers {
		name := docker.ContainerName(c.Names)
		if c.ID == p.pod.InfraID {
			rows = append(rows, row{key: c.ID, id: c.ID, name: name, cells: []string{
				render.Dim.Render("  infra"), render.Dim.Render(name), render.Dim.Render(string(c.State)), "", "",
			}})
			continue
		}
		health := ""
		if c.Health != nil {
			health = render.HealthBadge(string(c.Health.Status))
		}
		rows = append(rows, row{key: c.ID, id: c.ID, name: name, cells: []string{
			"  " + render.ImageIcon(c.Image) + imageName(c.Image) + v.updates.marker(c), name, render.StateStyle(string(c.State), render.ExitCode(c.Status)).Render(string(c.State)), health, "",
		}})
	}
	return rows
}

// imageName is an image reference without its registry, path or tag, as
// "nginx" for docker.io/library/nginx:alpine.
func imageName(ref string) string {
	ref, _, _ = strings.Cut(ref, "@")
	name := path.Base(ref)
	if i := strings.LastIndex(name, ":"); i > 0 {
		name = name[:i]
	}
	return name
}

func (v *ProjectsView) Title() string  { return "Projects" }
func (v *ProjectsView) Init() tea.Cmd  { return nil }
func (v *ProjectsView) Focus() tea.Cmd { return nil }

func (v *ProjectsView) Update(msg tea.Msg) tea.Cmd {
	switch msg.(type) {
	case imageUpdatesMsg, composeDriftMsg:
		v.rowCache = nil
	}
	if msg, ok := msg.(containersMsg); ok {
		if msg.err != nil {
			v.err, v.loaded = msg.err, true
			return nil
		}
		podOf := podsByContainer(msg.items, msg.pods)
		if msg.pods != nil {
			v.empty = "No Compose projects or pods running"
			v.emptyHint = "run  docker compose up -d  or  podman pod create  and it shows here"
		}
		snapshot := make([]projectContainerSnapshot, 0, len(msg.items))
		for _, c := range msg.items {
			project, pod := c.Labels[composeProjectLabel], podOf[c.ID]
			if project == "" && pod == nil {
				continue
			}
			health := container.HealthStatus("")
			if c.Health != nil {
				health = c.Health.Status
			}
			snapshot = append(snapshot, projectContainerSnapshot{c.ID, docker.ContainerName(c.Names), project, c.Labels[composeServiceLabel], c.Image, c.Status, hostName(c), pod, c.State, health})
		}
		if v.loaded && slices.EqualFunc(snapshot, v.snapshot, sameProjectContainer) {
			v.err = nil
			return nil
		}
		v.snapshot = snapshot
		projects := make(map[string]*composeProject)
		for _, c := range msg.items {
			key := groupKey(c, podOf)
			if key == "" {
				continue
			}
			name := c.Labels[composeProjectLabel]
			p := projects[key]
			sshHost, local := v.where(hostName(c))
			if pod := podOf[c.ID]; pod != nil && p == nil {
				p = &composeProject{name: pod.Name, host: hostName(c), pod: pod, created: pod.Created.Unix(), sshHost: sshHost, local: local}
				projects[key] = p
			}
			if p == nil {
				p = &composeProject{name: name, host: hostName(c), dir: c.Labels[docker.ComposeWorkingDirLabel], created: c.Created,
					files: splitLabel(c.Labels[docker.ComposeConfigLabel]), envFiles: splitLabel(c.Labels[composeProjectLabel+".environment_file"]),
					sshHost: sshHost, local: local}
				for _, f := range p.files {
					if local {
						if _, err := os.Stat(f); err != nil {
							p.missing = append(p.missing, f)
						}
					}
				}
				projects[key] = p
			}
			if c.Created < p.created {
				p.created = c.Created
			}
			p.containers = append(p.containers, c)
			if p.pod != nil && c.ID == p.pod.InfraID {
				continue
			}
			if c.State == container.StateRunning {
				p.running++
			}
			if c.Health != nil && c.Health.Status == container.Unhealthy {
				p.unhealthy++
			}
		}
		items := make([]composeProject, 0, len(projects))
		for _, p := range projects {
			infra := ""
			if p.pod != nil {
				infra = p.pod.InfraID
			}
			sortslice.Func(p.containers, func(a, b container.Summary) int {
				// A pod's infra container goes last.
				return cmp.Or(cmp.Compare(boolInt(a.ID == infra), boolInt(b.ID == infra)), cmp.Compare(a.Labels[composeServiceLabel], b.Labels[composeServiceLabel]), cmp.Compare(docker.ContainerName(a.Names), docker.ContainerName(b.Names)), cmp.Compare(a.ID, b.ID))
			})
			items = append(items, *p)
		}
		for key := range v.collapsed {
			if projects[key] == nil {
				delete(v.collapsed, key)
			}
		}
		v.setItems(items, msg.err)
	}
	return nil
}

func sameProjectContainer(a, b projectContainerSnapshot) bool {
	if (a.pod == nil) != (b.pod == nil) || a.pod != nil && (a.pod.ID != b.pod.ID || a.pod.Name != b.pod.Name || a.pod.Status != b.pod.Status || a.pod.InfraID != b.pod.InfraID) {
		return false
	}
	a.pod, b.pod = nil, nil
	return a == b
}

// podsByContainer maps each pod member's ID to its pod. Pods podman-compose
// made are left out, as their containers are in the Compose project.
func podsByContainer(items []container.Summary, pods []docker.Pod) map[string]*docker.Pod {
	if len(pods) == 0 {
		return nil
	}
	compose := make(map[string]bool)
	for _, c := range items {
		if c.Labels[composeProjectLabel] != "" {
			compose[c.ID] = true
		}
	}
	podOf := make(map[string]*docker.Pod)
	for i := range pods {
		if slices.ContainsFunc(pods[i].Containers, func(m docker.PodContainer) bool { return compose[m.ID] }) {
			continue
		}
		for _, m := range pods[i].Containers {
			podOf[m.ID] = &pods[i]
		}
	}
	return podOf
}

// groupKey is the key of the project or pod a container is listed under, or
// "" for one in neither.
func groupKey(c container.Summary, podOf map[string]*docker.Pod) string {
	if name := c.Labels[composeProjectLabel]; name != "" {
		return "project:" + hostQualified(c, name)
	}
	if pod := podOf[c.ID]; pod != nil {
		return "pod:" + hostQualified(c, pod.Name)
	}
	return ""
}

// where says where a host's Compose files are: on an SSH host, or on this
// machine when local is set.
func (v *ProjectsView) where(host string) (sshHost string, local bool) {
	if v.hosts == nil || host == "" {
		return v.sshHost, v.localFiles
	}
	h := v.hosts.byName(host)
	if h == nil || h.client() == nil {
		return "", false
	}
	return daemonHost(h.client().CLIEnvironment())
}

func (v *ProjectsView) selectedProject() *composeProject {
	rows, keys := v.visible()
	if len(rows) == 0 {
		return nil
	}
	key := rows[v.cur.index(keys)].key
	for i := range v.items {
		if key == v.items[i].key() {
			return &v.items[i]
		}
	}
	return nil
}

// cursorProject is the project of the highlighted row, a header or a container.
func (v *ProjectsView) cursorProject() *composeProject {
	if !v.loaded || v.err != nil {
		return nil
	}
	rows, keys := v.visible()
	if len(rows) == 0 {
		return nil
	}
	key := rows[v.cur.index(keys)].key
	for i, p := range v.items {
		if key == p.key() || slices.ContainsFunc(p.containers, func(c container.Summary) bool { return c.ID == key }) {
			return &v.items[i]
		}
	}
	return nil
}

// infoLines is the height of the strip under the list.
const infoLines = 3

func (v *ProjectsView) SetSize(width, height int) {
	v.list.SetSize(width, height)
	v.page = max(height-2-infoLines, 1)
}

// View adds a strip under the list that says where the highlighted project's
// Compose files are, since nothing else in the list does.
func (v *ProjectsView) View() string {
	p := v.cursorProject()
	if p == nil || v.height < 4*infoLines {
		return v.list.View()
	}
	body := v.view(v.height - infoLines)
	if pad := v.height - infoLines - lipgloss.Height(body); pad > 0 {
		body += strings.Repeat("\n", pad)
	}
	return body + "\n" + v.infoStrip(*p)
}

func (v *ProjectsView) infoStrip(p composeProject) string {
	title := render.Header.Render(" " + p.qualified() + " ")
	rule := render.Dim.Render("──") + title + render.Dim.Render(strings.Repeat("─", max(v.width-2-lipgloss.Width(title), 0)))
	label := func(s string) string { return render.Bold.Render(fmt.Sprintf(" %-5s ", s)) }
	if p.pod != nil {
		facts := []string{"Podman pod " + p.pod.Status, "id " + render.ShortID(p.pod.ID)}
		if !p.pod.Created.IsZero() {
			facts = append(facts, "created "+render.Ago(p.pod.Created.Unix()))
		}
		pod := label("pod") + strings.Join(facts, render.Dim.Render(" · "))
		note := label("note") + render.Dim.Render("S/x/R start, stop or restart the whole pod, infra container included")
		return strings.Join([]string{rule, ansi.Truncate(pod, v.width, "…"), ansi.Truncate(note, v.width, "…")}, "\n")
	}

	file := label("file") + render.Dim.Render("unknown: the containers have no Compose file labels")
	for i, f := range p.files {
		name, style := v.showPath(p, f), render.Dim
		if i == 0 {
			file, style = label("file"), lipgloss.NewStyle()
		} else {
			name = path.Base(filepath.ToSlash(f))
			file += render.Dim.Render(" + ")
		}
		if slices.Contains(p.missing, f) {
			style = render.Warn
		}
		file += style.Render(name)
	}
	if len(p.missing) > 0 {
		file += render.Warn.Render("  ✗ not found")
	}
	drifted := v.drift.services(p.containers)
	if len(drifted) > 0 && p.sshHost != "" {
		file += render.Warn.Render("  ≠ file changed: " + strings.Join(drifted, ", "))
	}

	facts := []string{}
	if len(p.envFiles) > 0 {
		names := make([]string, len(p.envFiles))
		for i, f := range p.envFiles {
			names[i] = path.Base(filepath.ToSlash(f))
		}
		facts = append(facts, "env "+strings.Join(names, ", "))
	}
	if p.created > 0 {
		facts = append(facts, "created "+render.Ago(p.created))
	}
	where := label("dir") + v.showPath(p, p.dir)
	if p.sshHost != "" {
		where = label("host") + render.Accent.Render(p.sshHost) + render.Dim.Render(" (paths are on this host)")
	}
	if len(drifted) > 0 && p.sshHost == "" {
		// The directory is usually the file's, so the line can say this instead.
		where = label("drift") + render.Warn.Render("≠ "+strings.Join(drifted, ", ")) + render.Dim.Render(" changed in the file; u recreates")
	}
	if len(p.missing) > 0 {
		where = label("note") + render.Dim.Render("files are gone; ") + render.Bold.Render("D") + render.Dim.Render(" down still works by project name")
		facts = facts[len(facts)-min(len(facts), 1):]
	}
	if len(facts) > 0 {
		where += render.Dim.Render(" · " + strings.Join(facts, " · "))
	}
	return strings.Join([]string{rule, ansi.Truncate(file, v.width, "…"), ansi.Truncate(where, v.width, "…")}, "\n")
}

// showPath shortens the home folder to ~ for paths on this machine.
func (v *ProjectsView) showPath(project composeProject, p string) string {
	if project.local && v.home != "" && (p == v.home || strings.HasPrefix(p, v.home+string(filepath.Separator))) {
		return "~" + strings.TrimPrefix(p, v.home)
	}
	return p
}

func splitLabel(raw string) []string {
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}

func (v *ProjectsView) HandleKey(key string) tea.Cmd {
	if key == "space" {
		if p := v.selectedProject(); p != nil {
			v.collapsed[p.key()] = !v.collapsed[p.key()]
			v.cur.key = p.key()
			v.rowCache = nil
		}
		return nil
	}
	return v.list.HandleKey(key)
}

func (v *ProjectsView) Status() string {
	containers, running, pods := 0, 0, 0
	for _, p := range v.items {
		containers += p.members()
		running += p.running
		if p.pod != nil {
			pods++
		}
	}
	groups := plural(len(v.items), "project")
	if pods > 0 {
		groups = plural(len(v.items)-pods, "project") + " · " + plural(pods, "pod")
	}
	return fmt.Sprintf("%s · %d containers · %d running · %s", groups, containers, running, sortLabel(v.key, v.reverse))
}

func (v *ProjectsView) Help() []action {
	return append(v.list.Help(),
		keyAction("space", "expand/collapse selected project"),
		keyAction("enter", "follow selected project's or container's logs"),
		action{"e on project", "edit a Compose file in your editor (set in o), check it, then save and update", []command{{"e", "edit the selected project's Compose file in your editor"}}},
		action{"S/x/R/D on project", "preview start/stop/restart of its containers, or D docker compose down", []command{
			{"S", "start the selected project's containers (preview first)"},
			{"x", "stop the selected project's containers (preview first)"},
			{"R", "restart the selected project's containers (preview first)"},
			{"D", "docker compose down the selected project (preview first)"},
		}},
		action{"u / U", "update the selected / all projects: docker compose pull, then up -d", []command{
			{"u", "update the selected project: docker compose pull, then up -d"},
			{"U", "update all projects: docker compose pull, then up -d"},
		}},
		keyAction("N", "check registries for newer images now, without pulling; ↑ marks them"),
		action{keys: "≠", help: "the Compose file changed since the service was created; u recreates it, ctrl+r rechecks"},
		action{keys: "pod", help: "Podman pods are listed with projects; enter and S/x/R act on the whole pod"})
}
