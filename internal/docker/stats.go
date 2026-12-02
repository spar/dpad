package docker

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/client"

	"github.com/spar/dpad/internal/debuglog"
)

// Stats is a computed resource-usage sample for one container.
type Stats struct {
	ID         string
	Name       string
	CPUPercent float64
	MemUsage   uint64
	// MemNoCache leaves out all page cache, not just the inactive part
	// MemUsage drops, so it compares with the host's MemTotal - MemAvailable,
	// which counts cache as available.
	MemNoCache uint64
	MemLimit   uint64
	MemPercent float64
	NetRx      uint64
	NetTx      uint64
	BlockRead  uint64
	BlockWrite uint64
	PIDs       uint64
}

// StatsUpdate reports a fresh sample, a retrying stream (Unavailable), or a
// container removed from the running set (Gone).
type StatsUpdate struct {
	Stats       Stats
	Rates       Rates
	Gone        bool
	Generation  uint64
	SampledAt   time.Time
	Unavailable bool
	Err         error
}

// Calc derives display values from a raw stats response, using the same
// formulas as `docker stats` except for CPU; see cpuPercent.
func Calc(id, name string, s *container.StatsResponse) Stats {
	st := Stats{ID: id, Name: name, PIDs: s.PidsStats.Current, CPUPercent: cpuPercent(s)}

	st.MemUsage = memUsageNoCache(s.MemoryStats)
	st.MemNoCache = memUsageNoFileCache(s.MemoryStats)
	st.MemLimit = s.MemoryStats.Limit
	if st.MemLimit != 0 {
		st.MemPercent = float64(st.MemUsage) / float64(st.MemLimit) * 100
	}

	for _, n := range s.Networks {
		st.NetRx += n.RxBytes
		st.NetTx += n.TxBytes
	}
	for _, e := range s.BlkioStats.IoServiceBytesRecursive {
		switch {
		case strings.EqualFold(e.Op, "read"):
			st.BlockRead += e.Value
		case strings.EqualFold(e.Op, "write"):
			st.BlockWrite += e.Value
		}
	}
	return st
}

// minCPUWindow is the shortest gap between two samples that gives a usable
// CPU figure.
const minCPUWindow = 100 * time.Millisecond

// cpuPercent is the container's CPU time over the wall time between the two
// samples, as a percentage of one core. docker stats divides by the host's
// CPU time instead, which is the same on Docker, but Podman before 6.2 leaves
// idle time out of it and the result runs high. A window too short to measure
// gives 0; a response without timestamps falls back to docker's formula.
func cpuPercent(s *container.StatsResponse) float64 {
	cpuDelta := float64(s.CPUStats.CPUUsage.TotalUsage) - float64(s.PreCPUStats.CPUUsage.TotalUsage)
	// A stream's first record has no previous sample (PreCPUStats is zero), so
	// its "delta" would be the container's lifetime; report 0 until there is one.
	if s.PreCPUStats.CPUUsage.TotalUsage == 0 || cpuDelta <= 0 {
		return 0
	}
	if !s.PreRead.IsZero() {
		window := s.Read.Sub(s.PreRead)
		if window < minCPUWindow {
			return 0
		}
		return cpuDelta / float64(window.Nanoseconds()) * 100
	}
	sysDelta := float64(s.CPUStats.SystemUsage) - float64(s.PreCPUStats.SystemUsage)
	cpus := float64(s.CPUStats.OnlineCPUs)
	if cpus == 0 {
		cpus = float64(len(s.CPUStats.CPUUsage.PercpuUsage))
	}
	if s.PreCPUStats.SystemUsage == 0 || sysDelta <= 0 {
		return 0
	}
	return cpuDelta / sysDelta * cpus * 100
}

// memUsageNoCache subtracts page cache like the docker CLI does
// (total_inactive_file on cgroup v1, inactive_file on cgroup v2).
func memUsageNoCache(m container.MemoryStats) uint64 {
	if v, ok := m.Stats["total_inactive_file"]; ok && v < m.Usage {
		return m.Usage - v
	}
	if v := m.Stats["inactive_file"]; v < m.Usage {
		return m.Usage - v
	}
	return m.Usage
}

// memUsageNoFileCache subtracts all page cache: total_cache on cgroup v1,
// file on cgroup v2.
func memUsageNoFileCache(m container.MemoryStats) uint64 {
	for _, k := range []string{"total_cache", "file"} {
		if v, ok := m.Stats[k]; ok {
			return m.Usage - min(v, m.Usage)
		}
	}
	return memUsageNoCache(m)
}

