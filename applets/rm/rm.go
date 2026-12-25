// Package rm is the applet rm, which follows rm of GNU coreutils (D47,
// D51). With -r it removes a tree with directories that are open, and never
// follows a symbolic link in the tree (D56).
package rm

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Rm is the applet rm.
var Rm = &applet.Command{Name: "rm", Run: run}

// When rm asks before a removal.
const (
	// askNever never asks: -f and --interactive=never.
	askNever = iota
	// askSometimes asks before the removal of a file that the user cannot
	// write, when the standard input is a terminal. It is the default.
	askSometimes
	// askOnce asks once before it starts, and then as askSometimes.
	askOnce
	// askAlways asks before each removal: -i.
	askAlways
)

// remover holds the options of one run of rm.
type remover struct {
	inv           *applet.Invocation
	in            *bufio.Reader
	ask           int
	ignoreMissing bool
	recursive     bool
	dirs          bool
	verbose       bool
	oneFS         bool
	// terminal is true when the standard input is a terminal, so that rm
	// asks before it removes a file that the user cannot write.
	terminal bool
	// kept holds, for each depth of a walk, whether a file under the
	// directory at that depth stays, because its removal failed or the
	// user refused the removal of a directory. rm then leaves the directory.
	kept []bool
	// failed is true when a removal of the walk failed.
	failed bool
}

// run runs rm.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	r := &remover{inv: inv, ask: askSometimes}
	preserve, preserveAll := true, false
	words := []string{"never", "no", "none", "once", "always", "yes"}
	values := []int{askNever, askNever, askNever, askOnce, askAlways, askAlways}
	interactive := func(_ *ox.Context, s string) error {
		if s == "" && !argmatch.HasValue(inv.Args[1:], "interactive") {
			r.ask, r.ignoreMissing = askAlways, false
			return nil
		}
		i := argmatch.Match(s, words, values)
		if i < 0 {
			return argmatch.Fail(inv, 1, "--interactive", s, i, words, values)
		}
		r.ask = values[i]
		if r.ask != askNever {
			r.ignoreMissing = false
		}
		return nil
	}
	var badRoot string
	preserveRoot := func(_ *ox.Context, s string) error {
		switch {
		case s == "" && !argmatch.HasValue(inv.Args[1:], "preserve-root"):
			preserve = true
		case s == "all":
			preserve, preserveAll = true, true
		default:
			badRoot = s
		}
		return nil
	}
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "remove each FILE",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Hook("force", "ignore a missing file, and never ask", func(*ox.Context) { r.ask, r.ignoreMissing = askNever, true }, ox.Short("f")).
			Hook("i", "ask before each removal", func(*ox.Context) { r.ask, r.ignoreMissing = askAlways, false }, ox.Short("i"), ox.ShortOnly()).
			Hook("I", "ask once before the removal of more than three files, or of a tree", func(*ox.Context) { r.ask, r.ignoreMissing = askOnce, false }, ox.Short("I"), ox.ShortOnly()).
			Var("interactive", "ask as WHEN says: never, once (-I) or always (-i); always without WHEN", ox.HookT, ox.Default(interactive), ox.OptionalValue("WHEN")).
			Bool("one-file-system", "with -r, skip a directory on another file system", ox.Bind(&r.oneFS)).
			Hook("no-preserve-root", "treat / as any other directory", func(*ox.Context) { preserve = false }).
			Var("preserve-root", "refuse to remove / (the default), and with all, a directory on another device than its parent", ox.HookT, ox.Default(preserveRoot), ox.OptionalValue("all")).
			Bool("recursive", "remove each directory and the files under it", ox.Short("r"), ox.Aliases("R"), ox.Bind(&r.recursive)).
			Bool("dir", "remove an empty directory", ox.Short("d"), ox.Bind(&r.dirs)).
			Bool("verbose", "report each removal", ox.Short("v"), ox.Bind(&r.verbose)),
	})
	if !ok {
		return res
	}
	if badRoot != "" {
		inv.Errorf("unrecognized --preserve-root argument: %s", inv.Quote(badRoot))
		return applet.Exit(1)
	}
	if len(ops) == 0 {
		if r.ignoreMissing {
			return applet.Exit(0)
		}
		return inv.Usage(1, "missing operand")
	}
	r.in = bufio.NewReader(inv.Stdin)
	r.terminal = inv.IsTerminal(0)
	if r.ask == askOnce && (r.recursive || len(ops) > 3) {
		s := "s"
		if len(ops) == 1 {
			s = ""
		}
		how := ""
		if r.recursive {
			how = " recursively"
		}
		if !r.yes(fmt.Sprintf("%s: remove %d argument%s%s? ", inv.Name(), len(ops), s, how)) {
			return applet.Exit(0)
		}
	}
	status := 0
	for _, p := range ops {
		if ctx.Err() != nil {
			break
		}
		if !r.operand(ctx, p, preserve, preserveAll) {
			status = 1
		}
	}
	return applet.Exit(status)
}

