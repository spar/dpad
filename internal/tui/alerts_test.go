package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/config"
	"github.com/spar/dpad/internal/docker"
)

func ev(at time.Time, action string) docker.ContainerEvent {
	return docker.ContainerEvent{At: at, ID: "c1", Name: "api", Project: "shop", Action: action}
}

func TestAlertsOnHealthTurningUnhealthyOnce(t *testing.T) {
	al := newAlerts()
	t0 := time.Unix(1_000_000, 0)
	if _, ok := al.observe(ev(t0, "health_status: healthy")); ok {
		t.Fatal("healthy alerted")
	}
	got, ok := al.observe(ev(t0.Add(time.Second), "health_status: unhealthy"))
	if !ok || got.msg != "api is unhealthy" {
		t.Fatalf("unhealthy = %+v, %v", got, ok)
	}
	// Podman repeats the status on every check.
	if _, ok := al.observe(ev(t0.Add(time.Minute), "health_status: unhealthy")); ok {
		t.Error("a repeated unhealthy status alerted again")
	}
	al.observe(ev(t0.Add(2*time.Minute), "health_status: healthy"))
	if _, ok := al.observe(ev(t0.Add(3*time.Minute), "health_status: unhealthy")); ok {
		t.Error("flapping alerted inside the cooldown")
	}
	al.observe(ev(t0.Add(20*time.Minute), "health_status: healthy"))
	if _, ok := al.observe(ev(t0.Add(21*time.Minute), "health_status: unhealthy")); !ok {
		t.Error("unhealthy again after the cooldown did not alert")
	}
}

func TestAlertsSkipContainersAlreadyUnhealthy(t *testing.T) {
	al := newAlerts()
	al.seed("c1", "unhealthy")
	if _, ok := al.observe(ev(time.Unix(1_000_000, 0), "health_status: unhealthy")); ok {
		t.Error("a container unhealthy before dp started alerted")
	}
}

func TestAlertsOnOutOfMemory(t *testing.T) {
	al := newAlerts()
	got, ok := al.observe(ev(time.Unix(1_000_000, 0), "oom"))
	if !ok || got.msg != "api ran out of memory" {
		t.Fatalf("oom = %+v, %v", got, ok)
	}
}

func TestAlertsOnCrashLoopButNotOnStops(t *testing.T) {
	al := newAlerts()
	t0 := time.Unix(1_000_000, 0)
	die := func(at time.Time) (alert, bool) {
		e := ev(at, "die")
		e.ExitCode = "1"
		return al.observe(e)
	}
	// docker stop and restart send kill before die.
	for i := range 3 {
		at := t0.Add(time.Duration(i) * time.Second * 20)
		al.observe(ev(at, "kill"))
		if _, ok := die(at.Add(2 * time.Second)); ok {
			t.Fatal("an exit after a kill counted as a crash")
		}
	}
	t1 := t0.Add(time.Hour)
	for i, wait := range []time.Duration{0, time.Second, 3 * time.Second} {
		got, ok := die(t1.Add(wait))
		if ok != (i == 2) {
			t.Fatalf("exit %d alerted = %v", i+1, ok)
		}
		if ok && got.msg != "api is crash looping: exited 3 times in 3s, last code 1" {
			t.Errorf("message = %q", got.msg)
		}
	}
	if _, ok := die(t1.Add(10 * time.Second)); ok {
		t.Error("the fourth exit rang again inside the cooldown")
	}
	t2 := t1.Add(time.Hour)
	die(t2)
	if _, ok := die(t2.Add(6 * time.Minute)); ok {
		t.Error("exits further apart than the window made a crash loop")
	}
}

func TestAlertsLimitedToProjects(t *testing.T) {
	al := newAlerts()
	al.projects = []string{"other"}
	if _, ok := al.observe(ev(time.Unix(1_000_000, 0), "oom")); ok {
		t.Error("a container outside the alert projects alerted")
	}
	al.projects = []string{"shop"}
	if _, ok := al.observe(ev(time.Unix(1_000_100, 0), "oom")); !ok {
		t.Error("a container in the alert projects did not alert")
	}
}

func TestAlertsForgetDestroyedContainers(t *testing.T) {
	al := newAlerts()
	t0 := time.Unix(1_000_000, 0)
	al.observe(ev(t0, "oom"))
	al.observe(ev(t0, "health_status: unhealthy"))
	al.observe(ev(t0.Add(time.Second), "destroy"))
	if len(al.health)+len(al.exits)+len(al.killed)+len(al.fired) != 0 {
		t.Errorf("state kept after destroy: %+v", al)
	}
}

// raws returns what the commands write to the terminal with tea.Raw.
func raws(cmd tea.Cmd) []string {
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		var out []string
		for _, c := range msg {
			out = append(out, raws(c)...)
		}
		return out
	case tea.RawMsg:
		return []string{msg.Msg.(string)}
	}
	return nil
}

