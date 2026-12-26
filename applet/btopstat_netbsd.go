package applet

import "fmt"

// Disks reads the table hw.iostats, which takes the size of an entry.
func (systemCounters) Disks() ([]DiskCounter, error) {
	const hw, iostats = 6, 9 // CTL_HW, HW_IOSTATS
	b, err := getParam([]int32{hw, iostats, nbsdIOSize}, nil)
	if err != nil {
		return nil, fmt.Errorf("sysctl hw.iostats: %w", err)
	}
	return decodeIOStats(b)
}

// Machine returns the name and the speed of the processors.
func (systemCounters) Machine() (Machine, error) {
	m := Machine{CPU: sysctlText("machdep.cpu_brand")}
	if m.CPU == "" {
		m.CPU = sysctlText("hw.model")
	}
	m.MHz = oneSpeed(float64(sysctlNumber("machdep.cpu.frequency.current")))
	if len(m.MHz) == 0 {
		m.MHz = oneSpeed(float64(sysctlNumber("machdep.tsc_freq")) / 1e6)
	}
	return m, nil
}
