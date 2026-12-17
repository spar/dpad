package tui

import (
	"errors"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/system"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
)

func TestTabBarEndsWithTheDaemonState(t *testing.T) {
	a := newTestApp()
	a.daemon.label = "prod @ ssh://deploy@prod"
	a.resize(150, 30)
	bar := ansi.Strip(strings.Split(a.render(), "\n")[0])
	if !strings.HasSuffix(bar, "◌ prod · connecting") {
		t.Errorf("connecting bar = %q", bar)
	}
	a.daemon.connected = true
	a.system.info = &docker.SystemInfo{Info: system.Info{ServerVersion: "29.9.3"}}
	if bar = ansi.Strip(strings.Split(a.render(), "\n")[0]); !strings.HasSuffix(bar, "● prod · Docker 29.9.3") || len([]rune(bar)) != 150 {
		t.Errorf("connected bar = %q", bar)
	}
	a.daemon.connected, a.daemon.err, a.daemon.everConnected = false, errors.New("connection refused"), true
	screen := ansi.Strip(a.render())
	if lines := strings.Split(screen, "\n"); !strings.HasSuffix(lines[0], "◌ prod · reconnecting") || !strings.Contains(screen, "connection refused") {
		t.Errorf("reconnecting screen:\n%s", screen)
	}
	a.resize(40, 30)
	if bar = ansi.Strip(strings.Split(a.render(), "\n")[0]); len([]rune(bar)) > 40 {
		t.Errorf("narrow bar overflows: %q", bar)
	}
}

func TestActionResultTeachesTheDockerCommand(t *testing.T) {
	got := ansi.Strip(actionDone("restart", "web", 1234*time.Millisecond))
	if got != "✓ restarted web in 1.2s · docker restart web" {
		t.Errorf("restart result = %q", got)
	}
	if got := ansi.Strip(actionDone("remove", "web", time.Second)); !strings.HasSuffix(got, "docker rm -f web") {
		t.Errorf("remove result = %q", got)
	}
	if got := actionDone("frobnicate", "web", time.Second); got != "frobnicate web: done" {
		t.Errorf("unknown verb result = %q", got)
	}
}

func TestEmptyListsSayWhatToDoNext(t *testing.T) {
	v := NewContainersView(t.Context(), nil)
	v.SetSize(100, 20)
	v.Update(containersMsg{items: []container.Summary{}})
	if view := ansi.Strip(v.View()); !strings.Contains(view, "No containers here yet") || !strings.Contains(view, "docker run -d nginx") {
		t.Errorf("empty view:\n%s", view)
	}
	v.Update(containersMsg{items: []container.Summary{composeContainer("web", "shop", "web", "running")}})
	v.SetFilter("zzz")
	if view := ansi.Strip(v.View()); !strings.Contains(view, "Nothing matches “zzz”") || !strings.Contains(view, "esc clears the filter") {
		t.Errorf("filtered view:\n%s", view)
	}
	images := NewImagesView(t.Context(), nil)
	images.SetSize(100, 20)
	images.loaded = true
	if view := ansi.Strip(images.View()); !strings.Contains(view, "docker pull") {
		t.Errorf("empty images view:\n%s", view)
	}
}

func TestSelectedRowKeepsItsColorsOnATint(t *testing.T) {
	defer func() { render.TableGutter = false }()
	render.TableGutter = true
	render.SetTerminalForeground(color.RGBA{0xd8, 0xde, 0xe9, 0xff})
	render.SetTerminalBackground(color.RGBA{0x14, 0x17, 0x21, 0xff})
	defer render.SetTerminalForeground(nil)
	defer render.SetTerminalBackground(nil)
	render.SetAccent(color.RGBA{0, 0xff, 0xff, 0xff})
	defer render.SetAccent(nil)
	table := render.Table{Columns: []render.Column{{Header: "NAME"}, {Header: "STATE"}}, Rows: [][]string{{"web", render.Success.Render("running")}, {"db", "exited"}}, Width: 30}
	lines := strings.Split(table.Window(0, 5), "\n")
	if !strings.HasPrefix(ansi.Strip(lines[1]), "▌web") || !strings.HasPrefix(ansi.Strip(lines[2]), " db") || !strings.HasPrefix(ansi.Strip(lines[0]), " NAME") {
		t.Fatalf("gutter missing:\n%s", strings.Join(lines, "\n"))
	}
	if !strings.Contains(lines[1], render.Success.Render("running")[:strings.Index(render.Success.Render("running"), "running")]) {
		t.Errorf("the selected row lost its cell colors: %q", lines[1])
	}
	if strings.Contains(lines[1], "\x1b[7m") {
		t.Errorf("the selected row still uses reverse video: %q", lines[1])
	}
	if w := ansi.StringWidth(lines[1]); w != 30 {
		t.Errorf("selected row is %d wide, want 30", w)
	}
}

func TestHistoryBarsAreColoredByLoad(t *testing.T) {
	line := statsSparkline([]float64{0, 10, 95}, []bool{true, true, true}, 100)
	painted := paintHistory(line, 100, render.PercentStyle)
	if ansi.Strip(painted) != line {
		t.Fatalf("painting changed the bars: %q", ansi.Strip(painted))
	}
	if !strings.Contains(painted, render.PercentStyle(95).UnsetBold().Render("█")) {
		t.Errorf("a full bar is not in the high-load color: %q", painted)
	}
}

func BenchmarkNavigationFrameTinted(b *testing.B) {
	render.TableGutter = true
	render.SetTerminalForeground(color.RGBA{0xd8, 0xde, 0xe9, 0xff})
	render.SetTerminalBackground(color.RGBA{0x14, 0x17, 0x21, 0xff})
	b.Cleanup(func() {
		render.TableGutter = false
		render.SetTerminalForeground(nil)
		render.SetTerminalBackground(nil)
	})
	a := navigationApp(b, 0)
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		direction := "j"
		if i%20 >= 10 {
			direction = "k"
		}
		a.handleKey(key(direction))
		a.View()
		i++
	}
}
