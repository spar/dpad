//go:build podman

package docker

import (
	"context"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
)

// TestPodmanSmoke runs against a real Podman API socket in DOCKER_HOST, with
// the smoke-web container from the podman CI job already running. Run it with
// go test -tags podman.
func TestPodmanSmoke(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}

	info, err := c.SystemInfo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := info.Components["Podman Engine"]; !ok {
		t.Fatalf("not a Podman engine: components %v", info.Components)
	}

	items, err := c.Containers(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(items, func(s container.Summary) bool { return ContainerName(s.Names) == "smoke-web" })
	if i < 0 || items[i].State != container.StateRunning {
		t.Fatalf("smoke-web is not listed as running: %+v", items)
	}
	web := items[i]

	inspect, err := c.Inspect(ctx, web.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := inspect.NetworkSettings.Networks["smoke"]; !ok {
		t.Fatalf("inspect lacks the smoke network: %v", inspect.NetworkSettings.Networks)
	}

	networks, err := c.Networks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(networks, func(n network.Summary) bool { return n.Name == "smoke" }) {
		t.Fatalf("networks lack smoke: %v", networks)
	}

	stats, err := c.StatsSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s := slices.IndexFunc(stats, func(s Stats) bool { return s.Name == "smoke-web" })
	if s < 0 || stats[s].MemUsage == 0 || stats[s].CPUPercent < 0 {
		t.Fatalf("no usable stats for smoke-web: %+v", stats)
	}

	lines := make(chan LogLine, 64)
	if err := c.Logs(ctx, web.ID, LogOptions{Tail: "all"}, lines); err != nil {
		t.Fatal(err)
	}
	close(lines)
	var logged []string
	for line := range lines {
		logged = append(logged, line.Text)
	}
	if !slices.Contains(logged, "hello from smoke-web") {
		t.Fatalf("logs = %q", logged)
	}

	procs, err := c.Processes(ctx, web.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(procs.Titles, "PID") || len(procs.Rows) == 0 {
		t.Fatalf("top = %+v", procs)
	}
	for _, row := range procs.Rows {
		if len(row) != len(procs.Titles) {
			t.Fatalf("top row has %d fields for %d titles: %q", len(row), len(procs.Titles), row)
		}
	}

	img, err := c.ImageDetails(ctx, web.ImageID)
	if err != nil {
		t.Fatal(err)
	}
	if img.HistoryError != "" || len(img.History) == 0 || !slices.ContainsFunc(img.History, func(h image.HistoryResponseItem) bool { return h.Size > 0 }) {
		t.Fatalf("history = %+v, %q", img.History, img.HistoryError)
	}

	watchCtx, stop := context.WithCancel(ctx)
	defer stop()
	updates := c.WatchEvents(watchCtx)
	for u := range updates {
		if u.Err != nil {
			t.Fatal(u.Err)
		}
		if u.Subscribed {
			break
		}
	}
	if out, err := exec.CommandContext(ctx, "podman", "run", "--rm", "--name", "smoke-event", "docker.io/library/busybox:1.37", "true").CombinedOutput(); err != nil {
		t.Fatalf("podman run: %v: %s", err, out)
	}
	var seen []string
	for u := range updates {
		if u.Err != nil {
			t.Fatal(u.Err)
		}
		if u.Event.Name == "smoke-event" {
			seen = append(seen, u.Event.Action)
			if strings.HasPrefix(u.Event.Action, "start") {
				return
			}
		}
	}
	t.Fatalf("no start event for smoke-event; saw %v", seen)
}
