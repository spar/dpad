package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/image"

	"github.com/spar/dpad/internal/docker"
)

func layersTestApp() (*App, *fakeClient) {
	f := &fakeClient{imageInfo: docker.ImageInfo{
		Image: image.InspectResponse{ID: "sha256:pg", RepoTags: []string{"postgres:16"}},
		History: []image.HistoryResponseItem{
			{ID: "sha256:pg", CreatedBy: `CMD ["postgres"]`, Tags: []string{"postgres:16"}},
			{ID: "<missing>", CreatedBy: "RUN /bin/sh -c set -eux; \twget pg.tar.bz2; \tmake install # buildkit", Size: 290_000_000, Comment: "buildkit.dockerfile.v0"},
			{ID: "sha256:<missing>", CreatedBy: "ENV PG_MAJOR=16"},
			{ID: "<missing>", CreatedBy: "ADD alpine-minirootfs.tar.gz / # buildkit", Size: 9_000_000},
		},
	}}
	a := newTestApp()
	a.client = f
	a.Update(imagesMsg{items: []image.Summary{{ID: "sha256:pg", RepoTags: []string{"postgres:16"}}}})
	press(a, "2")
	return a, f
}

func TestLayersFromImagesTab(t *testing.T) {
	a, f := layersTestApp()
	_, load := a.Update(key("L"))
	if a.layers == nil || load == nil {
		t.Fatal("L did not open the selected image's layers")
	}
	if !strings.Contains(ansi.Strip(a.render()), "reading image history") {
		t.Fatal("no loading state")
	}
	a.Update(load())
	got := ansi.Strip(a.render())
	for _, want := range []string{"#", "SIZE", "SHARE", "COMMAND", `CMD ["postgres"]`, "290MB", "97%", "RUN set -eux; wget pg.tar.bz2; make install", "layers: postgres:16 · 4 steps · 299MB in 2 layers with files"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	if !slices.Contains(f.actions, "image inspect sha256:pg") {
		t.Fatalf("history read for the wrong image: %v", f.actions)
	}
	// Newest first, like docker history: step 4 is the CMD.
	if l, _ := a.layers.selected(); l.step != 4 {
		t.Fatalf("first row is step %d, want 4", l.step)
	}
	press(a, "s")
	if l, _ := a.layers.selected(); l.step != 4 {
		t.Fatal("sorting lost the selected step")
	}
	press(a, "g")
	if l, _ := a.layers.selected(); l.step != 3 || !strings.Contains(a.layers.Footer(), "size") {
		t.Fatalf("size sort did not put the biggest layer first (got step %d)", l.step)
	}

	press(a, "enter")
	got = ansi.Strip(a.render())
	for _, want := range []string{"Step:  3 of 4", "290MB (97% of all layers)", "buildkit.dockerfile.v0", "RUN set -eux;  ", "\n  wget pg.tar.bz2;", "\n  make install", "· step 3"} {
		if !strings.Contains(got, want) {
			t.Fatalf("full command missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Image ID") {
		t.Fatal("a <missing> layer ID was shown")
	}
	a.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if !strings.Contains(ansi.Strip(a.render()), "Step:  1 of 4") {
		t.Fatal("→ did not move to the next row's command")
	}
	// By size, the two empty steps follow, newest first: 4, then 2.
	a.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	a.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if got := ansi.Strip(a.render()); !strings.Contains(got, "Step:  2 of 4") || strings.Contains(got, "Image ID") {
		t.Fatalf("Podman's sha256:<missing> ID was shown:\n%s", got)
	}
	a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	a.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	press(a, "y")
	if a.copyPicker == nil || !strings.Contains(ansi.Strip(a.copyPicker.View()), "ADD alpine-minirootfs.tar.gz /") {
		t.Fatal("y did not offer the step's command")
	}
	press(a, "esc", "esc")
	if a.layers == nil || a.layers.full != nil {
		t.Fatal("esc did not go back from the command to the list")
	}
	press(a, "esc")
	if a.layers != nil {
		t.Fatal("esc did not close layers")
	}
}

func TestLayersFromImageDetailsUseLoadedHistory(t *testing.T) {
	a, f := layersTestApp()
	_, load := a.Update(key("d"))
	a.Update(load())
	if !strings.Contains(ansi.Strip(a.imageDetails.vp.GetContent()), "Layers · 4 steps, 2 with files") {
		t.Fatal("image details has no layers section")
	}
	before := len(f.actions)
	_, cmd := a.Update(key("L"))
	if a.layers == nil || cmd != nil || len(f.actions) != before {
		t.Fatal("layers from details read the image again")
	}
	if !strings.Contains(ansi.Strip(a.render()), "make install") {
		t.Fatal("layers not shown from the loaded details")
	}
	press(a, "L")
	if a.layers != nil || a.imageDetails == nil {
		t.Fatal("L did not close layers back to details")
	}
}

func TestLayersHistoryError(t *testing.T) {
	a, f := layersTestApp()
	f.imageInfo.History, f.imageInfo.HistoryError = nil, "history: not implemented"
	_, load := a.Update(key("L"))
	a.Update(load())
	got := ansi.Strip(a.render())
	if !strings.Contains(got, "history: not implemented") || !strings.Contains(got, "ctrl+r to retry") {
		t.Fatalf("history error not shown:\n%s", got)
	}
	f.imageErr = errors.New("no such image")
	_, load = a.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl})
	a.Update(load())
	if !strings.Contains(ansi.Strip(a.render()), "no such image") {
		t.Fatal("inspect error not shown after refresh")
	}
}
