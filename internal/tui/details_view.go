package tui

import (
	"context"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
)

type detailsMsg struct {
	v           *DetailsView
	gen         int
	info        container.InspectResponse
	imageEnv    []string
	imageLabels map[string]string
	err         error
}

// DetailsView shows a scrollable snapshot of one container's inspect data:
// every section on one page on wide terminals, one section at a time below
// render.DetailsWide.
type DetailsView struct {
	detailView
	client        dockerClient
	id, name      string
	info          *container.InspectResponse
	opts          render.DetailsOptions
	width, height int
}

func NewDetailsView(ctx context.Context, c dockerClient, id, name string, width, height int) (*DetailsView, tea.Cmd) {
	v := &DetailsView{
		detailView: newDetailView(ctx, width, height, "loading…"),
		client:     c, id: id, name: name,
	}
	v.SetSize(width, height)
	return v, v.load()
}

func (v *DetailsView) load() tea.Cmd {
	gen := v.startLoad()
	return func() tea.Msg {
		info, err := v.client.Inspect(v.ctx, v.id)
		msg := detailsMsg{v: v, gen: gen, info: info, err: err}
		if err == nil {
			// Without the image's config every variable counts as the
			// container's own, which is still correct to show.
			msg.imageEnv, msg.imageLabels, _ = v.client.ImageConfig(v.ctx, info.Image)
		}
		return msg
	}
}

func (v *DetailsView) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case detailsMsg:
		if msg.v != v || msg.gen != v.gen {
			return nil
		}
		v.loading, v.err = false, msg.err
		if msg.err != nil {
			v.info = nil
			v.SetSize(v.width, v.height)
			v.vp.SetContent(render.Error.Render("error: " + msg.err.Error()))
		} else {
			v.info = &msg.info
			v.opts.ImageEnv, v.opts.ImageLabels = msg.imageEnv, msg.imageLabels
			v.SetSize(v.width, v.height)
		}
		return nil
	case tea.KeyPressMsg:
		switch key := msg.String(); key {
		case "ctrl+r":
			return v.load()
		case "s":
			v.opts.Reveal = !v.opts.Reveal
			v.content()
			return nil
		case "L":
			v.opts.ComposeLabels = !v.opts.ComposeLabels
			v.content()
			return nil
		case "tab", "shift+tab":
			if v.wide() {
				return nil
			}
			n := len(render.DetailSections)
			step := 1
			if key == "shift+tab" {
				step = n - 1
			}
			v.opts.Section = (v.opts.Section + step) % n
			v.vp.GotoTop()
			v.content()
			return nil
		}
	}
	return v.updateViewport(msg)
}

func (v *DetailsView) wide() bool { return v.width >= render.DetailsWide }

func (v *DetailsView) header() string {
	if v.info == nil {
		return ""
	}
	return render.ContainerDetailsHeader(*v.info, v.opts)
}

func (v *DetailsView) SetSize(width, height int) {
	v.width, v.height = width, height
	v.opts.Width = width
	v.detailView.SetSize(width, max(height-lipgloss.Height(v.header()), 1))
	v.content()
}

func (v *DetailsView) content() {
	if v.info != nil {
		v.vp.SetContent(render.ContainerDetails(*v.info, v.opts))
	}
}

func (v *DetailsView) View() string {
	if h := v.header(); h != "" {
		return h + "\n" + v.vp.View()
	}
	return v.vp.View()
}

func (v *DetailsView) Status() string {
	return v.status("details: "+render.Accent.Render(v.name), "")
}

type imageDetailsMsg struct {
	v    *ImageDetailsView
	gen  int
	info docker.ImageInfo
	err  error
}

type ImageDetailsView struct {
	detailView
	client  dockerClient
	removal docker.ImageRemoval
	info    *docker.ImageInfo
	width   int
}

func NewImageDetailsView(ctx context.Context, c dockerClient, removal docker.ImageRemoval, width, height int) (*ImageDetailsView, tea.Cmd) {
	v := &ImageDetailsView{detailView: newDetailView(ctx, width, height, "loading…"), client: c, removal: removal, width: width}
	return v, v.load()
}

func (v *ImageDetailsView) SetSize(width, height int) {
	v.width = width
	v.detailView.SetSize(width, height)
	if v.info != nil {
		v.vp.SetContent(render.ImageDetails(*v.info, width))
	}
}

func (v *ImageDetailsView) load() tea.Cmd {
	gen := v.startLoad()
	return func() tea.Msg {
		info, err := v.client.ImageDetails(v.ctx, v.removal.ID)
		return imageDetailsMsg{v: v, gen: gen, info: info, err: err}
	}
}

