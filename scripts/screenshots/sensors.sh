#!/bin/sh
# Writes a stand-in hwmon tree and nvidia-smi under DIR, so the host panel's
# Temp row and the System screen's sensors show in the screenshots on
# machines without sensors, such as cloud VMs. The layout follows the
# kernel's coretemp, nvme, nct6775 and drivetemp drivers: an Intel desktop
# with an NVMe drive, a SATA disk and an NVIDIA card.
#
# usage: sensors.sh DIR   (then build dp with sysfsRoot=DIR/sys, PATH=DIR/bin)
set -eu
dir=$1
hw=$dir/sys/class/hwmon
rm -rf "$dir"
mkdir -p "$dir/bin"

# chip DIR NAME
chip() { mkdir -p "$hw/$1"; echo "$2" > "$hw/$1/name"; }
# temp DIR N MILLIDEGREES [LABEL] [MAX] [CRIT]
temp() {
	echo "$3" > "$hw/$1/temp$2_input"
	[ -z "${4:-}" ] || echo "$4" > "$hw/$1/temp$2_label"
	[ -z "${5:-}" ] || echo "$5" > "$hw/$1/temp$2_max"
	[ -z "${6:-}" ] || echo "$6" > "$hw/$1/temp$2_crit"
}

chip hwmon0 acpitz
temp hwmon0 1 27800 "" "" 119000
chip hwmon1 nvme
temp hwmon1 1 38850 Composite 84850 84850
temp hwmon1 2 38850 "Sensor 1" 65261850
temp hwmon1 3 42850 "Sensor 2" 65261850
chip hwmon2 coretemp
temp hwmon2 1 54000 "Package id 0" 80000 100000
n=0
for c in 49000 51000 53000 48000 50000 52000; do
	temp hwmon2 $((n + 2)) $c "Core $n" 80000 100000
	n=$((n + 1))
done
chip hwmon3 nct6798
temp hwmon3 1 36000 SYSTIN
temp hwmon3 2 41500 CPUTIN
echo 0 > "$hw/hwmon3/fan1_input"
echo 1180 > "$hw/hwmon3/fan2_input"
echo 860 > "$hw/hwmon3/fan3_input"
chip hwmon4 drivetemp
temp hwmon4 1 34000 "" 60000 70000

cat > "$dir/bin/nvidia-smi" <<'SMI'
#!/bin/sh
echo 'NVIDIA GeForce RTX 3060, 41, 7, 1184, 12288'
SMI
chmod +x "$dir/bin/nvidia-smi"
