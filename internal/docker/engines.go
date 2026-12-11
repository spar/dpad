package docker

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/client"

	"github.com/spar/dpad/internal/sortslice"
)

// FoundEngine is a container engine on this machine other than the daemon
// that didn't answer. dp only looks for files, saved contexts and Podman
// machines; it never connects to what it finds.
type FoundEngine struct {
	Name   string // "Colima (dev)", "Podman machine podman-machine-default"
	Detail string // what was found, e.g. "socket at ~/.rd/docker.sock"
	// Start is the command that starts it; empty when it looks to be running.
	Start string
	// Context is a saved docker context that reaches it, and Host its
	// endpoint when no context does.
	Context, Host string
	// Selected is set when it is the daemon that didn't answer, so only
	// starting it helps.
	Selected bool
	// Unchecked marks a remote context: dp can't tell from here whether it
	// runs.
	Unchecked bool
}

// IsConnectionFailed reports whether err means no daemon answered, as
// opposed to a daemon that answered with an error.
func IsConnectionFailed(err error) bool { return client.IsErrConnectionFailed(err) }

// IsLocalEndpoint reports whether endpoint is a socket or pipe on this
// machine, where other engines may be found instead.
func IsLocalEndpoint(endpoint string) bool {
	return strings.HasPrefix(endpoint, "unix://") || strings.HasPrefix(endpoint, "npipe://")
}

// FindEngines looks for other engines after the daemon at failed (an
// endpoint such as unix:///var/run/docker.sock) didn't answer. Running ones
// come first.
func FindEngines(ctx context.Context, failed string) []FoundEngine {
	return realEngineEnv().find(ctx, failed)
}

type engineEnv struct {
	goos, home string
	root       bool
	getenv     func(string) string
	exists     func(string) bool
	socket     func(string) bool
	lookPath   func(string) bool
	podman     func(ctx context.Context, args ...string) ([]byte, error)
	contexts   func() ([]Context, error)
}

func realEngineEnv() engineEnv {
	home, _ := os.UserHomeDir()
	return engineEnv{
		goos:   runtime.GOOS,
		home:   home,
		root:   os.Getuid() == 0,
		getenv: os.Getenv,
		exists: func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		},
		socket: socketExists,
		lookPath: func(name string) bool {
			_, err := exec.LookPath(name)
			return err == nil
		},
		podman: func(ctx context.Context, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, "podman", args...).Output()
		},
		contexts: Contexts,
	}
}

func (e engineEnv) find(ctx context.Context, failed string) []FoundEngine {
	var found []FoundEngine
	bySocket := map[string]int{}
	add := func(f FoundEngine) {
		if path, ok := strings.CutPrefix(f.Host, "unix://"); ok {
			if i, seen := bySocket[path]; seen {
				found[i].Context = cmp.Or(found[i].Context, f.Context)
				return
			}
			bySocket[path] = len(found)
		}
		found = append(found, f)
	}
	for _, s := range e.knownSockets() {
		add(s)
	}
	if e.goos == "linux" {
		e.linuxDaemons(add)
	}
	e.podmanMachines(ctx, add)
	e.savedContexts(add)

	kept := found[:0]
	for _, f := range found {
		if f.Host == failed {
			if f.Start == "" {
				continue // its socket is there but it didn't answer; nothing to suggest
			}
			f.Selected, f.Context = true, ""
		}
		kept = append(kept, f)
	}
	rank := func(f FoundEngine) int {
		switch {
		case f.Unchecked:
			return 2
		case f.Start != "":
			return 1
		}
		return 0
	}
	sortslice.Stable(kept, func(a, b FoundEngine) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a.Name, b.Name))
	})
	return kept
}

