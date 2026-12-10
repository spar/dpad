package tui

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/config"
	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortx"
)

// Alert modes, the alerts: setting.
const (
	alertsOn     = "on"     // bell and status line
	alertsNotify = "notify" // also a desktop notification
	alertsOff    = "off"
)

var alertModes = []string{alertsOn, alertsNotify, alertsOff}

const (
	// crashLoopExits exits within crashLoopWindow make a crash loop.
	crashLoopExits  = 3
	crashLoopWindow = 5 * time.Minute
	// killGrace is how long after a kill event an exit counts as asked
	// for (docker stop, restart, compose down) rather than a crash.
	killGrace = 15 * time.Second
	// alertCooldown is how long one container's alert of one kind stays
	// quiet after it fires, so a crash loop doesn't ring on every exit.
	alertCooldown = 10 * time.Minute
	// bellInterval is the least time between two bells or notifications
	// for any containers; alerts in between only update the status line.
	bellInterval = 30 * time.Second
)

// alerts watches the events stream the Events tab already follows for
// containers that turn unhealthy, run out of memory or crash loop. It only
// works while dp is open.
type alerts struct {
	mode     string
	projects []string // the alertProjects: setting; empty is every container
	health   map[string]string
	exits    map[string][]time.Time
	killed   map[string]time.Time
	fired    map[string]time.Time // container ID + kind → when it last fired
	lastBell time.Time
}

type alert struct {
	at        time.Time
	name, msg string
}

func newAlerts() *alerts {
	return &alerts{mode: alertsOn, health: map[string]string{}, exits: map[string][]time.Time{}, killed: map[string]time.Time{}, fired: map[string]time.Time{}}
}

// seed records the health containers already have, so one that was
// unhealthy before dp started doesn't alert when Podman repeats its status.
func (al *alerts) seed(id, status string) {
	if _, ok := al.health[id]; !ok && status != "" {
		al.health[id] = status
	}
}

// observe updates the state from one event and returns the alert it raises.
func (al *alerts) observe(e docker.ContainerEvent) (alert, bool) {
	name := e.Name
	if name == "" {
		name = render.ShortID(e.ID)
	}
	name = qualifiedName(e.Host, name)
	var kind, msg string
	switch {
	case e.Action == "destroy":
		delete(al.health, e.ID)
		delete(al.exits, e.ID)
		delete(al.killed, e.ID)
		for _, k := range []string{"unhealthy", "oom", "crash"} {
			delete(al.fired, e.ID+" "+k)
		}
		return alert{}, false
	case strings.HasPrefix(e.Action, "health_status: "):
		status := strings.TrimPrefix(e.Action, "health_status: ")
		previous := al.health[e.ID]
		al.health[e.ID] = status
		if status != "unhealthy" || previous == "unhealthy" {
			return alert{}, false
		}
		kind, msg = "unhealthy", name+" is unhealthy"
	case e.Action == "oom":
		kind, msg = "oom", name+" ran out of memory"
	case e.Action == "kill":
		al.killed[e.ID] = e.At
		return alert{}, false
	case e.Action == "die":
		if k, ok := al.killed[e.ID]; ok && e.At.Sub(k) < killGrace {
			return alert{}, false
		}
		exits := slices.DeleteFunc(append(al.exits[e.ID], e.At), func(t time.Time) bool { return e.At.Sub(t) > crashLoopWindow })
		al.exits[e.ID] = exits
		if len(exits) < crashLoopExits {
			return alert{}, false
		}
		kind = "crash"
		msg = fmt.Sprintf("%s is crash looping: exited %d times in %s", name, len(exits), render.Uptime(max(e.At.Sub(exits[0]), time.Second)))
		if e.ExitCode != "" {
			msg += ", last code " + e.ExitCode
		}
	default:
		return alert{}, false
	}
	if !al.watches(e.Project) {
		return alert{}, false
	}
	key := e.ID + " " + kind
	if t, ok := al.fired[key]; ok && e.At.Sub(t) < alertCooldown {
		return alert{}, false
	}
	al.fired[key] = e.At
	return alert{at: e.At, name: name, msg: msg}, true
}

func (al *alerts) watches(project string) bool {
	return len(al.projects) == 0 || slices.Contains(al.projects, project)
}

// updateAlerts turns new events into an alert in the status line, with a
// bell and, in notify mode, a desktop notification.
func (a *App) updateAlerts(msg tea.Msg) tea.Cmd {
	if a.alerts == nil {
		return nil
	}
	switch msg := msg.(type) {
	case containersMsg:
		for _, c := range msg.items {
			if c.Health != nil {
				a.alerts.seed(c.ID, string(c.Health.Status))
			}
		}
	case eventsBatchMsg:
		var raised []alert
		for _, u := range msg.updates {
			if u.Event.ID == "" {
				continue
			}
			if al, ok := a.alerts.observe(u.Event); ok {
				raised = append(raised, al)
			}
		}
		if len(raised) == 0 || a.alerts.mode == alertsOff {
			return nil
		}
		last := raised[len(raised)-1]
		text := "⚠ " + last.msg
		if len(raised) > 1 {
			text += fmt.Sprintf(" (+%d more, see Events)", len(raised)-1)
		}
		a.flash, a.flashErr = text+" · "+last.at.Local().Format("15:04"), true
		now := time.Now()
		if now.Sub(a.alerts.lastBell) < bellInterval {
			return nil
		}
		a.alerts.lastBell = now
		out := "\a"
		if a.alerts.mode == alertsNotify {
			body := last.msg
			if len(raised) > 1 {
				body += fmt.Sprintf(" (+%d more)", len(raised)-1)
			}
			out = notification(a.terminal, os.Getenv("TERM"), body) + out
		}
		return tea.Raw(out)
	}
	return nil
}

