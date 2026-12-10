package docker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type engineFixture struct {
	home     string
	sockets  map[string]bool
	binaries map[string]bool
	env      map[string]string
	podman   map[string]string
	contexts []Context
}

func (f *engineFixture) engineEnv(goos string) engineEnv {
	return engineEnv{
		goos:   goos,
		home:   f.home,
		getenv: func(k string) string { return f.env[k] },
		exists: func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		},
		socket:   func(path string) bool { return f.sockets[path] },
		lookPath: func(name string) bool { return f.binaries[name] },
		podman: func(_ context.Context, args ...string) ([]byte, error) {
			out, ok := f.podman[strings.Join(args, " ")]
			if !ok {
				return nil, errors.New("unexpected podman " + strings.Join(args, " "))
			}
			return []byte(out), nil
		},
		contexts: func() ([]Context, error) { return f.contexts, nil },
	}
}

func colimaProfile(t *testing.T, home, profile, config string) string {
	t.Helper()
	dir := filepath.Join(home, ".colima", profile)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "colima.yaml"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, "docker.sock")
}

func summary(found []FoundEngine) []string {
	var out []string
	for _, f := range found {
		out = append(out, strings.Join([]string{f.Name, f.Detail, f.Start, f.Context, f.Host}, " | "))
	}
	return out
}

func TestFindEnginesMac(t *testing.T) {
	home := t.TempDir()
	running := colimaProfile(t, home, "default", "cpu: 2\nruntime: docker\n")
	colimaProfile(t, home, "dev", "runtime: docker\n")
	colimaProfile(t, home, "k8s", "runtime: containerd\n")
	for _, dir := range []string{filepath.Join(home, ".colima", "_lima"), filepath.Join(home, ".rd"), filepath.Join(home, ".orbstack")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f := &engineFixture{
		home:     home,
		sockets:  map[string]bool{running: true},
		binaries: map[string]bool{"podman": true},
		podman: map[string]string{
			"machine list --format json": `[{"Name":"podman-machine-default","Default":true,"Running":false},{"Name":"big","Default":false,"Running":true}]`,
			"machine inspect big":        `[{"ConnectionInfo":{"PodmanSocket":{"Path":"/var/folders/x/T/podman/big-api.sock"},"PodmanPipe":null}}]`,
		},
		contexts: []Context{
			{Name: "default", Endpoint: "unix:///var/run/docker.sock"},
			{Name: "colima", Endpoint: "unix://" + running},
			{Name: "desktop-linux", Endpoint: "unix://" + filepath.Join(home, ".docker/run/docker.sock")},
			{Name: "old", Endpoint: "unix:///gone.sock"},
			{Name: "staging", Endpoint: "ssh://deploy@staging"},
		},
	}
	got := summary(f.engineEnv("darwin").find(context.Background(), "unix:///var/run/docker.sock"))
	want := []string{
		"Colima | socket at ~/.colima/default/docker.sock |  | colima | unix://" + running,
		"Podman machine big | running, socket at /var/folders/x/T/podman/big-api.sock |  |  | unix:///var/folders/x/T/podman/big-api.sock",
		"Colima (dev) | not running | colima start dev | colima-dev | unix://" + filepath.Join(home, ".colima/dev/docker.sock"),
		"Docker Desktop | not running | docker desktop start | desktop-linux | unix://" + filepath.Join(home, ".docker/run/docker.sock"),
		"OrbStack | not running | orb start |  | unix://" + filepath.Join(home, ".orbstack/run/docker.sock"),
		"Podman machine podman-machine-default | stopped | podman machine start |  | ",
		"Rancher Desktop | not running | rdctl start |  | unix://" + filepath.Join(home, ".rd/docker.sock"),
		"context staging | ssh://deploy@staging |  | staging | ssh://deploy@staging",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestFindEnginesSelectedOnlyOffersStart(t *testing.T) {
	home := t.TempDir()
	dead := colimaProfile(t, home, "default", "")
	f := &engineFixture{home: home, contexts: []Context{{Name: "colima", Endpoint: "unix://" + dead}}}
	got := f.engineEnv("darwin").find(context.Background(), "unix://"+dead)
	if len(got) != 1 || !got[0].Selected || got[0].Start != "colima start" || got[0].Context != "" {
		t.Fatalf("%+v", got)
	}

	f.sockets = map[string]bool{dead: true}
	if got := f.engineEnv("darwin").find(context.Background(), "unix://"+dead); len(got) != 0 {
		t.Fatalf("a socket that exists but didn't answer has nothing to suggest: %+v", got)
	}
}

func TestFindEnginesLinux(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux socket paths")
	}
	f := &engineFixture{
		home:     t.TempDir(),
		binaries: map[string]bool{"dockerd": true, "podman": true},
		env:      map[string]string{"XDG_RUNTIME_DIR": "/run/user/1000"},
		sockets:  map[string]bool{"/run/user/1000/docker.sock": true},
	}
	got := summary(f.engineEnv("linux").find(context.Background(), "unix:///var/run/docker.sock"))
	want := []string{
		"Docker (rootless) | socket at /run/user/1000/docker.sock |  |  | unix:///run/user/1000/docker.sock",
		"Docker Engine | installed, not running | sudo systemctl start docker |  | unix:///var/run/docker.sock",
		"Podman | installed, API socket off | systemctl --user enable --now podman.socket |  | unix:///run/user/1000/podman/podman.sock",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	f.sockets["/run/podman/podman.sock"] = true
	f.binaries["dockerd"] = false
	got = summary(f.engineEnv("linux").find(context.Background(), "unix:///run/user/1000/docker.sock"))
	want = []string{"Podman | socket at /run/podman/podman.sock |  |  | unix:///run/podman/podman.sock"}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestFindEnginesWindowsPodmanPipe(t *testing.T) {
	f := &engineFixture{
		binaries: map[string]bool{"podman": true},
		podman: map[string]string{
			"machine list --format json":             `[{"Name":"podman-machine-default","Default":true,"Running":true}]`,
			"machine inspect podman-machine-default": `[{"ConnectionInfo":{"PodmanSocket":null,"PodmanPipe":{"Path":"\\\\.\\pipe\\podman-machine-default"}}}]`,
		},
	}
	got := f.engineEnv("windows").find(context.Background(), "npipe:////./pipe/docker_engine")
	if len(got) != 1 || got[0].Host != "npipe:////./pipe/podman-machine-default" || got[0].Start != "" {
		t.Fatalf("%+v", got)
	}
}

func TestColimaHome(t *testing.T) {
	home := t.TempDir()
	f := &engineFixture{home: home, env: map[string]string{}}
	if got := f.engineEnv("darwin").colimaHome(); got != "" {
		t.Fatalf("no Colima: %q", got)
	}
	xdg := filepath.Join(home, "xdg")
	if err := os.MkdirAll(filepath.Join(xdg, "colima"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.env["XDG_CONFIG_HOME"] = xdg
	if got := f.engineEnv("linux").colimaHome(); got != filepath.Join(xdg, "colima") {
		t.Fatal(got)
	}
	if err := os.MkdirAll(filepath.Join(home, ".colima"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := f.engineEnv("linux").colimaHome(); got != filepath.Join(home, ".colima") {
		t.Fatal("~/.colima wins when it exists:", got)
	}
	f.env["COLIMA_HOME"] = "/custom"
	if got := f.engineEnv("linux").colimaHome(); got != "/custom" {
		t.Fatal(got)
	}
}
