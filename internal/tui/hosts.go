package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"

	"github.com/spar/dpad/internal/config"
	"github.com/spar/dpad/internal/debuglog"
	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortx"
)

// hostLabel is set on every container a multi-host session lists, to the
// name of the host it runs on.
const hostLabel = "sh.dpad.host"

// HostSpec is one daemon of a multi-host session: a saved Docker context or
// an endpoint such as ssh://me@server.
type HostSpec struct {
	Name, Context, Endpoint string
}

// HostsFromEndpoints names -H endpoints after their host names.
func HostsFromEndpoints(endpoints []string) []HostSpec {
	specs := make([]HostSpec, len(endpoints))
	for i, e := range endpoints {
		specs[i] = HostSpec{Name: endpointName(e), Endpoint: e}
	}
	return uniqueHostNames(specs)
}

// HostsFromContexts names hosts after the contexts they come from.
func HostsFromContexts(names []string) []HostSpec {
	specs := make([]HostSpec, len(names))
	for i, n := range names {
		specs[i] = HostSpec{Name: n, Context: n}
	}
	return uniqueHostNames(specs)
}

// HostsFromConfig reads the hosts: setting.
func HostsFromConfig(hosts []config.Host) []HostSpec {
	specs := make([]HostSpec, len(hosts))
	for i, h := range hosts {
		name := h.Name
		if name == "" {
			name = h.Context
			if h.Host != "" {
				name = endpointName(h.Host)
			}
		}
		specs[i] = HostSpec{Name: name, Context: h.Context, Endpoint: h.Host}
	}
	return uniqueHostNames(specs)
}

// endpointName is the part of an endpoint people call the host by:
// "nas" for ssh://me@nas:2222, "local" for a socket on this machine.
func endpointName(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return endpoint
	}
	if u.Scheme == "unix" || u.Scheme == "npipe" {
		return "local"
	}
	if h := u.Hostname(); h != "" {
		return h
	}
	return endpoint
}

func uniqueHostNames(specs []HostSpec) []HostSpec {
	seen := map[string]int{}
	for i := range specs {
		base := specs[i].Name
		seen[base]++
		if n := seen[base]; n > 1 {
			specs[i].Name = fmt.Sprintf("%s-%d", base, n)
		}
	}
	return specs
}

// connectHost opens a host's client. Prompts are off: the TUI owns the
// terminal, so ssh hosts need an agent or a key without a passphrase.
var connectHost = func(ctx context.Context, h HostSpec) (dockerClient, error) {
	var c *docker.Client
	var err error
	if h.Context != "" {
		c, err = docker.NewForContextBatch(ctx, h.Context)
	} else {
		c, err = docker.NewForHost(ctx, h.Endpoint, true)
	}
	if err != nil {
		return nil, err
	}
	return c, nil
}

// hostConnectTimeout bounds one attempt to open a host's client, which for
// ssh:// includes logging in.
const hostConnectTimeout = 30 * time.Second

// errConnecting is a host's state until its first connection attempt ends.
var errConnecting = errors.New("connecting")

// remoteHost is one daemon of a multiClient. Its client is opened in the
// background and kept: an ssh tunnel restarts itself, so a host that drops
// comes back through the same client.
type remoteHost struct {
	HostSpec
	index int

	mu         sync.Mutex
	c          dockerClient
	connecting chan struct{} // closed when the attempt in flight ends
	tried      bool          // an attempt has ended
	up         bool
	err        error
	// ids, pods and images are what the host's last listing held, so
	// requests for them go to this host.
	ids, pods, images map[string]bool
}

func (h *remoteHost) client() dockerClient {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.c
}

func (h *remoteHost) setState(err error) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	came := err == nil && !h.up
	h.up, h.err = err == nil, err
	return came
}

func (h *remoteHost) owns(set func(*remoteHost) map[string]bool, id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return set(h)[id]
}

// hostState is what the host strip shows about a host.
type hostState struct {
	name       string
	up         bool
	connecting bool
	err        error
}

