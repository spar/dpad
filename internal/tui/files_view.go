package tui

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortslice"
	"github.com/spar/dpad/internal/sortx"
)

// maxFileView is how much of a file the text view reads.
const maxFileView = 1 << 20

// progressInterval is how often the Files screen redraws a running read or
// copy.
const progressInterval = 200 * time.Millisecond

type filesMsg struct {
	v        *filesView
	gen      int
	dir      string
	selected string
	listing  docker.Listing
	err      error
}

// fileOpenMsg answers enter on a link or a path typed at p: where it leads.
type fileOpenMsg struct {
	v    *filesView
	gen  int
	path string
	dir  bool
	err  error
}

type fileTextMsg struct {
	v    *filesView
	gen  int
	path string
	data []byte
	size int64
	err  error
}

type fileCopyMsg struct {
	v   *filesView
	gen int
	out bool
	res docker.CopyResult
	err error
}

type filePutPreviewMsg struct {
	v   *filesView
	gen int
	src string
	sum docker.LocalSummary
	err error
}

type filesTickMsg struct {
	v   *filesView
	gen int
}

// filePrompt is the path the Files screen asks for in its footer.
type filePrompt struct {
	kind  string // "save", "put" or "go"
	src   string // what "save" copies
	input textinput.Model
}

// filePut is a local file or directory waiting for y to be copied in.
type filePut struct {
	src string
	sum docker.LocalSummary
}

// fileText is a file shown as text.
type fileText struct {
	path   string
	vp     viewport.Model
	lines  int
	size   int64
	binary bool
}

// filesView is the F screen: one directory of a container at a time, read
// with find and stat in the container or from its archive, with a text view
// for files and copies to and from this machine.
type filesView struct {
	list[docker.FileEntry]
	ctx      context.Context
	cancel   context.CancelFunc
	client   dockerClient
	id, name string
	dir      string
	// tree keeps directories read from an archive, which holds everything
	// below the directory asked for, so moving down needs no new read.
	tree        map[string][]docker.FileEntry
	fromArchive bool

	gen       int
	busy      string // what is running, shown with its progress
	opCancel  context.CancelFunc
	progress  *atomic.Int64
	total     int64
	busySince time.Time

	text   *fileText
	prompt *filePrompt
	put    *filePut
	note   string
	noteOK bool

	vol volumeAccess
}

func (a *App) openFiles(id, name string) tea.Cmd {
	v := a.newFilesView(a.client, id, name)
	return v.load("/", "")
}

func (a *App) newFilesView(c dockerClient, id, name string) *filesView {
	ctx, cancel := context.WithCancel(a.ctx)
	v := &filesView{ctx: ctx, cancel: cancel, client: c, id: id, name: name, dir: "/"}
	v.list = list[docker.FileEntry]{
		columns: []render.Column{{Header: "NAME", Min: 12}, {Header: "SIZE", Align: render.Right}, {Header: "MODIFIED"}, {Header: "MODE", Drop: 2}, {Header: "OWNER", Drop: 1}},
		keys:    []sortx.Key{sortx.Name, sortx.Size, sortx.Created},
		sortCol: map[sortx.Key]int{sortx.Name: 0, sortx.Size: 1, sortx.Created: 2},
		key:     sortx.Name,
		match:   func(e docker.FileEntry, f string) bool { return matches(f, e.Name) },
		sort:    sortFiles,
		rows: func(e docker.FileEntry) []row {
			size := render.Size(e.Size)
			if e.Mode.IsDir() {
				size = render.Dim.Render("-")
			}
			return []row{{key: e.Name, cells: []string{fileNameCell(e), size, render.Ago(e.ModTime.Unix()), fileMode(e.Mode), e.Owner}}}
		},
		loading: "reading /…",
		empty:   "empty directory",
	}
	v.SetSize(a.width, a.bodyHeight())
	a.files = v
	return v
}

