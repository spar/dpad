package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"
)

var (
	spaceKey = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	ctrlA    = tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl}
)

func bulkApp(f *fakeClient) *App {
	a := newTestApp()
	a.client = f
	a.tabs[0].Update(containersMsg{items: f.containers})
	return a
}

func finishBulk(t *testing.T, v *bulkView, cmd tea.Cmd) {
	t.Helper()
	for cmd != nil {
		msg := cmd()
		if _, ok := msg.(refreshMsg); ok {
			return
		}
		cmd = v.Update(msg)
	}
	t.Fatal("bulk action never finished")
}

func bulkContainerList() []container.Summary {
	return []container.Summary{
		{ID: "aaa", Names: []string{"/api"}, State: container.StateRunning, Image: "api:1"},
		{ID: "bbb", Names: []string{"/db"}, State: container.StateRunning, Image: "postgres:17"},
		{ID: "ccc", Names: []string{"/web"}, State: container.StateRunning, Image: "nginx"},
	}
}

func TestBulkMarksSurviveReloadsAndDropMissingRows(t *testing.T) {
	f := &fakeClient{containers: bulkContainerList()}
	a := bulkApp(f)
	a.tabs[0].(*ContainersView).setSort("name", false)
	a.Update(spaceKey)
	a.Update(spaceKey)
	c := a.tabs[0].(*ContainersView)
	if c.markCount() != 2 {
		t.Fatalf("marked %v, want api and db", c.marked)
	}
	view := ansi.Strip(a.render())
	if !strings.Contains(view, "✓ ") || !strings.Contains(view, "2 marked") {
		t.Fatalf("marks or count not shown:\n%s", view)
	}
	c.Update(containersMsg{items: bulkContainerList()[1:]})
	if !slices.Equal(rowKeys(c.markedRows()), []string{"bbb"}) {
		t.Fatalf("after api went, marked rows = %v", rowKeys(c.markedRows()))
	}
	c.Update(containersMsg{err: errors.New("daemon gone")})
	if c.markCount() != 1 {
		t.Fatal("a failed load should not drop marks")
	}
}

func rowKeys(rows []row) []string {
	keys := make([]string, len(rows))
	for i, r := range rows {
		keys[i] = r.key
	}
	return keys
}

func TestBulkCtrlAMarksShownRowsAndEscClearsMarksBeforeFilter(t *testing.T) {
	a := bulkApp(&fakeClient{containers: bulkContainerList()})
	press(a, "/", "d", "b", "enter")
	a.Update(ctrlA)
	c := a.tabs[0].(*ContainersView)
	if !slices.Equal(rowKeys(c.markedRows()), []string{"bbb"}) {
		t.Fatalf("ctrl+a should mark only the filtered rows, got %v", rowKeys(c.markedRows()))
	}
	a.Update(ctrlA)
	if c.markCount() != 0 {
		t.Fatal("ctrl+a again should unmark the shown rows")
	}
	a.Update(ctrlA)
	press(a, "esc")
	if c.markCount() != 0 || c.Filter() != "db" {
		t.Fatalf("first esc should clear marks only: marks %d filter %q", c.markCount(), c.Filter())
	}
	press(a, "esc")
	if c.Filter() != "" {
		t.Fatal("second esc should clear the filter")
	}
}

func TestBulkStopsMarkedContainersAfterOneConfirmation(t *testing.T) {
	f := &fakeClient{containers: bulkContainerList(), actionErr: map[string]error{"stop ccc": errors.New("conflict")}}
	a := bulkApp(f)
	a.tabs[0].(*ContainersView).setSort("name", false)
	a.Update(spaceKey) // api
	a.Update(spaceKey) // db
	a.Update(spaceKey) // web
	press(a, "x")
	if a.bulk == nil || a.confirm != nil {
		t.Fatal("x with marks should open the bulk preview, not the single confirm")
	}
	view := ansi.Strip(a.render())
	for _, want := range []string{"stop 3 containers", "api", "postgres:17", "y stop 3"} {
		if !strings.Contains(view, want) {
			t.Fatalf("preview missing %q:\n%s", want, view)
		}
	}
	if len(f.actions) != 0 {
		t.Fatalf("preview acted: %v", f.actions)
	}
	_, cmd := a.Update(key("y"))
	finishBulk(t, a.bulk, cmd)
	got := slices.Sorted(slices.Values(f.actions))
	if !slices.Equal(got, []string{"stop aaa", "stop bbb", "stop ccc"}) {
		t.Fatalf("actions = %v", got)
	}
	statuses := map[string]string{}
	for _, r := range a.bulk.items {
		statuses[r.target.id] = r.status
	}
	if statuses["aaa"] != "stopped" || statuses["ccc"] != "failed" {
		t.Fatalf("statuses = %v", statuses)
	}
	if view := ansi.Strip(a.render()); !strings.Contains(view, "failed: conflict") {
		t.Fatalf("failure reason not shown:\n%s", view)
	}
	press(a, "esc")
	if a.bulk != nil || a.tabs[0].(*ContainersView).markCount() != 3 {
		t.Fatal("esc should close the results and keep the marks")
	}
}

