package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
)

func projectLogsApp(t *testing.T, height int) (*App, *LogsView) {
	t.Helper()
	a, v, _ := logSelectApp(t, height)
	v.name, v.prefixWidth, v.colors = "project shop", 6, render.NameColors{}
	return a, v
}

// addFrom adds n lines from a container, a second apart from at on.
func addFrom(v *LogsView, name string, at, n int) {
	lines := make([]docker.LogLine, n)
	for i := range lines {
		lines[i] = docker.LogLine{Time: time.Unix(int64(at+i), 0), Container: name, Text: fmt.Sprintf("%s %d", name, i)}
	}
	v.Update(logBatchMsg{ch: v.ch, lines: lines})
}

func TestLogsHidePickerStartsOnTheNoisiestContainer(t *testing.T) {
	a, v := projectLogsApp(t, 10)
	addFrom(v, "db", 0, 30)      // the most lines, but long ago
	addFrom(v, "api", 1000, 2)   // quiet
	addFrom(v, "mailer", 990, 9) // noisy now
	press(a, "H")
	if a.logSources == nil {
		t.Fatal("H did not open the container list")
	}
	rows := strings.Split(ansi.Strip(a.logSources.View()), "\n")
	for i, want := range []string{"mailer 9 9 shown", "api 2 2 shown", "db 0 30 shown"} {
		if got := strings.Join(strings.Fields(rows[i+1]), " "); got != want {
			t.Errorf("row %d = %q, want %q", i+1, got, want)
		}
	}
	press(a, "space")
	if !strings.Contains(ansi.Strip(a.logSources.View()), "hidden") || v.visible != 32 {
		t.Fatalf("space did not hide the mailer: %d lines shown", v.visible)
	}
	press(a, "esc")
	if a.logSources != nil || a.logs == nil {
		t.Fatal("esc did not go back to the logs")
	}
	if s := ansi.Strip(v.Status()); !strings.Contains(s, "1 container hidden") {
		t.Fatalf("status = %q", s)
	}
	addFrom(v, "mailer", 1100, 3)
	if strings.Contains(ansi.Strip(v.View()), "mailer") {
		t.Fatal("new lines of a hidden container are shown")
	}
	press(a, "H", "a", "esc")
	if v.visible != 44 || strings.Contains(ansi.Strip(v.Status()), "hidden") {
		t.Fatalf("show all: %d lines shown, status %q", v.visible, ansi.Strip(v.Status()))
	}
}

func TestLogsHideContainerOfSelectedLine(t *testing.T) {
	a, v := projectLogsApp(t, 5)
	addFrom(v, "api", 0, 20)
	addFrom(v, "mailer", 20, 20)
	press(a, "y", "H")
	if v.sel.on || a.logSources != nil || v.visible != 20 || !v.vp.AtBottom() {
		t.Fatalf("y H: selecting %t, %d lines shown, following %t", v.sel.on, v.visible, v.vp.AtBottom())
	}
	if s := ansi.Strip(v.Status()); !strings.Contains(s, "hid mailer") {
		t.Fatalf("status = %q", s)
	}
	press(a, "y", "H")
	if out := ansi.Strip(v.View()); !strings.Contains(out, "hidden container") {
		t.Fatalf("with every container hidden the pane shows %q", out)
	}
}

func TestLogsHideCombinesWithFilterCopyAndSave(t *testing.T) {
	a, v := projectLogsApp(t, 10)
	got := stubClipboard(t)
	addFrom(v, "api", 0, 3)
	addFrom(v, "mailer", 3, 3)
	v.setHidden("mailer", true)
	v.setQuery("1")
	run(a, a.update(key("Y")))
	if c := lastCopy(t, got); c != "api    | api 1" {
		t.Fatalf("copied %q", c)
	}
	if msg := v.save(t.TempDir(), time.Now()); !strings.Contains(msg, "saved 1 buffered line ") {
		t.Fatalf("save = %q", msg)
	}
}

func TestLogsHiddenContainerDoesNotPushOthersOut(t *testing.T) {
	a, v := projectLogsApp(t, 5)
	addFrom(v, "mailer", 0, 10)
	addFrom(v, "api", 10, 10)
	v.setHidden("mailer", true)
	press(a, "y", "k", "v", "k")
	cursor, anchor := v.lines[v.sel.cursor].line.Text, v.lines[v.sel.anchor].line.Text
	addFrom(v, "mailer", 20, maxLogLines+500)
	if len(v.lines) != maxLogLines || v.visible != 10 {
		t.Fatalf("%d lines buffered, %d shown; want all 10 of api's kept", len(v.lines), v.visible)
	}
	if c, n := v.lines[v.sel.cursor].line.Text, v.lines[v.sel.anchor].line.Text; c != cursor || n != anchor {
		t.Fatalf("trimming moved the selection from %q-%q to %q-%q", cursor, anchor, c, n)
	}
	addFrom(v, "api", 10000, maxLogLines-5)
	if len(v.lines) != maxLogLines || v.visible != maxLogLines || v.lines[0].line.Text != "api 5" {
		t.Fatalf("%d buffered, %d shown, first %q", len(v.lines), v.visible, v.lines[0].line.Text)
	}
}

func TestLogsHideKeepsPausedPosition(t *testing.T) {
	_, v := projectLogsApp(t, 3)
	for i := range 20 {
		addFrom(v, []string{"api", "mailer"}[i%2], i, 1)
	}
	v.vp.SetYOffset(10)
	top := v.lines[v.shown[10]].line.Time
	v.setHidden("mailer", true)
	if got := v.lines[v.shown[v.vp.YOffset()]].line.Time; !got.Equal(top) {
		t.Fatalf("hiding moved the paused view from %v to %v", top, got)
	}
}

func TestSingleContainerLogsHaveNothingToHide(t *testing.T) {
	a, v, _ := logSelectApp(t, 5, "one")
	press(a, "H")
	if a.logSources != nil || v.notice == "" || strings.Contains(ansi.Strip(v.Footer()), "H hide") {
		t.Fatal("H is offered in the logs of one container")
	}
}

func TestProjectLogsFooterNamesHideAt80Columns(t *testing.T) {
	_, v := projectLogsApp(t, 5)
	footer := ansi.Strip(v.Footer())
	if !strings.Contains(footer, "H hide containers") || !strings.Contains(footer, "ctrl+s save") || ansi.StringWidth(footer) > 80 {
		t.Fatalf("footer at 80 columns: %q", footer)
	}
}

// BenchmarkLogsBatchHidden is BenchmarkLogsBatchAndView while a hidden
// container fills half of the buffer and keeps logging.
func BenchmarkLogsBatchHidden(b *testing.B) {
	v := benchmarkLogs(b)
	for i := range v.lines {
		v.lines[i].line.Container = []string{"api", "mailer"}[i%2]
	}
	v.setHidden("mailer", true)
	batch := []docker.LogLine{{Container: "mailer", Text: `level=error msg="connection refused"`}}
	b.ReportAllocs()
	for b.Loop() {
		v.Update(logBatchMsg{ch: v.ch, lines: batch})
		v.View()
	}
}
