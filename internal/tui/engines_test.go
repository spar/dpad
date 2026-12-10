package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/client"

	"github.com/spar/dpad/internal/docker"
)

// noDaemon returns the error the Engine API client gives when nothing
// listens on the socket.
func noDaemon(t *testing.T) error {
	t.Helper()
	api, err := client.New(client.WithHost("unix://" + t.TempDir() + "/none.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	_, err = api.Ping(t.Context(), client.PingOptions{})
	if !docker.IsConnectionFailed(err) {
		t.Fatalf("not a connection failure: %v", err)
	}
	return err
}

func TestUnreachableDaemonSuggestsEngines(t *testing.T) {
	searches := 0
	findEngines = func(_ context.Context, failed string) []docker.FoundEngine {
		searches++
		if failed != "unix:///test.sock" {
			t.Errorf("searched for %q", failed)
		}
		return []docker.FoundEngine{
			{Name: "Colima", Detail: "socket at ~/.colima/default/docker.sock", Context: "colima", Host: "unix:///h/.colima/default/docker.sock"},
			{Name: "Podman machine big", Detail: "running", Host: "unix:///tmp/big.sock"},
			{Name: "Rancher Desktop", Detail: "not running", Start: "rdctl start", Context: "rancher-desktop"},
		}
	}
	t.Cleanup(func() { findEngines = docker.FindEngines })

	a := newTestApp()
	a.client = &fakeClient{}
	a.resize(80, 30)
	a.applyDaemonProbe(daemonProbeMsg{generation: a.daemon.generation, err: noDaemon(t)})
	if !a.unreachable() || !a.engines.searching {
		t.Fatal("no engine search after the first failed probe")
	}
	if !strings.Contains(ansi.Strip(a.render()), "Looking for other container engines") {
		t.Fatal(ansi.Strip(a.render()))
	}
	if a.searchEngines() != nil {
		t.Fatal("second search while one runs")
	}
	a.Update(enginesFoundMsg{findEngines(a.ctx, a.client.Endpoint())})
	view := ansi.Strip(a.render())
	for _, want := range []string{
		"No daemon answers at unix:///test.sock",
		"● Colima",
		"press c and pick colima",
		"quit and run dp -H unix:///tmp/big.sock",
		"○ Rancher Desktop",
		"run rdctl start, then press c and pick rancher-desktop",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q in\n%s", want, view)
		}
	}
	for line := range strings.SplitSeq(view, "\n") {
		if ansi.StringWidth(line) > 80 {
			t.Fatalf("line wider than the terminal: %q", line)
		}
	}
	if a.searchEngines() != nil {
		t.Fatal("searched again within 15s")
	}

	a.applyDaemonProbe(daemonProbeMsg{generation: a.daemon.generation})
	if a.unreachable() || strings.Contains(ansi.Strip(a.render()), "No daemon answers") {
		t.Fatal("suggestions stayed after the daemon answered")
	}
	a.applyDaemonProbe(daemonProbeMsg{generation: a.daemon.generation, err: noDaemon(t)})
	if a.unreachable() {
		t.Fatal("a daemon that answered before shows its last lists while reconnecting")
	}
}

func TestEngineSearchSkipsRemoteDaemons(t *testing.T) {
	a := newTestApp()
	a.client = &remoteClient{}
	if a.searchEngines() != nil {
		t.Fatal("looked for local engines after an ssh:// daemon failed")
	}
}

type remoteClient struct{ fakeClient }

func (*remoteClient) Endpoint() string { return "ssh://deploy@staging" }
