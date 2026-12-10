package tui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/config"
	"github.com/spar/dpad/internal/docker"
)

// eventsFake is a fakeClient whose event stream the test feeds.
type eventsFake struct {
	*fakeClient
	events chan docker.EventUpdate
}

func (f eventsFake) WatchEvents(context.Context) <-chan docker.EventUpdate { return f.events }

// fakeHosts makes a multiClient over the given clients, by host name; a
// name mapped to an error fails to connect.
func fakeHosts(t testing.TB, names []string, clients map[string]dockerClient, errs map[string]error) *multiClient {
	t.Helper()
	old := connectHost
	connectHost = func(_ context.Context, h HostSpec) (dockerClient, error) {
		if err := errs[h.Name]; err != nil {
			return nil, err
		}
		return clients[h.Name], nil
	}
	t.Cleanup(func() { connectHost = old })
	specs := make([]HostSpec, len(names))
	for i, n := range names {
		specs[i] = HostSpec{Name: n, Endpoint: "ssh://" + n}
	}
	m := newMultiClient(t.Context(), specs)
	t.Cleanup(func() { _ = m.Close() })
	if err := m.Ping(t.Context()); err != nil && len(errs) < len(names) {
		t.Fatalf("Ping: %v", err)
	}
	return m
}

func ctr(id, name, project string) container.Summary {
	c := container.Summary{ID: id, Names: []string{"/" + name}, State: container.StateRunning, Labels: map[string]string{}}
	if project != "" {
		c.Labels[composeProjectLabel] = project
		c.Labels[composeServiceLabel] = name
	}
	return c
}

