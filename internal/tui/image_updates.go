package tui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/moby/moby/api/types/container"

	"github.com/spar/dpad/internal/config"
	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
)

// imageUpdateInterval is how often the background check runs; it piggybacks
// on the Containers tab's reloads. Each check is
// one HEAD request per image, which Docker Hub doesn't count as a pull, but
// registries still rate limit, so it never runs on every refresh.
const imageUpdateInterval = 6 * time.Hour

// imageUpdateWorkers bounds the registry requests in flight.
const imageUpdateWorkers = 4

// imageKey is what a check depends on: the reference a container was created
// from and the image it runs.
type imageKey struct{ ref, id string }

// imageUpdates holds the latest check per image, shared by the Containers
// and Projects tabs.
type imageUpdates struct {
	results map[imageKey]docker.ImageUpdate
	refs    map[string]string // container ID → reference, when Summary shows an image ID
	running bool
	last    time.Time // when the last full check started
	auto    bool      // the updateCheck: setting
}

type imageUpdatesMsg struct {
	results map[imageKey]docker.ImageUpdate
	refs    map[string]string
	manual  bool
}

func (u *imageUpdates) state(c container.Summary) (docker.ImageUpdate, bool) {
	if u == nil {
		return docker.ImageUpdate{}, false
	}
	ref := c.Image
	if r, ok := u.refs[c.ID]; ok {
		ref = r
	}
	r, ok := u.results[imageKey{ref, c.ImageID}]
	return r, ok
}

// marker is drawn after a container's or service's name when its image has
// a newer version in the registry.
func (u *imageUpdates) marker(c container.Summary) string {
	if r, ok := u.state(c); ok && r.State == docker.UpdateAvailable {
		return " " + render.Accent.Render("↑")
	}
	return ""
}

// count is how many of the containers run an image with an update.
func (u *imageUpdates) count(cs []container.Summary) int {
	n := 0
	for _, c := range cs {
		if r, ok := u.state(c); ok && r.State == docker.UpdateAvailable {
			n++
		}
	}
	return n
}

// pending lists the containers whose image hasn't been checked; all of them
// when every is set.
func (u *imageUpdates) pending(cs []container.Summary, every bool) []container.Summary {
	var out []container.Summary
	for _, c := range cs {
		if _, ok := u.state(c); every || !ok {
			out = append(out, c)
		}
	}
	return out
}

// checkImageUpdates starts a check of the images the given containers run.
func (a *App) checkImageUpdates(cs []container.Summary, manual bool) tea.Cmd {
	u := a.updates
	if u.running || len(cs) == 0 {
		return nil
	}
	u.running = true
	ctx := a.ctx
	clients := make(map[string]dockerClient, len(cs))
	for _, c := range cs {
		// The daemon running the container asks the registry: it has the
		// image, and its login.
		if client, err := a.clientFor(c.ID); err == nil {
			clients[c.ID] = client
		}
	}
	return func() tea.Msg {
		refs := map[string]string{}
		keys := map[imageKey]dockerClient{}
		for _, c := range cs {
			client := clients[c.ID]
			if client == nil {
				continue
			}
			ref := c.Image
			if strings.HasPrefix(ref, "sha256:") || ref == c.ImageID {
				// The tag has moved on (a newer image was pulled), so the
				// list shows the ID; inspect has the name it was created from.
				if info, err := client.Inspect(ctx, c.ID); err == nil && info.Config != nil {
					ref = info.Config.Image
				}
				refs[c.ID] = ref
			}
			if keys[imageKey{ref, c.ImageID}] == nil {
				keys[imageKey{ref, c.ImageID}] = client
			}
		}
		results := make(map[imageKey]docker.ImageUpdate, len(keys))
		var mu sync.Mutex
		var wg sync.WaitGroup
		work := make(chan imageKey)
		for range min(imageUpdateWorkers, len(keys)) {
			wg.Go(func() {
				for k := range work {
					r := keys[k].CheckImageUpdate(ctx, k.ref, k.id)
					mu.Lock()
					results[k] = r
					mu.Unlock()
				}
			})
		}
		for k := range keys {
			work <- k
		}
		close(work)
		wg.Wait()
		return imageUpdatesMsg{results: results, refs: refs, manual: manual}
	}
}

