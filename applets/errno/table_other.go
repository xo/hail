//go:build linux || js || wasip1

package errno

// hostTable returns the errors of the system. A WebAssembly build gets those
// of Linux. Its system has other numbers, but no program there prints one,
// and the texts of hail are those of Linux.
func hostTable() []entry { return linuxTable }
