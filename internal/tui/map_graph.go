package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/topology"
)

// The graph's columns, in cells.
const (
	graphProxyW   = 24
	graphNetW     = 30
	graphMinProjW = 40
	graphMaxProjW = 60
	graphDomainW  = 28
	graphMinWidth = 120
)

// graphBody draws domains, proxies, projects and shared networks as boxes
// joined by wires. ok is false when the terminal is too narrow for it.
func (v *mapView) graphBody() (mapBody, bool) {
	m := v.m
	if v.width < graphMinWidth {
		return mapBody{}, false
	}
	shared := m.SharedNetworks()
	var proxies []topology.Proxy
	proxies = append(proxies, m.Proxies...)

	// Columns from left: domains, proxies, projects, shared networks.
	domainW := 0
	for _, r := range m.Routes {
		domainW = max(domainW, len(r.Domain+r.Path))
	}
	domainW = min(domainW, graphDomainW)
	gap1 := 6
	gap2 := min(9+2*len(proxies), 17)
	gap3 := min(4+2*len(shared), 14)
	domainX, proxyX := 0, 0
	if len(proxies) > 0 {
		proxyX = domainW + gap1
		if domainW == 0 {
			proxyX = 0
		}
	}
	projX := 0
	if len(proxies) > 0 {
		projX = proxyX + graphProxyW + gap2
	}
	netW := 0
	if len(shared) > 0 {
		netW = gap3 + graphNetW
	}
	projW := min(v.width-projX-netW-1, graphMaxProjW)
	if projW < graphMinProjW {
		return mapBody{}, false
	}
	netX := projX + projW + gap3

	c := newCanvas(v.width)
	dim := c.style(render.Dim)
	header := c.style(render.Dim)
	routeSt := c.style(mapRouteStyle())
	netSt := c.style(mapNetStyle())
	netBold := c.style(mapNetStyle().Bold(true))
	proxySt := c.style(mapProxyStyle())
	projSt := c.style(mapProjectStyle())
	portSt := c.style(render.PortsStyle())
	sel := c.style(render.Selected)
	plain := 0
	boxSt := dim

	// Trace: what the selected container touches stays lit.
	traced := v.trace && v.selected != ""
	litRoute := func(r topology.Route) bool { return !traced || r.Target == v.selected || r.Proxy == v.selected }
	litNode := map[string]bool{}
	if traced {
		litNode[v.selected] = true
		for _, r := range m.Routes {
			if litRoute(r) {
				litNode[r.Proxy], litNode[r.Target] = true, true
			}
		}
	}
	lit := func(name string) bool { return !traced || litNode[name] }
	pick := func(on bool, st int) int {
		if on {
			return st
		}
		return dim
	}

	if domainW > 0 {
		c.text(domainX, 0, "DOMAINS", 0, header)
	}
	if len(proxies) > 0 {
		c.text(proxyX, 0, "PROXIES", 0, header)
	}
	c.text(projX, 0, "COMPOSE PROJECTS", 0, header)
	if len(shared) > 0 {
		c.text(netX, 0, "SHARED NETWORKS", 0, header)
	}

	var sels []mapSel
	type place struct{ y, x int }
	proxyMid := map[string]int{}
	y := 1
	for _, p := range proxies {
		var sites []string
		siteLit := map[string]bool{}
		for _, r := range m.Routes {
			if r.Proxy != p.Name {
				continue
			}
			s := r.Domain + r.Path
			if !slices.Contains(sites, s) {
				sites = append(sites, s)
			}
			siteLit[s] = siteLit[s] || litRoute(r)
		}
		const boxH = 5
		boxY := y + max(len(sites)-boxH, 0)/2
		mid := boxY + 2
		proxyMid[p.Name] = mid
		bus := domainX + domainW + 2
		for pass := range 2 { // dim wires first, lit ones over them
			for j, s := range sites {
				on := !traced || siteLit[s]
				if (pass == 1) != on {
					continue
				}
				st := pick(on, routeSt)
				c.hline(min(len(s), domainW)+1, bus, y+j, st)
				c.vline(bus, y+j, mid, st)
				c.hline(bus, proxyX-2, mid, st)
			}
		}
		for j, s := range sites {
			c.text(domainX, y+j, s, domainW, pick(siteLit[s] || !traced, routeSt))
		}
		if len(sites) > 0 {
			c.text(proxyX-1, mid, "▶", 0, pick(lit(p.Name), routeSt))
		}
		pc, _ := m.Container(p.Name)
		st := pick(lit(p.Name), proxySt)
		c.box(proxyX, boxY, graphProxyW, boxH, "", plain, pick(lit(p.Name), proxySt))
		name := p.Name
		c.text(proxyX+2, boxY+1, name, graphProxyW-4, st)
		c.text(proxyX+2, boxY+2, string(p.Kind)+" · "+pc.Status(), graphProxyW-4, dim)
		ports := hostPorts(pc)
		if ports == "" {
			ports = "no published ports"
		}
		c.text(proxyX+2, boxY+3, ports, graphProxyW-4, pick(lit(p.Name) && hostPorts(pc) != "", portSt))
		if len(sels) == v.cursor {
			c.restyle(proxyX+2, boxY+1, len(name), sel)
		}
		sels = append(sels, mapSel{line: boxY + 1, name: p.Name})
		y = max(y+len(sites), boxY+boxH) + 1
	}

	// Projects, ordered by their first route so wires cross less.
	groups := map[string][]topology.Container{}
	var order []string
	for _, ct := range m.Containers {
		if m.IsProxy(ct.Name) {
			continue
		}
		if _, ok := groups[ct.Project]; !ok {
			order = append(order, ct.Project)
		}
		groups[ct.Project] = append(groups[ct.Project], ct)
	}
	rank := func(g string) int {
		for i, r := range m.Routes {
			if t, ok := m.Container(r.Target); ok && t.Project == g {
				return i
			}
		}
		if g == "" {
			return 1 << 30
		}
		return 1 << 20
	}
	slices.SortStableFunc(order, func(a, b string) int { return cmp.Compare(rank(a), rank(b)) })

	rowOf := map[string]place{}
	headerOf := map[string]int{}
	var external []string
	for _, r := range m.Routes {
		if r.Target == "" && !slices.Contains(external, r.Upstream) {
			external = append(external, r.Upstream)
		}
	}
	y = 1
	inner := projW - 4
	statusW := 11
	nameW := min(18, inner/3)
	for _, g := range order {
		cs := groups[g]
		up := 0
		for _, ct := range cs {
			if ct.State == "running" {
				up++
			}
		}
		h := len(cs) + 2
		groupLit := !traced || slices.ContainsFunc(cs, func(ct topology.Container) bool { return lit(ct.Name) })
		c.box(projX, y, projW, h, cmpOr(g, "standalone"), pick(groupLit, projSt), boxSt)
		count := fmt.Sprintf(" %d/%d up ", up, len(cs))
		c.text(projX+projW-2-len(count), y, count, 0, dim)
		headerOf[g] = y
		for j, ct := range cs {
			ry := y + 1 + j
			x := projX + 2
			on := lit(ct.Name)
			c.text(x, ry, ansi.Strip(mapDot(ct)), 0, pick(on, c.style(render.StateStyle(ct.State, ct.ExitCode))))
			c.text(x+2, ry, ct.ShortName(), nameW-1, pick(on, plain))
			var chips []string
			for _, p := range ct.Ports {
				chips = append(chips, ":"+p.Host)
			}
			cx := x + 2 + nameW
			chipW := inner - 2 - nameW - statusW
			portText := strings.Join(chips, " ")
			c.text(cx, ry, portText, chipW, pick(on, portSt))
			var private []string
			for _, e := range ct.Endpoints {
				if !slices.Contains(shared, e.Network) && !strings.HasSuffix(e.Network, "_default") {
					private = append(private, strings.TrimPrefix(e.Network, g+"_"))
				}
			}
			if len(private) > 0 && len(portText)+2 < chipW {
				off := len(portText)
				if off > 0 {
					off++
				}
				c.text(cx+off, ry, strings.Join(private, " "), chipW-off, pick(on, netSt))
			}
			status := ct.Status()
			c.text(projX+projW-2-min(len(status), statusW), ry, status, statusW, pick(on, c.style(statusStyle(ct))))
			if len(sels) == v.cursor {
				c.restyle(x+2, ry, min(len(ct.ShortName()), nameW-1), sel)
			}
			sels = append(sels, mapSel{line: ry, name: ct.Name})
			rowOf[ct.Name] = place{y: ry, x: projX}
		}
		y += h + 1
	}
	if len(external) > 0 {
		h := len(external) + 2
		c.box(projX, y, projW, h, "other upstreams", dim, boxSt)
		for j, u := range external {
			c.text(projX+2, y+1+j, "○ "+u, inner, dim)
			rowOf["\x00"+u] = place{y: y + 1 + j, x: projX}
		}
		y += h + 1
	}

	// Proxy to container wires, one vertical bus per proxy.
	for i, p := range proxies {
		mid, ok := proxyMid[p.Name]
		if !ok {
			continue
		}
		bus := max(projX-9-2*i, proxyX+graphProxyW+1)
		type end struct {
			y    int
			port string
			on   bool
		}
		var ends []end
		for _, r := range m.Routes {
			if r.Proxy != p.Name {
				continue
			}
			key := r.Target
			if key == "" {
				key = "\x00" + r.Upstream
			}
			pl, ok := rowOf[key]
			if !ok {
				continue
			}
			if !slices.ContainsFunc(ends, func(e end) bool { return e.y == pl.y }) {
				ends = append(ends, end{y: pl.y, port: r.Port, on: litRoute(r)})
			}
		}
		if len(ends) == 0 {
			continue
		}
		for pass := range 2 {
			for _, e := range ends {
				if (pass == 1) != (e.on || !traced) {
					continue
				}
				st := routeSt
				if traced && !e.on {
					st = dim
				}
				c.hline(proxyX+graphProxyW, bus, mid, st)
				c.vline(bus, mid, e.y, st)
				c.hline(bus, projX-2, e.y, st)
			}
		}
		for _, e := range ends {
			label := "▶"
			if e.port != "" {
				label = ":" + e.port + "▶"
			}
			st := portSt
			if traced && !e.on {
				st = dim
			}
			c.text(projX-len([]rune(label)), e.y, label, 0, st)
		}
	}

	// Shared networks, placed near the rows that join them.
	if len(shared) > 0 {
		type conn struct {
			y    int
			name string
		}
		conns := map[string][]conn{}
		for _, ct := range m.Containers {
			pl, ok := rowOf[ct.Name]
			if !ok {
				continue
			}
			for _, e := range ct.Endpoints {
				if !slices.Contains(shared, e.Network) {
					continue
				}
				n, _ := m.Network(e.Network)
				yy := pl.y
				if n.Project != "" && n.Project == ct.Project {
					yy = headerOf[ct.Project]
				}
				if !slices.ContainsFunc(conns[e.Network], func(x conn) bool { return x.y == yy }) {
					conns[e.Network] = append(conns[e.Network], conn{y: yy, name: ct.Name})
				} else if lit(ct.Name) && traced {
					i := slices.IndexFunc(conns[e.Network], func(x conn) bool { return x.y == yy })
					conns[e.Network][i].name = ct.Name
				}
			}
		}
		const boxH = 5
		want := make([]int, len(shared))
		for i, n := range shared {
			sum := 0
			for _, x := range conns[n] {
				sum += x.y
			}
			if len(conns[n]) > 0 {
				want[i] = sum/len(conns[n]) - 2
			}
		}
		idx := make([]int, len(shared))
		for i := range idx {
			idx[i] = i
		}
		slices.SortStableFunc(idx, func(a, b int) int { return cmp.Compare(want[a], want[b]) })
		next := 1
		for _, i := range idx {
			n := shared[i]
			by := max(want[i], next)
			next = by + boxH + 1
			mid := by + 2
			bus := projX + projW + 2 + 2*i
			bus = min(bus, netX-3)
			netLit := !traced || slices.ContainsFunc(conns[n], func(x conn) bool { return lit(x.name) })
			for pass := range 2 {
				for _, x := range conns[n] {
					on := lit(x.name)
					if (pass == 1) != on {
						continue
					}
					st := netSt
					if traced && !on {
						st = dim
					}
					c.hline(projX+projW, bus, x.y, st)
					c.vline(bus, x.y, mid, st)
					c.hline(bus, netX-1, mid, st)
				}
			}
			net, _ := m.Network(n)
			members := m.Members(n)
			c.box(netX, by, graphNetW, boxH, "", plain, pick(netLit, netSt))
			c.text(netX+2, by+1, n, graphNetW-4, pick(netLit, netBold))
			c.text(netX+2, by+2, strings.TrimSpace(net.Subnet+fmt.Sprintf(" · %d ctrs", len(members))), graphNetW-4, dim)
			var px []string
			for _, ct := range members {
				if m.IsProxy(ct.Name) {
					px = append(px, ct.Name)
				}
			}
			third := ""
			switch {
			case len(px) > 0:
				third = "proxies: " + strings.Join(px, ", ")
			case net.Project != "":
				third = "created by " + net.Project
			}
			c.text(netX+2, by+3, third, graphNetW-4, dim)
		}
	}

	lines := c.lines()
	lines = append(lines, "", render.Dim.Render(legend(len(proxies) > 0, len(shared) > 0)))
	lines = append(lines, v.notes()...)
	note := ""
	if traced {
		note = "tracing " + v.selected
	}
	return mapBody{lines: lines, sels: sels, note: note, graph: true}, true
}

