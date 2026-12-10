package cmd

import (
	"bytes"
	"errors"
	"testing"

	"github.com/spar/dpad/internal/docker"
)

func TestWriteEngineHints(t *testing.T) {
	found := []docker.FoundEngine{
		{Name: "Colima", Detail: "socket at ~/.colima/default/docker.sock", Context: "colima", Host: "unix:///h/.colima/default/docker.sock"},
		{Name: "Podman machine big", Detail: "running", Host: "unix:///tmp/big.sock"},
		{Name: "Docker Engine", Detail: "installed, not running", Start: "sudo systemctl start docker", Host: "unix:///var/run/docker.sock", Selected: true},
	}
	var b bytes.Buffer
	writeEngineHints(&b, found, "darwin")
	want := `
Container engines dp found on this machine:
  Colima: socket at ~/.colima/default/docker.sock
      docker context use colima
  Podman machine big: running
      export DOCKER_HOST=unix:///tmp/big.sock
  Docker Engine: installed, not running
      sudo systemctl start docker
`
	if b.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", b.String(), want)
	}

	if got := engineSteps(docker.FoundEngine{Host: "npipe:////./pipe/podman-machine-default"}, "windows"); len(got) != 1 || got[0] != `$env:DOCKER_HOST="npipe:////./pipe/podman-machine-default"` {
		t.Fatal(got)
	}

	b.Reset()
	writeEngineHints(&b, nil, "linux")
	if b.Len() == 0 {
		t.Fatal("nothing said when no engine was found")
	}
}

func TestWithEngineHintsOnlyForLocalConnectionFailures(t *testing.T) {
	plain := errors.New("no such container")
	if _, ok := errors.AsType[*unreachableError](withEngineHints(t.Context(), plain, "unix:///var/run/docker.sock")); ok {
		t.Fatal("an answered request got engine hints")
	}
	if docker.IsLocalEndpoint("ssh://deploy@staging") || docker.IsLocalEndpoint("tcp://10.0.0.2:2376") || !docker.IsLocalEndpoint("npipe:////./pipe/docker_engine") {
		t.Fatal("IsLocalEndpoint")
	}
}
