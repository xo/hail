//go:build !js

package main

import (
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/xo/hail/applet"
)

// appletOption is the option that names the applet to run, as in
// hail --applet=cp a b. The maintainer accepted it on 2026-12-06 (D48).
// bash has no option of that name.
const appletOption = "--applet="

// runApplet runs an applet as a whole process, and does not return, when
// the arguments args of the process ask for one (D48):
//
//   - The last element of args[0] is the name of a known applet, as for a
//     link named cp to hail. The applet gets every argument, and hail reads
//     none of its options.
//   - args[1] is --applet=NAME. The applet gets the arguments after it, with
//     NAME in place of args[0].
//
// A known name that this build lacks ends the process with status 127, so
// that a link to the wrong build never starts a shell that reads the
// operands as a script. The main function calls runApplet before the
// starter. It returns when the arguments ask for no applet.
func runApplet(args []string) {
	if len(args) == 0 {
		return
	}
	if name := appletName(args[0]); applet.IsKnown(name) {
		cmd := lookupApplet(name)
		if cmd == nil {
			notFound(name)
		}
		applet.MainArgs(cmd, args, true)
	}
	if len(args) < 2 || !strings.HasPrefix(args[1], appletOption) {
		return
	}
	name := strings.TrimPrefix(args[1], appletOption)
	cmd := lookupApplet(name)
	if cmd == nil || !applet.IsKnown(name) {
		notFound(name)
	}
	applet.MainArgs(cmd, append([]string{name}, args[2:]...), false)
}

// notFound ends the process with the message and the status of bash for a
// command that it does not find, as the maintainer decided on 2026-12-07
// for an applet that the build lacks and for a name that is not an applet.
func notFound(name string) {
	fmt.Fprintf(os.Stderr, "hail: %s: command not found\n", name)
	os.Exit(127)
}

// appletName returns the last element of the name name of the program,
// without a suffix .exe, so that a link cp.exe runs cp on Windows.
func appletName(name string) string {
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	if n, ok := strings.CutSuffix(name, ".exe"); ok {
		return n
	}
	return name
}
