package tui

import (
	"fmt"
	"os"
	"strings"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
)

// tempLook picks the prototype layout: "a" adds a Temp row to the host
// panel, "b" puts the readings on the System and Host rows.
func tempLook() string {
	if os.Getenv("DPAD_TEMP_LOOK") == "b" {
		return "b"
	}
	return "a"
}

// tempRows is 1 when the panel gets a Temp row.
func (a *App) tempRows() int {
	u := a.system.usage()
	if tempLook() != "a" || !u.ok {
		return 0
	}
	l := u.latest
	if l.CPUTemp().OK() || l.GPUTemp().OK() || l.DriveTemp().OK() {
		return 1
	}
	return 0
}

func tempCell(t docker.Temp) string {
	if !t.OK() {
		return ""
	}
	return panelKey(pad(t.Name, 5)) + render.TempGauge(t.C, t.Limit, panelBar) + " " + rpad(render.Temp(t.C, t.Limit), 5)
}

// panelTemps is the two readings under the CPU and MEM columns: CPU and
// GPU, or the hottest drive when there is no GPU.
func panelTemps(l docker.HostSample) (first, second, rest docker.Temp) {
	first, second, rest = l.CPUTemp(), l.GPUTemp(), l.DriveTemp()
	if !second.OK() {
		second, rest = rest, docker.Temp{}
	}
	if !first.OK() {
		first, second = second, rest
		rest = docker.Temp{}
	}
	return first, second, rest
}

func (a *App) tempRow(l docker.HostSample, wide bool) string {
	first, second, rest := panelTemps(l)
	n := 0
	for _, s := range l.Sensors {
		if !s.Fan() {
			n++
		}
	}
	row := panelRow("Temp", render.Dim.Render(fmt.Sprintf("%d sensors", n+len(l.GPUs))), tempCell(first), tempCell(second))
	if wide {
		cols := []string{"", "", fanText(l)}
		if rest.OK() {
			cols[0] = panelKey(rest.Name+" ") + render.Temp(rest.C, rest.Limit)
		}
		if b, ok := boardTemp(l); ok {
			cols[1] = panelKey("Board ") + render.Temp(b.Value, 70)
		}
		row = pad(row, panelWidth) + wideCols(cols...)
	}
	return row
}

// wideTemps fills the Host row's wide columns in look B.
func wideTemps(l docker.HostSample) string {
	cols := []string{"", "", fanText(l)}
	if t := l.DriveTemp(); t.OK() {
		cols[0] = panelKey(t.Name+" ") + render.Temp(t.C, t.Limit)
	}
	if b, ok := boardTemp(l); ok {
		cols[1] = panelKey("Board ") + render.Temp(b.Value, 70)
	}
	return wideCols(cols...)
}

func boardChip(chip string) bool {
	for _, p := range []string{"nct", "it8", "f718", "w83", "asus", "dell_smm", "thinkpad"} {
		if strings.HasPrefix(chip, p) {
			return true
		}
	}
	return false
}

func boardTemp(l docker.HostSample) (docker.Sensor, bool) {
	for _, s := range l.Sensors {
		if boardChip(s.Chip) && !s.Fan() && s.Value > 0 {
			return s, true
		}
	}
	return docker.Sensor{}, false
}

func fanText(l docker.HostSample) string {
	fans := l.Fans()
	if len(fans) == 0 {
		return ""
	}
	var rpm []string
	for _, f := range fans[:min(len(fans), 2)] {
		rpm = append(rpm, fmt.Sprintf("%.0f", f.Value))
	}
	return panelKey("Fan ") + strings.Join(rpm, " ") + render.Dim.Render(" rpm")
}

// sensorRows lists every reading for the System screen: the CPU package,
// its cores as a range, GPUs, drives, board sensors and fans.
func sensorRows(l docker.HostSample, kv func(k, v string) string) []string {
	gauge := func(c, limit float64) string {
		return render.TempGauge(c, limit, 16) + " " + rpad(render.Temp(c, limit), 5) + "  "
	}
	limits := func(s docker.Sensor) string {
		var parts []string
		if s.Max > 0 && s.Max < 150 {
			parts = append(parts, fmt.Sprintf("high %.0f", s.Max))
		}
		if s.Crit > 0 && s.Crit < 150 {
			parts = append(parts, fmt.Sprintf("crit %.0f", s.Crit))
		}
		if len(parts) == 0 {
			return ""
		}
		return " · " + strings.Join(parts, " · ")
	}
	buckets := map[string][]string{}
	add := func(k, row string) { buckets[k] = append(buckets[k], row) }
	cpu := l.CPUTemp()
	var cores []float64
	for _, s := range l.Sensors {
		if s.Fan() {
			continue
		}
		switch {
		case s.Chip == "coretemp" && strings.HasPrefix(s.Label, "Core "), s.Chip == "k10temp" && strings.HasPrefix(s.Label, "Tccd"):
			cores = append(cores, s.Value)
		}
	}
	for _, s := range l.Sensors {
		if s.Fan() || s.Value <= 0 {
			continue
		}
		src := s.Chip
		if s.Label != "" {
			src += " · " + s.Label
		}
		src = render.Dim.Render(src + limits(s))
		switch {
		case cpu.OK() && s.Value == cpu.C && (s.Chip == "coretemp" && s.Label == "Package id 0" || s.Chip == "k10temp" || s.Chip == "zenpower" || s.Chip == "cpu_thermal"):
			add("cpu", kv("cpu", gauge(s.Value, cpu.Limit)+src))
			if len(cores) > 0 {
				lo, hi := cores[0], cores[0]
				for _, c := range cores {
					lo, hi = min(lo, c), max(hi, c)
				}
				add("cpu", kv("", render.Dim.Render(fmt.Sprintf("%d cores %.0f–%.0f°C", len(cores), lo, hi))))
			}
		case s.Chip == "nvme" && (s.Label == "Composite" || s.Label == ""), s.Chip == "drivetemp":
			name := "nvme"
			if s.Chip == "drivetemp" {
				name = "disk"
			}
			add("drive", kv(name, gauge(s.Value, limitOf(s, 70))+src))
		case s.Chip == "amdgpu" && s.Label == "edge":
			add("gpu", kv("gpu", gauge(s.Value, limitOf(s, 90))+src))
		case boardChip(s.Chip):
			add("board", kv("board", gauge(s.Value, 70)+src))
		case s.Chip == "acpitz":
			add("acpi", kv("acpi", gauge(s.Value, limitOf(s, 90))+src))
		}
	}
	for _, g := range l.GPUs {
		note := render.Dim.Render(fmt.Sprintf("%s · %.0f%% busy · %s/%s", g.Name, g.Util, render.CompactSize(g.MemUsed), render.CompactSize(g.MemTotal)))
		add("gpu", kv("gpu", gauge(g.Temp, 90)+note))
	}
	if fans := l.Fans(); len(fans) > 0 {
		var parts []string
		for _, f := range fans {
			parts = append(parts, fmt.Sprintf("%s %.0f", f.Input, f.Value)+render.Dim.Render(" rpm"))
		}
		add("fans", kv("fans", strings.Join(parts, "   ")))
	}
	var rows []string
	for _, k := range []string{"cpu", "gpu", "drive", "board", "acpi", "fans"} {
		rows = append(rows, buckets[k]...)
	}
	return rows
}

func limitOf(s docker.Sensor, fallback float64) float64 {
	switch {
	case s.Max > 0 && s.Max < 150:
		return s.Max
	case s.Crit > 0 && s.Crit < 150:
		return s.Crit
	}
	return fallback
}
