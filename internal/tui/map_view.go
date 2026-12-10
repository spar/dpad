package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/config"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/topology"
)

// mapView is the M screen: how domains reach containers through reverse
// proxies, and which networks join which containers.
type mapView struct {
	app           *App
	width, height int
	m             *topology.Map
	err           error
	gen           uint64
	loadedAt      time.Time
	mode          int
	cursor        int    // index into the current view's selectable rows
	selected      string // container under the cursor, kept across views
	top           int
	netCol        int // selected network in the networks view
	trace         bool
	cache         mapCache
}

// The Map's views, in tab order.
const (
	mapGraph = iota
	mapRoutes
	mapNetworks
)

var mapModes = []string{"graph", "routes", "networks"}

// mapBody is one view drawn: its lines, the lines a cursor can rest on
// and the container each names, and a panel pinned under the lines.
type mapBody struct {
	lines []string
	sels  []mapSel
	panel []string
	note  string // shown after the view's name in the status line
	graph bool   // the full graph, which t can trace
}

type mapSel struct {
	line int
	name string
}

type mapCache struct {
	key  string
	body mapBody
}

type mapLoadedMsg struct {
	gen uint64
	m   topology.Map
	err error
}

// mapLoadTimeout bounds one Map load; each proxy command has its own,
// shorter limit.
const mapLoadTimeout = 60 * time.Second

func (a *App) openMapView() tea.Cmd {
	a.mapView = &mapView{app: a}
	a.mapView.SetSize(a.width, a.bodyHeight())
	return a.mapView.load()
}

func (v *mapView) load() tea.Cmd {
	v.gen++
	gen, a := v.gen, v.app
	readProxy := a.proxyConfig
	var host topology.Host
	if info := a.system.info; info != nil {
		i := info.Info
		host = topology.Host{Name: i.Name, OS: i.OperatingSystem, Docker: i.ServerVersion, CPUs: i.NCPU, Memory: i.MemTotal}
	}
	// With several hosts the Map draws the one H picked.
	c := a.focusedClient()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(a.ctx, mapLoadTimeout)
		defer cancel()
		m, err := topology.Gather(ctx, c, host, topology.Options{ReadProxyConfig: readProxy})
		return mapLoadedMsg{gen: gen, m: m, err: err}
	}
}

func (v *mapView) SetSize(width, height int) { v.width, v.height = width, height }

func (v *mapView) Update(msg tea.Msg) tea.Cmd {
	if msg, ok := msg.(mapLoadedMsg); ok && msg.gen == v.gen {
		v.err = msg.err
		if msg.err == nil {
			v.m, v.loadedAt = &msg.m, time.Now()
			v.cache = mapCache{}
			v.netCol = min(v.netCol, max(len(msg.m.Networks)-1, 0))
			v.follow()
		}
	}
	return nil
}

func (v *mapView) handleKey(a *App, msg tea.KeyPressMsg) tea.Cmd {
	switch key := msg.String(); key {
	case "esc", "q", "M":
		a.mapView = nil
		a.layout()
	case "r", "ctrl+r":
		return v.load()
	case "?":
		a.help = true
	case ":", "ctrl+p":
		return a.openPalette()
	case "tab", "shift+tab":
		step := 1
		if key == "shift+tab" {
			step = len(mapModes) - 1
		}
		v.mode = (v.mode + step) % len(mapModes)
		v.follow()
	case "up", "k":
		v.move(-1)
	case "down", "j":
		v.move(1)
	case "pgup", "ctrl+u":
		v.move(-max(v.bodyRows()-1, 1))
	case "pgdown", "ctrl+d", "space":
		v.move(max(v.bodyRows()-1, 1))
	case "g", "home":
		v.move(-len(v.body().sels))
	case "G", "end":
		v.move(len(v.body().sels))
	case "left", "h", "right", "l":
		if v.mode == mapNetworks && v.m != nil && len(v.m.Networks) > 0 {
			step := 1
			if key == "left" || key == "h" {
				step = len(v.m.Networks) - 1
			}
			v.netCol = (v.netCol + step) % len(v.m.Networks)
		}
	case "t":
		if v.mode == mapGraph && v.body().graph {
			v.trace = !v.trace
		}
	case "enter", "d":
		if v.m == nil || v.selected == "" {
			return nil
		}
		if c, ok := v.m.Container(v.selected); ok {
			var cmd tea.Cmd
			a.details, cmd = NewDetailsView(a.ctx, a.client, c.ID, c.Name, a.width, a.bodyHeight())
			return cmd
		}
	}
	return nil
}

