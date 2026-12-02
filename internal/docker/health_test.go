package docker

import (
	"context"
	"maps"
	"slices"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// healthEngine lists containers the way Podman does: no Health field, but
// the health filter works.
type healthEngine struct {
	engine
	items  []container.Summary
	health map[string]container.HealthStatus
	calls  []client.Filters
}

func (e *healthEngine) ContainerList(_ context.Context, opts client.ContainerListOptions) (client.ContainerListResult, error) {
	e.calls = append(e.calls, opts.Filters)
	want := slices.Collect(maps.Keys(opts.Filters["health"]))
	var out []container.Summary
	for _, c := range e.items {
		if len(want) == 0 || slices.Contains(want, string(e.health[c.ID])) {
			out = append(out, c)
		}
	}
	return client.ContainerListResult{Items: out}, nil
}

func TestFilteredContainersFillsHealthFromFilters(t *testing.T) {
	e := &healthEngine{
		items: []container.Summary{
			{ID: "db", State: container.StateRunning},
			{ID: "api", State: container.StateRunning},
			{ID: "cache", State: container.StateRunning},
			{ID: "plain", State: container.StateRunning},
		},
		health: map[string]container.HealthStatus{"db": container.Healthy, "api": container.Unhealthy, "cache": container.Starting},
	}
	got, err := (&Client{api: e}).FilteredContainers(context.Background(), true, map[string][]string{"label": {"env=prod"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range got {
		want, ok := e.health[c.ID]
		switch {
		case !ok && c.Health != nil:
			t.Errorf("%s health = %v, want none", c.ID, c.Health.Status)
		case ok && (c.Health == nil || c.Health.Status != want):
			t.Errorf("%s health = %+v, want %s", c.ID, c.Health, want)
		}
	}
	if len(e.calls) != 4 || !e.calls[1]["label"]["env=prod"] {
		t.Errorf("list calls = %v; want the caller's filters kept on 4 calls", e.calls)
	}
}

func TestFilteredContainersKeepsDockerHealth(t *testing.T) {
	e := &healthEngine{items: []container.Summary{
		{ID: "a", State: container.StateRunning, Health: &container.HealthSummary{Status: container.NoHealthcheck}},
		{ID: "b", State: container.StateExited},
	}}
	if _, err := (&Client{api: e}).FilteredContainers(context.Background(), true, nil); err != nil {
		t.Fatal(err)
	}
	if len(e.calls) != 1 {
		t.Errorf("%d list calls, want 1 when the engine sends health", len(e.calls))
	}
}

type inspectEngine struct {
	engine
	health *container.Health
}

func (e inspectEngine) ContainerInspect(context.Context, string, client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	return client.ContainerInspectResult{Container: container.InspectResponse{State: &container.State{Health: e.health}}}, nil
}

// Podman's health_status event carries the result outside the action.
func TestHealthActionReadsResultBack(t *testing.T) {
	for _, tt := range []struct {
		health *container.Health
		want   string
	}{
		{&container.Health{Status: container.Unhealthy}, "health_status: unhealthy"},
		{&container.Health{}, "health_status"},
		{nil, "health_status"},
	} {
		if got := (&Client{api: inspectEngine{health: tt.health}}).healthAction(context.Background(), "db"); got != tt.want {
			t.Errorf("healthAction(%+v) = %q, want %q", tt.health, got, tt.want)
		}
	}
}