// startImageUpdateCheck is the N key: check every container's image now.
func (a *App) startImageUpdateCheck() tea.Cmd {
	if a.updates == nil {
		return nil
	}
	if a.updates.running {
		a.flash = "already checking for newer images…"
		return nil
	}
	items := a.containers().items
	if len(items) == 0 {
		a.flash = "no containers to check"
		return nil
	}
	a.updates.last = time.Now()
	a.flash = fmt.Sprintf("checking %d images for newer versions…", len(a.updates.pending(items, true)))
	a.actionsInFlight++
	return a.checkImageUpdates(items, true)
}

// autoCheckImageUpdates runs after each container list load: the first time
// and every imageUpdateInterval it checks every image, otherwise only images
// it hasn't seen, such as ones `u` just pulled.
func (a *App) autoCheckImageUpdates(items []container.Summary) tea.Cmd {
	u := a.updates
	if !u.auto || u.running {
		return nil
	}
	every := u.last.IsZero() || time.Since(u.last) >= imageUpdateInterval
	pending := u.pending(items, every)
	if len(pending) == 0 {
		return nil
	}
	if every {
		u.last = time.Now()
	}
	return a.checkImageUpdates(pending, false)
}

func (a *App) applyImageUpdates(msg imageUpdatesMsg) {
	u := a.updates
	u.running = false
	if u.results == nil {
		u.results = map[imageKey]docker.ImageUpdate{}
	}
	if u.refs == nil {
		u.refs = map[string]string{}
	}
	maps.Copy(u.results, msg.results)
	maps.Copy(u.refs, msg.refs)
	if !msg.manual {
		return
	}
	a.actionsInFlight = max(a.actionsInFlight-1, 0)
	var newer []string
	failed := 0
	var firstErr error
	for k, r := range msg.results {
		switch r.State {
		case docker.UpdateAvailable:
			newer = append(newer, k.ref)
		case docker.UpdateUnknown:
			failed++
			if firstErr == nil {
				firstErr = r.Err
			}
		}
	}
	slices.Sort(newer)
	switch len(newer) {
	case 0:
		a.flash = "no newer images"
	case 1:
		a.flash = "newer image available: " + newer[0]
	default:
		a.flash = fmt.Sprintf("%d newer images: %s", len(newer), strings.Join(newer, ", "))
	}
	if failed > 0 {
		a.flash += fmt.Sprintf(" · %d could not be checked: %s", failed, oneLine(firstErr.Error()))
		a.flashErr = true
	}
}

func (a *App) toggleUpdateCheck() tea.Cmd {
	a.updates.auto = !a.updates.auto
	value := ""
	if !a.updates.auto {
		value = "off"
	}
	if err := config.SaveUpdateCheck(value); err != nil {
		a.flash, a.flashErr = "update check: could not save: "+oneLine(err.Error()), true
	}
	if a.settings != nil {
		a.settings.rowCache = nil
	}
	if a.updates.auto {
		return a.autoCheckImageUpdates(a.containers().items)
	}
	return nil
}

func (a *App) updateCheckValue() string {
	if a.updates.auto {
		return "on " + render.Dim.Render("· asks registries every 6 hours whether images have newer versions; N checks now")
	}
	return "off " + render.Dim.Render("· only N on Projects checks for newer images")
}

func (a *App) updateImageUpdates(msg tea.Msg) tea.Cmd {
	if a.updates == nil {
		return nil
	}
	switch msg := msg.(type) {
	case imageUpdatesMsg:
		a.applyImageUpdates(msg)
	case containersMsg:
		if msg.err == nil {
			return a.autoCheckImageUpdates(msg.items)
		}
	}
	return nil
}
