package render

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/moby/moby/api/types/image"
)

// shells are the prefixes the classic builder writes before a RUN step's
// command, and before a metadata step after #(nop).
var shells = []string{"/bin/sh -c ", "/bin/bash -c ", "/bin/ash -c ", "cmd /S /C ", "powershell -Command "}

// LayerCommand shortens a history entry's CreatedBy the way a Dockerfile
// reads: "/bin/sh -c #(nop)  CMD [...]" is "CMD [...]", "/bin/sh -c apk add"
// is "RUN apk add", BuildKit's "# buildkit" marker and build-arg prefix
// ("|2 A=1 B=2") go, and runs of whitespace become one space.
func LayerCommand(createdBy string) string {
	return strings.Join(strings.Fields(layerCommand(createdBy)), " ")
}

// tabRun matches what stands for a Dockerfile's line continuations: the
// builder joins "\" lines and keeps their indent, tabs or several spaces.
var tabRun = regexp.MustCompile(` *\t[\t ]*| {3,}`)

// LayerCommandFull is the whole command with the same prefixes removed and
// each continuation line back on a line of its own. The tab count isn't the
// original indent (an empty "\" line adds one), so every line gets the same.
func LayerCommandFull(createdBy string) string {
	return tabRun.ReplaceAllString(layerCommand(createdBy), "\n  ")
}

func layerCommand(createdBy string) string {
	s := strings.TrimSpace(createdBy)
	s = strings.TrimSpace(strings.TrimSuffix(s, "# buildkit"))
	run := false
	if after, ok := strings.CutPrefix(s, "RUN "); ok {
		s, run = strings.TrimSpace(after), true
	}
	s = dropBuildArgs(s)
	for _, sh := range shells {
		after, ok := strings.CutPrefix(s, sh)
		if !ok {
			continue
		}
		after = strings.TrimSpace(after)
		if nop, ok := strings.CutPrefix(after, "#(nop)"); ok && !run {
			s = nop
		} else {
			s, run = after, true
		}
		break
	}
	s = strings.TrimSpace(s)
	if run {
		s = "RUN " + s
	}
	return s
}

// dropBuildArgs removes the "|N k=v ..." prefix that records a RUN step's
// build arguments. Values with spaces can't be told apart from the command,
// so the prefix stays when the count doesn't match.
func dropBuildArgs(s string) string {
	countText, rest, ok := strings.Cut(strings.TrimPrefix(s, "|"), " ")
	n, err := strconv.Atoi(countText)
	if !strings.HasPrefix(s, "|") || !ok || err != nil || n < 0 {
		return s
	}
	fields := strings.SplitN(strings.TrimLeft(rest, " "), " ", n+1)
	if len(fields) != n+1 {
		return s
	}
	for _, f := range fields[:n] {
		if !strings.Contains(f, "=") {
			return s
		}
	}
	return fields[n]
}

// LargestLayers returns the indexes of the up to three biggest layers that
// each hold at least a tenth of the image, the ones worth pointing out.
func LargestLayers(history []image.HistoryResponseItem) map[int]bool {
	var total int64
	idx := make([]int, 0, len(history))
	for i, h := range history {
		total += h.Size
		if h.Size > 0 {
			idx = append(idx, i)
		}
	}
	slices.SortStableFunc(idx, func(a, b int) int { return cmp.Compare(history[b].Size, history[a].Size) })
	big := map[int]bool{}
	for _, i := range idx[:min(3, len(idx))] {
		if history[i].Size*10 >= total {
			big[i] = true
		}
	}
	return big
}

// LayerSize styles a layer's size: the biggest stand out and empty
// metadata-only layers fade.
func LayerSize(size int64, big bool) string {
	switch {
	case big:
		return Warn.Bold(true).Render(Size(size))
	case size == 0:
		return Dim.Render("0B")
	}
	return Size(size)
}

// LayerShare is a layer's part of the image's size, such as "42%".
func LayerShare(size, total int64) string {
	if total <= 0 || size <= 0 {
		return ""
	}
	p := float64(size) * 100 / float64(total)
	if p < 1 {
		return "<1%"
	}
	return fmt.Sprintf("%.0f%%", p)
}

// LayersTotal is the sum of the layers' sizes.
func LayersTotal(history []image.HistoryResponseItem) int64 {
	var total int64
	for _, h := range history {
		total += h.Size
	}
	return total
}

func layersSection(b *detailBuilder, info []image.HistoryResponseItem, historyErr string, width int) {
	withContent := 0
	for _, h := range info {
		if h.Size > 0 {
			withContent++
		}
	}
	title := Header.Render("Layers")
	if len(info) > 0 {
		title += fmt.Sprintf(" · %d steps, %d with files · enter or L to read each step's whole command", len(info), withContent)
	}
	fmt.Fprintln(b, "\n"+title)
	switch {
	case historyErr != "":
		fmt.Fprintln(b, Error.Render("unavailable: "+historyErr))
		return
	case len(info) == 0:
		fmt.Fprintln(b, "none")
		return
	}
	big := LargestLayers(info)
	total := LayersTotal(info)
	rows := make([][]string, len(info))
	for i, h := range info {
		rows[i] = []string{LayerSize(h.Size, big[i]), LayerShare(h.Size, total), Ago(h.Created), LayerCommandCell(h.CreatedBy)}
	}
	fmt.Fprintln(b, Table{Columns: LayerColumns(), Rows: rows, Width: width}.String())
}

// LayerCommandCell is the shortened command, or a dim note for a layer that
// records none, such as one imported from a tarball.
func LayerCommandCell(createdBy string) string {
	if c := LayerCommand(createdBy); c != "" {
		return c
	}
	return Dim.Render("(no command recorded)")
}

// LayerColumns lays out SIZE, SHARE, CREATED and COMMAND; the command
// shrinks first and the age is dropped on a narrow terminal.
func LayerColumns() []Column {
	return []Column{
		{Header: "SIZE", Align: Right},
		{Header: "SHARE", Align: Right, Drop: 2},
		{Header: "CREATED", Drop: 1},
		{Header: "COMMAND", Min: 12},
	}
}
