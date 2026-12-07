package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/config"
	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortx"
)

func TestStatsHistoryRecentFillsLoneMissingSeconds(t *testing.T) {
	var h statsHistory
	received := time.Unix(1010, 0)
	for _, s := range []struct {
		at  int64
		cpu float64
	}{{1000, 10}, {1002, 30}, {1003, 40}, {1006, 50}, {1008, 60}} {
		h.add(docker.Stats{CPUPercent: s.cpu}, time.Unix(s.at, 0), received)
	}
	cpu, _, present := h.recent(1009, 10)
	wantPresent := []bool{true, true, true, true, false, false, true, true, true, true}
	wantCPU := []float64{10, 10, 30, 40, 0, 0, 50, 50, 60, 60}
	for i := range cpu {
		if present[i] != wantPresent[i] || cpu[i] != wantCPU[i] {
			t.Fatalf("recent = %v %v, want %v %v", cpu, present, wantCPU, wantPresent)
		}
	}
}

func TestContainersShowLiveUsageFromTheStatsStream(t *testing.T) {
	ctx := context.Background()
	stats := NewStatsView(ctx, &fakeClient{}, sortx.CPU, false)
	v := NewContainersView(ctx, &fakeClient{})
	v.usage = stats
	v.SetSize(140, 10)
	v.Update(containersMsg{items: []container.Summary{
		{ID: "a", Names: []string{"/web"}, Image: "nginx", State: container.StateRunning, Status: "Up 2 hours"},
		{ID: "b", Names: []string{"/old"}, Image: "nginx", State: container.StateExited, Status: "Exited (0)"},
	}})
	if v.Focus() != nil || stats.watching {
		t.Fatal("stats should not be watched while the CPU graph is off")
	}
	if strings.Contains(v.View(), "CPU") {
		t.Fatal("CPU column shown while the graph is off")
	}

	v.setGraph(render.GraphBars)
	if v.Focus() == nil || !stats.watching {
		t.Fatal("focusing Containers with a CPU graph should start the stats stream")
	}
	ch := make(chan docker.StatsUpdate)
	stats.Update(statsStartedMsg{ch: ch, generation: stats.watchGen})
	now := time.Now()
	msg := statsSourceBatchMsg{ch: ch, batch: statsBatchMsg{
		{Stats: docker.Stats{ID: "a", Name: "web", CPUPercent: 42, MemUsage: 300 << 20}, SampledAt: now},
	}}
	v.View()
	v.Update(msg)
	stats.Update(msg)
	view := ansi.Strip(v.View())
	for _, want := range []string{"CPU", "MEM", "42.0%", "300M"} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q:\n%s", want, view)
		}
	}
	if !strings.Contains(v.Status(), "CPU 42.0% · MEM 300MiB") {
		t.Errorf("status lacks the totals: %q", v.Status())
	}
	for line := range strings.SplitSeq(view, "\n") {
		if strings.Contains(line, "old") && strings.Contains(line, "%") {
			t.Errorf("stopped container shows usage: %q", line)
		}
	}
}

func TestContainersUsageFitsEightyColumns(t *testing.T) {
	ctx := context.Background()
	stats := NewStatsView(ctx, &fakeClient{}, sortx.CPU, false)
	v := NewContainersView(ctx, &fakeClient{})
	v.usage = stats
	v.setGraph(render.GraphBraille)
	v.SetSize(80, 10)
	v.Update(containersMsg{items: []container.Summary{{
		ID: "a", Names: []string{"/expense-tracker-ollama"}, Image: "ollama/ollama:latest", State: container.StateRunning,
		Status: "Up 34 hours (healthy)", Health: &container.HealthSummary{Status: container.Healthy},
		Ports: []container.PortSummary{{PrivatePort: 11434, Type: "tcp"}},
	}}})
	stats.data["a"] = docker.Stats{ID: "a", CPUPercent: 38.4, MemUsage: 5939 << 20}
	stats.history["a"] = &statsHistory{}
	stats.history["a"].add(stats.data["a"], time.Now(), time.Now())
	v.rowCache = nil
	view := ansi.Strip(v.View())
	for _, want := range []string{"NAME", "CPU", "MEM", "STATE", "UPTIME", "38.4%", "5.8G", "34h"} {
		if !strings.Contains(view, want) {
			t.Errorf("80 columns lack %q:\n%s", want, view)
		}
	}
	for line := range strings.SplitSeq(view, "\n") {
		if w := ansi.StringWidth(line); w > 80 {
			t.Errorf("line is %d wide: %q", w, line)
		}
	}
}

func TestCPUGraphSettingCyclesAndSaves(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("DPAD_CONFIG", path)
	a := newTestApp()
	a.containers().usage = a.tabs[2].(*StatsView)
	a.configure(config.Config{}, nil)
	if got := a.containers().graph; got != defaultCPUGraph {
		t.Fatalf("default graph = %q, want %q", got, defaultCPUGraph)
	}

	press(a, "o")
	a.settings.cur.key = "CPU graph"
	press(a, "enter")
	if got := a.containers().graph; got != render.GraphBars {
		t.Fatalf("enter cycled to %q, want bars", got)
	}
	if !strings.Contains(ansi.Strip(a.render()), "bars") {
		t.Error("settings did not show the new style")
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "cpuGraph: bars") {
		t.Fatalf("config not saved: %q %v", data, err)
	}
	cfg, err := config.Parse(data)
	if err != nil || cfg.CPUGraph != render.GraphBars {
		t.Fatalf("saved config reads back as %q, %v", cfg.CPUGraph, err)
	}

	press(a, "enter", "enter")
	if got := a.containers().graph; got != render.GraphOff {
		t.Fatalf("graph = %q, want off", got)
	}
	data, _ = os.ReadFile(path)
	if cfg, err := config.Parse(data); err != nil || cfg.CPUGraph != render.GraphOff {
		t.Fatalf("off reads back as %q, %v from %q", cfg.CPUGraph, err, data)
	}
}

