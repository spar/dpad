package docker

import (
	"strconv"
	"strings"
)

// Sensor is one hwmon reading on the daemon's host: a temperature in °C or a
// fan speed in RPM. Max and Crit are 0 when the chip doesn't report them.
type Sensor struct {
	Chip  string // hwmon name, e.g. coretemp, k10temp, nvme, amdgpu
	Input string // temp1, fan2
	Label string // temp1_label, e.g. "Package id 0", "Tctl", "Composite"
	Value float64
	Max   float64
	Crit  float64
}

// Fan reports whether the reading is a fan speed rather than a temperature.
func (s Sensor) Fan() bool { return strings.HasPrefix(s.Input, "fan") }

// GPU is one NVIDIA GPU as nvidia-smi reports it.
type GPU struct {
	Name              string
	Temp, Util        float64
	MemUsed, MemTotal uint64 // bytes
}

// parseSensorLine reads one line of hostScript's @sensors section into s:
// "hw|chip|temp1|value|max|crit|label" for hwmon and "nv|<csv>" for
// nvidia-smi.
func parseSensorLine(s *HostSample, line string) {
	kind, rest, _ := strings.Cut(line, "|")
	switch kind {
	case "hw":
		f := strings.SplitN(rest, "|", 6)
		if len(f) < 6 {
			return
		}
		v, err := strconv.ParseFloat(f[2], 64)
		if err != nil {
			return
		}
		sn := Sensor{Chip: f[0], Input: f[1], Label: strings.TrimSpace(f[5]), Value: v}
		if !sn.Fan() {
			// hwmon reports millidegrees.
			sn.Value /= 1000
			sn.Max, sn.Crit = milli(f[3]), milli(f[4])
			if sn.Chip == "k10temp" {
				// k10temp's max is a fixed 70°C, not the CPU's limit.
				sn.Max = 0
			}
		}
		s.Sensors = append(s.Sensors, sn)
	case "nv":
		f := strings.Split(rest, ",")
		if len(f) < 5 {
			return
		}
		num := func(i int) float64 {
			n, _ := strconv.ParseFloat(strings.TrimSpace(f[i]), 64)
			return n
		}
		s.GPUs = append(s.GPUs, GPU{
			Name: strings.TrimSpace(f[0]), Temp: num(1), Util: num(2),
			MemUsed: uint64(num(3)) << 20, MemTotal: uint64(num(4)) << 20,
		})
	}
}

// milli reads a millidegree limit. Values past 150°C are placeholders some
// drives report, such as NVMe's 65261.85.
func milli(s string) float64 {
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || n <= 0 || n >= 150000 {
		return 0
	}
	return n / 1000
}

// Temp is a named temperature for the host panel. Limit is where it counts
// as hot. The zero Temp means no reading.
type Temp struct {
	Name     string // CPU, GPU, NVMe, Disk
	C, Limit float64
}

// OK reports whether the reading exists.
func (t Temp) OK() bool { return t.Name != "" }

// Sensor kinds, from the hwmon chip name and label.
const (
	SensorCPU   = "cpu"   // a CPU package or SoC
	SensorCore  = "core"  // one core or CCD of the CPU
	SensorGPU   = "gpu"   // an AMD or nouveau GPU; NVIDIA comes from nvidia-smi
	SensorDrive = "drive" // NVMe or SATA (drivetemp)
	SensorBoard = "board" // motherboard Super I/O and laptop EC chips
	SensorOther = "other" // ACPI zones, Wi-Fi cards
	SensorFan   = "fan"
)

// Kind classifies the reading for display.
func (sn Sensor) Kind() string {
	switch {
	case sn.Fan():
		return SensorFan
	case sn.Chip == "coretemp" && strings.HasPrefix(sn.Label, "Core "),
		sn.Chip == "k10temp" && strings.HasPrefix(sn.Label, "Tccd"):
		return SensorCore
	case sn.Chip == "coretemp", sn.Chip == "k10temp", sn.Chip == "zenpower",
		sn.Chip == "cpu_thermal", sn.Chip == "soc_thermal":
		return SensorCPU
	case sn.Chip == "amdgpu" && (sn.Label == "edge" || sn.Label == ""), sn.Chip == "nouveau":
		return SensorGPU
	case sn.Chip == "nvme", sn.Chip == "drivetemp":
		return SensorDrive
	}
	for _, p := range []string{"nct", "it87", "f718", "w83", "asus", "dell_smm", "thinkpad"} {
		if strings.HasPrefix(sn.Chip, p) {
			return SensorBoard
		}
	}
	return SensorOther
}

