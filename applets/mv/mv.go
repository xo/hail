// Package mv is the applet mv, which follows mv of GNU coreutils 9.12 (D47,
// D51). It renames files, and moves them into a directory. A move to
// another file system copies the tree and then removes it.
package mv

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
	"github.com/xo/hail/applets/internal/backup"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/applets/realpath"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Mv is the applet mv.
var Mv = &applet.Command{Name: "mv", Run: run}

// What mv does with a target that exists, as -f, -i and -n say. The last
// of them wins.
const (
	askUnset = iota
	askForce
	askAlways
	askSkip
)

// What --update says.
const (
	updateAll = iota
	updateNone
	updateNoneFail
	updateOlder
)

// updateWords are the words of --update, in the order of the constants.
var updateWords = []string{"all", "none", "none-fail", "older"}

// mover holds the options of one run of mv.
type mover struct {
	inv      *applet.Invocation
	in       *bufio.Reader
	terminal bool
	ask      int
	update   int
	exchange bool
	noCopy   bool
	strip    bool
	verbose  bool
	backup   backup.Mode
	suffix   string
}

// rename renames a file. A test replaces it to make a move to another file
// system.
var rename = vfs.Rename

// run runs mv.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	m := &mover{inv: inv}
	var bo backup.Options
	var targets []string
	var noTarget, debug bool
	setUpdate := func(_ *ox.Context, v string) error {
		if v == "" && !argmatch.HasValue(inv.Args[1:], "update") {
			m.update = updateOlder
			return nil
		}
		i := argmatch.Match(v, updateWords, nil)
		if i < 0 {
			return argmatch.Fail(inv, 1, "--update", v, i, updateWords, nil)
		}
		m.update = i
		return nil
	}
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "rename SOURCE to DEST, or move each SOURCE into DIRECTORY",
		Operands: "SOURCE... DEST | SOURCE... DIRECTORY",
		Flags: ox.Flags().
			Hook("b", "make a backup of each file that a move replaces", func(*ox.Context) { bo.Backup = true }, ox.Short("b"), ox.ShortOnly()).
			Var("backup", "make a backup as CONTROL says: none, simple, existing or numbered", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) { bo.Backup, bo.Control, bo.ControlSet = true, s, s != "" }), ox.OptionalValue("CONTROL")).
			Bool("debug", "accepted, and has no effect", ox.Bind(&debug)).
			Bool("exchange", "swap each SOURCE and DEST", ox.Bind(&m.exchange)).
			Hook("force", "replace a file that exists without a question", func(*ox.Context) { m.ask = askForce }, ox.Short("f")).
			Hook("interactive", "ask before a move replaces a file", func(*ox.Context) { m.ask = askAlways }, ox.Short("i")).
			Hook("no-clobber", "never replace a file that exists", func(*ox.Context) { m.ask = askSkip }, ox.Short("n")).
			Bool("no-copy", "fail, and do not copy, when a move goes to another file system", ox.Bind(&m.noCopy)).
			Bool("strip-trailing-slashes", "drop each slash at the end of each SOURCE", ox.Bind(&m.strip)).
			String("suffix", "end the name of a backup with SUFFIX", ox.Short("S"), ox.Spec("SUFFIX"), ox.BindSet(&bo.Suffix, &bo.SuffixSet)).
			Array("target-directory", "move each SOURCE into DIRECTORY", ox.Short("t"), ox.Spec("DIRECTORY"), ox.Bind(&targets)).
			Bool("no-target-directory", "treat DEST as a file, never as a directory", ox.Short("T"), ox.Bind(&noTarget)).
			Var("update", "replace only as UPDATE says: all, none, none-fail, or older (the default)", ox.HookT,
				ox.Default(setUpdate), ox.OptionalValue("UPDATE")).
			Hook("u", "replace a file only when it is older, as --update=older", func(*ox.Context) { m.update = updateOlder }, ox.Short("u"), ox.ShortOnly()).
			Bool("verbose", "report each move", ox.Short("v"), ox.Bind(&m.verbose)).
			Bool("context", "accepted, and has no effect without SELinux", ox.Short("Z")),
	})
	if !ok {
		return res
	}
	_ = debug
	if len(targets) > 1 {
		inv.Errorf("multiple target directories specified")
		return applet.Exit(1)
	}
	switch {
	case len(ops) == 0:
		return inv.Usage(1, "missing file operand")
	case len(targets) == 0 && len(ops) == 1:
		return inv.Usage(1, "missing destination file operand after %s", inv.QuoteAlways(ops[0]))
	case noTarget && len(targets) == 0 && len(ops) > 2:
		return inv.Usage(1, "extra operand %s", inv.QuoteAlways(ops[2]))
	}
	if len(targets) == 1 && noTarget {
		inv.Errorf("cannot combine --target-directory (-t) and --no-target-directory (-T)")
		return applet.Exit(1)
	}
	var dir string
	switch {
	case len(targets) == 1:
		dir = targets[0]
		info, err := inv.Stat(dir)
		switch {
		case err != nil:
			inv.Errorf("target directory %s: %s", inv.QuoteAlways(dir), applet.ErrorText(applet.Unwrap(err)))
			return applet.Exit(1)
		case !info.IsDir():
			inv.Errorf("target directory %s: %s", inv.QuoteAlways(dir), applet.ErrorText(syscall.ENOTDIR))
			return applet.Exit(1)
		}
	case noTarget:
	default:
		last := ops[len(ops)-1]
		info, err := inv.Stat(last)
		switch {
		case err == nil && info.IsDir():
			dir, ops = last, ops[:len(ops)-1]
		case len(ops) > 2 && err != nil:
			inv.Errorf("target %s: %s", inv.QuoteAlways(last), applet.ErrorText(applet.Unwrap(err)))
			return applet.Exit(1)
		case len(ops) > 2:
			inv.Errorf("target %s: %s", inv.QuoteAlways(last), applet.ErrorText(syscall.ENOTDIR))
			return applet.Exit(1)
		}
	}
	m.in = bufio.NewReader(inv.Stdin)
	m.terminal = inv.IsTerminal(0)
	conflict := bo.Backup && (m.exchange || m.ask == askSkip || m.update == updateNone || m.update == updateNoneFail)
	var backupErr *backup.Error
	m.backup, m.suffix, backupErr = backup.Parse(inv, bo)
	if conflict || backupErr != nil {
		// GNU mv makes a single move that needs no backup, and then
		// refuses the options.
		if dir == "" && !m.exchange {
			m.backup, m.verbose = backup.None, false
			if _, err := inv.Lstat(ops[1]); err != nil {
				m.move(ctx, ops[0], ops[1])
			}
		}
		if conflict {
			return inv.Usage(1, "cannot combine --backup with --exchange, -n, or --update=none-fail")
		}
		backupErr.Write(inv)
		return inv.Usage(1, "")
	}
	status := 0
	if dir == "" {
		if !m.move(ctx, ops[0], ops[1]) {
			status = 1
		}
		return applet.Exit(status)
	}
	for _, src := range ops {
		if ctx.Err() != nil {
			break
		}
		if !m.move(ctx, src, join(dir, path.Base(strings.TrimRight(src, "/")))) {
			status = 1
		}
	}
	return applet.Exit(status)
}

