// Package chmod is the applet chmod, which follows chmod of GNU coreutils
// (D47, D51). With -R it walks the tree with directories that are open, and
// never follows a symbolic link that GNU does not follow (D56).
package chmod

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Chmod is the applet chmod.
var Chmod = &applet.Command{Name: "chmod", Run: run}

// verbosity says which changes chmod reports.
type verbosity int

// The kinds of verbosity.
const (
	quietly verbosity = iota
	changes
	verbose
)

// changer changes the modes for one run of chmod.
type changer struct {
	// preserve refuses to go into the root directory with -R.
	preserve bool
	inv      *applet.Invocation
	out      *bufio.Writer
	mode     *mode.Mode
	ref      uint32
	useRef   bool
	report   verbosity
	silent   bool
	noDeref  bool
	// logical is true with -R -L, which follows each link.
	logical bool
	// physical is true with -R -P, which follows no link.
	physical bool
	umask    uint32
	// surprise is true for a mode after a dash, such as -w. The umask can
	// keep a bit that such a mode asks to change, and chmod then says so.
	surprise bool
}

// dashModes takes the arguments that are modes after a dash, such as -w,
// out of args, before the end of the flags. It returns the other arguments
// and the modes joined by commas.
func dashModes(args []string) ([]string, string) {
	var rest, modes []string
	done := false
	for _, a := range args {
		switch {
		case done:
			rest = append(rest, a)
			continue
		case a == "--":
			done = true
			rest = append(rest, a)
			continue
		}
		if len(a) > 1 && a[0] == '-' && strings.IndexByte("rwxXstugoa,+=01234567", a[1]) >= 0 {
			// A mode with a bad character after the dash is a mode too, so
			// that the message names it.
			modes = append(modes, a)
			continue
		}
		rest = append(rest, a)
	}
	return rest, strings.Join(modes, ",")
}

// run runs chmod.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	c := &changer{inv: inv, umask: uint32(inv.Umask.Perm())}
	args, dashMode := dashModes(inv.Args[1:])
	sub := *inv
	sub.Args = append([]string{inv.Args[0]}, args...)
	var ref string
	var recursive, preserveRoot bool
	follow := walk.CommandLine
	report := func(v verbosity) func(*ox.Context) {
		return func(*ox.Context) { c.report = v }
	}
	setFollow := func(f walk.Follow) func(*ox.Context) {
		return func(*ox.Context) { follow = f }
	}
	ops, res, ok := sub.Parse(applet.Spec{
		Usage:    "change the mode of each FILE to MODE",
		Operands: "MODE[,MODE]... FILE...",
		Flags: ox.Flags().
			Hook("changes", "like --verbose, but report only a change", report(changes), ox.Short("c")).
			Bool("silent", "print fewer messages", ox.Short("f"), ox.Aliases("quiet"), ox.Bind(&c.silent)).
			Hook("verbose", "report each file", report(verbose), ox.Short("v")).
			Hook("dereference", "change the file that a symbolic link names (the default)", func(*ox.Context) { c.noDeref = false }).
			Hook("no-dereference", "change a symbolic link itself, and not the file that it names", func(*ox.Context) { c.noDeref = true }, ox.Short("h")).
			Hook("no-preserve-root", "treat / as any other directory (the default)", func(*ox.Context) { preserveRoot = false }).
			Hook("preserve-root", "refuse to work on / with -R", func(*ox.Context) { preserveRoot = true }).
			String("reference", "take the mode of RFILE", ox.Spec("RFILE"), ox.Bind(&ref)).
			Bool("recursive", "change the files under each directory too", ox.Short("R"), ox.Bind(&recursive)).
			Hook("H", "with -R, follow a symbolic link to a directory on the command line (the default)", setFollow(walk.CommandLine), ox.Short("H"), ox.ShortOnly()).
			Hook("L", "with -R, follow each symbolic link to a directory", setFollow(walk.Logical), ox.Short("L"), ox.ShortOnly()).
			Hook("P", "with -R, follow no symbolic link", setFollow(walk.Physical), ox.Short("P"), ox.ShortOnly()),
	})
	if !ok {
		return res
	}
	modeText := dashMode
	switch {
	case ref != "":
		info, err := inv.Stat(ref)
		if err != nil {
			inv.Errorf("failed to get attributes of %s: %s", inv.QuoteAlways(ref), applet.ErrorText(err))
			return applet.Exit(1)
		}
		c.ref, c.useRef = mode.FromFileMode(info.Mode()), true
	case modeText == "" && len(ops) == 0:
		return inv.Usage(1, "missing operand")
	case modeText == "":
		modeText, ops = ops[0], ops[1:]
	}
	if len(ops) == 0 {
		if modeText == "" {
			return inv.Usage(1, "missing operand")
		}
		return inv.Usage(1, "missing operand after %s", inv.Quote(modeText))
	}
	if !c.useRef {
		m, err := mode.Parse(modeText)
		if err != nil {
			return inv.Usage(1, "invalid mode: %s", inv.Quote(modeText))
		}
		c.mode = m
		c.surprise = dashMode != ""
	}
	c.out = bufio.NewWriter(inv.Stdout)
	defer c.out.Flush()
	status := 0
	for _, p := range ops {
		if ctx.Err() != nil {
			break
		}
		if recursive && preserveRoot && isRoot(inv, p) {
			walk.RefuseRoot(inv, p)
			status = 1
			continue
		}
		c.preserve = recursive && preserveRoot
		if !c.file(ctx, p, recursive, follow) {
			status = 1
		}
	}
	if err := c.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// isRoot reports whether the path p names the root.
