// Package cp is the applet cp, which follows cp of GNU coreutils 9.13 (D47,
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
	"slices"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/applets/internal/backup"
	"github.com/xo/hail/applets/internal/mode"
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
	debug      bool
	created    backup.Created
	sources    map[source]bool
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
	c := &copier{inv: inv, created: backup.Created{}, sources: map[source]bool{}, links: map[[2]uint64]string{}, made: map[[2]uint64]bool{}}
	var bo backup.Options
	var targets []string
	var noTarget, ctxFlag, copyContents bool
	// A later option changes what an earlier one keeps.
	keep := &c.keep
	keepMode := func(on bool) { keep.mode, c.noMode = on, !on }
	setKeep := func(flag string, on bool) func(*ox.Context, string) error {
		return func(_ *ox.Context, v string) error {
			if v == "" && flag == "--preserve" && !argmatch.HasValue(inv.Args[1:], "preserve") {
				keepMode(true)
				keep.owner, keep.times = true, true
				return nil
			}
			for _, w := range strings.Split(v, ",") {
				i := argmatch.Match(w, preserveWords, nil)
				if i < 0 {
					return argmatch.Fail(inv, 1, flag, w, i, preserveWords, nil)
				}
				switch preserveWords[i] {
				case "mode":
					keepMode(on)
				case "timestamps":
					keep.times = on
				case "ownership":
					keep.owner = on
				case "links":
					keep.links = on
				case "all":
					keepMode(on)
					keep.times, keep.owner, keep.links = on, on, on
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
		keepMode(true)
		keep.times, keep.owner, keep.links = true, true, true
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
				c.follow, keep.links = followNever, true
			}, ox.Short("d"), ox.ShortOnly()).
			Bool("debug", "report each file that cp does not replace", ox.Bind(&c.debug)).
			Hook("force", "remove a target that cannot be opened, and try again", func(*ox.Context) { c.force = true }, ox.Short("f")).
			Hook("interactive", "ask before a copy replaces a file", func(*ox.Context) { c.ask = askAlways }, ox.Short("i")).
			Hook("H", "follow the links on the command line", func(*ox.Context) { c.follow = followCommandLine }, ox.Short("H"), ox.ShortOnly()).
			Bool("link", "make hard links, not copies", ox.Short("l"), ox.Bind(&c.hardLink)).
			Hook("dereference", "follow each link", func(*ox.Context) { c.follow = followAlways }, ox.Short("L")).
			Hook("no-clobber", "never replace a file that exists", func(*ox.Context) { c.ask = askSkip }, ox.Short("n")).
			Hook("no-dereference", "copy links as links", func(*ox.Context) { c.follow = followNever }, ox.Short("P")).
			Hook("p", "keep the mode, the owner and the times, as --preserve", func(*ox.Context) {
				keepMode(true)
				keep.owner, keep.times = true, true
			}, ox.Short("p"), ox.ShortOnly()).
			Var("preserve", "keep the attributes ATTR: mode, ownership, timestamps, links, context, xattr or all", ox.HookT,
				ox.Default(setKeep("--preserve", true)), ox.OptionalValue("ATTR")).
			Var("no-preserve", "do not keep the attributes ATTR", ox.HookT, ox.Default(setKeep("--no-preserve", false)), ox.Spec("ATTR")).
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
	_, _, _, _ = ctxFlag, copyContents, sparse, reflink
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
	if c.hardLink && c.symLink {
		return inv.Usage(1, "cannot make both hard and symbolic links")
	}
	if bo.On() && (c.ask == askSkip || c.update == updateNone || c.update == updateNoneFail) {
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
		// GNU cp keeps the slashes of the only SOURCE with
		// --strip-trailing-slashes.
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
		var made []parent
		if c.parents {
			var ok bool
			if dest, made, ok = c.makeParents(s, dir); !ok {
				status = 1
				continue
			}
		} else {
			dest = join(dir, path.Base(strings.TrimRight(s, "/")))
		}
		if !c.root(ctx, s, dest) {
			status = 1
		}
		if !c.finishParents(made) {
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
// path of the copy of src and the directories that it made.
func (c *copier) makeParents(src, dir string) (string, []parent, bool) {
	inv := c.inv
	elems := strings.Split(strings.Trim(src, "/"), "/")
	from, to := "", dir
	var made []parent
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
		sinfo, err := inv.Stat(from)
		if err == nil && !sinfo.IsDir() {
			err = syscall.ENOTDIR
		}
		if err != nil {
			inv.Errorf("failed to get attributes of %s: %s", inv.QuoteAlways(from), applet.ErrorText(applet.Unwrap(err)))
			return "", nil, false
		}
		if info, err := inv.Stat(to); err == nil && info.IsDir() {
			if c.keep.mode || c.keep.owner || c.keep.times {
				made = append(made, parent{info: sinfo, path: to, old: true})
			}
			continue
		}
		// mkdir(2) keeps the sticky bit, and no other special bit.
		perm := sinfo.Mode() & (fs.ModePerm | fs.ModeSticky) &^ inv.Umask
		fsys, name, err := inv.Resolve(to)
		if err == nil {
			err = vfs.Mkdir(fsys, name, perm.Perm()|0o700)
		}
		if err == nil {
			err = vfs.Chmod(fsys, name, perm|0o700)
		}
		if err != nil {
			inv.Errorf("cannot make directory %s: %s", inv.QuoteAlways(to), applet.ErrorText(applet.Unwrap(err)))
			return "", nil, false
		}
		if c.verbose {
			fmt.Fprintf(inv.Stdout, "%s -> %s\n", inv.QuoteAlways(from), inv.QuoteAlways(to))
		}
		made = append(made, parent{info: sinfo, path: to})
	}
	// The directories that exist change only when cp made one under them.
	if !slices.ContainsFunc(made, func(p parent) bool { return !p.old }) {
		made = nil
	}
	return join(to, elems[len(elems)-1]), made, true
}

// source is an operand of cp: the key of its file, and its last name.
type source struct {
	key  [2]uint64
	name string
}

// parent is a directory of --parents: the information of the one that it is
// a copy of, and its path. old is true for one that cp did not make.
type parent struct {
	info fs.FileInfo
	path string
	old  bool
}

// finishParents gives the directories of made their modes, and with -p the
// owner and the times of those they are copies of, after cp wrote the file
// in them.
func (c *copier) finishParents(made []parent) bool {
	inv := c.inv
	ok := true
	for _, d := range slices.Backward(made) {
		fsys, name, err := inv.Resolve(d.path)
		if err != nil {
			continue
		}
		c.attrs(d.info, fsys, name, d.path, false)
		perm := d.info.Mode() & (fs.ModePerm | fs.ModeSticky) &^ inv.Umask
		if c.noMode {
			perm = 0o777 &^ inv.Umask
		}
		switch {
		case c.keep.mode:
			perm = c.special(d.info, fsys, name)
		case d.old:
			continue
		}
		if err := vfs.Chmod(fsys, name, perm); err != nil {
			inv.Errorf("preserving permissions for %s: %s", inv.QuoteAlways(d.path), applet.ErrorText(applet.Unwrap(err)))
			ok = false
		}
	}
	return ok
}

// special returns the mode of the file that info describes for its copy
// name of fsys. The copy gets setuid, setgid and the sticky bit only when
// it also has the owner and the group.
func (c *copier) special(info fs.FileInfo, fsys fs.FS, name string) fs.FileMode {
	m := info.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
	if !c.keep.owner {
		return m
	}
	st, ok := vfs.StatOf(info)
	got, err := fs.Lstat(fsys, name)
	if !ok || err != nil {
		return m
	}
	if to, ok := vfs.StatOf(got); ok && (to.UID != st.UID || to.GID != st.GID) {
		m &= fs.ModePerm
	}
	return m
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

// question returns the question of -i before the copy replaces dest.
func (c *copier) question(dfs fs.FS, dname, dest string) string {
	name, q := c.inv.Name(), c.inv.QuoteAlways(dest)
	if vfs.Access(dfs, dname, vfs.AccessWrite) != nil {
		if info, err := fs.Stat(dfs, dname); err == nil {
			bits := mode.FromFileMode(info.Mode())
			if c.force || c.removeDest {
				return fmt.Sprintf("%s: replace %s, overriding mode %04o (%s)? ", name, q, bits, mode.String(bits))
			}
			return fmt.Sprintf("%s: unwritable %s (mode %04o, %s); try anyway? ", name, q, bits, mode.String(bits))
		}
	}
	return fmt.Sprintf("%s: overwrite %s? ", name, q)
}

// skipped reports a file that cp does not replace, for --debug. It returns
// true, because such a file is not an error.
func (c *copier) skipped(dest string) bool {
	if c.debug {
		fmt.Fprintf(c.inv.Stdout, "skipped %s\n", c.inv.QuoteAlways(dest))
	}
	return true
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

// root copies the operand src to dest. It reports whether it passed. With
// --force and --backup, the copy of a file to itself makes only the backup.
func (c *copier) root(ctx context.Context, src, dest string) bool {
	if src == dest && c.force && c.backup != backup.None {
		if info, err := c.stat(src, true); err == nil && info.Mode().IsRegular() {
			if fsys, name, err := c.inv.Resolve(dest); err == nil {
				if b, err := backup.Name(fsys, name, c.backup, c.suffix); err == nil {
					one := *c
					one.backup = backup.None
					return one.copy(ctx, src, src, dest+strings.TrimPrefix(b, name), true, nil, false)
				}
			}
		}
	}
	return c.copy(ctx, src, src, dest, true, nil, false)
}

// newPerm returns the permissions of a new copy of the file that info
// describes: those of the file less the umask, or with --no-preserve=mode
// those of a new file, 666 or 777, less the umask. A directory keeps the
// sticky bit, as mkdir(2) of Linux keeps it.
func (c *copier) newPerm(info fs.FileInfo) fs.FileMode {
	perm := info.Mode().Perm()
	if c.noMode {
		perm = 0o666
		if info.IsDir() {
			perm = 0o777
		}
	}
	if info.IsDir() {
		perm |= info.Mode() & fs.ModeSticky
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
func (c *copier) copy(ctx context.Context, src, shown, dest string, top bool, known fs.FileInfo, fresh bool) (ok bool) {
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
	if key, ok := id(info); ok && top && (info.IsDir() || c.backup == backup.None) {
		s := source{key: key, name: path.Base(src)}
		if c.sources[s] {
			what := "file"
			if info.IsDir() {
				what = "directory"
			}
			inv.Errorf("warning: source %s %s specified more than once", what, q(shown))
			return true
		}
		c.sources[s] = true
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
		stat := inv.Lstat
		if path.Base(dest) == "." {
			stat = inv.Stat
		}
		if destInfo, derr = stat(dest); errors.Is(derr, syscall.ENOTDIR) {
			inv.Errorf("cannot stat %s: %s", q(dest), applet.ErrorText(syscall.ENOTDIR))
			return false
		}
	}
	// A slash after the name of a file that does not exist asks for a
	// directory, which only the copy of a directory makes.
	noDir := derr != nil && (strings.HasSuffix(dest, "/") || path.Base(dest) == ".") && !info.IsDir()
	if derr == nil && destInfo.Mode()&fs.ModeSymlink != 0 && c.through(info) {
		if top && c.created[path.Clean(dest)] {
			inv.Errorf("will not copy %s through just-created symlink %s", q(shown), q(dest))
			return false
		}
		switch _, err := fs.Stat(dfs, dname); {
		case errors.Is(err, fs.ErrNotExist):
			if _, ok := inv.Env.Lookup("POSIXLY_CORRECT"); !ok {
				inv.Errorf("not writing through dangling symlink %s", q(dest))
				return false
			}
		case err != nil && !c.force:
			inv.Errorf("cannot stat %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
	}
	entry := destInfo
	if derr == nil && destInfo.Mode()&fs.ModeSymlink != 0 && (c.keepLinks || !info.IsDir()) {
		// A link to a directory in the target stays with
		// --keep-directory-symlink, and cp writes through a link to a file.
		if t, err := fs.Stat(dfs, dname); err == nil && (t.IsDir() == info.IsDir()) && c.follow != followNever {
			destInfo = t
		}
	}
	exists := derr == nil
	var backupName string
	key, linked := c.linkKey(info, top)
	prev, seen := c.links[key]
	seen = seen && linked
	if exists {
		if !info.IsDir() {
			switch {
			case c.ask == askSkip, c.update == updateNone:
				return c.skipped(dest)
			case c.update == updateNoneFail:
				inv.Errorf("not replacing %s", q(dest))
				return false
			}
		}
		same, done := c.same(src, dest, info, entry)
		switch {
		case same:
			inv.Errorf("%s and %s are the same file", q(shown), q(dest))
			return false
		case done:
			return true
		case c.update == updateOlder && !info.IsDir() && !destInfo.ModTime().Before(info.ModTime()) && !seen:
			if linked {
				// A later link to the same file becomes a link to dest.
				c.links[key] = dest
			}
			return c.skipped(dest)
		}
		if top && !info.IsDir() && !destInfo.IsDir() && c.created.Refuses(dest, c.backup) {
			inv.Errorf("will not overwrite just-created %s with %s", q(dest), q(shown))
			return false
		}
		if !info.IsDir() && c.ask == askAlways {
			if !c.yes(c.question(dfs, dname, dest)) {
				return c.skipped(dest)
			}
		}
		switch {
		case info.IsDir() && !destInfo.IsDir() && (c.backup == backup.None || path.Base(src) == "."):
			inv.Errorf("cannot overwrite non-directory %s with directory %s", q(dest), q(shown))
			return false
		case !info.IsDir() && destInfo.IsDir():
			inv.Errorf("cannot overwrite directory %s with non-directory %s", q(dest), q(shown))
			return false
		}
		if !info.IsDir() || !destInfo.IsDir() {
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
				if !info.IsDir() {
					defer func() {
						if !ok && vfs.Rename(dfs, b, dname) == nil && c.verbose {
							fmt.Fprintf(inv.Stdout, "%s -> %s (unbackup)\n", q(backupName), q(dest))
						}
					}()
				}
			case c.removeDest || !c.hardLink && !c.symLink && !c.attrsOnly && info.Mode()&fs.ModeSymlink != 0 || c.shared(entry):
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
	c.report(shown, dest, backupName)
	if top {
		c.created.Add(dest)
	}
	switch {
	case noDir && c.symLink:
		inv.Errorf("cannot create symbolic link %s to %s: %s", q(dest), q(shown), applet.ErrorText(syscall.ENOENT))
		return false
	case noDir && c.hardLink:
		inv.Errorf("cannot create hard link %s to %s: %s", q(dest), q(shown), applet.ErrorText(syscall.ENOENT))
		return false
	case noDir && info.Mode()&fs.ModeSymlink != 0:
		inv.Errorf("cannot create symbolic link %s: %s", q(dest), applet.ErrorText(syscall.ENOENT))
		return false
	case noDir:
		err := error(syscall.ENOTDIR)
		if _, serr := inv.Stat(path.Dir(strings.TrimRight(dest, "/"))); serr != nil {
			err = applet.Unwrap(serr)
		}
		inv.Errorf("cannot create regular file %s: %s", q(dest), applet.ErrorText(err))
		return false
	case c.symLink:
		return c.symlink(src, shown, dfs, dname, dest)
	case c.hardLink:
		return c.link(src, shown, dfs, dname, dest, top)
	}
	if seen {
		if pfs, pname, err := inv.Resolve(prev); err == nil && pfs == dfs {
			if pi, err := fs.Lstat(pfs, pname); err == nil && exists && sameFile(pi, destInfo) {
				return true
			}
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
	if linked {
		c.links[key] = dest
	}
	if info.Mode()&fs.ModeSymlink != 0 {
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

// leads reports whether src is a link that the copy follows and dest is the
// name of its target.
func (c *copier) leads(src, dest string) bool {
	if c.follow == followNever {
		return false
	}
	t, err := realpath.Canonicalize(c.inv, src, realpath.Options{Missing: realpath.Any})
	return err == nil && realpath.SameEntry(c.inv, t, dest)
}

// linkKey returns the device and the inode of the file that info describes.
// ok is true when another name of the file can come, and --preserve=links
// keeps the two names on one file.
func (c *copier) linkKey(info fs.FileInfo, top bool) (key [2]uint64, ok bool) {
	st, ok := vfs.StatOf(info)
	if !ok || !c.keep.links || info.IsDir() || c.hardLink || c.symLink {
		return key, false
	}
	many := st.Nlink > 1 || c.follow == followAlways || c.follow == followCommandLine && top
	return [2]uint64{st.Dev, st.Ino}, many
}

// shared reports whether a regular file that a copy replaces has another
// name. With --preserve=links, that name keeps its data.
func (c *copier) shared(info fs.FileInfo) bool {
	st, ok := vfs.StatOf(info)
	return ok && c.keep.links && !c.attrsOnly && info.Mode().IsRegular() && st.Nlink > 1 && !c.hardLink && !c.symLink
}

// through reports whether the copy of the file that info describes writes
// into the file that a link at the destination names. Every other copy
// replaces the link.
func (c *copier) through(info fs.FileInfo) bool {
	return info.Mode().IsRegular() && !c.symLink && !c.hardLink && !c.removeDest && c.backup == backup.None
}

// same reports whether the copy of src to dest would lose the data, because
// the two name one file. done is true when the copy has nothing to do. info
// describes src as the copy reads it, and destInfo describes dest, also when
// it is a link.
func (c *copier) same(src, dest string, info, destInfo fs.FileInfo) (same, done bool) {
	inv := c.inv
	if info.IsDir() {
		return sameFile(info, destInfo), false
	}
	srcLink := info.Mode()&fs.ModeSymlink != 0
	destLink := destInfo.Mode()&fs.ModeSymlink != 0
	// one is true when the two are hard links or one name.
	one := sameFile(info, destInfo)
	// names is true when the link src names dest.
	names := false
	if srcLink && !destLink {
		t, err := inv.Stat(src)
		names = err == nil && sameFile(t, destInfo)
	}
	// replace is true when dest goes away before the copy.
	replace := c.removeDest || c.backup != backup.None
	switch {
	case c.hardLink:
		return false, one || names
	case c.symLink:
		return one && !destLink || names, false
	case names:
		return c.backup == backup.None, false
	case one && (realpath.SameEntry(inv, src, dest) || c.leads(src, dest)):
		return true, false
	case one && srcLink:
		return false, !replace
	case one:
		return !replace, false
	case destLink && !srcLink && !replace:
		t, err := inv.Stat(dest)
		return err == nil && sameFile(info, t), false
	}
	return false, false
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

// link makes dest a hard link to src for -l. top is true for an operand.
func (c *copier) link(src, shown string, dfs fs.FS, dname, dest string, top bool) bool {
	inv := c.inv
	q := inv.QuoteAlways
	sfs, sname, err := inv.Resolve(src)
	if err == nil && (c.follow == followAlways || c.follow == followCommandLine && top) {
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
		// O_CREATE makes the file that a dangling link names, which only
		// POSIXLY_CORRECT allows.
		flag := vfs.O_WRONLY | vfs.O_CREATE
		if !c.attrsOnly {
			flag |= vfs.O_TRUNC
		}
		w, err = vfs.OpenFile(dfs, dname, flag, perm)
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
		err := error(syscall.ENOENT)
		if path.Base(dest) != "." {
			err = vfs.Mkdir(dfs, dname, perm.Perm()|0o700)
		}
		if err != nil {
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
	c.attrs(info, dfs, dname, dest, false)
	if !exists || c.keep.mode {
		perm := c.newPerm(info)
		if c.keep.mode {
			perm = c.special(info, dfs, dname)
		}
		if err := vfs.Chmod(dfs, dname, perm); err != nil {
			inv.Errorf("setting permissions for %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
			ok = false
		}
	}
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
		if err := vfs.Chmod(dfs, dname, c.special(info, dfs, dname)); err != nil {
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
