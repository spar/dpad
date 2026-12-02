package docker

import (
	"context"
	"slices"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

type stateEngine struct {
	engine
	items  []container.Summary
	paused bool
	calls  []string
}

func (e *stateEngine) ContainerList(context.Context, client.ContainerListOptions) (client.ContainerListResult, error) {
	return client.ContainerListResult{Items: slices.Clone(e.items)}, nil
}

func (e *stateEngine) ContainerInspect(context.Context, string, client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	e.calls = append(e.calls, "inspect")
	return client.ContainerInspectResult{Container: container.InspectResponse{State: &container.State{Status: "stopped", Paused: e.paused}}}, nil
}

func (e *stateEngine) ContainerUnpause(context.Context, string, client.ContainerUnpauseOptions) (client.ContainerUnpauseResult, error) {
	e.calls = append(e.calls, "unpause")
	return client.ContainerUnpauseResult{}, nil
}

func (e *stateEngine) ContainerRestart(context.Context, string, client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
	e.calls = append(e.calls, "restart")
	return client.ContainerRestartResult{}, nil
}

func TestPodmanStatesReadAsDockerStates(t *testing.T) {
	e := &stateEngine{items: []container.Summary{
		{ID: "a", State: "stopped", Health: &container.HealthSummary{}},
		{ID: "b", State: "stopping", Health: &container.HealthSummary{}},
		{ID: "c", State: container.StatePaused},
	}}
	c := &Client{api: e}
	got, err := c.Containers(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	want := []container.ContainerState{container.StateExited, container.StateRunning, container.StatePaused}
	for i, ctr := range got {
		if ctr.State != want[i] {
			t.Errorf("%s state = %q, want %q", ctr.ID, ctr.State, want[i])
		}
	}
	if info, err := c.Inspect(context.Background(), "a"); err != nil || info.State.Status != container.StateExited {
		t.Errorf("inspect state = %+v, %v", info.State, err)
	}
	if targets := StoppedContainers(got); len(targets) != 1 || targets[0].ID != "a" {
		t.Errorf("StoppedContainers = %+v, want only a", targets)
	}
}

func TestRestartResumesPausedContainer(t *testing.T) {
	for _, paused := range []bool{false, true} {
		e := &stateEngine{paused: paused}
		if err := (&Client{api: e}).Restart(context.Background(), "web"); err != nil {
			t.Fatal(err)
		}
		want := []string{"inspect", "restart"}
		if paused {
			want = []string{"inspect", "unpause", "restart"}
		}
		if !slices.Equal(e.calls, want) {
			t.Errorf("paused=%v calls = %v, want %v", paused, e.calls, want)
		}
	}
}