// CPUTemp picks the reading that best stands for the CPU: Intel's package
// sensor, AMD's Tdie (the real die temperature) before Tctl (a fan control
// value), single-board SoCs, then the ACPI zone.
func (s HostSample) CPUTemp() Temp {
	prefs := []struct{ chip, label string }{
		{"coretemp", "Package id 0"},
		{"k10temp", "Tdie"},
		{"zenpower", "Tdie"},
		{"k10temp", "Tctl"},
		{"zenpower", "Tctl"},
		{"cpu_thermal", ""},
		{"soc_thermal", ""},
		{"acpitz", ""},
	}
	for _, p := range prefs {
		for _, sn := range s.Sensors {
			if sn.Chip == p.chip && !sn.Fan() && (p.label == "" || sn.Label == p.label) {
				return Temp{Name: "CPU", C: sn.Value, Limit: sn.Limit(95)}
			}
		}
	}
	return Temp{}
}

// GPUTemp is the hottest GPU: NVIDIA from nvidia-smi, AMD and nouveau from
// hwmon. NVIDIA doesn't report a limit, and most of its cards slow down in
// the high 80s, so 90°C counts as hot.
func (s HostSample) GPUTemp() Temp {
	var t Temp
	for _, g := range s.GPUs {
		if !t.OK() || g.Temp > t.C {
			t = Temp{Name: "GPU", C: g.Temp, Limit: 90}
		}
	}
	for _, sn := range s.Sensors {
		if sn.Kind() == SensorGPU && (!t.OK() || sn.Value > t.C) {
			t = Temp{Name: "GPU", C: sn.Value, Limit: sn.Limit(90)}
		}
	}
	return t
}

// DriveTemp is the hottest NVMe or SATA drive.
func (s HostSample) DriveTemp() Temp {
	var t Temp
	for _, sn := range s.Sensors {
		// An NVMe drive's Composite reading stands for the drive; its
		// other sensors are parts of it.
		if sn.Kind() != SensorDrive || sn.Chip == "nvme" && sn.Label != "Composite" && sn.Label != "" || t.OK() && sn.Value <= t.C {
			continue
		}
		name := "NVMe"
		if sn.Chip == "drivetemp" {
			name = "Disk"
		}
		t = Temp{Name: name, C: sn.Value, Limit: sn.Limit(70)}
	}
	return t
}

// BoardTemp is the motherboard's first temperature sensor.
func (s HostSample) BoardTemp() Temp {
	for _, sn := range s.Sensors {
		if sn.Kind() == SensorBoard && plausible(sn.Value) {
			return Temp{Name: "Board", C: sn.Value, Limit: sn.Limit(70)}
		}
	}
	return Temp{}
}

// Fans returns the fans that are spinning.
func (s HostSample) Fans() []Sensor {
	var out []Sensor
	for _, sn := range s.Sensors {
		if sn.Fan() && sn.Value > 0 {
			out = append(out, sn)
		}
	}
	return out
}

// Limit is where a reading turns hot: the chip's max, else its critical
// value, else fallback.
func (sn Sensor) Limit(fallback float64) float64 {
	switch {
	case sn.Max > 0:
		return sn.Max
	case sn.Crit > 0:
		return sn.Crit
	}
	return fallback
}

// plausible rules out the readings of unconnected board inputs, which show
// as 0, negative values or 127°C and up.
func plausible(c float64) bool { return c > 0 && c < 127 }

// Plausible reports whether a temperature reading looks real.
func (sn Sensor) Plausible() bool { return sn.Fan() || plausible(sn.Value) }
