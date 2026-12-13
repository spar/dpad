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

// sensorRows lists every reading for the System screen, grouped as CPU
// (with its cores as a range), GPUs, drives, board, other and fans.
func sensorRows(l docker.HostSample, kv func(k, v string) string) []string {
	reading := func(c, limit float64, note string) string {
		return render.TempGauge(c, limit, 16) + " " + rpad(render.Temp(c, limit), 5) + "  " + render.Dim.Render(note)
	}
	source := func(sn docker.Sensor) string {
		s := sn.Chip
		if sn.Label != "" {
			s += " · " + sn.Label
		}
		if sn.Max > 0 {
			s += fmt.Sprintf(" · high %.0f", sn.Max)
		}
		if sn.Crit > 0 {
			s += fmt.Sprintf(" · crit %.0f", sn.Crit)
		}
		return s
	}
	cpu := l.CPUTemp()
	groups := map[string][]string{}
	var cores []float64
	var fans []string
	for _, sn := range l.Sensors {
		if !sn.Plausible() {
			continue
		}
		switch kind := sn.Kind(); kind {
		case docker.SensorCore:
			cores = append(cores, sn.Value)
		case docker.SensorFan:
			if sn.Value > 0 {
				fans = append(fans, fmt.Sprintf("%s %.0f", sn.Input, sn.Value)+render.Dim.Render(" rpm"))
			}
		case docker.SensorDrive:
			name := "nvme"
			if sn.Chip == "drivetemp" {
				name = "disk"
			}
			groups[kind] = append(groups[kind], kv(name, reading(sn.Value, sn.Limit(70), source(sn))))
		default:
			fallback := map[string]float64{docker.SensorCPU: 95, docker.SensorGPU: 90}[kind]
			if fallback == 0 {
				fallback = 70
			}
			limit := sn.Limit(fallback)
			if kind == docker.SensorCPU && sn.Value == cpu.C {
				limit = cpu.Limit
			}
			groups[kind] = append(groups[kind], kv(kind, reading(sn.Value, limit, source(sn))))
		}
	}
	if len(cores) > 0 {
		lo, hi := cores[0], cores[0]
		for _, c := range cores {
			lo, hi = min(lo, c), max(hi, c)
		}
		groups[docker.SensorCPU] = append(groups[docker.SensorCPU], kv("", render.Dim.Render(fmt.Sprintf("%d cores %.0f–%.0f°C", len(cores), lo, hi))))
	}
	for _, g := range l.GPUs {
		note := fmt.Sprintf("%s · %.0f%% busy · %s/%s", g.Name, g.Util, render.CompactSize(g.MemUsed), render.CompactSize(g.MemTotal))
		groups[docker.SensorGPU] = append(groups[docker.SensorGPU], kv("gpu", reading(g.Temp, 90, note)))
	}
	if len(fans) > 0 {
		groups[docker.SensorFan] = []string{kv("fans", strings.Join(fans, "   "))}
	}
	var rows []string
	for _, k := range []string{docker.SensorCPU, docker.SensorGPU, docker.SensorDrive, docker.SensorBoard, docker.SensorOther, docker.SensorFan} {
		rows = append(rows, groups[k]...)
	}
	return rows
}