// yes writes the question q on the standard error and reads an answer. An
// answer that starts with y or Y is yes.
func (r *remover) yes(q string) bool {
	_, _ = io.WriteString(r.inv.Stderr, q)
	line, err := r.in.ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	return line[0] == 'y' || line[0] == 'Y'
}

// operand removes the file p of the command line. It reports whether it
// passed.
func (r *remover) operand(ctx context.Context, p string, preserve, preserveAll bool) bool {
	inv := r.inv
	trimmed := strings.TrimRight(p, "/")
	if base := path.Base(trimmed); trimmed != "" && (base == "." || base == "..") {
		dir := strings.TrimSuffix(trimmed, base)
		if dir == "" {
			dir = "."
		}
		info, err := inv.Stat(dir)
		switch {
		case err == nil && !info.IsDir():
			err = syscall.ENOTDIR
		case err == nil && !r.recursive && !r.dirs:
			err = syscall.EISDIR
		case err == nil && !r.recursive && base == ".":
			err = syscall.EINVAL
		case err == nil && !r.recursive:
			err = syscall.ENOTEMPTY
		}
		if err = applet.Unwrap(err); err != nil {
			if r.ignoreMissing && errors.Is(err, syscall.ENOENT) {
				return true
			}
			r.fail(p, err)
			return false
		}
		inv.Errorf("refusing to remove %s or %s directory: skipping %s", inv.QuoteAlways("."), inv.QuoteAlways(".."), inv.QuoteAlways(p))
		return false
	}
	if r.recursive && preserve {
		if inv.IsRoot(p) {
			walk.RefuseRoot(inv, p)
			return false
		}
	}
	fsys, name, err := inv.Resolve(p)
	var info fs.FileInfo
	if err == nil {
		info, err = fs.Lstat(fsys, name)
	}
	slash := trimmed != p
	if err == nil && slash && info.Mode()&fs.ModeSymlink != 0 {
		// A slash after a link names the directory that the link names.
		if t, serr := fs.Stat(fsys, name); serr == nil && t.IsDir() {
			info = t
		} else {
			err = syscall.ENOTDIR
		}
	}
	if err == nil && slash && !info.IsDir() {
		err = syscall.ENOTDIR
	}
	if err != nil {
		err = applet.Unwrap(err)
		if r.ignoreMissing && (errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ENOTDIR)) {
			return true
		}
		r.fail(p, err)
		return false
	}
	if !info.IsDir() || !r.recursive {
		if info.IsDir() && !r.dirs {
			r.fail(p, syscall.EISDIR)
			return false
		}
		if !r.confirm(p, info) {
			return true
		}
		if err := removeRoot(fsys, name, slash, info.IsDir()); err != nil {
			r.fail(p, applet.Unwrap(err))
			return false
		}
		r.removed(p, info.IsDir())
		return true
	}
	if preserveAll && otherDevice(fsys, name, info) {
		inv.Errorf("skipping %s, since it's on a different device", inv.QuoteAlways(p))
		inv.Errorf("and --preserve-root=all is in effect")
		return false
	}
	r.kept, r.failed = r.kept[:0], false
	follow := walk.Physical
	if slash {
		follow = walk.CommandLine
	}
	err = walk.Walk(ctx, inv, p, walk.Options{Follow: follow, Post: true, OneFS: r.oneFS}, func(e *walk.Entry) error {
		return r.entry(e)
	})
	return !r.failed && (err == nil || errors.Is(err, walk.SkipDir))
}

// otherDevice reports whether the directory name of fsys, whose
// information is info, is on another device than its parent.
func otherDevice(fsys fs.FS, name string, info fs.FileInfo) bool {
	parent, err := fs.Stat(fsys, path.Join(name, ".."))
	if err != nil {
		return false
	}
	a, aok := vfs.StatOf(info)
	b, bok := vfs.StatOf(parent)
	return aok && bok && a.Dev != b.Dev
}

// keep records that a file at the depth depth stays, so that each directory
// above it stays too.
func (r *remover) keep(depth int) {
	for len(r.kept) <= depth {
		r.kept = append(r.kept, false)
	}
	for i := 0; i <= depth; i++ {
		r.kept[i] = true
	}
}