// notification is the escape sequence for a desktop notification: OSC 777
// for foot, which has no OSC 9, and OSC 9 for the rest (iTerm2, kitty,
// WezTerm, Ghostty). Terminals without either ignore it.
func notification(terminal, term, body string) string {
	body = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == ';' {
			return ' '
		}
		return r
	}, body)
	if strings.HasPrefix(strings.ToLower(terminal), "foot") || strings.HasPrefix(term, "foot") {
		return ansi.URxvtExt("notify", "dpad", body)
	}
	// "dp: " keeps kitty and ConEmu from reading the body as a numbered
	// sub-command.
	return ansi.Notify("dp: " + body)
}

func (a *App) cycleAlerts() tea.Cmd {
	i := slices.Index(alertModes, a.alerts.mode)
	a.alerts.mode = alertModes[(i+1)%len(alertModes)]
	value := a.alerts.mode
	if value == alertsOn {
		value = ""
	}
	if err := config.SaveAlerts(value); err != nil {
		a.flash, a.flashErr = "alerts: "+a.alerts.mode+" for now; could not save: "+oneLine(err.Error()), true
	}
	if a.settings != nil {
		a.settings.rowCache = nil
	}
	return nil
}

func (a *App) alertsValue() string {
	switch a.alerts.mode {
	case alertsNotify:
		return "notify " + render.Dim.Render("· bell, status line and a desktop notification while dp is open")
	case alertsOff:
		return "off " + render.Dim.Render("· no alerts for unhealthy, out of memory or crash looping containers")
	}
	return "on " + render.Dim.Render("· bell and status line while dp is open; enter cycles on/notify/off")
}

func (a *App) alertProjectsValue() string {
	if len(a.alerts.projects) == 0 {
		return "all containers " + render.Dim.Render("· enter picks Compose projects")
	}
	return strings.Join(a.alerts.projects, ", ")
}

func (a *App) configureAlerts(cfg config.Config) error {
	a.alerts.projects = slices.Clone(cfg.AlertProjects)
	switch cfg.Alerts {
	case "":
		a.alerts.mode = alertsOn
	case alertsOn, alertsNotify, alertsOff:
		a.alerts.mode = cfg.Alerts
	default:
		a.alerts.mode = alertsOn
		return fmt.Errorf("alerts: %q is not one of %s", cfg.Alerts, strings.Join(alertModes, ", "))
	}
	return nil
}

// alertProjectsPicker picks the Compose projects alerts are limited to.
// Marking none means every container.
type alertProjectsPicker struct {
	list[string]
}

func (a *App) openAlertProjects() tea.Cmd {
	names := slices.Clone(a.alerts.projects)
	for _, c := range a.containers().items {
		if p := c.Labels[docker.ComposeProjectLabel]; p != "" {
			names = append(names, p)
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	p := &alertProjectsPicker{}
	p.list = list[string]{
		columns: []render.Column{{Header: "COMPOSE PROJECT"}},
		keys:    []sortx.Key{sortx.Name}, key: sortx.Name,
		match: func(string, string) bool { return true },
		sort:  func([]string, sortx.Key, bool) {},
		rows:  func(name string) []row { return []row{{key: name, cells: []string{name}}} },
		empty: "no Compose projects; alerts cover every container",
	}
	p.setItems(names, nil)
	for _, name := range a.alerts.projects {
		if p.marked == nil {
			p.marked = map[string]bool{}
		}
		p.marked[name] = true
	}
	p.SetSize(a.width, a.bodyHeight())
	a.alertProjects = p
	return nil
}

func (p *alertProjectsPicker) Status() string {
	if n := p.markCount(); n > 0 {
		return fmt.Sprintf("Alert only for %d marked Compose project(s)", n)
	}
	return "Alert for every container · mark projects to limit alerts to them"
}

func (p *alertProjectsPicker) Footer() string {
	return hints("space", "mark", "ctrl+a", "all", "enter", "save", "esc", "cancel")
}

func (p *alertProjectsPicker) Update(tea.Msg) tea.Cmd { return nil }

func (p *alertProjectsPicker) handleKey(a *App, msg tea.KeyPressMsg) tea.Cmd {
	switch key := msg.String(); key {
	case "esc", "q":
		a.alertProjects = nil
	case "space":
		p.toggleMark()
	case "ctrl+a":
		p.markShown()
	case "enter":
		a.alertProjects = nil
		var names []string
		for _, r := range p.markedRows() {
			names = append(names, r.key)
		}
		a.alerts.projects = names
		if a.settings != nil {
			a.settings.rowCache = nil
		}
		if err := config.SaveAlertProjects(names); err != nil {
			a.flash, a.flashErr = "alert projects set for now; could not save: "+oneLine(err.Error()), true
			return nil
		}
		a.flash = "alert projects saved to config.yaml"
	default:
		return p.HandleKey(key)
	}
	return nil
}
