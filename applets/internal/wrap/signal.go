package wrap

// This file reads and writes the names of signals as util-linux does, with
// the numbers of Linux.

import (
	"strconv"
	"strings"
)

// The real-time signals of glibc on Linux.
const (
	sigRTMin = 34
	sigRTMax = 64
)

// signals holds the names of the signals of Linux. The first name of a
// number is the one that setpriv prints.
var signals = []struct {
	name string
	num  int
}{
	{"HUP", 1}, {"INT", 2}, {"QUIT", 3}, {"ILL", 4}, {"TRAP", 5}, {"ABRT", 6},
	{"IOT", 6}, {"BUS", 7}, {"FPE", 8}, {"KILL", 9}, {"USR1", 10}, {"SEGV", 11},
	{"USR2", 12}, {"PIPE", 13}, {"ALRM", 14}, {"TERM", 15}, {"STKFLT", 16},
	{"CHLD", 17}, {"CLD", 17}, {"CONT", 18}, {"STOP", 19}, {"TSTP", 20},
	{"TTIN", 21}, {"TTOU", 22}, {"URG", 23}, {"XCPU", 24}, {"XFSZ", 25},
	{"VTALRM", 26}, {"PROF", 27}, {"WINCH", 28}, {"IO", 29}, {"POLL", 29},
	{"PWR", 30}, {"SYS", 31},
}

// ParseSignal reads a signal as util-linux reads it for setpriv
// --pdeathsig and unshare --kill-child: a name in any case, with
// or without SIG, or RTMIN+N or RTMAX-N. A number is not a signal here.
func ParseSignal(s string) (int, bool) {
	name := strings.ToUpper(s)
	name = strings.TrimPrefix(name, "SIG")
	for _, sig := range signals {
		if sig.name == name {
			return sig.num, true
		}
	}
	for _, rt := range []struct {
		prefix string
		base   int
		sign   int
	}{{"RTMIN+", sigRTMin, 1}, {"RTMAX-", sigRTMax, -1}} {
		digits, ok := strings.CutPrefix(name, rt.prefix)
		if !ok || digits == "" || strings.Trim(digits, "0123456789") != "" {
			continue
		}
		n, err := strconv.Atoi(digits)
		if err != nil {
			return 0, false
		}
		sig := rt.base + rt.sign*n
		if sig < sigRTMin || sig > sigRTMax {
			return 0, false
		}
		return sig, true
	}
	return 0, false
}

// SignalName returns the name of the signal num without SIG, or its
// number.
func SignalName(num int) string {
	for _, sig := range signals {
		if sig.num == num {
			return sig.name
		}
	}
	return strconv.Itoa(num)
}
