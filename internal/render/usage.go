package render

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// CPU graph styles for the Containers tab, as named in config.yaml.
const (
	GraphBraille = "braille"
	GraphBars    = "bars"
	GraphMeter   = "meter"
	GraphOff     = "off"
)

// GraphStyles lists the styles in the order the settings screen cycles them.
var GraphStyles = []string{GraphBraille, GraphBars, GraphMeter, GraphOff}

// GraphWidth is the width of a CPU or memory graph in cells; narrow
// terminals use NarrowGraphWidth. A braille cell holds two samples, so a
// graph reads up to GraphSamples.
const (
	GraphWidth       = 12
	NarrowGraphWidth = 7
)

// GraphSamples is how many one-second samples a graph reads at most.
const GraphSamples = 2 * GraphWidth

// idleCPU is the usage below which a sample draws as idle, so background
// noise of a few tenths of a percent doesn't look like work.
const idleCPU = 0.5

// recentBars are the bars drawn in usage colors; older ones are dimmed so the
// right edge reads as now.
const recentBars = 3

// usageLevel maps a CPU percentage to 0..levels on a square-root scale, so a
// few percent is visible next to 40%. Above 100% (several cores) is full.
func usageLevel(p float64, levels int) int {
	if p < idleCPU {
		return 0
	}
	return min(levels, max(1, int(math.Ceil(math.Sqrt(min(p, 100)/100)*float64(levels)))))
}

// memLevel is usageLevel for memory as a percentage of its limit. Memory a
// container holds is never idle, so any use draws at least the lowest level.
func memLevel(p float64, levels int) int {
	if p <= 0 {
		return 0
	}
	return min(levels, max(1, int(math.Ceil(math.Sqrt(min(p, 100)/100)*float64(levels)))))
}

type graph struct {
	style string
	width int
	level func(p float64, levels int) int
	// idle is the value below which the meter shows no fill.
	idle float64
}

// CPUGraph draws CPU history in style, width cells wide, followed by the
// latest value. samples are one per second, oldest first, with present false
// where none arrived. It returns "" when no sample is present.
func CPUGraph(style string, samples []float64, present []bool, width int) string {
	latest, ok := latestSample(samples, present)
	if !ok {
		return ""
	}
	g := graph{style: style, width: width, level: usageLevel, idle: idleCPU}
	return g.draw(samples, present, latest) + " " + percentPaint(latest).wrap(fmt.Sprintf("%5.1f%%", latest))
}

// MemGraph draws memory history like CPUGraph, as a share of limit (the
// container's memory limit, or the host's memory when it has none), followed
// by the latest use. samples are in bytes.
func MemGraph(style string, samples []float64, present []bool, limit uint64, width int) string {
	latest, ok := latestSample(samples, present)
	if !ok {
		return ""
	}
	pct := make([]float64, len(samples))
	p := 0.0
	if limit > 0 {
		for i, b := range samples {
			pct[i] = b / float64(limit) * 100
		}
		p = latest / float64(limit) * 100
	}
	g := graph{style: style, width: width, level: memLevel}
	return g.draw(pct, present, p) + " " + percentPaint(p).wrap(fmt.Sprintf("%5s", CompactSize(uint64(latest))))
}

func latestSample(samples []float64, present []bool) (float64, bool) {
	for i, p := range slices.Backward(samples) {
		if present[i] {
			return p, true
		}
	}
	return 0, false
}

func (g graph) draw(samples []float64, present []bool, latest float64) string {
	switch g.style {
	case GraphBars:
		return g.bars(samples, present)
	case GraphMeter:
		return g.meter(samples, present, latest)
	}
	return g.braille(samples, present)
}

func last[T any](s []T, n int) []T { return s[max(len(s)-n, 0):] }

