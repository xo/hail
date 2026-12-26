package applet

import (
	"errors"
	"net/netip"
	"path"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/vfs"
)

// btopMem returns a file system in memory with the files files.
func btopMem(t *testing.T, files map[string]string) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	for name, data := range files {
		dir := ""
		for _, d := range strings.Split(path.Dir(name), "/") {
			dir = path.Join(dir, d)
			_ = mem.Mkdir(dir, 0o755)
		}
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	return mem
}

// dumpConfig is a NetConfig that lists fixed links and addresses.
type dumpConfig struct {
	NetConfig
	links, addrs *NetObjects
}

func (d dumpConfig) Dump(kind NetKind, _ int) (*NetObjects, error) {
	if kind == NetLinks {
		return d.links, nil
	}
	return d.addrs, nil
}

// TestFileCounters reads the files of Linux.
func TestFileCounters(t *testing.T) {
	c := &FileCounters{
		FS: btopMem(t, map[string]string{
			"proc/diskstats": "   8       0 sda 10 0 200 5 20 0 400 6 0 70 11 0 0 0 0 0 0\n 254 0 dm-0 1 0 8 0 0 0 0 0 0 3 3\nshort line\n",
			"proc/cpuinfo": "processor\t: 0\nmodel\t\t: 1\nmodel name\t: Test CPU @ 2.00GHz\ncpu MHz\t\t: 1000.500\n\n" +
				"processor\t: 1\nmodel name\t: Test CPU @ 2.00GHz\ncpu MHz\t\t: 2000.000\n",
			"sys/class/hwmon/hwmon0/name":            "nvme\n",
			"sys/class/hwmon/hwmon0/temp1_input":     "30000\n",
			"sys/class/hwmon/hwmon1/name":            "coretemp\n",
			"sys/class/hwmon/hwmon1/temp1_input":     "50500\n",
			"sys/class/hwmon/hwmon1/temp1_label":     "Package id 0\n",
			"sys/class/hwmon/hwmon1/temp1_crit":      "100000\n",
			"sys/class/hwmon/hwmon1/temp2_input":     "49000\n",
			"sys/class/hwmon/hwmon1/temp2_label":     "Core 0\n",
			"sys/class/power_supply/AC/type":         "Mains\n",
			"sys/class/power_supply/BAT0/type":       "Battery\n",
			"sys/class/power_supply/BAT0/status":     "Discharging\n",
			"sys/class/power_supply/BAT0/capacity":   "40\n",
			"sys/class/power_supply/BAT0/energy_now": "20000000\n",
			"sys/class/power_supply/BAT0/power_now":  "10000000\n",
		}),
		Net: dumpConfig{
			links: &NetObjects{Links: []Link{
				{Index: 1, Name: "lo", Flags: 0x49, Stats: &LinkStats{RxBytes: 5, TxBytes: 5}},
				{Index: 2, Name: "eth0", Flags: 0x1043, Stats: &LinkStats{RxBytes: 7, TxBytes: 9}},
				{Index: 3, Name: "eth1", Flags: 0x1003},
			}},
			addrs: &NetObjects{Addrs: []Addr{
				{Index: 2, Local: netip.MustParseAddr("fe80::1")}, {Index: 2, Local: netip.MustParseAddr("2001:db8::1")},
				{Index: 2, Local: netip.MustParseAddr("192.0.2.1")},
			}},
		},
	}
	disks, err := c.Disks()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "Disks", disks, []DiskCounter{{Name: "sda", Read: 200 * 512, Written: 400 * 512, Busy: 70e6}, {Name: "dm-0", Read: 8 * 512, Busy: 3e6}})
	nets, err := c.Nets()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "Nets", nets, []NetCounter{
		{Name: "lo", Up: true, Loopback: true, Received: 5, Sent: 5},
		{Name: "eth0", Up: true, Received: 7, Sent: 9, Addrs: []netip.Addr{netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("fe80::1")}},
		{Name: "eth1"},
	})
	m, err := c.Machine()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "Machine", m, Machine{
		CPU: "Test CPU @ 2.00GHz", MHz: []float64{1000.5, 2000},
		Temps:   []Temperature{{Sensor: "coretemp/Package id 0", Core: -1, Celsius: 50.5, Critical: 100}, {Sensor: "coretemp/Core 0", Core: 0, Celsius: 49}},
		Battery: &Battery{Name: "BAT0", State: BatteryDischarging, Percent: 40, Seconds: 7200, Watts: 10},
	})
}

