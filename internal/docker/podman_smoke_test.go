//go:build podman

package docker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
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

	smokeFiles(ctx, t, c, web.ID)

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

// smokeFiles lists, reads and copies files both ways, through find in the
// container and through Podman's archive endpoints.
func smokeFiles(ctx context.Context, t *testing.T, c *Client, id string) {
	t.Helper()
	hasPasswd := func(entries []FileEntry) bool {
		return slices.ContainsFunc(entries, func(e FileEntry) bool { return e.Name == "passwd" && e.Mode.IsRegular() && e.Size > 0 })
	}
	l, err := c.ListFiles(ctx, id, "/etc", nil)
	if err != nil || l.FromArchive || !hasPasswd(l.Dirs["/etc"]) {
		t.Fatalf("find listing = %+v, %v", l, err)
	}
	tree, err := c.archiveTree(ctx, id, "/etc", nil)
	if err != nil || !hasPasswd(tree["/etc"]) {
		t.Fatalf("archive listing = %+v, %v", tree, err)
	}
	data, size, err := c.ReadFile(ctx, id, "/etc/passwd", 4)
	if err != nil || string(data) != "root" || size <= 4 {
		t.Fatalf("read = %q of %d, %v", data, size, err)
	}
	src := filepath.Join(t.TempDir(), "smoke.txt")
	if err := os.WriteFile(src, []byte("smoke"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CopyTo(ctx, id, src, "/tmp", nil); err != nil {
		t.Fatal(err)
	}
	if data, _, err := c.ReadFile(ctx, id, "/tmp/smoke.txt", 100); err != nil || string(data) != "smoke" {
		t.Fatalf("uploaded file = %q, %v", data, err)
	}
	res, err := c.CopyFrom(ctx, id, "/etc", t.TempDir(), nil)
	if err != nil || res.Files == 0 {
		t.Fatalf("download = %+v, %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(res.To, "passwd")); err != nil {
		t.Fatal(err)
	}
}

// TestPodmanSmokePods needs the smoke-pod pod from the podman CI job, with
// smoke-pod-app running in it.
func TestPodmanSmokePods(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	find := func() Pod {
		t.Helper()
		pods, err := c.Pods(ctx)
		if err != nil {
			t.Fatal(err)
		}
		i := slices.IndexFunc(pods, func(p Pod) bool { return p.Name == "smoke-pod" })
		if i < 0 {
			t.Fatalf("smoke-pod is not listed: %+v", pods)
		}
		return pods[i]
	}
	pod := find()
	items, err := c.Containers(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	app := slices.IndexFunc(items, func(s container.Summary) bool { return ContainerName(s.Names) == "smoke-pod-app" })
	if pod.Status != "Running" || pod.InfraID == "" || !pod.Member(pod.InfraID) || app < 0 || !pod.Member(items[app].ID) {
		t.Fatalf("smoke-pod = %+v", pod)
	}
	if err := c.PodAction(ctx, pod.ID, "stop"); err != nil {
		t.Fatal(err)
	}
	if pod = find(); pod.Status != "Exited" {
		t.Fatalf("after pod stop: %+v", pod)
	}
}
