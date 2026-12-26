package applet

import (
	"bytes"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/vfs"
)

// FileCounters is the part Counters over the files of /proc and /sys of
// Linux. The system part on Linux is a FileCounters on the file system of
// the operating system. A test fills a file system in memory instead.
type FileCounters struct {
	// FS holds the folders /proc and /sys.
	FS vfs.Namespace
	// Net lists the network interfaces. When it is nil, Nets fails.
	Net NetConfig
}

// maxSysFile is the most bytes that hail reads of a file of /sys, and
// maxCounterFile of a table of /proc.
const (
	maxSysFile     = 4096
	maxCounterFile = 4 << 20
	// maxSensors bounds the sensors of one chip, and the processors.
	maxSensors = 1 << 10
)

// text returns the first line of the file p of /sys, or "".
func (c *FileCounters) text(p string) string {
	b, err := readLimit(c.FS, p, maxSysFile)
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(b), "\n")
	return strings.TrimSpace(line)
}

// number returns the number in the file p of /sys.
func (c *FileCounters) number(p string) (float64, bool) {
	v, err := strconv.ParseFloat(c.text(p), 64)
	return v, err == nil
}

// names returns the names in the folder p.
func (c *FileCounters) names(p string) []string {
	fsys, name, err := c.FS.Resolve(p)
	if err != nil {
		return nil
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		return nil
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names
}

// Disks reads /proc/diskstats.
func (c *FileCounters) Disks() ([]DiskCounter, error) {
	b, err := readLimit(c.FS, "/proc/diskstats", maxCounterFile)
	if err != nil {
		return nil, err
	}
	return parseDiskstats(b), nil
}

// parseDiskstats reads the lines of /proc/diskstats, which count sectors of
// 512 bytes and milliseconds.
func parseDiskstats(b []byte) []DiskCounter {
	const sector = 512
	var disks []DiskCounter
	for line := range bytes.Lines(b) {
		f := strings.Fields(string(line))
		if len(f) < 13 {
			continue
		}
		n := func(i int) uint64 {
			v, _ := strconv.ParseUint(f[i], 10, 64)
			return v
		}
		disks = append(disks, DiskCounter{Name: f[2], ReadBytes: n(5) * sector, WriteBytes: n(9) * sector,
			BusyTime: time.Duration(n(12)) * time.Millisecond, Has: DiskBusy})
	}
	return disks
}

// Nets returns the counters of the interfaces of c.Net.
func (c *FileCounters) Nets() ([]NetCounter, error) {
	if c.Net == nil {
		return nil, unsupported
	}
	return netCounters(c.Net)
}

// Machine reads /proc/cpuinfo and the folders of /sys that hold the speed,
// the temperatures and the battery.
func (c *FileCounters) Machine() (Machine, error) {
	var m Machine
	b, err := readLimit(c.FS, "/proc/cpuinfo", maxCounterFile)
	if err != nil {
		return m, err
	}
	m.CPU, m.MHz = parseCPUInfo(b)
	if mhz := c.speeds(); len(mhz) > 0 {
		m.MHz = mhz
	}
	m.Temps = c.temperatures()
	m.Battery = c.battery()
	return m, nil
}

// parseCPUInfo returns the name of the processors in /proc/cpuinfo, and the
// speed of each where the file gives it.
func parseCPUInfo(b []byte) (name string, mhz []float64) {
	for line := range bytes.Lines(b) {
		if line[0] != 'm' && line[0] != 'c' && line[0] != 'H' && line[0] != 'M' {
			// The other lines are most of the file.
			continue
		}
		k, v, ok := strings.Cut(string(line), ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch k {
		case "model name", "cpu model":
			if name == "" {
				name = v
			}
		case "Hardware", "Model", "cpu":
			// ARM and other machines name the board or the kind here.
			if name == "" {
				name = v
			}
		case "cpu MHz":
			if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 && len(mhz) < maxSensors {
				mhz = append(mhz, f)
			}
		}
	}
	return name, mhz
}

// speeds returns the speeds that the drivers of the processors give, in MHz.
func (c *FileCounters) speeds() []float64 {
	const dir = "/sys/devices/system/cpu/cpufreq"
	var mhz []float64
	for _, n := range c.names(dir) {
		if len(mhz) == maxSensors {
			break
		}
		if !strings.HasPrefix(n, "policy") {
			continue
		}
		if khz, ok := c.number(path.Join(dir, n, "scaling_cur_freq")); ok && khz > 0 {
			mhz = append(mhz, khz/1000)
		}
	}
	return mhz
}

// chips holds the drivers of hwmon that give the temperature of a
// processor.
var chips = map[string]bool{
	"coretemp": true, "k8temp": true, "k10temp": true, "zenpower": true, "cpu_thermal": true,
	"soc_thermal": true, "cputemp": true, "scpi_sensors": true, "cpu": true,
}

// temperatures returns the temperatures of the processors from hwmon, or
// those of the thermal zones when hwmon has none.
func (c *FileCounters) temperatures() []Temperature {
	const hwmon, thermal = "/sys/class/hwmon", "/sys/class/thermal"
	var temps []Temperature
	for _, n := range c.names(hwmon) {
		dir := path.Join(hwmon, n)
		chip := c.text(path.Join(dir, "name"))
		if !chips[chip] {
			continue
		}
		for _, f := range c.names(dir) {
			id, ok := strings.CutSuffix(f, "_input")
			if !ok || !strings.HasPrefix(id, "temp") || len(temps) == maxSensors {
				continue
			}
			v, ok := c.number(path.Join(dir, f))
			if !ok {
				continue
			}
			label := c.text(path.Join(dir, id+"_label"))
			if label == "" {
				label = id
			}
			t := Temperature{Sensor: chip + "/" + label, Core: -1, Celsius: v / 1000}
			if s, ok := strings.CutPrefix(label, "Core "); ok {
				if core, err := strconv.Atoi(s); err == nil && core >= 0 {
					t.Core = core
				}
			}
			if v, ok := c.number(path.Join(dir, id+"_crit")); ok && v > 0 {
				t.Critical = v / 1000
			}
			temps = append(temps, t)
		}
	}
	if len(temps) > 0 {
		return temps
	}
	for _, n := range c.names(thermal) {
		if !strings.HasPrefix(n, "thermal_zone") || len(temps) == maxSensors {
			continue
		}
		if v, ok := c.number(path.Join(thermal, n, "temp")); ok {
			kind := c.text(path.Join(thermal, n, "type"))
			temps = append(temps, Temperature{Sensor: "thermal/" + kind, Core: -1, Celsius: v / 1000})
		}
	}
	return temps
}

// battery returns the first battery of the machine.
func (c *FileCounters) battery() *Battery {
	const dir = "/sys/class/power_supply"
	for _, n := range c.names(dir) {
		p := path.Join(dir, n)
		if c.text(p+"/type") != "Battery" || c.text(p+"/scope") == "Device" {
			// The battery of a mouse is a device of its own.
			continue
		}
		b := &Battery{Name: n}
		switch c.text(p + "/status") {
		case "Charging":
			b.State = BatteryCharging
		case "Discharging":
			b.State = BatteryDischarging
		case "Full", "Not charging":
			b.State = BatteryFull
		}
		// The charge comes in microwatt hours, or in microampere hours.
		now, ok := c.number(p + "/energy_now")
		full, _ := c.number(p + "/energy_full")
		rate, _ := c.number(p + "/power_now")
		volts, _ := c.number(p + "/voltage_now")
		b.Watts = max(rate, -rate) / 1e6
		if !ok {
			now, _ = c.number(p + "/charge_now")
			full, _ = c.number(p + "/charge_full")
			rate, _ = c.number(p + "/current_now")
			b.Watts = max(rate, -rate) * volts / 1e12
		}
		rate = max(rate, -rate)
		if v, ok := c.number(p + "/capacity"); ok {
			b.Percent = v
		} else if full > 0 {
			b.Percent = now * 100 / full
		} else {
			continue
		}
		b.Percent = min(max(b.Percent, 0), 100)
		left := now
		if b.State == BatteryCharging {
			left = full - now
		}
		if rate > 0 && left > 0 && b.State != BatteryFull {
			b.Seconds = int64(min(left/rate*3600, 1e7))
		}
		return b
	}
	return nil
}
