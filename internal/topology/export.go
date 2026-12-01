package topology

import (
	"bufio"
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"slices"
	"strings"
)

// Formats lists what Write can produce.
var Formats = []string{"html", "mermaid", "d2", "dot", "json"}

//go:embed graph.html
var graphPage string

// Write renders m in format, one of Formats.
func Write(w io.Writer, m Map, format string) error {
	bw := bufio.NewWriter(w)
	var err error
	switch format {
	case "html":
		err = writeHTML(bw, m)
	case "json":
		enc := json.NewEncoder(bw)
		enc.SetIndent("", "  ")
		err = enc.Encode(m)
	case "mermaid":
		writeMermaid(bw, m)
	case "d2":
		writeD2(bw, m)
	case "dot":
		writeDOT(bw, m)
	default:
		return fmt.Errorf("unknown format %q: use one of %s", format, strings.Join(Formats, ", "))
	}
	if err != nil {
		return err
	}
	return bw.Flush()
}

// SharedNetworks lists the networks that join more than one project or
// standalone container, by name.
func (m *Map) SharedNetworks() []string {
	var out []string
	for _, n := range m.Networks {
		if m.Shared(n.Name) {
			out = append(out, n.Name)
		}
	}
	return out
}

func writeHTML(w io.Writer, m Map) error {
	data, err := json.Marshal(struct {
		Map
		Shared []string `json:"shared"`
	}{m, m.SharedNetworks()})
	if err != nil {
		return err
	}
	title := cmp.Or(m.Host.Name, "docker host") + " topology"
	page := strings.Replace(graphPage, "__TITLE__", html.EscapeString(title), 1)
	page = strings.Replace(page, "__DATA__", string(data), 1)
	_, err = io.WriteString(w, page)
	return err
}

// graph is the drawing the text formats share: projects as groups of
// containers, shared networks, and a node per routed site.
type graph struct {
	m        Map
	cid      map[string]string // container name → node id
	nid      map[string]string // shared network → node id
	groups   []string          // projects, "" last
	sites    []string          // domain+path, in route order
	external []string          // upstreams that are not containers here
}

func newGraph(m Map) graph {
	g := graph{m: m, cid: map[string]string{}, nid: map[string]string{}, groups: m.Projects()}
	for i, c := range m.Containers {
		g.cid[c.Name] = fmt.Sprintf("c%d", i)
	}
	for i, n := range m.SharedNetworks() {
		g.nid[n] = fmt.Sprintf("n%d", i)
	}
	for _, r := range m.Routes {
		if s := r.Domain + r.Path; !slices.Contains(g.sites, s) {
			g.sites = append(g.sites, s)
		}
		if r.Target == "" && !slices.Contains(g.external, r.Upstream) {
			g.external = append(g.external, r.Upstream)
		}
	}
	return g
}

func (g graph) siteID(r Route) string {
	return fmt.Sprintf("d%d", slices.Index(g.sites, r.Domain+r.Path))
}

// target is the node a route ends at.
func (g graph) target(r Route) string {
	if r.Target != "" {
		return g.cid[r.Target]
	}
	return fmt.Sprintf("x%d", slices.Index(g.external, r.Upstream))
}

func (g graph) members(project string) []Container {
	var out []Container
	for _, c := range g.m.Containers {
		if c.Project == project {
			out = append(out, c)
		}
	}
	return out
}

// label is a container's name, status and published ports, one per line.
func label(c Container) []string {
	lines := []string{c.ShortName(), c.Status()}
	var ports []string
	for _, p := range c.Ports {
		ports = append(ports, ":"+p.Host)
	}
	if len(ports) > 0 {
		lines = append(lines, strings.Join(ports, " "))
	}
	return lines
}

// memberships are the container to shared network links.
func (g graph) memberships(each func(c Container, network string)) {
	for _, c := range g.m.Containers {
		for _, e := range c.Endpoints {
			if _, ok := g.nid[e.Network]; ok {
				each(c, e.Network)
			}
		}
	}
}

// mermaidText escapes with Mermaid's entity codes, which work inside
// quoted labels where HTML entities and backslashes do not.
var mermaidText = strings.NewReplacer(`"`, "#quot;", "<", "#lt;", ">", "#gt;", "\n", "<br/>")

