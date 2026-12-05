package tui

import (
	"errors"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/docker"
)

func psRows(n int) [][]string {
	rows := make([][]string, n)
	for i := range rows {
		rows[i] = []string{"root", string(rune('a' + i%26)), "1", "0", "10:00", "?", "00:00:01", "worker --id " + string(rune('a'+i%26))}
	}
	return rows
}

var psTitles = []string{"UID", "PID", "PPID", "C", "STIME", "TTY", "TIME", "CMD"}

func TestProcessesOpenRefreshAndClose(t *testing.T) {
	f := &fakeClient{
		containers: []container.Summary{{ID: "web", Names: []string{"/web"}}},
		procs:      docker.Processes{Titles: psTitles, Rows: [][]string{{"root", "4242", "1", "3", "10:00", "?", "00:01:07", "nginx: master process nginx -g daemon off;"}}},
	}
	a := newTestApp()
	a.client = f
	a.Update(containersMsg{items: f.containers})
	_, load := a.Update(key("T"))
	if a.processes == nil || a.processes.id != "web" || load == nil {
		t.Fatal("T did not open the selected container's processes")
	}
	if !strings.Contains(a.render(), "reading processes") {
		t.Fatal("no loading state")
	}
	_, tick := a.Update(load())
	got := ansi.Strip(a.render())
	for _, want := range []string{"PID", "CMD", "4242", "00:01:07", "nginx: master process", "processes: web · 1 process · every 2s"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
	if tick == nil {
		t.Fatal("no refresh scheduled")
	}
	v := a.processes
	if cmd := v.Update(processesTickMsg{v: v, gen: v.gen}); cmd == nil {
		t.Fatal("tick did not reload")
	}
	if cmd := v.Update(processesTickMsg{v: v, gen: v.gen - 1}); cmd != nil {
		t.Fatal("stale tick reloaded")
	}

	f.procsErr = errors.New("Error response from daemon: container web is not running")
	v.Update(v.load()())
	if got := ansi.Strip(a.render()); !strings.Contains(got, "is not running") || !strings.Contains(got, "retrying") {
		t.Fatalf("error not shown:\n%s", got)
	}
	f.procsErr = nil
	if cmd := v.Update(v.load()()); cmd == nil || v.err != nil {
		t.Fatal("did not recover or stopped refreshing after an error")
	}

	a.Update(key("esc"))
	if a.processes != nil || v.ctx.Err() == nil {
		t.Fatal("esc did not close processes and cancel its reads")
	}
	if cmd := v.Update(processesTickMsg{v: v, gen: v.gen}); cmd != nil {
		t.Fatal("closed screen kept refreshing")
	}
}

func TestProcessesFromDetailsReturnsThere(t *testing.T) {
	f := &fakeClient{
		containers: []container.Summary{{ID: "web", Names: []string{"/web"}}},
		inspect:    container.InspectResponse{ID: "web", Name: "/web"},
	}
	a := newTestApp()
	a.client = f
	a.Update(containersMsg{items: f.containers})
	a.Update(key("d"))
	if !strings.Contains(a.details.Footer(), "processes") {
		t.Fatal("details footer does not offer T")
	}
	a.Update(key("T"))
	if a.screen() != a.processes || a.processes.id != "web" {
		t.Fatal("T in details did not open processes on top")
	}
	a.Update(key("d"))
	if a.processes != nil || a.screen() != a.details {
		t.Fatal("d did not return to the open details")
	}
	a.Update(key("T"))
	a.Update(key("T"))
	if a.processes != nil || a.screen() != a.details {
		t.Fatal("T did not toggle processes off")
	}
}

func TestProcessesScrollAndNarrowColumns(t *testing.T) {
	f := &fakeClient{procs: docker.Processes{Titles: psTitles, Rows: psRows(40)}}
	a := newTestApp()
	a.client = f
	v := &processesView{ctx: a.ctx, cancel: func() {}, client: f, id: "web", name: "web"}
	a.processes = v
	v.SetSize(60, 10)
	v.Update(v.load()())
	got := ansi.Strip(v.View())
	header, _, _ := strings.Cut(got, "\n")
	if strings.Contains(header, "STIME") || !strings.Contains(header, "CMD") || !strings.Contains(header, "TIME") {
		t.Fatalf("narrow table kept the wrong columns: %q", header)
	}
	for line := range strings.SplitSeq(got, "\n") {
		if ansi.StringWidth(line) > 60 {
			t.Fatalf("line wider than 60: %q", line)
		}
	}
	a.Update(key("G"))
	if v.top != 40-9 {
		t.Fatalf("G scrolled to %d", v.top)
	}
	if !strings.Contains(v.Status(), "rows 32-40") {
		t.Fatalf("status: %s", v.Status())
	}
	a.Update(key("g"))
	a.Update(key("k"))
	if v.top != 0 {
		t.Fatal("scrolled above the first row")
	}
}

func TestProcessesHiddenOnEventsTab(t *testing.T) {
	a := newTestApp()
	a.client = &fakeClient{}
	a.Update(key("5"))
	a.Update(key("T"))
	if a.processes != nil {
		t.Fatal("T opened processes on the Events tab")
	}
}

// Windows containers return their own columns; these came from a
// nanoserver:ltsc2025 container on Docker 29.7.2.
func TestProcessesWindowsColumns(t *testing.T) {
	f := &fakeClient{procs: docker.Processes{
		Titles: []string{"Name", "PID", "CPU", "Private Working Set"},
		Rows: [][]string{
			{"smss.exe", "3036", "00:00:00.031", "360.4kB"},
			{"svchost.exe", "7540", "00:00:01.109", "15.95MB"},
			{"PING.EXE", "7864", "00:00:00.015", "679.9kB"},
		},
	}}
	v := &processesView{ctx: t.Context(), cancel: func() {}, client: f, id: "win", name: "win"}
	v.SetSize(60, 10)
	v.Update(v.load()())
	got := ansi.Strip(v.View())
	for _, want := range []string{"Private Working Set", "svchost.exe", "7540", "00:00:01.109", "15.95MB"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q:\n%s", want, got)
		}
	}
}
