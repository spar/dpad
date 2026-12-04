package compose

import (
	"os"
	"slices"
	"testing"

	"github.com/moby/moby/api/types/container"
)

func TestConfigHashesAsksComposeForEveryProfile(t *testing.T) {
	dir, _, log := composeFixture(t)
	t.Setenv("DP_COMPOSE_HASHES", "web 111\nworker 222\n")
	t.Setenv("DP_COMPOSE_REQUIRE", "TOKEN")
	lookup := func(project, name string) (string, string, bool) {
		return "secret", "the project's containers", project == "demo" && name == "TOKEN"
	}
	p := Discover([]container.Summary{labeledProject("demo", dir)}, "")[0]
	hashes, err := ConfigHashes(t.Context(), os.Environ(), p, lookup)
	if err != nil {
		t.Fatal(err)
	}
	if len(hashes) != 2 || hashes["web"] != "111" || hashes["worker"] != "222" {
		t.Fatalf("hashes = %v", hashes)
	}
	all := calls(t, log)
	last := all[len(all)-1].Args
	if !slices.Equal(last[len(last)-5:], []string{"--profile", "*", "config", "--hash", "*"}) || len(mutations(all)) != 0 {
		t.Fatalf("calls = %+v", all)
	}

	if _, err := ConfigHashes(t.Context(), os.Environ(), Project{Name: "x", Podman: true}, nil); err == nil {
		t.Error("podman-compose project checked")
	}
	if _, err := ConfigHashes(t.Context(), os.Environ(), Project{Name: "x", Issue: "missing labels"}, nil); err == nil {
		t.Error("project with an issue checked")
	}
}

func TestDrifted(t *testing.T) {
	hashes := map[string]string{"web": "new"}
	c := func(service, hash string, oneoff bool) container.Summary {
		labels := map[string]string{"com.docker.compose.service": service, ConfigHashLabel: hash}
		if oneoff {
			labels["com.docker.compose.oneoff"] = "True"
		}
		return container.Summary{Labels: labels}
	}
	for _, tt := range []struct {
		c    container.Summary
		want bool
	}{
		{c("web", "old", false), true},
		{c("web", "new", false), false},
		{c("web", "", false), false},
		{c("gone", "old", false), false},
		{c("web", "old", true), false},
	} {
		if got := Drifted(tt.c, hashes); got != tt.want {
			t.Errorf("Drifted(%v) = %v, want %v", tt.c.Labels, got, tt.want)
		}
	}
}
