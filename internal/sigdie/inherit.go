package sigdie

import (
	"os"
	"strconv"
	"strings"
	"syscall"
)

// ignoredVar is the variable in which hail tells a copy of itself which
// signals it starts with ignored (D128), as "PID:NUMBER,NUMBER".
const ignoredVar = "HAIL_IGNORED_SIGNALS"

// IgnoredEnv returns the variable for a copy of hail that starts with the
// signals sigs ignored, or "" when the copy sees all of them itself. The
// process that calls it is the parent of the copy, or becomes the copy.
func IgnoredEnv(sigs []syscall.Signal) string {
	var b strings.Builder
	for _, sig := range sigs {
		if sig <= 2 {
			// The runtime of Go leaves SIGHUP and SIGINT as they are.
			continue
		}
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(strconv.Itoa(int(sig)))
	}
	if b.Len() == 0 {
		return ""
	}
	return ignoredVar + "=" + strconv.Itoa(os.Getpid()) + ":" + b.String()
}

// Inherit removes the variable of [IgnoredEnv] from the environment, and
// makes the process ignore the signals of it again. The runtime of Go took
// them as the process started. The main function calls it before it does
// anything else, but not in a starter, which passes the variable on.
func Inherit() {
	v, ok := os.LookupEnv(ignoredVar)
	if !ok {
		return
	}
	_ = os.Unsetenv(ignoredVar)
	for _, sig := range parseIgnored(v, os.Getpid(), os.Getppid()) {
		ignoreAgain(sig)
	}
}

// parseIgnored returns the signals of the value v of the variable, or
// nothing when the process that wrote it is not one of pids, or when v has
// another form.
func parseIgnored(v string, pids ...int) []syscall.Signal {
	writer, list, ok := strings.Cut(v, ":")
	if !ok {
		return nil
	}
	pid, err := strconv.Atoi(writer)
	if err != nil {
		return nil
	}
	known := false
	for _, p := range pids {
		known = known || p == pid
	}
	if !known {
		return nil
	}
	var sigs []syscall.Signal
	for s := range strings.SplitSeq(list, ",") {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 128 {
			return nil
		}
		sigs = append(sigs, syscall.Signal(n))
	}
	return sigs
}
