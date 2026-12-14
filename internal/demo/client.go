package demo

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/docker/go-units"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"

	"github.com/spar/dpad/internal/docker"
)

// age makes the recorded containers look like they have been up a while.
const age = 3*time.Hour + 12*time.Minute

var errDemo = errors.New("not available in the browser demo")

// Client replays a Snapshot as a live daemon. Container actions change its
// state and emit events, so the demo reacts like the real thing.
type Client struct {
	s     Snapshot
	shift time.Duration

	mu     sync.Mutex
	state  map[string]*container.InspectResponse
	order  []string
	images []image.Summary
	subs   []chan docker.EventUpdate
}

// Load reads a gzipped JSON Snapshot.
func Load(data []byte) (*Client, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	var s Snapshot
	if err := json.NewDecoder(zr).Decode(&s); err != nil {
		return nil, err
	}
	return New(s, time.Now()), nil
}

// New starts a Client whose clock maps the recording onto now.
func New(s Snapshot, now time.Time) *Client {
	c := &Client{s: s, shift: now.Sub(s.RecordedAt), state: map[string]*container.InspectResponse{}, images: slices.Clone(s.Images)}
	for _, ct := range s.Containers {
		in := s.Inspect[ct.ID]
		if in.State != nil {
			st := *in.State
			st.StartedAt = c.at(st.StartedAt, age)
			st.FinishedAt = c.at(st.FinishedAt, age)
			in.State = &st
		}
		in.Created = c.at(in.Created, age)
		c.state[ct.ID] = &in
		c.order = append(c.order, ct.ID)
	}
	return c
}

// at moves a recorded RFC 3339 time to the same moment relative to now,
// minus extra.
func (c *Client) at(ts string, extra time.Duration) string {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil || t.IsZero() || t.Year() < 2000 {
		return ts
	}
	return t.Add(c.shift - extra).UTC().Format(time.RFC3339Nano)
}

func (c *Client) ConnectionLabel() string    { return "homelab" }
func (c *Client) Endpoint() string           { return "ssh://sam@homelab" }
func (c *Client) CLIEnvironment() []string   { return nil }
func (c *Client) Close() error               { return nil }
func (c *Client) Ping(context.Context) error { return nil }

// The recording is of Docker, which has no pods.
func (c *Client) Pods(context.Context) ([]docker.Pod, error)      { return nil, nil }
func (c *Client) PodAction(context.Context, string, string) error { return errors.ErrUnsupported }

func (c *Client) Containers(_ context.Context, all bool) ([]container.Summary, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	var out []container.Summary
	for _, rec := range c.s.Containers {
		in, ok := c.state[rec.ID]
		if !ok {
			continue
		}
		ct := rec
		ct.State = in.State.Status
		ct.Status = status(in.State, now)
		if t, err := time.Parse(time.RFC3339Nano, in.Created); err == nil {
			ct.Created = t.Unix()
		}
		if ct.Health != nil && in.State.Health != nil {
			h := *ct.Health
			h.Status = in.State.Health.Status
			ct.Health = &h
		}
		if all || ct.State == container.StateRunning || ct.State == container.StatePaused {
			out = append(out, ct)
		}
	}
	return out, nil
}

// status writes the STATUS column the way the daemon does.
func status(st *container.State, now time.Time) string {
	started, _ := time.Parse(time.RFC3339Nano, st.StartedAt)
	finished, _ := time.Parse(time.RFC3339Nano, st.FinishedAt)
	switch st.Status {
	case container.StateRunning, container.StatePaused:
		s := "Up " + units.HumanDuration(now.Sub(started))
		switch {
		case st.Paused:
			s += " (Paused)"
		case st.Health != nil && st.Health.Status == container.Starting:
			s += " (health: starting)"
		case st.Health != nil && st.Health.Status != container.NoHealthcheck:
			s += " (" + string(st.Health.Status) + ")"
		}
		return s
	case container.StateRestarting:
		return fmt.Sprintf("Restarting (%d) %s ago", st.ExitCode, units.HumanDuration(now.Sub(finished)))
	case container.StateExited:
		return fmt.Sprintf("Exited (%d) %s ago", st.ExitCode, units.HumanDuration(now.Sub(finished)))
	case container.StateCreated:
		return "Created"
	}
	return string(st.Status)
}

func (c *Client) Inspect(_ context.Context, id string) (container.InspectResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	in, ok := c.find(id)
	if !ok {
		return container.InspectResponse{}, fmt.Errorf("no such container: %s", id)
	}
	out := *in
	st := *in.State
	out.State = &st
	return out, nil
}

