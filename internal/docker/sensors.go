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

// sensorScript prints every hwmon temperature and fan, then any NVIDIA GPU.
// It uses only shell builtins apart from nvidia-smi, which runs only where
// it is installed. Older drivers keep their files under device/.
const sensorScript = `echo @sensors
for d in ${DPAD_SYSFS:-/sys}/class/hwmon/*; do
{ read -r n < "$d/name"; } 2>/dev/null || continue
for f in "$d"/temp*_input "$d"/fan*_input "$d"/device/temp*_input; do
[ -r "$f" ] || continue
{ read -r v < "$f"; } 2>/dev/null || continue
b=${f%_input}; l=; m=; c=
[ -r "${b}_label" ] && read -r l < "${b}_label"
[ -r "${b}_max" ] && { read -r m < "${b}_max"; } 2>/dev/null
[ -r "${b}_crit" ] && { read -r c < "${b}_crit"; } 2>/dev/null
p "hw|$n|${b##*/}|$v|$m|$c|$l"
done
done
if command -v nvidia-smi >/dev/null 2>&1; then
nvidia-smi --query-gpu=name,temperature.gpu,utilization.gpu,memory.used,memory.total --format=csv,noheader,nounits 2>/dev/null | while read -r l; do p "nv|$l"; done
fi
`

// parseSensorLine reads one line of sensorScript output into s.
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
			sn.Max = milli(f[3])
			sn.Crit = milli(f[4])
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

func milli(s string) float64 {
	n, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || n <= 0 {
		return 0
	}
	return n / 1000
}

// Temp is a named temperature for the host panel.
type Temp struct {
	Name     string // CPU, GPU, NVMe, Disk, Board
	C, Limit float64
	ok       bool
}

// OK reports whether the reading exists.
func (t Temp) OK() bool { return t.ok }

// CPUTemp picks the reading that best stands for the CPU package: Intel's
// package sensor, AMD's Tdie (the real die temperature) before Tctl (a fan
// control value), then single-board and ACPI zones.
func (s HostSample) CPUTemp() Temp {
	prefs := []struct{ chip, label string }{
		{"coretemp", "Package id 0"},
		{"k10temp", "Tdie"},
		{"zenpower", "Tdie"},
		{"k10temp", "Tctl"},
		{"cpu_thermal", ""},
		{"soc_thermal", ""},
		{"coretemp", ""},
		{"acpitz", ""},
	}
	for _, p := range prefs {
		for _, sn := range s.Sensors {
			if sn.Chip == p.chip && !sn.Fan() && (p.label == "" || sn.Label == p.label) {
				return Temp{Name: "CPU", C: sn.Value, Limit: limit(sn, 100), ok: true}
			}
		}
	}
	return Temp{}
}

// GPUTemp is the hottest GPU: NVIDIA from nvidia-smi, AMD's edge sensor.
func (s HostSample) GPUTemp() Temp {
	var t Temp
	for _, g := range s.GPUs {
		if !t.ok || g.Temp > t.C {
			t = Temp{Name: "GPU", C: g.Temp, Limit: 90, ok: true}
		}
	}
	for _, sn := range s.Sensors {
		if (sn.Chip == "amdgpu" && sn.Label == "edge" || sn.Chip == "nouveau") && (!t.ok || sn.Value > t.C) {
			t = Temp{Name: "GPU", C: sn.Value, Limit: limit(sn, 90), ok: true}
		}
	}
	return t
}

// DriveTemp is the hottest NVMe or SATA drive.
func (s HostSample) DriveTemp() Temp {
	var t Temp
	for _, sn := range s.Sensors {
		name := ""
		switch {
		case sn.Chip == "nvme" && (sn.Label == "Composite" || sn.Label == ""):
			name = "NVMe"
		case sn.Chip == "drivetemp":
			name = "Disk"
		}
		if name != "" && !sn.Fan() && (!t.ok || sn.Value > t.C) {
			t = Temp{Name: name, C: sn.Value, Limit: limit(sn, 70), ok: true}
		}
	}
	return t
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

// limit is where a reading turns hot: the chip's max, else its critical
// value, else fallback.
func limit(sn Sensor, fallback float64) float64 {
	switch {
	case sn.Max > 0 && sn.Max < 150:
		return sn.Max
	case sn.Crit > 0 && sn.Crit < 150:
		return sn.Crit
	}
	return fallback
}