// multiClient is a dockerClient over several daemons. Containers, pods,
// stats and events are merged, each container labelled with its host, and
// requests about one go to its host. Everything else (images, volumes,
// networks, system) goes to the focused host: the one H picked, or the
// first one up while H shows all.
type multiClient struct {
	ctx    context.Context // bounds background connects
	cancel context.CancelFunc
	hosts  []*remoteHost
	focus  atomic.Int32 // index of the host H picked; -1 for all
	// upGen counts hosts coming up, so the App reloads when one does.
	upGen atomic.Uint64

	mu       sync.Mutex // guards watchers and, with each host's mu, its client being set
	watchers []*hostWatch
}

// hostWatch runs a stream per connected host into one channel.
type hostWatch struct {
	ctx   context.Context
	start func(*remoteHost, dockerClient)
	wg    sync.WaitGroup
}

func newMultiClient(ctx context.Context, specs []HostSpec) *multiClient {
	ctx, cancel := context.WithCancel(ctx)
	m := &multiClient{ctx: ctx, cancel: cancel}
	m.focus.Store(-1)
	for i, s := range specs {
		m.hosts = append(m.hosts, &remoteHost{HostSpec: s, index: i, err: errConnecting})
	}
	for _, h := range m.hosts {
		m.connect(h)
	}
	return m
}

// connect starts opening h's client unless it is open or opening, and
// returns a channel closed when that ends.
func (m *multiClient) connect(h *remoteHost) <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.c != nil {
		done := make(chan struct{})
		close(done)
		return done
	}
	if h.connecting != nil {
		return h.connecting
	}
	done := make(chan struct{})
	h.connecting = done
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(m.ctx, hostConnectTimeout)
		defer cancel()
		c, err := connectHost(ctx, h.HostSpec)
		if err == nil && m.ctx.Err() != nil {
			_ = c.Close()
			c, err = nil, m.ctx.Err()
		}
		if err != nil {
			debuglog.Warn("host not connected", "host", h.Name, "err", err)
		}
		m.mu.Lock()
		h.mu.Lock()
		h.connecting, h.tried = nil, true
		h.up, h.err = err == nil, err
		if err == nil {
			h.c = c
			for _, w := range m.watchers {
				w.wg.Go(func() { w.start(h, c) })
			}
		}
		h.mu.Unlock()
		m.mu.Unlock()
		if err == nil {
			m.upGen.Add(1)
		}
	}()
	return done
}

// firstConnectWait is how long a listing waits for a host's first
// connection: an ssh login is usually quicker, and a slower host's
// containers appear once it connects.
const firstConnectWait = 2 * time.Second

// ready returns h's client for a listing, or nil to leave h out. Only the
// first connection attempt is waited for, and briefly, so a host that is
// down never holds up the others.
func (m *multiClient) ready(ctx context.Context, h *remoteHost) dockerClient {
	h.mu.Lock()
	c, up, tried := h.c, h.up, h.tried
	h.mu.Unlock()
	if c == nil && !tried {
		timer := time.NewTimer(firstConnectWait)
		select {
		case <-m.connect(h):
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
		h.mu.Lock()
		c, up = h.c, h.up
		h.mu.Unlock()
	}
	if c == nil || !up {
		return nil
	}
	return c
}

// listed records a failed listing: the host is left out until a probe
// reaches it again. A listing cut off by its deadline says nothing about
// the host, which may only have waited for the others; probes catch hosts
// that stop answering.
func (m *multiClient) listed(ctx context.Context, h *remoteHost, err error) {
	if err != nil && ctx.Err() == nil && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		h.setState(err)
	}
}

func (m *multiClient) shown(h *remoteHost) bool {
	f := int(m.focus.Load())
	return f < 0 || f == h.index
}

