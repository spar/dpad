package tui

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/spar/dpad/internal/render"
)

// osc52Limit is the text size past which some terminals drop or cut an OSC 52
// copy: the common cap is 100,000 bytes of base64, about 75 KB of text.
const osc52Limit = 75_000

// logSelection is the line cursor for copying. cursor and anchor index the
// buffer, not the screen, so they stay on their lines as new lines arrive.
type logSelection struct {
	on     bool
	cursor int
	anchor int // -1 when only the cursor line is selected
	resume bool
}

// startSelect puts the cursor on the newest line on screen and stops
// following, so arriving lines don't scroll the selection away.
func (v *LogsView) startSelect() {
	at := v.vp.lastShown()
	if at < 0 || len(v.shown) == 0 {
		v.notice = render.Error.Render("no lines to copy")
		return
	}
	v.sel = logSelection{on: true, cursor: v.shown[at], anchor: -1, resume: v.vp.AtBottom() && !v.animating}
	v.animating = false
	v.gen++
}

func (v *LogsView) endSelect() {
	resume := v.sel.resume
	v.sel = logSelection{}
	if resume {
		v.vp.GotoBottom()
	}
}

// pos returns the shown line at or after buffer line i, clamped to the last.
func (v *LogsView) pos(i int) int {
	p, _ := slices.BinarySearch(v.shown, i)
	return min(p, len(v.shown)-1)
}

// selRange returns the first and last shown lines of the selection.
func (v *LogsView) selRange() (int, int) {
	from := v.pos(v.sel.cursor)
	to := from
	if v.sel.anchor >= 0 {
		to = v.pos(v.sel.anchor)
	}
	return min(from, to), max(from, to)
}

// moveCursor moves the cursor by delta shown lines and scrolls it into view.
// extend starts a range at the old line when there isn't one yet.
func (v *LogsView) moveCursor(delta int, extend bool) {
	if len(v.shown) == 0 {
		return
	}
	p := v.pos(v.sel.cursor)
	if extend && v.sel.anchor < 0 {
		v.sel.anchor = v.shown[p]
	}
	p = min(max(p+delta, 0), len(v.shown)-1)
	v.sel.cursor = v.shown[p]
	v.vp.show(p)
}

// selectKey handles a key while selecting and reports whether it used it.
func (v *LogsView) selectKey(key string) (tea.Cmd, bool) {
	page := max(v.vp.Height()-1, 1)
	switch key {
	case "up", "k":
		v.moveCursor(-1, false)
	case "down", "j":
		v.moveCursor(1, false)
	case "shift+up", "K":
		v.moveCursor(-1, true)
	case "shift+down", "J":
		v.moveCursor(1, true)
	case "pgup", "b":
		v.moveCursor(-page, false)
	case "pgdown", "space", "f":
		v.moveCursor(page, false)
	case "ctrl+u", "u":
		v.moveCursor(-page/2, false)
	case "ctrl+d", "d":
		v.moveCursor(page/2, false)
	case "g", "home":
		v.moveCursor(-len(v.shown), false)
	case "G", "end":
		v.moveCursor(len(v.shown), false)
	case "v":
		if v.sel.anchor >= 0 {
			v.sel.anchor = -1
		} else {
			v.sel.anchor = v.shown[v.pos(v.sel.cursor)]
		}
	case "y", "enter":
		from, to := v.selRange()
		v.endSelect()
		return v.copyShown(from, to+1), true
	case "Y":
		v.endSelect()
		return v.copyShown(0, len(v.shown)), true
	case "H":
		if v.prefixWidth == 0 {
			return nil, false
		}
		v.hideSelected()
	case "esc", "q":
		v.endSelect()
	case "/":
		v.endSelect()
		return nil, false
	default:
		return nil, false
	}
	return nil, true
}

// copyShown copies shown lines from up to, not including, to as plain text.
func (v *LogsView) copyShown(from, to int) tea.Cmd {
	if from >= to {
		v.notice = render.Error.Render("no lines to copy")
		return nil
	}
	var b strings.Builder
	for _, i := range v.shown[from:to] {
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(render.PlainLogLine(v.lines[i].line, v.prefixWidth, v.timestamps))
	}
	text := b.String()
	v.notice = "copied " + plural(to-from, "line")
	if remoteTerminal() && len(text) > osc52Limit {
		v.notice += render.Error.Render(fmt.Sprintf(" · %d KB may be too much for the terminal's clipboard over SSH; ctrl+s saves to a file", len(text)/1000))
	}
	return copyText(text)
}

// selectStatus replaces the follow state in the status line while selecting.
func (v *LogsView) selectStatus() string {
	from, to := v.selRange()
	if from == to {
		return fmt.Sprintf(" · selecting line %d of %d", from+1, len(v.shown))
	}
	return fmt.Sprintf(" · %s selected", plural(to-from+1, "line"))
}

// clickLine starts a selection at the line on pane row y, or moves the cursor
// there; drag extends a range to it.
func (v *LogsView) clickLine(y int, drag bool) {
	v.notice = ""
	at := v.vp.lineAt(y)
	if v.searching || at < 0 || at >= len(v.shown) || (drag && !v.sel.on) {
		return
	}
	if !v.sel.on {
		v.startSelect()
	}
	if drag && v.sel.anchor < 0 {
		v.sel.anchor = v.sel.cursor
	} else if !drag {
		v.sel.anchor = -1
	}
	v.sel.cursor = v.shown[at]
	v.vp.show(at)
}
