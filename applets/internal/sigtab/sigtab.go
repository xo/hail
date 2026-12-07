// Package sigtab holds the table of signals that kill of util-linux and the
// programs of procps-ng and psmisc list and read, such as kill -L, pkill
// -SIGNAL and killall -l. The numbers come from the system, through
// applet/signame.
package sigtab

import (
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet/signame"
)

// Entry is one row of the table: a number and a name without SIG.
type Entry struct {
	Num  int
	Name string
}

// Entries returns the signals from 1 to 31 in order of number, with the
// other names of a number after its first name: IOT after ABRT, and on
// Linux CLD after CHLD and POLL after IO. When rt is true, RTMIN and RTMAX
// end the table on a system that has real-time signals.
func Entries(rt bool) []Entry {
	var e []Entry
	for n := 1; n <= 31; n++ {
		name := signame.Name(syscall.Signal(n))
		if name == strconv.Itoa(n) {
			continue
		}
		e = append(e, Entry{n, name})
		switch {
		case name == "ABRT":
			e = append(e, Entry{n, "IOT"})
		case name == "CHLD" && runtime.GOOS == "linux":
			e = append(e, Entry{n, "CLD"})
		case name == "IO" && runtime.GOOS == "linux":
			e = append(e, Entry{n, "POLL"})
		}
	}
	if lo, hi := RTRange(); rt && lo > 0 {
		e = append(e, Entry{lo, "RTMIN"}, Entry{hi, "RTMAX"})
	}
	return e
}

// RTRange returns the first and the last real-time signal, or 0 and 0 on a
// system without them.
func RTRange() (int, int) {
	lo, ok1 := signame.Parse("RTMIN")
	hi, ok2 := signame.Parse("RTMAX")
	if !ok1 || !ok2 {
		return 0, 0
	}
	return int(lo), int(hi)
}

// Max returns the largest number of a signal.
func Max() int {
	if _, hi := RTRange(); hi > 0 {
		return hi
	}
	return 31
}

// Parse reads the signal s: a number in base 10 from 0 to Max, or a name
// with or without SIG in any case, such as TERM, sigterm, RTMIN+2 or RT2.
func Parse(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	if s[0] >= '0' && s[0] <= '9' {
		n, err := strconv.Atoi(s)
		if err != nil || n > Max() {
			return 0, false
		}
		return n, true
	}
	name := strings.ToUpper(s)
	name = strings.TrimPrefix(name, "SIG")
	for _, e := range Entries(false) {
		if e.Name == name {
			return e.Num, true
		}
	}
	lo, hi := RTRange()
	if lo == 0 {
		return 0, false
	}
	if rest, ok := strings.CutPrefix(name, "RT"); ok && rest != "" && rest[0] >= '0' && rest[0] <= '9' {
		n, err := strconv.Atoi(rest)
		if err != nil || lo+n > hi {
			return 0, false
		}
		return lo + n, true
	}
	if sig, ok := signame.Parse(name); ok {
		return int(sig), true
	}
	return 0, false
}

// Name returns the name of the signal n: the first name of a number from
// 1 to 31, RT<N> for a real-time signal, or "" for another number.
func Name(n int) string {
	for _, e := range Entries(false) {
		if e.Num == n {
			return e.Name
		}
	}
	if lo, hi := RTRange(); lo > 0 && n >= lo && n <= hi {
		return "RT" + strconv.Itoa(n-lo)
	}
	return ""
}
