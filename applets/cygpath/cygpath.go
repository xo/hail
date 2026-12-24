// Package cygpath is the applet cygpath, which turns the paths of the shell on
// Windows into paths of Windows, and back, by the rules of [vfs.MSYS] (D36).
// It has the flags -u, -w and -m of cygpath of Cygwin, which scripts for Git
// Bash use most. The maintainer decided on 2026-12-25 that hail has it.
//
// A build with every applet has it only on Windows, because a script tests for
// Cygwin or Git Bash with "command -v cygpath".
package cygpath

import (
	"bufio"
	"context"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Cygpath is the applet cygpath.
var Cygpath = &applet.Command{Name: "cygpath", Run: run}

// form is a form of a path.
type form int

const (
	// formShell is the form of the shell, as in /c/x, of -u.
	formShell form = iota
	// formWindows is the form of Windows, as in C:\x, of -w.
	formWindows
	// formMixed is the form of Windows with slashes, as in C:/x, of -m.
	formMixed
)

// run runs cygpath.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	to := formShell
	set := func(f form) func(*ox.Context) error {
		return func(*ox.Context) error {
			to = f
			return nil
		}
	}
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "convert the form of a path on Windows",
		Operands:     "NAME...",
		HelpShort:    "h",
		VersionShort: "V",
		Flags: ox.Flags().
			Hook("unix", "write the form of the shell, as in /c/x, which is the default", set(formShell), ox.Short("u")).
			Hook("windows", `write the form of Windows, as in C:\x`, set(formWindows), ox.Short("w")).
			Hook("mixed", "write the form of Windows with slashes, as in C:/x", set(formMixed), ox.Short("m")),
	})
	if !ok {
		return res
	}
	if len(operands) == 0 {
		return inv.Usage(1, "missing operand")
	}
	out := bufio.NewWriter(inv.Stdout)
	rules, status := vfs.HostMSYS(), 0
	for _, name := range operands {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if name == "" {
			inv.Errorf("cannot convert an empty path")
			status = 1
			continue
		}
		out.WriteString(convert(rules, to, name) + "\n")
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// convert returns the path p, in any form, in the form to.
func convert(rules vfs.MSYS, to form, p string) string {
	switch to {
	case formWindows:
		return rules.NativeBackslash(p)
	case formMixed:
		return strings.ReplaceAll(rules.Native(p), `\`, "/")
	}
	return rules.Shell(p)
}