// move shifts the cursor by n selectable rows and scrolls to it.
func (v *mapView) move(n int) {
	sels := v.body().sels
	if len(sels) == 0 {
		return
	}
	v.cursor = min(max(v.cursor+n, 0), len(sels)-1)
	v.selected = sels[v.cursor].name
	v.scroll()
}

// follow puts the cursor on the selected container in the current view,
// or on its first row.
func (v *mapView) follow() {
	v.cursor = -1
	sels := v.body().sels
	v.cursor = max(slices.IndexFunc(sels, func(s mapSel) bool { return s.name == v.selected }), 0)
	if len(sels) > 0 {
		v.selected = sels[v.cursor].name
	}
	v.top = 0
	v.scroll()
}

func (v *mapView) scroll() {
	b := v.body()
	if v.cursor < 0 || v.cursor >= len(b.sels) {
		return
	}
	line, rows := b.sels[v.cursor].line, v.bodyRows()
	if line < v.top {
		v.top = line
	}
	if line >= v.top+rows {
		v.top = line - rows + 1
	}
	v.top = max(min(v.top, len(b.lines)-rows), 0)
}

// bodyRows is how many of the view's lines fit under the Map's header and
// over its panel.
func (v *mapView) bodyRows() int {
	return max(v.height-2-len(v.body().panel), 1)
}

func (v *mapView) body() mapBody {
	if v.m == nil {
		return mapBody{}
	}
	key := fmt.Sprintf("%d/%d/%d/%d/%s/%d/%t/%d", v.width, v.mode, v.cursor, v.netCol, v.selected, render.ThemeGeneration(), v.trace, v.gen)
	if v.cache.key == key {
		return v.cache.body
	}
	var b mapBody
	switch v.mode {
	case mapRoutes:
		b = v.routesBody()
	case mapNetworks:
		b = v.networksBody()
	default:
		var ok bool
		if b, ok = v.graphBody(); !ok {
			b = v.focusBody()
		}
	}
	v.cache = mapCache{key: key, body: b}
	return b
}

func (v *mapView) Status() string {
	switch {
	case v.err != nil && v.m == nil:
		return "Map · " + render.Error.Render(oneLine(connectionError(v.err)))
	case v.m == nil:
		return "Map · reading containers, networks and proxy routes…"
	}
	m := v.m
	s := fmt.Sprintf("Map · %d containers · %d projects · %d proxies · %d routes · %d networks",
		len(m.Containers), len(slices.DeleteFunc(m.Projects(), func(p string) bool { return p == "" })), len(m.Proxies), len(m.Routes), len(m.Networks))
	if note := v.body().note; note != "" {
		s += " · " + note
	}
	if v.err != nil {
		s += " · " + render.Error.Render("refresh failed: "+oneLine(connectionError(v.err)))
	}
	return s + " · read " + v.loadedAt.Format("15:04:05")
}

func (v *mapView) Footer() string {
	keys := []string{"esc", "back", "tab", "view", "↑↓", "move", "enter", "details"}
	switch v.mode {
	case mapNetworks:
		keys = append(keys, "←→", "network")
	case mapGraph:
		if v.body().graph {
			keys = append(keys, "t", "trace")
		}
	}
	keys = append(keys, "r", "refresh", "?", "help")
	return fitHints(v.width, keys, []string{"r", "↑↓"}, 1)
}

