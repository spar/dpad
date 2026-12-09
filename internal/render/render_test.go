package render

import (
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/theme"
)

func TestPorts(t *testing.T) {
	ports := []container.PortSummary{
		{IP: netip.MustParseAddr("0.0.0.0"), PrivatePort: 80, PublicPort: 8080, Type: "tcp"},
		{IP: netip.MustParseAddr("::"), PrivatePort: 80, PublicPort: 8080, Type: "tcp"},
		{PrivatePort: 443, Type: "tcp"},
		{PrivatePort: 53, PublicPort: 5353, Type: "udp"},
		{IP: netip.MustParseAddr("127.0.0.1"), PrivatePort: 5432, PublicPort: 5432, Type: "tcp"},
		{IP: netip.MustParseAddr("::1"), PrivatePort: 6379, PublicPort: 6379, Type: "tcp"},
	}
	if got, want := Ports(ports), "5353→53/udp, 8080→80/tcp, 443/tcp, 127.0.0.1:5432→5432/tcp, [::1]:6379→6379/tcp"; got != want {
		t.Errorf("Ports = %q, want %q", got, want)
	}
}

func TestExitCode(t *testing.T) {
	for status, want := range map[string]int{
		"Exited (137) 2 hours ago": 137,
		"Exited (0) 1 second ago":  0,
		"Up 3 minutes":             0,
	} {
		if got := ExitCode(status); got != want {
			t.Errorf("ExitCode(%q) = %d, want %d", status, got, want)
		}
	}
}

func TestImageSummary(t *testing.T) {
	items := []image.Summary{{Size: 1_000_000, RepoTags: []string{"a:1"}}, {Size: 500_000}}
	if got, want := ImageSummary(items), "2 images · 1.5MB total · 1 dangling"; got != want {
		t.Errorf("ImageSummary = %q, want %q", got, want)
	}
}

func TestSplitRepoTag(t *testing.T) {
	for in, want := range map[string][2]string{
		"nginx:latest":            {"nginx", "latest"},
		"registry:5000/app:v1.2":  {"registry:5000/app", "v1.2"},
		"registry:5000/app":       {"registry:5000/app", "<none>"},
		"ghcr.io/org/tool:1-slim": {"ghcr.io/org/tool", "1-slim"},
	} {
		repo, tag := SplitRepoTag(in)
		if repo != want[0] || tag != want[1] {
			t.Errorf("SplitRepoTag(%q) = %q, %q; want %q, %q", in, repo, tag, want[0], want[1])
		}
	}
}

func TestDetectLevel(t *testing.T) {
	tests := []struct {
		line  string
		want  Level
		token string
	}{
		{`{"level":"error","msg":"boom"}`, LevelError, "error"},
		{`time=now level=warn msg=slow`, LevelWarn, "warn"},
		{`2026/11/10 [error] 12#12: connect() failed`, LevelError, "error"},
		{`INFO server started`, LevelInfo, "INFO"},
		{`[DEBUG] cache miss`, LevelDebug, "DEBUG"},
		{`no errors here`, LevelNone, ""},
		{`GET /information 200`, LevelNone, ""},
	}
	for _, tt := range tests {
		lvl, s, e := DetectLevel(tt.line)
		token := ""
		if s >= 0 {
			token = tt.line[s:e]
		}
		if lvl != tt.want || token != tt.token {
			t.Errorf("DetectLevel(%q) = %v %q, want %v %q", tt.line, lvl, token, tt.want, tt.token)
		}
	}
}

func TestHighlightKeepsText(t *testing.T) {
	line := "ERROR failed to connect to db (ünïcode)"
	out := highlight(line, regexp.MustCompile("db|ü"))
	if got := ansi.Strip(out); got != line {
		t.Errorf("highlight changed text: %q", got)
	}
}