// eachHost runs f for every shown, connected host at once and merges what
// they return. It fails only when no host answered.
func eachHost[T any](ctx context.Context, m *multiClient, f func(context.Context, *remoteHost, dockerClient) ([]T, error)) ([]T, error) {
	var (
		mu       sync.Mutex
		out      []T
		errs     []error
		answered bool
		wg       sync.WaitGroup
	)
	for _, h := range m.hosts {
		if !m.shown(h) {
			continue
		}
		wg.Go(func() {
			c := m.ready(ctx, h)
			if c == nil {
				mu.Lock()
				errs = append(errs, m.hostErr(h))
				mu.Unlock()
				return
			}
			items, err := f(ctx, h, c)
			m.listed(ctx, h, err)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", h.Name, err))
				return
			}
			answered = true
			out = append(out, items...)
		})
	}
	wg.Wait()
	if !answered && len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return out, nil
}

func (m *multiClient) hostErr(h *remoteHost) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.err == nil {
		return fmt.Errorf("%s: not connected", h.Name)
	}
	return fmt.Errorf("%s: %w", h.Name, h.err)
}

func (m *multiClient) Containers(ctx context.Context, all bool) ([]container.Summary, error) {
	return eachHost(ctx, m, func(ctx context.Context, h *remoteHost, c dockerClient) ([]container.Summary, error) {
		items, err := c.Containers(ctx, all)
		if err != nil {
			return nil, err
		}
		items = slices.Clone(items)
		ids, images := make(map[string]bool, len(items)), make(map[string]bool)
		for i := range items {
			labels := make(map[string]string, len(items[i].Labels)+1)
			maps.Copy(labels, items[i].Labels)
			labels[hostLabel] = h.Name
			items[i].Labels = labels
			ids[items[i].ID] = true
			images[items[i].ImageID] = true
		}
		h.mu.Lock()
		if all || h.ids == nil {
			h.ids, h.images = ids, images
		} else {
			for id := range ids {
				h.ids[id] = true
			}
		}
		h.mu.Unlock()
		return items, nil
	})
}

func (m *multiClient) Pods(ctx context.Context) ([]docker.Pod, error) {
	pods, err := eachHost(ctx, m, func(ctx context.Context, h *remoteHost, c dockerClient) ([]docker.Pod, error) {
		pods, err := c.Pods(ctx)
		if err != nil {
			return nil, err
		}
		ids := make(map[string]bool, len(pods))
		for _, p := range pods {
			ids[p.ID] = true
		}
		h.mu.Lock()
		h.pods = ids
		h.mu.Unlock()
		return pods, nil
	})
	if len(pods) == 0 {
		// nil means no host runs Podman.
		return nil, err
	}
	return pods, err
}

func hostIDs(h *remoteHost) map[string]bool    { return h.ids }
func hostPods(h *remoteHost) map[string]bool   { return h.pods }
func hostImages(h *remoteHost) map[string]bool { return h.images }

// owner is the host whose last listing held id, or nil.
func (m *multiClient) owner(set func(*remoteHost) map[string]bool, id string) *remoteHost {
	for _, h := range m.hosts {
		if h.owns(set, id) {
			return h
		}
	}
	return nil
}

// route returns the client of the host running container id.
func (m *multiClient) route(id string) (dockerClient, error) {
	return m.routeIn(hostIDs, "container", id)
}

func (m *multiClient) routeIn(set func(*remoteHost) map[string]bool, kind, id string) (dockerClient, error) {
	if h := m.owner(set, id); h != nil {
		if c := h.client(); c != nil {
			return c, nil
		}
		return nil, m.hostErr(h)
	}
	return nil, fmt.Errorf("%s %s is not on a connected host", kind, render.ShortID(id))
}

// hostClient is the client of the host running container id, for work
// that must run against that daemon, such as Compose or an ssh tunnel.
func (m *multiClient) hostClient(id string) (dockerClient, error) {
	return m.route(id)
}

// focused is the host single-host screens show.
func (m *multiClient) focused() *remoteHost {
	if f := int(m.focus.Load()); f >= 0 {
		return m.hosts[f]
	}
	for _, h := range m.hosts {
		h.mu.Lock()
		up := h.c != nil && h.up
		h.mu.Unlock()
		if up {
			return h
		}
	}
	return m.hosts[0]
}

