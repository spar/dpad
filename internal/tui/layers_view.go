package tui

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/image"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortslice"
	"github.com/spar/dpad/internal/sortx"
)

// layer is one build step of an image; step 1 is the oldest.
type layer struct {
	step  int
	h     image.HistoryResponseItem
	big   bool
	share string
}

type layersMsg struct {
	v    *layersView
	gen  int
	info docker.ImageInfo
	err  error
}

// layersView is the L screen: an image's build steps from its history, with
// their size and age, and enter to read a step's whole command.
type layersView struct {
	list[layer]
	ctx     context.Context
	cancel  context.CancelFunc
	client  dockerClient
	removal docker.ImageRemoval
	gen     int
	total   int64
	files   int
	// full shows the selected step's whole command while set.
	full *viewport.Model
}

func (a *App) openLayers(removal docker.ImageRemoval, info *docker.ImageInfo) tea.Cmd {
	ctx, cancel := context.WithCancel(a.ctx)
	v := &layersView{ctx: ctx, cancel: cancel, client: a.client, removal: removal}
	v.list = list[layer]{
		columns: []render.Column{{Header: "#", Align: render.Right}, render.LayerColumns()[0], render.LayerColumns()[1], render.LayerColumns()[2], render.LayerColumns()[3]},
		keys:    []sortx.Key{sortx.Created, sortx.Size},
		sortCol: map[sortx.Key]int{sortx.Created: 0, sortx.Size: 1},
		key:     sortx.Created,
		match: func(l layer, f string) bool {
			return matches(f, l.h.CreatedBy)
		},
		sort: sortLayers,
		rows: func(l layer) []row {
			return []row{{key: strconv.Itoa(l.step), cells: []string{
				strconv.Itoa(l.step), render.LayerSize(l.h.Size, l.big), l.share, render.Ago(l.h.Created), render.LayerCommandCell(l.h.CreatedBy),
			}}}
		},
		loading: "reading image history…",
		empty:   "no layers",
	}
	v.SetSize(a.width, a.bodyHeight())
	a.layers = v
	if info != nil {
		v.set(*info, nil)
		return nil
	}
	return v.load()
}

// sortLayers orders by step, newest first as docker history lists them, or
// by size, biggest first; r reverses either.
func sortLayers(items []layer, key sortx.Key, reverse bool) {
	sortslice.Stable(items, func(a, b layer) int {
		c := cmp.Compare(b.step, a.step)
		if key == sortx.Size {
			c = cmp.Or(cmp.Compare(b.h.Size, a.h.Size), c)
		}
		if reverse {
			return -c
		}
		return c
	})
}

func (v *layersView) load() tea.Cmd {
	v.gen++
	gen := v.gen
	return func() tea.Msg {
		info, err := v.client.ImageDetails(v.ctx, v.removal.ID)
		return layersMsg{v: v, gen: gen, info: info, err: err}
	}
}

func (v *layersView) set(info docker.ImageInfo, err error) {
	if err == nil && info.HistoryError != "" {
		err = fmt.Errorf("%s", info.HistoryError)
	}
	big := render.LargestLayers(info.History)
	v.total, v.files = render.LayersTotal(info.History), 0
	items := make([]layer, len(info.History))
	for i, h := range info.History {
		items[i] = layer{step: len(info.History) - i, h: h, big: big[i], share: render.LayerShare(h.Size, v.total)}
		if h.Size > 0 {
			v.files++
		}
	}
	v.preserveSelection(func() { v.setItems(items, err) })
}

func (v *layersView) Update(msg tea.Msg) tea.Cmd {
	if msg, ok := msg.(layersMsg); ok && msg.v == v && msg.gen == v.gen && v.ctx.Err() == nil {
		v.set(msg.info, msg.err)
	}
	return nil
}

func (v *layersView) selected() (layer, bool) {
	_, keys := v.visible()
	if len(keys) == 0 {
		return layer{}, false
	}
	key := keys[v.cur.index(keys)]
	for _, l := range v.items {
		if strconv.Itoa(l.step) == key {
			return l, true
		}
	}
	return layer{}, false
}

func (v *layersView) SetSize(width, height int) {
	v.list.SetSize(width, height)
	if v.full != nil {
		v.full.SetWidth(width)
		v.full.SetHeight(height)
		if l, ok := v.selected(); ok {
			v.full.SetContent(v.fullText(l))
		}
	}
}

func (v *layersView) View() string {
	if v.full != nil {
		return v.full.View()
	}
	return v.list.View()
}