func TestMultiClientMergesAndRoutes(t *testing.T) {
	home := &fakeClient{containers: []container.Summary{ctr("aaa", "api", "shop")}}
	vps := &fakeClient{containers: []container.Summary{ctr("bbb", "api", "shop"), ctr("ccc", "blog", "")}}
	m := fakeHosts(t, []string{"home", "vps"}, map[string]dockerClient{"home": home, "vps": vps}, nil)

	items, err := m.Containers(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	hosts := map[string]string{}
	for _, c := range items {
		hosts[c.ID] = hostName(c)
	}
	if want := map[string]string{"aaa": "home", "bbb": "vps", "ccc": "vps"}; !maps.Equal(hosts, want) {
		t.Fatalf("hosts = %v, want %v", hosts, want)
	}
	if _, ok := home.containers[0].Labels[hostLabel]; ok {
		t.Error("the host label was written into the host client's own list")
	}

	for _, id := range []string{"aaa", "bbb", "ccc"} {
		if err := m.Stop(t.Context(), id); err != nil {
			t.Fatalf("Stop(%s): %v", id, err)
		}
	}
	if !slices.Equal(home.actions, []string{"stop aaa"}) || !slices.Equal(vps.actions, []string{"stop bbb", "stop ccc"}) {
		t.Errorf("home did %v, vps did %v", home.actions, vps.actions)
	}
	if err := m.Stop(t.Context(), "zzz"); err == nil || !strings.Contains(err.Error(), "not on a connected host") {
		t.Errorf("Stop of an unknown container = %v", err)
	}

	m.setFocus(1)
	items, _ = m.Containers(t.Context(), true)
	if len(items) != 2 || hostName(items[0]) != "vps" || hostName(items[1]) != "vps" {
		t.Errorf("focused on vps, listed %v", items)
	}
	// Volumes and the rest come from the focused host.
	if _, _, err := m.Volumes(t.Context()); err != nil || !slices.Contains(vps.actions, "volumes ") || slices.Contains(home.actions, "volumes ") {
		t.Errorf("Volumes: %v; home did %v, vps did %v", err, home.actions, vps.actions)
	}
}

func TestMultiClientLeavesOutDownHosts(t *testing.T) {
	home := &fakeClient{containers: []container.Summary{ctr("aaa", "api", "")}}
	m := fakeHosts(t, []string{"home", "vps"}, map[string]dockerClient{"home": home}, map[string]error{"vps": errors.New("ssh: connect to host vps port 22: Connection timed out")})

	if err := m.Ping(t.Context()); err != nil {
		t.Errorf("Ping with one host up = %v, want nil", err)
	}
	items, err := m.Containers(t.Context(), true)
	if err != nil || len(items) != 1 {
		t.Fatalf("Containers = %v, %v; want home's one container", items, err)
	}
	states := m.states()
	if !states[0].up || states[1].up || states[1].err == nil {
		t.Errorf("states = %+v", states)
	}

	// A host that fails a listing is left out until a probe reaches it.
	home.pingErr = nil
	m.hosts[0].setState(errors.New("connection refused"))
	if _, err := m.Containers(t.Context(), true); err == nil {
		t.Error("Containers with no host up succeeded")
	}
	if err := m.Ping(t.Context()); err != nil {
		t.Fatal(err)
	}
	if items, err := m.Containers(t.Context(), true); err != nil || len(items) != 1 {
		t.Errorf("after the probe, Containers = %v, %v", items, err)
	}
}

func TestMultiClientEventsCarryTheirHost(t *testing.T) {
	home := eventsFake{&fakeClient{}, make(chan docker.EventUpdate, 1)}
	vps := eventsFake{&fakeClient{}, make(chan docker.EventUpdate, 1)}
	m := fakeHosts(t, []string{"home", "vps"}, map[string]dockerClient{"home": home, "vps": vps}, nil)
	ctx, cancel := context.WithCancel(t.Context())
	ch := m.WatchEvents(ctx)
	home.events <- docker.EventUpdate{Event: docker.ContainerEvent{ID: "aaa", Action: "start"}}
	vps.events <- docker.EventUpdate{Err: errors.New("EOF")}
	got := map[string]docker.EventUpdate{}
	for range 2 {
		select {
		case u := <-ch:
			got[u.Event.Host] = u
		case <-time.After(2 * time.Second):
			t.Fatal("no event")
		}
	}
	if got["home"].Event.ID != "aaa" || got["vps"].Err == nil || got["vps"].Err.Error() != "vps: EOF" {
		t.Errorf("events = %+v", got)
	}
	cancel()
	select {
	case _, ok := <-ch:
		if ok {
			t.Error("event channel open after cancel")
		}
	case <-time.After(2 * time.Second):
		t.Error("event channel not closed after cancel")
	}
}

func TestHostNames(t *testing.T) {
	got := HostsFromEndpoints([]string{"ssh://me@nas:2222/run/podman/podman.sock", "unix:///var/run/docker.sock", "tcp://10.0.0.5:2376", "ssh://other@nas"})
	var names []string
	for _, h := range got {
		names = append(names, h.Name)
	}
	if want := []string{"nas", "local", "10.0.0.5", "nas-2"}; !slices.Equal(names, want) {
		t.Errorf("names = %v, want %v", names, want)
	}
	cfg := HostsFromConfig([]config.Host{{Context: "colima"}, {Name: "vps", Host: "ssh://root@203.0.113.7"}, {Host: "ssh://me@nas"}})
	if cfg[0] != (HostSpec{Name: "colima", Context: "colima"}) || cfg[1].Name != "vps" || cfg[2].Name != "nas" {
		t.Errorf("from config = %+v", cfg)
	}
}

func TestAppWithSeveralHosts(t *testing.T) {
	home := &fakeClient{containers: []container.Summary{ctr("aaa", "api", "shop")}}
	vps := &fakeClient{containers: []container.Summary{ctr("bbb", "api", "shop")}}
	m := fakeHosts(t, []string{"home", "vps"}, map[string]dockerClient{"home": home, "vps": vps}, nil)
	a := newApp(t.Context(), m)
	a.resize(120, 30)
	a.daemon.connected = true
	load := func() {
		items, err := m.Containers(t.Context(), true)
		a.Update(containersMsg{items: items, err: err})
	}
	load()

	view := ansi.Strip(a.render())
	if !strings.Contains(view, "hosts: ● home  ● vps · showing all (H)") {
		t.Errorf("no host strip:\n%s", view)
	}
	if !strings.Contains(view, "HOST") || !strings.Contains(view, "home") || !strings.Contains(view, "vps") {
		t.Errorf("no HOST column:\n%s", view)
	}

	press(a, "4")
	if p := a.tabs[3].(*ProjectsView); len(p.items) != 2 {
		t.Fatalf("Projects lists %d projects; the two hosts' shop projects should stay apart", len(p.items))
	}

	press(a, "1", "H")
	if m.focusIndex() != 0 || !strings.Contains(a.flash, "showing home only") {
		t.Errorf("H: focus %d, flash %q", m.focusIndex(), a.flash)
	}
	load()
	if got := a.containers().items; len(got) != 1 || got[0].ID != "aaa" {
		t.Errorf("showing home, Containers lists %v", got)
	}
	press(a, "H", "H")
	if m.focusIndex() != -1 {
		t.Errorf("H three times: focus %d, want all", m.focusIndex())
	}

	// Compose and shells run against the container's own daemon.
	vps.cliEnv = []string{"DOCKER_HOST=ssh://vps"}
	c, err := a.clientFor("bbb")
	if err != nil || !slices.Equal(c.CLIEnvironment(), vps.cliEnv) {
		t.Errorf("clientFor(bbb) = %v, %v", c, err)
	}
}

// BenchmarkNavigationFrameHosts is BenchmarkNavigationFrame on Containers
// with three hosts: the HOST column and the host strip.
func BenchmarkNavigationFrameHosts(b *testing.B) {
	names := []string{"laptop", "nas", "vps"}
	clients := map[string]dockerClient{}
	for _, n := range names {
		clients[n] = &fakeClient{}
	}
	m := fakeHosts(b, names, clients, nil)
	a := newTestApp()
	a.ctx = b.Context()
	a.showHosts(m)
	a.daemon.connected = true
	items := make([]container.Summary, 1000)
	for i := range items {
		items[i] = composeContainer(fmt.Sprintf("web-%04d", i), fmt.Sprintf("project-%03d", i/10), "web", "running")
		items[i].Labels[hostLabel] = names[i%len(names)]
	}
	for _, tab := range a.tabs {
		tab.Update(containersMsg{items: items})
	}
	a.resize(140, 40)
	for range 100 {
		a.handleKey(key("j"))
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		direction := "j"
		if i%20 >= 10 {
			direction = "k"
		}
		a.handleKey(key(direction))
		a.View()
		i++
	}
}
