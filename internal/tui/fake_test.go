package tui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"

	"github.com/spar/dpad/internal/docker"
)

// fakeClient records container actions; list calls return fixed data.
type fakeClient struct {
	containers     []container.Summary
	images         []image.Summary
	inspect        container.InspectResponse
	inspectErr     error
	procs          docker.Processes
	procsErr       error
	remoteHost     string
	tunnels        map[uint16]string
	portErr        error
	imageInfo      docker.ImageInfo
	imageErr       error
	imageEnv       []string
	imageLabels    map[string]string
	pingErr        error
	volumes        []volume.Volume
	volumeInfo     volume.Volume
	volumeErr      error
	volumeWarnings []string
	networks       []network.Summary
	networkInfo    network.Inspect
	networkErr     error
	cliEnv         []string
	closed         int

	pruneTargets      map[docker.PruneKind][]docker.PruneTarget
	pruneErr          error
	pruneOneErr       map[string]error
	buildCacheDeleted []string

	systemInfo *docker.SystemInfo
	diskUsage  docker.DiskUsage
	host       chan docker.HostUpdate

	// files holds a container's directories by path, and fileData the
	// text of its files; filesArchive answers as if read from an archive.
	files        map[string][]docker.FileEntry
	fileData     map[string]string
	filesArchive bool
	copyErr      error
	// execOK names containers where exec succeeds; helperImage is the
	// local helper image, and helpersStopped counts stopped helpers.
	execOK         map[string]bool
	helperImage    string
	pullErr        error
	helpersStopped int

	// pods is returned by Pods, so nil means Docker.
	pods []docker.Pod

	updates      map[string]docker.ImageUpdate // by reference
	updateChecks []string

	mu            sync.Mutex
	actions       []string         // "verb id"
	actionErr     map[string]error // by "verb id"
	imageRemovals []docker.ImageRemoval
}

func (f *fakeClient) ConnectionLabel() string    { return "test-daemon" }
func (f *fakeClient) Endpoint() string           { return "unix:///test.sock" }
func (f *fakeClient) CLIEnvironment() []string   { return f.cliEnv }
func (f *fakeClient) Close() error               { f.closed++; return nil }
func (f *fakeClient) Ping(context.Context) error { return f.pingErr }

func (f *fakeClient) Containers(context.Context, bool) ([]container.Summary, error) {
	return f.containers, nil
}

func (f *fakeClient) Pods(context.Context) ([]docker.Pod, error) { return f.pods, nil }

func (f *fakeClient) PodAction(_ context.Context, id, verb string) error {
	return f.record("pod "+verb, id)
}

func (f *fakeClient) Images(context.Context) ([]image.Summary, error) { return f.images, nil }

func (f *fakeClient) ImageDetails(_ context.Context, id string) (docker.ImageInfo, error) {
	_ = f.record("image inspect", id)
	return f.imageInfo, f.imageErr
}

func (f *fakeClient) ImageConfig(_ context.Context, id string) ([]string, map[string]string, error) {
	_ = f.record("image config", id)
	return f.imageEnv, f.imageLabels, f.imageErr
}

func (f *fakeClient) RemoveImage(_ context.Context, removal docker.ImageRemoval) error {
	_ = f.record("image remove", removal.Reference)
	f.mu.Lock()
	f.imageRemovals = append(f.imageRemovals, removal)
	f.mu.Unlock()
	return f.imageErr
}

func (f *fakeClient) Inspect(_ context.Context, id string) (container.InspectResponse, error) {
	_ = f.record("inspect", id)
	return f.inspect, f.inspectErr
}

func (f *fakeClient) Processes(_ context.Context, id string) (docker.Processes, error) {
	_ = f.record("top", id)
	return f.procs, f.procsErr
}

func (f *fakeClient) ListFiles(_ context.Context, id, dir string, _ *atomic.Int64) (docker.Listing, error) {
	_ = f.record("list files", id+" "+dir)
	entries, ok := f.files[dir]
	if !ok {
		return docker.Listing{}, errors.New("find: " + dir + ": No such file or directory")
	}
	if f.filesArchive {
		return docker.Listing{Dirs: f.files, FromArchive: true}, nil
	}
	return docker.Listing{Dirs: map[string][]docker.FileEntry{dir: entries}}, nil
}

func (f *fakeClient) ResolvePath(_ context.Context, id, p string) (string, container.PathStat, error) {
	_ = f.record("stat", id+" "+p)
	if _, ok := f.files[p]; ok {
		return p, container.PathStat{Name: path.Base(p), Mode: fs.ModeDir | 0o755}, nil
	}
	if _, ok := f.fileData[p]; ok {
		return p, container.PathStat{Name: path.Base(p), Mode: 0o644}, nil
	}
	return "", container.PathStat{}, errors.New("Could not find the file " + p + " in container " + id)
}

func (f *fakeClient) ReadFile(_ context.Context, id, p string, limit int64) ([]byte, int64, error) {
	_ = f.record("read file", id+" "+p)
	data, ok := f.fileData[p]
	if !ok {
		return nil, 0, errors.New("Could not find the file " + p)
	}
	return []byte(data[:min(int64(len(data)), limit)]), int64(len(data)), nil
}

func (f *fakeClient) CopyFrom(_ context.Context, id, src, dst string, read *atomic.Int64) (docker.CopyResult, error) {
	_ = f.record("copy from", id+" "+src+" "+dst)
	read.Add(int64(len(f.fileData[src])))
	return docker.CopyResult{Files: 1, Bytes: int64(len(f.fileData[src])), To: dst}, f.copyErr
}