// sortFiles puts directories first when sorting by name, as ls -F users
// expect; size and modified time sort everything together.
func sortFiles(items []docker.FileEntry, key sortx.Key, reverse bool) {
	sortslice.Stable(items, func(a, b docker.FileEntry) int {
		var c int
		switch key {
		case sortx.Size:
			c = cmp.Or(cmp.Compare(b.Size, a.Size), strings.Compare(a.Name, b.Name))
		case sortx.Created:
			c = cmp.Or(b.ModTime.Compare(a.ModTime), strings.Compare(a.Name, b.Name))
		default:
			c = cmp.Or(cmp.Compare(boolInt(!a.Mode.IsDir()), boolInt(!b.Mode.IsDir())), strings.Compare(a.Name, b.Name))
		}
		if reverse {
			return -c
		}
		return c
	})
}

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func fileNameCell(e docker.FileEntry) string {
	name := printable(e.Name)
	switch {
	case e.Mode.IsDir():
		return render.Accent.Render(name + "/")
	case e.Mode&fs.ModeSymlink != 0 && e.LinkTarget != "":
		return name + render.Dim.Render(" → "+printable(e.LinkTarget))
	case e.Mode&fs.ModeSymlink != 0:
		return name + render.Dim.Render("@")
	}
	return name
}

// fileMode writes a mode the way ls -l does, such as drwxr-xr-x.
func fileMode(m fs.FileMode) string {
	b := []byte("----------")
	switch {
	case m.IsDir():
		b[0] = 'd'
	case m&fs.ModeSymlink != 0:
		b[0] = 'l'
	case m&fs.ModeCharDevice != 0:
		b[0] = 'c'
	case m&fs.ModeDevice != 0:
		b[0] = 'b'
	case m&fs.ModeNamedPipe != 0:
		b[0] = 'p'
	case m&fs.ModeSocket != 0:
		b[0] = 's'
	}
	for i, c := range "rwxrwxrwx" {
		if m&(1<<(8-i)) != 0 {
			b[i+1] = byte(c)
		}
	}
	special := func(i int, set bool, lower byte) {
		if !set {
			return
		}
		if b[i] == 'x' {
			b[i] = lower
		} else {
			b[i] = lower - 'a' + 'A'
		}
	}
	special(3, m&fs.ModeSetuid != 0, 's')
	special(6, m&fs.ModeSetgid != 0, 's')
	special(9, m&fs.ModeSticky != 0, 't')
	return string(b)
}

// printable replaces control characters, which a file name or a file can
// hold and a terminal would act on.
func printable(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || r == utf8.RuneError }) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return '�'
		}
		return r
	}, strings.ToValidUTF8(s, "�"))
}

// start begins an operation that can be cancelled with esc and shows its
// progress until it ends.
func (v *filesView) start(what string, total int64) (context.Context, *atomic.Int64, int, tea.Cmd) {
	v.stop()
	v.gen++
	ctx, cancel := context.WithCancel(v.ctx)
	v.busy, v.opCancel, v.progress, v.total, v.busySince = what, cancel, new(atomic.Int64), total, time.Now()
	gen := v.gen
	return ctx, v.progress, gen, tea.Tick(progressInterval, func(time.Time) tea.Msg { return filesTickMsg{v: v, gen: gen} })
}

func (v *filesView) stop() {
	if v.opCancel != nil {
		v.opCancel()
	}
	v.busy, v.opCancel = "", nil
}

// load shows dir, from the archive already read when it holds it. selected
// names the entry to select, such as the directory just left.
func (v *filesView) load(dir, selected string) tea.Cmd {
	if entries, ok := v.tree[dir]; ok {
		v.show(dir, entries, nil, selected)
		return nil
	}
	ctx, progress, gen, tick := v.start("reading "+v.rel(dir), 0)
	return tea.Batch(tick, func() tea.Msg {
		listing, err := v.client.ListFiles(ctx, v.id, dir, progress)
		return filesMsg{v: v, gen: gen, dir: dir, selected: selected, listing: listing, err: err}
	})
}

func (v *filesView) show(dir string, entries []docker.FileEntry, err error, selected string) {
	v.dir = dir
	v.loading = "reading " + v.rel(dir) + "…"
	v.filter = ""
	v.setItems(slices.Clone(entries), err)
	v.cur.key, v.top = selected, 0
}

func (v *filesView) selected() (docker.FileEntry, bool) {
	rows, keys := v.visible()
	if !v.loaded || v.err != nil || len(rows) == 0 {
		return docker.FileEntry{}, false
	}
	key := keys[v.cur.index(keys)]
	i := slices.IndexFunc(v.items, func(e docker.FileEntry) bool { return e.Name == key })
	if i < 0 {
		return docker.FileEntry{}, false
	}
	return v.items[i], true
}

