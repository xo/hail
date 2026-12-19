// Package rename is the applet rename, which follows rename of util-linux
// (D47, D51), and not the rename of Perl. It replaces a string in the names
// of files, or with -s in the targets of symbolic links. When the string
// holds no slash, it replaces only in the last part of the name. It renames
// through the file system of the invocation.
package rename

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Rename is the applet rename.
var Rename = &applet.Command{Name: "rename", Run: run}

// The results of one file, which run joins with a bitwise or.
const (
	unchanged = 0
	renamed   = 1
	failed    = 2
)

// The statuses of rename of util-linux.
const (
	statusSomeFailed = 2
	statusNothing    = 4
)

// renamer holds the options of one run.
type renamer struct {
	inv              *applet.Invocation
	verbose, noAct   bool
	all, last        bool
	noOverwrite, ask bool
	symlink          bool
	from, to         string
}

// run runs rename.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	r := &renamer{inv: inv}
	// seen holds the option given first of each pair that cannot be
	// given together. The second one given is an error.
	pairs := [][2]string{{"all", "last"}, {"no-overwrite", "interactive"}}
	seen := make([]string, len(pairs))
	set := func(dst *bool, long string) func(*ox.Context) error {
		return func(*ox.Context) error {
			for i, p := range pairs {
				if p[0] != long && p[1] != long {
					continue
				}
				if seen[i] != "" && seen[i] != long {
					inv.Errorf("options --%s and --%s cannot be combined", seen[i], long)
					return &applet.Stop{Status: 1}
				}
				seen[i] = long
			}
			*dst = true
			return nil
		}
	}
	args, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage:       "replace a string in the names of files",
		Operands:    "FROM TO FILE...",
		LongOptions: []string{"verbose", "version", "help", "all", "last", "no-act", "no-overwrite", "interactive", "symlink"},
		Flags: ox.Flags().
			Hook("verbose", "say what is done", func(*ox.Context) { r.verbose = true }, ox.Short("v")).
			Hook("symlink", "replace in the targets of symbolic links", func(*ox.Context) { r.symlink = true }, ox.Short("s")).
			Hook("no-act", "change nothing", func(*ox.Context) { r.noAct = true }, ox.Short("n")).
			Hook("all", "replace each FROM", set(&r.all, "all"), ox.Short("a")).
			Hook("last", "replace only the last FROM", set(&r.last, "last"), ox.Short("l")).
			Hook("no-overwrite", "do not replace a file that exists", set(&r.noOverwrite, "no-overwrite"), ox.Short("o")).
			Hook("interactive", "ask before a file that exists is replaced", set(&r.ask, "interactive"), ox.Short("i")),
	})
	if !ok {
		return res
	}
	if len(args) < 3 {
		return ulopt.Usage(inv, "not enough arguments")
	}
	r.from, r.to = args[0], args[1]
	if r.from == r.to {
		return applet.Exit(statusNothing)
	}
	ret := 0
	for _, name := range args[2:] {
		if ctx.Err() != nil {
			return applet.Canceled(ctx)
		}
		if r.symlink {
			ret |= r.link(name)
		} else {
			ret |= r.file(name)
		}
	}
	switch ret {
	case unchanged:
		return applet.Exit(statusNothing)
	case renamed:
		return applet.Exit(0)
	case failed:
		return applet.Exit(1)
	}
	return applet.Exit(statusSomeFailed)
}

// replace replaces from in s, and reports whether s changed. When from
// holds no slash, it replaces only in the last part of s, after the
// slashes at the end of s are dropped. It returns s without those slashes
// too.
func (r *renamer) replace(s string) (old, name string, ok bool) {
	dir, base := "", s
	if !strings.Contains(r.from, "/") {
		// A name of only slashes stays whole.
		if t := strings.TrimRight(s, "/"); t != "" {
			s, base = t, t
			if i := strings.LastIndexByte(s, '/'); i >= 0 {
				dir, base = s[:i+1], s[i+1:]
			}
		}
	}
	var b strings.Builder
	switch {
	case r.all:
		rest, found := base, false
		for {
			i := strings.Index(rest, r.from)
			if i < 0 {
				break
			}
			found = true
			b.WriteString(rest[:i])
			b.WriteString(r.to)
			rest = rest[i+len(r.from):]
			if r.from == "" {
				if rest == "" {
					break
				}
				b.WriteByte(rest[0])
				rest = rest[1:]
			}
		}
		if !found {
			return s, s, false
		}
		b.WriteString(rest)
	default:
		i := strings.Index(base, r.from)
		if r.last {
			i = strings.LastIndex(base, r.from)
		}
		if i < 0 {
			return s, s, false
		}
		b.WriteString(base[:i])
		b.WriteString(r.to)
		b.WriteString(base[i+len(r.from):])
	}
	name = dir + b.String()
	return s, name, name != s
}

// exists reports whether the path p names a file, after it follows
// symbolic links, as access(2) with F_OK says.
func (r *renamer) exists(p string) bool {
	fi, err := r.inv.Stat(p)
	// A name that ends in a slash names a directory, or nothing.
	return err == nil && (fi.IsDir() || !strings.HasSuffix(p, "/"))
}

// confirm asks whether to replace the file name, and reads the answer from
// the standard input. A line that starts with y or Y says yes.
func (r *renamer) confirm(name string) bool {
	r.print("%s: overwrite `%s'? ", r.inv.ShortName(), name)
	line, err := r.readLine()
	if err != nil && line == "" {
		r.print("n\n")
		return false
	}
	return line[0] == 'y' || line[0] == 'Y'
}

