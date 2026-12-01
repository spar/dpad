package demo

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/docker"
)

func load(t *testing.T) *Client {
	t.Helper()
	b, err := os.ReadFile("../../website/demo/snapshot.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Load(b)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestStopThenStart(t *testing.T) {
	c := load(t)
	ctx := context.Background()
	events := c.WatchEvents(ctx)
	if u := <-events; !u.Subscribed {
		t.Fatalf("first update = %+v, want subscribed", u)
	}
	if err := c.Stop(ctx, "grafana"); err != nil {
		t.Fatal(err)
	}
	in, _ := c.Inspect(ctx, "grafana")
	if in.State.Status != container.StateExited {
		t.Fatalf("state after stop = %s", in.State.Status)
	}
	if u := <-events; u.Event.Action != "kill" || u.Event.Name != "grafana" {
		t.Fatalf("event = %+v", u.Event)
	}
	if err := c.Start(ctx, "grafana"); err != nil {
		t.Fatal(err)
	}
	list, _ := c.Containers(ctx, false)
	for _, ct := range list {
		if ct.Names[0] == "/grafana" && ct.Status != "Up Less than a second" {
			t.Fatalf("status = %q", ct.Status)
		}
	}
}

func TestStatusText(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339Nano) }
	for _, tc := range []struct {
		st   container.State
		want string
	}{
		{container.State{Status: container.StateRunning, StartedAt: ago(3 * time.Hour)}, "Up 3 hours"},
		{container.State{Status: container.StatePaused, Paused: true, StartedAt: ago(time.Hour)}, "Up About an hour (Paused)"},
		{container.State{Status: container.StateExited, ExitCode: 3, FinishedAt: ago(10 * time.Minute)}, "Exited (3) 10 minutes ago"},
		{container.State{Status: container.StateCreated}, "Created"},
	} {
		if got := status(&tc.st, now); got != tc.want {
			t.Errorf("status(%s) = %q, want %q", tc.st.Status, got, tc.want)
		}
	}
}

func TestStatsLoop(t *testing.T) {
	c := load(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ch, err := c.WatchStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []docker.StatsUpdate
	for u := range ch {
		got = append(got, u)
	}
	if len(got) < 5 {
		t.Fatalf("got %d stats updates in 2s", len(got))
	}
}
