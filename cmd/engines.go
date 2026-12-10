package cmd

import (
	"context"
	"fmt"
	"io"
	"runtime"

	"github.com/spar/dpad/internal/docker"
)

// unreachableError carries the engines dp found after no daemon answered.
type unreachableError struct {
	err   error
	found []docker.FoundEngine
}

func (e *unreachableError) Error() string { return e.err.Error() }
func (e *unreachableError) Unwrap() error { return e.err }

// withEngineHints looks for other engines when a local daemon didn't
// answer. A remote one (ssh://, tcp://) failing says nothing about this
// machine.
func withEngineHints(ctx context.Context, err error, endpoint string) error {
	if !docker.IsConnectionFailed(err) || !docker.IsLocalEndpoint(endpoint) {
		return err
	}
	return &unreachableError{err: err, found: docker.FindEngines(context.WithoutCancel(ctx), endpoint)}
}

func writeEngineHints(w io.Writer, found []docker.FoundEngine, goos string) {
	if len(found) == 0 {
		fmt.Fprintln(w, "\nNo other container engine found (dp looked for Docker Desktop, Colima, OrbStack, Rancher Desktop and Podman).")
		return
	}
	fmt.Fprintln(w, "\nContainer engines dp found on this machine:")
	for _, f := range found {
		fmt.Fprintf(w, "  %s: %s\n", f.Name, f.Detail)
		for _, step := range engineSteps(f, goos) {
			fmt.Fprintln(w, "      "+step)
		}
	}
}

// engineSteps are the commands that start an engine and point dp at it.
func engineSteps(f docker.FoundEngine, goos string) []string {
	var steps []string
	if f.Start != "" {
		steps = append(steps, f.Start)
	}
	switch {
	case f.Selected:
	case f.Context != "":
		steps = append(steps, "docker context use "+f.Context)
	case f.Host != "" && goos == "windows":
		steps = append(steps, fmt.Sprintf("$env:DOCKER_HOST=%q", f.Host))
	case f.Host != "":
		steps = append(steps, "export DOCKER_HOST="+f.Host)
	}
	return steps
}

var hintOS = runtime.GOOS
