package compose

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/moby/moby/api/types/container"
)

func podmanProject(name, dir string) container.Summary {
	c := labeledProject(name, dir)
	c.Labels[podmanLabel] = "1.6.0"
	return c
}

func TestPodmanComposeProjectsAreUpdatedWithPodmanCompose(t *testing.T) {
	dir, _, log := composeFixture(t)
	projects := Prepare(t.Context(), os.Environ(), Discover([]container.Summary{podmanProject("pc", dir)}, ""), nil)
	p := projects[0]
	if p.Issue != "" || !p.Podman || !slices.Equal(p.CLI, []string{"podman-compose"}) || p.JSONProgress || !slices.Equal(p.Services, []string{"web"}) {
		t.Fatalf("prepared %+v", p)
	}
	for event := range Run(t.Context(), t.Context(), os.Environ(), projects) {
		if event.State == "failed" {
			t.Fatal(event.Output)
		}
	}
	var steps [][]string
	for _, c := range calls(t, log) {
		if c.Backend != "podman-compose" || c.ContainerHost != "tcp://bound-daemon:2375" {
			t.Fatalf("call %+v did not run podman-compose against the bound engine", c)
		}
		if slices.Contains(c.Args, "--project-directory") || slices.Contains(c.Args, "--ansi") {
			t.Fatalf("call %+v uses a Docker Compose flag", c)
		}
		if i := slices.IndexFunc(c.Args, func(a string) bool { return a == "pull" || a == "up" }); i >= 0 {
			steps = append(steps, c.Args[i:])
		}
	}
	want := [][]string{{"pull", "--", "web"}, {"up", "-d", "--no-build", "--", "web"}}
	if !slices.EqualFunc(steps, want, slices.Equal) {
		t.Fatalf("steps = %q", steps)
	}
}

func TestPodmanComposeDownUsesTheProjectFiles(t *testing.T) {
	dir, _, log := composeFixture(t)
	spec := DownSpecFor([]container.Summary{podmanProject("pc", dir)}, "pc")
	if !spec.Podman || spec.Directory != dir || !slices.Equal(spec.Files, []string{filepath.Join(dir, "compose.yaml"), filepath.Join(dir, "override.yaml")}) {
		t.Fatalf("spec = %+v", spec)
	}
	if _, err := Down(t.Context(), os.Environ(), spec, true); err != nil {
		t.Fatal(err)
	}
	all := calls(t, log)
	last := all[len(all)-1]
	if last.Backend != "podman-compose" || !slices.Equal(last.Args, podmanDownArgs(spec, true)) || !slices.Contains(last.Args, "--volumes") || last.ContainerHost != "tcp://bound-daemon:2375" {
		t.Fatalf("call = %+v", last)
	}
	if info, _ := os.Stat(last.Directory); info == nil || !os.SameFile(info, must(os.Stat(dir))) {
		t.Fatalf("down ran in %s, not the project folder", last.Directory)
	}
	spec.Files = []string{filepath.Join(dir, "gone.yaml")}
	if _, err := Down(t.Context(), os.Environ(), spec, false); !errors.Is(err, ErrPodmanDown) {
		t.Fatalf("missing files: %v", err)
	}
	if spec := DownSpecFor([]container.Summary{labeledProject("dc", dir)}, "dc"); spec.Podman {
		t.Fatal("a Docker Compose project was taken for a podman-compose one")
	}
}

func TestDiscoverResolvesRelativeFileLabels(t *testing.T) {
	dir := t.TempDir()
	relative := podmanProject("pc", dir)
	relative.Labels[projectLabel+".config_files"] = "compose.yaml,override.yaml"
	relative.Labels[projectLabel+".environment_file"] = ".env.custom"
	got := Discover([]container.Summary{relative, podmanProject("pc", dir)}, "")
	if len(got) != 1 || got[0].Issue != "" || got[0].Files[0] != filepath.Join(dir, "compose.yaml") {
		t.Fatalf("Discover = %+v", got)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestPodmanComposeVersionAndErrors(t *testing.T) {
	for out, want := range map[string]bool{"1.6.0\n": true, "podman-compose version: 1.0.6\n1.0.6": true, "": false, "dev": false} {
		if _, got := podmanComposeVersion([]byte(out)); got != want {
			t.Errorf("podmanComposeVersion(%q) = %v, want %v", out, got, want)
		}
	}
	traceback := "Traceback (most recent call last):\n  File \"x.py\", line 1\nValueError: required variable NEED is missing a value: set NEED\n"
	var missing *MissingVariableError
	if err := configError(traceback, errors.New("exit status 1")); !errors.As(err, &missing) || missing.Name != "NEED" || missing.Hint != "set NEED" {
		t.Fatalf("configError = %v", err)
	}
	if err := configError("Traceback (most recent call last):\n  File \"x.py\"\nKeyError: 'image'\n", errors.New("exit status 1")); strings.Contains(err.Error(), "Traceback") || !strings.Contains(err.Error(), "KeyError") {
		t.Fatalf("configError = %v", err)
	}
}
