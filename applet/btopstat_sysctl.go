//go:build darwin || freebsd || netbsd || openbsd

package applet

import (
	"math/bits"

	"golang.org/x/sys/unix"
)

// systemCounters is the part Counters of macOS and of the BSD systems.
// Machine is in the file of each system.
type systemCounters struct{}

// hostCounters returns the part Counters of the system.
func hostCounters() Counters {
	return systemCounters{}
}

// Nets returns the counters that the routing socket gives.
func (systemCounters) Nets() ([]NetCounter, error) {
	return netCounters(systemNetConfig{})
}

// sysctlText returns the string name, or "" when the system does not have
// it.
func sysctlText(name string) string {
	s, err := unix.Sysctl(name)
	if err != nil {
		return ""
	}
	return s
}

// oneSpeed returns the speed mhz as the speed of all processors, or nothing
// for 0.
func oneSpeed(mhz float64) []float64 {
	if mhz <= 0 {
		return nil
	}
	return []float64{mhz}
}

// wide says that the pointers of the system have 64 bits, as the offsets of
// btopstat_decode.go need.
const wide = bits.UintSize == 64

// Disks returns the counters that iostat shows. macOS gives none.
func (systemCounters) Disks() ([]DiskCounter, error) {
	return hostDiskIO{}.DiskCounters()
}
