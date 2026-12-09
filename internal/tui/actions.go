package tui

import (
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// action is one row of the help screen together with what the command
// palette offers for it, so the two read one list and can't drift apart.
type action struct {
	keys string // as help shows them, e.g. "S / x / R"
	help string
	// run lists the keys the palette can press for this row. Rows that only
	// explain, such as moving the selection, leave it empty.
	run []command
}

// command is a key the palette presses and what it shows and searches.
type command struct{ key, name string }

// keyAction is a help row for one key, which the palette offers by its help.
func keyAction(key, help string) action {
	return action{keys: key, help: help, run: []command{{key, help}}}
}

// commands lists what the palette offers for rows, in help order.
func commands(rows []action) []command {
	var out []command
	for _, r := range rows {
		out = append(out, r.run...)
	}
	return out
}

// pressKey builds the key press whose String is k, such as "S", "ctrl+r",
// "shift+tab" or "enter", so the palette can run a command as if typed.
func pressKey(k string) tea.KeyPressMsg {
	var mod tea.KeyMod
	for _, m := range []struct {
		prefix string
		mod    tea.KeyMod
	}{{"ctrl+", tea.ModCtrl}, {"alt+", tea.ModAlt}, {"shift+", tea.ModShift}} {
		if rest, ok := strings.CutPrefix(k, m.prefix); ok && rest != "" {
			k, mod = rest, mod|m.mod
		}
	}
	if code, ok := namedKeys[k]; ok {
		return tea.KeyPressMsg{Code: code, Mod: mod}
	}
	r, _ := utf8.DecodeRuneInString(k)
	if mod != 0 {
		return tea.KeyPressMsg{Code: r, Mod: mod}
	}
	return tea.KeyPressMsg{Code: r, Text: k}
}

var namedKeys = map[string]rune{
	"enter": tea.KeyEnter, "tab": tea.KeyTab, "esc": tea.KeyEscape, "space": tea.KeySpace,
	"backspace": tea.KeyBackspace, "delete": tea.KeyDelete,
	"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight,
	"pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown, "home": tea.KeyHome, "end": tea.KeyEnd,
}
