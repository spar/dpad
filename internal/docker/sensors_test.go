package docker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestParseSensorLines(t *testing.T) {
	var s HostSample
	for _, l := range []string{
		"hw|coretemp|temp1|54000|80000|100000|Package id 0",
		"hw|k10temp|temp1|61250|70000||Tctl",
		"hw|nvme|temp2|38850|65261850||Sensor 1",
		"hw|nct6798|fan2|1180|||",
		"hw|acpitz|temp1|bad|||",
		"hw|short",
		"nv|NVIDIA GeForce RTX 3060, 41, 7, 1184, 12288",
		"nv|not, enough",
	} {
		parseSensorLine(&s, l)
	}
	want := []Sensor{
		{Chip: "coretemp", Input: "temp1", Label: "Package id 0", Value: 54, Max: 80, Crit: 100},
		// k10temp's max is always 70°C, so it is dropped.
		{Chip: "k10temp", Input: "temp1", Label: "Tctl", Value: 61.25},
		// NVMe's placeholder limit is dropped.
		{Chip: "nvme", Input: "temp2", Label: "Sensor 1", Value: 38.85},
		{Chip: "nct6798", Input: "fan2", Value: 1180},
	}
	if len(s.Sensors) != len(want) {
		t.Fatalf("sensors = %+v", s.Sensors)
	}
	for i, w := range want {
		if s.Sensors[i] != w {
			t.Errorf("sensor %d = %+v, want %+v", i, s.Sensors[i], w)
		}
	}
	if len(s.GPUs) != 1 || s.GPUs[0] != (GPU{Name: "NVIDIA GeForce RTX 3060", Temp: 41, Util: 7, MemUsed: 1184 << 20, MemTotal: 12288 << 20}) {
		t.Errorf("gpus = %+v", s.GPUs)
	}
}

func temp(chip, label string, c, max, crit float64) Sensor {
	return Sensor{Chip: chip, Input: "temp1", Label: label, Value: c, Max: max, Crit: crit}
}

func TestCPUTempPicksThePackageSensor(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sensors []Sensor
		want    Temp
	}{
		{"intel", []Sensor{temp("acpitz", "", 27.8, 0, 119), temp("coretemp", "Core 0", 49, 80, 100), temp("coretemp", "Package id 0", 54, 80, 100)}, Temp{"CPU", 54, 80}},
		{"amd prefers Tdie", []Sensor{temp("k10temp", "Tctl", 71, 0, 0), temp("k10temp", "Tdie", 61, 0, 0)}, Temp{"CPU", 61, 95}},
		{"amd Tctl", []Sensor{temp("k10temp", "Tccd1", 58, 0, 0), temp("k10temp", "Tctl", 63, 0, 0)}, Temp{"CPU", 63, 95}},
		{"raspberry pi", []Sensor{temp("cpu_thermal", "", 48.3, 0, 110)}, Temp{"CPU", 48.3, 110}},
		{"acpi only", []Sensor{temp("acpitz", "", 40, 0, 0)}, Temp{"CPU", 40, 95}},
		{"none", []Sensor{temp("nvme", "Composite", 38, 0, 0)}, Temp{}},
	} {
		if got := (HostSample{Sensors: tc.sensors}).CPUTemp(); got != tc.want {
			t.Errorf("%s: CPUTemp = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

func TestGPUDriveAndBoardTemps(t *testing.T) {
	s := HostSample{
		Sensors: []Sensor{
			temp("amdgpu", "edge", 52, 0, 100), temp("amdgpu", "junction", 60, 0, 110),
			temp("nvme", "Composite", 38, 84.85, 84.85), temp("nvme", "Sensor 2", 43, 0, 0), temp("drivetemp", "", 41, 60, 70),
			temp("nct6798", "AUXTIN0", 127, 0, 0), temp("nct6798", "SYSTIN", 36, 0, 0),
			{Chip: "nct6798", Input: "fan1"}, {Chip: "nct6798", Input: "fan2", Value: 860},
		},
		GPUs: []GPU{{Name: "NVIDIA A2000", Temp: 47}},
	}
	if got := s.GPUTemp(); got != (Temp{"GPU", 52, 100}) {
		t.Errorf("GPUTemp = %+v, want the hotter AMD edge sensor", got)
	}
	if got := s.DriveTemp(); got != (Temp{"Disk", 41, 60}) {
		t.Errorf("DriveTemp = %+v, want the hottest drive's main sensor", got)
	}
	if got := s.BoardTemp(); got != (Temp{"Board", 36, 70}) {
		t.Errorf("BoardTemp = %+v, want an unconnected 127°C input skipped", got)
	}
	if fans := s.Fans(); len(fans) != 1 || fans[0].Value != 860 {
		t.Errorf("Fans = %+v, want only the spinning one", fans)
	}
	if (HostSample{}).GPUTemp().OK() || (HostSample{}).DriveTemp().OK() {
		t.Error("no sensors should give no readings")
	}
}

// The script against a hwmon tree laid out as the kernel does, with an
// NVIDIA card from a stand-in nvidia-smi.
func TestHostScriptReadsSensors(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc")
	}
	sys := t.TempDir()
	write := func(path, s string) {
		p := filepath.Join(sys, "class/hwmon", path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("hwmon0/name", "coretemp")
	write("hwmon0/temp1_input", "54000")
	write("hwmon0/temp1_label", "Package id 0")
	write("hwmon0/temp1_max", "80000")
	write("hwmon0/temp1_crit", "100000")
	write("hwmon1/name", "nvme")
	write("hwmon1/temp1_input", "38850")
	write("hwmon2/name", "nct6798")
	write("hwmon2/fan2_input", "1180")
	write("hwmon3/name", "old")
	write("hwmon3/device/temp1_input", "45000")
	write("hwmon4/temp1_input", "99000") // no name: skipped
	bin := t.TempDir()
	smi := "#!/bin/sh\necho 'NVIDIA GeForce RTX 3060, 41, 7, 1184, 12288'\n"
	if err := os.WriteFile(filepath.Join(bin, "nvidia-smi"), []byte(smi), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", hostScript("/", sys))
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cancel(); _ = cmd.Wait() }()
	ch := make(chan HostUpdate, 1)
	go func() { _ = readHostSamples(ctx, out, ch) }()
	s := (<-ch).Sample
	want := []Sensor{
		{Chip: "coretemp", Input: "temp1", Label: "Package id 0", Value: 54, Max: 80, Crit: 100},
		{Chip: "nvme", Input: "temp1", Value: 38.85},
		{Chip: "nct6798", Input: "fan2", Value: 1180},
		{Chip: "old", Input: "temp1", Value: 45},
	}
	if len(s.Sensors) != len(want) {
		t.Fatalf("sensors = %+v", s.Sensors)
	}
	for i, w := range want {
		if s.Sensors[i] != w {
			t.Errorf("sensor %d = %+v, want %+v", i, s.Sensors[i], w)
		}
	}
	if len(s.GPUs) != 1 || s.GPUs[0].Temp != 41 {
		t.Errorf("gpus = %+v", s.GPUs)
	}
}
