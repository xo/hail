// Package chattr holds the applets chattr and lsattr, which follow chattr
// and lsattr of e2fsprogs 1.47 (D47, D51). They read and set the attribute
// flags of files, through [vfs.Attrs] and [vfs.SetAttrs].
package chattr

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// Chattr is the applet chattr.
var Chattr = &applet.Command{Name: "chattr", Run: runChattr}

// Lsattr is the applet lsattr.
var Lsattr = &applet.Command{Name: "lsattr", Run: runLsattr}

// flag is an attribute flag: its bit, its letter, and its long name.
type flag struct {
	bit    uint32
	letter byte
	name   string
}

// flags are the attribute flags, in the order that lsattr shows them.
var flags = []flag{
	{0x00000001, 's', "Secure_Deletion"},
	{0x00000002, 'u', "Undelete"},
	{0x00000008, 'S', "Synchronous_Updates"},
	{0x00010000, 'D', "Synchronous_Directory_Updates"},
	{0x00000010, 'i', "Immutable"},
	{0x00000020, 'a', "Append_Only"},
	{0x00000040, 'd', "No_Dump"},
	{0x00000080, 'A', "No_Atime"},
	{0x00000004, 'c', "Compression_Requested"},
	{0x00000800, 'E', "Encrypted"},
	{0x00004000, 'j', "Journaled_Data"},
	{0x00001000, 'I', "Indexed_directory"},
	{0x00008000, 't', "No_Tailmerging"},
	{0x00020000, 'T', "Top_of_Directory_Hierarchies"},
	{0x00080000, 'e', "Extents"},
	{0x00800000, 'C', "No_COW"},
	{0x02000000, 'x', "DAX"},
	{0x40000000, 'F', "Casefold"},
	{0x10000000, 'N', "Inline_Data"},
	{0x20000000, 'P', "Project_Hierarchy"},
	{0x00100000, 'V', "Verity"},
	{0x00000400, 'm', "Dont_Compress"},
}

// settable are the letters that chattr takes.
const settable = "aAcCdDeijPsStTuFxm"

// Short returns the flags v as lsattr shows them, one letter or dash for
// each flag.
func Short(v uint32) string {
	b := make([]byte, len(flags))
	for i, f := range flags {
		b[i] = '-'
		if v&f.bit != 0 {
			b[i] = f.letter
		}
	}
	return string(b)
}

// Long returns the flags v as lsattr -l shows them, by their names.
func Long(v uint32) string {
	var names []string
	for _, f := range flags {
		if v&f.bit != 0 {
			names = append(names, f.name)
		}
	}
	if len(names) == 0 {
		return "---"
	}
	return strings.Join(names, ", ")
}