// join returns the path of the file name in the directory dir.
func join(dir, name string) string {
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

// stripSlashes returns p without the slashes at its end. It keeps one
// slash of a path that holds only slashes.
func stripSlashes(p string) string {
	if t := strings.TrimRight(p, "/"); t != "" {
		return t
	}
	return p
}

// yes writes the question q on the standard error and reads an answer.
func (m *mover) yes(q string) bool {
	_, _ = io.WriteString(m.inv.Stderr, q)
	line, err := m.in.ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	return line[0] == 'y' || line[0] == 'Y'
}

// lstat returns the information of the source p. A slash at the end makes
// it follow a link, and fail on a file that is not a directory, as
// lstat(2) does.
func (m *mover) lstat(p string) (fs.FileInfo, error) {
	if !strings.HasSuffix(p, "/") {
		return m.inv.Lstat(p)
	}
	info, err := m.inv.Stat(p)
	if err == nil && !info.IsDir() {
		return nil, syscall.ENOTDIR
	}
	return info, err
}

// id returns the device and the inode of the file that info describes.
func id(info fs.FileInfo) ([2]uint64, bool) {
	key, _, ok := vfs.FileID(info)
	return key, ok
}

// sameFile reports whether info a and b describe one file.
func sameFile(a, b fs.FileInfo) bool {
	// vfs.SameFile also compares the files of Windows, which have no
	// device and inode in their information.
	return vfs.SameFile(a, b)
}

// sameEntry reports whether the paths a and b name one entry of a
// directory.
func (m *mover) sameEntry(a, b string) bool {
	opts := realpath.Options{Missing: realpath.Any}
	da, err := realpath.Canonicalize(m.inv, path.Dir(strings.TrimRight(a, "/")), opts)
	if err != nil {
		return false
	}
	db, err := realpath.Canonicalize(m.inv, path.Dir(strings.TrimRight(b, "/")), opts)
	if err != nil {
		return false
	}
	return da == db && path.Base(strings.TrimRight(a, "/")) == path.Base(strings.TrimRight(b, "/"))
}

// move moves the file src to dest. It reports whether it passed.
func (m *mover) move(ctx context.Context, src, dest string) bool {
	inv := m.inv
	q := inv.QuoteAlways
	shown := src
	if m.strip {
		shown, dest = stripSlashes(src), stripSlashes(dest)
	}
	if dest == "" {
		// GNU mv reads an empty DEST as the working directory, once it
		// has found the source.
		if info, err := m.lstat(src); err == nil && !info.IsDir() {
			inv.Errorf("cannot overwrite directory %s with non-directory %s", q(dest), q(shown))
			return false
		}
	}
	srcInfo, err := m.lstat(src)
	if err != nil {
		inv.Errorf("cannot stat %s: %s", q(shown), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	sfs, sname, err := inv.Resolve(src)
	if err != nil {
		inv.Errorf("cannot stat %s: %s", q(shown), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	dfs, dname, err := inv.Resolve(dest)
	if err != nil {
		m.fail(shown, dest, err)
		return false
	}
	var backupName string
	destInfo, derr := fs.Lstat(dfs, dname)
	if errors.Is(applet.Unwrap(derr), syscall.ENOTDIR) {
		inv.Errorf("cannot stat %s: %s", q(dest), applet.ErrorText(syscall.ENOTDIR))
		return false
	}
	if strings.HasSuffix(dest, "/") {
		if _, err := m.lstat(dest); errors.Is(applet.Unwrap(err), syscall.ENOTDIR) {
			inv.Errorf("cannot stat %s: %s", q(dest), applet.ErrorText(syscall.ENOTDIR))
			return false
		}
	}
	if derr == nil {
		switch {
		case m.ask == askSkip:
			return true
		case m.update == updateNone:
			return true
		case m.update == updateNoneFail:
			inv.Errorf("not replacing %s", q(dest))
			return false
		case m.update == updateOlder && !srcInfo.IsDir() && !destInfo.ModTime().Before(srcInfo.ModTime()):
			return true
		}
		if m.same(src, dest, srcInfo, destInfo) {
			inv.Errorf("%s and %s are the same file", q(shown), q(dest))
			return false
		}
		switch {
		case m.ask == askAlways:
			if !m.yes(fmt.Sprintf("%s: overwrite %s? ", inv.Name(), q(dest))) {
				return false
			}
		case m.ask == askUnset && m.terminal && destInfo.Mode()&fs.ModeSymlink == 0 && vfs.Access(dfs, dname, vfs.AccessWrite) != nil:
			bits := mode.FromFileMode(destInfo.Mode())
			if !m.yes(fmt.Sprintf("%s: replace %s, overriding mode %04o (%s)? ", inv.Name(), q(dest), bits, mode.String(bits))) {
				return false
			}
		}
		if !m.exchange {
			switch {
			case srcInfo.IsDir() && !destInfo.IsDir():
				inv.Errorf("cannot overwrite non-directory %s with directory %s", q(dest), q(shown))
				return false
			case !srcInfo.IsDir() && destInfo.IsDir():
				inv.Errorf("cannot overwrite directory %s with non-directory %s", q(dest), q(shown))
				return false
			}
		}
		if backup.Destroys(dfs, dname, m.backup, m.suffix, src, srcInfo) {
			inv.Errorf("backing up %s might destroy source;  %s not moved", q(dest), q(shown))
			return false
		}
		if m.backup != backup.None {
			b, err := backup.Make(dfs, dname, m.backup, m.suffix)
			if err != nil {
				inv.Errorf("cannot backup %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
				return false
			}
			backupName = dest + strings.TrimPrefix(b, dname)
		}
	} else if m.exchange && sfs == dfs && sname == dname {
		inv.Errorf("%s and %s are the same file", q(shown), q(dest))
		return false
	}
	if m.exchange {
		if err := m.swap(sfs, sname, dfs, dname); err != nil {
			text := applet.ErrorText(applet.Unwrap(err))
			if errors.Is(applet.Unwrap(err), syscall.ENOENT) {
				// GNU mv 9.12 reports a missing DEST so.
				text = "Unknown error -1"
			}
			inv.Errorf("cannot exchange %s and %s: %s", q(shown), q(dest), text)
			return false
		}
		if m.verbose {
			fmt.Fprintf(inv.Stdout, "exchanged %s <-> %s\n", q(shown), q(dest))
		}
		return true
	}
	err = m.renameOne(sfs, sname, src, dfs, dname, dest, srcInfo, derr == nil)
	if errors.Is(err, syscall.EXDEV) && !m.noCopy {
		return m.across(ctx, sfs, sname, shown, dfs, dname, dest, derr == nil)
	}
	if err != nil {
		m.fail(shown, dest, err)
		return false
	}
	if m.verbose {
		fmt.Fprintf(inv.Stdout, "renamed %s -> %s", q(shown), q(dest))
		if backupName != "" {
			fmt.Fprintf(inv.Stdout, " (backup: %s)", q(backupName))
		}
		fmt.Fprintln(inv.Stdout)
	}
	return true
}

// same reports whether src and dest name one file, so that the move would
// lose it. A backup keeps a hard link, and a file that a link names.
func (m *mover) same(src, dest string, srcInfo, destInfo fs.FileInfo) bool {
	if sameFile(srcInfo, destInfo) {
		return m.backup == backup.None || m.exchange || m.sameEntry(src, dest)
	}
	if srcInfo.Mode()&fs.ModeSymlink == 0 || destInfo.Mode()&fs.ModeSymlink != 0 || m.backup != backup.None {
		return false
	}
	target, err := m.inv.Stat(src)
	return err == nil && sameFile(target, destInfo)
}

// swap swaps the files sname of sfs and dname of dfs.
func (m *mover) swap(sfs fs.FS, sname string, dfs fs.FS, dname string) error {
	if sfs != dfs {
		return syscall.EXDEV
	}
	return vfs.Exchange(sfs, sname, dname)
}

// renameOne renames the file sname of sfs, the path src, to dname of dfs,
// the path dest. exists is true when dest exists.
func (m *mover) renameOne(sfs fs.FS, sname, src string, dfs fs.FS, dname, dest string, srcInfo fs.FileInfo, exists bool) error {
	switch {
	case strings.HasSuffix(src, "/") && srcInfo.IsDir():
		// rename(2) refuses a link to a directory that a slash follows.
		if l, err := fs.Lstat(sfs, sname); err == nil && l.Mode()&fs.ModeSymlink != 0 {
			return syscall.ENOTDIR
		}
	case strings.HasSuffix(dest, "/") && !exists && !srcInfo.IsDir():
		return syscall.ENOTDIR
	}
	if base := path.Base(strings.TrimRight(src, "/")); (base == "." || base == "..") && srcInfo.IsDir() {
		// rename(2) refuses a path that ends in "." or "..".
		return syscall.EBUSY
	}
	if sfs != dfs {
		return syscall.EXDEV
	}
	if srcInfo.IsDir() && (dname == sname || strings.HasPrefix(dname, sname+"/")) {
		// rename(2) of Linux refuses a move of a directory into itself
		// with EINVAL. Windows refuses it with another error, or none.
		return syscall.EINVAL
	}
	return rename(sfs, sname, dname)
}

// fail writes the error err of the move of src to dest.
func (m *mover) fail(src, dest string, err error) {
	inv := m.inv
	q := inv.QuoteAlways
	err = applet.Unwrap(err)
	switch {
	case errors.Is(err, syscall.EINVAL):
		inv.Errorf("cannot move %s to a subdirectory of itself, %s", q(src), q(dest))
	case errors.Is(err, syscall.ENOTEMPTY), errors.Is(err, syscall.EEXIST):
		inv.Errorf("cannot overwrite %s: %s", q(dest), applet.ErrorText(err))
	default:
		inv.Errorf("cannot move %s to %s: %s", q(src), q(dest), applet.ErrorText(err))
	}
}
