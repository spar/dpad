// Package tui implements the interactive full-screen interface and the live
// `dp stats` view.
package tui

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortx"
)

// pollInterval is how often the containers tab reloads besides on daemon
// events: it keeps relative times ("Up 5 minutes") current, and is the only
// refresh if events are unavailable.
const pollInterval = 10 * time.Second

// dockerClient is what the TUI needs from docker.Client, so tests can fake it.
type dockerClient interface {
	Close() error
	Networks(context.Context) ([]network.Summary, error)
	Network(context.Context, string) (network.Inspect, error)
	Volumes(context.Context) ([]volume.Volume, []string, error)
	Volume(context.Context, string) (volume.Volume, error)
	ConnectionLabel() string
	Endpoint() string
	CLIEnvironment() []string
	Ping(context.Context) error
	Containers(ctx context.Context, all bool) ([]container.Summary, error)
	Pods(ctx context.Context) ([]docker.Pod, error)
	PodAction(ctx context.Context, id, verb string) error
	Images(ctx context.Context) ([]image.Summary, error)
	ImageDetails(ctx context.Context, id string) (docker.ImageInfo, error)
	ImageConfig(ctx context.Context, id string) ([]string, map[string]string, error)
	RemoveImage(ctx context.Context, removal docker.ImageRemoval) error
	Inspect(ctx context.Context, id string) (container.InspectResponse, error)
	Processes(ctx context.Context, id string) (docker.Processes, error)
	ListFiles(ctx context.Context, id, dir string, read *atomic.Int64) (docker.Listing, error)
	ResolvePath(ctx context.Context, id, p string) (string, container.PathStat, error)
	ReadFile(ctx context.Context, id, p string, limit int64) ([]byte, int64, error)
	CopyFrom(ctx context.Context, id, src, dst string, read *atomic.Int64) (docker.CopyResult, error)
	CopyTo(ctx context.Context, id, src, dir string, sent *atomic.Int64) (docker.CopyResult, error)
	HelperImage(ctx context.Context) (string, error)
	PullImage(ctx context.Context, ref string, read *atomic.Int64) error
	StartVolumeHelper(ctx context.Context, volume, image string, readOnly bool) (string, func(), error)
	PortURL(ctx context.Context, p docker.WebPort, tunnel bool) (string, error)
	RemoteHost() string
	Tunnel(p docker.WebPort) (string, bool)
	CloseTunnel(p docker.WebPort) bool
	Start(ctx context.Context, id string) error
	Stop(ctx context.Context, id string) error
	Restart(ctx context.Context, id string) error
	Pause(ctx context.Context, id string) error
	Kill(ctx context.Context, id string) error
	Remove(ctx context.Context, id string) error
	Logs(ctx context.Context, id string, opts docker.LogOptions, out chan<- docker.LogLine) error
	WatchStats(ctx context.Context) (<-chan docker.StatsUpdate, error)
	WatchEvents(ctx context.Context) <-chan docker.EventUpdate
	PruneTargets(ctx context.Context, kind docker.PruneKind, all bool) ([]docker.PruneTarget, error)
	PruneOne(ctx context.Context, kind docker.PruneKind, t docker.PruneTarget) error
	PruneBuildCache(ctx context.Context) ([]string, uint64, error)
	SystemInfo(ctx context.Context) (docker.SystemInfo, error)
	DiskUsage(ctx context.Context) (docker.DiskUsage, error)
	WatchHost(ctx context.Context, daemonName, root string) (<-chan docker.HostUpdate, error)
	Output(ctx context.Context, id string, cmd []string) ([]byte, error)
	CheckImageUpdate(ctx context.Context, ref, imageID string) docker.ImageUpdate
}

var _ dockerClient = (*docker.Client)(nil)

// tab is one top-level view of the App.
type tab interface {
	Title() string
	Init() tea.Cmd
	// Focus is called whenever the tab becomes active, so expensive work can
	// wait until the tab is first shown.
	Focus() tea.Cmd
	// Update handles data messages; every tab sees every non-key message.
	Update(msg tea.Msg) tea.Cmd
	// HandleKey handles keys the App doesn't when the tab is active.
	HandleKey(key string) tea.Cmd
	// SetSize sets the space the tab's View has; SetFilter narrows its rows.
	SetSize(width, height int)
	SetFilter(filter string)
	Filter() string
	View() string
	// Selected returns the highlighted container, if the tab lists containers.
	Selected() (id, name string, ok bool)
	Status() string
	SortKey() sortx.Key
	// sortKeys names the keys that change the sort, for the footer.
	sortKeys() string
	Help() []action
	// clickRow selects the row drawn on a line of the last View.
	clickRow(line int) bool
}

// cursor tracks the selected row by key, so it survives re-sorting.
type cursor struct{ key string }

func (c *cursor) index(keys []string) int {
	if i := slices.Index(keys, c.key); i >= 0 {
		return i
	}
	return 0
}

func (c *cursor) move(keys []string, delta int) {
	if len(keys) == 0 {
		return
	}
	i := min(max(c.index(keys)+delta, 0), len(keys)-1)
	c.key = keys[i]
}

// navKey applies standard list navigation keys and ignores others.
func (c *cursor) navKey(keys []string, key string, page int) {
	switch key {
	case "up", "k":
		c.move(keys, -1)
	case "down", "j":
		c.move(keys, 1)
	case "pgup", "ctrl+u":
		c.move(keys, -page)
	case "pgdown", "ctrl+d":
		c.move(keys, page)
	case "home", "g":
		c.move(keys, -len(keys))
	case "end", "G":
		c.move(keys, len(keys))
	}
}

func matches(filter string, fields ...string) bool {
	if filter == "" {
		return true
	}
	f := strings.ToLower(filter)
	for _, s := range fields {
		if strings.Contains(strings.ToLower(s), f) {
			return true
		}
	}
	return false
}

func sortLabel(key sortx.Key, reverse bool) string {
	if reverse {
		return fmt.Sprintf("sort: %s (reversed)", key)
	}
	return "sort: " + string(key)
}

func remoteTerminal() bool {
	return os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_CLIENT") != "" || os.Getenv("SSH_TTY") != ""
}

// programOptions are the Bubble Tea options shared by the TUI and dp stats.
// Frames are only written on the renderer's tick, so the frame rate bounds how
// long a keypress waits to be drawn; unchanged frames write nothing.
func programOptions(ctx context.Context) []tea.ProgramOption {
	opts := []tea.ProgramOption{tea.WithContext(ctx), tea.WithFPS(120)}
	if render.ColorDisabled() {
		// Ascii keeps bold and reverse, so the selected row stays visible.
		opts = append(opts, tea.WithColorProfile(colorprofile.Ascii))
	}
	return opts
}

func tick(msg tea.Msg) tea.Cmd {
	return tea.Tick(pollInterval, func(time.Time) tea.Msg { return msg })
}

// waitActionBatch shares the bounded result delivery used by project operations.
func waitActionBatch[T any](ctx context.Context, ch <-chan T, message func([]T, bool) tea.Msg) tea.Cmd {
	return func() tea.Msg {
		batch := []T{}
		timer := time.NewTimer(100 * time.Millisecond)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case result, ok := <-ch:
				if !ok {
					return message(batch, true)
				}
				batch = append(batch, result)
				if len(batch) == 64 {
					return message(batch, false)
				}
			case <-timer.C:
				if len(batch) > 0 {
					return message(batch, false)
				}
				timer.Reset(100 * time.Millisecond)
			}
		}
	}
}
