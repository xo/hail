package getfattr

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/ox"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/vfs"
)

// Setfattr is the applet setfattr.
var Setfattr = &applet.Command{Name: "setfattr", Run: runSet}

// The lines of a usage error, as the reference writes them.
const (
	setSynopsis = "Usage: setfattr {-n name} [-v value] [-h] file...\n" +
		"       setfattr {-x name} [-h] file...\n" +
		"       setfattr [-hP] --restore=file"
	setHint = "Try `setfattr --help' for more information."
)

const (
	// maxLine is the longest line of a dump. A value of the longest size
	// that vfs reads fits in it in hex.
	maxLine = 33 << 20
	// maxPath is the longest name of a file in a dump for -P, as PATH_MAX
	// of Linux.
	maxPath = 4096
)

// setter holds the options and the state of one run of setfattr.
type setter struct {
	inv      *applet.Invocation
	ttyErr   bool
	nofollow bool
	physical bool
	// warned is true after the warnings about a dump.
	warned bool
	failed bool
}

// once is a flag that a command line can give only once.
type once struct {
	value string
	set   bool
}

// flag returns the hook of the flag.
func (o *once) flag() ox.Option {
	return ox.Default(func(_ *ox.Context, s string) error {
		if o.set {
			return &applet.Stop{Status: 2, Usage: true}
		}
		o.value, o.set = s, true
		return nil
	})
}

// runSet runs setfattr.
func runSet(ctx context.Context, inv *applet.Invocation) applet.Result {
	s := &setter{inv: inv, ttyErr: inv.IsTerminal(2)}
	var name, remove, value once
	var restore []string
	var raw bool
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "set the extended attributes of files",
		Operands: "FILE...",
		Status:   2,
		Synopsis: setSynopsis,
		Hint:     setHint,
		Flags: ox.Flags().
			Var("name", "set the attribute NAME", ox.HookT, name.flag(), ox.Short("n"), ox.Spec("NAME")).
			Var("remove", "remove the attribute NAME", ox.HookT, remove.flag(), ox.Short("x"), ox.Spec("NAME")).
			Var("value", "the value for -n, as text, or in hex after 0x, or in base64 after 0s", ox.HookT, value.flag(), ox.Short("v"), ox.Spec("VALUE")).
			Bool("no-dereference", "change a symbolic link itself, and not the file that it names", ox.Bind(&s.nofollow), ox.Short("h")).
			Bool("physical", "with --restore, refuse a name that goes through a symbolic link", ox.Bind(&s.physical), ox.Short("P")).
			Var("restore", "set the attributes in FILE, which getfattr -d wrote, or in the standard input for -", ox.HookT, ox.Default(func(_ *ox.Context, p string) error {
				restore = append(restore, p)
				return nil
			}), ox.Spec("FILE")).
			Bool("raw", "take the value as it is", ox.Bind(&raw)),
	})
	if !ok {
		return res
	}
	if len(restore) > 0 {
		if name.set || remove.set || value.set || raw {
			return inv.Usage(2, "")
		}
		for _, p := range restore {
			s.restore(ctx, p)
		}
		if len(ops) > 0 {
			return inv.Usage(2, "")
		}
		return s.result(ctx)
	}
	if len(ops) == 0 || name.set == remove.set || remove.set && value.set || s.physical {
		return inv.Usage(2, "")
	}
	data := []byte(value.value)
	if !raw {
		var err error
		if data, err = decode(value.value); err != nil {
			fmt.Fprintln(inv.Stderr, err)
			return applet.Exit(1)
		}
	}
	for _, p := range ops {
		if ctx.Err() != nil {
			break
		}
		x, n, follow, err := attrsOf(inv, p, s.nofollow)
		switch {
		case err != nil:
		case remove.set:
			err = x.Removexattr(n, unescapeName(remove.value), follow)
		default:
			err = x.Setxattr(n, unescapeName(name.value), data, follow)
		}
		if err != nil {
			s.fail(p, err)
		}
	}
	return s.result(ctx)
}

