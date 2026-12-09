package tui

import (
	"os"
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/atotto/clipboard"
	"github.com/charmbracelet/x/ansi"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
	"github.com/spar/dpad/internal/sortx"
)

// copyItem is one value the copy menu offers. A secret shows as masked, the
// way Details shows it, and copies only once revealed.
type copyItem struct {
	label, value string
	masked       string
}

func (it copyItem) secret() bool { return it.masked != "" }

type copyPicker struct {
	list[copyItem]
	search    textinput.Model
	filtering bool
	subject   string
	reveal    bool
	// details is the Details screen the menu opened from, whose s state it shares.
	details *DetailsView
}

// writeNative copies with the platform's clipboard (pbcopy, the Windows API,
// wl-copy, xclip or xsel). A variable so tests don't touch the real clipboard.
var writeNative = clipboard.WriteAll

// copyText sets the clipboard with OSC 52, which reaches the local terminal
// over SSH and through tmux, and when dp runs locally also with the
// platform's clipboard, for terminals that ignore OSC 52.
func copyText(s string) tea.Cmd {
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return tea.SetClipboard(s)
	}
	return tea.Batch(tea.SetClipboard(s), func() tea.Msg {
		_ = writeNative(s)
		return nil
	})
}

func (a *App) openCopyMenu(subject string, items []copyItem, details *DetailsView) {
	if len(items) == 0 {
		return
	}
	p := &copyPicker{search: textinput.New(), subject: subject, details: details}
	if details != nil {
		p.reveal = details.opts.Reveal
	}
	p.search.Prompt = "/"
	p.list = list[copyItem]{
		columns: []render.Column{{Header: "COPY"}, {Header: "VALUE"}},
		keys:    []sortx.Key{sortx.Name}, key: sortx.Name,
		match: func(it copyItem, f string) bool {
			if it.secret() && !p.reveal {
				return matches(f, it.label)
			}
			return matches(f, it.label, it.value)
		},
		sort: func([]copyItem, sortx.Key, bool) {},
		rows: func(it copyItem) []row {
			value := oneLine(it.value)
			if it.secret() && !p.reveal {
				value = it.masked
			}
			return []row{{key: it.label, cells: []string{it.label, value}}}
		},
		empty: "no matching values",
	}
	p.setItems(dedupeLabels(items), nil)
	p.SetSize(a.width, a.bodyHeight())
	a.copyPicker = p
}

// dedupeLabels numbers repeated labels so each row keeps its own cursor key.
func dedupeLabels(items []copyItem) []copyItem {
	seen := map[string]int{}
	for i := range items {
		seen[items[i].label]++
		if n := seen[items[i].label]; n > 1 {
			items[i].label += " (" + strconv.Itoa(n) + ")"
		}
	}
	return items
}

func (p *copyPicker) selected() (copyItem, bool) {
	rows, keys := p.visible()
	if len(rows) == 0 {
		return copyItem{}, false
	}
	key := keys[p.cur.index(keys)]
	for _, it := range p.items {
		if it.label == key {
			return it, true
		}
	}
	return copyItem{}, false
}

// SetSize keeps long labels, such as Compose label keys, from squeezing the values.
func (p *copyPicker) SetSize(width, height int) {
	p.list.SetSize(width, height)
	p.columns[0].Max = max(width*2/5, 16)
}

func (p *copyPicker) Status() string {
	return "Copy from " + render.Accent.Render(p.subject) + " to the clipboard"
}

func (p *copyPicker) Footer() string {
	if p.filtering {
		return p.search.View() + " " + render.Dim.Render("enter keep filter · esc cancel filter")
	}
	keys := []string{"↑↓/j/k", "move", "/", "filter", "enter/y", "copy"}
	if p.hasSecrets() {
		label := "show secrets"
		if p.reveal {
			label = "hide secrets"
		}
		keys = append(keys, "s", label)
	}
	return hints(append(keys, "esc", "cancel")...)
}

func (p *copyPicker) hasSecrets() bool {
	return slices.ContainsFunc(p.items, copyItem.secret)
}

func (p *copyPicker) Update(msg tea.Msg) tea.Cmd {
	if !p.filtering {
		return nil
	}
	var cmd tea.Cmd
	p.search, cmd = p.search.Update(msg)
	return cmd
}

func (p *copyPicker) handleKey(a *App, msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	if p.filtering {
		switch key {
		case "enter":
			p.filtering = false
			p.search.Blur()
		case "esc":
			p.filtering = false
			p.search.Blur()
			p.search.SetValue("")
			p.SetFilter("")
		default:
			var cmd tea.Cmd
			p.search, cmd = p.search.Update(msg)
			p.SetFilter(p.search.Value())
			return cmd
		}
		return nil
	}
	switch key {
	case "esc", "q":
		a.copyPicker = nil
	case "/":
		p.filtering = true
		return p.search.Focus()
	case "s":
		if p.hasSecrets() {
			p.reveal = !p.reveal
			p.rowCache = nil
			if p.details != nil {
				p.details.opts.Reveal = p.reveal
				p.details.content()
			}
		}
	case "enter", "y":
		it, ok := p.selected()
		if !ok {
			return nil
		}
		if it.secret() && !p.reveal {
			a.flash, a.flashErr = "secret hidden: press s to show it, then copy", true
			return nil
		}
		a.copyPicker = nil
		shown := ansi.Truncate(oneLine(it.value), 48, "…")
		if it.secret() {
			shown = "value not shown"
		}
		a.flash, a.flashErr = "copied "+it.label+": "+shown, false
		return copyText(it.value)
	default:
		return p.HandleKey(key)
	}
	return nil
}

