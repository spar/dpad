package tui

import (
	"cmp"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortslice"
	"github.com/spar/dpad/internal/sortx"
)

// setHidden hides or shows the lines of one container, by name so that it
// stays hidden when it is recreated.
func (v *LogsView) setHidden(name string, hide bool) {
	if hide {
		if v.hidden == nil {
			v.hidden = map[string]bool{}
		}
		v.hidden[name] = true
	} else {
		delete(v.hidden, name)
	}
	v.applyHidden()
}

func (v *LogsView) showAll() {
	v.hidden = nil
	v.applyHidden()
}

func (v *LogsView) applyHidden() {
	// While paused, the line at the top of the pane stays there.
	top, following := -1, v.vp.AtBottom() && !v.animating
	if at := v.vp.lineAt(0); !following && at >= 0 && at < len(v.shown) {
		top = v.shown[at]
	}
	v.animating = false
	v.gen++
	for i := range v.lines {
		v.lines[i].hidden = v.hidden[v.lines[i].line.Container]
	}
	v.rebuild()
	if top >= 0 && len(v.shown) > 0 {
		v.vp.SetYOffset(v.vp.rowOf(v.pos(top)))
	}
}

// hideSelected hides the container of the line under the cursor and leaves
// the selection.
func (v *LogsView) hideSelected() {
	if len(v.shown) == 0 {
		return
	}
	name := v.lines[v.shown[v.pos(v.sel.cursor)]].line.Container
	v.endSelect()
	v.setHidden(name, true)
	v.notice = "hid " + name + " · H shows it again"
}

// trim drops lines past maxLogLines and returns how many of them were shown.
// Hidden lines go first, so a hidden container that keeps logging doesn't
// push the others out of the buffer.
func (v *LogsView) trim() int {
	over := len(v.lines) - maxLogLines
	if over <= 0 {
		return 0
	}
	hidden := 0
	if len(v.hidden) > 0 {
		for _, l := range v.lines {
			if l.hidden {
				hidden++
			}
		}
	}
	if hidden == 0 {
		shown := 0
		for _, l := range v.lines[:over] {
			if l.shown() {
				shown++
			}
		}
		v.lines = v.lines[over:]
		v.sel.cursor = max(v.sel.cursor-over, 0)
		if v.sel.anchor >= 0 {
			v.sel.anchor = max(v.sel.anchor-over, 0)
		}
		return shown
	}
	dropHidden := min(over, hidden)
	dropOther := over - dropHidden
	kept, shown := v.lines[:0], 0
	cursor, anchor := v.sel.cursor, v.sel.anchor
	for i, l := range v.lines {
		switch {
		case l.hidden && dropHidden > 0:
			dropHidden--
		case !l.hidden && dropOther > 0:
			dropOther--
			if l.matches {
				shown++
			}
		default:
			kept = append(kept, l)
			continue
		}
		if i < v.sel.cursor {
			cursor--
		}
		if i < v.sel.anchor {
			anchor--
		}
	}
	clear(v.lines[len(kept):])
	v.lines = kept
	v.sel.cursor, v.sel.anchor = cursor, anchor
	return shown
}

// logSource is how much one container has in the log buffer.
type logSource struct {
	name             string
	recent, buffered int
}

// sources counts the buffered lines of each container, noisiest in the last
// logged minute first.
func (v *LogsView) sources() []logSource {
	var newest time.Time
	for _, l := range v.lines {
		if l.line.Time.After(newest) {
			newest = l.line.Time
		}
	}
	since := newest.Add(-time.Minute)
	at := map[string]int{}
	var out []logSource
	index := func(name string) int {
		i, ok := at[name]
		if !ok {
			i = len(out)
			at[name] = i
			out = append(out, logSource{name: name})
		}
		return i
	}
	for _, l := range v.lines {
		s := &out[index(l.line.Container)]
		s.buffered++
		if l.line.Time.After(since) {
			s.recent++
		}
	}
	for name := range v.hidden {
		index(name)
	}
	sortslice.Func(out, func(a, b logSource) int {
		return cmp.Or(cmp.Compare(b.recent, a.recent), cmp.Compare(b.buffered, a.buffered), cmp.Compare(a.name, b.name))
	})
	return out
}

// logSourcePicker lists the containers of a project's logs, to hide the noisy
// ones. Changes apply at once. Rows keep the order they had when it opened.
type logSourcePicker struct {
	logs *LogsView
	list[logSource]
}

func (v *LogsView) openSources(a *App) {
	if v.prefixWidth == 0 {
		v.notice = "H hides containers in the logs of a whole project"
		return
	}
	p := &logSourcePicker{logs: v}
	p.list = list[logSource]{
		columns: []render.Column{{Header: "CONTAINER"}, {Header: "LAST MIN", Align: render.Right}, {Header: "BUFFERED", Align: render.Right}, {Header: "LINES"}},
		keys:    []sortx.Key{sortx.Name}, key: sortx.Name,
		match: func(logSource, string) bool { return true },
		sort:  func([]logSource, sortx.Key, bool) {},
		rows: func(s logSource) []row {
			state := "shown"
			if v.hidden[s.name] {
				state = render.Warn.Render("hidden")
			}
			return []row{{key: s.name, cells: []string{render.StableNameStyle(s.name).Render(s.name), fmt.Sprint(s.recent), fmt.Sprint(s.buffered), state}}}
		},
		empty: "no log lines yet",
	}
	p.setItems(v.sources(), nil)
	p.SetSize(a.width, a.bodyHeight())
	a.logSources = p
}

func (p *logSourcePicker) Status() string {
	s := "logs: " + render.Accent.Render(p.logs.name) + " · "
	if n := len(p.logs.hidden); n > 0 {
		return s + plural(n, "container") + " hidden"
	}
	return s + "choose containers to hide, noisiest first"
}

func (p *logSourcePicker) Footer() string {
	return hints("space", "hide/show", "a", "show all", "esc", "back to logs")
}

func (p *logSourcePicker) Update(tea.Msg) tea.Cmd { return nil }

func (p *logSourcePicker) handleKey(a *App, msg tea.KeyPressMsg) tea.Cmd {
	switch key := msg.String(); key {
	case "esc", "q", "enter", "H":
		a.logSources = nil
	case "space":
		if _, keys := p.visible(); len(keys) > 0 {
			name := keys[p.cur.index(keys)]
			p.logs.setHidden(name, !p.logs.hidden[name])
			p.rowCache = nil
		}
	case "a":
		p.logs.showAll()
		p.rowCache = nil
	case "s", "r":
	default:
		return p.HandleKey(key)
	}
	return nil
}