// result returns the result of the run.
func (s *setter) result(ctx context.Context) applet.Result {
	if s.failed || ctx.Err() != nil {
		return applet.Exit(1)
	}
	return applet.Exit(0)
}

// fail writes the error err of the file p, and sets the status to 1.
func (s *setter) fail(p string, err error) {
	s.failed = true
	s.inv.Errorf("%s: %s", printable(p, "\n\r\\", s.ttyErr), errText(err))
}

// warn writes the warnings of the reference about a dump, once for a run. A
// dump can name any file that the user can write.
func (s *setter) warn() {
	if s.warned {
		return
	}
	s.warned = true
	if !s.physical {
		fmt.Fprintln(s.inv.Stderr, "Warning: option --restore=file is unsafe without option -P (--physical) as it traverses symbolic links in pathnames")
	}
	if !s.nofollow {
		fmt.Fprintln(s.inv.Stderr, "Warning: option --restore=file is unsafe without option -h (--no-dereference) as it dereferences symbolic link pathnames")
	}
}

// errLong is the error of a line of a dump that is longer than maxLine.
var errLong = errors.New("the line is too long")

// dump reads the lines of a dump.
type dump struct {
	r *bufio.Reader
	// n is the number of lines so far.
	n int
}

// line returns the next line, without the line feed and the carriage returns
// at its end. At the end of the dump, the error is [io.EOF].
func (d *dump) line() (string, error) {
	var buf []byte
	for {
		part, err := d.r.ReadSlice('\n')
		if len(buf)+len(part) > maxLine {
			return "", errLong
		}
		buf = append(buf, part...)
		switch {
		case err == bufio.ErrBufferFull:
			continue
		case err == io.EOF && len(buf) > 0:
		case err != nil:
			return "", err
		}
		d.n++
		return strings.TrimRight(string(buf), "\r\n"), nil
	}
}

// restore sets the attributes in the dump p. As in the reference, a dump
// that does not open gives a message and no other status.
func (s *setter) restore(ctx context.Context, p string) {
	in, shown := s.inv.Stdin, "standard input"
	if p != "-" {
		f, err := s.inv.Open(p)
		if err != nil {
			s.inv.Errorf("%s: %s", printable(p, "\n\r\\", s.ttyErr), errText(err))
			return
		}
		defer f.Close()
		in, shown = f, p
	}
	if in == nil {
		return
	}
	d := &dump{r: bufio.NewReader(in)}
	for ctx.Err() == nil {
		more, err := s.block(ctx, d, p)
		if err != nil {
			s.fail(shown, err)
			return
		}
		if !more {
			return
		}
	}
}

