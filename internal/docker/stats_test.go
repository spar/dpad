package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

func TestCalc(t *testing.T) {
	s := &container.StatsResponse{
		CPUStats: container.CPUStats{
			CPUUsage:    container.CPUUsage{TotalUsage: 2_000_000},
			SystemUsage: 20_000_000,
			OnlineCPUs:  4,
		},
		PreCPUStats: container.CPUStats{
			CPUUsage:    container.CPUUsage{TotalUsage: 1_000_000},
			SystemUsage: 10_000_000,
		},
		MemoryStats: container.MemoryStats{
			Usage: 300,
			Limit: 1000,
			Stats: map[string]uint64{"inactive_file": 100},
		},
		Networks: map[string]container.NetworkStats{
			"eth0": {RxBytes: 10, TxBytes: 20},
			"eth1": {RxBytes: 1, TxBytes: 2},
		},
		BlkioStats: container.BlkioStats{IoServiceBytesRecursive: []container.BlkioStatEntry{
			{Op: "Read", Value: 5}, {Op: "write", Value: 7}, {Op: "read", Value: 1},
		}},
		PidsStats: container.PidsStats{Current: 9},
	}
	got := Calc("id", "web", s)

	// cpuDelta/sysDelta * cpus * 100 = 1e6/1e7 * 4 * 100
	if math.Abs(got.CPUPercent-40) > 1e-9 {
		t.Errorf("CPUPercent = %v, want 40", got.CPUPercent)
	}
	if got.MemUsage != 200 || got.MemPercent != 20 {
		t.Errorf("mem = %d (%v%%), want 200 (20%%)", got.MemUsage, got.MemPercent)
	}
	if got.NetRx != 11 || got.NetTx != 22 {
		t.Errorf("net = %d/%d, want 11/22", got.NetRx, got.NetTx)
	}
	if got.BlockRead != 6 || got.BlockWrite != 7 {
		t.Errorf("block = %d/%d, want 6/7", got.BlockRead, got.BlockWrite)
	}
	if got.PIDs != 9 || got.Name != "web" {
		t.Errorf("pids/name = %d/%q", got.PIDs, got.Name)
	}
}

func TestCalcFirstSampleHasNoCPU(t *testing.T) {
	// A stream's first record has an empty PreCPUStats, as the daemon sends it.
	s := &container.StatsResponse{CPUStats: container.CPUStats{
		CPUUsage: container.CPUUsage{TotalUsage: 1_434_910_833_000}, SystemUsage: 14_299_130_000_000, OnlineCPUs: 4,
	}}
	if got := Calc("", "", s); got.CPUPercent != 0 {
		t.Errorf("CPUPercent = %v, want 0 (no previous sample)", got.CPUPercent)
	}
}

func TestMemNoCacheLeavesOutActiveCache(t *testing.T) {
	// A container that read a 1.5G file twice: the cache is active, so the
	// docker stats figure keeps it while the host counts it as available.
	v2 := container.MemoryStats{Usage: 1542, Stats: map[string]uint64{"file": 1501, "active_file": 1501, "inactive_file": 0}}
	if got := Calc("", "", &container.StatsResponse{MemoryStats: v2}); got.MemUsage != 1542 || got.MemNoCache != 41 {
		t.Errorf("cgroup v2: MemUsage %d MemNoCache %d, want 1542 and 41", got.MemUsage, got.MemNoCache)
	}
	v1 := container.MemoryStats{Usage: 500, Stats: map[string]uint64{"total_cache": 300, "total_inactive_file": 200}}
	if got := memUsageNoFileCache(v1); got != 200 {
		t.Errorf("cgroup v1: %d, want 200", got)
	}
	if got := memUsageNoFileCache(container.MemoryStats{Usage: 70}); got != 70 {
		t.Errorf("no stats map: %d, want 70", got)
	}
}

func TestMemUsageCgroupV1(t *testing.T) {
	m := container.MemoryStats{Usage: 500, Stats: map[string]uint64{"total_inactive_file": 200, "inactive_file": 50}}
	if got := memUsageNoCache(m); got != 300 {
		t.Errorf("memUsageNoCache = %d, want 300", got)
	}
}

