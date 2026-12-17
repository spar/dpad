package tui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/spar/dpad/internal/docker"
)

func sensorSample(at time.Time, busy, total uint64) docker.HostSample {
	s := hostSample(at, busy, total)
	s.Sensors = []docker.Sensor{
		{Chip: "acpitz", Input: "temp1", Value: 27.8, Crit: 119},
		{Chip: "nvme", Input: "temp1", Label: "Composite", Value: 38.85, Max: 84.85, Crit: 84.85},
		{Chip: "nvme", Input: "temp2", Label: "Sensor 2", Value: 42.85},
		{Chip: "coretemp", Input: "temp1", Label: "Package id 0", Value: 54, Max: 80, Crit: 100},
		{Chip: "coretemp", Input: "temp2", Label: "Core 0", Value: 49, Max: 80, Crit: 100},
		{Chip: "coretemp", Input: "temp3", Label: "Core 1", Value: 53, Max: 80, Crit: 100},
		{Chip: "nct6798", Input: "temp1", Label: "SYSTIN", Value: 36},
		{Chip: "nct6798", Input: "temp3", Label: "AUXTIN0", Value: 127},
		{Chip: "nct6798", Input: "fan2", Value: 1180},
		{Chip: "nct6798", Input: "fan3", Value: 860},
	}
	s.GPUs = []docker.GPU{{Name: "NVIDIA GeForce RTX 3060", Temp: 41, Util: 7, MemUsed: 1184 << 20, MemTotal: 12 << 30}}
	return s
}

// sensorApp is systemApp with two samples from a host that has sensors.
func sensorApp(t testing.TB) *App {
	t.Helper()
	host := make(chan docker.HostUpdate, 2)
	now := time.Now()
	host <- docker.HostUpdate{Sample: sensorSample(now.Add(-2*time.Second), 1000, 10000)}
	host <- docker.HostUpdate{Sample: sensorSample(now, 1500, 11600)}
	a := systemApp(t, &fakeClient{host: host})
	for range 2 {
		run(a, nextHostUpdate(a.system.hostGen, host))
	}
	return a
}

func TestHostPanelTempRow(t *testing.T) {
	a := sensorApp(t)
	screen := ansi.Strip(a.render())
	lines := strings.Split(screen, "\n")
	if !strings.HasPrefix(lines[6], "  Temp    8 sensors") || lines[7] != "" || !strings.Contains(lines[8], "NAME") {
		t.Fatalf("the Temp row should follow Host:\n%s", screen)
	}
	// CPU sits under the CPU gauges, the GPU under MEM.
	col := func(line, sub string) int { return ansi.StringWidth(line[:strings.Index(line, sub)]) }
	if col(lines[3], "CPU") != col(lines[6], "CPU") || col(lines[3], "MEM") != col(lines[6], "GPU") {
		t.Errorf("Temp row doesn't line up:\n%s\n%s", lines[3], lines[6])
	}
	for _, want := range []string{"54°C", "41°C"} {
		if !strings.Contains(lines[6], want) {
			t.Errorf("Temp row lacks %q: %q", want, lines[6])
		}
	}
	if got := a.containers().height; got != a.bodyHeight()-panelRows-1 {
		t.Errorf("containers height %d, want %d", got, a.bodyHeight()-panelRows-1)
	}
	if len(lines) != 24 {
		t.Errorf("screen is %d rows, want 24", len(lines))
	}

	a.resize(150, 30)
	row := ansi.Strip(strings.Split(a.render(), "\n")[6])
	for _, want := range []string{"NVMe 39°C", "Board 36°C", "Fan 1180 860 rpm"} {
		if !strings.Contains(row, want) {
			t.Errorf("wide Temp row lacks %q: %q", want, row)
		}
	}
}

func TestTempRowFallsBackToTheDrive(t *testing.T) {
	s := sensorSample(time.Now(), 0, 0)
	s.GPUs = nil
	temps := newHostTemps(s)
	if temps.first.Name != "CPU" || temps.second.Name != "NVMe" || temps.extra.OK() {
		t.Errorf("without a GPU the drive goes under MEM: %+v", temps)
	}
	if newHostTemps(hostSample(time.Now(), 0, 0)).ok {
		t.Error("a host without sensors has no Temp row")
	}
}

func TestTempRowGoesWhenTheHostWatchFails(t *testing.T) {
	a := sensorApp(t)
	if a.tempRows() != 1 {
		t.Fatal("want a Temp row")
	}
	a.updateSystem(hostUpdateMsg{gen: a.system.hostGen, update: docker.HostUpdate{Err: context.DeadlineExceeded}})
	if a.tempRows() != 0 || a.containers().height != a.bodyHeight()-panelRows {
		t.Errorf("a failed watch should drop the Temp row and give its line back")
	}
}

func TestSystemScreenSensors(t *testing.T) {
	a := sensorApp(t)
	a.resize(150, 40)
	_, cmd := a.Update(key("I"))
	run(a, cmd)
	screen := ansi.Strip(a.render())
	for _, want := range []string{
		"SENSORS",
		"54°C  2 cores 49–53°C · coretemp · Package id 0 · high 80 · crit 100",
		"41°C  NVIDIA GeForce RTX 3060 · 7% busy · 1.2G/12.0G",
		"39°C  nvme · Composite · high 85 · crit 85 · Sensor 2 43°C",
		"36°C  nct6798 · SYSTIN",
		"other       ■■■■■■■■  28°C  acpitz · crit 119",
		"fan2 1180 rpm   fan3 860 rpm",
	} {
		if !strings.Contains(screen, want) {
			t.Errorf("System screen lacks %q:\n%s", want, screen)
		}
	}
	// Wide screens put the sensors beside disk usage.
	if lines := strings.Split(screen, "\n"); !slices.ContainsFunc(lines, func(l string) bool {
		return strings.Contains(l, "DISK USAGE") && strings.Contains(l, "SENSORS")
	}) {
		t.Errorf("SENSORS should sit beside DISK USAGE at 150 columns:\n%s", screen)
	}
	a.resize(80, 60)
	narrow := ansi.Strip(a.render())
	if !strings.Contains(narrow, "  SENSORS\n") || strings.Index(narrow, "SENSORS") > strings.Index(narrow, "DISK USAGE") {
		t.Errorf("at 80 columns SENSORS should come before DISK USAGE:\n%s", narrow)
	}
	if strings.Contains(screen, "AUXTIN0") {
		t.Errorf("an unconnected 127°C input should be left out:\n%s", screen)
	}
	order := []string{"Package id 0", "RTX 3060", "Composite", "SYSTIN", "acpitz", "fan2"}
	for i := 1; i < len(order); i++ {
		if strings.Index(screen, order[i-1]) > strings.Index(screen, order[i]) {
			t.Errorf("%q should come before %q", order[i-1], order[i])
		}
	}
}

// BenchmarkHostPanel draws the host panel with its Temp row, as every frame
// on the Containers tab does.
func BenchmarkHostPanel(b *testing.B) {
	a := sensorApp(b)
	a.resize(150, 30)
	b.ReportAllocs()
	for b.Loop() {
		_ = a.hostPanel()
	}
}
