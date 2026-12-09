package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/config"
)

// typeText sends each character of s as its own key press.
func typeText(a *App, s string) {
	for _, r := range s {
		a.Update(key(string(r)))
	}
}

func TestPaletteCommandsPressKeysTheAppKnows(t *testing.T) {
	a := newTestApp()
	a.mouse = true
	a.commands = []config.CustomCommand{{Name: "inspect", Key: "ctrl+o", Scope: config.ScopeContainer}}
	check := func(where string) {
		t.Helper()
		title, rows := a.helpRows()
		if len(commands(rows)) == 0 {
			t.Errorf("%s: the palette offers nothing", where)
		}
		for _, c := range commands(rows) {
			if got := pressKey(c.key).String(); got != c.key {
				t.Errorf("%s: %q presses %q", title, c.key, got)
			}
			if c.key == ":" || c.key == "ctrl+p" || c.name == "" {
				t.Errorf("%s: palette offers %+v", title, c)
			}
		}
	}
	for i := range a.tabs {
		a.active = i
		check(a.tabs[i].Title())
	}
	a.logs = newTestLogsView(10)
	check("logs")
	a.logs = nil
	a.mapView = &mapView{app: a, gen: 1}
	check("map")
}

func TestStatsPaletteLeavesCToContexts(t *testing.T) {
	a := newTestApp()
	a.active = 2
	_, rows := a.helpRows()
	for _, c := range commands(rows) {
		if c.key == "c" && c.name != "choose Docker context for this session (from a list tab)" {
			t.Errorf("Stats offers %+v, but c chooses a context there", c)
		}
	}
}

func TestPaletteRunsTheChosenAction(t *testing.T) {
	a := newTestApp()
	press(a, ":")
	if a.palette == nil || a.screen() != a.palette {
		t.Fatal(": did not open the palette")
	}
	all := len(a.palette.items)
	typeText(a, "go to vol")
	if n := len(a.palette.items); n == 0 || n >= all {
		t.Fatalf("search kept %d of %d actions", n, all)
	}
	if c, _ := a.palette.selected(); c.key != "6" {
		t.Fatalf("best match = %+v, want go to Volumes", c)
	}
	press(a, "enter")
	if a.palette != nil || a.active != 5 {
		t.Fatalf("enter left the palette open or didn't switch tab, active = %d", a.active)
	}
}

func TestPaletteExactKeyComesFirst(t *testing.T) {
	a := newTestApp()
	a.Update(pressKey("ctrl+p"))
	if a.palette == nil {
		t.Fatal("ctrl+p did not open the palette")
	}
	typeText(a, "o")
	if c, _ := a.palette.selected(); c.key != "o" {
		t.Fatalf("typing o selects %+v, want settings", c)
	}
	press(a, "enter")
	if a.settings == nil {
		t.Fatal("running o did not open settings")
	}
}

func TestPaletteEscClosesWithoutRunning(t *testing.T) {
	a := newTestApp()
	press(a, ":")
	typeText(a, "quit")
	press(a, "esc")
	if a.palette != nil || a.screen() != nil {
		t.Fatal("esc did not close the palette")
	}
	press(a, ":")
	typeText(a, "zzzz")
	if !strings.Contains(ansi.Strip(a.render()), "no matching actions") {
		t.Fatalf("no-match view:\n%s", ansi.Strip(a.render()))
	}
	press(a, "enter")
	if a.palette != nil {
		t.Fatal("enter with nothing found should close the palette")
	}
}

func TestPaletteMovesWithArrowsAndCtrlN(t *testing.T) {
	a := newTestApp()
	press(a, ":")
	first, _ := a.palette.selected()
	a.Update(pressKey("ctrl+n"))
	if c, _ := a.palette.selected(); c == first {
		t.Fatal("ctrl+n did not move down")
	}
	a.Update(pressKey("up"))
	if c, _ := a.palette.selected(); c != first {
		t.Fatal("up did not move back")
	}
}

func TestPaletteInLogsRunsLogKeys(t *testing.T) {
	a := newTestApp()
	a.logs = newTestLogsView(10)
	a.logs.cancel = func() {}
	press(a, ":")
	if a.palette == nil || !strings.Contains(a.palette.Status(), "Logs") {
		t.Fatal(": in logs did not open the logs palette")
	}
	typeText(a, "timestamps")
	press(a, "enter")
	if a.palette != nil || a.logs == nil || !a.logs.timestamps {
		t.Fatal("running t from the palette did not show timestamps in the logs")
	}
}

func TestMapOpensHelpAndPalette(t *testing.T) {
	a := openTestMap(t, 120)
	press(a, "?")
	if !a.help || !strings.Contains(ansi.Strip(a.render()), "close the Map") {
		t.Fatal("? in the Map did not show its help")
	}
	press(a, "x", ":")
	typeText(a, "close the map")
	press(a, "enter")
	if a.mapView != nil {
		t.Fatal("running esc from the palette did not close the Map")
	}
}

func TestFuzzyScoreRanksWordsAndRuns(t *testing.T) {
	for _, tc := range []struct{ query, better, worse string }{
		{"rest", "restart selected containers", "reverse sort"},
		{"map", "map: which domains reach", "compose maps"},
		{"sh", "open a shell", "refresh now"},
	} {
		b, okB := fuzzyScore(tc.better, tc.query)
		w, okW := fuzzyScore(tc.worse, tc.query)
		if !okB || (okW && w >= b) {
			t.Errorf("%q: %q scores %d (%v), %q scores %d (%v)", tc.query, tc.better, b, okB, tc.worse, w, okW)
		}
	}
	for _, tc := range []struct {
		s, query string
		want     bool
	}{
		{"prune images", "pr img", true},
		{"choose a color theme", "colth", true},
		{"stop", "pots", false},
		{"open a shell", "oel", false},
	} {
		if _, ok := fuzzyScore(tc.s, tc.query); ok != tc.want {
			t.Errorf("fuzzyScore(%q, %q) matched = %v, want %v", tc.s, tc.query, ok, tc.want)
		}
	}
}