// entry removes the file of a walk. A directory is removed after its
// entries.
func (r *remover) entry(e *walk.Entry) error {
	switch {
	case e.Err != nil && !e.Post:
		r.fail(e.Path, applet.Unwrap(e.Err))
		r.failed = true
		r.keep(e.Depth)
		return nil
	case e.Info.IsDir() && !e.Post:
		for len(r.kept) <= e.Depth {
			r.kept = append(r.kept, false)
		}
		r.kept[e.Depth] = false
		if r.ask == askAlways && !r.empty(e) {
			if !r.yes(fmt.Sprintf("%s: descend into directory %s? ", r.inv.Name(), r.inv.QuoteAlways(e.Path))) {
				r.keep(e.Depth)
				return walk.SkipDir
			}
		}
		return nil
	case e.Info.IsDir():
		if e.Depth < len(r.kept) && r.kept[e.Depth] {
			return nil
		}
	}
	if !r.confirm(e.Path, e.Info) {
		// GNU rm goes on to the directory above a file that the user
		// keeps, and leaves the one above a directory that the user keeps.
		if e.Info.IsDir() {
			r.keep(e.Depth)
		}
		return nil
	}
	var err error
	if e.Parent != nil {
		err = e.Parent.Remove(e.Name, e.Info.IsDir())
	} else {
		err = removeRoot(e.FS, e.FSName, strings.HasSuffix(e.Path, "/"), true)
	}
	if err != nil {
		if e.Post && e.Err != nil {
			err = e.Err
		}
		r.fail(e.Path, applet.Unwrap(err))
		r.failed = true
		r.keep(e.Depth)
		return nil
	}
	r.removed(e.Path, e.Info.IsDir())
	return nil
}

// empty reports whether the directory of e holds no entry.
func (r *remover) empty(e *walk.Entry) bool {
	fsys, name, err := r.inv.Resolve(e.Path)
	if err != nil {
		return false
	}
	entries, err := fs.ReadDir(fsys, name)
	return err == nil && len(entries) == 0
}

// removeRoot removes the file name of fsys, an operand. slash is true when
// the operand ends in a slash.
func removeRoot(fsys fs.FS, name string, slash, dir bool) error {
	if slash && dir {
		// A slash after a link to a directory: rmdir(2) refuses the link.
		if info, err := fs.Lstat(fsys, name); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return syscall.ENOTDIR
		}
	}
	return removeName(fsys, name, dir)
}

// removeName removes the file name of fsys through its open parent.
func removeName(fsys fs.FS, name string, dir bool) error {
	parent, err := vfs.OpenDir(fsys, path.Dir(name))
	if errors.Is(err, errors.ErrUnsupported) {
		return vfs.Remove(fsys, name)
	}
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Remove(path.Base(name), dir)
}

// removed reports the removal of p with -v.
func (r *remover) removed(p string, dir bool) {
	if !r.verbose {
		return
	}
	what := "removed"
	if dir {
		what = "removed directory"
	}
	fmt.Fprintf(r.inv.Stdout, "%s %s\n", what, r.inv.QuoteAlways(p))
}

// fail writes the error err of the removal of p.
func (r *remover) fail(p string, err error) {
	r.inv.Errorf("cannot remove %s: %s", r.inv.QuoteAlways(p), applet.ErrorText(err))
}

// confirm asks whether to remove the file p, when rm asks. It reports
// whether to go on.
func (r *remover) confirm(p string, info fs.FileInfo) bool {
	if r.ask == askNever || r.ask != askAlways && !r.terminal {
		return true
	}
	protected := false
	if info.Mode()&fs.ModeSymlink == 0 {
		if fsys, name, err := r.inv.Resolve(p); err == nil {
			protected = vfs.Access(fsys, name, vfs.AccessWrite) != nil
		}
	}
	if r.ask != askAlways && !protected {
		return true
	}
	what := kind(info)
	if protected {
		what = "write-protected " + what
	}
	return r.yes(fmt.Sprintf("%s: remove %s %s? ", r.inv.Name(), what, r.inv.QuoteAlways(p)))
}

// kind returns the kind of the file of info, as rm names it in a question.
func kind(info fs.FileInfo) string {
	m := info.Mode()
	switch {
	case m.IsRegular() && info.Size() == 0:
		return "regular empty file"
	case m.IsRegular():
		return "regular file"
	case m.IsDir():
		return "directory"
	case m&fs.ModeSymlink != 0:
		return "symbolic link"
	case m&fs.ModeNamedPipe != 0:
		return "fifo"
	case m&fs.ModeSocket != 0:
		return "socket"
	case m&fs.ModeCharDevice != 0:
		return "character special file"
	case m&fs.ModeDevice != 0:
		return "block special file"
	}
	return "weird file"
}
