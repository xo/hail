package applet

import "fmt"

// Disks reads the table hw.diskstats.
func (systemCounters) Disks() ([]DiskCounter, error) {
	const hw, diskstats = 6, 9 // CTL_HW, HW_DISKSTATS
	if !wide {
		return nil, fmt.Errorf("counters of the disks: %w", unsupported)
	}
	b, err := getParam([]int32{hw, diskstats}, nil)
	if err != nil {
		return nil, fmt.Errorf("sysctl hw.diskstats: %w", err)
	}
	return decodeDiskstats(b)
}

// Machine returns the name and the speed of the processors.
func (systemCounters) Machine() (Machine, error) {
	return Machine{CPU: sysctlText("hw.model"), MHz: oneSpeed(float64(sysctlNumber("hw.cpuspeed")))}, nil
}