func (f *fakeClient) CopyTo(_ context.Context, id, src, dir string, _ *atomic.Int64) (docker.CopyResult, error) {
	_ = f.record("copy to", id+" "+src+" "+dir)
	return docker.CopyResult{Files: 1, Bytes: 5, To: path.Join(dir, path.Base(src))}, f.copyErr
}

func (f *fakeClient) PortURL(_ context.Context, p docker.WebPort, tunnel bool) (string, error) {
	_ = f.record("port url", fmt.Sprintf("%s:%d tunnel=%t", p.HostIP, p.Public, tunnel))
	host := "localhost"
	if f.remoteHost != "" && !tunnel && !p.Loopback() {
		host = f.remoteHost
	}
	return fmt.Sprintf("http://%s:%d", host, p.Public), f.portErr
}

func (f *fakeClient) RemoteHost() string { return f.remoteHost }

func (f *fakeClient) Tunnel(p docker.WebPort) (string, bool) {
	local, ok := f.tunnels[p.Public]
	return local, ok
}

func (f *fakeClient) CloseTunnel(p docker.WebPort) bool {
	_, ok := f.tunnels[p.Public]
	delete(f.tunnels, p.Public)
	return ok
}

func (f *fakeClient) record(verb, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.actions = append(f.actions, verb+" "+id)
	return f.actionErr[verb+" "+id]
}

func (f *fakeClient) Start(_ context.Context, id string) error   { return f.record("start", id) }
func (f *fakeClient) Stop(_ context.Context, id string) error    { return f.record("stop", id) }
func (f *fakeClient) Restart(_ context.Context, id string) error { return f.record("restart", id) }
func (f *fakeClient) Pause(_ context.Context, id string) error   { return f.record("pause", id) }
func (f *fakeClient) Kill(_ context.Context, id string) error    { return f.record("kill", id) }
func (f *fakeClient) Remove(_ context.Context, id string) error  { return f.record("remove", id) }

func (f *fakeClient) Logs(context.Context, string, docker.LogOptions, chan<- docker.LogLine) error {
	return nil
}

func (f *fakeClient) WatchStats(context.Context) (<-chan docker.StatsUpdate, error) {
	return make(chan docker.StatsUpdate), nil
}

func (f *fakeClient) WatchEvents(context.Context) <-chan docker.EventUpdate {
	return make(chan docker.EventUpdate)
}

func (f *fakeClient) Volumes(context.Context) ([]volume.Volume, []string, error) {
	_ = f.record("volumes", "")
	return f.volumes, f.volumeWarnings, f.volumeErr
}
func (f *fakeClient) Volume(_ context.Context, name string) (volume.Volume, error) {
	_ = f.record("volume inspect", name)
	return f.volumeInfo, f.volumeErr
}

func (f *fakeClient) Networks(context.Context) ([]network.Summary, error) {
	_ = f.record("networks", "")
	return f.networks, f.networkErr
}
func (f *fakeClient) Network(_ context.Context, id string) (network.Inspect, error) {
	_ = f.record("network inspect", id)
	return f.networkInfo, f.networkErr
}

func (f *fakeClient) PruneTargets(_ context.Context, kind docker.PruneKind, all bool) ([]docker.PruneTarget, error) {
	_ = f.record("prune targets", fmt.Sprintf("%s all=%t", kind, all))
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.pruneTargets[kind]), f.pruneErr
}
func (f *fakeClient) PruneOne(_ context.Context, kind docker.PruneKind, t docker.PruneTarget) error {
	_ = f.record("prune "+string(kind), t.ID)
	return f.pruneOneErr[t.ID]
}
func (f *fakeClient) PruneBuildCache(context.Context) ([]string, uint64, error) {
	_ = f.record("prune build cache", "")
	return f.buildCacheDeleted, 1024, f.pruneErr
}

func (f *fakeClient) SystemInfo(context.Context) (docker.SystemInfo, error) {
	if f.systemInfo == nil {
		return docker.SystemInfo{}, fmt.Errorf("no system info")
	}
	return *f.systemInfo, nil
}

func (f *fakeClient) DiskUsage(context.Context) (docker.DiskUsage, error) { return f.diskUsage, nil }

func (f *fakeClient) WatchHost(context.Context, string, string) (<-chan docker.HostUpdate, error) {
	if f.host == nil {
		return nil, docker.ErrNoHostStats
	}
	return f.host, nil
}

func (f *fakeClient) CheckImageUpdate(_ context.Context, ref, _ string) docker.ImageUpdate {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updateChecks = append(f.updateChecks, ref)
	if r, ok := f.updates[ref]; ok {
		return r
	}
	return docker.ImageUpdate{State: docker.UpToDate}
}

func (f *fakeClient) Output(_ context.Context, id string, cmd []string) ([]byte, error) {
	_ = f.record("exec", id+" "+strings.Join(cmd, " "))
	if f.execOK[id] {
		return nil, nil
	}
	return nil, errors.New("exec: not in the fake")
}

func (f *fakeClient) HelperImage(context.Context) (string, error) {
	return f.helperImage, nil
}

func (f *fakeClient) PullImage(_ context.Context, ref string, _ *atomic.Int64) error {
	_ = f.record("pull", ref)
	return f.pullErr
}

func (f *fakeClient) StartVolumeHelper(_ context.Context, volume, image string, readOnly bool) (string, func(), error) {
	err := f.record("helper", fmt.Sprintf("%s %s ro=%t", volume, image, readOnly))
	return "helper-" + volume, func() {
		f.mu.Lock()
		f.helpersStopped++
		f.mu.Unlock()
	}, err
}