func (g graph) bars(samples []float64, present []bool) string {
	const bars = "▁▂▃▄▅▆▇█"
	samples, present = last(samples, g.width), last(present, g.width)
	u := usagePaint()
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", g.width-len(samples)))
	for i, p := range samples {
		level := g.level(p, 8)
		switch {
		case !present[i]:
			b.WriteByte(' ')
		case level == 0:
			u.dim.write(&b, "·")
		case i >= len(samples)-recentBars:
			percentPaint(p).write(&b, bars[(level-1)*3:level*3])
		default:
			u.dim.write(&b, bars[(level-1)*3:level*3])
		}
	}
	return b.String()
}

// braille fills each cell's two dot columns from the bottom, one column per
// sample, giving four levels and twice the history of the bar styles.
func (g graph) braille(samples []float64, present []bool) string {
	left := [4]rune{0x40, 0x04, 0x02, 0x01}
	right := [4]rune{0x80, 0x20, 0x10, 0x08}
	samples, present = last(samples, 2*g.width), last(present, 2*g.width)
	cells := (len(samples) + 1) / 2
	u := usagePaint()
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", g.width-cells))
	for c := range cells {
		var dots rune
		peak, seen := 0.0, false
		for j, cols := range [2]*[4]rune{&left, &right} {
			k := len(samples) - 2*(cells-c) + j
			if k < 0 || !present[k] {
				continue
			}
			seen = true
			peak = max(peak, samples[k])
			for l := range g.level(samples[k], 4) {
				dots |= cols[l]
			}
		}
		switch {
		case !seen:
			b.WriteByte(' ')
		case dots == 0:
			u.dim.write(&b, "⣀")
		default:
			percentPaint(peak).write(&b, string(0x2800+dots))
		}
	}
	return b.String()
}

// meter shows the latest value as a bar and the direction it is moving
// against the few seconds before it.
func (g graph) meter(samples []float64, present []bool, latest float64) string {
	width := g.width - 3
	fill := math.Sqrt(min(latest, 100)/100) * float64(width)
	if latest < g.idle || latest <= 0 {
		fill = 0
	}
	full := int(fill)
	partial := ""
	if full < width {
		if eighths := int((fill - float64(full)) * 8); eighths > 0 {
			partial = string([]rune(" ▏▎▍▌▋▊▉")[eighths])
		}
	}
	used := full + len([]rune(partial))
	u := usagePaint()
	bar := u.track.wrap("▕") + percentPaint(latest).wrap(strings.Repeat("█", full)+partial) + u.track.wrap(strings.Repeat("░", width-used)+"▏")

	var sum float64
	n := 0
	for i := len(samples) - 2; i >= 0 && n < 5; i-- {
		if present[i] {
			sum, n = sum+samples[i], n+1
		}
	}
	arrow := u.dim.wrap("→")
	if n > 0 {
		switch before := sum / float64(n); {
		case latest > before*1.3+g.idle:
			arrow = percentPaint(latest).wrap("↗")
		case latest < before*0.7-g.idle:
			arrow = u.dim.wrap("↘")
		}
	}
	return bar + arrow
}

// CompactSize formats a byte count in at most five cells, such as 331M or
// 5.8G, for narrow columns.
func CompactSize(b uint64) string {
	const k = 1024
	switch {
	case b < k*k:
		return fmt.Sprintf("%dK", b/k)
	case b < 1000*k*k:
		return fmt.Sprintf("%dM", b/(k*k))
	case b < 100*k*k*k:
		return fmt.Sprintf("%.1fG", float64(b)/(k*k*k))
	}
	return fmt.Sprintf("%dG", b/(k*k*k))
}

// Gauge draws a 0–100 percentage as width squares: lit ones in the usage
// color, the rest in the track color. Any usage above zero lights one.
func Gauge(p float64, width int) string {
	n := int(min(max(p, 0), 100)/100*float64(width) + 0.5)
	if p > 0 && n == 0 {
		n = 1
	}
	track := "■"
	if ColorDisabled() {
		track = "·"
	}
	return percentPaint(p).wrap(strings.Repeat("■", n)) + usagePaint().track.wrap(strings.Repeat(track, width-n))
}