func TestStatsRatesDistinguishUnknownIdleAndTotals(t *testing.T) {
	s := docker.Stats{Name: "web", NetRx: 1000, NetTx: 2000, BlockRead: 3000, BlockWrite: 4000}
	if row := StatsRateRow(s, docker.Rates{}); row[6] != "— / —" || row[7] != "— / —" {
		t.Fatal("unavailable throughput was shown as zero")
	}
	if row := StatsRateRow(s, docker.Rates{NetValid: true, BlockValid: true}); row[6] != "0B/s / 0B/s" || row[7] != "0B/s / 0B/s" {
		t.Fatalf("idle throughput was not measured zero: %v", row)
	}
	if row := StatsRateRow(s, docker.Rates{NetRx: 1500, NetTx: 2500, NetValid: true}); !strings.Contains(row[6], "kB/s") || row[7] != "— / —" {
		t.Fatalf("rate units/availability incorrect: %v", row)
	}
	if row := StatsRow(s); strings.Contains(row[6], "/s") || row[6] == "— / —" {
		t.Fatal("snapshot/totals rendering changed")
	}
}

func TestTableAlignment(t *testing.T) {
	tbl := Table{
		Columns: []Column{{Header: "NAME"}, {Header: "SIZE", Align: Right}},
		Rows:    [][]string{{Bold.Render("a"), "1MB"}, {"longer-name", "100MB"}},
	}
	lines := strings.Split(ansi.Strip(tbl.String()), "\n")
	want := []string{
		"NAME           SIZE",
		"a               1MB",
		"longer-name   100MB",
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i, lines[i], want[i])
		}
	}
}

func TestTableWindow(t *testing.T) {
	tbl := Table{Columns: []Column{{Header: "N"}}}
	for _, r := range []string{"r0", "r1", "r2", "r3", "r4"} {
		tbl.Rows = append(tbl.Rows, []string{r})
	}
	for _, tt := range []struct {
		selected, height int
		want             string
	}{
		{-1, 3, "N|r0|r1"},
		{1, 3, "N|r0|r1"},
		{4, 3, "N|r3|r4"},
		{2, 10, "N|r0|r1|r2|r3|r4"},
	} {
		got := strings.ReplaceAll(ansi.Strip(tbl.Window(tt.selected, tt.height)), "\n", "|")
		if got != tt.want {
			t.Errorf("Window(%d, %d) = %q, want %q", tt.selected, tt.height, got, tt.want)
		}
	}
}

func BenchmarkTableWindow(b *testing.B) {
	tbl := Table{Columns: ContainerColumns, Width: 160}
	for i := range 200 {
		tbl.Rows = append(tbl.Rows, []string{
			Dim.Render("0123456789ab"), Bold.Render(fmt.Sprintf("service-%d", i)), "nginx:1.27-alpine",
			Success.Render("running"), Success.Render("Up 3 hours"), HealthBadge("healthy"), "8080→80/tcp",
		})
	}
	for b.Loop() {
		_ = tbl.Window(100, 40)
	}
}

func TestTableTrimsStyledEmptyCells(t *testing.T) {
	tbl := Table{
		Columns: []Column{{Header: "NAME"}, {Header: "PORTS"}},
		Rows:    [][]string{{"web", portsStyle().Render("")}},
	}
	if got := ansi.Strip(strings.Split(tbl.String(), "\n")[1]); got != "web" {
		t.Errorf("row = %q, want trailing padding trimmed", got)
	}
}

