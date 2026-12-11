package tui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortslice"
	"github.com/spar/dpad/internal/sortx"
)

// palette searches the actions the help lists for the screen it opened over,
// and runs the chosen one as if its key was pressed.
type palette struct {
	list[paletteItem]
	title string
	all   []command
	query string // what the shown items were found with
	input textinput.Model
}

type paletteItem struct {
	command
	id int // position in all, since a key can appear twice
}

func (a *App) openPalette() tea.Cmd {
	title, rows := a.helpRows()
	p := &palette{title: title, all: commands(rows), input: textinput.New()}
	p.input.Prompt = ": "
	p.input.Placeholder = "search actions"
	p.list = list[paletteItem]{
		columns: []render.Column{{Header: "KEY"}, {Header: "ACTION"}},
		keys:    []sortx.Key{sortx.Name}, key: sortx.Name,
		match: func(paletteItem, string) bool { return true },
		sort:  func([]paletteItem, sortx.Key, bool) {},
		rows: func(it paletteItem) []row {
			return []row{{key: strconv.Itoa(it.id), cells: []string{keyStyle.Render(it.key), it.name}}}
		},
		empty: "no matching actions",
	}
	p.search("")
	p.SetSize(a.width, a.bodyHeight())
	a.palette = p
	return p.input.Focus()
}

// search shows the commands that match query, best first, and selects the
// first.
func (p *palette) search(query string) {
	p.query = query
	type scored struct {
		paletteItem
		score int
	}
	var found []scored
	for i, c := range p.all {
		if s, ok := paletteScore(c, query); ok {
			found = append(found, scored{paletteItem{c, i}, s})
		}
	}
	sortslice.Stable(found, func(a, b scored) int { return b.score - a.score })
	items := make([]paletteItem, len(found))
	for i, f := range found {
		items[i] = f.paletteItem
	}
	p.setItems(items, nil)
	p.cur.key = ""
	if len(items) > 0 {
		p.cur.key = strconv.Itoa(items[0].id)
	}
}

// paletteScore ranks a command for query. Typing a command's exact key puts
// it first; otherwise its name and key are searched as fuzzy text.
func paletteScore(c command, query string) (int, bool) {
	if query == "" {
		return 0, true
	}
	if query == c.key {
		return 1 << 20, true
	}
	return fuzzyScore(c.name+" "+c.key, query)
}

// fuzzyScore reports whether query matches s, ignoring case, and how well.
// Each letter must come later in the same word as the one before it, or
// start a later word, so "pr img" finds "prune images" but letters scattered across a
// long description don't match. Runs of adjacent letters score more, and a
// substring scores above any other match.
func fuzzyScore(s, query string) (int, bool) {
	s, query = strings.ToLower(s), strings.ToLower(query)
	if i := strings.Index(s, query); i >= 0 {
		score := 1<<16 - i
		if wordStart(s, i) {
			score += 1 << 17
		}
		return score, true
	}
	return wordsScore(s, []rune(strings.ReplaceAll(query, " ", "")), 0, map[[2]int]int{})
}

// wordsScore is the best score for matching q in s from byte next on, or -1
// when it can't match. It tries every place a letter may go, remembering
// results in seen, since the first place can leave the rest unmatched.
func wordsScore(s string, q []rune, next int, seen map[[2]int]int) (int, bool) {
	if len(q) == 0 {
		return 0, true
	}
	if v, ok := seen[[2]int{len(q), next}]; ok {
		return v, v >= 0
	}
	best, crossed := -1, next == 0
	for i, r := range s[next:] {
		at := next + i
		if !wordRune(r) {
			crossed = true
			continue
		}
		if r != q[0] || (crossed && !wordStart(s, at)) {
			continue
		}
		rest, ok := wordsScore(s, q[1:], at+utf8.RuneLen(r), seen)
		if !ok {
			continue
		}
		score := rest + 1
		if at == next && next > 0 {
			score += 2
		}
		best = max(best, score)
	}
	seen[[2]int{len(q), next}] = best
	return best, best >= 0
}

func wordStart(s string, i int) bool {
	if i == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return !wordRune(r)
}

func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func (p *palette) selected() (command, bool) {
	rows, keys := p.visible()
	if len(rows) == 0 {
		return command{}, false
	}
	id, _ := strconv.Atoi(keys[p.cur.index(keys)])
	return p.all[id], true
}

func (p *palette) handleKey(a *App, msg tea.KeyPressMsg) tea.Cmd {
	switch key := msg.String(); key {
	case "esc":
		a.palette = nil
	case "enter":
		a.palette = nil
		if c, ok := p.selected(); ok {
			return a.handleKey(pressKey(c.key))
		}
	case "up", "ctrl+p":
		p.HandleKey("up")
	case "down", "ctrl+n":
		p.HandleKey("down")
	case "pgup", "pgdown":
		p.HandleKey(key)
	default:
		var cmd tea.Cmd
		p.input, cmd = p.input.Update(msg)
		if q := p.input.Value(); q != p.query {
			p.search(q)
		}
		return cmd
	}
	return nil
}

func (p *palette) Update(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	return cmd
}

func (p *palette) Status() string {
	return fmt.Sprintf("Run a %s action · %d of %d match", p.title, len(p.items), len(p.all))
}

func (p *palette) Footer() string {
	return p.input.View() + " " + render.Dim.Render("↑↓ choose · enter run · esc close")
}
