package applet

import (
	"fmt"
	"strconv"

	"golang.org/x/sys/unix"
)

// Disks reads the table kern.devstat.all.
func (systemCounters) Disks() ([]DiskCounter, error) {
	if !wide {
		return nil, fmt.Errorf("counters of the disks: %w", unsupported)
	}
	b, err := sysctlTable("kern.devstat.all")
	if err != nil {
		return nil, err
	}
	return decodeDevstat(b)
}

// Machine returns the name and the speed of the processors, the
// temperatures that the driver coretemp or amdtemp gives, and the battery
// of ACPI.
func (systemCounters) Machine() (Machine, error) {
	m := Machine{CPU: sysctlText("hw.model")}
	m.MHz = oneSpeed(float64(sysctlNumber("dev.cpu.0.freq")))
	if len(m.MHz) == 0 {
		m.MHz = oneSpeed(float64(sysctlNumber("hw.clockrate")))
	}
	for i := range maxCPUs {
		b, err := unix.SysctlRaw("dev.cpu." + strconv.Itoa(i) + ".temperature")
		if err != nil {
			break
		}
		m.Temps = append(m.Temps, Temperature{Sensor: "cpu/" + strconv.Itoa(i), Core: i, Celsius: kelvinTenths(int32(number(b)))})
	}
	if len(m.Temps) == 0 {
		if b, err := unix.SysctlRaw("hw.acpi.thermal.tz0.temperature"); err == nil {
			m.Temps = append(m.Temps, Temperature{Sensor: "acpi/tz0", Core: -1, Celsius: kelvinTenths(int32(number(b)))})
		}
	}
	m.Battery = acpiBattery()
	return m, nil
}

// maxCPUs bounds the processors that Machine asks for.
const maxCPUs = 1 << 10

// acpiBattery returns the battery of ACPI, or nil.
func acpiBattery() *Battery {
	life, err := unix.SysctlUint32("hw.acpi.battery.life")
	if err != nil || life > 100 {
		return nil
	}
	// The bits of hw.acpi.battery.state.
	const discharging, charging, absent = 1, 2, 7
	b := &Battery{Name: "BAT0", Percent: float64(life), State: BatteryFull}
	state, err := unix.SysctlUint32("hw.acpi.battery.state")
	switch {
	case err != nil:
		b.State = BatteryUnknown
	case state == absent:
		return nil
	case state&charging != 0:
		b.State = BatteryCharging
	case state&discharging != 0:
		b.State = BatteryDischarging
		if t, err := unix.SysctlUint32("hw.acpi.battery.time"); err == nil && int32(t) > 0 {
			b.Seconds = int64(t) * 60
		}
	}
	return b
}
