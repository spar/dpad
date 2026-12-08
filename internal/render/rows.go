package render

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"

	"github.com/spar/dpad/internal/docker"
)

var (
	ContainerColumns = []Column{
		{Header: "CONTAINER ID", Drop: 1}, {Header: "NAME", Max: 30, Min: 16}, {Header: "IMAGE", Max: 40, Min: 12, Drop: 2},
		{Header: "STATE"}, {Header: "STATUS", Min: 12}, {Header: "HEALTH"}, {Header: "PORTS", Max: 60, Min: 11},
	}
	// The Containers tab shows CPU and memory next to the name. Health is a
	// dot before the name, and UPTIME replaces docker's status text. Narrow
	// terminals hide the ID, then the image, then the ports.
	ContainerViewColumns = []Column{
		{Header: "CONTAINER ID", Drop: 1}, {Header: "NAME", Max: 34, Min: 20},
		{Header: "STATE"}, {Header: "UPTIME"}, restartsColumn, {Header: "PORTS", Max: 60, Min: 11, Drop: 3}, {Header: "IMAGE", Max: 40, Min: 12, Drop: 2},
	}
	ContainerViewUsageColumns = []Column{
		{Header: "CONTAINER ID", Drop: 1}, {Header: "NAME", Max: 34, Min: 20},
		{Header: "CPU", Drop: 5}, {Header: "MEM", Drop: 4},
		{Header: "STATE"}, {Header: "UPTIME"}, restartsColumn, {Header: "PORTS", Max: 60, Min: 11, Drop: 3}, {Header: "IMAGE", Max: 40, Min: 12, Drop: 2},
	}
	// restartsColumn is dropped right after the container ID, before the
	// image, ports and graphs.
	restartsColumn = Column{Header: "RESTARTS", Align: Right, Drop: 1}
	ImageColumns   = []Column{
		{Header: "REPOSITORY", Max: 50, Min: 24}, {Header: "TAG", Max: 30, Min: 12}, {Header: "IMAGE ID", Drop: 1},
		{Header: "CREATED", Drop: 2}, {Header: "SIZE", Align: Right},
	}
	// Narrow terminals lose disk I/O first, since many hosts don't report it,
	// then the decorative bars and PIDS, keeping CPU and memory longest.
	StatsColumns = []Column{
		{Header: "NAME", Max: 30, Min: 16}, {Header: "CPU %", Align: Right}, {Drop: 4},
		{Header: "MEM USAGE / LIMIT", Align: Right, Drop: 6}, {Header: "MEM %", Align: Right}, {Drop: 2},
		{Header: "NET I/O", Align: Right, Drop: 5}, {Header: "BLOCK I/O", Align: Right, Drop: 1}, {Header: "PIDS", Align: Right, Drop: 3},
	}
)

const barWidth = 10

func ContainerRow(c container.Summary) []string {
	state := string(c.State)
	st := StateStyle(state, ExitCode(c.Status))
	health := ""
	if c.Health != nil {
		health = HealthBadge(string(c.Health.Status))
	}
	return []string{
		Dim.Render(ShortID(c.ID)),
		Bold.Render(docker.ContainerName(c.Names)),
		shortImage(c.Image),
		st.Render(state),
		st.Render(c.Status),
		health,
		portsStyle().Render(Ports(c.Ports)),
	}
}

// ContainerViewRow is a Containers tab row without its CPU and MEM cells:
// ID, name, state, uptime, restarts, ports and image. started, finished and
// restarts come from inspect; when zero, the uptime falls back to docker's
// coarser status text. restarts is negative when not known yet.
func ContainerViewRow(c container.Summary, started, finished time.Time, restarts int, now time.Time) []string {
	state := string(c.State)
	st := StateStyle(state, ExitCode(c.Status))
	health := ""
	if c.Health != nil {
		health = string(c.Health.Status)
	}
	var uptime string
	switch c.State {
	case container.StateRunning, container.StatePaused:
		if started.IsZero() {
			uptime = st.Render(StatusAge(c.Status))
		} else {
			uptime = st.Render(Uptime(now.Sub(started)))
		}
	case container.StateExited, container.StateDead:
		if finished.IsZero() {
			uptime = Dim.Render(StatusAge(c.Status))
		} else {
			uptime = Dim.Render(Uptime(now.Sub(finished)) + " ago")
		}
	default:
		uptime = Dim.Render("—")
	}
	return []string{
		Dim.Render(ShortID(c.ID)),
		HealthDot(health) + " " + ImageIcon(c.Image) + Bold.Render(docker.ContainerName(c.Names)),
		st.Render(state),
		uptime,
		restartsCell(restarts),
		portsStyle().Render(Ports(c.Ports)),
		Dim.Render(shortImage(c.Image)),
	}
}

