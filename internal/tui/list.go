package tui

import (
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortx"
)

// row is one table row of a list tab.
type row struct {
	key   string // stable identity, so the cursor survives re-sorting
	cells []string
	// id and name identify the container the row acts on; empty if none.
	id, name string
	image    *docker.ImageRemoval
}

// list is the sortable, filterable table shared by the list tabs. Tabs embed
// it, supply items, and describe how to match, sort and render them.
type list[T any] struct {
	columns []render.Column
	keys    []sortx.Key       // sort keys "s" cycles through
	sortCol map[sortx.Key]int // column whose header shows the sort arrow
	key     sortx.Key
	reverse bool
	match   func(item T, filter string) bool
	sort    func(items []T, key sortx.Key, reverse bool)
	rows    func(item T) []row
	// refresh, if set, returns new cells for a row about to be drawn, or nil
	// to keep them, so cells that change often are only redrawn on screen.
	refresh func(r row) []string
	loading string // shown until loaded
	empty   string // shown when no row matches

	items       []T
	loaded      bool
	err         error
	noHighlight bool // hide the cursor (standalone `dp stats`)
	cur         cursor
	filter      string
	width       int
	height      int
	page        int // rows moved by pgup/pgdn
	top         int // first row in the viewport
	shown       int // rows drawn by the last view

	// Cache of visible and its row keys; nil when items, filter or sort change.
	rowCache                 []row
	keyCache                 []string
	rowTheme                 int // theme generation rowCache was styled with
	rowVersion, tableVersion uint64
	table                    *render.PreparedTable
	tableRows                []row
	tableColumns             []render.Column

	// marked holds the keys of rows picked for a bulk action. Keys outlive
	// reloads; rows that disappear lose their mark.
	marked map[string]bool
}

// setItems replaces the list's items after a load.
func (l *list[T]) setItems(items []T, err error) {
	l.items, l.err, l.loaded = items, err, true
	l.rowCache = nil
	if err == nil && len(l.marked) > 0 {
		live := map[string]bool{}
		for _, r := range l.allRows() {
			live[r.key] = true
		}
		maps.DeleteFunc(l.marked, func(k string, _ bool) bool { return !live[k] })
	}
}

// allRows returns every row in sort order, ignoring the filter.
func (l *list[T]) allRows() []row {
	items := slices.Clone(l.items)
	l.sort(items, l.key, l.reverse)
	var rows []row
	for _, it := range items {
		rows = append(rows, l.rows(it)...)
	}
	return rows
}

// toggleMark marks or unmarks the selected row and moves to the next one.
func (l *list[T]) toggleMark() {
	_, keys := l.visible()
	if !l.loaded || l.err != nil || len(keys) == 0 {
		return
	}
	k := keys[l.cur.index(keys)]
	if l.marked[k] {
		delete(l.marked, k)
	} else {
		if l.marked == nil {
			l.marked = map[string]bool{}
		}
		l.marked[k] = true
	}
	l.cur.move(keys, 1)
}

// markShown marks every row the filter shows, or unmarks them all when they
// already are.
func (l *list[T]) markShown() {
	_, keys := l.visible()
	if !l.loaded || l.err != nil || len(keys) == 0 {
		return
	}
	all := !slices.ContainsFunc(keys, func(k string) bool { return !l.marked[k] })
	if l.marked == nil {
		l.marked = map[string]bool{}
	}
	for _, k := range keys {
		if all {
			delete(l.marked, k)
		} else {
			l.marked[k] = true
		}
	}
}

func (l *list[T]) clearMarks() { l.marked = nil }

func (l *list[T]) markCount() int { return len(l.marked) }

// selectedRows returns the selected row, if there is one, as markedRows would.
func (l *list[T]) selectedRows() []row {
	rows, keys := l.visible()
	if !l.loaded || l.err != nil || len(rows) == 0 {
		return nil
	}
	return []row{rows[l.cur.index(keys)]}
}

// markedRows returns the marked rows in sort order, filtered out or not.
func (l *list[T]) markedRows() []row {
	if len(l.marked) == 0 {
		return nil
	}
	return slices.DeleteFunc(l.allRows(), func(r row) bool { return !l.marked[r.key] })
}

// preserveSelection keeps the selected row, or its position if it disappears.
// Updates may also rebuild indexes used by filtering and row rendering.
func (l *list[T]) preserveSelection(update func()) {
	_, oldKeys := l.visible()
	selected := l.cur.index(oldKeys)
	update()
	_, keys := l.visible()
	if len(keys) > 0 && !slices.Contains(keys, l.cur.key) {
		l.cur.key = keys[min(selected, len(keys)-1)]
	}
}

func (l *list[T]) setSort(key sortx.Key, reverse bool) {
	l.key, l.reverse = key, reverse
	l.rowCache = nil
}

// visible returns the rows that match the filter, in sort order, and their keys.
func (l *list[T]) visible() ([]row, []string) {
	if l.rowCache != nil && l.rowTheme == render.ThemeGeneration() {
		return l.rowCache, l.keyCache
	}
	items := make([]T, 0, len(l.items))
	for _, it := range l.items {
		if l.filter == "" || l.match(it, l.filter) {
			items = append(items, it)
		}
	}
	l.sort(items, l.key, l.reverse)
	rows := []row{}
	for _, it := range items {
		rows = append(rows, l.rows(it)...)
	}
	keys := make([]string, len(rows))
	for i, r := range rows {
		keys[i] = r.key
	}
	l.rowVersion++
	l.rowCache, l.keyCache, l.rowTheme = rows, keys, render.ThemeGeneration()
	return rows, keys
}

