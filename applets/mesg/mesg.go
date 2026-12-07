// Package mesg is the applet mesg, which follows mesg of util-linux (D47,
// D51). It shows or changes whether the group of the terminal can write to
// it, through the part Terms of the host and the file system of the
// invocation.
package mesg

import (
	"bufio"
	"context"
	"io/fs"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Mesg is the applet mesg.
var Mesg = &applet.Command{Name: "mesg", Run: run}

// groupWrite and otherWrite are the bits of the mode of a terminal that let
// other users write to it.
const (
	groupWrite = 0o020
	otherWrite = 0o002
)

// run runs mesg.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	var verbose bool
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:        "show or change whether other users can write to your terminal",
		Operands:     "[y | n]",
		HelpShort:    "h",
		VersionShort: "V",
		Flags:        ox.Flags().Bool("verbose", "say what is done", ox.Short("v"), ox.Bind(&verbose)),
	})
	if !ok {
		return res
	}
	name, ok := terminal(inv)
	if !ok {
		if verbose {
			inv.Errorf("no tty")
		}
		return applet.Exit(2)
	}
	fi, err := inv.Stat(name)
	if err != nil {
		inv.Errorf("stat of %s failed: %s", name, applet.ErrorText(err))
		return applet.Exit(1)
	}
	mode := fi.Mode()
	if len(operands) == 0 {
		out := bufio.NewWriter(inv.Stdout)
		status := 1
		if mode&groupWrite != 0 {
			out.WriteString("is y\n")
			status = 0
		} else {
			out.WriteString("is n\n")
		}
		if err := out.Flush(); err != nil {
			return inv.WriteError(err)
		}
		return applet.Exit(status)
	}
	arg := operands[0]
	var allow bool
	switch {
	case arg != "" && (arg[0] == 'y' || arg[0] == 'Y'):
		allow = true
	case arg != "" && (arg[0] == 'n' || arg[0] == 'N'):
	default:
		return inv.Usage(1, "invalid argument: %s", arg)
	}
	newMode := mode.Perm() &^ (groupWrite | otherWrite)
	if allow {
		newMode |= groupWrite
	}
	if err := chmod(inv, name, newMode|mode&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)); err != nil {
		inv.Errorf("change %s mode failed: %s", name, applet.ErrorText(err))
		return applet.Exit(1)
	}
	if allow {
		if verbose {
			inv.Stdout.Write([]byte("write access to your terminal is allowed\n"))
		}
		return applet.Exit(0)
	}
	if verbose {
		inv.Stdout.Write([]byte("write access to your terminal is denied\n"))
	}
	return applet.Exit(1)
}

// terminal returns the path of the first of the standard input, output and
// error that is a terminal.
func terminal(inv *applet.Invocation) (string, bool) {
	terms := inv.Host.Terms
	if terms == nil {
		return "", false
	}
	for _, f := range []any{inv.Stdin, inv.Stdout, inv.Stderr} {
		if name, err := terms.Name(f); err == nil {
			return name, true
		}
	}
	return "", false
}

// chmod changes the mode of the file name.
func chmod(inv *applet.Invocation, name string, mode fs.FileMode) error {
	fsys, rel, err := inv.Resolve(name)
	if err != nil {
		return err
	}
	return vfs.Chmod(fsys, rel, mode)
}
