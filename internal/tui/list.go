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
//
// Go compiles a generic type's methods once per item type, and there are
// two dozen list types, so list[T] only builds rows from items. Everything
// that works on rows lives in listState, which is compiled once.
type list[T any] struct {
	columns []render.Column
	keys    []sortx.Key       // sort keys "s" cycles through
	sortCol map[sortx.Key]int // column whose header shows the sort arrow
	key     sortx.Key
	reverse bool
	match   func(item T, filter string) bool
	sort    func(items []T, key sortx.Key, reverse bool)
	rows    func(item T) []row
	loading string // shown until loaded
	empty   string // shown when no row matches
	// emptyHint, when set, says what to do next under a centered empty
	// message, and a filter that hides every row says so.
	emptyHint string

	items []T
	listState
}

// listState is the part of a list that doesn't depend on its item type.
type listState struct {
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

	// refresh, if set, returns new cells for a row about to be drawn, or nil
	// to keep them, so cells that change often are only redrawn on screen.
	refresh func(r row) []string

	// marked holds the keys of rows picked for a bulk action. Keys outlive
	// reloads; rows that disappear lose their mark.
	marked map[string]bool
}

// setItems replaces the list's items after a load.
func (l *list[T]) setItems(items []T, err error) {
	l.items, l.err, l.loaded = items, err, true
	l.rowCache = nil
	if err == nil && len(l.marked) > 0 {
		l.keepMarks(l.allRows())
	}
}

// keepMarks drops the marks of rows that are gone.
func (s *listState) keepMarks(rows []row) {
	live := map[string]bool{}
	for _, r := range rows {
		live[r.key] = true
	}
	maps.DeleteFunc(s.marked, func(k string, _ bool) bool { return !live[k] })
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
	l.toggleMarkIn(keys)
}

func (s *listState) toggleMarkIn(keys []string) {
	if !s.loaded || s.err != nil || len(keys) == 0 {
		return
	}
	k := keys[s.cur.index(keys)]
	if s.marked[k] {
		delete(s.marked, k)
	} else {
		if s.marked == nil {
			s.marked = map[string]bool{}
		}
		s.marked[k] = true
	}
	s.cur.move(keys, 1)
}

// markShown marks every row the filter shows, or unmarks them all when they
// already are.
func (l *list[T]) markShown() {
	_, keys := l.visible()
	l.markAll(keys)
}

func (s *listState) markAll(keys []string) {
	if !s.loaded || s.err != nil || len(keys) == 0 {
		return
	}
	all := !slices.ContainsFunc(keys, func(k string) bool { return !s.marked[k] })
	if s.marked == nil {
		s.marked = map[string]bool{}
	}
	for _, k := range keys {
		if all {
			delete(s.marked, k)
		} else {
			s.marked[k] = true
		}
	}
}

func (s *listState) clearMarks() { s.marked = nil }

func (s *listState) markCount() int { return len(s.marked) }

// selectedRows returns the selected row, if there is one, as markedRows would.
func (l *list[T]) selectedRows() []row {
	rows, keys := l.visible()
	return l.selectedIn(rows, keys)
}

func (s *listState) selectedIn(rows []row, keys []string) []row {
	if !s.loaded || s.err != nil || len(rows) == 0 {
		return nil
	}
	return []row{rows[s.cur.index(keys)]}
}

// markedRows returns the marked rows in sort order, filtered out or not.
func (l *list[T]) markedRows() []row {
	if len(l.marked) == 0 {
		return nil
	}
	return l.markedIn(l.allRows())
}

func (s *listState) markedIn(rows []row) []row {
	return slices.DeleteFunc(rows, func(r row) bool { return !s.marked[r.key] })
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
	l.cacheRows(rows)
	return l.rowCache, l.keyCache
}

func (s *listState) cacheRows(rows []row) {
	keys := make([]string, len(rows))
	for i, r := range rows {
		keys[i] = r.key
	}
	s.rowVersion++
	s.rowCache, s.keyCache, s.rowTheme = rows, keys, render.ThemeGeneration()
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

func (s *listState) SetSize(width, height int) {
	s.width, s.height = width, height
	s.page = max(height-2, 1)
}

func (s *listState) SetFilter(filter string) {
	if filter != s.filter {
		s.filter, s.rowCache = filter, nil
	}
}

func (s *listState) Filter() string { return s.filter }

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
	var columns []render.Column
	if l.table == nil || l.tableVersion != l.rowVersion {
		columns = sortedColumns(l.columns, l.sortCol, l.key, l.reverse)
	}
	return l.draw(rows, keys, columns, l.emptyView(height), height)
}

