//go:build unix && !wasip2

package signame

import (
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// maxSignal is the largest number of a signal that Parse takes.
const maxSignal = 64

// nameOf returns the name of the signal sig without SIG, or "".
func nameOf(sig syscall.Signal) string {
	if int(sig) > 31 {
		return ""
	}
	name := strings.TrimPrefix(unix.SignalName(sig), "SIG")
	switch name {
	case "IOT":
		return "ABRT"
	case "POLL":
		return "IO"
	}
	return name
}

// realtime reads RTMIN, RTMIN+N, RTMAX and RTMAX-N, on a system that has
// real-time signals.
func realtime(name string) (syscall.Signal, bool) {
	lo, hi := rtRange()
	if lo == 0 {
		return 0, false
	}
	base, sign, off := name, 1, 0
	if i := strings.IndexAny(name, "+-"); i >= 0 {
		n, err := strconv.Atoi(name[i+1:])
		if err != nil {
			return 0, false
		}
		base, off = name[:i], n
		if name[i] == '-' {
			sign = -1
		}
	}
	var n int
	switch {
	case base == "RTMIN" && sign > 0:
		n = lo + off
	case base == "RTMAX" && (sign < 0 || off == 0):
		n = hi - off
	default:
		return 0, false
	}
	if n < lo || n > hi {
		return 0, false
	}
	return syscall.Signal(n), true
}
