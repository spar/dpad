package cmd

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/spar/dpad/internal/config"
)

func TestDockerArgs(t *testing.T) {
	tests := []struct {
		args     []string
		anywhere bool
		want     []string
	}{
		{[]string{"ps", "--no-color", "-q"}, true, []string{"ps", "-q"}},
		{[]string{"stats", "web", "--no-color=true"}, true, []string{"stats", "web"}},
		{[]string{"logs", "--", "--no-color"}, true, []string{"logs", "--", "--no-color"}},
		{[]string{"--no-color", "network", "ls"}, false, []string{"network", "ls"}},
		{[]string{"exec", "web", "ls", "--no-color"}, false, []string{"exec", "web", "ls", "--no-color"}},
		{[]string{"--theme", "matrix", "network", "ls"}, false, []string{"network", "ls"}},
		{[]string{"--theme=amber", "--no-color", "volume", "ls"}, false, []string{"volume", "ls"}},
		{[]string{"ps", "--theme", "mono", "-q"}, true, []string{"ps", "-q"}},
		{[]string{"exec", "web", "app", "--theme", "x"}, false, []string{"exec", "web", "app", "--theme", "x"}},
		{[]string{"--debug-log", "/tmp/dp.log", "network", "ls"}, false, []string{"network", "ls"}},
		{[]string{"ps", "--debug-log=/tmp/dp.log", "-q"}, true, []string{"ps", "-q"}},
		{[]string{"-H", "unix:///p.sock", "network", "ls"}, false, []string{"network", "ls"}},
		{[]string{"--host=unix:///p.sock", "-Hunix:///q.sock", "volume", "ls"}, false, []string{"volume", "ls"}},
		{[]string{"exec", "web", "app", "-H", "x"}, false, []string{"exec", "web", "app", "-H", "x"}},
	}
	for _, tt := range tests {
		if got := dockerArgs(tt.args, tt.anywhere); !slices.Equal(got, tt.want) {
			t.Errorf("dockerArgs(%q, %v) = %q, want %q", tt.args, tt.anywhere, got, tt.want)
		}
	}
}

func TestShouldPassthrough(t *testing.T) {
	root := newRoot()
	for args, want := range map[string]bool{
		"":                           false,
		"ps -a":                      false,
		"logs -f web":                false,
		"--help":                     false,
		"--no-color":                 false,
		"--no-color ps":              false,
		"--no-color network ls":      true,
		"network ls":                 true,
		"--context prod ps":          true,
		"--no-color --context x ps":  true,
		"--theme matrix":             false,
		"--theme matrix ps":          false,
		"--theme=matrix network ls":  true,
		"--theme matrix network ls":  true,
		"--debug-log x.log":          false,
		"--debug-log x.log ps":       false,
		"-H tcp://h:2375 ps":         false,
		"-H tcp://h:2375":            false,
		"--host=tcp://h:2375 ps":     false,
		"-H tcp://h:2375 network ls": true,
		"completion zsh":             false,
		"--no-color completion bash": false,
		"__complete ps --s":          false,
		"__completeNoDesc logs ":     false,
	} {
		if got := shouldPassthrough(root, strings.Fields(args)); got != want {
			t.Errorf("shouldPassthrough(%q) = %v, want %v", args, got, want)
		}
	}
}

// fakeDocker puts a docker on PATH that records its arguments, and returns
// a function reading them back.
func fakeDocker(t *testing.T) func() string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "args")
	script := "#!/bin/sh\necho \"$@\" > " + out + "\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	return func() string {
		b, _ := os.ReadFile(out)
		return strings.TrimSpace(string(b))
	}
}

func TestRunPassesThrough(t *testing.T) {
	for args, want := range map[string]string{
		"network ls":                  "network ls",
		"--no-color network ls":       "network ls",
		"ps --no-color -q":            "ps -q",
		"ps --format {{.Names}}":      "ps --format {{.Names}}",
		"stats web --no-color":        "stats web",
		"--context prod images":       "--context prod images",
		"exec web ls --no-color":      "exec web ls --no-color",
		"logs --details --no-color w": "logs --details w",
		"--theme amber network ls":    "network ls",
	} {
		got := fakeDocker(t)
		if code := run(strings.Fields(args)); code != 0 {
			t.Errorf("run(%q) exit code %d", args, code)
		}
		if got() != want {
			t.Errorf("run(%q) ran docker %q, want %q", args, got(), want)
		}
	}
}