// maxSnapshotRequests caps concurrent stats requests in StatsSnapshot, so a
// host with hundreds of containers doesn't get hundreds at once.
const maxSnapshotRequests = 16

// StatsSnapshot collects one sample (with a previous sample for CPU deltas)
// from every running container, a bounded number at a time.
func (c *Client) StatsSnapshot(ctx context.Context) ([]Stats, error) {
	list, err := c.Containers(ctx, false)
	if err != nil {
		return nil, err
	}
	out := make([]Stats, len(list))
	var wg sync.WaitGroup
	sem := make(chan struct{}, maxSnapshotRequests)
	for i, ctr := range list {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			name := ContainerName(ctr.Names)
			out[i] = Stats{ID: ctr.ID, Name: name}
			raw, err := c.statsSample(ctx, ctr.ID)
			if err != nil {
				return
			}
			if raw.PreRead.IsZero() || raw.Read.Sub(raw.PreRead) < minCPUWindow {
				// Podman answers a one-shot request without a usable previous
				// sample; measure over a second ourselves.
				if raw, err = c.resample(ctx, ctr.ID, raw); err != nil {
					return
				}
			}
			out[i] = Calc(ctr.ID, name, &raw)
		})
	}
	wg.Wait()
	return out, nil
}

func (c *Client) statsSample(ctx context.Context, id string) (container.StatsResponse, error) {
	var raw container.StatsResponse
	res, err := c.api.ContainerStats(ctx, id, client.ContainerStatsOptions{IncludePreviousSample: true})
	if err != nil {
		return raw, err
	}
	defer res.Body.Close()
	err = json.NewDecoder(res.Body).Decode(&raw)
	return raw, err
}

// snapshotWindow is how long resample waits between its two samples, like
// the daemon's own one-shot wait.
var snapshotWindow = time.Second

// resample takes a second sample after snapshotWindow and returns it with
// first as its previous sample.
func (c *Client) resample(ctx context.Context, id string, first container.StatsResponse) (container.StatsResponse, error) {
	select {
	case <-ctx.Done():
		return first, ctx.Err()
	case <-time.After(snapshotWindow):
	}
	next, err := c.statsSample(ctx, id)
	if err != nil {
		return first, err
	}
	next.PreRead, next.PreCPUStats = first.Read, first.CPUStats
	return next, nil
}

// WatchStats streams stats for all running containers, following containers as
// they start and stop. The channel is closed when ctx is cancelled.
func (c *Client) WatchStats(ctx context.Context) (<-chan StatsUpdate, error) {
	return c.watchStats(ctx, 10*time.Second)
}

