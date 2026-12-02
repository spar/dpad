package docker

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/moby/moby/client"
)

// Tests must not pick up a Docker or Podman socket on the machine running them.
func init() { socketExists = func(string) bool { return false } }

func stubSockets(t *testing.T, present ...string) {
	t.Helper()
	old := socketExists
	t.Cleanup(func() { socketExists = old })
	socketExists = func(path string) bool { return slices.Contains(present, path) }
}

// The sockets are stubbed, so the paths need not exist; they are short
// because macOS rejects long Unix socket paths.
const testRuntimeDir = "/run/user/4242"

func TestDefaultHost(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses Docker's named pipe")
	}
	runtimeDir := testRuntimeDir
	rootless := filepath.Join(runtimeDir, "podman", "podman.sock")
	docker := "/var/run/docker.sock"
	tests := []struct {
		name, containerHost string
		present             []string
		want                string
	}{
		{"nothing found", "", nil, client.DefaultDockerHost},
		{"docker", "", []string{docker, rootless}, client.DefaultDockerHost},
		{"rootless podman", "", []string{rootless, "/run/podman/podman.sock"}, "unix://" + rootless},
		{"rootful podman", "", []string{"/run/podman/podman.sock"}, "unix:///run/podman/podman.sock"},
		{"CONTAINER_HOST", "ssh://me@box/run/user/1000/podman/podman.sock", []string{docker}, "ssh://me@box/run/user/1000/podman/podman.sock"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
			t.Setenv("CONTAINER_HOST", tt.containerHost)
			stubSockets(t, tt.present...)
			if got := defaultHost(); got != tt.want {
				t.Errorf("defaultHost() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNewFindsPodmanWithoutConfiguration(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows uses Docker's named pipe")
	}
	cfg := t.TempDir()
	runtimeDir := testRuntimeDir
	t.Setenv("DOCKER_CONFIG", cfg)
	t.Setenv("DOCKER_CONTEXT", "")
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("CONTAINER_HOST", "")
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	sock := filepath.Join(runtimeDir, "podman", "podman.sock")
	stubSockets(t, sock)
	c, err := New()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if got, want := c.ConnectionLabel(), "default @ unix://"+sock; got != want {
		t.Errorf("ConnectionLabel() = %q, want %q", got, want)
	}
	if !slices.Contains(c.CLIEnvironment(), "DOCKER_HOST=unix://"+sock) {
		t.Errorf("CLI environment lacks DOCKER_HOST for %s", sock)
	}
	choices, err := Contexts()
	if err != nil || choices[0].Endpoint != "unix://"+sock {
		t.Errorf("default context = %+v, %v", choices, err)
	}
	if v := os.Getenv("DOCKER_HOST"); v != "" {
		t.Errorf("New changed DOCKER_HOST to %q", v)
	}
}