// readAttrs reads the attribute flags of the file p. A symbolic link has
// none: Linux refuses the ioctl on it.
func readAttrs(inv *applet.Invocation, p string, info fs.FileInfo) (uint32, error) {
	if info.Mode()&fs.ModeSymlink != 0 {
		return 0, syscall.EOPNOTSUPP
	}
	f, err := inv.OpenFile(p, vfs.O_RDONLY|vfs.O_NONBLOCK|vfs.O_NOFOLLOW, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return vfs.Attrs(f)
}

// writeAttrs sets the attribute flags of the file p to v.
func writeAttrs(inv *applet.Invocation, p string, v uint32) error {
	f, err := inv.OpenFile(p, vfs.O_RDONLY|vfs.O_NONBLOCK|vfs.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	return vfs.SetAttrs(f, v)
}

// errText returns the text of err, without its path.
func errText(err error) string {
	return applet.ErrorText(applet.Unwrap(err))
}

// lister holds the options of one run of lsattr.
type lister struct {
	inv                    *applet.Invocation
	recursive, all, dirs   bool
	long, version, project bool
	ok                     bool
}

// runLsattr runs lsattr.
func runLsattr(ctx context.Context, inv *applet.Invocation) applet.Result {
	l := &lister{inv: inv, ok: true}
	var ops []string
	done := false
	for _, a := range inv.Args[1:] {
		if done || a == "-" || !strings.HasPrefix(a, "-") {
			ops = append(ops, a)
			continue
		}
		if a == "--" {
			done = true
			continue
		}
		for _, c := range a[1:] {
			switch c {
			case 'R':
				l.recursive = true
			case 'a':
				l.all = true
			case 'd':
				l.dirs = true
			case 'l':
				l.long = true
			case 'v':
				l.version = true
			case 'p':
				l.project = true
			case 'V':
			default:
				inv.Errorf("invalid option -- '%c'", c)
				return inv.Usage(1, "")
			}
		}
	}
	if len(ops) == 0 {
		ops = []string{"."}
		if !l.dirs {
			l.listDir(ctx, ".", true)
			return l.status()
		}
	}
	for _, p := range ops {
		if ctx.Err() != nil {
			break
		}
		info, err := inv.Lstat(p)
		if err != nil {
			inv.Errorf("%s while trying to stat %s", errText(err), p)
			l.ok = false
			continue
		}
		if info.IsDir() && !l.dirs {
			l.listDir(ctx, p, false)
			continue
		}
		l.show(p, info)
	}
	return l.status()
}

// status returns the status of the run of l.
func (l *lister) status() applet.Result {
	if l.ok {
		return applet.Exit(0)
	}
	return applet.Exit(1)
}

// show writes the line of the file p.
func (l *lister) show(p string, info fs.FileInfo) {
	inv := l.inv
	v, err := readAttrs(inv, p, info)
	if err != nil {
		inv.Errorf("%s While reading flags on %s", errText(err), p)
		l.ok = false
		return
	}
	var b strings.Builder
	if l.project {
		inv.Errorf("%s While reading project on %s", applet.ErrorText(syscall.ENOTTY), p)
		l.ok = false
		return
	}
	if l.version {
		inv.Errorf("%s While reading version on %s", applet.ErrorText(syscall.ENOTTY), p)
		l.ok = false
		return
	}
	if l.long {
		fmt.Fprintf(&b, "%-28s %s\n", p, Long(v))
	} else {
		fmt.Fprintf(&b, "%s %s\n", Short(v), p)
	}
	_, _ = fmt.Fprint(inv.Stdout, b.String())
}

// listDir writes the lines of the entries of the directory p, in the order
// of the directory. top is true for the working directory without an
// operand, whose entries have no prefix.
func (l *lister) listDir(ctx context.Context, p string, top bool) {
	inv := l.inv
	fsys, name, err := inv.Resolve(p)
	var d vfs.Dir
	if err == nil {
		d, err = vfs.OpenDir(fsys, name)
	}
	var entries []fs.DirEntry
	if err == nil {
		entries, err = d.ReadDir()
		d.Close()
	} else if errors.Is(err, errors.ErrUnsupported) {
		entries, err = fs.ReadDir(fsys, name)
	}
	if err != nil {
		inv.Errorf("Couldn't open directory %s: %s", p, errText(err))
		l.ok = false
		return
	}
	names := make([]string, 0, len(entries)+2)
	if l.all {
		names = append(names, ".", "..")
	}
	for _, e := range entries {
		if l.all || !strings.HasPrefix(e.Name(), ".") {
			names = append(names, e.Name())
		}
	}
	for _, n := range names {
		if ctx.Err() != nil {
			return
		}
		child := p + "/" + n
		if top {
			child = "./" + n
		}
		info, err := inv.Lstat(child)
		if err != nil {
			inv.Errorf("%s while trying to stat %s", errText(err), child)
			l.ok = false
			continue
		}
		l.show(child, info)
		if l.recursive && info.IsDir() && n != "." && n != ".." {
			fmt.Fprintf(inv.Stdout, "\n%s:\n", child)
			l.listDir(ctx, child, false)
			fmt.Fprintln(inv.Stdout)
		}
	}
}

// changer holds the options of one run of chattr.
type changer struct {
	inv                *applet.Invocation
	add, remove, set   uint32
	hasSet             bool
	recursive, verbose bool
	silent             bool
	ok                 bool
	// extra holds "version" and "project" for -v and -p.
	extra []string
}

// parseMode reads a mode of chattr, such as +A, -ia or =d.
func (c *changer) parseMode(s string) bool {
	var v uint32
	for i := 1; i < len(s); i++ {
		if strings.IndexByte(settable, s[i]) < 0 {
			return false
		}
		for _, f := range flags {
			if f.letter == s[i] {
				v |= f.bit
			}
		}
	}
	switch s[0] {
	case '+':
		c.add |= v
	case '-':
		c.remove |= v
	case '=':
		c.set |= v
		c.hasSet = true
	}
	return true
}

// runChattr runs chattr.
func runChattr(ctx context.Context, inv *applet.Invocation) applet.Result {
	c := &changer{inv: inv, ok: true}
	args := inv.Args[1:]
	i := 0
	modes := 0
	for ; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			i++
		case len(a) > 1 && a[0] == '-' && strings.IndexByte("RVfvp", a[1]) >= 0:
			for j := 1; j < len(a); j++ {
				switch a[j] {
				case 'R':
					c.recursive = true
				case 'V':
					c.verbose = true
				case 'f':
					c.silent = true
				case 'v', 'p':
					// The version and the project take a value, in the rest
					// of the argument or in the next one. hail cannot set
					// them, and each file fails.
					c.extra = append(c.extra, map[byte]string{'v': "version", 'p': "project"}[a[j]])
					if j == len(a)-1 {
						i++
					}
					j = len(a)
					modes++
				default:
					return inv.Usage(1, "invalid option -- '%c'", a[j])
				}
			}
			continue
		case len(a) > 1 && (a[0] == '+' || a[0] == '-' || a[0] == '='):
			if !c.parseMode(a) {
				return inv.Usage(1, "invalid mode %s", inv.Quote(a))
			}
			modes++
			continue
		}
		break
	}
	ops := args[i:]
	switch {
	case modes == 0:
		inv.Errorf("Must use '-v', =, - or +")
		return inv.Usage(1, "")
	case c.hasSet && (c.add != 0 || c.remove != 0):
		inv.Errorf("= is incompatible with - and +")
		return inv.Usage(1, "")
	case c.add&c.remove != 0:
		inv.Errorf("Can't both set and unset same flag.")
		return inv.Usage(1, "")
	case len(ops) == 0:
		return inv.Usage(1, "no files specified")
	}
	for _, p := range ops {
		if ctx.Err() != nil {
			break
		}
		c.change(ctx, p)
	}
	if c.ok {
		return applet.Exit(0)
	}
	return applet.Exit(1)
}

