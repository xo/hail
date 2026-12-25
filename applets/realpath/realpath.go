package realpath

import (
	"bufio"
	"context"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/ox"
)

// Realpath is the applet realpath.
var Realpath = &applet.Command{Name: "realpath", Run: runRealpath}

// Readlink is the applet readlink.
var Readlink = &applet.Command{Name: "readlink", Run: runReadlink}

// runRealpath runs realpath.
func runRealpath(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o Options
	var quiet, zero bool
	var relTo, relBase string
	set := func(m Missing) func(*ox.Context) {
		return func(*ox.Context) { o.Missing = m }
	}
	logical := func(l bool) func(*ox.Context) {
		return func(*ox.Context) { o.Logical, o.NoLinks = l, false }
	}
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "print the absolute name of each FILE, with no symbolic link",
		Operands: "FILE...",
		Flags: ox.Flags().
			Hook("canonicalize", "need each element but the last (the default)", set(AllButLast), ox.Short("E")).
			Hook("canonicalize-existing", "need each element", set(Existing), ox.Short("e")).
			Hook("canonicalize-missing", "need no element, and no directory", set(Any), ox.Short("m")).
			Hook("logical", "resolve .. before symbolic links", logical(true), ox.Short("L")).
			Hook("physical", "resolve symbolic links as they come (the default)", logical(false), ox.Short("P")).
			Bool("quiet", "print fewer messages", ox.Short("q"), ox.Bind(&quiet)).
			String("relative-to", "print each name relative to DIR", ox.Spec("DIR"), ox.Bind(&relTo)).
			String("relative-base", "print a name relative only when it is under DIR", ox.Spec("DIR"), ox.Bind(&relBase)).
			Hook("strip", "follow no symbolic link", func(*ox.Context) { o.Logical, o.NoLinks = false, true }, ox.Short("s"), ox.Aliases("no-symlinks")).
			Bool("zero", "end each line with NUL, not a newline", ox.Short("z"), ox.Bind(&zero)),
	})
	if !ok {
		return res
	}
	if len(files) == 0 {
		return inv.Usage(1, "missing operand")
	}
	canon := func(p string) (string, bool) {
		c, err := Canonicalize(inv, p, o)
		if err != nil {
			if !quiet {
				inv.Error(&fs.PathError{Op: "realpath", Path: p, Err: err})
			}
			return "", false
		}
		return c, true
	}
	// directory is canon for the directory of an option. -e needs a
	// directory there.
	directory := func(p string) (string, bool) {
		c, ok := canon(p)
		if !ok || o.Missing != Existing {
			return c, ok
		}
		info, err := inv.Stat(c)
		if err == nil && !info.IsDir() {
			err = syscall.ENOTDIR
		}
		if err != nil && !quiet {
			inv.Error(&fs.PathError{Op: "realpath", Path: p, Err: applet.Unwrap(err)})
		}
		return c, err == nil
	}
	if relBase != "" {
		b, ok := directory(relBase)
		if !ok {
			return applet.Exit(1)
		}
		relBase = b
	}
	if relTo != "" {
		t, ok := directory(relTo)
		if !ok {
			return applet.Exit(1)
		}
		relTo = t
		if relBase != "" && !Under(relTo, relBase) {
			relTo, relBase = "", "/"
		}
	} else if relBase != "" {
		relTo = relBase
	}
	end := byte('\n')
	if zero {
		end = 0
	}
	out := bufio.NewWriter(inv.Stdout)
	status := 0
	q := quotestyle.Output(inv, zero)
	for _, p := range files {
		if ctx.Err() != nil {
			break
		}
		c, ok := canon(p)
		if !ok {
			status = 1
			continue
		}
		if relTo != "" && (relBase == "" || Under(c, relBase)) {
			c = Relative(c, relTo)
		}
		_, _ = out.WriteString(q.Name(c))
		_ = out.WriteByte(end)
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// runReadlink runs readlink.
func runReadlink(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o Options
	canonical := false
	var noNewline, verbose, zero bool
	set := func(m Missing) func(*ox.Context) {
		return func(*ox.Context) { o.Missing, canonical = m, true }
	}
	quiet := func(*ox.Context) { verbose = false }
	files, res, ok := inv.Parse(applet.Spec{
		Usage:    "print the text of each symbolic link, or the canonical name of each FILE",
		Operands: "FILE...",
		Flags: ox.Flags().
			Hook("canonicalize", "follow every link of the name, and need each element but the last", set(AllButLast), ox.Short("f")).
			Hook("canonicalize-existing", "follow every link of the name, and need each element", set(Existing), ox.Short("e")).
			Hook("canonicalize-missing", "follow every link of the name, and need no element", set(Any), ox.Short("m")).
			Bool("no-newline", "print no newline after the name", ox.Short("n"), ox.Bind(&noNewline)).
			Hook("quiet", "print no message for most errors (the default)", quiet, ox.Short("q")).
			Hook("silent", "the same as --quiet", quiet, ox.Short("s")).
			Bool("verbose", "print a message for each error", ox.Short("v"), ox.Bind(&verbose)).
			Bool("zero", "end each name with NUL, not a newline", ox.Short("z"), ox.Bind(&zero)),
	})
	if !ok {
		return res
	}
	if _, set := inv.Env.Lookup("POSIXLY_CORRECT"); set {
		verbose = true
	}
	if len(files) == 0 {
		return inv.Usage(1, "missing operand")
	}
	if noNewline && len(files) > 1 {
		inv.Errorf("ignoring --no-newline with multiple arguments")
		noNewline = false
	}
	out := bufio.NewWriter(inv.Stdout)
	status := 0
	q := quotestyle.Output(inv, zero)
	for _, p := range files {
		if ctx.Err() != nil {
			break
		}
		var v string
		var err error
		if canonical {
			v, err = Canonicalize(inv, p, o)
		} else {
			v, err = link(inv, p)
		}
		if err != nil {
			if verbose {
				inv.Error(&fs.PathError{Op: "readlink", Path: p, Err: applet.Unwrap(err)})
			}
			status = 1
			continue
		}
		_, _ = out.WriteString(q.Name(v))
		switch {
		case noNewline:
		case zero:
			_ = out.WriteByte(0)
		default:
			_ = out.WriteByte('\n')
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// link returns the text of the symbolic link p.
func link(inv *applet.Invocation, p string) (string, error) {
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(p, "/") {
		// The slash names the file that a link names, which is no link.
		return "", &fs.PathError{Op: "readlink", Path: p, Err: syscall.EINVAL}
	}
	return fs.ReadLink(fsys, name)
}
