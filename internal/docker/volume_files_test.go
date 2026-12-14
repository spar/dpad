package docker

import (
	"context"
	"errors"
	"net"
	"slices"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
)

func TestHelperImagePrefersOfficialBusybox(t *testing.T) {
	for _, tc := range []struct {
		tags []string
		want string
	}{
		{[]string{"alpine:3.20", "busybox:1.37"}, "busybox:1.37"},
		{[]string{"docker.io/library/alpine:3.20"}, "docker.io/library/alpine:3.20"},
		{[]string{"ghcr.io/someone/busybox:latest", "me/alpine:1", "registry:5000/busybox:1", "python:3-alpine"}, ""},
		{nil, ""},
	} {
		if got := helperImage([]image.Summary{{RepoTags: tc.tags}}); got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.tags, got, tc.want)
		}
	}
}

type helperEngine struct {
	engine
	calls    []string
	created  client.ContainerCreateOptions
	listed   []container.Summary
	startErr error
}

func (e *helperEngine) ContainerList(_ context.Context, opts client.ContainerListOptions) (client.ContainerListResult, error) {
	e.calls = append(e.calls, "list")
	if !opts.All || !opts.Filters["label"][HelperLabel] {
		return client.ContainerListResult{}, errors.New("leftovers not found by label")
	}
	return client.ContainerListResult{Items: e.listed}, nil
}

func (e *helperEngine) ContainerRemove(_ context.Context, id string, _ client.ContainerRemoveOptions) (client.ContainerRemoveResult, error) {
	e.calls = append(e.calls, "remove "+id)
	return client.ContainerRemoveResult{}, nil
}

func (e *helperEngine) ContainerCreate(_ context.Context, opts client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
	e.calls = append(e.calls, "create")
	e.created = opts
	return client.ContainerCreateResult{ID: "helper"}, nil
}

func (e *helperEngine) ContainerAttach(_ context.Context, id string, _ client.ContainerAttachOptions) (client.ContainerAttachResult, error) {
	e.calls = append(e.calls, "attach "+id)
	conn, peer := net.Pipe()
	go func() { _ = peer.Close() }()
	return client.ContainerAttachResult{HijackedResponse: client.NewHijackedResponse(conn, "")}, nil
}

func (e *helperEngine) ContainerStart(_ context.Context, id string, _ client.ContainerStartOptions) (client.ContainerStartResult, error) {
	e.calls = append(e.calls, "start "+id)
	return client.ContainerStartResult{}, e.startErr
}

func TestStartVolumeHelper(t *testing.T) {
	e := &helperEngine{listed: []container.Summary{
		{ID: "old", State: container.StateCreated},
		{ID: "other-dp", State: container.StateRunning},
	}}
	c := &Client{api: e}
	id, stop, err := c.StartVolumeHelper(t.Context(), "pgdata", "busybox:latest", true)
	if err != nil || id != "helper" {
		t.Fatalf("got %q, %v", id, err)
	}
	if want := []string{"list", "remove old", "create", "attach helper", "start helper"}; !slices.Equal(e.calls, want) {
		t.Fatalf("calls %q, want %q: leftovers removed, running helpers kept, attached before start", e.calls, want)
	}
	cfg, hc := e.created.Config, e.created.HostConfig
	if cfg.Image != "busybox:latest" || !cfg.OpenStdin || !cfg.StdinOnce || cfg.Labels[HelperLabel] == "" {
		t.Fatalf("config: %+v", cfg)
	}
	want := mount.Mount{Type: mount.TypeVolume, Source: "pgdata", Target: HelperMount, ReadOnly: true}
	if !hc.AutoRemove || hc.NetworkMode != "none" || len(hc.Mounts) != 1 || hc.Mounts[0] != want {
		t.Fatalf("host config: %+v", hc)
	}
	stop()
	if e.calls[len(e.calls)-1] != "remove helper" {
		t.Fatalf("stop did not remove the helper: %q", e.calls)
	}

	e = &helperEngine{startErr: errors.New("no such image")}
	c = &Client{api: e}
	if _, _, err := c.StartVolumeHelper(t.Context(), "pgdata", "busybox:latest", false); err == nil || e.calls[len(e.calls)-1] != "remove helper" {
		t.Fatalf("a helper that failed to start was left: %v %q", err, e.calls)
	}
	if e.created.HostConfig.Mounts[0].ReadOnly {
		t.Fatal("an upload helper mounted the volume read-only")
	}
}
