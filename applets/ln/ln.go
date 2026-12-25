// Package ln is the applet ln, which follows ln of GNU coreutils (D47,
// D51).
package ln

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
	"github.com/xo/hail/applets/internal/backup"
	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/applets/link"
	"github.com/xo/hail/applets/realpath"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Ln is the applet ln.
var Ln = &applet.Command{Name: "ln", Run: run}

// linker holds the options of one run of ln.
type linker struct {
	created     backup.Created
	inv         *applet.Invocation
	in          *bufio.Reader
	symbolic    bool
	force       bool
	interactive bool
	logical     bool
	noDeref     bool
	relative    bool
	dirs        bool
	verbose     bool
	backup      backup.Mode
	suffix      string
}

// run runs ln.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	l := &linker{inv: inv, created: backup.Created{}}
	var bo backup.Options
	var targets []string
	var noTarget bool
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "make links to files",
		Operands: "TARGET... [LINK_NAME | DIRECTORY]",
		Flags: ox.Flags().
			Hook("b", "make a backup of each file that a link replaces", func(*ox.Context) { bo.Backup = true }, ox.Short("b"), ox.ShortOnly()).
			Var("backup", "make a backup as CONTROL says: none, simple, existing or numbered", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) { bo.Backup, bo.Control, bo.ControlSet = true, s, s != "" }), ox.OptionalValue("CONTROL")).
			Bool("directory", "allow a hard link to a directory, which the system refuses to most users", ox.Short("d"), ox.Aliases("F"), ox.Bind(&l.dirs)).
			Hook("force", "remove a file that a link replaces", func(*ox.Context) { l.force, l.interactive = true, false }, ox.Short("f")).
			Hook("interactive", "ask before a link replaces a file", func(*ox.Context) { l.interactive, l.force = true, false }, ox.Short("i")).
			Hook("logical", "make a hard link to the file that a symbolic link names", func(*ox.Context) { l.logical = true }, ox.Short("L")).
			Bool("no-dereference", "treat a LINK_NAME that is a symbolic link to a directory as a file", ox.Short("n"), ox.Bind(&l.noDeref)).
			Hook("physical", "make a hard link to a symbolic link itself (the default)", func(*ox.Context) { l.logical = false }, ox.Short("P")).
			Bool("relative", "with -s, make the text of each link relative to the link", ox.Short("r"), ox.Bind(&l.relative)).
			Bool("symbolic", "make symbolic links, not hard links", ox.Short("s"), ox.Bind(&l.symbolic)).
			String("suffix", "end the name of a backup with SUFFIX", ox.Short("S"), ox.Spec("SUFFIX"), ox.BindSet(&bo.Suffix, &bo.SuffixSet)).
			Array("target-directory", "make the links in DIRECTORY", ox.Short("t"), ox.Spec("DIRECTORY"), ox.Bind(&targets)).
			Bool("no-target-directory", "treat LINK_NAME as a file, never as a directory", ox.Short("T"), ox.Bind(&noTarget)).
			Bool("verbose", "report each link", ox.Short("v"), ox.Bind(&l.verbose)),
	})
	if !ok {
		return res
	}
	var backupErr *backup.Error
	l.backup, l.suffix, backupErr = backup.Parse(inv, bo)
	if l.relative && !l.symbolic {
		inv.Errorf("cannot do --relative without --symbolic")
		return applet.Exit(1)
	}
	if len(targets) > 1 {
		inv.Errorf("multiple target directories specified")
		return applet.Exit(1)
	}
	if len(targets) == 1 && noTarget {
		inv.Errorf("cannot combine --target-directory (-t) and --no-target-directory (-T)")
		return applet.Exit(1)
	}
	if len(ops) == 0 {
		return inv.Usage(1, "missing file operand")
	}
	var dir string
	switch {
	case len(targets) == 1:
		dir = targets[0]
		info, err := inv.Stat(dir)
		switch {
		case err != nil:
			inv.Errorf("failed to access %s: %s", inv.QuoteAlways(dir), applet.ErrorText(err))
			return applet.Exit(1)
		case !info.IsDir():
			inv.Errorf("target %s is not a directory", inv.QuoteAlways(dir))
			return applet.Exit(1)
		}
	case noTarget && len(ops) == 1:
		return inv.Usage(1, "missing destination file operand after %s", inv.QuoteAlways(ops[0]))
	case noTarget && len(ops) > 2:
		return inv.Usage(1, "extra operand %s", inv.QuoteAlways(ops[2]))
	case noTarget:
	case len(ops) == 1:
		dir = "."
	default:
		last := ops[len(ops)-1]
		if l.isDir(last) {
			dir, ops = last, ops[:len(ops)-1]
		} else if len(ops) > 2 {
			stat := inv.Stat
			if l.noDeref {
				stat = inv.Lstat
			}
			if _, err := stat(last); err != nil {
				inv.Errorf("target %s: %s", inv.QuoteAlways(last), applet.ErrorText(err))
			} else {
				inv.Errorf("target %s: %s", inv.QuoteAlways(last), applet.ErrorText(syscall.ENOTDIR))
			}
			return applet.Exit(1)
		}
	}
	if backupErr != nil {
		// GNU ln makes the first link when it needs no backup, and then
		// refuses the backup type.
		if dir == "" {
			l.backup, l.verbose = backup.None, false
			if _, err := inv.Lstat(ops[1]); err != nil {
				l.link(ops[0], ops[1])
			}
		}
		backupErr.Write(inv)
		return inv.Usage(1, "")
	}
	l.in = bufio.NewReader(inv.Stdin)
	status := 0
	if dir == "" {
		if !l.link(ops[0], ops[1]) {
			status = 1
		}
		return applet.Exit(status)
	}
	for _, src := range ops {
		if ctx.Err() != nil {
			break
		}
		if !l.link(src, join(dir, path.Base(strings.TrimRight(src, "/")))) {
			status = 1
		}
	}
	return applet.Exit(status)
}