// knownSockets checks the sockets that desktop engines create in the
// user's home: Colima, Rancher Desktop, OrbStack, Docker Desktop.
func (e engineEnv) knownSockets() []FoundEngine {
	if e.home == "" || e.goos == "windows" {
		return nil
	}
	var found []FoundEngine
	socketAt := func(f FoundEngine, path string, installed bool) {
		f.Host = "unix://" + path
		switch {
		case e.socket(path):
			f.Detail, f.Start = "socket at "+e.tilde(path), ""
		case !installed || f.Start == "":
			return
		default:
			f.Detail = "not running"
		}
		found = append(found, f)
	}

	if home := e.colimaHome(); home != "" {
		entries, _ := os.ReadDir(home)
		for _, entry := range entries {
			profile := entry.Name()
			dir := filepath.Join(home, profile)
			if !entry.IsDir() || strings.HasPrefix(profile, "_") || !e.exists(filepath.Join(dir, "colima.yaml")) || !colimaRunsDocker(dir) {
				continue
			}
			// Colima creates and selects this context when it starts.
			f := FoundEngine{Name: "Colima", Start: "colima start", Context: "colima"}
			if profile != "default" {
				f = FoundEngine{Name: "Colima (" + profile + ")", Start: "colima start " + profile, Context: "colima-" + profile}
			}
			socketAt(f, filepath.Join(dir, "docker.sock"), true)
		}
	}
	rd := filepath.Join(e.home, ".rd")
	socketAt(FoundEngine{Name: "Rancher Desktop", Start: "rdctl start"}, filepath.Join(rd, "docker.sock"), e.exists(rd))
	if e.goos == "darwin" {
		orb := filepath.Join(e.home, ".orbstack")
		socketAt(FoundEngine{Name: "OrbStack", Start: "orb start"}, filepath.Join(orb, "run", "docker.sock"), e.exists(orb))
		socketAt(FoundEngine{Name: "Docker Desktop"}, filepath.Join(e.home, ".docker", "run", "docker.sock"), false)
	} else {
		socketAt(FoundEngine{Name: "Docker Desktop"}, filepath.Join(e.home, ".docker", "desktop", "docker.sock"), false)
	}
	return found
}

// colimaHome follows Colima's FAQ: $COLIMA_HOME, then ~/.colima if it
// exists, then $XDG_CONFIG_HOME/colima, then ~/.config/colima.
func (e engineEnv) colimaHome() string {
	if dir := e.getenv("COLIMA_HOME"); dir != "" {
		return dir
	}
	candidates := []string{filepath.Join(e.home, ".colima")}
	if xdg := e.getenv("XDG_CONFIG_HOME"); xdg != "" {
		candidates = append(candidates, filepath.Join(xdg, "colima"))
	}
	candidates = append(candidates, filepath.Join(e.home, ".config", "colima"))
	for _, dir := range candidates {
		if e.exists(dir) {
			return dir
		}
	}
	return ""
}

// colimaRunsDocker skips profiles set to the containerd or incus runtime,
// which never create a docker socket.
func colimaRunsDocker(dir string) bool {
	b, err := os.ReadFile(filepath.Join(dir, "colima.yaml"))
	if err != nil {
		return true
	}
	for line := range strings.Lines(string(b)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "runtime:"); ok {
			v = strings.Trim(strings.TrimSpace(v), `"'`)
			return v == "" || v == "docker"
		}
	}
	return true
}

// linuxDaemons covers engines that run as services on Linux: Docker Engine,
// rootless Docker and Podman's API socket.
func (e engineEnv) linuxDaemons(add func(FoundEngine)) {
	runtimeDir := e.getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" && !e.root {
		runtimeDir = filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
	}
	sudo := "sudo "
	if e.root {
		sudo = ""
	}
	dockerSocket := strings.TrimPrefix(client.DefaultDockerHost, "unix://")
	if e.socket(dockerSocket) {
		add(FoundEngine{Name: "Docker Engine", Detail: "socket at " + dockerSocket, Host: client.DefaultDockerHost})
	} else if e.lookPath("dockerd") {
		add(FoundEngine{Name: "Docker Engine", Detail: "installed, not running", Start: sudo + "systemctl start docker", Host: client.DefaultDockerHost})
	}
	if runtimeDir != "" {
		if path := filepath.Join(runtimeDir, "docker.sock"); e.socket(path) {
			add(FoundEngine{Name: "Docker (rootless)", Detail: "socket at " + path, Host: "unix://" + path})
		}
	}
	if !e.lookPath("podman") {
		return
	}
	rootless := filepath.Join(runtimeDir, "podman", "podman.sock")
	rootful := "/run/podman/podman.sock"
	switch {
	case runtimeDir != "" && e.socket(rootless):
		add(FoundEngine{Name: "Podman", Detail: "socket at " + rootless, Host: "unix://" + rootless})
	case e.socket(rootful):
		add(FoundEngine{Name: "Podman", Detail: "socket at " + rootful, Host: "unix://" + rootful})
	case e.root || runtimeDir == "":
		add(FoundEngine{Name: "Podman", Detail: "installed, API socket off", Start: sudo + "systemctl enable --now podman.socket", Host: "unix://" + rootful})
	default:
		add(FoundEngine{Name: "Podman", Detail: "installed, API socket off", Start: "systemctl --user enable --now podman.socket", Host: "unix://" + rootless})
	}
}