func (v *filesView) Update(msg tea.Msg) tea.Cmd {
	if cmd, ok := v.updateVolume(msg); ok {
		return cmd
	}
	switch msg := msg.(type) {
	case filesTickMsg:
		if msg.v == v && msg.gen == v.gen && v.busy != "" {
			return tea.Tick(progressInterval, func(time.Time) tea.Msg { return filesTickMsg{v: v, gen: msg.gen} })
		}
	case filesMsg:
		if msg.v != v || msg.gen != v.gen {
			return nil
		}
		v.stop()
		if msg.err == nil && msg.listing.FromArchive {
			v.tree = msg.listing.Dirs
		}
		if msg.err == nil {
			v.fromArchive = msg.listing.FromArchive
		}
		v.show(msg.dir, msg.listing.Dirs[msg.dir], msg.err, msg.selected)
	case fileOpenMsg:
		if msg.v != v || msg.gen != v.gen {
			return nil
		}
		v.stop()
		switch {
		case msg.err != nil:
			v.note, v.noteOK = "open failed: "+oneLine(msg.err.Error()), false
		case msg.dir:
			return v.load(msg.path, "")
		default:
			return v.readText(msg.path)
		}
	case fileTextMsg:
		if msg.v != v || msg.gen != v.gen {
			return nil
		}
		v.stop()
		if msg.err != nil {
			v.note, v.noteOK = "read failed: "+oneLine(msg.err.Error()), false
			return nil
		}
		v.openText(msg.path, msg.data, msg.size)
	case fileCopyMsg:
		if msg.v != v || msg.gen != v.gen {
			return nil
		}
		v.stop()
		res := msg.res
		if !msg.out {
			res.To = v.rel(res.To)
		}
		v.note, v.noteOK = copyNote(msg.out, res, msg.err), msg.err == nil
		if msg.err == nil && !msg.out {
			v.tree = nil
			return v.load(v.dir, path.Base(msg.res.To))
		}
	case filePutPreviewMsg:
		if msg.v != v || msg.gen != v.gen {
			return nil
		}
		v.stop()
		if msg.err != nil {
			v.note, v.noteOK = "upload: "+oneLine(msg.err.Error()), false
			return nil
		}
		v.put = &filePut{src: msg.src, sum: msg.sum}
	default:
		if v.prompt != nil {
			var cmd tea.Cmd
			v.prompt.input, cmd = v.prompt.input.Update(msg)
			return cmd
		}
	}
	return nil
}

func copyNote(out bool, res docker.CopyResult, err error) string {
	what := plural(res.Files, "file")
	if res.Dirs > 0 {
		what += ", " + count(res.Dirs, "directory", "directories")
	}
	s := fmt.Sprintf("downloaded %s (%s) to %s", what, render.Size(res.Bytes), res.To)
	if !out {
		s = fmt.Sprintf("uploaded %s (%s) to %s", what, render.Size(res.Bytes), res.To)
	}
	if res.Skipped > 0 {
		s += fmt.Sprintf(" · skipped %d device files or links", res.Skipped)
	}
	if err != nil {
		s = "download failed"
		if !out {
			s = "upload failed"
		}
		if res.Files > 0 || res.Dirs > 0 {
			s += fmt.Sprintf(" after %s", what)
		}
		s += ": " + oneLine(connectionError(err))
	}
	return s
}

func (v *filesView) readText(p string) tea.Cmd {
	ctx, _, gen, tick := v.start("reading "+v.rel(p), 0)
	return tea.Batch(tick, func() tea.Msg {
		data, size, err := v.client.ReadFile(ctx, v.id, p, maxFileView)
		return fileTextMsg{v: v, gen: gen, path: p, data: data, size: size, err: err}
	})
}

