package interp

// This file follows times.rs of brush-builtins: times, which prints the
// time of the processor that the shell and its children used.

import (
	"fmt"
	"time"
)

// builtinTimes is times. The first line is the time of hail in user and
// system mode, and the second line that of its children that ended. A
// subshell runs in the process of hail, so its time is in the first line.
func builtinTimes(s *Shell, args []string) (int, error) {
	// times takes no option, as no_options of bash checks.
	if _, _, bad := parseFlags(args[1:], ""); bad != "" {
		return s.usageError("times", bad, "times"), nil
	}
	user, sys, cuser, csys := processTimes()
	f := func(d time.Duration) string {
		ms := d.Milliseconds()
		return fmt.Sprintf("%dm%d.%03ds", ms/60000, ms/1000%60, ms%1000)
	}
	text := f(user) + " " + f(sys) + "\n" + f(cuser) + " " + f(csys) + "\n"
	return s.writeOut("times", s.numberLocale().Swap(text))
}
