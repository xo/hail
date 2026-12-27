// Package winprio turns a nice value into a priority class of Windows, and
// back. It builds on every system, so that its tests run on Linux.
package winprio

// class is a priority class of Windows: its number, its base priority, and
// the nice value that hail gives it.
type class struct {
	number   uint32
	priority int
	nice     int
}

// classes returns the priority classes, from the highest to the lowest.
func classes() []class {
	return []class{
		{0x100, 24, -20}, // REALTIME_PRIORITY_CLASS
		{0x80, 13, -15},  // HIGH_PRIORITY_CLASS
		{0x8000, 10, -5}, // ABOVE_NORMAL_PRIORITY_CLASS
		{0x20, 8, 0},     // NORMAL_PRIORITY_CLASS
		{0x4000, 6, 10},  // BELOW_NORMAL_PRIORITY_CLASS
		{0x40, 4, 19},    // IDLE_PRIORITY_CLASS
	}
}

// OfBase returns the nice value for the base priority of a process.
func OfBase(priority int) int {
	for _, c := range classes() {
		if priority >= c.priority {
			return c.nice
		}
	}
	return 19
}

// OfClass returns the nice value of the priority class number.
func OfClass(number uint32) int {
	for _, c := range classes() {
		if c.number == number {
			return c.nice
		}
	}
	return 0
}

// Class returns the priority class for the nice value nice. Only 0 gives the
// normal class. No value gives the class of real time, because a program with
// it can stop the rest of the system.
func Class(nice int) uint32 {
	switch {
	case nice < -10:
		return 0x80
	case nice < 0:
		return 0x8000
	case nice == 0:
		return 0x20
	case nice < 15:
		return 0x4000
	}
	return 0x40
}