func (v *filesView) openText(p string, data []byte, size int64) {
	t := &fileText{path: p, size: size, vp: viewport.New(viewport.WithWidth(v.width), viewport.WithHeight(v.height))}
	t.binary = bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0
	if t.binary {
		t.vp.SetContent(render.Dim.Render(fmt.Sprintf("%s is a binary file (%s). ctrl+s downloads it.", printable(v.rel(p)), render.Size(size))))
	} else {
		text := strings.ReplaceAll(strings.TrimSuffix(string(data), "\n"), "\t", "    ")
		lines := strings.Split(text, "\n")
		for i, l := range lines {
			lines[i] = printable(strings.TrimSuffix(l, "\r"))
		}
		if len(data) == 0 {
			lines = []string{render.Dim.Render("(empty file)")}
		}
		t.lines = len(lines)
		width := len(fmt.Sprint(len(lines)))
		t.vp.SoftWrap = true
		t.vp.LeftGutterFunc = func(c viewport.GutterContext) string {
			if c.Soft || c.Index >= c.TotalLines {
				return strings.Repeat(" ", width) + render.Dim.Render(" │ ")
			}
			return render.Dim.Render(fmt.Sprintf("%*d │ ", width, c.Index+1))
		}
		t.vp.SetContentLines(lines)
	}
	v.text = t
}

func (v *filesView) SetSize(width, height int) {
	v.list.SetSize(width, height)
	if v.text != nil {
		v.text.vp.SetWidth(width)
		v.text.vp.SetHeight(height)
	}
	if v.prompt != nil {
		v.prompt.input.SetWidth(max(width-40, 10))
	}
}

func (v *filesView) View() string {
	if v.text != nil {
		return v.text.vp.View()
	}
	if v.put != nil {
		return v.putView()
	}
	if v.vol.askPull {
		return v.pullView()
	}
	if !v.loaded && v.busy != "" {
		return render.Dim.Render(v.busyText())
	}
	return v.list.View()
}

func (v *filesView) putView() string {
	what := "file " + filepath.Base(v.put.src) + " (" + render.Size(v.put.sum.Bytes) + ")"
	if v.put.sum.Dir {
		what = fmt.Sprintf("directory %s (%s, %s)", filepath.Base(v.put.src), plural(v.put.sum.Files, "file"), render.Size(v.put.sum.Bytes))
	}
	dest := v.rel(path.Join(v.dir, filepath.Base(v.put.src)))
	to := v.name
	if v.vol.name != "" {
		to = "volume " + v.vol.name
	}
	lines := []string{
		render.Header.Render("Upload to " + to),
		"",
		"From this computer: " + render.Bold.Render(printable(v.put.src)),
		"What:               " + printable(what),
		"To:                 " + render.Bold.Render(printable(dest)),
		"",
	}
	if i := slices.IndexFunc(v.items, func(e docker.FileEntry) bool { return e.Name == filepath.Base(v.put.src) }); i >= 0 {
		if v.items[i].Mode.IsDir() && v.put.sum.Dir {
			lines = append(lines, render.Warn.Render(printable(dest)+" exists: the copy merges into it, replacing files of the same name."))
		} else {
			lines = append(lines, render.Warn.Render(printable(dest)+" exists and will be replaced."))
		}
	}
	note := "Uploaded files belong to root, as with docker cp. A read-only file system refuses them."
	switch {
	case v.vol.helper:
		note = "Uploaded files belong to root, as with docker cp. dp starts a second helper container with the volume mounted read-write for the upload."
	case v.vol.name != "" && v.vol.readOnly:
		note = v.name + " mounts the volume read-only, so the upload will fail."
	}
	lines = append(lines, render.Dim.Render(ansi.Wrap(note, max(v.width, 20), "")))
	return strings.Join(lines, "\n")
}

func (v *filesView) busyText() string {
	s := v.busy + "…"
	if n := v.progress.Load(); n > 0 {
		s += " " + render.Size(n)
		if v.total > 0 {
			s += " of " + render.Size(v.total)
		}
	}
	if time.Since(v.busySince) > time.Second {
		s += " · esc stops"
	}
	return s
}

// Status names the container and the directory or file, then a running
// operation or the last result if there is one, else the details.
func (v *filesView) Status() string {
	what, where := "files: "+render.Accent.Render(v.name), v.dir
	if v.vol.name != "" {
		what = "volume: " + render.Accent.Render(v.vol.name)
	}
	if v.text != nil {
		where = v.text.path
	}
	s := what + " · " + render.Bold.Render(printable(v.rel(where)))
	switch {
	case v.busy != "" && (v.loaded || v.text != nil):
		return s + " · " + v.busyText()
	case v.note != "" && v.noteOK:
		return s + " · " + render.Bold.Render(v.note)
	case v.note != "":
		return s + " · " + render.Error.Render(v.note)
	case v.text != nil:
		s += " · " + render.Size(v.text.size)
		if v.text.size > maxFileView && !v.text.binary {
			s += fmt.Sprintf(" · showing the first %s", render.Size(maxFileView))
		}
		if !v.text.binary {
			s += fmt.Sprintf(" · %s", plural(v.text.lines, "line"))
		}
	case v.loaded && v.err == nil:
		s += " · " + count(len(v.items), "entry", "entries")
		if v.fromArchive {
			s += " · read from archive"
		}
		s += v.vol.status(v.name)
	}
	return s
}

