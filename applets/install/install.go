// Package install is the applet install, which follows install of GNU
// coreutils 9.13 (D47, D51). It copies files and sets their mode and their
// owner, and makes directories.
package install

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/chown"
	"github.com/xo/hail/applets/internal/backup"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/applets/realpath"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Install is the applet install.
var Install = &applet.Command{Name: "install", Run: run}

// defaultMode is the mode of a file or a directory without -m, and of each
// directory that install makes above another.
const defaultMode = 0o755

// installer holds the options of one run of install.
type installer struct {
	inv     *applet.Invocation
	compare bool
	parents bool
	// created holds the files that this run made, by their paths. A second
	// SOURCE never replaces one.
	created  backup.Created
	preserve bool
	verbose  bool
	mode     uint32
	dirMode  uint32
	uid, gid int
	backup   backup.Mode
	suffix   string
	strip    bool
	stripper string
}

// run runs install.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	in := &installer{inv: inv, uid: -1, gid: -1, stripper: "strip", created: backup.Created{}}
	var bo backup.Options
	var targets []string
	var noTarget, dirs, ignored bool
	var modeText, owner, group string
	var modeSet, ownerSet, groupSet, stripperSet bool
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "copy each SOURCE to DEST and set its mode and owner, or make each DIRECTORY with -d",
		Operands: "SOURCE... DEST | -d DIRECTORY...",
		Flags: ox.Flags().
			Hook("b", "make a backup of each file that a copy replaces", func(*ox.Context) { bo.Backup = true }, ox.Short("b"), ox.ShortOnly()).
			Var("backup", "make a backup as CONTROL says: none, simple, existing or numbered", ox.HookT,
				ox.Default(func(_ *ox.Context, s string) { bo.Backup, bo.Control, bo.ControlSet = true, s, s != "" }), ox.OptionalValue("CONTROL")).
			Bool("c", "accepted, and has no effect", ox.Short("c"), ox.ShortOnly(), ox.Bind(&ignored)).
			Bool("compare", "do not copy a file whose target has the same data, mode and owner", ox.Short("C"), ox.Bind(&in.compare)).
			Bool("directory", "make each operand a directory, with its parents", ox.Short("d"), ox.Bind(&dirs)).
			Bool("D", "make the directories above each DEST", ox.Short("D"), ox.ShortOnly(), ox.Bind(&in.parents)).
			String("group", "give each file the group GROUP", ox.Short("g"), ox.Spec("GROUP"), ox.BindSet(&group, &groupSet)).
			String("mode", "give each file the mode MODE, octal or symbolic as for chmod, not 755", ox.Short("m"), ox.Spec("MODE"), ox.BindSet(&modeText, &modeSet)).
			String("owner", "give each file the owner OWNER", ox.Short("o"), ox.Spec("OWNER"), ox.BindSet(&owner, &ownerSet)).
			Bool("preserve-timestamps", "give each copy the times of its SOURCE", ox.Short("p"), ox.Bind(&in.preserve)).
			Bool("strip", "strip the symbols of each copy", ox.Short("s"), ox.Bind(&in.strip)).
			String("strip-program", "strip with PROGRAM", ox.Spec("PROGRAM"), ox.BindSet(&in.stripper, &stripperSet)).
			String("suffix", "end the name of a backup with SUFFIX", ox.Short("S"), ox.Spec("SUFFIX"), ox.BindSet(&bo.Suffix, &bo.SuffixSet)).
			Array("target-directory", "copy each SOURCE into DIRECTORY", ox.Short("t"), ox.Spec("DIRECTORY"), ox.Bind(&targets)).
			Bool("no-target-directory", "treat DEST as a file, never as a directory", ox.Short("T"), ox.Bind(&noTarget)).
			Bool("verbose", "report each file and directory", ox.Short("v"), ox.Bind(&in.verbose)).
			Bool("preserve-context", "accepted, and has no effect without SELinux").
			Bool("context", "accepted, and has no effect without SELinux", ox.Short("Z")),
	})
	if !ok {
		return res
	}
	_ = ignored
	if len(targets) > 1 {
		inv.Errorf("multiple target directories specified")
		return applet.Exit(1)
	}
	var backupErr *backup.Error
	in.backup, in.suffix, backupErr = backup.Parse(inv, bo)
	if backupErr != nil {
		backupErr.Write(inv)
		return inv.Usage(1, "")
	}
	switch {
	case dirs && len(targets) == 1:
		inv.Errorf("target directory not allowed when installing a directory")
		return applet.Exit(1)
	case dirs && in.strip:
		inv.Errorf("the strip option may not be used when installing a directory")
		return applet.Exit(1)
	case in.compare && in.strip:
		return inv.Usage(1, "options --compare (-C) and --strip are mutually exclusive")
	}
	switch {
	case len(ops) == 0:
		return inv.Usage(1, "missing file operand")
	case !dirs && len(targets) == 0 && len(ops) == 1:
		return inv.Usage(1, "missing destination file operand after %s", inv.QuoteAlways(ops[0]))
	case !dirs && noTarget && len(targets) == 0 && len(ops) > 2:
		return inv.Usage(1, "extra operand %s", inv.QuoteAlways(ops[2]))
	}
	if len(targets) == 1 && noTarget {
		inv.Errorf("cannot combine --target-directory (-t) and --no-target-directory (-T)")
		return applet.Exit(1)
	}
	if stripperSet && !in.strip {
		inv.Errorf("WARNING: ignoring --strip-program option as -s option was not specified")
	}

	var dir string
	switch {
	case dirs:
	case len(targets) == 1:
		dir = targets[0]
		if !in.parents {
			info, err := inv.Stat(dir)
			switch {
			case err != nil:
				inv.Errorf("failed to access %s: %s", inv.QuoteAlways(dir), applet.ErrorText(applet.Unwrap(err)))
				return applet.Exit(1)
			case !info.IsDir():
				inv.Errorf("failed to access %s: %s", inv.QuoteAlways(dir), applet.ErrorText(syscall.ENOTDIR))
				return applet.Exit(1)
			}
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
	in.mode, in.dirMode = defaultMode, defaultMode
	if modeSet {
		m, err := mode.Parse(modeText)
		if err != nil {
			inv.Errorf("invalid mode %s", inv.Quote(modeText))
			return applet.Exit(1)
		}
		// install applies MODE to no bits, and without the umask.
		in.mode, in.dirMode = m.Apply(0, false, 0), m.Apply(0, true, 0)
	}
	if !in.ids(owner, ownerSet, group, groupSet) {
		return applet.Exit(1)
	}
	if in.compare && in.mode&^0o777 != 0 {
		inv.Errorf("the --compare (-C) option is ignored when you specify a mode with non-permission bits")
		in.compare = false
	}
	status := 0
	if dirs {
		for _, p := range ops {
			if ctx.Err() != nil {
				break
			}
			if !in.makeDir(p) {
				status = 1
			}
		}
		return applet.Exit(status)
	}
	if dir == "" {
		if !in.install(ops[0], ops[1]) {
			status = 1
		}
		return applet.Exit(status)
	}
	if in.parents && len(targets) == 1 {
		if !in.makeParents(dir, true) {
			return applet.Exit(1)
		}
	}
	for _, src := range ops {
		if ctx.Err() != nil {
			break
		}
		if !in.install(src, join(dir, path.Base(strings.TrimRight(src, "/")))) {
			status = 1
		}
	}
	return applet.Exit(status)
}

// ids reads the values of -o and -g. It reports whether they are valid.
func (in *installer) ids(owner string, ownerSet bool, group string, groupSet bool) bool {
	inv := in.inv
	if ownerSet {
		o, _, err := chown.ParseOwner(inv.Host.Users, owner)
		if err != nil || owner == "" || strings.Contains(owner, ":") {
			inv.Errorf("invalid user %s", inv.QuoteAlways(owner))
			return false
		}
		in.uid = o.UID
	}
	if groupSet {
		o, _, err := chown.ParseOwner(inv.Host.Users, ":"+group)
		if err != nil || group == "" {
			inv.Errorf("invalid group %s", inv.QuoteAlways(group))
			return false
		}
		in.gid = o.GID
	}
	return true
}

// join returns the path of the file name in the directory dir.
func join(dir, name string) string {
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}

// creating reports a directory that install makes, with -v.
func (in *installer) creating(p string) {
	if in.verbose {
		fmt.Fprintf(in.inv.Stdout, "%s: creating directory %s\n", in.inv.Name(), in.inv.QuoteAlways(p))
	}
}

// makeParents makes each directory above the path p, and p itself when
// self is true, with the mode 755. It reports whether it passed.
// The message about a directory for -d has the quotes of the locale, as in
// GNU install, and that of -D has plain ones.
func (in *installer) makeParents(p string, self bool) bool {
	inv := in.inv
	quote := inv.Quote
	if in.parents {
		quote = inv.QuoteAlways
	}
	var prefixes []string
	if !self {
		// The directories above "a/b/" are those above "a/b".
		p = strings.TrimRight(p, "/")
	}
	for i := 1; i < len(p); i++ {
		if p[i] == '/' && p[i-1] != '/' {
			prefixes = append(prefixes, p[:i])
		}
	}
	if self {
		if t := strings.TrimRight(p, "/"); t != "" {
			prefixes = append(prefixes, t)
		}
	}
	for _, d := range prefixes {
		info, err := inv.Stat(d)
		switch {
		case err == nil && info.IsDir():
			continue
		case err == nil && self:
			inv.Errorf("failed to access %s: %s", inv.QuoteAlways(p), applet.ErrorText(syscall.ENOTDIR))
			return false
		case err == nil:
			inv.Errorf("cannot create directory %s: %s", quote(d), applet.ErrorText(syscall.ENOTDIR))
			return false
		case !errors.Is(applet.Unwrap(err), syscall.ENOENT):
			inv.Errorf("cannot create directory %s: %s", quote(d), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
		fsys, name, err := inv.Resolve(d)
		if err == nil {
			err = vfs.Mkdir(fsys, name, defaultMode)
		}
		if err != nil {
			inv.Errorf("cannot create directory %s: %s", quote(d), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
		// The umask does not apply to these directories.
		if fi, err := fs.Stat(fsys, name); err == nil && fi.Mode().Perm() != defaultMode {
			_ = vfs.Chmod(fsys, name, fi.Mode()&fs.ModeSetgid|defaultMode)
		}
		in.creating(d)
	}
	return true
}

// makeDir makes the directory p for -d, with its parents, and gives it the
// mode and the owner. A directory that exists gets them too. It reports
// whether it passed.
func (in *installer) makeDir(p string) bool {
	inv := in.inv
	if !in.makeParents(p, false) {
		return false
	}
	fsys, name, err := inv.Resolve(p)
	if err != nil {
		inv.Errorf("cannot create directory %s: %s", inv.Quote(p), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	info, err := fs.Stat(fsys, name)
	switch {
	case err == nil && !info.IsDir():
		inv.Errorf("cannot create directory %s: %s", inv.Quote(p), applet.ErrorText(syscall.EEXIST))
		return false
	case err != nil:
		if err := vfs.Mkdir(fsys, name, 0o700); err != nil {
			inv.Errorf("cannot create directory %s: %s", inv.Quote(p), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
		in.creating(p)
	}
	if in.uid != -1 || in.gid != -1 {
		if err := vfs.Chown(fsys, name, in.uid, in.gid); err != nil {
			inv.Errorf("cannot change owner and permissions of %s: %s", inv.Quote(p), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
	}
	if err := vfs.Chmod(fsys, name, mode.ToFileMode(in.dirMode)); err != nil {
		inv.Errorf("cannot change permissions of %s: %s", inv.QuoteAlways(p), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	return true
}

// same reports whether info a and b describe one file.
func same(a, b fs.FileInfo) bool {
	// vfs.SameFile also compares the files of Windows, which have no
	// device and inode in their information.
	return vfs.SameFile(a, b)
}

// leads reports whether src, or the target of a link src, is the entry of
// the directory that dest names.
func (in *installer) leads(src, dest string) bool {
	t, err := realpath.Canonicalize(in.inv, src, realpath.Options{Missing: realpath.Any})
	return err == nil && realpath.SameEntry(in.inv, t, dest)
}

// install copies the file src to dest. It reports whether it passed.
func (in *installer) install(src, dest string) (ok bool) {
	inv := in.inv
	q := inv.QuoteAlways
	if in.parents && !in.makeParents(dest, false) {
		return false
	}
	srcInfo, err := inv.Stat(src)
	if err != nil {
		inv.Errorf("cannot stat %s: %s", q(src), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	if srcInfo.IsDir() {
		inv.Errorf("omitting directory %s", q(src))
		return false
	}
	if dest == "" {
		// GNU install reads an empty DEST as the working directory.
		inv.Errorf("cannot overwrite directory %s with non-directory %s", q(dest), q(src))
		return false
	}
	dfs, dname, err := inv.Resolve(dest)
	if err != nil {
		inv.Errorf("cannot create regular file %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	destInfo, derr := inv.Lstat(dest)
	exists := derr == nil
	switch {
	case errors.Is(derr, syscall.ENOTDIR), exists && strings.HasSuffix(dest, "/") && !destInfo.IsDir():
		inv.Errorf("cannot stat %s: %s", q(dest), applet.ErrorText(syscall.ENOTDIR))
		return false
	case !exists && (strings.HasSuffix(dest, "/") || path.Base(dest) == "."):
		err := error(syscall.ENOTDIR)
		if path.Base(dest) == "." {
			err = syscall.ENOENT
		}
		if _, serr := inv.Stat(path.Dir(strings.TrimRight(dest, "/"))); serr != nil {
			err = applet.Unwrap(serr)
		}
		inv.Errorf("cannot create regular file %s: %s", q(dest), applet.ErrorText(err))
		return false
	}
	if exists {
		if destInfo.IsDir() {
			inv.Errorf("cannot overwrite directory %s with non-directory %s", q(dest), q(src))
			return false
		}
		if in.compare && in.unchanged(src, srcInfo, dfs, dname, destInfo) {
			return true
		}
		// install removes dest first, so another name of src keeps the data.
		if same(srcInfo, destInfo) && in.leads(src, dest) {
			inv.Errorf("%s and %s are the same file", q(src), q(dest))
			return false
		}
		if in.created.Refuses(dest, in.backup) {
			inv.Errorf("will not overwrite just-created %s with %s", q(dest), q(src))
			return false
		}
	}
	if in.strip {
		if err := in.findStripper(); err != nil {
			inv.Errorf("cannot run strip program %s: %s", q(in.stripper), applet.ErrorText(err))
			return false
		}
	}
	var backupName string
	if exists {
		if backup.Destroys(dfs, dname, in.backup, in.suffix, src, srcInfo) {
			inv.Errorf("backing up %s might destroy source;  %s not copied", q(dest), q(src))
			return false
		}
		if in.backup != backup.None {
			b, err := backup.Make(dfs, dname, in.backup, in.suffix)
			if err != nil {
				inv.Errorf("cannot backup %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
				return false
			}
			backupName = dest + strings.TrimPrefix(b, dname)
			defer func() {
				if !ok && vfs.Rename(dfs, b, dname) == nil && in.verbose {
					fmt.Fprintf(inv.Stdout, "%s -> %s (unbackup)\n", q(backupName), q(dest))
				}
			}()
		} else {
			if err := vfs.Remove(dfs, dname); err != nil {
				inv.Errorf("cannot remove %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
				return false
			}
			if in.verbose {
				fmt.Fprintf(inv.Stdout, "removed %s\n", q(dest))
			}
		}
	}
	if in.verbose {
		fmt.Fprintf(inv.Stdout, "%s -> %s", q(src), q(dest))
		if backupName != "" {
			fmt.Fprintf(inv.Stdout, " (backup: %s)", q(backupName))
		}
		fmt.Fprintln(inv.Stdout)
	}
	if !in.copyData(src, dfs, dname, dest) {
		return false
	}
	if in.strip {
		// hail does not start the strip program from an applet.
		inv.Errorf("cannot run strip program %s: %s", q(in.stripper), applet.ErrorText(syscall.ENOSYS))
		_ = vfs.Remove(dfs, dname)
		return false
	}
	if in.uid != -1 || in.gid != -1 {
		// Until the file has its owner, only the user of install can use it.
		if err := vfs.Chmod(dfs, dname, mode.ToFileMode(in.mode&0o700)); err != nil {
			inv.Errorf("cannot change permissions of %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
		if err := vfs.Chown(dfs, dname, in.uid, in.gid); err != nil {
			inv.Errorf("cannot change ownership of %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
	}
	in.created.Add(dest)
	if err := vfs.Chmod(dfs, dname, mode.ToFileMode(in.mode)); err != nil {
		inv.Errorf("cannot change permissions of %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	if in.preserve {
		atime := srcInfo.ModTime()
		if st, ok := vfs.StatOf(srcInfo); ok {
			atime = st.Atime
		}
		if err := vfs.Chtimes(dfs, dname, atime, srcInfo.ModTime(), true); err != nil {
			inv.Errorf("cannot set timestamps for %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
			return false
		}
	}
	return true
}

// copyData copies the data of src to the new file dname of dfs, the path
// dest. It reports whether it passed.
func (in *installer) copyData(src string, dfs fs.FS, dname, dest string) bool {
	inv := in.inv
	q := inv.QuoteAlways
	r, err := inv.Open(src)
	if err != nil {
		inv.Errorf("cannot open %s for reading: %s", q(src), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	defer r.Close()
	w, err := vfs.OpenFile(dfs, dname, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL, 0o600)
	if err != nil {
		inv.Errorf("cannot create regular file %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	_, err = io.Copy(w, r)
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		inv.Errorf("error writing %s: %s", q(dest), applet.ErrorText(applet.Unwrap(err)))
		return false
	}
	return true
}

// unchanged reports whether the target dname of dfs already has the data
// of src, the mode, and the owner, so that -C leaves it.
func (in *installer) unchanged(src string, srcInfo fs.FileInfo, dfs fs.FS, dname string, destInfo fs.FileInfo) bool {
	if !destInfo.Mode().IsRegular() || destInfo.Size() != srcInfo.Size() {
		return false
	}
	if mode.FromFileMode(destInfo.Mode()) != in.mode {
		return false
	}
	st, ok := vfs.StatOf(destInfo)
	if !ok {
		return false
	}
	uid, gid := in.uid, in.gid
	if uid == -1 || gid == -1 {
		if in.inv.Host.Users == nil {
			return false
		}
		ids, err := in.inv.Host.Users.IDs()
		if err != nil {
			return false
		}
		if uid == -1 {
			uid = ids.EUID
		}
		if gid == -1 {
			gid = ids.EGID
		}
	}
	if st.UID != uid || st.GID != gid {
		return false
	}
	a, err := readAll(in.inv, src)
	if err != nil {
		return false
	}
	b, err := fs.ReadFile(dfs, dname)
	return err == nil && bytes.Equal(a, b)
}

// readAll reads the file at the path p.
func readAll(inv *applet.Invocation, p string) ([]byte, error) {
	f, err := inv.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// findStripper looks for the strip program, as a path or in $PATH.
func (in *installer) findStripper() error {
	inv := in.inv
	if strings.Contains(in.stripper, "/") {
		_, err := inv.Stat(in.stripper)
		return applet.Unwrap(err)
	}
	for _, d := range strings.Split(inv.Env.Get("PATH"), ":") {
		if d == "" {
			d = "."
		}
		if info, err := inv.Stat(join(d, in.stripper)); err == nil && !info.IsDir() {
			return nil
		}
	}
	return syscall.ENOENT
}