var mapHelp = []action{
	{"tab / shift+tab", "switch view: graph, routes, networks", []command{{"tab", "next view: graph, routes, networks"}, {"shift+tab", "previous view: graph, routes, networks"}}},
	{keys: "↑↓ / j k, pgup/pgdn, g/G", help: "move between containers"},
	{keys: "←→ / h l", help: "networks: choose the network the panel describes"},
	keyAction("t", "graph: trace the selected container's routes and networks, dimming the rest"),
	{"enter / d", "inspect the selected container", []command{{"enter", "inspect the selected container"}}},
	keyAction("r", "read everything again"),
	{"esc, q, M", "close the Map", []command{{"esc", "close the Map"}}},
	paletteHelp,
	{keys: "", help: "routes come from proxy labels and env, and from proxy config read with read-only commands in running proxy containers; turn that off with Proxy config in o settings"},
	{keys: "", help: "dp graph writes the same map as a web page, or as Mermaid, D2 or DOT"},
}

func (v *mapView) View() string {
	switch {
	case v.m == nil && v.err != nil:
		return render.Error.Render("could not read the map: " + oneLine(connectionError(v.err)))
	case v.m == nil:
		return render.Dim.Render("reading containers, networks and proxy routes…")
	}
	b := v.body()
	var tabs []string
	for i, name := range mapModes {
		if i == v.mode {
			tabs = append(tabs, render.Selected.Render(" "+name+" "))
		} else {
			tabs = append(tabs, render.Dim.Render(" "+name+" "))
		}
	}
	switcher := strings.Join(tabs, " ")
	title := render.Header.Render("Map") + render.Dim.Render(" · "+cmpOr(v.m.Host.Name, "docker host"))
	head := title + strings.Repeat(" ", max(v.width-lipgloss.Width(title)-lipgloss.Width(switcher), 1)) + switcher
	rows := v.bodyRows()
	top := min(v.top, max(len(b.lines)-rows, 0))
	lines := b.lines[top:min(top+rows, len(b.lines))]
	out := make([]string, 0, v.height)
	out = append(out, head, "")
	for _, l := range lines {
		out = append(out, ansi.Truncate(l, v.width, "…"))
	}
	if len(b.panel) > 0 {
		for len(out) < v.height-len(b.panel) {
			out = append(out, "")
		}
		out = append(out, b.panel...)
	}
	return strings.Join(out, "\n")
}

// Colors of the Map's parts, from the theme.
func mapRouteStyle() lipgloss.Style   { return render.Foreground(render.Theme().Tabs.Projects.C()) }
func mapNetStyle() lipgloss.Style     { return render.Foreground(render.Theme().Tabs.Networks.C()) }
func mapProxyStyle() lipgloss.Style   { return render.Accent }
func mapProjectStyle() lipgloss.Style { return render.Header }

// mapDot is a container's state as one glyph in its state color.
func mapDot(c topology.Container) string {
	switch {
	case c.State == "running" && c.Health != "":
		return render.HealthDot(c.Health)
	case c.State == "running":
		return render.StateStyle(c.State, 0).Render("●")
	case c.State == "paused":
		return render.StateStyle(c.State, 0).Render("‖")
	}
	return render.StateStyle(c.State, c.ExitCode).Render("○")
}

func mapStatus(c topology.Container) string {
	switch c.Health {
	case "unhealthy":
		return render.Error.Render(c.Status())
	case "starting":
		return render.Warn.Render(c.Status())
	}
	return render.StateStyle(c.State, c.ExitCode).Render(c.Status())
}

// mapName is how the Map names a container: project/service for Compose.
func mapName(c topology.Container) string {
	if c.Project != "" && c.ShortName() != c.Name {
		return c.Project + "/" + c.ShortName()
	}
	return c.Name
}

