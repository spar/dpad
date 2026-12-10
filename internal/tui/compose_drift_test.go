package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/compose"
)

func hashedContainer(id, project, service, hash string) container.Summary {
	c := composeContainer(id, project, service, "running")
	c.Labels[compose.ConfigHashLabel] = hash
	return c
}

type fakeHashes struct {
	mu     sync.Mutex
	checks []string
	hashes map[string]map[string]string
}

func (f *fakeHashes) get(_ context.Context, _ []string, p compose.Project, _ compose.Lookup) (map[string]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks = append(f.checks, p.Name)
	if h, ok := f.hashes[p.Name]; ok {
		return h, nil
	}
	return nil, errors.New("no Compose CLI")
}

func newDriftApp(t *testing.T, items []container.Summary) (*App, *fakeHashes) {
	t.Helper()
	a, _ := newUpdatesApp(t, items...)
	f := &fakeHashes{hashes: map[string]map[string]string{"shop": {"web": "web-2", "cache": "cache-1"}}}
	a.drift = newComposeDrift()
	a.drift.hashes = f.get
	a.tabs[3].(*ProjectsView).drift = a.drift
	return a, f
}

func TestDriftMarksServicesWhoseComposeFileChanged(t *testing.T) {
	items := []container.Summary{
		hashedContainer("web", "shop", "web", "web-1"),
		hashedContainer("cache", "shop", "cache", "cache-1"),
		hashedContainer("app", "zoo", "app", "app-1"),
	}
	a, f := newDriftApp(t, items)
	run(a, func() tea.Msg { return containersMsg{items: items} })
	if len(f.checks) != 0 {
		t.Fatalf("checked %v before Projects was shown", f.checks)
	}

	_, cmd := a.Update(key("4"))
	run(a, cmd)
	if len(f.checks) != 2 {
		t.Fatalf("checked %v, want each project once", f.checks)
	}
	view := ansi.Strip(a.render())
	for _, want := range []string{"shop ≠1", "web ≠", "drift ≠ web changed in the file"} {
		if !strings.Contains(view, want) {
			t.Errorf("Projects lacks %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "cache ≠") || strings.Contains(view, "zoo ≠") || strings.Contains(view, "app ≠") {
		t.Errorf("an up-to-date or unchecked service is marked:\n%s", view)
	}

	// The same containers don't run Compose again; ctrl+r does.
	f.checks = nil
	run(a, func() tea.Msg { return containersMsg{items: items} })
	if len(f.checks) != 0 {
		t.Fatalf("rechecked %v without a change", f.checks)
	}
	run(a, a.checkDrift(items, true, "")) // what ctrl+r does

	if len(f.checks) != 2 {
		t.Fatalf("ctrl+r checked %v, want every project", f.checks)
	}

	// up -d recreated web from the new configuration.
	f.checks = nil
	items[0] = hashedContainer("web-new", "shop", "web", "web-2")
	run(a, func() tea.Msg { return containersMsg{items: items} })
	if len(f.checks) != 1 || f.checks[0] != "shop" {
		t.Fatalf("checked %v, want only the recreated project", f.checks)
	}
	if view := ansi.Strip(a.render()); strings.Contains(view, "≠") {
		t.Errorf("a recreated service is still marked:\n%s", view)
	}
}

func TestDriftNamesServicesInTheUpdatePreview(t *testing.T) {
	items := []container.Summary{hashedContainer("web", "shop", "web", "web-1")}
	a, _ := newDriftApp(t, items)
	run(a, func() tea.Msg { return containersMsg{items: items} })
	_, cmd := a.Update(key("4"))
	run(a, cmd)
	if got := a.driftedServices(""); len(got["shop"]) != 1 || got["shop"][0] != "web" {
		t.Fatalf("driftedServices = %v", got)
	}
	v := &composeUpdateView{drift: a.driftedServices("")}
	if got := ansi.Strip(v.result(composeUpdateRow{project: compose.Project{Name: "shop"}, state: "ready"})); got != "ready · file changed: web" {
		t.Errorf("result = %q", got)
	}
}
