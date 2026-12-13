package tui

import (
	"fmt"
	"strings"

	"github.com/spar/dpad/internal/docker"
	"github.com/spar/dpad/internal/render"
)

// hostTemps is what the host panel's Temp row shows, picked from a sample
// once when it arrives rather than on every frame.
type hostTemps struct {
	ok bool
	// first and second sit under the CPU and MEM columns: the CPU and GPU,
	// or the hottest drive when there is no GPU. extra is the drive when it
	// didn't fit there.
	first, second, extra docker.Temp
	board                docker.Temp
	sensors              int
	fans                 []float64

	// The drawn row, kept until the next sample: it is redrawn every frame.
	cache      string
	cacheWide  bool
	cacheTheme int
}

func newHostTemps(s docker.HostSample) hostTemps {
	t := hostTemps{board: s.BoardTemp(), sensors: len(s.GPUs)}
	cpu, gpu, drive := s.CPUTemp(), s.GPUTemp(), s.DriveTemp()
	for _, r := range []docker.Temp{cpu, gpu, drive} {
		if r.OK() {
			if !t.first.OK() {
				t.first = r
			} else if !t.second.OK() {
				t.second = r
			} else {
				t.extra = r
			}
		}
	}
	t.ok = t.first.OK()
	for _, sn := range s.Sensors {
		if !sn.Fan() && sn.Plausible() {
			t.sensors++
		}
	}
	for _, f := range s.Fans() {
		t.fans = append(t.fans, f.Value)
	}
	return t
}

// tempRows is 1 when the host panel has a Temp row.
func (a *App) tempRows() int {
	if a.system.temps.ok {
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

func tempValue(t docker.Temp) string {
	if !t.OK() {
		return ""
	}
	return panelKey(t.Name+" ") + render.Temp(t.C, t.Limit)
}

// row is the Temp row: CPU and GPU temperatures with bars under the CPU and
// MEM gauges, and on wide terminals the drive, board and fans.
func (t *hostTemps) row(wide bool) string {
	if t.cache == "" || t.cacheWide != wide || t.cacheTheme != render.ThemeGeneration() {
		t.cache, t.cacheWide, t.cacheTheme = t.draw(wide), wide, render.ThemeGeneration()
	}
	return t.cache
}

func (t *hostTemps) draw(wide bool) string {
	sensors := "1 sensor"
	if t.sensors != 1 {
		sensors = fmt.Sprintf("%d sensors", t.sensors)
	}
	row := panelRow("Temp", render.Dim.Render(sensors), tempCell(t.first), tempCell(t.second))
	if !wide {
		return row
	}
	fans := ""
	if len(t.fans) > 0 {
		var rpm []string
		for _, f := range t.fans[:min(len(t.fans), 3)] {
			rpm = append(rpm, fmt.Sprintf("%.0f", f))
		}
		fans = panelKey("Fan ") + strings.Join(rpm, " ") + render.Dim.Render(" rpm")
	}
	return pad(row, panelWidth) + wideCols(tempValue(t.extra), tempValue(t.board), fans)
}

// sensorRows lists every reading for the System screen, grouped as CPU,
// GPUs, drives, board, other and fans. The CPU row carries its cores as a
// range, and an NVMe drive's row its other sensors, to keep the list short.
func sensorRows(l docker.HostSample, kv func(k, v string) string, gauge int) []string {
	type entry struct {
		key, note string
		c, limit  float64
	}
	groups := map[string][]entry{}
	cpu := l.CPUTemp()
	var cores []float64
	coreName := "cores"
	var fans []string
	lastNVMe := -1
	for _, sn := range l.Sensors {
		if !sn.Plausible() {
			continue
		}
		kind := sn.Kind()
		note := sn.Chip
		if sn.Label != "" {
			note += " · " + sn.Label
		}
		if sn.Max > 0 {
			note += fmt.Sprintf(" · high %.0f", sn.Max)
		}
		if sn.Crit > 0 {
			note += fmt.Sprintf(" · crit %.0f", sn.Crit)
		}
		switch {
		case kind == docker.SensorCore:
			cores = append(cores, sn.Value)
			if sn.Chip == "k10temp" {
				coreName = "CCDs"
			}
			continue
		case kind == docker.SensorFan:
			if sn.Value > 0 {
				fans = append(fans, fmt.Sprintf("%s %.0f", sn.Input, sn.Value)+render.Dim.Render(" rpm"))
			}
			continue
		case sn.Chip == "nvme" && sn.Label != "Composite" && sn.Label != "" && lastNVMe >= 0:
			// Sensors after a drive's Composite reading belong to that drive.
			groups[kind][lastNVMe].note += fmt.Sprintf(" · %s %.0f°C", sn.Label, sn.Value)
			continue
		}
		e := entry{key: kind, note: note, c: sn.Value}
		switch kind {
		case docker.SensorCPU:
			e.limit = sn.Limit(95)
			if sn.Value == cpu.C {
				e.limit = cpu.Limit
			}
		case docker.SensorGPU:
			e.limit = sn.Limit(90)
		case docker.SensorDrive:
			e.key, e.limit = "disk", sn.Limit(70)
			if sn.Chip == "nvme" {
				e.key = "nvme"
				lastNVMe = len(groups[kind])
			}
		default:
			e.limit = sn.Limit(70)
		}
		groups[kind] = append(groups[kind], e)
	}
	if len(cores) > 0 && len(groups[docker.SensorCPU]) > 0 {
		lo, hi := cores[0], cores[0]
		for _, c := range cores {
			lo, hi = min(lo, c), max(hi, c)
		}
		first := &groups[docker.SensorCPU][0]
		first.note = fmt.Sprintf("%d %s %.0f–%.0f°C · %s", len(cores), coreName, lo, hi, first.note)
	}
	for _, g := range l.GPUs {
		note := fmt.Sprintf("%s · %.0f%% busy · %s/%s", g.Name, g.Util, render.CompactSize(g.MemUsed), render.CompactSize(g.MemTotal))
		groups[docker.SensorGPU] = append(groups[docker.SensorGPU], entry{key: "gpu", note: note, c: g.Temp, limit: 90})
	}
	var rows []string
	for _, k := range []string{docker.SensorCPU, docker.SensorGPU, docker.SensorDrive, docker.SensorBoard, docker.SensorOther} {
		for _, e := range groups[k] {
			rows = append(rows, kv(e.key, render.TempGauge(e.c, e.limit, gauge)+" "+rpad(render.Temp(e.c, e.limit), 5)+"  "+render.Dim.Render(e.note)))
		}
	}
	if len(fans) > 0 {
		rows = append(rows, kv("fans", strings.Join(fans, "   ")))
	}
	return rows
}