func hostPorts(c topology.Container) string {
	var out []string
	for _, p := range c.Ports {
		if p.HostIP != "" {
			out = append(out, p.HostIP+":"+p.Host)
		} else {
			out = append(out, ":"+p.Host)
		}
	}
	return strings.Join(out, " ")
}

// commonNetworks lists the networks two containers share.
func commonNetworks(a, b topology.Container) []string {
	var out []string
	for _, e := range a.Endpoints {
		if slices.ContainsFunc(b.Endpoints, func(f topology.Endpoint) bool { return f.Network == e.Network }) {
			out = append(out, e.Network)
		}
	}
	return out
}

// selectRow draws a selected row in the selection style across the width.
func (v *mapView) selectRow(row string) string {
	plain := ansi.Strip(row)
	return render.Selected.Render(pad(plain, max(v.width, lipgloss.Width(plain))))
}

func (v *mapView) routesBody() mapBody {
	m := v.m
	var b mapBody
	add := func(s string) { b.lines = append(b.lines, s) }
	sel := func(name, row string) {
		if len(b.sels) == v.cursor {
			row = v.selectRow(row)
		}
		b.sels = append(b.sels, mapSel{line: len(b.lines), name: name})
		add(row)
	}
	if len(m.Proxies) == 0 {
		add(render.Dim.Render("No reverse proxy found. The Map reads Caddy, caddy-docker-proxy, Traefik, Nginx Proxy Manager,"))
		add(render.Dim.Render("SWAG, nginx-proxy and nginx containers."))
		add("")
	}
	domainW := 12
	for _, r := range m.Routes {
		domainW = max(domainW, len(r.Domain+r.Path))
	}
	domainW = min(domainW, max(v.width/3, 16))
	const targetW, portW, stateW = 24, 8, 13
	if len(m.Routes) > 0 {
		add(render.Header.Render(pad("   DOMAIN", domainW+6) + pad("CONTAINER", targetW) + pad("PORT", portW) + pad("STATE", stateW) + "NETWORK"))
	}
	for _, p := range m.Proxies {
		pc, _ := m.Container(p.Name)
		var routes []topology.Route
		for _, r := range m.Routes {
			if r.Proxy == p.Name {
				routes = append(routes, r)
			}
		}
		about := []string{pc.Image}
		if ports := hostPorts(pc); ports != "" {
			about = append(about, ports)
		}
		switch {
		case p.Source != "":
			about = append(about, string(p.Kind)+", routes from "+p.Source)
		case pc.State != "running":
			about = append(about, string(p.Kind)+", not running")
		default:
			about = append(about, string(p.Kind)+", no routes read")
		}
		sel(p.Name, mapDot(pc)+" "+mapProxyStyle().Render(p.Name)+"  "+render.Dim.Render(strings.Join(about, " · ")))
		// One row per container and port, with every domain that reaches it.
		type group struct {
			r       topology.Route
			domains []string
		}
		var groups []*group
		for _, r := range routes {
			i := slices.IndexFunc(groups, func(g *group) bool {
				return g.r.Target == r.Target && g.r.Port == r.Port && (r.Target != "" || g.r.Upstream == r.Upstream)
			})
			if i < 0 {
				groups = append(groups, &group{r: r})
				i = len(groups) - 1
			}
			groups[i].domains = append(groups[i].domains, r.Domain+r.Path)
		}
		for i, g := range groups {
			branch, more := "├─ ", "│  "
			if i == len(groups)-1 {
				branch, more = "╰─ ", "   "
			}
			r := g.r
			domain := mapRouteStyle().Render(fit(g.domains[0], domainW+1))
			if r.Target == "" {
				host, _, _ := strings.Cut(r.Upstream, ":")
				sel("", render.Dim.Render("  "+branch)+domain+render.Dim.Render(" ▶ ")+render.Dim.Render(fit(r.Upstream, targetW))+render.Dim.Render("no container here answers to "+host))
			} else {
				c, _ := m.Container(r.Target)
				port := ""
				if r.Port != "" {
					port = ":" + r.Port
				}
				network := render.Warn.Render("no shared network")
				if nets := commonNetworks(pc, c); len(nets) > 0 {
					network = mapNetStyle().Render(strings.Join(nets, " "))
				}
				sel(r.Target, render.Dim.Render("  "+branch)+domain+render.Dim.Render(" ▶ ")+fit(mapName(c), targetW)+
					render.PortsStyle().Render(pad(port, portW))+pad(mapDot(c)+" "+mapStatus(c), stateW)+network)
			}
			for _, d := range g.domains[1:] {
				add(render.Dim.Render("  "+more) + mapRouteStyle().Render(fit(d, domainW+1)))
			}
		}
		add("")
	}
	var published, hidden []topology.Container
	for _, c := range m.Containers {
		switch {
		case m.IsProxy(c.Name):
		case len(c.Ports) > 0:
			published = append(published, c)
		case len(m.RoutesTo(c.Name)) == 0:
			hidden = append(hidden, c)
		}
	}
	if len(published) > 0 {
		portsW := 23
		for _, c := range published {
			portsW = max(portsW, len(hostPorts(c))+2)
		}
		portsW = min(portsW, 28)
		add(render.Header.Render(pad("PUBLISHED ON THE HOST", portsW+1) + pad("CONTAINER", targetW) + "NOTE"))
		for _, c := range published {
			note := render.Dim.Render("reached directly")
			if routes := m.RoutesTo(c.Name); len(routes) > 0 {
				var proxies []string
				for _, r := range routes {
					if !slices.Contains(proxies, r.Proxy) {
						proxies = append(proxies, r.Proxy)
					}
				}
				note = render.Warn.Render("⚠ also routed by " + strings.Join(proxies, ", ") + "; this port skips it")
			}
			sel(c.Name, " "+render.PortsStyle().Render(fit(hostPorts(c), portsW))+fit(mapName(c), targetW)+note)
		}
		add("")
	}
	if len(hidden) > 0 {
		var names []string
		for _, c := range hidden {
			names = append(names, c.ShortName())
		}
		add(render.Header.Render("NOT EXPOSED") + "  " + render.Dim.Render(fmt.Sprintf("%d: %s", len(hidden), strings.Join(names, ", "))))
	}
	b.lines = append(b.lines, v.notes()...)
	return b
}

