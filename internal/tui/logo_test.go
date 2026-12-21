package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestSettingsShowLogoWhenThereIsRoom(t *testing.T) {
	old := Version
	Version = "v1.2.3"
	t.Cleanup(func() { Version = old })
	a := newTestApp()
	a.resize(80, 24)
	press(a, "o")
	view := ansi.Strip(a.render())
	for _, want := range []string{"⣿⡇⢾⡷⢸⣿", "dpad v1.2.3", "dpad.sh · github.com/spar/dpad", "Config file"} {
		if !strings.Contains(view, want) {
			t.Errorf("settings at 80x24 lacks %q:\n%s", want, view)
		}
	}
	if n := strings.Count(view, "\n") + 1; n != 24 {
		t.Errorf("settings view has %d lines, want 24", n)
	}

	a.resize(80, 19)
	view = ansi.Strip(a.render())
	if strings.Contains(view, "dpad v1.2.3") || !strings.Contains(view, "Config file") {
		t.Errorf("the logo should give way to the settings rows:\n%s", view)
	}
}

func TestHelpEndsWithLogo(t *testing.T) {
	a := newTestApp()
	a.resize(150, 80)
	press(a, "?")
	view := ansi.Strip(a.render())
	logo, hint := strings.Index(view, "One screen for Docker and Podman"), strings.Index(view, "press any key to close")
	if logo < 0 || hint < logo {
		t.Fatalf("help that fits should show the logo above the close hint:\n%s", view)
	}
	press(a, "esc")

	a.resize(80, 24)
	press(a, "?")
	if strings.Contains(ansi.Strip(a.render()), "One screen") {
		t.Fatal("the logo should start below the fold when help scrolls")
	}
	for range 80 {
		press(a, "j")
	}
	view = ansi.Strip(a.render())
	if !strings.Contains(view, "dpad.sh · github.com/spar/dpad") || strings.Contains(view, "more below") {
		t.Fatalf("help scrolled to the end should show the whole logo:\n%s", view)
	}
}

func TestLogoBlockFitsNarrowWidths(t *testing.T) {
	for _, line := range logoBlock(20) {
		if w := ansi.StringWidth(line); w > 20 {
			t.Errorf("logo line is %d wide at 20 columns: %q", w, ansi.Strip(line))
		}
	}
}

// BenchmarkSettingsFrame moves through settings with the logo shown under them.
func BenchmarkSettingsFrame(b *testing.B) {
	a := newTestApp()
	a.resize(140, 40)
	press(a, "o")
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		direction := "j"
		if i%10 >= 5 {
			direction = "k"
		}
		a.handleKey(key(direction))
		a.View()
		i++
	}
}