// find resolves a full ID, a prefix or a name.
func (c *Client) find(id string) (*container.InspectResponse, bool) {
	for _, k := range c.order {
		in, ok := c.state[k]
		if ok && (strings.HasPrefix(k, id) || strings.TrimPrefix(in.Name, "/") == id) {
			return in, true
		}
	}
	return nil, false
}

func (c *Client) Images(context.Context) ([]image.Summary, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.images), nil
}

func (c *Client) ImageDetails(_ context.Context, id string) (docker.ImageInfo, error) {
	for k, v := range c.s.ImageDetails {
		if strings.HasPrefix(k, id) || strings.HasPrefix(strings.TrimPrefix(k, "sha256:"), id) || slices.Contains(v.Image.RepoTags, id) {
			return v, nil
		}
	}
	return docker.ImageInfo{}, fmt.Errorf("no such image: %s", id)
}

func (c *Client) ImageConfig(ctx context.Context, id string) ([]string, map[string]string, error) {
	info, err := c.ImageDetails(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	return c.s.ImageEnv[info.Image.ID], c.s.ImageLabels[info.Image.ID], nil
}

func (c *Client) RemoveImage(_ context.Context, r docker.ImageRemoval) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, in := range c.state {
		if in.Image == r.ID && !r.UntagOnly {
			return fmt.Errorf("image is in use by container %s", strings.TrimPrefix(in.Name, "/"))
		}
	}
	c.images = slices.DeleteFunc(c.images, func(im image.Summary) bool {
		if r.UntagOnly && im.ID == r.ID {
			im.RepoTags = slices.DeleteFunc(im.RepoTags, func(t string) bool { return t == r.Reference })
			return false
		}
		return im.ID == r.ID
	})
	return nil
}

func (c *Client) Networks(context.Context) ([]network.Summary, error) {
	return c.s.Networks, nil
}

func (c *Client) Network(_ context.Context, id string) (network.Inspect, error) {
	for k, v := range c.s.Network {
		if strings.HasPrefix(k, id) || v.Name == id {
			return v, nil
		}
	}
	return network.Inspect{}, fmt.Errorf("network %s not found", id)
}

func (c *Client) Volumes(context.Context) ([]volume.Volume, []string, error) {
	return c.s.Volumes, nil, nil
}

func (c *Client) Volume(_ context.Context, name string) (volume.Volume, error) {
	for _, v := range c.s.Volumes {
		if v.Name == name {
			return v, nil
		}
	}
	return volume.Volume{}, fmt.Errorf("get %s: no such volume", name)
}

func (c *Client) SystemInfo(context.Context) (docker.SystemInfo, error) { return c.s.System, nil }
func (c *Client) DiskUsage(context.Context) (docker.DiskUsage, error)   { return c.s.Disk, nil }

func (c *Client) PruneTargets(_ context.Context, kind docker.PruneKind, all bool) ([]docker.PruneTarget, error) {
	return slices.Clone(c.s.Prune[fmt.Sprintf("%s all=%t", kind, all)]), nil
}

func (c *Client) PruneOne(_ context.Context, kind docker.PruneKind, t docker.PruneTarget) error {
	time.Sleep(150 * time.Millisecond)
	if kind == docker.PruneContainers || t.Kind == docker.PruneContainers {
		c.mu.Lock()
		delete(c.state, t.ID)
		c.mu.Unlock()
	}
	return nil
}

func (c *Client) PruneBuildCache(context.Context) ([]string, uint64, error) {
	return nil, 0, nil
}

// CheckImageUpdate reports every image as current: the demo has no registry.
func (c *Client) CheckImageUpdate(context.Context, string, string) docker.ImageUpdate {
	return docker.ImageUpdate{State: docker.UpToDate}
}

// Processes is not recorded: the snapshot has no docker top output.
func (c *Client) Processes(context.Context, string) (docker.Processes, error) {
	return docker.Processes{}, errDemo
}

// Files are not recorded: the snapshot has no container file systems.

func (c *Client) ListFiles(context.Context, string, string, *atomic.Int64) (docker.Listing, error) {
	return docker.Listing{}, errDemo
}

func (c *Client) ResolvePath(context.Context, string, string) (string, container.PathStat, error) {
	return "", container.PathStat{}, errDemo
}

func (c *Client) ReadFile(context.Context, string, string, int64) ([]byte, int64, error) {
	return nil, 0, errDemo
}

func (c *Client) CopyFrom(context.Context, string, string, string, *atomic.Int64) (docker.CopyResult, error) {
	return docker.CopyResult{}, errDemo
}

func (c *Client) CopyTo(context.Context, string, string, string, *atomic.Int64) (docker.CopyResult, error) {
	return docker.CopyResult{}, errDemo
}

func (c *Client) HelperImage(context.Context) (string, error) { return "", errDemo }

func (c *Client) PullImage(context.Context, string, *atomic.Int64) error { return errDemo }

