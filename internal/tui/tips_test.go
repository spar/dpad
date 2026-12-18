package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/config"
)

func statusRow(a *App) string {
	lines := strings.Split(ansi.Strip(a.render()), "\n")
	return lines[len(lines)-2]
}

func TestWelcomeShowsOnceAndStaysWhileMoving(t *testing.T) {
	t.Setenv("DPAD_CONFIG", filepath.Join(t.TempDir(), "config.yaml"))
	a := newTestApp()
	a.configure(config.Config{}, nil)
	a.startTips()
	if got := statusRow(a); !strings.Contains(got, "Welcome to dpad · : finds any action · ? lists every key · C picks a theme") {
		t.Fatalf("first run status lacks the welcome: %q", got)
	}
	press(a, "j")
	if !strings.Contains(statusRow(a), "Welcome to dpad") {
		t.Fatal("moving the selection hid the welcome")
	}
	press(a, "2")
	if got := statusRow(a); strings.Contains(got, "Welcome") || !strings.Contains(got, "tip: ") {
		t.Fatalf("after a tab switch want a tip and no welcome: %q", got)
	}

	b := newTestApp()
	b.configure(config.Config{}, nil)
	b.startTips()
	if b.welcome || b.launch != 1 {
		t.Fatalf("second run: welcome %v, launch %d", b.welcome, b.launch)
	}
}

func TestWelcomeDropsKeysThatDoNotFit(t *testing.T) {
	if got := ansi.Strip(welcomeLine(50)); got != "Welcome to dpad · : finds any action" {
		t.Fatalf("welcomeLine(50) = %q", got)
	}
}

func TestTipFollowsTheTabAndOnlyShowsWhenItFits(t *testing.T) {
	a := newTestApp()
	a.tips = true
	if got := statusRow(a); !strings.HasSuffix(got, "tip: w opens a container's port in the browser") {
		t.Fatalf("Containers tip missing: %q", got)
	}
	a.launch = 1
	press(a, "4")
	if got := statusRow(a); !strings.HasSuffix(got, "tip: u pulls a project's images, then runs up -d") {
		t.Fatalf("Projects tip for the second run missing: %q", got)
	}
	a.resize(50, 30)
	if got := statusRow(a); strings.Contains(got, "tip:") {
		t.Fatalf("a tip that doesn't fit should be left out: %q", got)
	}
	a.resize(120, 30)
	a.flash = "✓ restarted web in 1.2s"
	if got := statusRow(a); strings.Contains(got, "tip:") {
		t.Fatalf("a result should replace the tip: %q", got)
	}
}

func TestTipsSettingTurnsThemOffAndSaves(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("DPAD_CONFIG", path)
	a := newTestApp()
	a.configure(config.Config{}, nil)
	a.welcome = true
	a.toggleTips()
	if a.tips || a.welcome || strings.Contains(statusRow(a), "tip:") {
		t.Fatal("tips: off still shows tips or the welcome")
	}
	if cfg, err := config.Load(); err != nil || cfg.Tips != "off" {
		t.Fatalf("config.yaml has tips %q, %v; want off", cfg.Tips, err)
	}
	b := newTestApp()
	b.configure(config.Config{Tips: "off"}, nil)
	b.startTips()
	if b.tips || b.welcome {
		t.Fatal("tips: off in config.yaml should skip the welcome")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "state.yaml")); !os.IsNotExist(err) {
		t.Errorf("tips: off should not count launches: %v", err)
	}
}