// isDir reports whether the last operand p names a directory that the links
// go into. With -n, a symbolic link to a directory is a file.
func (l *linker) isDir(p string) bool {
	if l.noDeref {
		if info, err := l.inv.Lstat(p); err == nil && info.Mode()&fs.ModeSymlink != 0 && !strings.HasSuffix(p, "/") {
			return false
		}
	}
	info, err := l.inv.Stat(p)
	return err == nil && info.IsDir()
}

// join returns the path of the file name in the directory dir.
func join(dir, name string) string {
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

// yes writes the question q on the standard error and reads an answer.
func (l *linker) yes(q string) bool {
	_, _ = io.WriteString(l.inv.Stderr, q)
	line, err := l.in.ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	return line[0] == 'y' || line[0] == 'Y'
}

// same reports whether the info a and b describe one file.
func same(a, b fs.FileInfo) bool {
	// vfs.SameFile also compares the files of Windows, which have no
	// device and inode in their information.
	return vfs.SameFile(a, b)
}

// link makes the link dest to src. It reports whether it passed.
func (l *linker) link(src, dest string) bool {
	inv := l.inv
	var srcInfo fs.FileInfo
	var err error
	if !l.symbolic {
		if l.logical {
			srcInfo, err = inv.Stat(src)
		} else {
			srcInfo, err = inv.Lstat(src)
		}
		if err != nil {
			inv.Errorf("failed to access %s: %s", inv.QuoteAlways(src), applet.ErrorText(err))
			return false
		}
		if srcInfo.IsDir() && !l.dirs {
			inv.Errorf("%s: hard link not allowed for directory", inv.QuoteFile(src))
			return false
		}
	}
	text := src
	if l.relative {
		text = l.relativeText(src, dest)
	}
	dfs, dname, err := inv.Resolve(dest)
	if err != nil {
		l.fail(src, text, dest, err)
		return false
	}
	var backupName string
	if destInfo, err := fs.Lstat(dfs, dname); err == nil && !strings.HasSuffix(dest, "/") {
		if destInfo.IsDir() && (l.force || l.interactive || l.backup != backup.None) {
			inv.Errorf("%s: cannot overwrite directory", inv.QuoteFile(dest))
			return false
		}
		if l.force || l.backup != backup.None {
			stat := inv.Stat
			if !l.symbolic && !l.logical {
				stat = inv.Lstat
			}
			// A symbolic link in place of its own target, whose data is in
			// the backup, is what the user asks for.
			s, err := stat(src)
			if err == nil && same(s, destInfo) && (l.symbolic && l.backup == backup.None || !l.symbolic && realpath.SameEntry(inv, src, dest)) {
				inv.Errorf("%s and %s are the same file", inv.QuoteAlways(src), inv.QuoteAlways(dest))
				return false
			}
		}
		if !l.symbolic && (l.force || l.interactive || l.backup != backup.None) && l.created.Refuses(dest, l.backup) {
			inv.Errorf("will not overwrite just-created %s with %s", inv.QuoteAlways(dest), inv.QuoteAlways(src))
			return false
		}
		if l.interactive && !l.yes(fmt.Sprintf("%s: replace %s? ", inv.Name(), inv.QuoteAlways(dest))) {
			return false
		}
		if l.backup != backup.None {
			b, err := backup.Make(dfs, dname, l.backup, l.suffix)
			if err != nil {
				inv.Errorf("cannot backup %s: %s", inv.QuoteAlways(dest), applet.ErrorText(err))
				return false
			}
			backupName = dest + strings.TrimPrefix(b, dname)
			if _, err := fs.Lstat(dfs, dname); err == nil {
				// The old backup was the same file, and then rename(2) leaves
				// both names.
				if err := vfs.Remove(dfs, dname); err != nil {
					inv.Errorf("cannot remove %s: %s", inv.QuoteAlways(dest), applet.ErrorText(err))
					return false
				}
			}
		} else if l.force || l.interactive {
			if err := vfs.Remove(dfs, dname); err != nil {
				inv.Errorf("cannot remove %s: %s", inv.QuoteAlways(dest), applet.ErrorText(err))
				return false
			}
		}
	}
	switch {
	case l.symbolic && (text == "" || strings.HasSuffix(dest, "/") || path.Base(dest) == "."):
		// Linux refuses an empty text, and a new name that ends in a
		// slash.
		err = syscall.ENOENT
		if _, lerr := fs.Lstat(dfs, dname); lerr == nil {
			err = syscall.EEXIST
		}
	case l.symbolic:
		err = vfs.Symlink(dfs, text, dname)
	case strings.HasSuffix(dest, "/") || path.Base(dest) == ".":
		// Linux makes no such name.
		err = syscall.ENOENT
		if _, lerr := inv.Stat(dest); !errors.Is(lerr, fs.ErrNotExist) {
			err = syscall.EEXIST
		}
	case l.logical:
		var tfs fs.FS
		var tname string
		if tfs, tname, err = walk.Target(inv, src); err == nil {
			if tfs != dfs {
				err = syscall.EXDEV
			} else {
				err = vfs.Link(tfs, tname, dname)
			}
		}
	default:
		err = link.HardLink(inv, src, dest)
	}
	if err != nil {
		l.fail(src, text, dest, err)
		return false
	}
	l.created.Add(dest)
	if l.verbose {
		arrow := "=>"
		if l.symbolic {
			arrow = "->"
		}
		if backupName != "" {
			fmt.Fprintf(inv.Stdout, "%s ~ ", inv.QuoteAlways(backupName))
		}
		fmt.Fprintf(inv.Stdout, "%s %s %s\n", inv.QuoteAlways(dest), arrow, inv.QuoteAlways(text))
	}
	return true
}

// relativeText returns the text of a link at dest to src that is relative
// to the directory of dest.
func (l *linker) relativeText(src, dest string) string {
	opts := realpath.Options{Missing: realpath.Any}
	s, err := realpath.Canonicalize(l.inv, src, opts)
	if err != nil {
		return src
	}
	d, err := realpath.Canonicalize(l.inv, path.Dir(strings.TrimRight(dest, "/")), opts)
	if err != nil {
		return src
	}
	return realpath.Relative(s, d)
}

// fail writes the error err of the link dest to src, whose text is text.
func (l *linker) fail(src, text, dest string, err error) {
	inv := l.inv
	err = applet.Unwrap(err)
	q := inv.QuoteAlways
	msg := applet.ErrorText(err)
	switch {
	case l.symbolic && (text == "" || errors.Is(err, syscall.ENAMETOOLONG)):
		inv.Errorf("failed to create symbolic link %s -> %s: %s", q(dest), q(text), msg)
	case l.symbolic:
		inv.Errorf("failed to create symbolic link %s: %s", q(dest), msg)
	case errors.Is(err, syscall.EMLINK):
		inv.Errorf("failed to create hard link to %s: %s", q(src), msg)
	case errors.Is(err, syscall.EEXIST), errors.Is(err, syscall.EDQUOT), errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EROFS):
		inv.Errorf("failed to create hard link %s: %s", q(dest), msg)
	default:
		inv.Errorf("failed to create hard link %s => %s: %s", q(dest), q(src), msg)
	}
}