// fullText describes one step and gives its whole command, wrapped to the
// screen.
func (v *layersView) fullText(l layer) string {
	var b strings.Builder
	size := render.Size(l.h.Size)
	if l.share != "" {
		size += " (" + l.share + " of all layers)"
	}
	fmt.Fprintf(&b, "%s  %d of %d\n", render.Bold.Render("Step:"), l.step, len(v.items))
	fmt.Fprintf(&b, "%s  %s\n", render.Bold.Render("Size:"), size)
	if l.h.Created > 0 {
		fmt.Fprintf(&b, "%s  %s (%s)\n", render.Bold.Render("Created:"), time.Unix(l.h.Created, 0).Format("2006-01-02 15:04:05"), render.Ago(l.h.Created))
	}
	if id := layerID(l.h.ID); id != "" {
		fmt.Fprintf(&b, "%s  %s\n", render.Bold.Render("Image ID:"), id)
	}
	if len(l.h.Tags) > 0 {
		fmt.Fprintf(&b, "%s  %s\n", render.Bold.Render("Tags:"), strings.Join(l.h.Tags, ", "))
	}
	if l.h.Comment != "" {
		fmt.Fprintf(&b, "%s  %s\n", render.Bold.Render("Comment:"), l.h.Comment)
	}
	b.WriteString("\n" + render.Header.Render("Command") + "\n")
	cmd := render.LayerCommandFull(l.h.CreatedBy)
	if cmd == "" {
		cmd = render.Dim.Render("(no command recorded)")
	}
	b.WriteString(ansi.Wrap(cmd, max(v.width, 20), " /"))
	return b.String()
}

func (v *layersView) Status() string {
	s := "layers: " + render.Accent.Render(v.removal.Reference)
	switch {
	case !v.loaded:
		return s + " · loading…"
	case v.err != nil:
		return s + " · history failed (ctrl+r to retry)"
	}
	s += fmt.Sprintf(" · %d steps · %s in %d layers with files", len(v.items), render.Size(v.total), v.files)
	if v.full != nil {
		if l, ok := v.selected(); ok {
			s += fmt.Sprintf(" · step %d", l.step)
		}
	}
	return s
}

func (v *layersView) Footer() string {
	if v.full != nil {
		return hints("esc", "back to layers", "↑↓/pgup/pgdn", "scroll", "←→", "previous/next step", "y", "copy")
	}
	return hints("esc", "back", "↑↓/j/k", "move", "enter", "full command", "s", "sort: "+string(v.key), "r", "reverse", "y", "copy", "ctrl+r", "refresh")
}

func (v *layersView) openFull() {
	l, ok := v.selected()
	if !ok {
		return
	}
	vp := viewport.New(viewport.WithWidth(v.width), viewport.WithHeight(v.height))
	v.full = &vp
	v.full.SetContent(v.fullText(l))
}

// layerID is a step's image ID, or "" for a step built elsewhere, which
// Docker lists as "<missing>" and Podman 4 as "sha256:<missing>".
func layerID(id string) string {
	if strings.HasSuffix(id, "<missing>") {
		return ""
	}
	return id
}

func (v *layersView) handleKey(a *App, msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	if key == "y" {
		if l, ok := v.selected(); ok {
			items := []copyItem{{label: "command", value: render.LayerCommandFull(l.h.CreatedBy)}, {label: "command as recorded", value: l.h.CreatedBy}}
			if id := layerID(l.h.ID); id != "" {
				items = append(items, copyItem{label: "image ID", value: id})
			}
			a.openCopyMenu(fmt.Sprintf("step %d of %s", l.step, v.removal.Reference), items, nil)
		}
		return nil
	}
	if v.full != nil {
		switch key {
		case "esc", "q", "enter":
			v.full = nil
		case "left", "h", "right", "l":
			nav := "up"
			if key == "right" || key == "l" {
				nav = "down"
			}
			_, keys := v.visible()
			v.cur.navKey(keys, nav, 1)
			v.openFull()
		case "g", "home":
			v.full.GotoTop()
		case "G", "end":
			v.full.GotoBottom()
		default:
			var cmd tea.Cmd
			*v.full, cmd = v.full.Update(msg)
			return cmd
		}
		return nil
	}
	switch key {
	case "esc", "q", "L":
		v.cancel()
		a.layers = nil
	case "ctrl+r":
		return v.load()
	case "enter":
		v.openFull()
	default:
		return v.HandleKey(key)
	}
	return nil
}
