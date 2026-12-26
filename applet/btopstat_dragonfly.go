package applet

import "fmt"

// systemCounters is the part Counters of DragonFly BSD.
type systemCounters struct{}

// hostCounters returns the part Counters of the system.
func hostCounters() Counters {
	return systemCounters{}
}

// Disks fails. No test of hail runs on DragonFly BSD.
func (systemCounters) Disks() ([]DiskCounter, error) {
	return nil, fmt.Errorf("counters of the disks: %w", unsupported)
}

// Nets returns the counters that the routing socket gives.
func (systemCounters) Nets() ([]NetCounter, error) {
	return netCounters(systemNetConfig{})
}

// Machine fails.
func (systemCounters) Machine() (Machine, error) {
	return Machine{}, fmt.Errorf("the processors: %w", unsupported)
}
