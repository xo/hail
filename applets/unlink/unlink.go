// Package unlink is the applet unlink, which follows unlink of GNU
// coreutils (D47, D51). It removes one name with one call of unlink(2), and
// never removes a directory.
package unlink

import (
	"context"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Unlink is the applet unlink.
var Unlink = &applet.Command{Name: "unlink", Run: run}

// run runs unlink.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "remove the name FILE with a call of unlink",
		Operands: "FILE",
	})
	if !ok {
		return res
	}
	switch len(ops) {
	case 0:
		return inv.Usage(1, "missing operand")
	case 1:
	default:
		return inv.Usage(1, "extra operand %s", inv.Quote(ops[1]))
	}
	if err := unlink(inv, ops[0]); err != nil {
		inv.Errorf("cannot unlink %s: %s", inv.QuoteAlways(ops[0]), applet.ErrorText(err))
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// unlink removes the name p, which is not a directory, as unlink(2) does.
func unlink(inv *applet.Invocation, p string) error {
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return err
	}
	info, err := fs.Lstat(fsys, name)
	switch {
	case err != nil:
		return err
	case info.IsDir():
		return syscall.EISDIR
	case strings.HasSuffix(p, "/"):
		return syscall.ENOTDIR
	}
	return vfs.Remove(fsys, name)
}
