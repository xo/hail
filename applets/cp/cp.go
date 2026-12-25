// Package cp is the applet cp, which follows cp of GNU coreutils 9.12 (D47,
// D51). It copies files and trees of files.
package cp

import (
	"bufio"
	"cmp"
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
	"github.com/xo/hail/applets/realpath"
	"github.com/xo/hail/internal/ptrsort"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Cp is the applet cp.
var Cp = &applet.Command{Name: "cp", Run: run}

// What cp does with a target that exists, as -f, -i and -n say.
const (
	askUnset = iota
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

// Which symbolic links cp follows, as -P, -H and -L say.
const (
	followUnset = iota
	followNever
	followCommandLine
	followAlways
)

// The words of --update, --preserve, --sparse and --reflink.
var (
	updateWords   = []string{"all", "none", "none-fail", "older"}
	preserveWords = []string{"mode", "timestamps", "ownership", "links", "context", "xattr", "all"}
	sparseWords   = []string{"never", "auto", "always"}
	reflinkWords  = []string{"auto", "always", "never"}
)

// preserved holds the attributes that cp keeps.
type preserved struct {
	mode, times, owner, links bool
}

// copier holds the options of one run of cp.
type copier struct {
	inv        *applet.Invocation
	in         *bufio.Reader
	recursive  bool
	follow     int
	hardLink   bool
	symLink    bool
	ask        int
	force      bool
	removeDest bool
	update     int
	keep       preserved
	attrsOnly  bool
	oneFS      bool
	parents    bool
	strip      bool
	verbose    bool
	keepLinks  bool
	noMode     bool
	backup     backup.Mode
	suffix     string
	// links maps the device and the inode of a file with more than one
	// link to the path of its copy, to keep the links with
	// --preserve=links.
	links map[[2]uint64]string
	// made holds the device and the inode of each directory that this run
	// made, so that a copy into itself stops.
	made map[[2]uint64]bool
}

// run runs cp.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	c := &copier{inv: inv, links: map[[2]uint64]string{}, made: map[[2]uint64]bool{}}
	var bo backup.Options
	var targets []string
	var noTarget, debug, ctxFlag, copyContents bool
	var keepSet, noKeep preserved
	setKeep := func(p *preserved, flag string, on bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, v string) error {
			if v == "" && flag == "--preserve" && !argmatch.HasValue(inv.Args[1:], "preserve") {
				p.mode, p.owner, p.times = on, on, on
				return nil
			}
			for _, w := range strings.Split(v, ",") {
				i := argmatch.Match(w, preserveWords, nil)
				if i < 0 {
					return argmatch.Fail(inv, 1, flag, w, i, preserveWords, nil)
				}
				switch preserveWords[i] {
				case "mode":
					p.mode = on
				case "timestamps":
					p.times = on
				case "ownership":
					p.owner = on
				case "links":
					p.links = on
				case "all":
					p.mode, p.times, p.owner, p.links = on, on, on, on
				}
			}
			return nil
		}
	}
	word := func(flag string, words []string, set *int) func(*ox.Context, string) error {
		return func(_ *ox.Context, v string) error {
			i := argmatch.Match(v, words, nil)
			if i < 0 {
				return argmatch.Fail(inv, 1, flag, v, i, words, nil)
			}
			if set != nil {
				*set = i
			}
			return nil
		}
	}
	var sparse, reflink int
	setUpdate := func(cx *ox.Context, v string) error {
		if v == "" && !argmatch.HasValue(inv.Args[1:], "update") {
			c.update = updateOlder
			return nil
		}
		return word("--update", updateWords, &c.update)(cx, v)
	}
	all := func(*ox.Context) {
		c.recursive, c.follow = true, followNever
		keepSet.mode, keepSet.times, keepSet.owner, keepSet.links = true, true, true, true
		noKeep = preserved{}
	}
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "copy SOURCE to DEST, or each SOURCE into DIRECTORY",
		Operands: "SOURCE... DEST | SOURCE... DIRECTORY",
		Flags: ox.Flags().
			Hook("archive", "copy trees, keep links and keep all attributes, as -dR --preserve=all", all, ox.Short("a")).
			Bool("attributes-only", "copy the attributes, and not the data", ox.Bind(&c.attrsOnly)).
			Hook("b", "make a backup of each file that a copy replaces", func(*ox.Context) { bo.Backup = true }, ox.Short("b"), ox.ShortOnly()).
			Var("backup", "make a backup as CONTROL says: none, simple, existing or numbered", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) { bo.Backup, bo.Control, bo.ControlSet = true, s, s != "" }), ox.OptionalValue("CONTROL")).
			Bool("copy-contents", "accepted, and has no effect", ox.Bind(&copyContents)).
			Hook("d", "copy links as links, and keep hard links, as --no-dereference --preserve=links", func(*ox.Context) {
				c.follow, keepSet.links = followNever, true
			}, ox.Short("d"), ox.ShortOnly()).
			Bool("debug", "accepted, and has no effect", ox.Bind(&debug)).
			Hook("force", "remove a target that cannot be opened, and try again", func(*ox.Context) { c.force = true }, ox.Short("f")).
			Hook("interactive", "ask before a copy replaces a file", func(*ox.Context) { c.ask = askAlways }, ox.Short("i")).
			Hook("H", "follow the links on the command line", func(*ox.Context) { c.follow = followCommandLine }, ox.Short("H"), ox.ShortOnly()).
			Bool("link", "make hard links, not copies", ox.Short("l"), ox.Bind(&c.hardLink)).
			Hook("dereference", "follow each link", func(*ox.Context) { c.follow = followAlways }, ox.Short("L")).
			Hook("no-clobber", "never replace a file that exists", func(*ox.Context) { c.ask = askSkip }, ox.Short("n")).
			Hook("no-dereference", "copy links as links", func(*ox.Context) { c.follow = followNever }, ox.Short("P")).
			Hook("p", "keep the mode, the owner and the times, as --preserve", func(*ox.Context) {
				keepSet.mode, keepSet.owner, keepSet.times = true, true, true
			}, ox.Short("p"), ox.ShortOnly()).
			Var("preserve", "keep the attributes ATTR: mode, ownership, timestamps, links, context, xattr or all", ox.HookT,
				ox.Default(setKeep(&keepSet, "--preserve", true)), ox.OptionalValue("ATTR")).
			Var("no-preserve", "do not keep the attributes ATTR", ox.HookT, ox.Default(setKeep(&noKeep, "--no-preserve", true)), ox.Spec("ATTR")).
			Bool("parents", "copy each SOURCE under DIRECTORY with its whole path", ox.Bind(&c.parents)).
			Hook("recursive", "copy directories and what they hold", func(*ox.Context) { c.recursive = true }, ox.Short("R"), ox.Aliases("r")).
			Var("reflink", "accepted: WHEN is auto, always or never", ox.HookT, ox.Default(word("--reflink", reflinkWords, &reflink)), ox.OptionalValue("WHEN")).
			Bool("remove-destination", "remove each target before the copy", ox.Bind(&c.removeDest)).
			Var("sparse", "accepted: WHEN is never, auto or always", ox.HookT, ox.Default(word("--sparse", sparseWords, &sparse)), ox.Spec("WHEN")).
			Bool("strip-trailing-slashes", "drop each slash at the end of each SOURCE", ox.Bind(&c.strip)).
			Bool("symbolic-link", "make symbolic links, not copies", ox.Short("s"), ox.Bind(&c.symLink)).
			String("suffix", "end the name of a backup with SUFFIX", ox.Short("S"), ox.Spec("SUFFIX"), ox.BindSet(&bo.Suffix, &bo.SuffixSet)).
			Array("target-directory", "copy each SOURCE into DIRECTORY", ox.Short("t"), ox.Spec("DIRECTORY"), ox.Bind(&targets)).
			Bool("no-target-directory", "treat DEST as a file, never as a directory", ox.Short("T"), ox.Bind(&noTarget)).
			Var("update", "replace only as UPDATE says: all, none, none-fail, or older (the default)", ox.HookT,
				ox.Default(setUpdate), ox.OptionalValue("UPDATE")).
			Hook("u", "replace a file only when it is older, as --update=older", func(*ox.Context) { c.update = updateOlder }, ox.Short("u"), ox.ShortOnly()).
			Bool("verbose", "report each copy", ox.Short("v"), ox.Bind(&c.verbose)).
			Bool("keep-directory-symlink", "follow a link to a directory that a target holds", ox.Bind(&c.keepLinks)).
			Bool("one-file-system", "stay on the file system of each SOURCE", ox.Short("x"), ox.Bind(&c.oneFS)).
			Bool("context", "accepted, and has no effect without SELinux", ox.Short("Z"), ox.Bind(&ctxFlag)),
	})
	if !ok {
		return res
	}
	_, _, _, _, _ = debug, ctxFlag, copyContents, sparse, reflink
	c.keep = preserved{
		mode:  keepSet.mode && !noKeep.mode,
		times: keepSet.times && !noKeep.times,
		owner: keepSet.owner && !noKeep.owner,
		links: keepSet.links && !noKeep.links,
	}
	c.noMode = noKeep.mode
	if c.follow == followUnset {
		c.follow = followAlways
		if c.recursive && !c.hardLink {
			c.follow = followNever
		}
	}
	if len(targets) > 1 {
		inv.Errorf("multiple target directories specified")
		return applet.Exit(1)
	}
	if bo.Backup && (c.ask == askSkip || c.update == updateNoneFail) {
		return inv.Usage(1, "--backup is mutually exclusive with -n or --update=none-fail")
	}
	var backupErr *backup.Error
	c.backup, c.suffix, backupErr = backup.Parse(inv, bo)
	if backupErr != nil {
		backupErr.Write(inv)
		return inv.Usage(1, "")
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
	if c.parents && dir == "" {
		return inv.Usage(1, "with --parents, the destination must be a directory")
	}
	c.in = bufio.NewReader(inv.Stdin)
	status := 0
	if dir == "" {
		if !c.root(ctx, ops[0], ops[1]) {
			status = 1
		}
		return applet.Exit(status)
	}
	for _, src := range ops {
		if ctx.Err() != nil {
			break
		}
		s := src
		if c.strip {
			s = stripSlashes(src)
		}
		var dest string
		if c.parents {
			var ok bool
			if dest, ok = c.makeParents(s, dir); !ok {
				status = 1
				continue
			}
		} else {
			dest = join(dir, path.Base(strings.TrimRight(s, "/")))
		}
		if !c.root(ctx, src, dest) {
			status = 1
		}
	}
	return applet.Exit(status)
}