// notes are what the load could not read, under every view.
func (v *mapView) notes() []string {
	if len(v.m.Notes) == 0 {
		return nil
	}
	out := []string{""}
	for _, n := range v.m.Notes {
		out = append(out, render.Warn.Render("⚠ "+n))
	}
	return out
}

func (v *mapView) networksBody() mapBody {
	m := v.m
	var b mapBody
	if len(m.Networks) == 0 {
		b.lines = []string{render.Dim.Render("No user-defined networks: every container is on bridge, host or none.")}
		return b
	}
	const nameW, stateW, colW = 20, 12, 12
	cols := max((v.width-nameW-stateW-2)/colW, 1)
	first := 0
	if v.netCol >= cols {
		first = v.netCol - cols + 1
	}
	last := min(first+cols, len(m.Networks))
	var head1, head2 strings.Builder
	head1.WriteString(strings.Repeat(" ", nameW+stateW+2))
	head2.WriteString(render.Header.Render(pad("  CONTAINER", nameW+2) + pad("STATE", stateW)))
	for i := first; i < last; i++ {
		n := m.Networks[i]
		top, bottom := "", n.Name
		if n.Project != "" && strings.HasPrefix(n.Name, n.Project+"_") {
			top, bottom = n.Project, strings.TrimPrefix(n.Name, n.Project+"_")
		}
		st := mapNetStyle()
		if i == v.netCol {
			st = render.Selected
		}
		head1.WriteString(st.Render(fit(top, colW-1)) + " ")
		head2.WriteString(st.Render(fit(bottom, colW-1)) + " ")
	}
	if last < len(m.Networks) || first > 0 {
		head1.WriteString(render.Dim.Render(fmt.Sprintf(" ←→ %d more", len(m.Networks)-(last-first))))
	}
	b.lines = append(b.lines, head1.String(), head2.String())
	for _, p := range m.Projects() {
		b.lines = append(b.lines, mapProjectStyle().Render(cmpOr(p, "standalone")))
		for _, c := range m.Containers {
			if c.Project != p {
				continue
			}
			var row strings.Builder
			row.WriteString("  " + mapDot(c) + " " + fit(c.ShortName(), nameW-2) + pad(mapStatus(c), stateW))
			for i := first; i < last; i++ {
				name := m.Networks[i].Name
				cell := render.Dim.Render("·")
				if slices.ContainsFunc(c.Endpoints, func(e topology.Endpoint) bool { return e.Network == name }) {
					cell = mapNetStyle().Render("●")
				}
				row.WriteString(strings.Repeat(" ", (colW-1)/2) + cell + strings.Repeat(" ", colW-1-(colW-1)/2))
			}
			line := row.String()
			if len(b.sels) == v.cursor {
				line = v.selectRow(line)
			}
			b.sels = append(b.sels, mapSel{line: len(b.lines), name: c.Name})
			b.lines = append(b.lines, line)
		}
	}
	b.lines = append(b.lines, v.notes()...)
	b.panel = v.networkPanel(m.Networks[v.netCol])
	shared := len(m.SharedNetworks())
	b.note = fmt.Sprintf("%d shared", shared)
	return b
}

