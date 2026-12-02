package docker

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/moby/moby/client"
)

// socketExists is replaced in tests so they don't depend on the machine's
// sockets.
var socketExists = func(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().Type() == fs.ModeSocket
}

// defaultHost is the daemon to use when neither DOCKER_HOST nor a docker
// context names one: Podman's CONTAINER_HOST, then Docker's socket, then a
// Podman socket (rootless first), so Podman works without configuration.
// When nothing is found it is Docker's default, whose error names the path.
func defaultHost() string {
	if host := os.Getenv("CONTAINER_HOST"); host != "" {
		return host
	}
	if runtime.GOOS == "windows" {
		return client.DefaultDockerHost
	}
	dockerSocket := strings.TrimPrefix(client.DefaultDockerHost, "unix://")
	if socketExists(dockerSocket) {
		return client.DefaultDockerHost
	}
	for _, path := range podmanSockets() {
		if socketExists(path) {
			return "unix://" + path
		}
	}
	return client.DefaultDockerHost
}

func podmanSockets() []string {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		runtimeDir = filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
	}
	return []string{filepath.Join(runtimeDir, "podman", "podman.sock"), "/run/podman/podman.sock"}
}