func TestBulkWithoutMarksKeepsSingleConfirm(t *testing.T) {
	a := bulkApp(&fakeClient{containers: bulkContainerList()})
	press(a, "x")
	if a.bulk != nil || a.confirm == nil {
		t.Fatal("x without marks should ask about the selected container")
	}
}

func TestBulkImageRemovalUntagsUntilTheLastMarkedTag(t *testing.T) {
	f := &fakeClient{images: []image.Summary{
		{ID: "sha256:one", RepoTags: []string{"app:1", "app:latest", "app:old"}, Size: 100},
		{ID: "sha256:two", RepoTags: []string{"cache:1", "cache:2"}, Size: 50},
		{ID: "sha256:three", Size: 10},
	}}
	a := bulkApp(f)
	press(a, "2")
	images := a.tabs[1].(*ImagesView)
	images.Update(imagesMsg{items: f.images})
	images.setSort("name", false)
	images.marked = map[string]bool{"sha256:one#app:1": true, "sha256:one#app:latest": true, "sha256:one#app:old": true, "sha256:two#cache:1": true, "sha256:three#sha256:three": true}
	press(a, "x")
	if a.bulk == nil {
		t.Fatal("x with marks should open the bulk preview")
	}
	_, cmd := a.Update(key("y"))
	finishBulk(t, a.bulk, cmd)
	untag := map[string]bool{}
	for _, r := range f.imageRemovals {
		untag[r.Reference] = r.UntagOnly
	}
	want := map[string]bool{"app:1": true, "app:latest": true, "app:old": false, "cache:1": true, "sha256:three": false}
	for ref, w := range want {
		if got, ok := untag[ref]; !ok || got != w {
			t.Errorf("%s: removed %v untagOnly %v, want untagOnly %v", ref, ok, got, w)
		}
	}
}

func TestBulkRemovesVolumesAndNetworksWithD(t *testing.T) {
	f := &fakeClient{
		volumes:     []volume.Volume{{Name: "data", Driver: "local"}, {Name: "logs", Driver: "local"}},
		networks:    []network.Summary{{Network: network.Network{ID: "n1", Name: "bridge", Driver: "bridge"}}, {Network: network.Network{ID: "n2", Name: "app_default", Driver: "bridge"}}},
		pruneOneErr: map[string]error{"n1": errors.New("bridge is a pre-defined network and cannot be removed")},
	}
	a := bulkApp(f)
	press(a, "6")
	vols := a.tabs[5].(*VolumesView)
	vols.Update(volumesMsg{v: vols, items: f.volumes})
	press(a, "D")
	if a.bulk == nil || len(a.bulk.targets) != 1 || a.bulk.targets[0].id != "data" {
		t.Fatalf("D without marks should preview the selected volume, got %+v", a.bulk)
	}
	_, cmd := a.Update(key("y"))
	finishBulk(t, a.bulk, cmd)
	press(a, "esc", "7")
	nets := a.tabs[6].(*NetworksView)
	nets.Update(networksMsg{v: nets, items: f.networks})
	a.Update(ctrlA)
	press(a, "D")
	_, cmd = a.Update(key("y"))
	finishBulk(t, a.bulk, cmd)
	got := slices.Sorted(slices.Values(f.actions))
	if !slices.Equal(got, []string{"prune networks n1", "prune networks n2", "prune volumes data"}) {
		t.Fatalf("actions = %v", got)
	}
	if view := ansi.Strip(a.render()); !strings.Contains(view, "pre-defined network") {
		t.Fatalf("network failure not shown:\n%s", view)
	}
}

func TestBulkSpaceStillExpandsOnProjectsAndStats(t *testing.T) {
	a := newTestApp()
	for _, i := range []int{2, 3} {
		a.active = i
		if _, ok := a.markTab(); ok {
			t.Fatalf("tab %s should not take marks", a.tabs[i].Title())
		}
	}
	a.active = 4
	if _, ok := a.markTab(); ok {
		t.Fatal("Events should not take marks")
	}
}

func TestBulkFooterAt80Columns(t *testing.T) {
	a := bulkApp(&fakeClient{containers: bulkContainerList()})
	a.resize(80, 24)
	a.Update(spaceKey)
	footer := ansi.Strip(a.footer())
	for _, want := range []string{"1 marked", "S/x/R", "esc clear"} {
		if !strings.Contains(footer, want) {
			t.Errorf("footer %q missing %q", footer, want)
		}
	}
}