// stripSlashes returns p without the slashes at its end. It keeps one
// slash of a path that holds only slashes.
func stripSlashes(p string) string {
	if t := strings.TrimRight(p, "/"); t != "" {
		return t
	}
	return p
}

// join returns the path of the file name in the directory dir.
func join(dir, name string) string {
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

// makeParents makes the directories of the path src under dir for
// --parents, with the modes of the directories of src, and returns the
// path of the copy of src.
func (c *copier) makeParents(src, dir string) (string, bool) {
	inv := c.inv
	elems := strings.Split(strings.Trim(src, "/"), "/")
	from, to := "", dir
	if strings.HasPrefix(src, "/") {
		from = "/"
	}
	for _, e := range elems[:len(elems)-1] {
		if e == "" {
			continue
		}
		if from == "" || from == "/" {
			from += e
		} else {
			from += "/" + e
		}
		to = join(to, e)
		info, err := inv.Stat(to)
		if err == nil && info.IsDir() {
			continue
		}
		sinfo, err := inv.Stat(from)
		if err != nil {
			inv.Errorf("failed to get attributes of %s: %s", inv.QuoteAlways(from), applet.ErrorText(applet.Unwrap(err)))
			return "", false
		}
		fsys, name, err := inv.Resolve(to)
		if err == nil {
			err = vfs.Mkdir(fsys, name, sinfo.Mode().Perm()&^inv.Umask|0o700)
		}
		if err == nil {
			err = vfs.Chmod(fsys, name, sinfo.Mode().Perm()&^inv.Umask)
		}
		if err != nil {
			inv.Errorf("cannot make directory %s: %s", inv.QuoteAlways(to), applet.ErrorText(applet.Unwrap(err)))
			return "", false
		}
		if c.verbose {
			fmt.Fprintf(inv.Stdout, "%s -> %s\n", from, to)
		}
	}
	return join(to, elems[len(elems)-1]), true
}

// yes writes the question q on the standard error and reads an answer.
func (c *copier) yes(q string) bool {
	_, _ = io.WriteString(c.inv.Stderr, q)
	line, err := c.in.ReadString('\n')
	if err != nil && line == "" {
		return false
	}
	return line[0] == 'y' || line[0] == 'Y'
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

// root copies the operand src to dest. It reports whether it passed.
// --strip-trailing-slashes changes the name of the copy, and not the name
// that cp reports.
func (c *copier) root(ctx context.Context, src, dest string) bool {
	return c.copy(ctx, src, src, dest, true, nil, false)
}

// newPerm returns the permissions of a new copy of the file that info
// describes: those of the file less the umask, or with --no-preserve=mode
// those of a new file, 666 or 777, less the umask.
func (c *copier) newPerm(info fs.FileInfo) fs.FileMode {
	perm := info.Mode().Perm()
	if c.noMode {
		perm = 0o666
		if info.IsDir() {
			perm = 0o777
		}
	}
	return perm &^ c.inv.Umask
}

// stat returns the information of src as the links rule of the copy says.
func (c *copier) stat(src string, top bool) (fs.FileInfo, error) {
	follow := c.follow == followAlways || c.follow == followCommandLine && top || strings.HasSuffix(src, "/")
	if follow {
		return c.inv.Stat(src)
	}
	return c.inv.Lstat(src)
}

// copy copies the file src, shown as shown, to dest. top is true for an
// operand. known is the information of src from lstat in its folder, or
// nil. fresh is true when cp made the folder of dest, so that dest does
// not exist. It reports whether it passed.
func (c *copier) copy(ctx context.Context, src, shown, dest string, top bool, known fs.FileInfo, fresh bool) bool {
	inv := c.inv
	q := inv.QuoteAlways
	if ctx.Err() != nil {
		return false
	}
	info := known
	if info == nil || c.follow == followAlways && info.Mode()&fs.ModeSymlink != 0 {
		var err error
		if info, err = c.stat(src, top); err != nil {
			inv.Errorf("cannot stat %s: %s", q(shown), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
	}
	if info.IsDir() && !c.recursive {
		inv.Errorf("-r not specified; omitting directory %s", q(shown))
		return false
	}
	dfs, dname, err := inv.Resolve(dest)
	if err != nil {
		inv.Errorf("cannot create regular file %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	// A folder that cp made holds only what cp puts in it, so cp does
	// not look for dest there.
	var destInfo fs.FileInfo
	derr := fs.ErrNotExist
	if !fresh {
		destInfo, derr = fs.Lstat(dfs, dname)
	}
	if derr == nil && destInfo.Mode()&fs.ModeSymlink != 0 && (c.keepLinks || !info.IsDir()) {
		// A link to a directory in the target stays with
		// --keep-directory-symlink, and cp writes through a link to a file.
		if t, err := fs.Stat(dfs, dname); err == nil && (t.IsDir() == info.IsDir()) && c.follow != followNever {
			destInfo = t
		}
	}
	exists := derr == nil
	var backupName string
	if exists {
		switch {
		case c.ask == askSkip:
			return true
		case c.update == updateNone:
			return true
		case c.update == updateNoneFail:
			inv.Errorf("not replacing %s", q(dest))
			return false
		case c.update == updateOlder && !info.IsDir() && !destInfo.ModTime().Before(info.ModTime()):
			return true
		}
		if sameFile(info, destInfo) && !c.hardLink && !c.symLink || sameTarget(inv, src, dest, info, destInfo) {
			if !info.IsDir() || !c.recursive {
				inv.Errorf("%s and %s are the same file", q(shown), q(dest))
				return false
			}
		}
		if !info.IsDir() && c.ask == askAlways {
			if !c.yes(fmt.Sprintf("%s: overwrite %s? ", inv.Name(), q(dest))) {
				return false
			}
		}
		switch {
		case info.IsDir() && !destInfo.IsDir():
			inv.Errorf("cannot overwrite non-directory %s with directory %s", q(dest), q(shown))
			return false
		case !info.IsDir() && destInfo.IsDir():
			inv.Errorf("cannot overwrite directory %s with non-directory %s", q(dest), q(shown))
			return false
		}
		if !info.IsDir() {
			switch {
			case backup.Destroys(dfs, dname, c.backup, c.suffix, src, info):
				inv.Errorf("backing up %s might destroy source;  %s not copied", q(dest), q(shown))
				return false
			case c.backup != backup.None:
				b, err := backup.Make(dfs, dname, c.backup, c.suffix)
				if err != nil {
					inv.Errorf("cannot backup %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
					return false
				}
				backupName = dest + strings.TrimPrefix(b, dname)
				exists = false
			case c.removeDest || !c.hardLink && !c.symLink && info.Mode()&fs.ModeSymlink != 0:
				if err := vfs.Remove(dfs, dname); err != nil {
					inv.Errorf("cannot remove %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
					return false
				}
				c.removed(dest)
				exists = false
			}
		}
	}
	if info.IsDir() {
		return c.dir(ctx, src, shown, info, dfs, dname, dest, exists, top)
	}
	if strings.HasSuffix(dest, "/") && !exists {
		// A name with a slash at its end is a folder, and open(2) makes
		// no folder.
		err := syscall.ENOTDIR
		if parent, perr := fs.Stat(dfs, path.Dir(dname)); perr != nil || !parent.IsDir() {
			err = syscall.ENOENT
		}
		inv.Errorf("cannot create regular file %s: %s", q(dest), applet.ErrorText(err))
		return false
	}
	if derr == nil && exists && destInfo.Mode()&fs.ModeSymlink != 0 && !c.hardLink && !c.symLink && info.Mode()&fs.ModeSymlink == 0 {
		if _, err := fs.Stat(dfs, dname); errors.Is(applet.Unwrap(err), syscall.ENOENT) {
			inv.Errorf("not writing through dangling symlink %s", q(dest))
			return false
		}
	}
	c.report(shown, dest, backupName)
	switch {
	case c.symLink:
		return c.symlink(src, shown, dfs, dname, dest)
	case c.hardLink:
		return c.link(src, shown, dfs, dname, dest)
	case info.Mode()&fs.ModeSymlink != 0:
		sfs, sname, err := inv.Resolve(src)
		var text string
		if err == nil {
			text, err = fs.ReadLink(sfs, sname)
		}
		if err == nil {
			err = vfs.Symlink(dfs, text, dname)
		}
		if err != nil {
			inv.Errorf("cannot create symbolic link %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
		c.attrs(info, dfs, dname, dest, true)
		return true
	}
	if st, ok := vfs.StatOf(info); ok && c.keep.links && st.Nlink > 1 {
		key := [2]uint64{st.Dev, st.Ino}
		if prev, seen := c.links[key]; seen {
			pfs, pname, err := inv.Resolve(prev)
			if err == nil && pfs == dfs {
				if exists {
					_ = vfs.Remove(dfs, dname)
				}
				if err := vfs.Link(dfs, pname, dname); err != nil {
					inv.Errorf("cannot create hard link %s to %s: %s", q(dest), q(prev), applet.ErrorText(applet.Unwrap(err)))
					return false
				}
				return true
			}
		}
		c.links[key] = dest
	}
	if !info.Mode().IsRegular() && c.recursive {
		var rdev uint64
		if st, ok := vfs.StatOf(info); ok {
			rdev = st.Rdev
		}
		if exists {
			_ = vfs.Remove(dfs, dname)
		}
		perm := info.Mode().Perm()
		if !c.keep.mode {
			perm &^= inv.Umask
		}
		if err := vfs.Mknod(dfs, dname, info.Mode()&fs.ModeType|perm, rdev); err != nil {
			inv.Errorf("cannot create special file %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
		c.attrs(info, dfs, dname, dest, false)
		return true
	}
	if !c.data(ctx, src, shown, info, dfs, dname, dest, exists) {
		return false
	}
	c.attrs(info, dfs, dname, dest, false)
	return true
}

// sameTarget reports whether src is a link and dest the file it names, so
// that a copy that follows no link would lose dest.
func sameTarget(inv *applet.Invocation, src, dest string, info, destInfo fs.FileInfo) bool {
	if info.Mode()&fs.ModeSymlink == 0 || destInfo.Mode()&fs.ModeSymlink != 0 {
		return false
	}
	t, err := inv.Stat(src)
	return err == nil && sameFile(t, destInfo)
}

// report writes the line of -v for the copy of src to dest.
func (c *copier) report(src, dest, backupName string) {
	if !c.verbose {
		return
	}
	q := c.inv.QuoteAlways
	fmt.Fprintf(c.inv.Stdout, "%s -> %s", q(src), q(dest))
	if backupName != "" {
		fmt.Fprintf(c.inv.Stdout, " (backup: %s)", q(backupName))
	}
	fmt.Fprintln(c.inv.Stdout)
}

// removed writes the line of -v for the removal of p.
func (c *copier) removed(p string) {
	if c.verbose {
		fmt.Fprintf(c.inv.Stdout, "removed %s\n", c.inv.QuoteAlways(p))
	}
}

// symlink makes dest a symbolic link to src for -s.
func (c *copier) symlink(src, shown string, dfs fs.FS, dname, dest string) bool {
	inv := c.inv
	q := inv.QuoteAlways
	if !strings.HasPrefix(src, "/") && path.Dir(strings.TrimRight(dest, "/")) != "." {
		inv.Errorf("%s: can make relative symbolic links only in current directory", dest)
		return false
	}
	err := vfs.Symlink(dfs, src, dname)
	if errors.Is(err, fs.ErrExist) && c.force {
		_ = vfs.Remove(dfs, dname)
		err = vfs.Symlink(dfs, src, dname)
	}
	if err != nil {
		inv.Errorf("cannot create symbolic link %s to %s: %s", q(dest), q(shown), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	return true
}

// link makes dest a hard link to src for -l.
func (c *copier) link(src, shown string, dfs fs.FS, dname, dest string) bool {
	inv := c.inv
	q := inv.QuoteAlways
	sfs, sname, err := inv.Resolve(src)
	if err == nil && c.follow == followAlways {
		if t, terr := realpath.Canonicalize(inv, src, realpath.Options{Missing: realpath.Existing}); terr == nil {
			sfs, sname, err = inv.Resolve(t)
		}
	}
	switch {
	case err != nil:
	case sfs != dfs:
		err = syscall.EXDEV
	default:
		err = vfs.Link(dfs, sname, dname)
		if errors.Is(err, fs.ErrExist) && c.force {
			_ = vfs.Remove(dfs, dname)
			err = vfs.Link(dfs, sname, dname)
		}
	}
	if err != nil {
		inv.Errorf("cannot create hard link %s to %s: %s", q(dest), q(shown), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	return true
}

// data copies the data of the regular file src to dest. A target that
// exists keeps its inode and its mode. With -f, a target that cannot be
// opened is removed, and made again.
func (c *copier) data(ctx context.Context, src, shown string, info fs.FileInfo, dfs fs.FS, dname, dest string, exists bool) bool {
	inv := c.inv
	q := inv.QuoteAlways
	r, err := inv.Open(src)
	if err != nil {
		inv.Errorf("cannot open %s for reading: %s", q(shown), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	defer r.Close()
	perm := info.Mode().Perm()
	if !c.keep.mode {
		perm = c.newPerm(info)
	}
	var w vfs.File
	if exists {
		w, err = vfs.OpenFile(dfs, dname, vfs.O_WRONLY|vfs.O_TRUNC, 0)
		if err != nil && c.force {
			if rerr := vfs.Remove(dfs, dname); rerr == nil {
				c.removed(dest)
				exists = false
			}
		}
	}
	if !exists {
		w, err = vfs.OpenFile(dfs, dname, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, perm)
	}
	if err != nil {
		inv.Errorf("cannot create regular file %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	if !c.attrsOnly {
		// The kernel copies the data where it can, as GNU cp does with
		// copy_file_range(2). io.Copy does the same under Go, but not
		// under TinyGo.
		var handled bool
		_, handled, err = vfs.CopyFileRange(ctx, w, r)
		if !handled {
			_, err = io.Copy(w, r)
		}
		if ce, ok := errors.AsType[*vfs.CopyError](err); ok {
			if ce.Op == "read" {
				w.Close()
				inv.Errorf("error reading %s: %s", q(shown), applet.ErrorText(ce.Err))
				return false
			}
			err = ce.Err
		}
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		inv.Errorf("error writing %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	return true
}

// dir copies the directory src to dest, and each file in it. top is true
// for an operand.
func (c *copier) dir(ctx context.Context, src, shown string, info fs.FileInfo, dfs fs.FS, dname, dest string, exists, top bool) bool {
	inv := c.inv
	q := inv.QuoteAlways
	if key, ok := id(info); ok && c.made[key] {
		// The copy reached a directory that it made.
		return true
	}
	// GNU cp copies a directory into itself, and stops at the copy that
	// it made. It reports the error after.
	self := top && c.into(src, dest)
	if !exists {
		perm := c.newPerm(info)
		if err := vfs.Mkdir(dfs, dname, perm|0o700); err != nil {
			inv.Errorf("cannot create directory %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
		if d, err := fs.Stat(dfs, dname); err == nil {
			if key, ok := id(d); ok {
				c.made[key] = true
			}
		}
		c.report(shown, dest, "")
	}
	sfs, sname, err := inv.Resolve(src)
	var entries []dirent
	if err == nil {
		if l, lerr := fs.Lstat(sfs, sname); lerr == nil && l.Mode()&fs.ModeSymlink != 0 {
			// The copy follows this link: read the directory it names.
			sname = target(inv, src)
		}
		entries, err = readdir(sfs, sname)
	}
	ok := true
	if err != nil {
		inv.Errorf("cannot access %s: %s", q(shown), applet.ErrorText(applet.Unwrap(err)))
		ok = false
	}
	sortByInode(entries)
	dev := devOf(info)
	for _, e := range entries {
		n := e.name
		if c.oneFS && e.info != nil && e.info.IsDir() && devOf(e.info) != dev {
			continue
		}
		if !c.copy(ctx, join(src, n), join(shown, n), join(dest, n), false, e.info, !exists) {
			ok = false
		}
	}
	if !exists || c.keep.mode {
		perm := info.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
		if !c.keep.mode {
			perm = c.newPerm(info)
		}
		if err := vfs.Chmod(dfs, dname, perm); err != nil {
			inv.Errorf("setting permissions for %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
			ok = false
		}
	}
	c.attrs(info, dfs, dname, dest, false)
	if self {
		inv.Errorf("cannot copy a directory, %s, into itself, %s", q(shown), q(dest))
		return false
	}
	return ok
}

// target returns the name of the file that the link src names, or "".
func target(inv *applet.Invocation, src string) string {
	t, err := realpath.Canonicalize(inv, src, realpath.Options{Missing: realpath.Existing})
	if err != nil {
		return ""
	}
	_, name, err := inv.Resolve(t)
	if err != nil {
		return ""
	}
	return name
}

// into reports whether dest is inside the directory src.
func (c *copier) into(src, dest string) bool {
	opts := realpath.Options{Missing: realpath.Any}
	s, err := realpath.Canonicalize(c.inv, src, opts)
	if err != nil {
		return false
	}
	d, err := realpath.Canonicalize(c.inv, dest, opts)
	if err != nil {
		return false
	}
	return strings.HasPrefix(d, strings.TrimSuffix(s, "/")+"/")
}

// devOf returns the device of the file that info describes.
func devOf(info fs.FileInfo) uint64 {
	if st, ok := vfs.StatOf(info); ok {
		return st.Dev
	}
	return 0
}

// dirent is an entry of a folder, and its information from lstat, or nil
// when lstat failed.
type dirent struct {
	name string
	info fs.FileInfo
	// ino is the inode of the entry, or 0.
	ino uint64
}

// readdir returns the entries of the directory name of fsys in the order
// that readdir(3) gives.
func readdir(fsys fs.FS, name string) ([]dirent, error) {
	var entries []fs.DirEntry
	d, err := vfs.OpenDir(fsys, name)
	switch {
	case errors.Is(err, errors.ErrUnsupported):
		if entries, err = fs.ReadDir(fsys, name); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		defer d.Close()
		if entries, err = d.ReadDir(); err != nil {
			return nil, err
		}
	}
	// cp needs the inode and the device of each entry, so it reads them
	// while the directory is open, with lstat in the directory.
	out := make([]dirent, len(entries))
	for i, e := range entries {
		out[i].name = e.Name()
		if info, err := e.Info(); err == nil {
			out[i].info = info
			if st, ok := vfs.StatOf(info); ok {
				out[i].ino = st.Ino
			}
		}
	}
	return out, nil
}

// sortByInode sorts entries by their inodes, and keeps the order of
// readdir(3) for one inode, as GNU cp copies them.
func sortByInode(entries []dirent) {
	ptrsort.StableFunc(entries, func(a, b *dirent) int {
		return cmp.Compare(a.ino, b.ino)
	})
}

// attrs gives the copy dname the attributes of info that cp keeps. link is
// true when the copy is a symbolic link.
func (c *copier) attrs(info fs.FileInfo, dfs fs.FS, dname, dest string, link bool) {
	inv := c.inv
	st, ok := vfs.StatOf(info)
	if !ok {
		return
	}
	if c.keep.owner {
		if err := vfs.Lchown(dfs, dname, st.UID, st.GID); err != nil {
			_ = vfs.Lchown(dfs, dname, -1, st.GID)
		}
	}
	if c.keep.mode && !link && !info.IsDir() {
		perm := info.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
		if err := vfs.Chmod(dfs, dname, perm); err != nil {
			inv.Errorf("preserving permissions for %s: %s", inv.QuoteAlways(dest), applet.ErrorText(applet.Unwrap(err)))
		}
	}
	if c.keep.times {
		err := vfs.Chtimes(dfs, dname, st.Atime, st.Mtime, false)
		if err != nil && !errors.Is(err, errors.ErrUnsupported) {
			inv.Errorf("preserving times for %s: %s", inv.QuoteAlways(dest), applet.ErrorText(applet.Unwrap(err)))
		}
	}
}