func TestWidthMatchesAnsi(t *testing.T) {
	for _, s := range []string{
		"", "plain", Bold.Render("bold"), portsStyle().Render(""), Dim.Render("0123456789ab") + "  x",
		"8080→80/tcp", Bar(42, 10), HealthBadge("healthy"), "\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\",
		"tab\there", "日本語", "e\u0301",
	} {
		if got, want := width(s), ansi.StringWidth(s); got != want {
			t.Errorf("width(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestPreparedTableMatchesFreshAcrossViewports(t *testing.T) {
	t1 := Table{Columns: []Column{{Header: "NAME", Max: 12}, {Header: "CPU", Align: Right}}, Rows: [][]string{{Bold.Render("alpha"), Bar(40, 10)}, {"long-name-off-screen", Bar(90, 10)}, {"東京", "1"}, {"♥️ combine\u0301", "2"}}, Width: 40}
	prepared := t1.Prepare()
	for _, w := range []int{20, 40, 80} {
		t1.Width = w
		prepared.Width = w
		for _, selected := range []int{-1, 0, 2, 3} {
			for _, height := range []int{2, 4, 10} {
				if got, want := prepared.Window(selected, height), t1.Window(selected, height); got != want {
					t.Fatalf("width=%d selection=%d height=%d\n%s\n%s", w, selected, height, got, want)
				}
			}
		}
	}
	for _, s := range []string{"▾ project ▲ · — →", Bar(100, 10), "♥️", "▸\u0301", "→\u200d🙂", "✗ unhealthy"} {
		if got, want := width(s), ansi.StringWidth(s); got != want {
			t.Fatalf("width(%q)=%d want %d", s, got, want)
		}
	}
	t1.Columns[0].Header = "changed"
	if strings.Contains(ansi.Strip(prepared.String()), "changed") {
		t.Fatal("prepared table retained mutable column headers")
	}
}

func TestPrintableASCIITruncationMatchesANSI(t *testing.T) {
	for _, s := range []string{"", "short", strings.Repeat("f", 64), "a b!c~d", "\x1b[31mred text\x1b[0m", "hello\tworld", "你好世界", "🙂🙂🙂", "e\u0301long", "♥️ test"} {
		for _, limit := range []int{0, 1, 2, 5, 40, 80} {
			if got, want := truncate(s, limit), ansi.Truncate(s, limit, "…"); got != want {
				t.Fatalf("truncate(%q,%d)=%q want %q", s, limit, got, want)
			}
		}
	}
}

func TestPreparedViewportStart(t *testing.T) {
	tbl := (Table{Columns: []Column{{Header: "NAME"}}, Rows: [][]string{{"one"}, {"two"}, {"three"}, {"four"}}}).Prepare()
	if got := ansi.Strip(tbl.WindowFrom(2, 3, 1)); got != "NAME\ntwo\nthree" {
		t.Fatal(got)
	}
	if got := ansi.Strip(tbl.WindowFrom(-1, 3, -10)); got != "NAME\none\ntwo" {
		t.Fatal(got)
	}
	if got := ansi.Strip(tbl.WindowFrom(-1, 3, 99)); got != "NAME" {
		t.Fatal(got)
	}
}

func TestStatsSnapshotTablePlainDropsBars(t *testing.T) {
	items := []docker.Stats{{Name: "web", CPUPercent: 42, MemUsage: 1 << 20, MemLimit: 4 << 20, MemPercent: 25, PIDs: 3}}
	if got := ansi.Strip(StatsSnapshotTable(items, false).String()); !strings.Contains(got, "░") {
		t.Fatalf("terminal output lost its bars:\n%s", got)
	}
	got := ansi.Strip(StatsSnapshotTable(items, true).String())
	if strings.ContainsAny(got, "█░") {
		t.Fatalf("plain output kept bars:\n%s", got)
	}
}

func TestSelectedRowKeepsBarColors(t *testing.T) {
	bar := Bar(90, 10)
	out := Table{Columns: []Column{{Header: "NAME"}, {}, {Header: "PIDS"}}, Rows: [][]string{{"web", bar, "3"}}}.Window(0, 5)
	if !strings.Contains(out, "\x1b[27m"+bar+"\x1b[7m") {
		t.Fatalf("selected bar was reversed: %q", out)
	}
	if got, want := ansi.Strip(out), "NAME                PIDS\nweb    "+ansi.Strip(bar)+"   3"; got != want {
		t.Fatalf("selected row text = %q, want %q", got, want)
	}
}

func TestTableFitsWidthByDroppingAndShrinkingColumns(t *testing.T) {
	cols := []Column{{Header: "ID", Drop: 1}, {Header: "NAME", Min: 8}, {Header: "STATE"}, {Header: "EXTRA", Drop: 2}, {Header: "PORTS", Min: 6}}
	rows := [][]string{{"0123456789ab", "a-very-long-container-name", "running", "something", "8080→80/tcp"}}
	full := ansi.Strip(Table{Columns: cols, Rows: rows}.String())
	if got := ansi.Strip(Table{Columns: cols, Rows: rows, Width: 200}.String()); got != full {
		t.Fatalf("a table that fits changed:\n%s", got)
	}
	for _, tc := range []struct {
		width int
		want  string
	}{
		// Shrinking to minimum widths is enough, so nothing is hidden.
		{70, "ID             NAME                  STATE     EXTRA       PORTS\n0123456789ab   a-very-long-contai…   running   something   8080→80/tcp"},
		// ID goes first.
		{50, "NAME             STATE     EXTRA       PORTS\na-very-long-c…   running   something   8080→80/tcp"},
		// Then EXTRA, and what's left can't fit even at minimum widths.
		{36, "NAME           STATE     PORTS\na-very-long…   running   8080→80/tcp"},
		{28, "NAME       STATE     PORTS\na-very-…   running   8080→8…"},
	} {
		got := ansi.Strip(Table{Columns: cols, Rows: rows, Width: tc.width}.String())
		if got != tc.want {
			t.Errorf("width %d:\n%s\nwant:\n%s", tc.width, got, tc.want)
		}
		for l := range strings.SplitSeq(got, "\n") {
			if ansi.StringWidth(l) > tc.width {
				t.Errorf("width %d: line %q is %d wide", tc.width, l, ansi.StringWidth(l))
			}
		}
	}
}

func TestAccentTintsHeaderAndSelectionAndKeepsBars(t *testing.T) {
	t.Cleanup(func() { SetAccent(nil) })
	SetAccent(lipgloss.Color("6"))
	bar := Bar(90, 10)
	out := Table{Columns: []Column{{Header: "NAME"}, {}, {Header: "PIDS"}}, Rows: [][]string{{"web", bar, "3"}}}.Window(0, 5)
	if !strings.HasPrefix(out, Header.Render("NAME")) {
		t.Fatalf("header not in the accent: %q", out)
	}
	row := strings.Split(out, "\n")[1]
	bg := sgrPrefix(lipgloss.NewStyle().Background(lipgloss.Color("6")))
	if !strings.HasPrefix(row, sgrPrefix(Selected)) || !strings.Contains(row, bg) {
		t.Fatalf("selected row lacks the accent background: %q", row)
	}
	if strings.Contains(row, "\x1b[7m") {
		t.Fatalf("selected row is reversed: %q", row)
	}
	for _, seg := range strings.Split(row, "\x1b[m")[1:] {
		if seg != "" && !strings.HasPrefix(seg, bg) {
			t.Fatalf("a run after a reset lost the row background: %q", row)
		}
	}
	if got, want := ansi.Strip(out), "NAME                PIDS\nweb    "+ansi.Strip(bar)+"   3"; got != want {
		t.Fatalf("selected row text = %q, want %q", got, want)
	}
}

func TestAccentKeepsReverseSelectionWithoutColor(t *testing.T) {
	t.Cleanup(func() { colorDisabled = false; SetAccent(nil) })
	colorDisabled = true
	SetAccent(lipgloss.Color("6"))
	out := Table{Columns: []Column{{Header: "NAME"}}, Rows: [][]string{{"web"}}}.Window(0, 5)
	if !strings.Contains(out, "\x1b[7m") {
		t.Fatalf("selection would be invisible without color: %q", out)
	}
}

func TestThemeDrivesStyles(t *testing.T) {
	t.Cleanup(func() { ApplyTheme(theme.Default()) })
	// The default theme keeps the terminal's ANSI colors.
	if got, want := StateStyle("running", 0).Render("x"), lipgloss.NewStyle().Foreground(lipgloss.Color("2")).Render("x"); got != want {
		t.Errorf("default running = %q, want %q", got, want)
	}
	matrix, err := theme.Load("matrix", "")
	if err != nil {
		t.Fatal(err)
	}
	gen := ThemeGeneration()
	ApplyTheme(matrix)
	if ThemeGeneration() == gen {
		t.Error("generation did not change")
	}
	if got, want := StateStyle("running", 0).Render("x"), lipgloss.NewStyle().Foreground(lipgloss.Color("#00ff41")).Render("x"); got != want {
		t.Errorf("matrix running = %q, want %q", got, want)
	}
	if !strings.Contains(Swatch(matrix), "█") {
		t.Error("swatch is empty")
	}
}

func TestLogLineWidthMatchesRenderedLine(t *testing.T) {
	at := time.Unix(1700000000, 0)
	for _, c := range []struct {
		line       docker.LogLine
		prefix     int
		timestamps bool
	}{
		{docker.LogLine{Text: "INFO ready"}, 0, false},
		{docker.LogLine{Text: "ERROR failed", Stderr: true, Time: at}, 0, true},
		{docker.LogLine{Container: "web", Text: "WARN retry", Time: at}, 8, true},
		{docker.LogLine{Container: "a-long-name", Text: "plain", Stderr: true}, 4, true},
	} {
		got := LogLineWidth(c.line, c.prefix, c.timestamps, ansi.StringWidth(c.line.Text))
		if want := ansi.StringWidth(LogLine(c.line, lipgloss.NewStyle(), c.prefix, c.timestamps, nil)); got != want {
			t.Errorf("LogLineWidth(%+v) = %d, rendered width %d", c.line, got, want)
		}
	}
}

func TestStatusLineBoldsNumbers(t *testing.T) {
	ApplyTheme(theme.Default())
	got := StatusLine("55 containers · 3/55 running · CPU 8.7% · MEM 20.88GiB · v29.9.3 at 05:14:18 · " + Error.Render("disk 7 failed"))
	if ansi.Strip(got) != "55 containers · 3/55 running · CPU 8.7% · MEM 20.88GiB · v29.9.3 at 05:14:18 · disk 7 failed" {
		t.Fatalf("text changed: %q", ansi.Strip(got))
	}
	for _, n := range []string{"55", "3", "8.7%", "20.88GiB"} {
		if !strings.Contains(got, Bold.Render(n)) {
			t.Errorf("%s not bold in %q", n, got)
		}
	}
	for _, n := range []string{"29", "05", "7"} {
		if strings.Contains(got, Bold.Render(n)) {
			t.Errorf("%s should not be bold in %q", n, got)
		}
	}
}

func TestUptimeShowsTwoUnits(t *testing.T) {
	for d, want := range map[time.Duration]string{
		45 * time.Second:               "45s",
		12*time.Minute + 5*time.Second: "12m",
		2*time.Hour + 14*time.Minute:   "2h 14m",
		4*24*time.Hour + 3*time.Hour:   "4d 3h",
		-time.Second:                   "0s",
	} {
		if got := Uptime(d); got != want {
			t.Errorf("Uptime(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestStatusAgeShortensDockerStatus(t *testing.T) {
	for status, want := range map[string]string{
		"Up 4 days (healthy)":       "4d",
		"Up About an hour":          "1h",
		"Up Less than a second":     "0s",
		"Up 2 weeks (Paused)":       "2w",
		"Exited (0) 53 minutes ago": "53m ago",
		"Exited (137) 3 months ago": "3mo ago",
		"Created":                   "Created",
	} {
		if got := StatusAge(status); got != want {
			t.Errorf("StatusAge(%q) = %q, want %q", status, got, want)
		}
	}
}

func TestContainerViewRowUsesInspectTimes(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	running := container.Summary{ID: "abc", Names: []string{"/web"}, State: container.StateRunning, Status: "Up 4 days (healthy)",
		Health: &container.HealthSummary{Status: container.Healthy}}
	row := ContainerViewRow(running, now.Add(-(4*24+3)*time.Hour), time.Time{}, 2, now)
	if got := ansi.Strip(row[3]); got != "4d 3h" {
		t.Errorf("uptime = %q, want 4d 3h", got)
	}
	if got := ansi.Strip(row[4]); got != "2" {
		t.Errorf("restarts = %q, want 2", got)
	}
	if got := ansi.Strip(row[1]); got != "● web" {
		t.Errorf("name = %q, want a health dot before it", got)
	}
	if row := ContainerViewRow(running, time.Time{}, time.Time{}, -1, now); ansi.Strip(row[3]) != "4d" || row[4] != "" {
		t.Errorf("without inspect: uptime %q, restarts %q; want 4d and blank", ansi.Strip(row[3]), row[4])
	}
	if got := ansi.Strip(ContainerViewRow(running, time.Time{}, time.Time{}, -1, now)[3]); got != "4d" {
		t.Errorf("uptime without inspect = %q, want 4d", got)
	}
	exited := container.Summary{ID: "abc", Names: []string{"/job"}, State: container.StateExited, Status: "Exited (1) 2 hours ago"}
	row = ContainerViewRow(exited, now.Add(-3*time.Hour), now.Add(-2*time.Hour-5*time.Minute), 0, now)
	if got := ansi.Strip(row[3]); got != "2h 5m ago" {
		t.Errorf("exited uptime = %q, want 2h 5m ago", got)
	}
	if got := ansi.Strip(row[1]); got != "  job" {
		t.Errorf("name without a healthcheck = %q, want a blank dot", got)
	}
}