// TestFileCountersZone reads the temperature of a thermal zone, the speed of
// the drivers and a battery that counts in amperes.
func TestFileCountersZone(t *testing.T) {
	c := &FileCounters{FS: btopMem(t, map[string]string{
		"proc/cpuinfo": "Hardware\t: Board\n",
		"sys/devices/system/cpu/cpufreq/policy0/scaling_cur_freq": "1800000\n",
		"sys/class/thermal/thermal_zone0/temp":                    "41000\n",
		"sys/class/thermal/thermal_zone0/type":                    "cpu-thermal\n",
		"sys/class/power_supply/BAT1/type":                        "Battery\n",
		"sys/class/power_supply/BAT1/status":                      "Charging\n",
		"sys/class/power_supply/BAT1/charge_now":                  "1000000\n",
		"sys/class/power_supply/BAT1/charge_full":                 "4000000\n",
		"sys/class/power_supply/BAT1/current_now":                 "1000000\n",
		"sys/class/power_supply/BAT1/voltage_now":                 "12000000\n",
	})}
	m, err := c.Machine()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "Machine", m, Machine{
		CPU: "Board", MHz: []float64{1800}, Temps: []Temperature{{Sensor: "thermal/cpu-thermal", Core: -1, Celsius: 41}},
		Battery: &Battery{Name: "BAT1", State: BatteryCharging, Percent: 25, Seconds: 10800, Watts: 12},
	})
	if _, err := c.Nets(); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Nets without a NetConfig: %v", err)
	}
	if _, err := c.Disks(); err == nil {
		t.Error("Disks without /proc/diskstats: no error")
	}
}

// TestDecodeDiskCounters decodes the tables of the BSD systems, with the
// offsets of their headers.
func TestDecodeDiskCounters(t *testing.T) {
	dev := func(name string, unit, kind uint32) sample {
		s := make(sample, 288)
		return s.text(44, name).u32(60, unit).u64(72, 1000).u64(80, 2000).u64(192, 3).u64(200, 1<<63).u32(260, kind)
	}
	b := append(make(sample, 8), dev("ada", 0, 0x20)...)
	b = append(b, dev("pass", 1, 0x120)...)
	b = append(b, dev("cd", 0, 0x35)...)
	b = append(b, dev("sa", 0, 0x11)...)
	got, err := decodeDevstat(b)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "decodeDevstat", got, []DiskCounter{{"ada0", 1000, 2000, 3.5e9}, {"cd0", 1000, 2000, 3.5e9}})

	n := make(sample, 256)
	n.text(0, "wd0").u32(64, 4).u32(68, 500000).u64(80, 10).u64(96, 20)
	n[128:].text(0, "nfs0").u32(20, 2)
	got, err = decodeIOStats(n)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "decodeIOStats", got, []DiskCounter{{"wd0", 10, 20, 4.5e9}})

	got, err = decodeDiskstats(make(sample, 112).text(0, "sd0").u64(48, 30).u64(56, 40).u64(96, 5).u64(104, 250000))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "decodeDiskstats", got, []DiskCounter{{"sd0", 30, 40, 5.25e9}})

	for name, f := range map[string]func([]byte) ([]DiskCounter, error){"decodeDevstat": decodeDevstat, "decodeIOStats": decodeIOStats, "decodeDiskstats": decodeDiskstats} {
		if _, err := f(make([]byte, 77)); !errors.Is(err, errLayout) {
			t.Errorf("%s of 77 bytes: %v", name, err)
		}
	}
}

