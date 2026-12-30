// Package getcap holds the applets getcap and setcap, which follow getcap and
// setcap of libcap 2.78 (D47, D51). They show and change the capabilities of
// files, which only Linux has.
package getcap

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/caps"
	"github.com/xo/hail/applets/internal/octal"
	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/vfs"
)

// Getcap is the applet getcap.
var Getcap = &applet.Command{Name: "getcap", Run: runGet}

// errSystem is the error of a system whose files have no capabilities.
var errSystem = errors.New("only the files of Linux have capabilities")

// supported returns an error where the files of inv have no capabilities. The
// file system in memory follows Linux on every system.
func supported(inv *applet.Invocation) error {
	if runtime.GOOS == "linux" {
		return nil
	}
	fsys, _, err := inv.Resolve("/")
	if _, ok := fsys.(*vfs.Mem); err == nil && ok {
		return nil
	}
	return errSystem
}

// lastCap is the file with the number of the last capability of the kernel.
const lastCap = "/proc/sys/kernel/cap_last_cap"

// known returns the number of capabilities that the kernel of inv has. Without
// /proc, it is the number of those that hail has a name for.
func known(inv *applet.Invocation) int {
	if f, err := inv.Open(lastCap); err == nil {
		defer f.Close()
		buf, err := io.ReadAll(io.LimitReader(f, 16))
		if n, nerr := strconv.Atoi(strings.TrimSpace(string(buf))); err == nil && nerr == nil && n >= 0 && n < caps.Max {
			return n + 1
		}
	}
	return len(caps.Names)
}

// getter holds the options and the state of one run of getcap.
type getter struct {
	inv   *applet.Invocation
	out   *bufio.Writer
	known int
	// ttyOut and ttyErr are true when the output and the messages go to a
	// terminal, which gets no control character of a name (D82).
	ttyOut, ttyErr bool

	verbose, recursive, root bool
}

// runGet runs getcap. As in the reference, an error of a file leaves the
// status 0.
func runGet(ctx context.Context, inv *applet.Invocation) applet.Result {
	g := &getter{inv: inv, out: bufio.NewWriter(inv.Stdout), ttyOut: inv.IsTerminal(1), ttyErr: inv.IsTerminal(2)}
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:        "show the capabilities of files",
		Operands:     "FILE...",
		HelpShort:    "h",
		VersionShort: "l",
		Synopsis:     "usage: getcap [-h] [-l] [-n] [-r] [-v] <filename> [<filename> ...]",
		Hint:         "\n\tdisplays the capabilities on the queried file(s).",
		Flags: ox.Flags().
			Bool("rootid", "show the root of the user namespace of the capabilities", ox.Bind(&g.root), ox.Short("n")).
			Bool("recursive", "show the files in each directory too", ox.Bind(&g.recursive), ox.Short("r")).
			Bool("verbose", "show the files without capabilities too", ox.Bind(&g.verbose), ox.Short("v")),
	})
	if !ok {
		return res
	}
	if len(ops) == 0 {
		return inv.Usage(1, "")
	}
	if err := supported(inv); err != nil {
		inv.Error(err)
		return applet.Exit(1)
	}
	g.known = known(inv)
	for _, p := range ops {
		if err := g.operand(ctx, p); err != nil {
			if ctx.Err() != nil {
				return applet.Exit(1)
			}
			return inv.WriteError(err)
		}
	}
	if err := g.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// operand shows the file p, and with -r the files under it. The error is that
// of a write or of the context.
func (g *getter) operand(ctx context.Context, p string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := g.inv.Lstat(p)
	if err != nil {
		if err := g.out.Flush(); err != nil {
			return err
		}
		fmt.Fprintf(g.inv.Stderr, "%s (%s)\n", octal.Escape(p, "", g.ttyErr), applet.ErrorText(err))
		return nil
	}
	if !g.recursive || !info.IsDir() {
		fsys, name, err := g.inv.Resolve(p)
		if err != nil {
			return err
		}
		return g.show(p, info, fsys, name)
	}
	// nftw(3) of the reference walks without the slashes at the end.
	if q := strings.TrimRight(p, "/"); q != "" {
		p = q
	} else {
		p = "/"
	}
	w := &walk.AttrWalk{
		Inv: g.inv, Follow: walk.Physical, KeepDot: true,
		Visit: func(f walk.AttrFile) error { return g.show(f.Path, f.Info, f.In, f.Name) },
		// The reference says no more of a directory that it cannot read.
		Fail: func(p string, _ error) { g.other(p) },
	}
	if err := g.other(p); err != nil {
		return err
	}
	d, info, err := w.Open(p)
	if err != nil || d == nil {
		return nil
	}
	defer d.Close()
	return w.Walk(ctx, p, d, info)
}

// other shows with -v the path p, which is not a regular file.
func (g *getter) other(p string) error {
	if !g.verbose {
		return nil
	}
	_, err := fmt.Fprintf(g.out, "%s (Not a regular file)\n", octal.Escape(p, "", g.ttyOut))
	return err
}

// show shows the capabilities of the file name of fsys, whose path is p. The
// error is that of a write.
func (g *getter) show(p string, info fs.FileInfo, fsys any, name string) error {
	if !info.Mode().IsRegular() {
		return g.other(p)
	}
	c, err := read(fsys, name, false)
	switch {
	case noCaps(err):
		if g.verbose {
			_, err := fmt.Fprintf(g.out, "%s\n", octal.Escape(p, "", g.ttyOut))
			return err
		}
		return nil
	case err != nil:
		if err := g.out.Flush(); err != nil {
			return err
		}
		fmt.Fprintf(g.inv.Stderr, "Failed to get capabilities of file '%s' (%s)\n", octal.Escape(p, "", g.ttyErr), applet.ErrorText(err))
		return nil
	}
	fmt.Fprintf(g.out, "%s %s", octal.Escape(p, "", g.ttyOut), c.Text(g.known))
	if g.root && c.Root != 0 && c.Root != 1<<32-1 {
		// The reference writes the number with its sign.
		fmt.Fprintf(g.out, " [rootid=%d]", int32(c.Root))
	}
	return g.out.WriteByte('\n')
}

// read returns the capabilities of the file name of fsys, which is a file
// system or an open directory.
func read(fsys any, name string, follow bool) (caps.Caps, error) {
	x, ok := vfs.XattrsOf(fsys)
	if !ok {
		return caps.Caps{}, vfs.ErrNoXattr
	}
	b, err := x.Getxattr(name, caps.Attr, follow)
	if err != nil {
		return caps.Caps{}, err
	}
	return caps.Unmarshal(b)
}

// noCaps reports whether err says that a file has no capabilities.
func noCaps(err error) bool {
	return errors.Is(err, vfs.ErrNoXattr) || errors.Is(err, syscall.ENOTSUP)
}