func TestUnknownCPUGraphFallsBackAndReports(t *testing.T) {
	a := newTestApp()
	a.containers().usage = a.tabs[2].(*StatsView)
	a.configure(config.Config{CPUGraph: "sparkles"}, nil)
	if a.containers().graph != defaultCPUGraph || !a.flashErr || !strings.Contains(a.flash, "sparkles") {
		t.Fatalf("graph %q, flash %q", a.containers().graph, a.flash)
	}
}

func TestContainersShowUptimeFromInspect(t *testing.T) {
	started := time.Now().Add(-(4*24 + 3) * time.Hour).Add(-time.Minute)
	client := &fakeClient{inspect: container.InspectResponse{State: &container.State{
		StartedAt: started.Format(time.RFC3339Nano), FinishedAt: "0001-01-01T00:00:00Z",
	}}}
	v := NewContainersView(context.Background(), client)
	v.SetSize(140, 10)
	cmd := v.Update(containersMsg{items: []container.Summary{
		{ID: "a", Names: []string{"/web"}, Image: "nginx", State: container.StateRunning, Status: "Up 4 days"},
		{ID: "b", Names: []string{"/new"}, Image: "nginx", State: container.StateCreated, Status: "Created"},
	}})
	if view := ansi.Strip(v.View()); !strings.Contains(view, "4d ") || strings.Contains(view, "4d 3h") {
		t.Fatalf("before inspect the uptime should come from the status text:\n%s", view)
	}
	if cmd == nil {
		t.Fatal("no inspect started")
	}
	v.Update(cmd())
	if got := client.actions; len(got) != 1 || got[0] != "inspect a" {
		t.Errorf("inspected %v, want only the running container", got)
	}
	if view := ansi.Strip(v.View()); !strings.Contains(view, "4d 3h") {
		t.Errorf("uptime not from inspect:\n%s", view)
	}

	v.Update(eventsBatchMsg{updates: []docker.EventUpdate{{Event: docker.ContainerEvent{ID: "a", Action: "restart"}}}})
	if _, ok := v.times["a"]; ok {
		t.Error("an event should drop the container's cached start time")
	}
}

func TestContainersGraphsNarrowBelowOneHundredTenColumns(t *testing.T) {
	ctx := context.Background()
	stats := NewStatsView(ctx, &fakeClient{}, sortx.CPU, false)
	v := NewContainersView(ctx, &fakeClient{})
	v.usage = stats
	v.setGraph(render.GraphBars)
	stats.data["a"] = docker.Stats{ID: "a", CPUPercent: 10, MemUsage: 10 << 20, MemLimit: 64 << 20}
	stats.history["a"] = &statsHistory{}
	stats.history["a"].add(stats.data["a"], time.Now(), time.Now())
	for _, tc := range []struct{ width, graph int }{{150, render.GraphWidth}, {80, render.NarrowGraphWidth}} {
		v.SetSize(tc.width, 10)
		cpu, mem := v.usageCells("a", time.Now())
		if w := ansi.StringWidth(cpu); w != tc.graph+7 {
			t.Errorf("%d columns: CPU cell is %d wide, want %d", tc.width, w, tc.graph+7)
		}
		if w := ansi.StringWidth(mem); w != tc.graph+6 {
			t.Errorf("%d columns: MEM cell is %d wide, want %d", tc.width, w, tc.graph+6)
		}
	}
}

// A stats tick redraws the CPU and MEM cells of rows on screen only; rows
// below get theirs when they scroll into view.
func TestContainersUsageRedrawsOnlyRowsOnScreen(t *testing.T) {
	ctx := context.Background()
	stats := NewStatsView(ctx, &fakeClient{}, sortx.CPU, false)
	v := NewContainersView(ctx, &fakeClient{})
	v.usage = stats
	v.setGraph(render.GraphBars)
	v.SetSize(140, 6)
	items := make([]container.Summary, 20)
	for i := range items {
		items[i] = container.Summary{ID: fmt.Sprintf("c%02d", i), Names: []string{fmt.Sprintf("/web-%02d", i)}, State: container.StateRunning, Status: "Up 2 hours"}
	}
	v.Update(containersMsg{items: items})
	tick := func(cpu float64, ago time.Duration) {
		now := time.Now().Add(-ago)
		for _, c := range items {
			s := docker.Stats{ID: c.ID, CPUPercent: cpu, MemUsage: 64 << 20}
			stats.data[c.ID] = s
			if stats.history[c.ID] == nil {
				stats.history[c.ID] = &statsHistory{}
			}
			stats.history[c.ID].add(s, now, now)
		}
		v.Update(statsTickMsg{})
	}
	tick(11, time.Second)
	if view := ansi.Strip(v.View()); !strings.Contains(view, "11.0%") {
		t.Fatalf("first tick not drawn:\n%s", view)
	}
	drawn := v.drawnGen["c19"]
	tick(22, 0)
	view := ansi.Strip(v.View())
	if !strings.Contains(view, "22.0%") || strings.Contains(view, "11.0%") {
		t.Fatalf("rows on screen not redrawn:\n%s", view)
	}
	if v.drawnGen["c19"] != drawn {
		t.Error("a row off screen was redrawn")
	}
	for range 19 {
		v.HandleKey("j")
	}
	view = ansi.Strip(v.View())
	if !strings.Contains(view, "web-19") || strings.Contains(view, "11.0%") {
		t.Errorf("rows scrolled into view show old usage:\n%s", view)
	}
}
