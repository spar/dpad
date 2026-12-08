package tui

import (
	"io/fs"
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

func filesClient() *fakeClient {
	mod := time.Now().Add(-2 * time.Hour)
	return &fakeClient{
		containers: []container.Summary{{ID: "web", Names: []string{"/web"}}},
		inspect:    container.InspectResponse{ID: "web", Name: "/web"},
		files: map[string][]docker.FileEntry{
			"/": {
				{Name: "etc", Mode: fs.ModeDir | 0o755, ModTime: mod, Owner: "root"},
				{Name: "app.log", Mode: 0o644, Size: 2400, ModTime: mod, Owner: "root"},
				{Name: "lib64", Mode: fs.ModeSymlink | 0o777, ModTime: mod, Owner: "root"},
			},
			"/etc": {
				{Name: "nginx.conf", Mode: 0o644, Size: 31, ModTime: mod, Owner: "root"},
				{Name: "bin\x1b[31m", Mode: fs.ModeSetuid | 0o755, Size: 3, ModTime: mod, Owner: "root"},
			},
		},
		fileData: map[string]string{"/etc/nginx.conf": "worker_processes 1;\n\tevents {}\n", "/app.log": "x"},
	}
}

// deliver runs cmd and hands the App the first message that isn't a
// progress tick, as the Bubble Tea loop would, and returns what that starts.
func deliver(t *testing.T, a *App, cmd tea.Cmd) tea.Cmd {
	t.Helper()
	if cmd == nil {
		t.Fatal("no command to run")
	}
	msgs := make(chan tea.Msg, 8)
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		go func() {
			msg := c()
			if b, ok := msg.(tea.BatchMsg); ok {
				for _, c := range b {
					run(c)
				}
				return
			}
			msgs <- msg
		}()
	}
	run(cmd)
	for {
		select {
		case msg := <-msgs:
			if _, tick := msg.(filesTickMsg); tick {
				continue
			}
			_, next := a.Update(msg)
			return next
		case <-time.After(2 * time.Second):
			t.Fatal("no message")
			return nil
		}
	}
}

func openTestFiles(t *testing.T, f *fakeClient) *App {
	t.Helper()
	a := newTestApp()
	a.client = f
	a.Update(containersMsg{items: f.containers})
	_, cmd := a.Update(key("F"))
	if a.files == nil || a.files.id != "web" {
		t.Fatal("F did not open the selected container's files")
	}
	if got := ansi.Strip(a.render()); !strings.Contains(got, "reading /") {
		t.Fatalf("no loading state:\n%s", got)
	}
	deliver(t, a, cmd)
	return a
}

