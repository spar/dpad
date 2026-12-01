package topology

import (
	"bytes"
	"strings"
	"testing"
)

func exportMap() Map {
	return build(
		spec{name: "caddy", image: "caddy:2", nets: map[string]string{"edge": "10.0.0.2"}},
		spec{name: "api", image: "api", project: "shop", nets: map[string]string{"edge": "10.0.0.3", "shop_default": "10.1.0.2"}, ports: map[string]string{"8000/tcp": "8000"}},
		spec{name: "db", image: "postgres", project: "shop", nets: map[string]string{"shop_default": "10.1.0.3"}},
	)
}

func export(t *testing.T, m Map, format string) string {
	t.Helper()
	var b bytes.Buffer
	if err := Write(&b, m, format); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestWriteFormats(t *testing.T) {
	m := exportMap()
	m.addRoute(Route{Domain: `a"<b>.example.com`, Proxy: "caddy", Upstream: "api:8000", Port: "8000", Source: "admin API"})
	m.addRoute(Route{Domain: "nas.lan", Proxy: "caddy", Upstream: "192.168.1.9:5000", Port: "5000", Source: "admin API"})
	cases := map[string][]string{
		"mermaid": {"flowchart LR", `subgraph g0["shop"]`, `#quot;#lt;b#gt;`, `c2 -- ":8000" --> c0`, `x0["192.168.1.9:5000"]`, "c0 -.- n0"},
		"d2":      {"direction: right", `g0: "shop" {`, `a\"<b>.example.com`, `c2 -> g0.c0: ":8000"`, "g0.c0 -- n0"},
		"dot":     {"digraph topology {", "subgraph cluster_0", `a\"<b>.example.com`, `c2 -> c0 [label=":8000"]`, "c0 -> n0 [style=dashed"},
		"json":    {`"routes": [`, `"target": "shop-api-1"`},
	}
	for format, wants := range cases {
		out := export(t, m, format)
		for _, w := range wants {
			if !strings.Contains(out, w) {
				t.Errorf("%s lacks %q:\n%s", format, w, out)
			}
		}
	}
}

func TestWriteHTMLEscapesData(t *testing.T) {
	m := exportMap()
	m.Host.Name = "<host>"
	m.addRoute(Route{Domain: "</script><script>alert(1)</script>", Proxy: "caddy", Upstream: "api:8000"})
	out := export(t, m, "html")
	if strings.Contains(out, "</script><script>alert") || strings.Contains(out, "<title><host>") {
		t.Error("data broke out of the page's script or title")
	}
	if !strings.Contains(out, `"shared":["edge"]`) {
		t.Error("page data lacks the shared networks")
	}
	if strings.Contains(out, " src=") || strings.Contains(out, " href=") || strings.Contains(out, "fetch(") {
		t.Error("the page should make no network requests")
	}
}

func TestWriteUnknownFormat(t *testing.T) {
	if err := Write(&bytes.Buffer{}, Map{}, "svg"); err == nil {
		t.Error("want an error for an unknown format")
	}
}