func (v *ImageDetailsView) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case imageDetailsMsg:
		if msg.v != v || msg.gen != v.gen {
			return nil
		}
		v.loading, v.err = false, msg.err
		if msg.err != nil {
			v.info = nil
			v.vp.SetContent(render.Error.Render("error: " + msg.err.Error()))
		} else {
			v.info = &msg.info
			v.removal.UntagOnly = len(msg.info.Image.RepoTags) > 1
			v.vp.SetContent(render.ImageDetails(msg.info, v.width))
		}
		return nil
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+r":
			return v.load()
		}
	}
	return v.updateViewport(msg)
}

func (v *ImageDetailsView) Status() string {
	return v.status("image: "+render.Accent.Render(v.removal.Reference), "")
}

type detailView struct {
	ctx     context.Context
	cancel  context.CancelFunc
	vp      viewport.Model
	gen     int
	loading bool
	err     error
}

func newDetailView(ctx context.Context, width, height int, loading string) detailView {
	ctx, cancel := context.WithCancel(ctx)
	v := detailView{ctx: ctx, cancel: cancel, vp: viewport.New(viewport.WithWidth(width), viewport.WithHeight(height))}
	v.vp.SetContent(loading)
	return v
}

func (v *detailView) startLoad() int {
	v.gen++
	v.loading = true
	return v.gen
}

func (v *detailView) Close() { v.cancel() }
func (v *detailView) SetSize(width, height int) {
	v.vp.SetWidth(width)
	v.vp.SetHeight(height)
}
func (v *detailView) View() string { return v.vp.View() }
func (v *detailView) updateViewport(msg tea.Msg) tea.Cmd {
	if msg, ok := msg.(tea.KeyPressMsg); ok {
		switch msg.String() {
		case "g", "home":
			v.vp.GotoTop()
			return nil
		case "G", "end":
			v.vp.GotoBottom()
			return nil
		}
	}
	var cmd tea.Cmd
	v.vp, cmd = v.vp.Update(msg)
	return cmd
}
func (v *detailView) status(label, suffix string) string {
	if v.loading {
		return label + " · loading…"
	}
	if v.err != nil {
		return label + " · inspect failed (ctrl+r to retry)"
	}
	return label + suffix
}

const detailHints = "↑↓/pgup/pgdn"

func (v *DetailsView) Footer() string {
	if v.wide() {
		return hints("esc", "back", detailHints, "scroll", "g/G", "top/bottom", "s", "show secrets", "y", "copy", "L", "compose labels", "ctrl+r", "refresh", "enter", "logs", "T", "processes", "F", "files", "w", "open port", "e", "shell")
	}
	return hints("esc", "back", "tab", "section", detailHints, "scroll", "s", "show secrets", "y", "copy", "ctrl+r", "refresh", "enter", "logs", "T", "processes", "F", "files", "w", "open port", "e", "shell")
}

func (v *DetailsView) handleKey(a *App, msg tea.KeyPressMsg) tea.Cmd {
	switch key := msg.String(); {
	case closeKey(key):
		v.Close()
		a.details = nil
		return nil
	case key == "e":
		return a.openShell(v.id, v.name)
	case key == "T":
		return a.openProcesses(v.id, v.name)
	case key == "F":
		return a.openFiles(v.id, v.name)
	case key == "w":
		if v.info != nil && v.info.NetworkSettings != nil {
			return a.openPort(v.id, v.name, docker.InspectPorts(v.info.NetworkSettings.Ports))
		}
		return nil
	case key == "y":
		if v.info != nil {
			a.openCopyMenu(v.name, detailsCopyItems(*v.info, v.opts), v)
		}
		return nil
	case key == "enter":
		var cmd tea.Cmd
		a.logs, cmd = NewLogsView(a.ctx, a.client, v.id, v.name, a.width, a.bodyHeight())
		return cmd
	}
	return v.Update(msg)
}

func (v *ImageDetailsView) Footer() string {
	return hints("esc", "back", detailHints, "scroll", "enter/L", "layers", "←→", "pan", "g/G", "top/bottom", "ctrl+r", "refresh", "x", "remove tag/image")
}

func (v *ImageDetailsView) handleKey(a *App, msg tea.KeyPressMsg) tea.Cmd {
	switch key := msg.String(); {
	case closeKey(key):
		v.Close()
		a.imageDetails = nil
		return nil
	case key == "x":
		if !v.loading && v.err == nil {
			a.askImageRemoval(v.removal)
		}
		return nil
	case key == "enter" || key == "L":
		if v.info != nil {
			return a.openLayers(v.removal, v.info)
		}
		return nil
	}
	return v.Update(msg)
}
