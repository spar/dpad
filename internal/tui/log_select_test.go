package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/docker"
)

func logSelectApp(t *testing.T, height int, texts ...string) (*App, *LogsView, *[]string) {
	t.Helper()
	got := stubClipboard(t)
	a := newTestApp()
	v := newTestLogsView(height)
	v.cancel = func() {}
	a.logs = v
	addLogLines(v, texts...)
	return a, v, got
}

func lastCopy(t *testing.T, got *[]string) string {
	t.Helper()
	if len(*got) == 0 {
		t.Fatal("nothing was copied")
	}
	return (*got)[len(*got)-1]
}

func TestLogsYYCopiesNewestLineAndKeepsFollowing(t *testing.T) {
	a, v, got := logSelectApp(t, 3, "one", "two", "\x1b[31mERROR\x1b[0m three")
	press(a, "y")
	if !v.sel.on || !strings.Contains(ansi.Strip(v.Footer()), "y copy") {
		t.Fatalf("y did not start selecting: %q", ansi.Strip(v.Footer()))
	}
	if s := ansi.Strip(v.Status()); !strings.Contains(s, "selecting line 3 of 3") {
		t.Fatalf("status = %q", s)
	}
	addLogLines(v, "four")
	if v.vp.AtBottom() {
		t.Fatal("a new line scrolled the selection while selecting")
	}
	run(a, a.update(key("y")))
	if c := lastCopy(t, got); c != "ERROR three" {
		t.Fatalf("copied %q, want the plain newest line", c)
	}
	if v.sel.on || a.logs == nil || !v.vp.AtBottom() {
		t.Fatalf("after copying: selecting %t, logs open %t, following %t", v.sel.on, a.logs != nil, v.vp.AtBottom())
	}
	if ansi.Strip(v.Status()) != "copied 1 line" {
		t.Fatalf("status = %q", ansi.Strip(v.Status()))
	}
}

func TestLogsSelectRangeCopiesShownLinesInOrder(t *testing.T) {
	a, v, got := logSelectApp(t, 10, "INFO a", "ERROR b", "INFO c", "ERROR d", "ERROR e", "INFO f")
	v.setQuery("ERROR")
	press(a, "y")
	a.update(tea.KeyPressMsg{Code: tea.KeyUp})
	press(a, "v")
	a.update(tea.KeyPressMsg{Code: tea.KeyUp})
	if s := ansi.Strip(v.Status()); !strings.Contains(s, "2 lines selected") {
		t.Fatalf("status = %q", s)
	}
	run(a, a.update(key("y")))
	if c := lastCopy(t, got); c != "ERROR b\nERROR d" {
		t.Fatalf("copied %q", c)
	}

	press(a, "y")
	a.update(tea.KeyPressMsg{Code: tea.KeyUp, Mod: tea.ModShift})
	press(a, "K")
	run(a, a.update(key("enter")))
	if c := lastCopy(t, got); c != "ERROR b\nERROR d\nERROR e" {
		t.Fatalf("shift+↑ and K copied %q", c)
	}
}

func TestLogsShiftYCopiesEveryShownLineWithPrefix(t *testing.T) {
	a, v, got := logSelectApp(t, 2)
	v.prefixWidth = len("worker")
	stamp := time.Date(2026, 12, 14, 9, 30, 0, 0, time.Local)
	v.Update(logBatchMsg{ch: v.ch, lines: []docker.LogLine{
		{Container: "api", Text: "ERROR timeout", Time: stamp},
		{Container: "web", Text: "INFO ready", Time: stamp},
		{Container: "worker", Text: "WARN retry", Stderr: true, Time: stamp},
	}})
	v.setQuery("ERROR|WARN")
	run(a, a.update(key("Y")))
	want := "api    | ERROR timeout\nworker | WARN retry"
	if c := lastCopy(t, got); c != want {
		t.Fatalf("copied %q, want %q", c, want)
	}
	if ansi.Strip(v.Status()) != "copied 2 lines" {
		t.Fatalf("status = %q", ansi.Strip(v.Status()))
	}

	v.timestamps = true
	v.setQuery("ready")
	run(a, a.update(key("Y")))
	if c := lastCopy(t, got); !strings.HasPrefix(c, "web    | ") || !strings.Contains(c, stamp.Format("15:04:05")) {
		t.Fatalf("timestamps on copied %q", c)
	}

	v.setQuery("nothing matches")
	before := len(*got)
	run(a, a.update(key("Y")))
	press(a, "y")
	if len(*got) != before || v.sel.on || !strings.Contains(v.Status(), "no lines to copy") {
		t.Fatalf("copying an empty filter: copies %d, selecting %t, status %q", len(*got)-before, v.sel.on, v.Status())
	}
}

