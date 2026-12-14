package tui

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/volume"

	"github.com/spar/dpad/internal/docker"
)

// volumeFilesClient has volume pgdata, mounted by db at /var/lib/data, and
// the same files under /volume for a helper.
func volumeFilesClient() *fakeClient {
	mod := time.Now().Add(-time.Hour)
	root := []docker.FileEntry{
		{Name: "base", Mode: fs.ModeDir | 0o700, ModTime: mod, Owner: "999"},
		{Name: "PG_VERSION", Mode: 0o600, Size: 3, ModTime: mod, Owner: "999"},
	}
	base := []docker.FileEntry{{Name: "1", Mode: fs.ModeDir | 0o700, ModTime: mod, Owner: "999"}}
	return &fakeClient{
		volumes: []volume.Volume{{Name: "pgdata", Driver: "local"}},
		containers: []container.Summary{{ID: "db-id", Names: []string{"/db"}, State: container.StateRunning, Mounts: []container.MountPoint{
			{Type: mount.TypeVolume, Name: "pgdata", Destination: "/var/lib/data", RW: true},
		}}},
		inspect: container.InspectResponse{ID: "db-id", HostConfig: &container.HostConfig{}},
		files: map[string][]docker.FileEntry{
			"/var/lib/data": root, "/var/lib/data/base": base,
			"/volume": root, "/volume/base": base,
		},
		fileData: map[string]string{"/var/lib/data/PG_VERSION": "17\n", "/volume/PG_VERSION": "17\n"},
		execOK:   map[string]bool{"db-id": true},
	}
}

func openVolumeTab(t *testing.T, f *fakeClient) *App {
	t.Helper()
	a := newTestApp()
	a.client = f
	v := a.tabs[5].(*VolumesView)
	v.client = f
	a.Update(containersMsg{items: f.containers})
	a.Update(a.switchTab(5)())
	return a
}