func (c *Client) watchStats(ctx context.Context, idleTimeout time.Duration) (<-chan StatsUpdate, error) {
	out := make(chan StatsUpdate, 64)
	var (
		mu sync.Mutex
		// streams maps a container ID to its live stream. A restart replaces
		// the entry while the old stream may still be shutting down, so each
		// stream compares against its own handle before touching the entry.
		streams        = map[string]*statsStream{}
		wg             sync.WaitGroup
		nextGeneration uint64
	)

	start := func(id, name string) {
		mu.Lock()
		defer mu.Unlock()
		if _, ok := streams[id]; ok {
			return
		}
		cctx, cancel := context.WithCancel(ctx)
		nextGeneration++
		h := &statsStream{cancel: cancel, generation: nextGeneration}
		streams[id] = h
		wg.Go(func() {
			delay := resubscribeDelay
			for cctx.Err() == nil {
				attemptCtx, attemptCancel := context.WithCancel(cctx)
				mu.Lock()
				if streams[id] != h {
					mu.Unlock()
					attemptCancel()
					break
				}
				h.attemptCancel, h.lastProgress, h.sourceAt = attemptCancel, time.Now(), time.Time{}
				mu.Unlock()
				err := c.streamStats(attemptCtx, id, name, func(st Stats, rates Rates, at time.Time) bool {
					mu.Lock()
					defer mu.Unlock()
					// Replaced streams must not enqueue samples after a newer stream ends.
					if streams[id] != h {
						return false
					}
					select {
					case out <- StatsUpdate{Stats: st, Rates: rates, Generation: h.generation, SampledAt: at}:
						if at.IsZero() || h.sourceAt.IsZero() || at.After(h.sourceAt) {
							h.lastProgress = time.Now()
							h.sourceAt = at
						}
						delay = resubscribeDelay
						return true
					case <-ctx.Done():
						return false
					}
				})
				if attemptCtx.Err() != nil && cctx.Err() == nil {
					err = errors.New("stats stream timed out")
				}
				attemptCancel()
				if cctx.Err() != nil {
					break
				}
				mu.Lock()
				if streams[id] != h {
					mu.Unlock()
					break
				}
				h.attemptCancel = nil
				debuglog.Warn("stats stream ended", "container", name, "err", err, "retry", delay)
				select {
				case out <- StatsUpdate{Stats: Stats{ID: id, Name: name}, Generation: h.generation, Unavailable: true, Err: err}:
				case <-cctx.Done():
				}
				mu.Unlock()
				timer := time.NewTimer(delay)
				select {
				case <-cctx.Done():
					timer.Stop()
				case <-timer.C:
				}
				if cctx.Err() != nil {
					break
				}
				delay = min(delay*2, maxResubscribeDelay)
				mu.Lock()
				if streams[id] != h {
					mu.Unlock()
					break
				}
				nextGeneration++
				h.generation = nextGeneration
				mu.Unlock()
			}
			cancel()
			mu.Lock()
			defer mu.Unlock()
			if streams[id] == h {
				delete(streams, id)
			}
			if streams[id] != nil {
				return // restarted: the new stream owns the row
			}
			// Sent under mu so a new stream for id can't emit a sample first.
			select {
			case out <- StatsUpdate{Stats: Stats{ID: id, Name: name}, Gone: true, Generation: h.generation}:
			case <-ctx.Done():
			}
		})
	}
	streamIDs := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Collect(maps.Keys(streams))
	}
	stop := func(id string) {
		mu.Lock()
		defer mu.Unlock()
		if h, ok := streams[id]; ok {
			h.cancel()
			delete(streams, id)
		}
	}

	// Start streams for running containers and stop streams for ones that
	// are gone; runs on every (re)subscription to events.
	resync := func() error {
		requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		list, err := c.Containers(requestCtx, false)
		if err != nil {
			return err
		}
		running := make(map[string]bool, len(list))
		for _, ctr := range list {
			running[ctr.ID] = true
			start(ctr.ID, ContainerName(ctr.Names))
		}
		for _, id := range streamIDs() {
			if !running[id] {
				stop(id)
			}
		}
		return nil
	}
	loop, err := c.followEvents(ctx, []events.Action{events.ActionStart, events.ActionDie}, resync, func(m events.Message) {
		switch m.Action {
		case events.ActionStart:
			start(m.Actor.ID, m.Actor.Attributes["name"])
		case events.ActionDie:
			stop(m.Actor.ID)
		}
	})
	if err != nil {
		return nil, err
	}
	wg.Go(func() {
		ticker := time.NewTicker(min(time.Second, idleTimeout/2))
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				mu.Lock()
				for _, h := range streams {
					if h.attemptCancel != nil && now.Sub(h.lastProgress) >= idleTimeout {
						h.attemptCancel()
						h.attemptCancel = nil
					}
				}
				mu.Unlock()
			}
		}
	})
	go func() {
		loop()
		wg.Wait()
		close(out)
	}()
	return out, nil
}

// statsStream is one container's live stats stream in WatchStats.
type statsStream struct {
	cancel        context.CancelFunc
	generation    uint64
	attemptCancel context.CancelFunc
	lastProgress  time.Time
	sourceAt      time.Time
}

func (c *Client) streamStats(ctx context.Context, id, name string, emit func(Stats, Rates, time.Time) bool) error {
	res, err := c.api.ContainerStats(ctx, id, client.ContainerStatsOptions{Stream: true})
	if err != nil {
		return err
	}
	defer res.Body.Close()
	dec := json.NewDecoder(res.Body)
	var tracker rateTracker
	for {
		var raw container.StatsResponse
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		st := Calc(id, name, &raw)
		rates := tracker.update(st, raw.Read, len(raw.Networks), blockRateSources(raw.BlkioStats.IoServiceBytesRecursive))
		if !emit(st, rates, raw.Read) {
			return io.EOF
		}
	}
}

// ContainerName returns the primary name without the leading slash.
func ContainerName(names []string) string {
	if len(names) == 0 {
		return ""
	}
	return strings.TrimPrefix(names[0], "/")
}