// networkPanel describes one network under the networks view.
func (v *mapView) networkPanel(n topology.Network) []string {
	m := v.m
	members := m.Members(n.Name)
	about := []string{n.Driver}
	if n.Subnet != "" {
		about = append(about, n.Subnet)
	}
	about = append(about, fmt.Sprintf("%d containers", len(members)))
	if n.Project != "" {
		about = append(about, "created by "+n.Project)
	}
	if n.Internal {
		about = append(about, "internal")
	}
	var outside, names []string
	for _, c := range members {
		if n.Project != "" && c.Project != n.Project {
			outside = append(outside, mapName(c))
		}
		for _, e := range c.Endpoints {
			if e.Network == n.Name {
				names = append(names, e.DNSNames...)
			}
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	second := ""
	switch {
	case n.Project != "" && len(outside) > 0:
		second = render.Dim.Render("joined from outside "+n.Project+": ") + strings.Join(outside, ", ")
	case n.Project != "":
		second = render.Dim.Render("used only by " + n.Project)
	default:
		var groups []string
		for _, c := range members {
			if g := cmpOr(c.Project, c.Name); !slices.Contains(groups, g) {
				groups = append(groups, g)
			}
		}
		second = render.Dim.Render("used by ") + strings.Join(groups, ", ")
	}
	return []string{
		render.Dim.Render(strings.Repeat("─", v.width)),
		ansi.Truncate(mapNetStyle().Bold(true).Render(n.Name)+"  "+render.Dim.Render(strings.Join(about, " · ")), v.width, "…"),
		ansi.Truncate(second, v.width, "…"),
		ansi.Truncate(render.Dim.Render("DNS names: ")+strings.Join(names, " "), v.width, "…"),
	}
}

func (a *App) toggleProxyConfig() tea.Cmd {
	a.proxyConfig = !a.proxyConfig
	value := ""
	if !a.proxyConfig {
		value = "off"
	}
	if err := config.SaveProxyConfig(value); err != nil {
		a.flash, a.flashErr = "proxy config: could not save: "+oneLine(err.Error()), true
	}
	if a.settings != nil {
		a.settings.rowCache = nil
	}
	return nil
}

func (a *App) proxyConfigValue() string {
	if a.proxyConfig {
		return "on " + render.Dim.Render("· Map and dp graph run read-only commands in proxy containers to read their routes")
	}
	return "off " + render.Dim.Render("· Map and dp graph read only proxy labels and env")
}
