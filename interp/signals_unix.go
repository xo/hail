//go:build unix

package interp

// This file names the signals of a Unix system, from the tables of
// golang.org/x/sys/unix, for trap and kill.

import (
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

// signalTable returns the signals of the system, in the order of their
// numbers, as kill -l lists them. Linux adds the real-time signals, which
// bash names from SIGRTMIN and SIGRTMAX.
func signalTable() []signalEntry {
	var table []signalEntry
	for n := 1; n < 32; n++ {
		if name := unix.SignalName(syscall.Signal(n)); name != "" {
			table = append(table, signalEntry{num: n, name: name})
		}
	}
	if rtMin, rtMax := realtimeSignals(); rtMin > 0 {
		mid := (rtMax - rtMin) / 2
		for n := rtMin; n <= rtMax; n++ {
			var name string
			switch {
			case n == rtMin:
				name = "SIGRTMIN"
			case n == rtMax:
				name = "SIGRTMAX"
			case n-rtMin <= mid:
				name = "SIGRTMIN+" + strconv.Itoa(n-rtMin)
			default:
				name = "SIGRTMAX-" + strconv.Itoa(rtMax-n)
			}
			table = append(table, signalEntry{num: n, name: name})
		}
	}
	return table
}
