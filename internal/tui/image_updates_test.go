package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/docker"
)

func imageContainer(id, project, service, image string) container.Summary {
	c := composeContainer(id, project, service, "running")
	c.Image, c.ImageID = image, "sha256:"+id
	return c
}

func newUpdatesApp(t *testing.T, items ...container.Summary) (*App, *fakeClient) {
	t.Helper()
	t.Setenv("DPAD_CONFIG", filepath.Join(t.TempDir(), "config.yaml"))
	a := newTestApp()
	f := &fakeClient{containers: items, updates: map[string]docker.ImageUpdate{
		"nginx:1.27": {State: docker.UpdateAvailable},
		"redis:7":    {State: docker.UpdateAvailable},
	}}
	a.ctx, a.client = context.Background(), f
	a.containers().client = f
	return a, f
}

func TestImageUpdatesMarkProjectsAndContainers(t *testing.T) {
	db2 := imageContainer("db2", "other", "db", "postgres:16")
	db2.ImageID = "sha256:db"
	items := []container.Summary{
		imageContainer("web", "shop", "web", "nginx:1.27"),
		imageContainer("cache", "shop", "cache", "redis:7"),
		imageContainer("db", "shop", "db", "postgres:16"),
		db2,
	}
	a, f := newUpdatesApp(t, items...)
	a.updates.auto = true
	run(a, func() tea.Msg { return containersMsg{items: items} })

	if len(f.updateChecks) != 3 {
		t.Fatalf("checked %v, want each image once", f.updateChecks)
	}
	press(a, "4")
	view := ansi.Strip(a.render())
	for _, want := range []string{"shop ↑2", "web ↑", "cache ↑"} {
		if !strings.Contains(view, want) {
			t.Errorf("Projects lacks %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "db ↑") || strings.Contains(view, "other ↑") {
		t.Errorf("a current image is marked:\n%s", view)
	}
	press(a, "1")
	if view := ansi.Strip(a.render()); !strings.Contains(view, "web ↑") || strings.Contains(view, "db ↑") {
		t.Errorf("Containers markers wrong:\n%s", view)
	}

	// A later load checks only images it hasn't seen, such as one u pulled.
	f.updateChecks = nil
	pulled := imageContainer("web-new", "shop", "web", "nginx:1.27")
	items = append(items[1:], pulled)
	f.updates["nginx:1.27"] = docker.ImageUpdate{State: docker.UpToDate}
	run(a, func() tea.Msg { return containersMsg{items: items} })
	if !slices.Equal(f.updateChecks, []string{"nginx:1.27"}) {
		t.Fatalf("rechecked %v, want only the new image", f.updateChecks)
	}
	if !strings.Contains(ansi.Strip(a.render()), "web-new") || strings.Contains(ansi.Strip(a.render()), "web-new ↑") {
		t.Errorf("the updated container is still marked:\n%s", ansi.Strip(a.render()))
	}

	// Every image is checked again once the interval has passed.
	f.updateChecks = nil
	a.updates.last = time.Now().Add(-imageUpdateInterval)
	run(a, func() tea.Msg { return containersMsg{items: items} })
	if len(f.updateChecks) != 3 {
		t.Fatalf("after the interval checked %v, want every image", f.updateChecks)
	}
}

func TestImageUpdateCheckOffWaitsForN(t *testing.T) {
	items := []container.Summary{imageContainer("web", "shop", "web", "nginx:1.27")}
	a, f := newUpdatesApp(t, items...)
	run(a, func() tea.Msg { return containersMsg{items: items} })
	if len(f.updateChecks) != 0 {
		t.Fatalf("checked %v with the background check off", f.updateChecks)
	}
	press(a, "4")
	_, cmd := a.Update(key("N"))
	if !strings.Contains(a.flash, "checking 1 images") {
		t.Fatalf("flash = %q", a.flash)
	}
	run(a, cmd)
	if a.flash != "newer image available: nginx:1.27" || a.flashErr {
		t.Fatalf("flash = %q", a.flash)
	}
	if !strings.Contains(ansi.Strip(a.render()), "web ↑") {
		t.Errorf("N did not mark the service:\n%s", ansi.Strip(a.render()))
	}
}

func TestImageUpdateCheckReportsFailures(t *testing.T) {
	items := []container.Summary{
		imageContainer("web", "shop", "web", "nginx:1.27"),
		imageContainer("app", "shop", "app", "ghcr.io/acme/app:1"),
	}
	a, f := newUpdatesApp(t, items...)
	f.updates["ghcr.io/acme/app:1"] = docker.ImageUpdate{Err: errors.New("registry: 429 Too Many Requests")}
	run(a, func() tea.Msg { return containersMsg{items: items} })
	_, cmd := a.Update(key("N"))
	run(a, cmd)
	if a.flash != "newer image available: nginx:1.27 · 1 could not be checked: registry: 429 Too Many Requests" || !a.flashErr {
		t.Fatalf("flash = %q", a.flash)
	}
}

func TestImageUpdateUsesNameWhenListShowsID(t *testing.T) {
	// After a pull moves the tag, docker ps shows the old image's ID.
	moved := imageContainer("web", "shop", "web", "sha256:web")
	a, f := newUpdatesApp(t, moved)
	f.inspect = container.InspectResponse{Config: &container.Config{Image: "nginx:1.27"}}
	run(a, func() tea.Msg { return containersMsg{items: []container.Summary{moved}} })
	_, cmd := a.Update(key("N"))
	run(a, cmd)
	if !slices.Equal(f.updateChecks, []string{"nginx:1.27"}) {
		t.Fatalf("checked %v, want the name from inspect", f.updateChecks)
	}
	press(a, "4")
	if !strings.Contains(ansi.Strip(a.render()), "web ↑") {
		t.Errorf("not marked:\n%s", ansi.Strip(a.render()))
	}
}

func TestUpdateCheckSetting(t *testing.T) {
	a, _ := newUpdatesApp(t)
	a.resize(200, 30)
	press(a, "o")
	a.settings.cur.key = "Update check"
	if !strings.Contains(ansi.Strip(a.render()), "only N on Projects checks") {
		t.Fatalf("settings lacks the update check row:\n%s", ansi.Strip(a.render()))
	}
	press(a, "enter")
	if !a.updates.auto {
		t.Fatal("enter did not turn the background check on")
	}
	press(a, "enter")
	if a.updates.auto {
		t.Fatal("enter did not turn it off again")
	}
	if got, _ := os.ReadFile(os.Getenv("DPAD_CONFIG")); string(got) != "updateCheck: \"off\"\n" && string(got) != "updateCheck: off\n" {
		t.Fatalf("config = %q", got)
	}
}