// podmanMachines lists Podman's VMs, used on macOS and Windows. Both
// commands only read Podman's own configuration.
func (e engineEnv) podmanMachines(ctx context.Context, add func(FoundEngine)) {
	if e.goos == "linux" || !e.lookPath("podman") {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := e.podman(ctx, "machine", "list", "--format", "json")
	if err != nil {
		return
	}
	var machines []struct {
		Name             string
		Default, Running bool
	}
	if json.Unmarshal(out, &machines) != nil {
		return
	}
	for _, m := range machines {
		f := FoundEngine{Name: "Podman machine " + m.Name}
		if !m.Running {
			f.Detail, f.Start = "stopped", "podman machine start"
			if !m.Default {
				f.Start += " " + m.Name
			}
			add(f)
			continue
		}
		f.Detail = "running"
		f.Host = e.podmanMachineHost(ctx, m.Name)
		if path, ok := strings.CutPrefix(f.Host, "unix://"); ok {
			f.Detail = "running, socket at " + e.tilde(path)
		}
		add(f)
	}
}

func (e engineEnv) podmanMachineHost(ctx context.Context, name string) string {
	out, err := e.podman(ctx, "machine", "inspect", name)
	if err != nil {
		return ""
	}
	var info []struct {
		ConnectionInfo struct {
			PodmanSocket, PodmanPipe *struct{ Path string }
		}
	}
	if json.Unmarshal(out, &info) != nil || len(info) == 0 {
		return ""
	}
	if s := info[0].ConnectionInfo.PodmanSocket; s != nil && s.Path != "" {
		return "unix://" + s.Path
	}
	if p := info[0].ConnectionInfo.PodmanPipe; p != nil && p.Path != "" {
		return "npipe://" + strings.ReplaceAll(p.Path, `\`, "/")
	}
	return ""
}

// savedContexts adds docker contexts, naming the engines whose contexts
// are well known. A unix socket context whose socket is gone is skipped
// unless its engine can be started by name; a remote one isn't checked.
func (e engineEnv) savedContexts(add func(FoundEngine)) {
	contexts, err := e.contexts()
	if err != nil {
		return
	}
	for _, c := range contexts {
		if c.Name == "default" {
			continue
		}
		name, start := contextEngine(c.Name)
		f := FoundEngine{Name: name, Context: c.Name, Host: c.Endpoint, Detail: c.Endpoint}
		path, local := strings.CutPrefix(c.Endpoint, "unix://")
		switch {
		case !local:
			f.Unchecked = true
		case e.socket(path):
			f.Detail = "socket at " + e.tilde(path)
		case start == "":
			continue
		default:
			f.Detail, f.Start = "not running", start
		}
		add(f)
	}
}

func contextEngine(name string) (engine, start string) {
	switch {
	case name == "colima":
		return "Colima", "colima start"
	case strings.HasPrefix(name, "colima-"):
		profile := strings.TrimPrefix(name, "colima-")
		return "Colima (" + profile + ")", "colima start " + profile
	case name == "rancher-desktop":
		return "Rancher Desktop", "rdctl start"
	case name == "orbstack":
		return "OrbStack", "orb start"
	case name == "desktop-linux":
		return "Docker Desktop", "docker desktop start"
	}
	return "context " + name, ""
}

func (e engineEnv) tilde(path string) string {
	if e.home != "" {
		if rest, ok := strings.CutPrefix(path, e.home+string(filepath.Separator)); ok {
			return "~/" + filepath.ToSlash(rest)
		}
	}
	return path
}
