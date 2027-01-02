package tui

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/spar/dpad/internal/config"
	"github.com/spar/dpad/internal/render"
)

// tip is a key worth knowing and what it does, shown as "tip: key text".
type tip struct{ key, text string }

var generalTips = []tip{
	{":", "searches every action by name"},
	{"C", "previews themes as you move through them"},
	{"/", "filters the list as you type"},
}

var logsTips = []tip{
	{"y", "selects lines to copy, v marks a range"},
	{"ctrl+s", "saves the shown lines to a file"},
	{"H", "hides noisy containers in project logs"},
	{"/", "filters lines by regular expression"},
	{"w", "wraps long lines"},
}

// tabTips are the tips for one tab, its own keys first.
func tabTips(t tab) []tip {
	var own []tip
	switch t.(type) {
	case *ContainersView:
		own = []tip{
			{"w", "opens a container's port in the browser"},
			{"T", "lists a container's processes"},
			{"F", "browses a container's files"},
			{"space", "marks rows to act on several at once"},
			{"y", "copies a container's name, ID, image or IP"},
			{"e", "opens a shell in a container"},
			{"I", "shows the host and docker system df"},
			{"M", "maps domains to containers"},
		}
	case *ProjectsView:
		own = []tip{
			{"e", "edits a project's Compose file"},
			{"u", "pulls a project's images, then runs up -d"},
			{"N", "checks for newer images without pulling"},
			{"D", "runs compose down after a preview"},
		}
	case *ImagesView:
		own = []tip{
			{"L", "shows an image's layers and their sizes"},
			{"X", "prunes unused images after a preview"},
		}
	case *VolumesView:
		own = []tip{{"F", "browses the files in a volume"}}
	case *NetworksView:
		own = []tip{{"M", "maps domains to containers"}}
	case *StatsView:
		own = []tip{
			{"enter", "expands a project into its containers"},
			{"t", "switches between I/O rates and totals"},
		}
	case *EventsView:
		own = []tip{{"r", "reverses the time order"}}
	}
	return append(own, generalTips...)
}

// currentTip picks this launch's tip for what is on screen, so each run
// shows a different one without a timer redrawing the screen.
func (a *App) currentTip() (tip, bool) {
	if !a.tips || a.welcome || a.help {
		return tip{}, false
	}
	var tips []tip
	switch s := a.screen(); {
	case s == nil:
		tips = tabTips(a.tabs[a.active])
	case a.logs != nil && s == a.logs:
		tips = logsTips
	default:
		return tip{}, false
	}
	return tips[a.launch%len(tips)], true
}

// withTip adds the tip at the right of the status line when it fits.
func (a *App) withTip(status string) string {
	t, ok := a.currentTip()
	if !ok {
		return status
	}
	if r, ok := a.rightOfStatus(status, "tip: "+render.StatusKey(t.key)+" "+t.text); ok {
		return r
	}
	return status
}

// withWelcome adds the welcome at the right of the status line, or shows it
// alone when both don't fit.
func (a *App) withWelcome(status string) string {
	w := welcomeLine(a.width)
	if r, ok := a.rightOfStatus(status, w); ok {
		return r
	}
	return w
}

func (a *App) rightOfStatus(status, text string) (string, bool) {
	gap := a.width - lipgloss.Width(status) - lipgloss.Width(text)
	if gap < 3 {
		return "", false
	}
	return status + strings.Repeat(" ", gap) + text, true
}

// welcomeLine is shown once, on the first run, until a key other than a
// move is pressed. Keys it can't fit are left off the end.
func welcomeLine(width int) string {
	line := render.Header.Render("Welcome to dpad")
	for _, k := range []tip{{":", "finds any action"}, {"?", "lists every key"}, {"C", "picks a theme"}} {
		next := line + " · " + render.StatusKey(k.key) + " " + k.text
		if lipgloss.Width(next) > width {
			break
		}
		line = next
	}
	return line
}

// movesKeepWelcome are keys that leave the welcome showing: looking around
// the first list shouldn't hide it.
var movesKeepWelcome = []string{"up", "down", "j", "k", "pgup", "pgdown", "home", "end", "g", "G"}

func (a *App) seeKey(key string) {
	if a.welcome && !slices.Contains(movesKeepWelcome, key) {
		a.welcome = false
	}
}

// startTips counts this launch, which picks the tips and decides whether to
// welcome a first-time user.
func (a *App) startTips() {
	if !a.tips {
		return
	}
	n, err := config.CountLaunch()
	a.launch = n
	a.welcome = n == 0 && err == nil
}

func (a *App) toggleTips() tea.Cmd {
	a.tips = !a.tips
	value := ""
	if !a.tips {
		value = "off"
		a.welcome = false
	}
	if err := config.SaveTips(value); err != nil {
		a.flash, a.flashErr = "tips: could not save: "+oneLine(err.Error()), true
	}
	if a.settings != nil {
		a.settings.rowCache = nil
	}
	return nil
}

func (a *App) tipsValue() string {
	if a.tips {
		return "on " + render.Dim.Render("· a key worth knowing at the right of the status line")
	}
	return "off"
}
