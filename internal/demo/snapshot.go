// Package demo is a recorded Docker daemon for the browser demo on dpad.sh:
// a Snapshot taken from the demo environment and a Client that replays it.
package demo

import (
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"

	"github.com/spar/dpad/internal/docker"
)

// Snapshot is everything the TUI reads from a daemon, captured once.
type Snapshot struct {
	RecordedAt   time.Time
	Containers   []container.Summary
	Inspect      map[string]container.InspectResponse
	Images       []image.Summary
	ImageDetails map[string]docker.ImageInfo
	ImageEnv     map[string][]string
	ImageLabels  map[string]map[string]string
	Networks     []network.Summary
	Network      map[string]network.Inspect
	Volumes      []volume.Volume
	System       docker.SystemInfo
	Disk         docker.DiskUsage
	// Output holds what the Map's commands in proxy containers printed,
	// keyed by OutputKey.
	Output map[string][]byte
	Prune  map[string][]docker.PruneTarget // "kind all=true|false"
	// Stats, Host and Logs are recorded streams the Client loops.
	Stats  []docker.StatsUpdate
	Host   []docker.HostSample
	Logs   map[string][]docker.LogLine
	Events []docker.ContainerEvent
}

// OutputKey names one command run in one container.
func OutputKey(id string, cmd []string) string { return id + " " + strings.Join(cmd, " ") }