func (m *multiClient) focusedClient() (dockerClient, error) {
	h := m.focused()
	if c := h.client(); c != nil {
		return c, nil
	}
	return nil, m.hostErr(h)
}

// setFocus picks the host H shows, or all of them for -1.
func (m *multiClient) setFocus(i int) { m.focus.Store(int32(i)) }

func (m *multiClient) focusIndex() int { return int(m.focus.Load()) }

func (m *multiClient) states() []hostState {
	out := make([]hostState, len(m.hosts))
	for i, h := range m.hosts {
		h.mu.Lock()
		out[i] = hostState{name: h.Name, up: h.c != nil && h.up, connecting: h.connecting != nil && !h.tried, err: h.err}
		h.mu.Unlock()
	}
	return out
}

func (m *multiClient) names() []string {
	out := make([]string, len(m.hosts))
	for i, h := range m.hosts {
		out[i] = h.Name
	}
	return out
}

// Ping checks every host at once, connecting those that aren't yet. It
// succeeds when any host answers.
func (m *multiClient) Ping(ctx context.Context) error {
	errs := make([]error, len(m.hosts))
	var wg sync.WaitGroup
	for i, h := range m.hosts {
		wg.Go(func() {
			if h.client() == nil {
				select {
				case <-m.connect(h):
				case <-ctx.Done():
				}
			}
			c := h.client()
			if c == nil {
				errs[i] = m.hostErr(h)
				return
			}
			err := c.Ping(ctx)
			if h.setState(err) {
				m.upGen.Add(1)
			}
			if err != nil {
				errs[i] = fmt.Errorf("%s: %w", h.Name, err)
			}
		})
	}
	wg.Wait()
	if slices.Contains(errs, nil) {
		return nil
	}
	return errs[0]
}

func (m *multiClient) ConnectionLabel() string { return plural(len(m.hosts), "host") }

func (m *multiClient) Close() error {
	m.cancel()
	var errs []error
	for _, h := range m.hosts {
		if c := h.client(); c != nil {
			errs = append(errs, c.Close())
		}
	}
	return errors.Join(errs...)
}

// watch starts start for every host now connected and every one that
// connects later, until ctx ends; then done runs.
func (m *multiClient) watch(ctx context.Context, start func(*remoteHost, dockerClient), done func()) {
	w := &hostWatch{ctx: ctx, start: start}
	m.mu.Lock()
	m.watchers = append(m.watchers, w)
	for _, h := range m.hosts {
		if c := h.client(); c != nil {
			w.wg.Go(func() { start(h, c) })
		}
	}
	m.mu.Unlock()
	go func() {
		<-ctx.Done()
		m.mu.Lock()
		m.watchers = slices.DeleteFunc(m.watchers, func(x *hostWatch) bool { return x == w })
		m.mu.Unlock()
		w.wg.Wait()
		done()
	}()
}