// change changes the flags of the file p, and of the files under it with
// -R.
func (c *changer) change(ctx context.Context, p string) {
	inv := c.inv
	info, err := inv.Lstat(p)
	if err != nil {
		if !c.silent {
			inv.Errorf("%s while trying to stat %s", errText(err), p)
		}
		c.ok = false
		return
	}
	for _, what := range c.extra {
		if !c.silent {
			inv.Errorf("%s while setting %s on %s", applet.ErrorText(syscall.ENOTTY), what, p)
		}
		c.ok = false
	}
	if c.add == 0 && c.remove == 0 && !c.hasSet {
		return
	}
	old, err := readAttrs(inv, p, info)
	if err != nil {
		if !c.silent {
			inv.Errorf("%s while reading flags on %s", errText(err), p)
		}
		c.ok = false
	} else {
		v := old&^c.remove | c.add
		if c.hasSet {
			v = c.set
		}
		if c.verbose {
			fmt.Fprintf(inv.Stdout, "Flags of %s set as %s\n", p, Short(v))
		}
		if v != old {
			if err := writeAttrs(inv, p, v); err != nil {
				if !c.silent {
					inv.Errorf("%s while setting flags on %s", errText(err), p)
				}
				c.ok = false
			}
		}
	}
	if !c.recursive || !info.IsDir() {
		return
	}
	fsys, name, err := inv.Resolve(p)
	var entries []fs.DirEntry
	var d vfs.Dir
	if err == nil {
		if d, err = vfs.OpenDir(fsys, name); err == nil {
			entries, err = d.ReadDir()
			d.Close()
		} else if errors.Is(err, errors.ErrUnsupported) {
			entries, err = fs.ReadDir(fsys, name)
		}
	}
	if err != nil {
		if !c.silent {
			inv.Errorf("%s while reading directory %s", errText(err), p)
		}
		c.ok = false
		return
	}
	for _, e := range entries {
		if ctx.Err() != nil {
			return
		}
		c.change(ctx, strings.TrimSuffix(p, "/")+"/"+e.Name())
	}
}