func (v *filesView) Footer() string {
	switch {
	case v.prompt != nil:
		return v.prompt.input.View() + " " + render.Dim.Render("enter ok · esc cancel")
	case v.put != nil && v.vol.name != "":
		return render.Warn.Render("upload it into the volume? (y/N)")
	case v.put != nil:
		return render.Warn.Render("upload it into the container? (y/N)")
	case v.vol.askPull:
		return render.Warn.Render("pull " + docker.HelperPullImage + "? (y/N)")
	case v.text != nil:
		return fitHints(v.width, []string{"esc", "back", "↑↓/pgup/pgdn", "scroll", "g/G", "top/bottom", "ctrl+s", "download", "y", "copy path"}, []string{"g/G"}, 0)
	}
	return fitHints(v.width, []string{"esc", "back", "enter", "open", "←", "up", "p", "go to path", "ctrl+s", "download", "u", "upload", "s", "sort: " + fileSortLabel(v.key), "y", "copy", "ctrl+r", "refresh"}, []string{"ctrl+r", "y", "s", "p"}, 0)
}

func fileSortLabel(k sortx.Key) string {
	if k == sortx.Created {
		return "modified"
	}
	return string(k)
}

// startPrompt asks for a path in the footer, starting with value.
func (v *filesView) startPrompt(kind, label, value string) tea.Cmd {
	in := textinput.New()
	in.Prompt = label
	in.SetValue(value)
	in.CursorEnd()
	in.SetWidth(max(v.width-40, 10))
	v.prompt = &filePrompt{kind: kind, input: in}
	return v.prompt.input.Focus()
}

func (v *filesView) promptKey(msg tea.KeyPressMsg) tea.Cmd {
	p := v.prompt
	switch msg.String() {
	case "esc":
		v.prompt = nil
		return nil
	case "enter":
		value := strings.TrimSpace(p.input.Value())
		v.prompt = nil
		if value == "" {
			return nil
		}
		switch p.kind {
		case "go":
			if !path.IsAbs(value) {
				value = path.Join(v.dir, value)
			} else if v.vol.root != "" {
				value = path.Join(v.vol.root, value)
			}
			return v.open(path.Clean(value))
		case "save":
			return v.saveOut(p.src, expandHome(value))
		case "put":
			return v.previewPut(expandHome(value))
		}
	}
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	return cmd
}

