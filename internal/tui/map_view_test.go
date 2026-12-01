package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/topology"
)

func testMap() topology.Map {
	edge := func(ip string) topology.Endpoint { return topology.Endpoint{Network: "edge", IP: ip} }
	return topology.Map{
		Host: topology.Host{Name: "vm"},
		Containers: []topology.Container{
			{ID: "a1", Name: "shop-api-1", Project: "shop", Service: "api", State: "running", Health: "healthy", Endpoints: []topology.Endpoint{edge("10.0.0.3"), {Network: "shop_default"}}},
			{ID: "d1", Name: "shop-db-1", Project: "shop", Service: "db", State: "running", Endpoints: []topology.Endpoint{{Network: "shop_default"}}},
			{ID: "c1", Name: "caddy", Image: "caddy:2", State: "running", Ports: []topology.Port{{Host: "443", Container: "443/tcp"}}, Endpoints: []topology.Endpoint{edge("10.0.0.2")}},
			{ID: "g1", Name: "grafana", State: "running", Ports: []topology.Port{{Host: "3000", Container: "3000/tcp"}}, Endpoints: []topology.Endpoint{edge("10.0.0.4")}},
		},
		Networks: []topology.Network{{Name: "edge", Driver: "bridge"}, {Name: "shop_default", Driver: "bridge", Project: "shop"}},
		Proxies:  []topology.Proxy{{Name: "caddy", Kind: topology.Caddy, Source: "admin API"}},
		Routes: []topology.Route{
			{Domain: "api.example.com", Proxy: "caddy", Upstream: "api:8000", Target: "shop-api-1", Port: "8000", Source: "admin API"},
			{Domain: "grafana.lan", Proxy: "caddy", Upstream: "grafana:3000", Target: "grafana", Port: "3000", Source: "admin API"},
			{Domain: "grafana.local", Proxy: "caddy", Upstream: "grafana:3000", Target: "grafana", Port: "3000", Source: "admin API"},
		},
	}
}

func openTestMap(t *testing.T, width int) *App {
	t.Helper()
	a := newTestApp()
	a.resize(width, 40)
	a.mapView = &mapView{app: a, gen: 1}
	a.mapView.SetSize(a.width, a.bodyHeight())
	a.mapView.Update(mapLoadedMsg{gen: 1, m: testMap()})
	return a
}

func TestMapRoutesView(t *testing.T) {
	a := openTestMap(t, 120)
	press(a, "tab")
	view := ansi.Strip(a.mapView.View())
	for _, want := range []string{"caddy", "api.example.com", "shop/api", ":8000", "edge", "PUBLISHED ON THE HOST", "also routed by caddy", "NOT EXPOSED", "db"} {
		if !strings.Contains(view, want) {
			t.Errorf("routes view lacks %q:\n%s", want, view)
		}
	}
	if n := strings.Count(view, "▶ grafana"); n != 1 || !strings.Contains(view, "grafana.local") {
		t.Errorf("grafana should be one row with both domains, got %d rows:\n%s", n, view)
	}
	press(a, "g", "j")
	if a.mapView.selected != "shop-api-1" {
		t.Errorf("selected %q after j, want shop-api-1", a.mapView.selected)
	}
}

func TestMapNetworksView(t *testing.T) {
	a := openTestMap(t, 120)
	press(a, "tab", "tab")
	view := ansi.Strip(a.mapView.View())
	if !strings.Contains(view, "used by shop, caddy, grafana") {
		t.Errorf("edge panel missing its users:\n%s", view)
	}
	press(a, "l")
	if view := ansi.Strip(a.mapView.View()); !strings.Contains(view, "used only by shop") {
		t.Errorf("l didn't move to shop_default:\n%s", view)
	}
}

func TestMapGraphAndFocus(t *testing.T) {
	a := openTestMap(t, 150)
	view := ansi.Strip(a.mapView.View())
	for _, want := range []string{"DOMAINS", "PROXIES", "COMPOSE PROJECTS", "SHARED NETWORKS", ":8000▶", "╭─ shop "} {
		if !strings.Contains(view, want) {
			t.Errorf("graph lacks %q:\n%s", want, view)
		}
	}
	press(a, "t")
	if !strings.Contains(a.mapView.Status(), "tracing caddy") {
		t.Errorf("t should trace the selection: %s", a.mapView.Status())
	}

	a.resize(90, 40)
	view = ansi.Strip(a.mapView.View())
	if !strings.Contains(view, "api.example.com ─▶ caddy :8000") && !strings.Contains(view, "serves api.example.com") {
		t.Errorf("narrow graph should focus one container:\n%s", view)
	}
	if strings.Contains(ansi.Strip(a.mapView.Footer()), "trace") {
		t.Errorf("focus view offers trace: %s", a.mapView.Footer())
	}
}

func TestMapEnterOpensDetailsAbove(t *testing.T) {
	a := openTestMap(t, 120)
	a.client = &fakeClient{}
	press(a, "tab", "j", "enter")
	if a.details == nil || a.screen() != a.details {
		t.Fatal("enter should open the container's details over the Map")
	}
	press(a, "esc")
	if a.screen() != a.mapView {
		t.Error("closing details should return to the Map")
	}
	press(a, "esc")
	if a.mapView != nil {
		t.Error("esc should close the Map")
	}
}
