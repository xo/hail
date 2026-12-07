// Package truefalse holds the applets true and false, which follow true and
// false of GNU coreutils (D47, D51). The shell keeps its builtins true and
// false. These applets run for a link to hail or as standalone binaries.
//
// GNU true and false take --help and --version only as their sole
// argument, and spelled in full. They ignore every other argument.
package truefalse

import (
	"context"

	"github.com/xo/hail/applet"
)

// True is the applet true.
var True = &applet.Command{Name: "true", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(inv, 0, "do nothing, and end with the status 0")
}}

// False is the applet false.
var False = &applet.Command{Name: "false", Run: func(ctx context.Context, inv *applet.Invocation) applet.Result {
	return run(inv, 1, "do nothing, and end with the status 1")
}}

// run ends with the status status. A sole argument --help or --version
// writes the help or the version, and still ends with status, as GNU does.
func run(inv *applet.Invocation, status int, usage string) applet.Result {
	if len(inv.Args) == 2 && (inv.Args[1] == "--help" || inv.Args[1] == "--version") {
		if _, res, _ := inv.Parse(applet.Spec{Usage: usage, Operands: "[IGNORED]..."}); res.Status != 0 {
			return res
		}
	}
	return applet.Exit(status)
}