// expandHome turns a leading ~ into the home directory.
func expandHome(p string) string {
	rest, ok := strings.CutPrefix(p, "~")
	if !ok || (rest != "" && !os.IsPathSeparator(rest[0])) {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	return filepath.Join(home, rest)
}

// open goes to a directory or shows a file, after asking the daemon which
// one p is.
func (v *filesView) open(p string) tea.Cmd {
	ctx, _, gen, tick := v.start("opening "+v.rel(p), 0)
	return tea.Batch(tick, func() tea.Msg {
		resolved, st, err := v.client.ResolvePath(ctx, v.id, p)
		return fileOpenMsg{v: v, gen: gen, path: resolved, dir: st.Mode.IsDir(), err: err}
	})
}

func (v *filesView) openSelected() tea.Cmd {
	e, ok := v.selected()
	if !ok {
		return nil
	}
	p := path.Join(v.dir, e.Name)
	switch {
	case e.Mode.IsDir():
		return v.load(p, "")
	case e.Mode&fs.ModeSymlink != 0:
		return v.open(p)
	case !e.Mode.IsRegular():
		v.note, v.noteOK = printable(e.Name)+" is not a regular file", false
		return nil
	}
	return v.readText(p)
}

// saveOut copies src out of the container to dst on this machine.
func (v *filesView) saveOut(src, dst string) tea.Cmd {
	var total int64
	if e, ok := v.selected(); ok && path.Join(v.dir, e.Name) == src && e.Mode.IsRegular() {
		total = e.Size
	}
	ctx, progress, gen, tick := v.start("downloading "+v.rel(src), total)
	return tea.Batch(tick, func() tea.Msg {
		res, err := v.client.CopyFrom(ctx, v.id, src, dst, progress)
		return fileCopyMsg{v: v, gen: gen, out: true, res: res, err: err}
	})
}

func (v *filesView) previewPut(src string) tea.Cmd {
	gen := v.gen
	return func() tea.Msg {
		sum, err := docker.SummarizeLocal(src)
		return filePutPreviewMsg{v: v, gen: gen, src: src, sum: sum, err: err}
	}
}

func (v *filesView) runPut() tea.Cmd {
	put := v.put
	v.put = nil
	ctx, progress, gen, tick := v.start("uploading "+filepath.Base(put.src), put.sum.Bytes)
	dir, id := v.dir, v.id
	return tea.Batch(tick, func() tea.Msg {
		if v.vol.helper {
			// The helper browsing the volume mounts it read-only.
			rw, stop, err := v.client.StartVolumeHelper(ctx, v.vol.name, v.vol.image, false)
			if err != nil {
				return fileCopyMsg{v: v, gen: gen, err: err}
			}
			defer stop()
			id = rw
		}
		res, err := v.client.CopyTo(ctx, id, put.src, dir, progress)
		return fileCopyMsg{v: v, gen: gen, res: res, err: err}
	})
}

// askSave offers to save src under its own name in the working directory.
func (v *filesView) askSave(src string) tea.Cmd {
	cmd := v.startPrompt("save", "save "+printable(path.Base(src))+" to: ", "."+string(filepath.Separator)+path.Base(src))
	v.prompt.src = src
	return cmd
}

func (v *filesView) handleKey(a *App, msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	if v.prompt != nil {
		return v.promptKey(msg)
	}
	if v.busy != "" {
		if closeKey(key) {
			v.stop()
			v.gen++
			v.note, v.noteOK = "stopped", false
			if !v.loaded {
				v.close(a)
			}
		}
		return nil
	}
	if v.put != nil {
		if key == "y" || key == "Y" {
			return v.runPut()
		}
		v.put = nil
		return nil
	}
	if v.vol.askPull {
		if key == "y" || key == "Y" {
			return v.pullHelper()
		}
		v.close(a)
		return nil
	}
	if v.text != nil {
		switch key {
		case "esc", "q", "enter", "left", "h", "backspace":
			v.text = nil
		case "ctrl+s":
			return v.askSave(v.text.path)
		case "y":
			p := v.rel(v.text.path)
			a.openCopyMenu(p, []copyItem{{label: "path", value: p}}, nil)
		case "g", "home":
			v.text.vp.GotoTop()
		case "G", "end":
			v.text.vp.GotoBottom()
		default:
			var cmd tea.Cmd
			v.text.vp, cmd = v.text.vp.Update(msg)
			return cmd
		}
		return nil
	}
	v.note = ""
	switch key {
	case "esc", "q", "F":
		v.close(a)
	case "ctrl+r":
		v.tree = nil
		sel := ""
		if e, ok := v.selected(); ok {
			sel = e.Name
		}
		return v.load(v.dir, sel)
	case "enter", "right", "l":
		return v.openSelected()
	case "left", "h", "backspace", "-":
		if v.dir != cmp.Or(v.vol.root, "/") {
			return v.load(path.Dir(v.dir), path.Base(v.dir))
		}
	case "p":
		return v.startPrompt("go", "go to: ", strings.TrimSuffix(v.rel(v.dir), "/")+"/")
	case "ctrl+s":
		if e, ok := v.selected(); ok {
			return v.askSave(path.Join(v.dir, e.Name))
		}
	case "u":
		return v.startPrompt("put", "upload to "+printable(v.rel(v.dir))+" from: ", "")
	case "y":
		if e, ok := v.selected(); ok {
			p := v.rel(path.Join(v.dir, e.Name))
			a.openCopyMenu(p, []copyItem{{label: "path", value: p}, {label: "name", value: e.Name}, {label: "directory", value: v.rel(v.dir)}}, nil)
		}
	default:
		return v.HandleKey(key)
	}
	return nil
}

func (v *filesView) close(a *App) {
	v.stop()
	v.cancel()
	v.vol.stop()
	a.files = nil
}