func TestRunCompletionIsDps(t *testing.T) {
	got := fakeDocker(t)
	// Each script registers itself for dp, which docker's would not.
	for shell, want := range map[string]string{
		"bash":       "-F __start_dp dp",
		"zsh":        "compdef _dp dp",
		"fish":       "complete -c dp",
		"powershell": "-CommandName 'dp'",
	} {
		out := captureStdout(t, func() {
			if code := run([]string{"completion", shell}); code != 0 {
				t.Errorf("completion %s: exit code %d", shell, code)
			}
		})
		if !strings.Contains(out, want) {
			t.Errorf("completion %s script lacks %q", shell, want)
		}
	}
	out := captureStdout(t, func() { run([]string{"__complete", "ps", "--s"}) })
	if !strings.Contains(out, "--sort") {
		t.Errorf("__complete ps --s = %q, want --sort", out)
	}
	if got() != "" {
		t.Errorf("ran docker %q", got())
	}
}

// captureStdout returns what fn writes to os.Stdout.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	stdout := os.Stdout
	os.Stdout = f
	defer func() { os.Stdout = stdout }()
	fn()
	b, _ := os.ReadFile(f.Name())
	return string(b)
}

func TestHostArg(t *testing.T) {
	tests := []struct {
		args     string
		anywhere bool
		want     string
	}{
		{"ps", false, ""},
		{"-H unix:///a.sock ps", false, "unix:///a.sock"},
		{"--host unix:///a.sock", false, "unix:///a.sock"},
		{"--theme amber --host=unix:///b.sock network ls", false, "unix:///b.sock"},
		{"-Hunix:///c.sock -H=unix:///d.sock ps", false, "unix:///d.sock"},
		{"exec web app -H unix:///e.sock", false, ""},
		{"ps --format x -H unix:///f.sock", true, "unix:///f.sock"},
		{"logs -- -H unix:///g.sock", true, ""},
	}
	for _, tt := range tests {
		if got := hostArg(strings.Fields(tt.args), tt.anywhere); got != tt.want {
			t.Errorf("hostArg(%q, %v) = %q, want %q", tt.args, tt.anywhere, got, tt.want)
		}
	}
}

func TestRunPassesHostToDocker(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	script := "#!/bin/sh\necho \"$DOCKER_HOST $*\" > " + out + "\n"
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	for args, want := range map[string]string{
		"-H unix:///p.sock network ls":    "unix:///p.sock network ls",
		"--host=unix:///q.sock volume ls": "unix:///q.sock volume ls",
		"ps --format x -H unix:///r.sock": "unix:///r.sock ps --format x",
	} {
		t.Setenv("DOCKER_HOST", "unix:///env.sock")
		if code := run(strings.Fields(args)); code != 0 {
			t.Errorf("run(%q) exit code %d", args, code)
		}
		b, _ := os.ReadFile(out)
		if got := strings.TrimSpace(string(b)); got != want {
			t.Errorf("run(%q) ran %q, want %q", args, got, want)
		}
	}
}

func TestRunFallsBackToPodman(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	script := "#!/bin/sh\necho \"$CONTAINER_HOST $*\" > " + out + "\n"
	if err := os.WriteFile(filepath.Join(dir, "podman"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("DOCKER_HOST", "unix:///run/podman/podman.sock")
	if code := run([]string{"network", "ls"}); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	b, _ := os.ReadFile(out)
	if got := strings.TrimSpace(string(b)); got != "unix:///run/podman/podman.sock network ls" {
		t.Errorf("ran %q", got)
	}
}

func TestTUIHosts(t *testing.T) {
	t.Setenv("DOCKER_HOST", "")
	t.Setenv("DOCKER_CONTEXT", "")
	saved, savedCfg := hosts, cfg
	t.Cleanup(func() { hosts, cfg = saved, savedCfg })
	cfg.Hosts = []config.Host{{Name: "vps", Host: "ssh://root@vps"}}

	hosts = []string{"unix:///var/run/docker.sock", "ssh://me@nas"}
	if got := tuiHosts(); len(got) != 2 || got[0].Name != "local" || got[1].Name != "nas" {
		t.Errorf("two -H: %+v", got)
	}
	hosts = []string{"ssh://me@nas"}
	if got := tuiHosts(); got != nil {
		t.Errorf("one -H watches one host, got %+v", got)
	}
	hosts = nil
	if got := tuiHosts(); len(got) != 1 || got[0].Name != "vps" {
		t.Errorf("hosts: setting: %+v", got)
	}
	t.Setenv("DOCKER_CONTEXT", "colima")
	if got := tuiHosts(); got != nil {
		t.Errorf("DOCKER_CONTEXT names one daemon, got %+v", got)
	}
}