// block reads one block of the dump d, whose name is p, and sets its
// attributes: a line with the name of a file, then one line for each
// attribute, up to an empty line. more is false at the end of the dump, and
// after an error that ends it.
func (s *setter) block(ctx context.Context, d *dump, p string) (more bool, err error) {
	start := d.n
	line, err := d.line()
	for err == nil && line == "" {
		line, err = d.line()
	}
	if err == io.EOF {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	name, ok := strings.CutPrefix(line, "# file: ")
	if !ok {
		s.failed = true
		if p == "-" {
			s.inv.Errorf("No filename found in line %d of standard input, aborting", start)
		} else {
			s.inv.Errorf("%s: No filename found in line %d, aborting", printable(p, "\n\r\\", s.ttyErr), start)
		}
		return false, nil
	}
	s.warn()
	name = unescapeName(name)
	t := target{name: name}
	if s.physical {
		dir, _ := splitLast(name)
		if err := t.lookup(s.inv, name, !s.nofollow); err != nil {
			s.failed = true
			s.inv.Errorf("lookup of directory %s without following symlinks: %s", printable(dir, "\n\r\\", s.ttyErr), errText(err))
			return false, nil
		}
		defer t.close()
	} else {
		t.Xattrs, t.name, t.follow, t.err = attrsOf(s.inv, name, s.nofollow)
	}
	for ctx.Err() == nil {
		line, err := d.line()
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if line == "" {
			return true, nil
		}
		attr, text, _ := strings.Cut(line, "=")
		value, err := decode(text)
		if err != nil {
			s.failed = true
			fmt.Fprintln(s.inv.Stderr, err)
			continue
		}
		if err = t.err; err == nil {
			err = t.Setxattr(t.name, unescapeName(attr), value, t.follow)
		}
		if err != nil {
			s.fail(name, err)
		}
	}
	return false, nil
}

// target is the file of one block of a dump.
type target struct {
	vfs.Xattrs
	name   string
	follow bool
	// dir is the open directory that holds the file, or nil.
	dir vfs.Dir
	// err is the error of each attribute of the file.
	err error
}

// close closes the directory of t.
func (t *target) close() {
	if t.dir != nil {
		t.dir.Close()
	}
}

// splitLast splits the path p into its directory, with the slash at its
// end, and its last element. A path that ends in a slash is all directory.
func splitLast(p string) (dir, last string) {
	i := strings.LastIndexByte(p, '/')
	return p[:i+1], p[i+1:]
}

// lookup finds the file p for -P. It opens each directory in p from the one
// before it, and refuses a symbolic link, so that a dump cannot use a link
// to change a file elsewhere. The name can still hold ".." and start with a
// slash, as in the reference. A link in the last element is followed when
// follow is true.
//
// The reference follows a link at the end of p when a slash comes after it,
// such as "l/", because it gives such a name to the system as it is. hail
// refuses it.
func (t *target) lookup(inv *applet.Invocation, p string, follow bool) error {
	if len(p) >= maxPath {
		return syscall.ENAMETOOLONG
	}
	dir, last := splitLast(p)
	if dir == "" && last != "." && last != ".." {
		t.Xattrs, t.name, t.follow, t.err = attrsOf(inv, p, !follow)
		return nil
	}
	if last == ".." {
		dir, last = dir+"..", "."
	} else if last == "" {
		last = "."
	}
	d, err := openPhysical(inv, dir)
	if err != nil {
		return err
	}
	x, ok := vfs.XattrsOf(d)
	if !ok {
		t.err = errNoXattrs
	}
	t.Xattrs, t.dir, t.name, t.follow = x, d, last, follow
	return nil
}

// openPhysical opens the directory p, and follows no symbolic link in p. It
// goes through the directories one at a time, each opened from the one
// before it. It keeps open only those that a later ".." goes back to.
func openPhysical(inv *applet.Invocation, p string) (vfs.Dir, error) {
	base := "."
	if strings.HasPrefix(p, "/") {
		base = "/"
	}
	d, err := openBase(inv, base)
	if err != nil {
		return nil, err
	}
	// open holds the directories from the base down to the current one.
	open := []vfs.Dir{d}
	defer func() {
		for _, d := range open {
			d.Close()
		}
	}()
	elems := strings.FieldsFunc(p, func(r rune) bool { return r == '/' })
	last := -1
	for i, e := range elems {
		if e == ".." {
			last = i
		}
	}
	for i, e := range elems {
		switch {
		case e == ".":
			continue
		case e != "..":
			sub, err := open[len(open)-1].OpenDir(e)
			if err != nil {
				return nil, err
			}
			if i > last {
				for _, d := range open {
					d.Close()
				}
				open = open[:0]
			}
			open = append(open, sub)
			continue
		case len(open) > 1:
			open[len(open)-1].Close()
			open = open[:len(open)-1]
			continue
		case base == "/":
			continue
		case base == ".":
			base = ".."
		default:
			base += "/.."
		}
		up, err := openBase(inv, base)
		if err != nil {
			return nil, err
		}
		open[0].Close()
		open[0] = up
	}
	d = open[len(open)-1]
	open = open[:len(open)-1]
	return d, nil
}

// openBase opens the directory p, which is the root, the working directory,
// or one above it. The path of the working directory can hold links.
func openBase(inv *applet.Invocation, p string) (vfs.Dir, error) {
	var fsys fs.FS
	fsys, name, err := walk.Target(inv, p)
	if err != nil {
		return nil, err
	}
	return vfs.OpenDir(fsys, name)
}
