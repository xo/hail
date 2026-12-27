//go:build unix && !wasip2

package interp

// This file names the signals of a Unix system, from the tables of
// golang.org/x/sys/unix, for trap and kill.

import (
	"strconv"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

// signalTable returns the signals of the system, in the order of their
// numbers, as kill -l lists them. Linux and NetBSD add the real-time
// signals, which bash names from SIGRTMIN and SIGRTMAX. The signals below
// them are those up to 31, or up to the first real-time signal, such as
// SIGPWR, 32, of NetBSD. The table is made once, because the shell reads it for
// each program and each applet that it starts. No caller changes it.
var signalTable = sync.OnceValue(makeSignalTable)

// makeSignalTable makes the table of signalTable.
func makeSignalTable() []signalEntry {
	var table []signalEntry
	rtMin, rtMax := realtimeSignals()
	last := 31
	if rtMin > 0 {
		last = rtMin - 1
	}
	for n := 1; n <= last; n++ {
		name := unix.SignalName(syscall.Signal(n))
		if n == int(syscall.SIGABRT) {
			// NetBSD names 6 SIGIOT, and bash there names it SIGABRT.
			name = "SIGABRT"
		}
		if name != "" {
			table = append(table, signalEntry{num: n, name: name})
		}
	}
	if rtMin > 0 {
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