func (l *list[T]) HandleKey(key string) tea.Cmd {
	switch key {
	case "s":
		l.setSort(sortx.Next(l.key, l.keys), l.reverse)
	case "r":
		l.setSort(l.key, !l.reverse)
	default:
		_, keys := l.visible()
		l.cur.navKey(keys, key, l.page)
	}
	return nil
}

func (l *list[T]) SetSize(width, height int) {
	l.width, l.height = width, height
	l.page = max(height-2, 1)
}

func (l *list[T]) SetFilter(filter string) {
	if filter != l.filter {
		l.filter, l.rowCache = filter, nil
	}
}

func (l *list[T]) Filter() string { return l.filter }

func (l *list[T]) View() string {
	return l.view(l.height)
}

func (l *list[T]) view(height int) string {
	switch {
	case l.err != nil:
		l.shown = 0
		return render.Error.Render("error: " + l.err.Error())
	case !l.loaded:
		l.shown = 0
		return render.Dim.Render(l.loading)
	}
	rows, keys := l.visible()
	if len(rows) == 0 {
		l.table = nil
		l.tableRows, l.tableColumns = nil, nil
		l.top, l.shown = 0, 0
		return render.Dim.Render(l.empty)
	}
	if l.table == nil || l.tableVersion != l.rowVersion {
		columns := l.sortedColumns()
		if l.table == nil || !slices.Equal(columns, l.tableColumns) || !slices.EqualFunc(rows, l.tableRows, func(a, b row) bool { return slices.Equal(a.cells, b.cells) }) {
			cells := make([][]string, len(rows))
			for i, r := range rows {
				cells[i] = r.cells
			}
			l.table = (render.Table{Columns: columns, Rows: cells, Width: l.width}).Prepare()
			l.tableColumns = slices.Clone(columns)
		}
		l.tableRows = rows
		l.tableVersion = l.rowVersion
	}
	gutter := 0
	if len(l.marked) > 0 {
		gutter = ansi.StringWidth(markGutter)
	}
	l.table.Width = max(l.width-gutter, 0)
	sel := l.cur.index(keys)
	if l.noHighlight {
		sel = -1
	}
	avail := max(height-1, 1)
	l.top = min(l.top, max(len(rows)-avail, 0))
	if sel < 0 {
		l.top = 0
	} else if sel < l.top {
		l.top = sel
	} else if sel >= l.top+avail {
		l.top = sel - avail + 1
	}
	l.shown = min(avail, len(rows)-l.top)
	if l.refresh != nil {
		for i := l.top; i < l.top+l.shown; i++ {
			if cells := l.refresh(rows[i]); cells != nil {
				rows[i].cells = cells
				l.table.SetRow(i, cells)
			}
		}
	}
	out := l.table.WindowFrom(sel, height, l.top)
	if gutter == 0 {
		return out
	}
	lines := strings.Split(out, "\n")
	for i := range lines {
		prefix := strings.Repeat(" ", gutter)
		if i > 0 && l.marked[keys[l.top+i-1]] {
			prefix = render.Accent.Render(markGutter)
		}
		lines[i] = prefix + lines[i]
	}
	return strings.Join(lines, "\n")
}

// markGutter is drawn before marked rows while any row is marked.
const markGutter = "✓ "

// clickRow selects the row drawn on line of the last view, where line 0 is
// the header. It reports whether a row was there.
func (l *list[T]) clickRow(line int) bool {
	_, keys := l.visible()
	i := l.top + line - 1
	if line < 1 || line > l.shown || i >= len(keys) {
		return false
	}
	l.cur.key = keys[i]
	return true
}

// sortedColumns returns the columns with an arrow on the sorted one's header:
// ▼ for biggest/newest/Z first, ▲ for the opposite.
func (l *list[T]) sortedColumns() []render.Column {
	i, ok := l.sortCol[l.key]
	if !ok {
		return l.columns
	}
	arrow := " ▲"
	if sortx.Descending(l.key) != l.reverse {
		arrow = " ▼"
	}
	cols := slices.Clone(l.columns)
	cols[i].Header += arrow
	return cols
}

func (l *list[T]) SortKey() sortx.Key { return l.key }

func (l *list[T]) sortKeys() string {
	if len(l.keys) < 2 {
		return "r"
	}
	return "s/r"
}

// Selected returns the container of the highlighted row, resolved the same
// way View does so actions never target a row that isn't on screen.
func (l *list[T]) Selected() (string, string, bool) {
	rows, keys := l.visible()
	if len(rows) == 0 {
		return "", "", false
	}
	r := rows[l.cur.index(keys)]
	return r.id, r.name, r.id != ""
}

func (l *list[T]) Help() [][2]string {
	help := [][2]string{{"r", "reverse sort"}}
	if len(l.keys) > 1 {
		help = slices.Insert(help, 0, [2]string{"s", "cycle sort: " + sortx.Join(l.keys, " / ")})
	}
	return help
}