// readLine reads one line of the standard input, a byte at a time, so
// that the bytes after it stay for the next reader.
func (r *renamer) readLine() (string, error) {
	var b []byte
	c := make([]byte, 1)
	// A reader that gives no byte and no error 100 times in a row stops
	// the read, as bufio stops it.
	for empty := 0; empty < 100; {
		n, err := r.inv.Stdin.Read(c)
		switch {
		case n == 1:
			empty = 0
			b = append(b, c[0])
			if c[0] == '\n' {
				return string(b), nil
			}
		case err != nil:
			return string(b), err
		default:
			empty++
		}
	}
	return string(b), io.ErrNoProgress
}

// print writes to the standard output.
func (r *renamer) print(format string, args ...any) {
	_, _ = io.WriteString(r.inv.Stdout, fmt.Sprintf(format, args...))
}

// skip reports whether to leave the new name name alone, because it
// exists and -o, -n or the answer of -i says so.
func (r *renamer) skip(name string) bool {
	if !r.noOverwrite && !r.ask || !r.exists(name) {
		return false
	}
	return r.noOverwrite || r.noAct || !r.confirm(name)
}

// file renames the file name.
func (r *renamer) file(name string) int {
	if _, err := r.inv.Lstat(name); err != nil {
		r.inv.Errorf("%s: not accessible: %s", name, applet.ErrorText(err))
		return failed
	}
	old, newName, ok := r.replace(name)
	if !ok {
		return unchanged
	}
	ret := renamed
	if r.skip(newName) {
		if r.verbose {
			r.print("Skipping existing file: `%s'\n", newName)
		}
		ret = unchanged
	}
	if !r.noAct && ret == renamed {
		if err := r.rename(old, newName); err != nil {
			r.inv.Errorf("%s: rename to %s failed: %s", old, newName, applet.ErrorText(err))
			ret = failed
		}
	}
	if r.verbose && (r.noAct || ret == renamed) {
		r.print("`%s' -> `%s'\n", old, newName)
	}
	return ret
}

// rename renames the file old to name.
func (r *renamer) rename(old, name string) error {
	ofs, oname, err := r.inv.Resolve(old)
	if err != nil {
		return err
	}
	nfs, nname, err := r.inv.Resolve(name)
	if err != nil {
		return err
	}
	if ofs != nfs {
		return syscall.EXDEV
	}
	err = vfs.Rename(ofs, oname, nname)
	if !errors.Is(err, syscall.EEXIST) {
		return err
	}
	// The rename of Go refuses a directory as the new name. rename(2)
	// takes it when the old name is a directory and the new one is empty,
	// and fails as below in the other cases.
	nfi, nerr := fs.Lstat(nfs, nname)
	ofi, oerr := fs.Lstat(ofs, oname)
	switch {
	case nerr != nil || oerr != nil || !nfi.IsDir():
		return err
	case !ofi.IsDir():
		return syscall.EISDIR
	case oname == ".":
		return syscall.EBUSY
	case strings.HasPrefix(nname, oname+"/"):
		return syscall.EINVAL
	}
	entries, rerr := fs.ReadDir(nfs, nname)
	switch {
	case rerr != nil:
		return err
	case len(entries) > 0:
		return syscall.ENOTEMPTY
	}
	if err := vfs.Remove(nfs, nname); err != nil {
		return err
	}
	if err := vfs.Rename(ofs, oname, nname); err != nil {
		// Put back the empty directory that the rename was to replace.
		_ = vfs.Mkdir(nfs, nname, nfi.Mode().Perm())
		return err
	}
	return nil
}

// link replaces in the target of the symbolic link name.
func (r *renamer) link(name string) int {
	fi, err := r.inv.Lstat(name)
	if err != nil {
		r.inv.Errorf("%s: not accessible: %s", name, applet.ErrorText(err))
		return failed
	}
	if fi.Mode()&fs.ModeSymlink == 0 {
		r.inv.Errorf("%s: not a symbolic link", name)
		return failed
	}
	fsys, fname, err := r.inv.Resolve(name)
	if err != nil {
		r.inv.Errorf("%s: readlink failed: %s", name, applet.ErrorText(err))
		return failed
	}
	target, err := fs.ReadLink(fsys, fname)
	if err != nil {
		r.inv.Errorf("%s: readlink failed: %s", name, applet.ErrorText(err))
		return failed
	}
	_, newTarget, ok := r.replace(target)
	if !ok {
		return unchanged
	}
	ret := renamed
	if r.skip(newTarget) {
		if r.verbose {
			r.print("Skipping existing link: `%s' -> `%s'\n", name, target)
		}
		ret = unchanged
	}
	if !r.noAct && ret == renamed {
		if err := vfs.Remove(fsys, fname); err != nil {
			r.inv.Errorf("%s: unlink failed: %s", name, applet.ErrorText(err))
			return failed
		}
		if err := vfs.Symlink(fsys, newTarget, fname); err != nil {
			r.inv.Errorf("%s: creating symlink failed: %s", name, applet.ErrorText(err))
			return failed
		}
	}
	if r.verbose && (r.noAct || ret == renamed) {
		r.print("%s: `%s' -> `%s'\n", name, target, newTarget)
	}
	return ret
}