func TestLogsEscLeavesSelectionNotLogs(t *testing.T) {
	a, v, got := logSelectApp(t, 5, "one", "two")
	press(a, "y", "k")
	press(a, "esc")
	if v.sel.on || a.logs == nil || len(*got) != 0 {
		t.Fatalf("esc: selecting %t, logs open %t, copies %d", v.sel.on, a.logs != nil, len(*got))
	}
	press(a, "y", "/")
	if v.sel.on || !v.searching {
		t.Fatal("/ did not leave selecting for the filter")
	}
}

func TestLogsSelectionScrollsAndSurvivesTrimming(t *testing.T) {
	a, v, got := logSelectApp(t, 4)
	texts := make([]string, 20)
	for i := range texts {
		texts[i] = fmt.Sprintf("line %d", i)
	}
	addLogLines(v, texts...)
	press(a, "y", "g")
	if v.vp.YOffset() != 0 || !strings.HasPrefix(ansi.Strip(v.View()), "line 0") {
		t.Fatalf("g did not bring the first line into view: %q", ansi.Strip(v.View()))
	}
	press(a, "j", "j")
	more := make([]string, maxLogLines)
	for i := range more {
		more[i] = "new"
	}
	addLogLines(v, more[:maxLogLines-19]...)
	if ansi.Strip(v.lines[0].line.Text) != "line 1" {
		t.Fatalf("first buffered line = %q, want one trimmed", v.lines[0].line.Text)
	}
	run(a, a.update(key("y")))
	if c := lastCopy(t, got); c != "line 2" {
		t.Fatalf("after trimming one line, copied %q, want the same line 2", c)
	}
}

func TestLogsSelectedLineIsHighlightedAcrossThePane(t *testing.T) {
	a, v, _ := logSelectApp(t, 3, "\x1b[32mINFO\x1b[0m short", "next")
	press(a, "y", "k")
	rows := strings.Split(v.View(), "\n")
	if got := ansi.Strip(rows[0]); got != "INFO short"+strings.Repeat(" ", 80-len("INFO short")) {
		t.Fatalf("selected row %q is not padded to the pane", got)
	}
	if strings.Contains(rows[0], "\x1b[32m") || rows[1] != "next" {
		t.Fatalf("rows = %q", rows)
	}
}

func TestLogsWrappedSelectionCoversEveryRow(t *testing.T) {
	a, v, got := logSelectApp(t, 6, strings.Repeat("a", 100), strings.Repeat("b", 100), "c")
	press(a, "w")
	if v.vp.lineAt(1) != 0 || v.vp.lineAt(2) != 1 || v.vp.lineAt(4) != 2 || v.vp.lineAt(5) != -1 {
		t.Fatalf("lineAt over wrapped rows: %d %d %d %d", v.vp.lineAt(1), v.vp.lineAt(2), v.vp.lineAt(4), v.vp.lineAt(5))
	}
	press(a, "y", "k")
	rows := strings.Split(v.View(), "\n")
	if !strings.Contains(rows[2], "\x1b[") || !strings.Contains(rows[3], "\x1b[") || strings.Contains(rows[0], "\x1b[") {
		t.Fatalf("wrapped selection rows = %q", rows)
	}
	run(a, a.update(key("y")))
	if c := lastCopy(t, got); c != strings.Repeat("b", 100) {
		t.Fatalf("copied %q", c)
	}
}

func TestLogsClickAndDragSelect(t *testing.T) {
	a, v, got := logSelectApp(t, 5, "zero", "one", "two", "three")
	a.mouse = true
	top := bodyTop - 1 + a.headerRows()
	a.Update(tea.MouseClickMsg{X: 3, Y: top + 1, Button: tea.MouseLeft})
	if !v.sel.on {
		t.Fatal("a click did not start selecting")
	}
	a.Update(tea.MouseMotionMsg{X: 3, Y: top + 3, Button: tea.MouseLeft})
	a.Update(tea.MouseMotionMsg{X: 3, Y: top + 9, Button: tea.MouseLeft})
	run(a, a.update(key("y")))
	if c := lastCopy(t, got); c != "one\ntwo\nthree" {
		t.Fatalf("drag copied %q", c)
	}
	a.Update(tea.MouseMotionMsg{X: 3, Y: top, Button: tea.MouseLeft})
	if v.sel.on {
		t.Fatal("motion without a click started selecting")
	}
}

func TestLogsLargeCopyOverSSHWarns(t *testing.T) {
	a, v, got := logSelectApp(t, 5)
	t.Setenv("SSH_CONNECTION", "10.0.0.1 22 10.0.0.2 22")
	addLogLines(v, strings.Repeat("x", osc52Limit+1))
	run(a, a.update(key("Y")))
	if len(*got) != 0 {
		t.Fatal("over SSH the native clipboard was written")
	}
	if s := ansi.Strip(v.Status()); !strings.Contains(s, "copied 1 line") || !strings.Contains(s, "ctrl+s") {
		t.Fatalf("status = %q", s)
	}
}

func BenchmarkLogsSelectView(b *testing.B) {
	v := benchmarkLogs(b)
	v.startSelect()
	v.moveCursor(-5, true)
	b.ReportAllocs()
	for b.Loop() {
		v.View()
	}
}