func TestVolumeFilesThroughAMountingContainer(t *testing.T) {
	f := volumeFilesClient()
	a := openVolumeTab(t, f)
	if !strings.Contains(ansi.Strip(a.render()), "F files") {
		t.Fatalf("Volumes footer does not offer F:\n%s", ansi.Strip(a.render()))
	}
	_, cmd := a.Update(key("F"))
	if a.files == nil {
		t.Fatal("F did not open the volume's files")
	}
	deliver(t, a, deliver(t, a, cmd))
	if a.files.id != "db-id" || a.files.dir != "/var/lib/data" {
		t.Fatalf("read through %q at %q", a.files.id, a.files.dir)
	}
	got := ansi.Strip(a.render())
	for _, want := range []string{"volume: pgdata · / · 2 entries · via db:/var/lib/data", "base/", "PG_VERSION"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	if slices.ContainsFunc(f.actions, func(s string) bool { return strings.HasPrefix(s, "helper") }) {
		t.Fatal("started a helper although a running container mounts the volume")
	}

	_, cmd = a.Update(key("enter"))
	deliver(t, a, cmd)
	if got := ansi.Strip(a.render()); !strings.Contains(got, "volume: pgdata · /base ·") {
		t.Fatalf("paths are not shown from the volume's root:\n%s", got)
	}
	_, cmd = a.Update(key("left"))
	deliver(t, a, cmd)
	if _, cmd := a.Update(key("left")); cmd != nil || a.files.dir != "/var/lib/data" {
		t.Fatalf("left went above the volume to %q", a.files.dir)
	}

	a.Update(key("p"))
	if v := a.files.prompt.input.Value(); v != "/" {
		t.Fatalf("go to starts at %q, not the volume's root", v)
	}
	a.files.prompt.input.SetValue("/PG_VERSION")
	_, cmd = a.Update(key("enter"))
	deliver(t, a, deliver(t, a, cmd))
	if a.files.text == nil || a.files.text.path != "/var/lib/data/PG_VERSION" {
		t.Fatal("an absolute path was not read inside the volume")
	}
	if got := ansi.Strip(a.render()); !strings.Contains(got, "volume: pgdata · /PG_VERSION") {
		t.Fatalf("text view shows the container's path:\n%s", got)
	}
	a.Update(key("esc"))
	a.Update(key("esc"))
	if a.files != nil {
		t.Fatal("esc did not close the screen")
	}
}

func TestVolumeFilesSkipsContainersThatCannotListIt(t *testing.T) {
	f := volumeFilesClient()
	f.execOK = nil
	f.helperImage = "busybox:latest"
	a := openVolumeTab(t, f)
	_, cmd := a.Update(key("F"))
	deliver(t, a, deliver(t, a, deliver(t, a, cmd)))
	if a.files.id != "helper-pgdata" || !slices.Contains(f.actions, "helper pgdata busybox:latest ro=true") {
		t.Fatalf("no read-only helper for a container without find: %v", f.actions)
	}

	f = volumeFilesClient()
	f.helperImage = "busybox:latest"
	f.inspect.HostConfig.Mounts = []mount.Mount{{Type: mount.TypeVolume, Source: "pgdata", Target: "/var/lib/data", VolumeOptions: &mount.VolumeOptions{Subpath: "17"}}}
	a = openVolumeTab(t, f)
	_, cmd = a.Update(key("F"))
	deliver(t, a, deliver(t, a, deliver(t, a, cmd)))
	if a.files.id != "helper-pgdata" {
		t.Fatal("browsed a container that mounts only a subpath of the volume")
	}
}

func TestVolumeFilesHelperAsksBeforePulling(t *testing.T) {
	f := volumeFilesClient()
	f.containers = nil
	a := openVolumeTab(t, f)
	_, cmd := a.Update(key("F"))
	deliver(t, a, cmd)
	got := ansi.Strip(a.render())
	for _, want := range []string{"No running container mounts pgdata", "read-only", "pull docker.io/library/busybox:latest? (y/N)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	if slices.ContainsFunc(f.actions, func(s string) bool { return strings.HasPrefix(s, "pull") }) {
		t.Fatal("pulled before y")
	}
	a.Update(key("n"))
	if a.files != nil {
		t.Fatal("n did not close the screen")
	}

	_, cmd = a.Update(key("F"))
	deliver(t, a, cmd)
	_, cmd = a.Update(key("y"))
	deliver(t, a, deliver(t, a, deliver(t, a, cmd)))
	if !slices.Contains(f.actions, "pull "+docker.HelperPullImage) || a.files.id != "helper-pgdata" || a.files.dir != "/volume" {
		t.Fatalf("y did not pull and start a helper: %v", f.actions)
	}
	if got := ansi.Strip(a.render()); !strings.Contains(got, "volume: pgdata · / · 2 entries · via a read-only helper") {
		t.Fatalf("helper not named:\n%s", got)
	}

	src := filepath.Join(t.TempDir(), "restore.sql")
	if err := os.WriteFile(src, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Update(key("u"))
	a.files.prompt.input.SetValue(src)
	_, cmd = a.Update(key("enter"))
	deliver(t, a, cmd)
	got = ansi.Strip(a.render())
	for _, want := range []string{"Upload to volume pgdata", "To:                 /restore.sql", "second helper container", "upload it into the volume? (y/N)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	_, cmd = a.Update(key("y"))
	deliver(t, a, deliver(t, a, cmd))
	if !slices.Contains(f.actions, "helper pgdata "+docker.HelperPullImage+" ro=false") || !slices.Contains(f.actions, "copy to helper-pgdata "+src+" /volume") {
		t.Fatalf("upload did not go through a read-write helper: %v", f.actions)
	}
	if got := ansi.Strip(a.render()); !strings.Contains(got, "uploaded 1 file (5B) to /restore.sql") {
		t.Fatalf("result not shown from the volume's root:\n%s", got)
	}
	f.mu.Lock()
	stopped := f.helpersStopped
	f.mu.Unlock()
	if stopped != 1 {
		t.Fatalf("the upload helper was not stopped: %d", stopped)
	}

	a.Update(key("esc"))
	deadline := time.Now().Add(2 * time.Second)
	for {
		f.mu.Lock()
		stopped = f.helpersStopped
		f.mu.Unlock()
		if stopped == 2 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if stopped != 2 {
		t.Fatal("closing the screen did not stop the helper")
	}
}

func TestVolumeHelperStartedAfterCloseIsNotKept(t *testing.T) {
	var va volumeAccess
	if !va.keep(func() {}) {
		t.Fatal("a helper of an open screen was not kept")
	}
	va.stop()
	if va.keep(func() {}) {
		t.Fatal("a helper that started after the screen closed was kept")
	}
}

func TestVolumeMountsPutsReadWriteFirst(t *testing.T) {
	got := volumeMounts(volumeContainers(), "data")
	if len(got) != 2 || got[0].dest != "/data" || got[1].dest != "/readonly" || !got[1].readOnly {
		t.Fatalf("mounts: %+v", got)
	}
}
