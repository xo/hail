// Package mountpoint is the applet mountpoint, which follows mountpoint of
// util-linux 2.42 (D47, D51). A folder or a file is a mount point when the
// table of mounts holds its path, which /proc/self/mountinfo or a call of the
// system gives. So a bind mount on the same file system counts, and so does a
// file that another file is mounted on. Without a table, a folder is a mount
// point when it is the root, or when its device differs from the device of
// its parent folder.
package mountpoint

import (
	"context"
	"fmt"
	"io/fs"
	"path"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mounts"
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
	is, dev := isMount(inv, p, info)
	if !is {
		if !quiet {
			fmt.Fprintf(inv.Stdout, "%s is not a mountpoint\n", p)
		}
		return applet.Exit(statusNot)
	}
	if quiet {
		return applet.Exit(0)
	}
	if fsDev && dev != "" {
		fmt.Fprintln(inv.Stdout, dev)
	} else {
		fmt.Fprintf(inv.Stdout, "%s is a mountpoint\n", p)
	}
	return applet.Exit(0)
}

// isMount reports whether the file p, whose information is info, is a mount
// point. It also returns the number of the device of its file system, or ""
// when nothing gives it.
func isMount(inv *applet.Invocation, p string, info fs.FileInfo) (is bool, dev string) {
	if info.Mode()&fs.ModeSymlink != 0 {
		// Only --nofollow gives a link here.
		return false, ""
	}
	c, err := realpath.Canonicalize(inv, p, realpath.Options{Missing: realpath.Existing})
	if err != nil {
		return false, ""
	}
	st, ok := vfs.StatOf(info)
	if ok {
		dev = fmt.Sprintf("%d:%d", major(st.Dev), minor(st.Dev))
	}
	if list, err := mounts.Read(inv); err == nil && len(list) > 0 {
		if e := mounts.At(list, c); e != nil {
			if e.HasDev {
				// On btrfs, stat gives the number of the subvolume.
				dev = fmt.Sprintf("%d:%d", e.Major, e.Minor)
			}
			return true, dev
		}
		// The drives of Windows are below the root, which is no drive.
		return c == "/" && inv.Host.Mounts != nil, dev
	}
	if c == "/" {
		return true, dev
	}
	if !info.IsDir() {
		return false, ""
	}
	parent, err := inv.Stat(path.Dir(c))
	if err != nil {
		return false, ""
	}
	above, aboveOK := vfs.StatOf(parent)
	return ok && aboveOK && (st.Dev != above.Dev || st.Ino == above.Ino), dev
}

// major and minor return the major and the minor number of the device dev,
// as Linux splits it.
func major(dev uint64) uint64 {
	return dev>>8&0xfff | dev>>32&^0xfff
}

func minor(dev uint64) uint64 {
	return dev&0xff | dev>>12&^0xff
}
