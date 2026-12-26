package applet

// This file turns the structures that the calls of a system return into
// the counters of btopstat.go. Like procdecode.go, it holds tables of
// offsets, which are those of a system with pointers of 64 bits.

// decodePowerStatus returns the battery in b, a SYSTEM_POWER_STATUS of
// Windows, or nil when there is none.
func decodePowerStatus(b []byte) *Battery {
	const (
		online, flags, percent, seconds = 0, 1, 2, 4
		charging, none, unknown         = 8, 128, 255
	)
	r := record(b)
	if len(b) < 12 || r.u8(flags)&none != 0 || r.u8(percent) > 100 {
		// The flags of an unknown state have the bit of no battery too.
		return nil
	}
	bat := &Battery{Name: "BAT0", Percent: float64(r.u8(percent))}
	switch {
	case r.u8(flags)&charging != 0:
		bat.State = BatteryCharging
	case r.u8(online) == 0:
		bat.State = BatteryDischarging
		if s := r.u32(seconds); s != 1<<32-1 {
			bat.Seconds = int64(s)
		}
	case r.u8(online) != unknown:
		bat.State = BatteryFull
	}
	return bat
}

// macCoreSize is the size of struct processor_cpu_load_info of macOS, which
// has the fields of struct host_cpu_load_info.
const macCoreSize = macCPUSize

// decodeCoreLoads returns the times of each processor in b, an array of
// struct processor_cpu_load_info.
func decodeCoreLoads(b []byte) []cpuTimes {
	var cpus []cpuTimes
	for ; len(b) >= macCoreSize; b = b[macCoreSize:] {
		cpus = append(cpus, decodeCPULoad(b[:macCoreSize]))
	}
	return cpus
}

// kelvinTenths returns the degrees Celsius of n tenths of a kelvin, as
// FreeBSD gives a temperature.
func kelvinTenths(n int32) float64 {
	return float64(n)/10 - 273.15
}