func (m *multiClient) WatchStats(ctx context.Context) (<-chan docker.StatsUpdate, error) {
	out := make(chan docker.StatsUpdate, 64)
	m.watch(ctx, func(h *remoteHost, c dockerClient) {
		// A host's stream only ends early if it couldn't start; try again
		// after a pause.
		for ctx.Err() == nil {
			if ch, err := c.WatchStats(ctx); err != nil {
				debuglog.Warn("host stats", "host", h.Name, "err", err)
			} else {
				forward(ctx, ch, out, func(u docker.StatsUpdate) docker.StatsUpdate { return u })
			}
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
	}, func() { close(out) })
	return out, nil
}

// forward copies in to out, changed by f, until in closes or ctx ends.
func forward[T any](ctx context.Context, in <-chan T, out chan<- T, f func(T) T) {
	for {
		select {
		case <-ctx.Done():
			return
		case u, ok := <-in:
			if !ok {
				return
			}
			select {
			case out <- f(u):
			case <-ctx.Done():
				return
			}
		}
	}
}

func (m *multiClient) WatchEvents(ctx context.Context) <-chan docker.EventUpdate {
	out := make(chan docker.EventUpdate, 128)
	m.watch(ctx, func(h *remoteHost, c dockerClient) {
		forward(ctx, c.WatchEvents(ctx), out, func(u docker.EventUpdate) docker.EventUpdate {
			u.Event.Host = h.Name
			if u.Err != nil {
				u.Err = fmt.Errorf("%s: %w", h.Name, u.Err)
			}
			return u
		})
	}, func() { close(out) })
	return out
}

// Requests about one container go to its host.

func (m *multiClient) Inspect(ctx context.Context, id string) (container.InspectResponse, error) {
	c, err := m.route(id)
	if err != nil {
		return container.InspectResponse{}, err
	}
	return c.Inspect(ctx, id)
}

func (m *multiClient) Processes(ctx context.Context, id string) (docker.Processes, error) {
	c, err := m.route(id)
	if err != nil {
		return docker.Processes{}, err
	}
	return c.Processes(ctx, id)
}

func (m *multiClient) ListFiles(ctx context.Context, id, dir string, read *atomic.Int64) (docker.Listing, error) {
	c, err := m.route(id)
	if err != nil {
		return docker.Listing{}, err
	}
	return c.ListFiles(ctx, id, dir, read)
}

func (m *multiClient) ResolvePath(ctx context.Context, id, p string) (string, container.PathStat, error) {
	c, err := m.route(id)
	if err != nil {
		return "", container.PathStat{}, err
	}
	return c.ResolvePath(ctx, id, p)
}

func (m *multiClient) ReadFile(ctx context.Context, id, p string, limit int64) ([]byte, int64, error) {
	c, err := m.route(id)
	if err != nil {
		return nil, 0, err
	}
	return c.ReadFile(ctx, id, p, limit)
}

func (m *multiClient) CopyFrom(ctx context.Context, id, src, dst string, read *atomic.Int64) (docker.CopyResult, error) {
	c, err := m.route(id)
	if err != nil {
		return docker.CopyResult{}, err
	}
	return c.CopyFrom(ctx, id, src, dst, read)
}

func (m *multiClient) CopyTo(ctx context.Context, id, src, dir string, sent *atomic.Int64) (docker.CopyResult, error) {
	c, err := m.route(id)
	if err != nil {
		return docker.CopyResult{}, err
	}
	return c.CopyTo(ctx, id, src, dir, sent)
}

func (m *multiClient) HelperImage(ctx context.Context) (string, error) {
	c, err := m.focusedClient()
	if err != nil {
		return "", err
	}
	return c.HelperImage(ctx)
}

func (m *multiClient) PullImage(ctx context.Context, ref string, read *atomic.Int64) error {
	c, err := m.focusedClient()
	if err != nil {
		return err
	}
	return c.PullImage(ctx, ref, read)
}

func (m *multiClient) StartVolumeHelper(ctx context.Context, volume, image string, readOnly bool) (string, func(), error) {
	c, err := m.focusedClient()
	if err != nil {
		return "", nil, err
	}
	return c.StartVolumeHelper(ctx, volume, image, readOnly)
}

func (m *multiClient) act(ctx context.Context, id string, f func(dockerClient) func(context.Context, string) error) error {
	c, err := m.route(id)
	if err != nil {
		return err
	}
	return f(c)(ctx, id)
}

func (m *multiClient) Start(ctx context.Context, id string) error {
	return m.act(ctx, id, func(c dockerClient) func(context.Context, string) error { return c.Start })
}

func (m *multiClient) Stop(ctx context.Context, id string) error {
	return m.act(ctx, id, func(c dockerClient) func(context.Context, string) error { return c.Stop })
}

func (m *multiClient) Restart(ctx context.Context, id string) error {
	return m.act(ctx, id, func(c dockerClient) func(context.Context, string) error { return c.Restart })
}

func (m *multiClient) Pause(ctx context.Context, id string) error {
	return m.act(ctx, id, func(c dockerClient) func(context.Context, string) error { return c.Pause })
}

func (m *multiClient) Kill(ctx context.Context, id string) error {
	return m.act(ctx, id, func(c dockerClient) func(context.Context, string) error { return c.Kill })
}

func (m *multiClient) Remove(ctx context.Context, id string) error {
	return m.act(ctx, id, func(c dockerClient) func(context.Context, string) error { return c.Remove })
}

func (m *multiClient) Logs(ctx context.Context, id string, opts docker.LogOptions, out chan<- docker.LogLine) error {
	c, err := m.route(id)
	if err != nil {
		return err
	}
	return c.Logs(ctx, id, opts, out)
}

func (m *multiClient) Output(ctx context.Context, id string, cmd []string) ([]byte, error) {
	c, err := m.route(id)
	if err != nil {
		return nil, err
	}
	return c.Output(ctx, id, cmd)
}

func (m *multiClient) PodAction(ctx context.Context, id, verb string) error {
	c, err := m.routeIn(hostPods, "pod", id)
	if err != nil {
		return err
	}
	return c.PodAction(ctx, id, verb)
}

// imageClient is the host running a container of image id, else the
// focused one, so a container's image is read where it runs.
func (m *multiClient) imageClient(id string) (dockerClient, error) {
	if h := m.owner(hostImages, id); h != nil {
		if c := h.client(); c != nil {
			return c, nil
		}
	}
	return m.focusedClient()
}

func (m *multiClient) ImageDetails(ctx context.Context, id string) (docker.ImageInfo, error) {
	c, err := m.focusedClient()
	if err != nil {
		return docker.ImageInfo{}, err
	}
	return c.ImageDetails(ctx, id)
}

func (m *multiClient) ImageConfig(ctx context.Context, id string) ([]string, map[string]string, error) {
	c, err := m.imageClient(id)
	if err != nil {
		return nil, nil, err
	}
	return c.ImageConfig(ctx, id)
}

func (m *multiClient) CheckImageUpdate(ctx context.Context, ref, imageID string) docker.ImageUpdate {
	c, err := m.imageClient(imageID)
	if err != nil {
		return docker.ImageUpdate{State: docker.UpdateUnknown, Err: err}
	}
	return c.CheckImageUpdate(ctx, ref, imageID)
}

// The rest is the focused host's.

func (m *multiClient) Images(ctx context.Context) ([]image.Summary, error) {
	c, err := m.focusedClient()
	if err != nil {
		return nil, err
	}
	return c.Images(ctx)
}

func (m *multiClient) RemoveImage(ctx context.Context, removal docker.ImageRemoval) error {
	c, err := m.focusedClient()
	if err != nil {
		return err
	}
	return c.RemoveImage(ctx, removal)
}

func (m *multiClient) Networks(ctx context.Context) ([]network.Summary, error) {
	c, err := m.focusedClient()
	if err != nil {
		return nil, err
	}
	return c.Networks(ctx)
}

func (m *multiClient) Network(ctx context.Context, id string) (network.Inspect, error) {
	c, err := m.focusedClient()
	if err != nil {
		return network.Inspect{}, err
	}
	return c.Network(ctx, id)
}

func (m *multiClient) Volumes(ctx context.Context) ([]volume.Volume, []string, error) {
	c, err := m.focusedClient()
	if err != nil {
		return nil, nil, err
	}
	return c.Volumes(ctx)
}

func (m *multiClient) Volume(ctx context.Context, name string) (volume.Volume, error) {
	c, err := m.focusedClient()
	if err != nil {
		return volume.Volume{}, err
	}
	return c.Volume(ctx, name)
}

func (m *multiClient) PruneTargets(ctx context.Context, kind docker.PruneKind, all bool) ([]docker.PruneTarget, error) {
	c, err := m.focusedClient()
	if err != nil {
		return nil, err
	}
	return c.PruneTargets(ctx, kind, all)
}

func (m *multiClient) PruneOne(ctx context.Context, kind docker.PruneKind, t docker.PruneTarget) error {
	c, err := m.focusedClient()
	if err != nil {
		return err
	}
	return c.PruneOne(ctx, kind, t)
}

func (m *multiClient) PruneBuildCache(ctx context.Context) ([]string, uint64, error) {
	c, err := m.focusedClient()
	if err != nil {
		return nil, 0, err
	}
	return c.PruneBuildCache(ctx)
}

func (m *multiClient) SystemInfo(ctx context.Context) (docker.SystemInfo, error) {
	c, err := m.focusedClient()
	if err != nil {
		return docker.SystemInfo{}, err
	}
	return c.SystemInfo(ctx)
}

func (m *multiClient) DiskUsage(ctx context.Context) (docker.DiskUsage, error) {
	c, err := m.focusedClient()
	if err != nil {
		return docker.DiskUsage{}, err
	}
	return c.DiskUsage(ctx)
}

func (m *multiClient) WatchHost(ctx context.Context, daemonName, root string) (<-chan docker.HostUpdate, error) {
	c, err := m.focusedClient()
	if err != nil {
		return nil, err
	}
	return c.WatchHost(ctx, daemonName, root)
}

func (m *multiClient) CLIEnvironment() []string {
	if c, err := m.focusedClient(); err == nil {
		return c.CLIEnvironment()
	}
	return nil
}

func (m *multiClient) Endpoint() string {
	if c, err := m.focusedClient(); err == nil {
		return c.Endpoint()
	}
	return cmp.Or(m.focused().Endpoint, m.focused().Context)
}

func (m *multiClient) RemoteHost() string {
	if c, err := m.focusedClient(); err == nil {
		return c.RemoteHost()
	}
	return ""
}

func (m *multiClient) PortURL(ctx context.Context, p docker.WebPort, tunnel bool) (string, error) {
	c, err := m.focusedClient()
	if err != nil {
		return "", err
	}
	return c.PortURL(ctx, p, tunnel)
}

func (m *multiClient) Tunnel(p docker.WebPort) (string, bool) {
	if c, err := m.focusedClient(); err == nil {
		return c.Tunnel(p)
	}
	return "", false
}

func (m *multiClient) CloseTunnel(p docker.WebPort) bool {
	closed := false
	for _, h := range m.hosts {
		if c := h.client(); c != nil && c.CloseTunnel(p) {
			closed = true
		}
	}
	return closed
}

var _ dockerClient = (*multiClient)(nil)

// hostName is the host a container runs on in a multi-host session.
func hostName(c container.Summary) string { return c.Labels[hostLabel] }

// hostQualified prefixes name with the container's host in a multi-host
// session, where two hosts may run projects of the same name.
func hostQualified(c container.Summary, name string) string {
	return qualifiedName(hostName(c), name)
}

func qualifiedName(host, name string) string {
	if host != "" {
		return host + "/" + name
	}
	return name
}

// hostCell draws a host's name in its own accent, so rows of one host are
// easy to pick out.
func (m *multiClient) hostCell(name string) string {
	if m == nil || name == "" {
		return ""
	}
	i := slices.IndexFunc(m.hosts, func(h *remoteHost) bool { return h.Name == name })
	return lipgloss.NewStyle().Foreground(tabAccent(max(i, 0))).Render(name)
}

func (m *multiClient) byName(name string) *remoteHost {
	for _, h := range m.hosts {
		if h.Name == name {
			return h
		}
	}
	return nil
}

// hostColumn is the HOST column of a multi-host session, wide enough for
// the longest name up to 16 columns.
func (m *multiClient) hostColumn() render.Column {
	width := 4
	for _, h := range m.hosts {
		width = max(width, ansi.StringWidth(h.Name))
	}
	return render.Column{Header: "HOST", Max: 16, Min: min(width, 16)}
}

func (m *multiClient) withHostColumn(columns []render.Column, at int) []render.Column {
	return slices.Insert(slices.Clone(columns), at, m.hostColumn())
}

// shiftSortCols moves the sort arrows of columns at or after at one right.
func shiftSortCols(cols map[sortx.Key]int, at int) map[sortx.Key]int {
	out := make(map[sortx.Key]int, len(cols))
	for k, i := range cols {
		if i >= at {
			i++
		}
		out[k] = i
	}
	return out
}

func (m *multiClient) String() string { return strings.Join(m.names(), ", ") }
