// Package mountpoint is the applet mountpoint, which follows mountpoint of
// util-linux 2.42 (D47, D51). A directory is a mount point when it is the
// root, or when its device differs from the device of its parent. hail
// reads no table of mounts, so a bind mount on the same device does not
// count.
package mountpoint

import (
	"context"
	"fmt"
	"io/fs"
	"path"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/realpath"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Mountpoint is the applet mountpoint.
var Mountpoint = &applet.Command{Name: "mountpoint", Run: run}

// statusNot is the status for a file that is not a mount point.
const statusNot = 32

// run runs mountpoint.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var quiet, fsDev, devno, noFollow bool
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "tell whether a directory is a mount point",
		Operands: "DIRECTORY|FILE",
		Flags: ox.Flags().
			Bool("fs-devno", "show the device number of the file system of a mount point", ox.Short("d"), ox.Bind(&fsDev)).
			Bool("quiet", "show nothing, and give only the status", ox.Short("q"), ox.Bind(&quiet)).
			Bool("nofollow", "do not follow a symbolic link", ox.Bind(&noFollow)).
			Bool("devno", "show the device number of the block device FILE", ox.Short("x"), ox.Bind(&devno)),
	})
	if !ok {
		return res
	}
	if len(ops) != 1 {
		inv.Errorf("bad usage")
		return inv.Usage(1, "")
	}
	p := ops[0]
	var info fs.FileInfo
	var err error
	if noFollow {
		info, err = inv.Lstat(p)
	} else {
		info, err = inv.Stat(p)
	}
	if err != nil {
		if !quiet {
			inv.Errorf("%s: %s", p, applet.ErrorText(applet.Unwrap(err)))
		}
		return applet.Exit(1)
	}
	st, _ := vfs.StatOf(info)
	if devno {
		if info.Mode()&fs.ModeDevice == 0 || info.Mode()&fs.ModeCharDevice != 0 || st == nil {
			if !quiet {
				inv.Errorf("%s: not a block device", p)
			}
			return applet.Exit(statusNot)
		}
		if !quiet {
			fmt.Fprintf(inv.Stdout, "%d:%d\n", major(st.Rdev), minor(st.Rdev))
		}
		return applet.Exit(0)
	}
	if !isMount(inv, p, info, noFollow) {
		if !quiet {
			fmt.Fprintf(inv.Stdout, "%s is not a mountpoint\n", p)
		}
		return applet.Exit(statusNot)
	}
	if quiet {
		return applet.Exit(0)
	}
	if fsDev && st != nil {
		fmt.Fprintf(inv.Stdout, "%d:%d\n", major(st.Dev), minor(st.Dev))
	} else {
		fmt.Fprintf(inv.Stdout, "%s is a mountpoint\n", p)
	}
	return applet.Exit(0)
}

// isMount reports whether the directory p, whose information is info, is a
// mount point.
func isMount(inv *applet.Invocation, p string, info fs.FileInfo, noFollow bool) bool {
	if !info.IsDir() || info.Mode()&fs.ModeSymlink != 0 {
		return false
	}
	c, err := realpath.Canonicalize(inv, p, realpath.Options{Missing: realpath.Existing})
	if err != nil {
		return false
	}
	if c == "/" {
		return true
	}
	parent, err := inv.Stat(path.Dir(c))
	if err != nil {
		return false
	}
	a, aok := vfs.StatOf(info)
	b, bok := vfs.StatOf(parent)
	return aok && bok && (a.Dev != b.Dev || a.Ino == b.Ino)
}

// major and minor return the major and the minor number of the device dev,
// as Linux splits it.
func major(dev uint64) uint64 {
	return dev>>8&0xfff | dev>>32&^0xfff
}

func minor(dev uint64) uint64 {
	return dev&0xff | dev>>12&^0xff
}