func TestSplitTimestamp(t *testing.T) {
	ts, text := splitTimestamp("2026-11-10T12:00:00.123456789Z hello world")
	if ts.IsZero() || text != "hello world" {
		t.Errorf("got %v %q", ts, text)
	}
	ts, text = splitTimestamp("no timestamp here")
	if !ts.IsZero() || text != "no timestamp here" {
		t.Errorf("got %v %q", ts, text)
	}
}

func TestCalcCPUOverWallTime(t *testing.T) {
	read := time.Date(2026, 12, 2, 8, 18, 42, 707_000_000, time.UTC)
	// Podman 4.9.3, one busy loop on a 4-core host with other load: its
	// system_cpu_usage leaves out idle time, so docker's formula gave 146.8%.
	s := &container.StatsResponse{
		Read:        read,
		PreRead:     read.Add(-5003 * time.Millisecond),
		CPUStats:    container.CPUStats{CPUUsage: container.CPUUsage{TotalUsage: 4_937_943_644}, SystemUsage: 13_452_940_892, OnlineCPUs: 4},
		PreCPUStats: container.CPUStats{CPUUsage: container.CPUUsage{TotalUsage: 4_005_542}, SystemUsage: 11_569_114},
	}
	if got := Calc("", "", s).CPUPercent; math.Abs(got-98.6) > 0.1 {
		t.Errorf("CPUPercent = %.2f, want about 98.6", got)
	}
	s.PreRead = read.Add(-3 * time.Millisecond)
	if got := Calc("", "", s).CPUPercent; got != 0 {
		t.Errorf("CPUPercent over 3ms = %v, want 0", got)
	}
}

// sampleEngine answers stats requests with samples in turn.
type sampleEngine struct {
	engine
	samples []container.StatsResponse
	calls   int
}

func (e *sampleEngine) ContainerList(context.Context, client.ContainerListOptions) (client.ContainerListResult, error) {
	return client.ContainerListResult{Items: []container.Summary{{ID: "c1", Names: []string{"/web"}}}}, nil
}

func (e *sampleEngine) ContainerStats(context.Context, string, client.ContainerStatsOptions) (client.ContainerStatsResult, error) {
	b, err := json.Marshal(e.samples[min(e.calls, len(e.samples)-1)])
	e.calls++
	return client.ContainerStatsResult{Body: io.NopCloser(bytes.NewReader(b))}, err
}

func TestStatsSnapshotResamplesShortWindow(t *testing.T) {
	old := snapshotWindow
	snapshotWindow = time.Millisecond
	t.Cleanup(func() { snapshotWindow = old })
	t0 := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	sample := func(read time.Time, cpu uint64) container.StatsResponse {
		return container.StatsResponse{
			Read: read, PreRead: read.Add(-3 * time.Millisecond),
			CPUStats:    container.CPUStats{CPUUsage: container.CPUUsage{TotalUsage: cpu}, SystemUsage: 1, OnlineCPUs: 4},
			PreCPUStats: container.CPUStats{CPUUsage: container.CPUUsage{TotalUsage: cpu - 1}, SystemUsage: 1},
		}
	}
	noPrevious := sample(t0, 1_000_000_000)
	noPrevious.PreRead, noPrevious.PreCPUStats = time.Time{}, container.CPUStats{}
	for _, first := range []container.StatsResponse{sample(t0, 1_000_000_000), noPrevious} {
		e := &sampleEngine{samples: []container.StatsResponse{first, sample(t0.Add(time.Second), 1_500_000_000)}}
		got, err := (&Client{api: e}).StatsSnapshot(context.Background())
		if err != nil || len(got) != 1 {
			t.Fatalf("StatsSnapshot = %+v, %v", got, err)
		}
		if e.calls != 2 || math.Abs(got[0].CPUPercent-50) > 1e-9 {
			t.Errorf("calls = %d, CPUPercent = %v; want 2 calls and 50%%", e.calls, got[0].CPUPercent)
		}
	}
}