func TestAlertShowsInStatusLineAndRingsOnce(t *testing.T) {
	a := newTestApp()
	now := time.Now()
	oom := func(id string) eventsBatchMsg {
		return eventsBatchMsg{ch: make(chan docker.EventUpdate), updates: []docker.EventUpdate{{Event: docker.ContainerEvent{At: now, ID: id, Name: id, Action: "oom"}}}}
	}
	_, cmd := a.Update(oom("db"))
	if out := raws(cmd); len(out) != 1 || out[0] != "\a" {
		t.Fatalf("terminal output = %q, want one bell", out)
	}
	if !strings.Contains(a.flash, "db ran out of memory") || !a.flashErr {
		t.Errorf("status = %q (error %v)", a.flash, a.flashErr)
	}
	_, cmd = a.Update(oom("cache"))
	if out := raws(cmd); len(out) != 0 {
		t.Errorf("a second alert within %s wrote %q", bellInterval, out)
	}
	if !strings.Contains(a.flash, "cache ran out of memory") {
		t.Errorf("status = %q, want the newest alert", a.flash)
	}

	a.alerts.lastBell = time.Time{}
	a.alerts.mode = alertsNotify
	a.terminal = "iTerm.app"
	_, cmd = a.Update(oom("web"))
	if out := raws(cmd); len(out) != 1 || out[0] != "\x1b]9;dp: web ran out of memory\x07\a" {
		t.Errorf("notify output = %q", out)
	}

	a.alerts.lastBell = time.Time{}
	a.alerts.mode = alertsOff
	a.flash = ""
	_, cmd = a.Update(oom("queue"))
	if out := raws(cmd); len(out) != 0 || a.flash != "" {
		t.Errorf("alerts off still wrote %q and showed %q", out, a.flash)
	}
}

func TestNotificationSequenceByTerminal(t *testing.T) {
	if got := notification("foot(1.20.0)", "", "api; is\x1b down"); got != "\x1b]777;notify;dpad;api  is  down\x07" {
		t.Errorf("foot = %q", got)
	}
	if got := notification("", "foot-extra", "x"); !strings.HasPrefix(got, "\x1b]777;") {
		t.Errorf("TERM=foot-extra = %q", got)
	}
	if got := notification("ghostty 1.2.0", "xterm-ghostty", "x"); got != "\x1b]9;dp: x\x07" {
		t.Errorf("ghostty = %q", got)
	}
}

func TestAlertSettingsCycleAndSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	t.Setenv("DPAD_CONFIG", path)
	a := newTestApp()
	if err := a.configureAlerts(config.Config{Alerts: "loud"}); err == nil || a.alerts.mode != alertsOn {
		t.Errorf("bad alerts: value gave %v, mode %q", err, a.alerts.mode)
	}
	a.containers().setItems([]container.Summary{
		{ID: "1", Labels: map[string]string{docker.ComposeProjectLabel: "shop"}},
		{ID: "2", Labels: map[string]string{docker.ComposeProjectLabel: "blog"}},
		{ID: "3"},
	}, nil)

	press(a, "o")
	for a.settings.items[a.settings.cur.index(a.settings.keyCache)].name != "Alerts" {
		press(a, "j")
	}
	press(a, "enter")
	if a.alerts.mode != alertsNotify {
		t.Fatalf("mode = %q, want notify", a.alerts.mode)
	}
	if data, _ := os.ReadFile(path); string(data) != "alerts: notify\n" {
		t.Errorf("config = %q", data)
	}

	press(a, "j")
	press(a, "enter")
	if a.screen() != a.alertProjects || a.alertProjects == nil {
		t.Fatal("enter on Alert projects did not open the picker")
	}
	if got := strings.Join(a.alertProjects.items, ","); got != "blog,shop" {
		t.Errorf("projects = %q", got)
	}
	press(a, "j")
	press(a, " ")
	press(a, "enter")
	if a.alertProjects != nil || strings.Join(a.alerts.projects, ",") != "shop" {
		t.Fatalf("picked %q", a.alerts.projects)
	}
	data, _ := os.ReadFile(path)
	if cfg, err := config.Parse(data); err != nil || cfg.Alerts != alertsNotify || strings.Join(cfg.AlertProjects, ",") != "shop" {
		t.Errorf("config %q parsed as %+v, %v", data, cfg, err)
	}
}

func TestLongAlertTakesTheStatusLine(t *testing.T) {
	a := newTestApp()
	a.resize(80, 24)
	a.flash, a.flashErr = "⚠ bookshop-mailer-1 is crash looping: exited 3 times in 4s · 19:21", true
	if !strings.Contains(ansi.Strip(a.render()), a.flash) {
		t.Errorf("an alert that doesn't fit beside the tab status was cut:\n%s", ansi.Strip(a.render()))
	}
}