func legend(routes, nets bool) string {
	var parts []string
	if routes {
		parts = append(parts, "─▶ HTTP route")
	}
	if nets {
		parts = append(parts, "── on a shared network")
	}
	parts = append(parts, ":8080 published on the host", "other names beside a container are networks only its project uses")
	return strings.Join(parts, "    ")
}

func statusStyle(c topology.Container) lipgloss.Style {
	switch c.Health {
	case "unhealthy":
		return render.Error
	case "starting":
		return render.Warn
	}
	return render.StateStyle(c.State, c.ExitCode)
}

// focusBody is the graph for a narrow terminal: one container, the routes
// that reach it and the networks it is on.
func (v *mapView) focusBody() mapBody {
	m := v.m
	var b mapBody
	for _, c := range m.Containers {
		b.sels = append(b.sels, mapSel{line: 0, name: c.Name})
	}
	b.note = fmt.Sprintf("full graph needs %d+ columns", graphMinWidth)
	if len(b.sels) == 0 {
		b.lines = []string{render.Dim.Render("No containers.")}
		return b
	}
	cur := min(max(v.cursor, 0), len(b.sels)-1)
	c, _ := m.Container(b.sels[cur].name)
	add := func(s string) { b.lines = append(b.lines, s) }
	add(render.Dim.Render(fmt.Sprintf("%d of %d · ↑↓ moves to the next container", cur+1, len(b.sels))))
	add("")
	routes := m.RoutesTo(c.Name)
	for _, r := range routes {
		port := ""
		if r.Port != "" {
			port = " :" + r.Port
		}
		add("  " + mapRouteStyle().Render(r.Domain+r.Path) + render.Dim.Render(" ─▶ ") + mapProxyStyle().Render(r.Proxy) + render.PortsStyle().Render(port) + render.Dim.Render(" ─▶ "+c.ShortName()+" · "+r.Source))
	}
	if m.IsProxy(c.Name) {
		for _, r := range m.Routes {
			if r.Proxy != c.Name {
				continue
			}
			target := render.Dim.Render(r.Upstream + " (no container here answers to it)")
			if t, ok := m.Container(r.Target); ok {
				target = mapName(t)
			}
			add("  " + render.Dim.Render("serves ") + mapRouteStyle().Render(r.Domain+r.Path) + render.Dim.Render(" ─▶ ") + target)
		}
	}
	if len(routes) == 0 && !m.IsProxy(c.Name) {
		add(render.Dim.Render("  no proxy route reaches it"))
	}
	add("")
	w := min(v.width-2, 72)
	about := []string{c.Image}
	if ports := hostPorts(c); ports != "" {
		about = append(about, render.PortsStyle().Render(ports))
	} else {
		about = append(about, "no published ports")
	}
	about = append(about, fmt.Sprintf("%d networks", len(c.Endpoints)))
	title := mapDot(c) + " " + render.Bold.Render(mapName(c))
	status := mapStatus(c)
	border := mapProxyStyle()
	add(border.Render("╭" + strings.Repeat("─", w-2) + "╮"))
	add(border.Render("│ ") + pad(title, w-4-ansi.StringWidth(status)) + status + border.Render(" │"))
	add(border.Render("│ ") + fit(render.Dim.Render(strings.Join(about, " · ")), w-4) + border.Render(" │"))
	add(border.Render("╰" + strings.Repeat("─", w-2) + "╯"))
	shared := m.SharedNetworks()
	for _, e := range c.Endpoints {
		kind := "project"
		if slices.Contains(shared, e.Network) {
			kind = "shared"
		}
		add("")
		add("  " + mapNetStyle().Bold(true).Render(e.Network) + render.Dim.Render(" ("+kind+")  ") + e.IP)
		add("    " + render.Dim.Render("reachable as ") + render.PortsStyle().Render(strings.Join(e.DNSNames, " ")))
		var peers []string
		for _, p := range m.Members(e.Network) {
			if p.Name != c.Name {
				peers = append(peers, p.ShortName())
			}
		}
		add("    " + render.Dim.Render(fmt.Sprintf("%d peers ", len(peers))) + ansi.Truncate(strings.Join(peers, " "), max(v.width-14, 10), "…"))
	}
	if len(c.Endpoints) == 0 {
		add(render.Dim.Render("  only on bridge, host or none"))
	}
	b.lines = append(b.lines, v.notes()...)
	return b
}