// TestDecodeWindowsCounters decodes the structures of Windows.
func TestDecodeWindowsCounters(t *testing.T) {
	d, ok := decodeDiskPerformance("C:", make(sample, 88).u64(0, 11).u64(8, 22).u64(32, 700).u64(56, 1000))
	equal(t, "decodeDiskPerformance", d, DiskCounter{"C:", 11, 22, 300 * 100})
	if !ok {
		t.Error("decodeDiskPerformance: not ok")
	}
	if _, ok := decodeDiskPerformance("C:", make([]byte, 40)); ok {
		t.Error("decodeDiskPerformance of 40 bytes: ok")
	}
	status := func(online, flags, percent byte, seconds uint32) sample {
		s := make(sample, 12)
		s[0], s[1], s[2] = online, flags, percent
		return s.u32(4, seconds)
	}
	equal(t, "no battery", decodePowerStatus(status(1, 128, 255, 1<<32-1)), (*Battery)(nil))
	equal(t, "short", decodePowerStatus(make([]byte, 5)), (*Battery)(nil))
	equal(t, "discharging", decodePowerStatus(status(0, 0, 55, 3600)), &Battery{Name: "BAT0", State: BatteryDischarging, Percent: 55, Seconds: 3600})
	equal(t, "charging", decodePowerStatus(status(1, 8, 70, 1<<32-1)), &Battery{Name: "BAT0", State: BatteryCharging, Percent: 70})
	equal(t, "full", decodePowerStatus(status(1, 1, 100, 1<<32-1)), &Battery{Name: "BAT0", State: BatteryFull, Percent: 100})
}

// TestDecodeCoreLoads decodes the times of two processors of macOS.
func TestDecodeCoreLoads(t *testing.T) {
	b := make(sample, 32).u32(0, 1).u32(4, 2).u32(8, 3).u32(12, 4).u32(16, 5).u32(20, 6).u32(24, 7).u32(28, 8)
	equal(t, "decodeCoreLoads", decodeCoreLoads(b), []cpuTimes{decodeCPULoad(b[:16]), decodeCPULoad(b[16:])})
}

// TestHostCounters reads the counters of the system that runs the test. A
// system that lacks a part says so.
func TestHostCounters(t *testing.T) {
	switch runtime.GOOS {
	case "js", "wasip1", "dragonfly":
		t.Skip("hail reads no counters here")
	}
	c := SystemHost().Counters
	disks, err := c.Disks()
	switch {
	case errors.Is(err, errors.ErrUnsupported) && runtime.GOOS == "darwin":
	case err != nil:
		t.Errorf("Disks: %v", err)
	}
	for _, d := range disks {
		if d.Name == "" || strings.ContainsFunc(d.Name, func(r rune) bool { return r < ' ' }) {
			t.Errorf("Disks: a disk with the name %q", d.Name)
		}
		// A year of work is more than the test systems have.
		if d.Busy > uint64(10*365*24*time.Hour) {
			t.Errorf("Disks: %s was busy for %v", d.Name, time.Duration(d.Busy))
		}
	}
	nets, err := c.Nets()
	if err != nil {
		t.Errorf("Nets: %v", err)
	}
	loop := false
	for _, n := range nets {
		loop = loop || n.Loopback
	}
	if !loop {
		t.Errorf("Nets: no loopback in %+v", nets)
	}
	m, err := c.Machine()
	if err != nil {
		t.Errorf("Machine: %v", err)
	}
	for _, f := range m.MHz {
		if f < 1 || f > 20000 {
			t.Errorf("Machine: a speed of %v MHz", f)
		}
	}
	for _, x := range m.Temps {
		if x.Celsius < -50 || x.Celsius > 200 {
			t.Errorf("Machine: a temperature of %v", x)
		}
	}
	t.Logf("disks %+v", disks)
	t.Logf("nets %+v", nets)
	t.Logf("machine %+v, battery %+v", m, m.Battery)
}

// TestHostCores checks that the system gives the times of each processor.
func TestHostCores(t *testing.T) {
	switch runtime.GOOS {
	case "js", "wasip1", "dragonfly":
		t.Skip("hail reads no processors here")
	}
	b, err := SystemHost().Procs.ReadFile(0, "stat")
	if err != nil {
		t.Fatal(err)
	}
	n := strings.Count("\n"+string(b), "\ncpu") - 1
	if n < 1 || n > 1<<12 {
		t.Errorf("stat has %d processors:\n%s", n, b)
	}
}