func restartsCell(n int) string {
	switch {
	case n < 0:
		return ""
	case n == 0:
		return Dim.Render("0")
	}
	return Warn.Render(strconv.Itoa(n))
}

func shortImage(img string) string {
	if strings.HasPrefix(img, "sha256:") {
		return ShortID(img)
	}
	return img
}

// ImageRows renders one row per repo:tag; untagged (dangling) images are
// shown as <none> and dimmed.
func ImageRows(img image.Summary) [][]string {
	id := ShortID(img.ID)
	created, size := Ago(img.Created), Size(img.Size)
	if len(img.RepoTags) == 0 {
		return [][]string{{
			Dim.Render("<none>"), Dim.Render("<none>"), Dim.Render(id), Dim.Render(created), Dim.Render(size),
		}}
	}
	rows := make([][]string, 0, len(img.RepoTags))
	for _, rt := range img.RepoTags {
		repo, tag := SplitRepoTag(rt)
		rows = append(rows, []string{Bold.Render(repo), tagStyle().Render(tag), Dim.Render(id), created, size})
	}
	return rows
}

// ImageSummary describes a set of images, e.g. "12 images · 1.2GB total · 1 dangling".
func ImageSummary(items []image.Summary) string {
	var total int64
	dangling := 0
	for _, img := range items {
		total += img.Size
		if len(img.RepoTags) == 0 {
			dangling++
		}
	}
	return fmt.Sprintf("%d images · %s total · %d dangling", len(items), Size(total), dangling)
}

// SplitRepoTag splits "registry:5000/app:v1" into repo and tag.
func SplitRepoTag(rt string) (string, string) {
	i := strings.LastIndex(rt, ":")
	if i < 0 || strings.Contains(rt[i:], "/") {
		return rt, "<none>"
	}
	return rt[:i], rt[i+1:]
}

func StatsRow(s docker.Stats) []string {
	return statsRow(s, fmt.Sprintf("%s / %s", Size(int64(s.NetRx)), Size(int64(s.NetTx))), fmt.Sprintf("%s / %s", Size(int64(s.BlockRead)), Size(int64(s.BlockWrite))))
}

func StatsRateRow(s docker.Stats, r docker.Rates) []string {
	net, block := "— / —", "— / —"
	if r.NetValid {
		net = byteRatePair(r.NetRx, r.NetTx)
	}
	if r.BlockValid {
		block = byteRatePair(r.BlockRead, r.BlockWrite)
	}
	return statsRow(s, net, block)
}

// StatsSnapshotTable renders `dp stats --no-stream`. Plain output leaves out
// the usage bars so piped columns line up with their headers.
func StatsSnapshotTable(items []docker.Stats, plain bool) Table {
	t := Table{Columns: StatsColumns, Rows: make([][]string, len(items))}
	for i, s := range items {
		t.Rows[i] = StatsRow(s)
	}
	if !plain {
		return t
	}
	t.Columns = slices.Concat(StatsColumns[:2], StatsColumns[3:5], StatsColumns[6:])
	for i, cells := range t.Rows {
		t.Rows[i] = slices.Concat(cells[:2], cells[3:5], cells[6:])
	}
	return t
}

func UnavailableStatsRow(s docker.Stats) []string {
	return []string{Bold.Render(s.Name), "—", "", "—", "—", "", "— / —", "— / —", "—"}
}

func statsRow(s docker.Stats, net, block string) []string {
	return []string{
		Bold.Render(s.Name),
		percentPaint(s.CPUPercent).wrap(fmt.Sprintf("%.2f%%", s.CPUPercent)),
		Bar(s.CPUPercent, barWidth),
		fmt.Sprintf("%s / %s", BinSize(s.MemUsage), BinSize(s.MemLimit)),
		percentPaint(s.MemPercent).wrap(fmt.Sprintf("%.2f%%", s.MemPercent)),
		Bar(s.MemPercent, barWidth),
		net,
		block,
		fmt.Sprint(s.PIDs),
	}
}