func (l *list[T]) emptyView(height int) string {
	switch {
	case l.emptyHint == "":
		return render.Dim.Render(l.empty)
	case l.filter != "" && len(l.items) > 0:
		return emptyState("Nothing matches “"+l.filter+"”", "esc clears the filter", l.width, height)
	}
	return emptyState(l.empty, l.emptyHint, l.width, height)
}

// emptyState centers a short message and its next step a third of the way
// down an empty view.
func emptyState(title, hint string, width, height int) string {
	center := func(s string) string {
		return strings.Repeat(" ", max((width-ansi.StringWidth(s))/2, 0)) + s
	}
	return strings.Repeat("\n", max(height/3-1, 1)) + center(render.Bold.Render(title)) + "\n\n" + center(render.Dim.Render(hint))
}

// draw renders rows as a table of height lines, scrolled to the selection.
// columns is only read when the rows changed since the last draw.
func (s *listState) draw(rows []row, keys []string, columns []render.Column, empty string, height int) string {
	if len(rows) == 0 {
		s.table = nil
		s.tableRows, s.tableColumns = nil, nil
		s.top, s.shown = 0, 0
		return empty
	}
	if s.table == nil || s.tableVersion != s.rowVersion {
		if s.table == nil || !slices.Equal(columns, s.tableColumns) || !slices.EqualFunc(rows, s.tableRows, func(a, b row) bool { return slices.Equal(a.cells, b.cells) }) {
			cells := make([][]string, len(rows))
			for i, r := range rows {
				cells[i] = r.cells
			}
			s.table = (render.Table{Columns: columns, Rows: cells, Width: s.width}).Prepare()
			s.tableColumns = slices.Clone(columns)
		}
		s.tableRows = rows
		s.tableVersion = s.rowVersion
	}
	gutter := 0
	if len(s.marked) > 0 {
		gutter = ansi.StringWidth(markGutter)
	}
	s.table.Width = max(s.width-gutter, 0)
	sel := s.cur.index(keys)
	if s.noHighlight {
		sel = -1
	}
	avail := max(height-1, 1)
	s.top = min(s.top, max(len(rows)-avail, 0))
	if sel < 0 {
		s.top = 0
	} else if sel < s.top {
		s.top = sel
	} else if sel >= s.top+avail {
		s.top = sel - avail + 1
	}
	s.shown = min(avail, len(rows)-s.top)
	if s.refresh != nil {
		for i := s.top; i < s.top+s.shown; i++ {
			if cells := s.refresh(rows[i]); cells != nil {
				rows[i].cells = cells
				s.table.SetRow(i, cells)
			}
		}
	}
	out := s.table.WindowFrom(sel, height, s.top)
	if gutter == 0 {
		return out
	}
	lines := strings.Split(out, "\n")
	for i := range lines {
		prefix := strings.Repeat(" ", gutter)
		if i > 0 && s.marked[keys[s.top+i-1]] {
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
	return l.clickKey(line, keys)
}

func (s *listState) clickKey(line int, keys []string) bool {
	i := s.top + line - 1
	if line < 1 || line > s.shown || i >= len(keys) {
		return false
	}
	s.cur.key = keys[i]
	return true
}

// sortedColumns returns the columns with an arrow on the sorted one's header:
// ▼ for biggest/newest/Z first, ▲ for the opposite.
func sortedColumns(columns []render.Column, sortCol map[sortx.Key]int, key sortx.Key, reverse bool) []render.Column {
	i, ok := sortCol[key]
	if !ok {
		return columns
	}
	arrow := " ▲"
	if sortx.Descending(key) != reverse {
		arrow = " ▼"
	}
	cols := slices.Clone(columns)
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
	return selectedRow(rows, keys, l.cur)
}

func selectedRow(rows []row, keys []string, cur cursor) (string, string, bool) {
	if len(rows) == 0 {
		return "", "", false
	}
	r := rows[cur.index(keys)]
	return r.id, r.name, r.id != ""
}

func (l *list[T]) Help() []action { return listHelp(l.keys) }

func listHelp(keys []sortx.Key) []action {
	help := []action{keyAction("r", "reverse sort")}
	if len(keys) > 1 {
		help = slices.Insert(help, 0, keyAction("s", "cycle sort: "+sortx.Join(keys, " / ")))
	}
	return help
}