func isRoot(inv *applet.Invocation, p string) bool {
	return inv.IsRoot(p)
}

// file changes the file p, and the files under it with recursive. It
// reports whether every change passed.
func (c *changer) file(ctx context.Context, p string, recursive bool, follow walk.Follow) bool {
	if !recursive {
		follow = walk.Logical
	}
	ok := true
	c.logical = recursive && follow == walk.Logical
	c.physical = recursive && follow == walk.Physical
	err := walk.Walk(ctx, c.inv, p, walk.Options{Follow: follow}, func(e *walk.Entry) error {
		if e.Post {
			if e.Err != nil && (follow != walk.Logical || !errors.Is(e.Err, walk.ErrLoop)) {
				c.fail("cannot read directory %s", e.Path, e.Err)
				ok = false
			}
			return nil
		}
		if c.preserve && e.Err == nil && walk.Root(c.inv, e.Path, e.Info) {
			// A symbolic link can lead to the root directory.
			ok = false
			return walk.SkipDir
		}
		if !c.entry(e) {
			ok = false
		}
		if !recursive {
			return walk.SkipDir
		}
		return nil
	})
	if err != nil && !errors.Is(err, walk.SkipDir) {
		ok = false
	}
	return ok
}

// fail writes the message format about the file p and the error err,
// unless -f is given.
func (c *changer) fail(format, p string, err error) {
	if !c.silent {
		c.inv.Errorf(format+": %s", c.inv.QuoteAlways(p), applet.ErrorText(err))
	}
}

// entry changes the mode of the file of e. It reports whether it passed.
func (c *changer) entry(e *walk.Entry) bool {
	if e.Err != nil {
		c.fail("cannot access %s", e.Path, e.Err)
		if c.report == verbose {
			c.line("%s could not be accessed\n", c.inv.QuoteAlways(e.Path))
		}
		return false
	}
	info := e.Info
	if info.Mode()&fs.ModeSymlink != 0 {
		if (e.Parent == nil && !c.physical || c.logical) && !c.noDeref && c.dangling(e) {
			if !c.silent {
				c.inv.Errorf("cannot operate on dangling symlink %s", c.inv.QuoteAlways(e.Path))
			}
			if c.report == verbose {
				c.line("%s could not be accessed\n", c.inv.QuoteAlways(e.Path))
			}
			return false
		}
		if c.report == verbose {
			c.line("neither symbolic link %s nor referent has been changed\n", c.inv.QuoteAlways(e.Path))
		}
		return true
	}
	if c.noDeref && e.Parent == nil {
		if lst, err := fs.Lstat(e.FS, e.FSName); err == nil && lst.Mode()&fs.ModeSymlink != 0 {
			if c.report == verbose {
				c.line("neither symbolic link %s nor referent has been changed\n", c.inv.QuoteAlways(e.Path))
			}
			return true
		}
	}
	old := mode.FromFileMode(info.Mode())
	var nm uint32
	if c.useRef {
		nm = c.ref
	} else {
		nm = c.mode.Apply(old, info.IsDir(), c.umask)
	}
	var err error
	if nm != old {
		switch {
		case e.Parent != nil && followed(e):
			// The walk followed this link, so the change goes to the file
			// that it names, by its path.
			fsys, name, rerr := c.inv.Resolve(e.Path)
			if err = rerr; err == nil {
				err = vfs.Chmod(fsys, name, mode.ToFileMode(nm))
			}
		case e.Parent != nil:
			err = e.Parent.Chmod(e.Name, mode.ToFileMode(nm))
		default:
			err = vfs.Chmod(e.FS, e.FSName, mode.ToFileMode(nm))
		}
	}
	if err != nil {
		c.fail("changing permissions of %s", e.Path, err)
		if c.report == verbose {
			c.line("failed to change mode of %s from %s to %s\n", c.inv.QuoteAlways(e.Path), show(old), show(nm))
		}
		return false
	}
	switch {
	case nm != old && c.report != quietly:
		c.line("mode of %s changed from %s to %s\n", c.inv.QuoteAlways(e.Path), show(old), show(nm))
	case nm == old && c.report == verbose:
		c.line("mode of %s retained as %s\n", c.inv.QuoteAlways(e.Path), show(old))
	}
	if c.surprise && !c.useRef {
		if want := c.mode.Apply(old, info.IsDir(), 0); nm&^want != 0 {
			if !c.silent {
				c.inv.Errorf("%s: new permissions are %s, not %s", c.inv.QuoteFile(e.Path), mode.String(nm), mode.String(want))
			}
			return false
		}
	}
	return true
}

// dangling reports whether the symbolic link of e names no file.
func (c *changer) dangling(e *walk.Entry) bool {
	_, err := c.inv.Stat(e.Path)
	return err != nil
}

// line writes a line of -v or -c.
func (c *changer) line(format string, args ...any) {
	fmt.Fprintf(c.out, format, args...)
	// A message on the standard error comes after the lines before it.
	_ = c.out.Flush()
}

// show returns the mode m as -v prints it, such as "0644 (rw-r--r--)".
func show(m uint32) string {
	return fmt.Sprintf("%04o (%s)", m, mode.String(m))
}

// followed reports whether the entry e of a walk is a symbolic link that the
// walk followed.
func followed(e *walk.Entry) bool {
	li, err := e.Parent.Lstat(e.Name)
	return err == nil && li.Mode()&fs.ModeSymlink != 0
}