func TestFilesListsAndMovesBetweenDirectories(t *testing.T) {
	f := filesClient()
	a := openTestFiles(t, f)
	got := ansi.Strip(a.render())
	for _, want := range []string{"NAME", "SIZE", "MODIFIED", "etc/", "app.log", "2.4kB", "lib64@", "files: web · / · 3 entries"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	if strings.Index(got, "etc/") > strings.Index(got, "app.log") {
		t.Fatal("directories are not listed first")
	}

	_, cmd := a.Update(key("enter"))
	deliver(t, a, cmd)
	got = a.render()
	if a.files.dir != "/etc" || !strings.Contains(ansi.Strip(got), "nginx.conf") || !strings.Contains(ansi.Strip(got), "-rwsr-xr-x") {
		t.Fatalf("enter did not open /etc:\n%s", ansi.Strip(got))
	}
	if strings.Contains(got, "\x1b[31m") {
		t.Fatal("a control sequence in a file name reached the terminal")
	}

	_, cmd = a.Update(key("left"))
	deliver(t, a, cmd)
	if a.files.dir != "/" {
		t.Fatalf("left went to %q", a.files.dir)
	}
	if e, _ := a.files.selected(); e.Name != "etc" {
		t.Fatalf("going up selected %q, not the directory just left", e.Name)
	}

	a.Update(key("esc"))
	if a.files != nil {
		t.Fatal("esc did not close the Files screen")
	}
}

func TestFilesFromArchiveNeedsNoNewReads(t *testing.T) {
	f := filesClient()
	f.filesArchive = true
	a := openTestFiles(t, f)
	if got := ansi.Strip(a.render()); !strings.Contains(got, "read from archive") {
		t.Fatalf("archive listing not marked:\n%s", got)
	}
	if _, cmd := a.Update(key("enter")); cmd != nil || a.files.dir != "/etc" {
		t.Fatal("moving into a directory the archive held read again")
	}
}

func TestFilesShowsTextAndSavesIt(t *testing.T) {
	f := filesClient()
	a := openTestFiles(t, f)
	_, cmd := a.Update(key("enter"))
	deliver(t, a, cmd)
	press(a, "down", "down")
	_, cmd = a.Update(key("enter"))
	deliver(t, a, cmd)
	if a.files.text == nil {
		t.Fatal("enter on a file did not show it")
	}
	got := ansi.Strip(a.render())
	for _, want := range []string{"1 │ worker_processes 1;", "2 │     events {}", "/etc/nginx.conf · 31B · 2 lines"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}

	dir := t.TempDir()
	a.Update(key("ctrl+s"))
	if a.files.prompt == nil || a.files.prompt.input.Value() != "."+string(filepath.Separator)+"nginx.conf" {
		t.Fatal("ctrl+s did not ask where to save, starting with ./nginx.conf")
	}
	a.files.prompt.input.SetValue(dir)
	_, cmd = a.Update(key("enter"))
	deliver(t, a, cmd)
	if !slices.Contains(f.actions, "copy from web /etc/nginx.conf "+dir) {
		t.Fatalf("no copy out: %v", f.actions)
	}
	if got := ansi.Strip(a.render()); !strings.Contains(got, "downloaded 1 file (31B) to "+dir) {
		t.Fatalf("result not shown:\n%s", got)
	}

	a.Update(key("esc"))
	if a.files.text != nil || a.files == nil {
		t.Fatal("esc did not go back to the list")
	}
}

func TestFilesBinaryFileIsNotShown(t *testing.T) {
	v := &filesView{}
	v.SetSize(80, 10)
	v.openText("/bin/app", []byte("ELF\x00\x01\x1b[2J"), 9)
	if got := ansi.Strip(v.View()); !strings.Contains(got, "binary file") || strings.Contains(v.View(), "\x1b[2J") {
		t.Fatalf("binary shown as text: %q", got)
	}
}

func TestFilesGoToPath(t *testing.T) {
	f := filesClient()
	a := openTestFiles(t, f)
	a.Update(key("p"))
	if a.files.prompt == nil {
		t.Fatal("p did not ask for a path")
	}
	a.files.prompt.input.SetValue("/etc/nginx.conf")
	_, cmd := a.Update(key("enter"))
	deliver(t, a, cmd) // stat
	if a.files.busy == "" {
		t.Fatal("a file path did not go on to read the file")
	}
	deliver(t, a, a.files.readText("/etc/nginx.conf"))
	if a.files.text == nil || a.files.text.path != "/etc/nginx.conf" {
		t.Fatal("going to a file path did not show the file")
	}

	a.Update(key("esc"))
	a.Update(key("p"))
	a.files.prompt.input.SetValue("/nope")
	_, cmd = a.Update(key("enter"))
	deliver(t, a, cmd)
	if got := ansi.Strip(a.render()); !strings.Contains(got, "open failed: Could not find the file /nope") {
		t.Fatalf("error not shown:\n%s", got)
	}
}

func TestFilesCopyInAsksFirst(t *testing.T) {
	f := filesClient()
	a := openTestFiles(t, f)
	src := filepath.Join(t.TempDir(), "app.log")
	if err := os.WriteFile(src, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.Update(key("u"))
	if a.files.prompt == nil {
		t.Fatal("u did not ask for a local path")
	}
	a.files.prompt.input.SetValue(src)
	_, cmd := a.Update(key("enter"))
	deliver(t, a, cmd)
	got := ansi.Strip(a.render())
	for _, want := range []string{"Upload to web", "file app.log (5B)", "/app.log exists and will be replaced", "(y/N)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	if slices.ContainsFunc(f.actions, func(s string) bool { return strings.HasPrefix(s, "copy to") }) {
		t.Fatal("copied before y")
	}
	_, cmd = a.Update(key("y"))
	deliver(t, a, deliver(t, a, cmd))
	if !slices.Contains(f.actions, "copy to web "+src+" /") {
		t.Fatalf("no copy in: %v", f.actions)
	}
	if got := ansi.Strip(a.render()); !strings.Contains(got, "uploaded 1 file (5B) to /app.log") {
		t.Fatalf("result not shown:\n%s", got)
	}

	a.Update(key("u"))
	a.files.prompt.input.SetValue(filepath.Join(t.TempDir(), "missing"))
	_, cmd = a.Update(key("enter"))
	deliver(t, a, cmd)
	if a.files.put != nil || !strings.Contains(ansi.Strip(a.render()), "upload:") {
		t.Fatal("a missing local path was not refused")
	}
}

func TestFilesEscStopsARunningRead(t *testing.T) {
	f := filesClient()
	a := openTestFiles(t, f)
	a.files.readText("/app.log")
	a.Update(key("esc"))
	if a.files == nil || a.files.busy != "" || !strings.Contains(ansi.Strip(a.render()), "stopped") {
		t.Fatal("esc did not stop the read and stay on the list")
	}
}

func TestFilesFromDetails(t *testing.T) {
	f := filesClient()
	a := newTestApp()
	a.client = f
	a.Update(containersMsg{items: f.containers})
	a.Update(key("d"))
	if a.details == nil {
		t.Fatal("no details")
	}
	a.Update(key("F"))
	if a.files == nil || a.screen() != a.files {
		t.Fatal("F in details did not open files on top")
	}
	a.Update(key("esc"))
	if a.screen() != a.details {
		t.Fatal("closing files did not return to details")
	}
}

func TestFileMode(t *testing.T) {
	for mode, want := range map[fs.FileMode]string{
		fs.ModeDir | 0o755:                 "drwxr-xr-x",
		fs.ModeSymlink | 0o777:             "lrwxrwxrwx",
		0o644:                              "-rw-r--r--",
		fs.ModeSetuid | 0o755:              "-rwsr-xr-x",
		fs.ModeSetgid | 0o640:              "-rw-r-S---",
		fs.ModeDir | fs.ModeSticky | 0o777: "drwxrwxrwt",
		fs.ModeDevice | fs.ModeCharDevice:  "c---------",
	} {
		if got := fileMode(mode); got != want {
			t.Errorf("fileMode(%v) = %s, want %s", mode, got, want)
		}
	}
}
