package compose

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/debuglog"
	"github.com/spar/dpad/internal/docker"
)

// DownSpec is what Down needs to know about a project.
type DownSpec struct {
	Name string
	// Podman projects were created by podman-compose, which takes a project
	// down only from its Compose files.
	Podman          bool
	Directory       string
	Files, EnvFiles []string
}

// ErrPodmanDown means podman-compose can't take the project down here: it is
// not installed or the project's files are gone. Removing the project's
// resources through the engine API does the same job.
var ErrPodmanDown = errors.New("podman-compose can't take this project down here")

// DownSpecFor describes the project name from its containers' labels.
func DownSpecFor(items []container.Summary, name string) DownSpec {
	spec := DownSpec{Name: name}
	for _, p := range Discover(items, name) {
		spec.Podman, spec.Directory = p.Podman, p.Directory
		spec.Files, spec.EnvFiles = p.Files, p.EnvFiles
	}
	return spec
}

// DownArgs is the Docker Compose command Down runs, for showing in a preview.
func DownArgs(name string, volumes bool) []string {
	args := []string{"--ansi", "never", "--project-name", name, "down"}
	if volumes {
		args = append(args, "--volumes")
	}
	return args
}

func podmanDownArgs(s DownSpec, volumes bool) []string {
	args := append(podmanArgs(s.Name, s.Files, s.EnvFiles), "down")
	if volumes {
		args = append(args, "--volumes")
	}
	return args
}

// downPodman runs podman-compose down in the project's folder, against the
// engine in env.
func downPodman(ctx context.Context, env []string, s DownSpec, volumes bool) (string, error) {
	if len(s.Files) == 0 {
		return "", fmt.Errorf("%w: the project's Compose files are unknown", ErrPodmanDown)
	}
	for _, file := range append(append([]string{s.Directory}, s.Files...), s.EnvFiles...) {
		if _, err := os.Stat(file); err != nil {
			return "", fmt.Errorf("%w: %s is not on this machine", ErrPodmanDown, file)
		}
	}
	executable, err := exec.LookPath(podmanCompose[0])
	if err != nil {
		return "", fmt.Errorf("%w: podman-compose is not installed", ErrPodmanDown)
	}
	cmd := exec.CommandContext(ctx, executable, podmanDownArgs(s, volumes)...)
	cmd.Env, cmd.Dir = podmanEnv(env, envValue(env, "DOCKER_HOST")), s.Directory
	configureCommand(cmd)
	debuglog.Info("compose command", "args", cmd.Args)
	out := &limitedOutput{limit: 32 << 10}
	cmd.Stdout, cmd.Stderr = out, out
	err = cmd.Run()
	return out.String(), err
}

// Down runs `compose down` for a project by name alone, so it still works
// after the project's folder is gone. It runs on this machine against the
// daemon in env (SSH endpoints included), from an empty folder and without
// COMPOSE_FILE, so Compose can't pick up an unrelated project's files.
// When this machine has no Compose CLI but the endpoint is ssh://, it runs
// on the SSH host instead, as remote projects do. podman-compose projects
// are the exception: see ErrPodmanDown.
func Down(ctx context.Context, env []string, spec DownSpec, volumes bool) (string, error) {
	if spec.Podman {
		return downPodman(ctx, env, spec, volumes)
	}
	name := spec.Name
	dir, err := os.MkdirTemp("", "dpad-down-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	env = slices.DeleteFunc(slices.Clone(env), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(key, "COMPOSE_FILE") || strings.EqualFold(key, "COMPOSE_PROJECT_NAME")
	})
	var errs []error
	installed := false
	for _, cli := range composeCLIs {
		executable, err := exec.LookPath(cli[0])
		if err != nil {
			errs = append(errs, err)
			continue
		}
		installed = true
		run := func(args ...string) *exec.Cmd {
			cmd := exec.CommandContext(ctx, executable, append(slices.Clone(cli[1:]), args...)...)
			cmd.Env, cmd.Dir = env, dir
			configureCommand(cmd)
			debuglog.Info("compose command", "args", cmd.Args)
			return cmd
		}
		version, err := run("version", "--short").Output()
		if _, ok := composeV2(version); err != nil || !ok {
			errs = append(errs, errors.New(strings.Join(cli, " ")+" v2 or later is not available"))
			continue
		}
		out := &limitedOutput{limit: 32 << 10}
		cmd := run(DownArgs(name, volumes)...)
		cmd.Stdout, cmd.Stderr = out, out
		err = cmd.Run()
		return out.String(), err
	}
	if target, err := docker.ParseSSHHost(envValue(env, "DOCKER_HOST")); err == nil && !installed {
		return downRemote(ctx, env, target, name, volumes)
	}
	return "", errors.Join(errs...)
}

func downRemote(ctx context.Context, env []string, target docker.SSHTarget, name string, volumes bool) (string, error) {
	args := make([]string, 0, 8)
	for _, arg := range DownArgs(name, volumes) {
		args = append(args, quote(arg))
	}
	down := strings.Join(args, " ")
	script := "cd / && unset COMPOSE_FILE COMPOSE_PROJECT_NAME && " +
		"export DOCKER_HOST=" + quote("unix://"+target.Socket) + " DOCKER_CONTEXT= DOCKER_TLS= DOCKER_TLS_VERIFY= DOCKER_CERT_PATH= && " +
		"if docker compose version >/dev/null 2>&1; then exec docker compose " + down + "; else exec docker-compose " + down + "; fi"
	cmd, err := sshScript(ctx, env, script, false)
	if err != nil {
		return "", err
	}
	out := &limitedOutput{limit: 32 << 10}
	cmd.Stdout, cmd.Stderr = out, out
	err = cmd.Run()
	return out.String(), err
}
