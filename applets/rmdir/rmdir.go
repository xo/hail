// Package rmdir is the applet rmdir, which follows rmdir of GNU coreutils
// (D47, D51).
package rmdir

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"path"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Rmdir is the applet rmdir.
var Rmdir = &applet.Command{Name: "rmdir", Run: run}

// options holds what the flags of rmdir ask for.
type options struct {
	ignore, parents, verbose bool
}

// errLinkNotFollowed marks the failure of a name that ends in a slash after
// a symbolic link to a directory. GNU rmdir prints its own text for it.
var errLinkNotFollowed = errors.New("Symbolic link not followed")

// run runs rmdir.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	dirs, res, ok := inv.Parse(applet.Spec{
		Usage:    "remove each DIRECTORY that is empty",
		Operands: "DIRECTORY...",
		Flags: ox.Flags().
			Bool("ignore-fail-on-non-empty", "ignore a directory that is not empty", ox.Bind(&o.ignore)).
			Bool("parents", "remove DIRECTORY and then each of its parents", ox.Short("p"), ox.Bind(&o.parents)).
			Bool("verbose", "print a line for each directory", ox.Short("v"), ox.Bind(&o.verbose)),
	})
	if !ok {
		return res
	}
	if len(dirs) == 0 {
		return inv.Usage(1, "missing operand")
	}
	out := bufio.NewWriter(inv.Stdout)
	r := &remover{inv: inv, o: o, out: out}
	status := 0
	for _, d := range dirs {
		if ctx.Err() != nil {
			break
		}
		if !r.remove(d) {
			status = 1
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// remover removes directories for one run of rmdir.
type remover struct {
	inv *applet.Invocation
	o   options
	out *bufio.Writer
}

// verbose prints the line of -v for the directory d.
func (r *remover) verbose(d string) {
	if r.o.verbose {
		_, _ = r.out.WriteString(r.inv.ShortName() + ": removing directory, " + r.inv.QuoteAlways(d) + "\n")
		// The line goes out before a message about the same directory.
		_ = r.out.Flush()
	}
}

// ignored reports whether -ignore-fail-on-non-empty covers the error err.
func (r *remover) ignored(err error) bool {
	return r.o.ignore && (errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST))
}

// remove removes the directory d, and its parents with -p. It reports
// whether every removal passed.
func (r *remover) remove(d string) bool {
	r.verbose(d)
	if err := Remove(r.inv, d); err != nil {
		if r.ignored(err) {
			return true
		}
		r.inv.Errorf("failed to remove %s: %s", r.inv.QuoteAlways(d), text(err))
		return false
	}
	if !r.o.parents {
		return true
	}
	for d = strings.TrimRight(d, "/"); ; {
		i := strings.LastIndexByte(d, '/')
		if i < 0 {
			return true
		}
		d = strings.TrimRight(d[:i], "/")
		if d == "" {
			return true
		}
		r.verbose(d)
		if err := Remove(r.inv, d); err != nil {
			if r.ignored(err) {
				return true
			}
			r.inv.Errorf("failed to remove directory %s: %s", r.inv.QuoteAlways(d), text(err))
			return false
		}
	}
}

// text returns the text of the error err for a message.
func text(err error) string {
	if errors.Is(err, errLinkNotFollowed) {
		return errLinkNotFollowed.Error()
	}
	return applet.ErrorText(err)
}

// Remove removes the empty directory at the path p, as rmdir(2) does. It
// removes nothing that is not a directory, and not a symbolic link to one.
func Remove(inv *applet.Invocation, p string) error {
	trimmed := strings.TrimRight(p, "/")
	switch last := trimmed[strings.LastIndexByte(trimmed, '/')+1:]; {
	case p != "" && trimmed == "":
		return syscall.EBUSY
	case last == ".":
		return syscall.EINVAL
	case last == "..":
		return syscall.ENOTEMPTY
	}
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return err
	}
	if name == "." {
		return syscall.EBUSY
	}
	info, err := fs.Lstat(fsys, name)
	switch {
	case err != nil:
		return err
	case info.Mode()&fs.ModeSymlink != 0 && trimmed != p:
		if target, err := fs.Stat(fsys, name); err == nil && target.IsDir() {
			return errLinkNotFollowed
		}
		return syscall.ENOTDIR
	case !info.IsDir():
		return syscall.ENOTDIR
	}
	parent, err := vfs.OpenDir(fsys, path.Dir(name))
	if errors.Is(err, errors.ErrUnsupported) {
		// rmdir changes no tree, so a removal by name is as safe as GNU.
		return vfs.Remove(fsys, name)
	}
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Remove(path.Base(name), true)
}
