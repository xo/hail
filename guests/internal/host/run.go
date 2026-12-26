//go:build !tinygo && !js && !wasip1

package host

import (
	"fmt"
	"strings"

	"github.com/xo/hail/applet"
)

// notWhole is the status of a guest that does not run as a process of its own.
// bash gives it to a command that it finds and cannot run.
const notWhole = 126

// Refuse reports whether the guest of inv cannot run, because it is not a
// process of its own (D52). It then writes the reason and returns the result of
// the guest.
func Refuse(inv *applet.Invocation) (applet.Result, bool) {
	if inv.Whole {
		return applet.Result{}, false
	}
	fmt.Fprintf(inv.Stderr, "%s: runs only as a process of its own\n", inv.ShortName())
	return applet.Exit(notWhole), true
}

// Executable returns the path that runs the guest of inv again, or "" when no
// path does. A link with the name of the guest runs it. hail --applet=perl has
// no such path.
func Executable(inv *applet.Invocation) string {
	if !inv.Direct || len(inv.Args) == 0 {
		return ""
	}
	exe := inv.Args[0]
	if !strings.Contains(exe, "/") {
		path, err := inv.LookPath(exe)
		if err != nil {
			return ""
		}
		exe = path
	}
	return inv.Abs(exe)
}
