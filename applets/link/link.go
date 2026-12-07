// Package link is the applet link, which follows link of GNU coreutils
// (D47, D51). It makes one hard link with one call of link(2), and does not
// follow a symbolic link in its first operand.
package link

import (
	"context"
	"io/fs"
	"os"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Link is the applet link.
var Link = &applet.Command{Name: "link", Run: run}

// run runs link.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "make the hard link FILE2 to the file FILE1",
		Operands: "FILE1 FILE2",
	})
	if !ok {
		return res
	}
	switch len(ops) {
	case 0:
		return inv.Usage(1, "missing operand")
	case 1:
		return inv.Usage(1, "missing operand after %s", inv.Quote(ops[0]))
	case 2:
	default:
		return inv.Usage(1, "extra operand %s", inv.Quote(ops[2]))
	}
	if err := HardLink(inv, ops[0], ops[1]); err != nil {
		inv.Errorf("cannot create link %s to %s: %s", inv.QuoteAlways(ops[1]), inv.QuoteAlways(ops[0]), applet.ErrorText(err))
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// HardLink makes newp a hard link to oldp, two paths relative to the working
// directory of inv, as linkat(2) does without AT_SYMLINK_FOLLOW. A slash at
// the end of oldp needs a directory, and one at the end of newp names no
// file that can be made.
func HardLink(inv *applet.Invocation, oldp, newp string) error {
	ofs, oname, err := inv.Resolve(oldp)
	if err != nil {
		return err
	}
	nfs, nname, err := inv.Resolve(newp)
	if err != nil {
		return err
	}
	if strings.HasSuffix(oldp, "/") {
		info, err := fs.Stat(ofs, oname)
		switch {
		case err != nil:
			return err
		case !info.IsDir():
			return syscall.ENOTDIR
		}
		return syscall.EPERM
	}
	if strings.HasSuffix(newp, "/") {
		if _, err := fs.Lstat(nfs, nname); err == nil {
			return syscall.EEXIST
		}
		if _, err := fs.Lstat(ofs, oname); err != nil {
			return err
		}
		return syscall.ENOENT
	}
	if ofs != nfs {
		return &os.LinkError{Op: "link", Old: oldp, New: newp, Err: syscall.EXDEV}
	}
	return vfs.Link(ofs, oname, nname)
}
