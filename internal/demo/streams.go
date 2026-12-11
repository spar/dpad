package demo

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/sortslice"
)

// gap is the pause between two recorded moments, kept within bounds so a
// replay neither stalls nor floods.
func gap(a, b time.Time, lo, hi time.Duration) time.Duration {
	return min(max(b.Sub(a), lo), hi)
}

func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// WatchStats loops the recorded stats. Counters keep growing across loops so
// rates stay positive, and stopped containers fall silent.
func (c *Client) WatchStats(ctx context.Context) (<-chan docker.StatsUpdate, error) {
	out := make(chan docker.StatsUpdate, 64)
	rec := slices.Clone(c.s.Stats)
	sortslice.Stable(rec, func(a, b docker.StatsUpdate) int { return a.SampledAt.Compare(b.SampledAt) })
	first, last := map[string]docker.Stats{}, map[string]docker.Stats{}
	for _, u := range rec {
		if _, ok := first[u.Stats.ID]; !ok {
			first[u.Stats.ID] = u.Stats
		}
		last[u.Stats.ID] = u.Stats
	}
	go func() {
		defer close(out)
		if len(rec) == 0 {
			<-ctx.Done()
			return
		}
		gone := map[string]bool{}
		for loop := uint64(0); ; loop++ {
			for i, u := range rec {
				if i > 0 && !sleep(ctx, gap(rec[i-1].SampledAt, u.SampledAt, 0, time.Second)) {
					return
				}
				id := u.Stats.ID
				if !c.running(id) {
					if !gone[id] {
						gone[id] = true
						out <- docker.StatsUpdate{Stats: docker.Stats{ID: id, Name: u.Stats.Name}, Gone: true, Generation: u.Generation, SampledAt: time.Now()}
					}
					continue
				}
				gone[id] = false
				d, f := last[id], first[id]
				n := loop
				u.Stats.NetRx += n * (d.NetRx - f.NetRx)
				u.Stats.NetTx += n * (d.NetTx - f.NetTx)
				u.Stats.BlockRead += n * (d.BlockRead - f.BlockRead)
				u.Stats.BlockWrite += n * (d.BlockWrite - f.BlockWrite)
				u.SampledAt = time.Now()
				select {
				case out <- u:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

// WatchHost loops the recorded host samples the same way.
func (c *Client) WatchHost(ctx context.Context, _, _ string) (<-chan docker.HostUpdate, error) {
	rec := c.s.Host
	if len(rec) < 2 {
		return nil, docker.ErrNoHostStats
	}
	out := make(chan docker.HostUpdate)
	go func() {
		defer close(out)
		f, l := rec[0], rec[len(rec)-1]
		for loop := uint64(0); ; loop++ {
			for i, s := range rec {
				if i > 0 && !sleep(ctx, gap(rec[i-1].At, s.At, 200*time.Millisecond, 3*time.Second)) {
					return
				}
				s.CPUBusy += loop * (l.CPUBusy - f.CPUBusy)
				s.CPUTotal += loop * (l.CPUTotal - f.CPUTotal)
				s.NetRx += loop * (l.NetRx - f.NetRx)
				s.NetTx += loop * (l.NetTx - f.NetTx)
				s.Uptime += age + time.Duration(loop)*l.At.Sub(f.At) + time.Since(c.s.RecordedAt.Add(c.shift))
				s.At = time.Now()
				select {
				case out <- docker.HostUpdate{Sample: s}:
				case <-ctx.Done():
					return
				}
			}
		}
	}()
	return out, nil
}

// WatchEvents sends events for the visitor's actions, and replays the
// recorded events of containers that keep restarting on their own.
func (c *Client) WatchEvents(ctx context.Context) <-chan docker.EventUpdate {
	out := make(chan docker.EventUpdate, 128)
	c.mu.Lock()
	c.subs = append(c.subs, out)
	c.mu.Unlock()
	out <- docker.EventUpdate{Subscribed: true}
	go func() {
		defer func() {
			c.mu.Lock()
			c.subs = slices.DeleteFunc(c.subs, func(s chan docker.EventUpdate) bool { return s == out })
			c.mu.Unlock()
		}()
		rec := c.s.Events
		prev := c.s.RecordedAt.Add(-window)
		for {
			for _, ev := range rec {
				if !sleep(ctx, gap(prev, ev.At, 0, window)) {
					return
				}
				prev = ev.At
				c.mu.Lock()
				in, ok := c.state[ev.ID]
				restarting := ok && in.RestartCount > 0 && in.State.Status != container.StateExited
				c.mu.Unlock()
				if !restarting {
					continue
				}
				ev.At = time.Now()
				select {
				case out <- docker.EventUpdate{Event: ev}:
				default:
				}
			}
			if !sleep(ctx, gap(prev, c.s.RecordedAt, 0, window)) {
				return
			}
			prev = c.s.RecordedAt.Add(-window)
		}
	}()
	return out
}

// window is how long the recorder watches streams.
const window = 90 * time.Second // keep in step with website/demo/record

// Logs sends the recorded tail, then, when following a chatty container,
// keeps replaying its lines with fresh timestamps.
func (c *Client) Logs(ctx context.Context, id string, opts docker.LogOptions, out chan<- docker.LogLine) error {
	c.mu.Lock()
	in, ok := c.find(id)
	c.mu.Unlock()
	if !ok {
		return errDemo
	}
	rec := c.s.Logs[in.ID]
	tail := rec
	if n, err := strconv.Atoi(opts.Tail); err == nil && n < len(rec) {
		tail = rec[len(rec)-n:]
	}
	for _, l := range tail {
		l.Time = l.Time.Add(c.shift)
		select {
		case out <- l:
		case <-ctx.Done():
			return nil
		}
	}
	if !opts.Follow {
		return nil
	}
	if len(rec) < 30 {
		<-ctx.Done()
		return nil
	}
	for {
		for i, l := range rec {
			if i > 0 && !sleep(ctx, gap(rec[i-1].Time, l.Time, 150*time.Millisecond, 3*time.Second)) {
				return nil
			}
			if !c.running(in.ID) {
				continue
			}
			l.Time = time.Now()
			select {
			case out <- l:
			case <-ctx.Done():
				return nil
			}
		}
	}
}