func writeMermaid(w io.Writer, m Map) {
	g := newGraph(m)
	q := func(s string) string { return `"` + mermaidText.Replace(s) + `"` }
	fmt.Fprintln(w, "flowchart LR")
	for i, p := range g.groups {
		indent := "  "
		if p != "" {
			fmt.Fprintf(w, "  subgraph g%d[%s]\n", i, q(p))
			indent = "    "
		}
		for _, c := range g.members(p) {
			fmt.Fprintf(w, "%s%s[%s]\n", indent, g.cid[c.Name], q(strings.Join(label(c), "\n")))
		}
		if p != "" {
			fmt.Fprintln(w, "  end")
		}
	}
	for n, id := range sorted(g.nid) {
		fmt.Fprintf(w, "  %s([%s]):::net\n", id, q(n))
	}
	for i, s := range g.sites {
		fmt.Fprintf(w, "  d%d>%s]:::site\n", i, q(s))
	}
	for i, u := range g.external {
		fmt.Fprintf(w, "  x%d[%s]\n", i, q(u))
	}
	for _, r := range m.Routes {
		fmt.Fprintf(w, "  %s --> %s\n", g.siteID(r), g.cid[r.Proxy])
		if r.Port != "" {
			fmt.Fprintf(w, "  %s -- %s --> %s\n", g.cid[r.Proxy], q(":"+r.Port), g.target(r))
		} else {
			fmt.Fprintf(w, "  %s --> %s\n", g.cid[r.Proxy], g.target(r))
		}
	}
	g.memberships(func(c Container, n string) { fmt.Fprintf(w, "  %s -.- %s\n", g.cid[c.Name], g.nid[n]) })
	fmt.Fprintln(w, "  classDef net stroke-dasharray:4 3")
	fmt.Fprintln(w, "  classDef site stroke-width:2px")
}

func writeD2(w io.Writer, m Map) {
	g := newGraph(m)
	q := func(s string) string { return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) }
	path := map[string]string{}
	fmt.Fprintln(w, "direction: right")
	for i, p := range g.groups {
		if p == "" {
			for _, c := range g.members(p) {
				path[c.Name] = g.cid[c.Name]
				fmt.Fprintf(w, "%s: \"%s\"\n", g.cid[c.Name], q(strings.Join(label(c), "\n")))
			}
			continue
		}
		fmt.Fprintf(w, "g%d: \"%s\" {\n", i, q(p))
		for _, c := range g.members(p) {
			path[c.Name] = fmt.Sprintf("g%d.%s", i, g.cid[c.Name])
			fmt.Fprintf(w, "  %s: \"%s\"\n", g.cid[c.Name], q(strings.Join(label(c), "\n")))
		}
		fmt.Fprintln(w, "}")
	}
	for n, id := range sorted(g.nid) {
		fmt.Fprintf(w, "%s: \"%s\" {shape: oval}\n", id, q(n))
	}
	for i, s := range g.sites {
		fmt.Fprintf(w, "d%d: \"%s\" {shape: page}\n", i, q(s))
	}
	for i, u := range g.external {
		fmt.Fprintf(w, "x%d: \"%s\"\n", i, q(u))
	}
	for _, r := range m.Routes {
		fmt.Fprintf(w, "%s -> %s\n", g.siteID(r), path[r.Proxy])
		to := g.target(r)
		if r.Target != "" {
			to = path[r.Target]
		}
		if r.Port != "" {
			fmt.Fprintf(w, "%s -> %s: \":%s\"\n", path[r.Proxy], to, q(r.Port))
		} else {
			fmt.Fprintf(w, "%s -> %s\n", path[r.Proxy], to)
		}
	}
	g.memberships(func(c Container, n string) {
		fmt.Fprintf(w, "%s -- %s: {style.stroke-dash: 3}\n", path[c.Name], g.nid[n])
	})
}

func writeDOT(w io.Writer, m Map) {
	g := newGraph(m)
	q := func(s string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(s) + `"`
	}
	fmt.Fprintln(w, "digraph topology {")
	fmt.Fprintln(w, "  rankdir=LR;")
	fmt.Fprintln(w, `  node [shape=box, style=rounded, fontname="monospace"];`)
	for i, p := range g.groups {
		indent := "  "
		if p != "" {
			fmt.Fprintf(w, "  subgraph cluster_%d {\n    label=%s;\n", i, q(p))
			indent = "    "
		}
		for _, c := range g.members(p) {
			fmt.Fprintf(w, "%s%s [label=%s];\n", indent, g.cid[c.Name], q(strings.Join(label(c), "\n")))
		}
		if p != "" {
			fmt.Fprintln(w, "  }")
		}
	}
	for n, id := range sorted(g.nid) {
		fmt.Fprintf(w, "  %s [label=%s, shape=ellipse];\n", id, q(n))
	}
	for i, s := range g.sites {
		fmt.Fprintf(w, "  d%d [label=%s, shape=note];\n", i, q(s))
	}
	for i, u := range g.external {
		fmt.Fprintf(w, "  x%d [label=%s, style=dashed];\n", i, q(u))
	}
	for _, r := range m.Routes {
		fmt.Fprintf(w, "  %s -> %s;\n", g.siteID(r), g.cid[r.Proxy])
		if r.Port != "" {
			fmt.Fprintf(w, "  %s -> %s [label=%s];\n", g.cid[r.Proxy], g.target(r), q(":"+r.Port))
		} else {
			fmt.Fprintf(w, "  %s -> %s;\n", g.cid[r.Proxy], g.target(r))
		}
	}
	g.memberships(func(c Container, n string) {
		fmt.Fprintf(w, "  %s -> %s [style=dashed, arrowhead=none];\n", g.cid[c.Name], g.nid[n])
	})
	fmt.Fprintln(w, "}")
}

// sorted yields a map's entries by key, so output is stable.
func sorted(m map[string]string) func(func(string, string) bool) {
	return func(yield func(string, string) bool) {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if !yield(k, m[k]) {
				return
			}
		}
	}
}