func (c *Client) StartVolumeHelper(context.Context, string, string, bool) (string, func(), error) {
	return "", nil, errDemo
}

// PortURL points at localhost: the demo's daemon is pretend-local.
func (c *Client) PortURL(_ context.Context, p docker.WebPort, _ bool) (string, error) {
	return "http://localhost:" + strconv.Itoa(int(p.Public)), nil
}

func (c *Client) RemoteHost() string { return "" }

func (c *Client) Tunnel(docker.WebPort) (string, bool) { return "", false }

func (c *Client) CloseTunnel(docker.WebPort) bool { return false }

func (c *Client) Output(_ context.Context, id string, cmd []string) ([]byte, error) {
	if b, ok := c.s.Output[OutputKey(id, cmd)]; ok {
		return b, nil
	}
	return nil, errDemo
}

// Container actions.

func (c *Client) Start(_ context.Context, id string) error {
	return c.act(id, 400*time.Millisecond, func(st *container.State) []string {
		switch {
		case st.Paused:
			st.Paused, st.Status = false, container.StateRunning
			return []string{"unpause"}
		case st.Status == container.StateRunning:
			return nil
		}
		c.run(st)
		return []string{"start"}
	})
}

func (c *Client) Stop(_ context.Context, id string) error {
	return c.act(id, 900*time.Millisecond, func(st *container.State) []string {
		if st.Status != container.StateRunning {
			return nil
		}
		c.exit(st, 0)
		return []string{"kill", "die", "stop"}
	})
}

func (c *Client) Kill(_ context.Context, id string) error {
	return c.act(id, 200*time.Millisecond, func(st *container.State) []string {
		c.exit(st, 137)
		return []string{"kill", "die"}
	})
}

func (c *Client) Restart(_ context.Context, id string) error {
	return c.act(id, 1200*time.Millisecond, func(st *container.State) []string {
		c.run(st)
		return []string{"kill", "die", "stop", "start", "restart"}
	})
}

func (c *Client) Pause(_ context.Context, id string) error {
	return c.act(id, 150*time.Millisecond, func(st *container.State) []string {
		if st.Paused {
			st.Paused, st.Status = false, container.StateRunning
			return []string{"unpause"}
		}
		st.Paused, st.Status = true, container.StatePaused
		return []string{"pause"}
	})
}

func (c *Client) Remove(_ context.Context, id string) error {
	c.mu.Lock()
	in, ok := c.find(id)
	if ok && in.State.Status == container.StateRunning {
		c.mu.Unlock()
		return fmt.Errorf("cannot remove container %s: container is running", strings.TrimPrefix(in.Name, "/"))
	}
	if ok {
		delete(c.state, in.ID)
	}
	c.mu.Unlock()
	if !ok {
		return fmt.Errorf("no such container: %s", id)
	}
	c.emit(in, "destroy")
	return nil
}

func (c *Client) run(st *container.State) {
	st.Status, st.Running, st.Paused, st.Restarting, st.ExitCode = container.StateRunning, true, false, false, 0
	st.StartedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if st.Health != nil {
		st.Health.Status = container.Healthy
	}
}

func (c *Client) exit(st *container.State, code int) {
	st.Status, st.Running, st.Paused, st.Restarting, st.ExitCode = container.StateExited, false, false, false, code
	st.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
}

// act applies change after delay, as a daemon would take a moment.
func (c *Client) act(id string, delay time.Duration, change func(*container.State) []string) error {
	time.Sleep(delay)
	c.mu.Lock()
	in, ok := c.find(id)
	var actions []string
	if ok {
		actions = change(in.State)
	}
	c.mu.Unlock()
	if !ok {
		return fmt.Errorf("no such container: %s", id)
	}
	c.emit(in, actions...)
	return nil
}

func (c *Client) emit(in *container.InspectResponse, actions ...string) {
	c.mu.Lock()
	subs := slices.Clone(c.subs)
	c.mu.Unlock()
	labels := map[string]string{}
	img := ""
	if in.Config != nil {
		labels, img = in.Config.Labels, in.Config.Image
	}
	for _, a := range actions {
		ev := docker.ContainerEvent{
			At: time.Now(), ID: in.ID, Name: strings.TrimPrefix(in.Name, "/"), Action: a, Image: img,
			Project: labels["com.docker.compose.project"], Service: labels["com.docker.compose.service"],
		}
		if a == "die" {
			ev.ExitCode = strconv.Itoa(in.State.ExitCode)
		}
		for _, s := range subs {
			select {
			case s <- docker.EventUpdate{Event: ev}:
			default:
			}
		}
	}
}

func (c *Client) running(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	in, ok := c.state[id]
	return ok && in.State.Status == container.StateRunning
}