// openCopyForTab opens the copy menu for the selected row of the current tab.
func (a *App) openCopyForTab() {
	t := a.tabs[a.active]
	if id, name, ok := t.Selected(); ok {
		for _, c := range a.containers().items {
			if c.ID == id {
				a.openCopyMenu(name, containerCopyItems(c), nil)
				return
			}
		}
		a.openCopyMenu(name, []copyItem{{label: "name", value: name}, {label: "ID", value: id}}, nil)
		return
	}
	switch t := t.(type) {
	case *ProjectsView:
		if p := t.selectedProject(); p != nil && p.pod != nil {
			a.openCopyMenu(p.name, []copyItem{{label: "pod", value: p.name}, {label: "ID", value: p.pod.ID}}, nil)
		} else if p != nil {
			items := []copyItem{{label: "project", value: p.name}, {label: "directory", value: p.dir}}
			for _, f := range p.files {
				items = append(items, copyItem{label: "compose file", value: f})
			}
			for _, f := range p.envFiles {
				items = append(items, copyItem{label: "env file", value: f})
			}
			a.openCopyMenu(p.name, nonEmpty(items), nil)
		}
	case *ImagesView:
		if img, ok := t.SelectedImage(); ok {
			a.openCopyMenu(img.Reference, nonEmpty([]copyItem{{label: "reference", value: img.Reference}, {label: "ID", value: img.ID}}), nil)
		}
	case *VolumesView:
		if name, ok := t.SelectedVolume(); ok {
			items := []copyItem{{label: "name", value: name}}
			for _, v := range t.items {
				if v.Name == name {
					items = append(items, copyItem{label: "mountpoint", value: v.Mountpoint})
				}
			}
			a.openCopyMenu(name, nonEmpty(items), nil)
		}
	case *NetworksView:
		if id, name, ok := t.SelectedNetwork(); ok {
			items := []copyItem{{label: "name", value: name}, {label: "ID", value: id}}
			for _, n := range t.items {
				if n.ID == id {
					items = append(items, subnetItems(n.IPAM.Config)...)
				}
			}
			a.openCopyMenu(name, nonEmpty(items), nil)
		}
	}
}

func subnetItems(configs []network.IPAMConfig) []copyItem {
	var out []copyItem
	for _, c := range configs {
		if c.Subnet.IsValid() {
			out = append(out, copyItem{label: "subnet", value: c.Subnet.String()})
		}
		if c.Gateway.IsValid() {
			out = append(out, copyItem{label: "gateway", value: c.Gateway.String()})
		}
	}
	return out
}

func nonEmpty(items []copyItem) []copyItem {
	return slices.DeleteFunc(items, func(it copyItem) bool { return it.value == "" })
}

func containerCopyItems(c container.Summary) []copyItem {
	name := ""
	if len(c.Names) > 0 {
		name = strings.TrimPrefix(c.Names[0], "/")
	}
	items := []copyItem{{label: "name", value: name}, {label: "ID", value: c.ID}, {label: "image", value: c.Image}}
	if c.NetworkSettings != nil {
		items = append(items, ipItems(c.NetworkSettings.Networks)...)
	}
	items = append(items,
		copyItem{label: "project", value: c.Labels[composeProjectLabel]},
		copyItem{label: "service", value: c.Labels[composeServiceLabel]},
	)
	return nonEmpty(items)
}

func ipItems(networks map[string]*network.EndpointSettings) []copyItem {
	names := make([]string, 0, len(networks))
	for n := range networks {
		names = append(names, n)
	}
	slices.Sort(names)
	var out []copyItem
	for _, n := range names {
		if e := networks[n]; e != nil && e.IPAddress.IsValid() {
			out = append(out, copyItem{label: "IP " + n, value: e.IPAddress.String()})
		}
	}
	return out
}

// detailsCopyItems lists what Details shows that is worth pasting elsewhere,
// in the order Details shows it.
func detailsCopyItems(c container.InspectResponse, o render.DetailsOptions) []copyItem {
	items := []copyItem{{label: "name", value: strings.TrimPrefix(c.Name, "/")}, {label: "ID", value: c.ID}}
	var labels map[string]string
	if cfg := c.Config; cfg != nil {
		items = append(items,
			copyItem{label: "image", value: cfg.Image},
			copyItem{label: "image ID", value: c.Image},
			copyItem{label: "command", value: strings.Join(slices.Concat(cfg.Entrypoint, cfg.Cmd), " ")},
			copyItem{label: "workdir", value: cfg.WorkingDir},
		)
		labels = cfg.Labels
	}
	if dir := labels[docker.ComposeWorkingDirLabel]; dir != "" {
		items = append(items, copyItem{label: "project", value: labels[composeProjectLabel]}, copyItem{label: "directory", value: dir})
		for f := range strings.SplitSeq(labels[docker.ComposeConfigLabel], ",") {
			items = append(items, copyItem{label: "compose file", value: f})
		}
	}
	if c.NetworkSettings != nil {
		items = append(items, ipItems(c.NetworkSettings.Networks)...)
	}
	if c.Config != nil {
		image := make(map[string]bool, len(o.ImageEnv))
		for _, e := range o.ImageEnv {
			image[e] = true
		}
		for _, e := range c.Config.Env {
			key, value, _ := strings.Cut(e, "=")
			it := copyItem{label: "env " + key, value: value}
			// Values the image set are in its history for anyone to read.
			if masked, ok := render.MaskEnv(key, value); ok && !image[e] {
				it.masked = masked
			}
			items = append(items, it)
		}
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		items = append(items, copyItem{label: "label " + k, value: labels[k]})
	}
	for _, m := range c.Mounts {
		if m.Name != "" {
			items = append(items, copyItem{label: "volume " + m.Destination, value: m.Name})
		}
		items = append(items, copyItem{label: "mount " + m.Destination, value: m.Source})
	}
	return nonEmpty(items)
}
