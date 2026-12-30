// Package namei is the applet namei, which follows namei of util-linux (D47,
// D51). It walks a path one name at a time, and shows what each name is. After
// a symbolic link it walks the target of the link, so that the output shows
// where a path breaks.
package namei

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mode"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/applets/internal/ulopt"
	"github.com/xo/hail/applets/internal/width"
	"github.com/xo/hail/applets/mountpoint"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Namei is the applet namei.
var Namei = &applet.Command{Name: "namei", Run: run}

// maxLinks is the number of symbolic links that namei follows in one path, as
// the reference does. So a loop of links ends.
const maxLinks = 20

// options holds what the flags ask for.
type options struct {
	mounts, modes, owners, noLinks, vertical bool
}

// run runs namei.
func run(ctx context.Context, inv *applet.Invocation) applet.Result {
	var o options
	long := false
	paths, res, ok := ulopt.Parse(inv, applet.Spec{
		Usage:    "follow a path one name at a time",
		Operands: "PATH...",
		Flags: ox.Flags().
			Bool("mountpoints", "show the mount point of a file system as D", ox.Short("x"), ox.Bind(&o.mounts)).
			Bool("modes", "show the mode of each file", ox.Short("m"), ox.Bind(&o.modes)).
			Bool("owners", "show the owner and the group of each file", ox.Short("o"), ox.Bind(&o.owners)).
			Bool("long", "the same as -m -o -v", ox.Short("l"), ox.Bind(&long)).
			Bool("nosymlinks", "do not follow symbolic links", ox.Short("n"), ox.Bind(&o.noLinks)).
			Bool("vertical", "align the modes and the owners", ox.Short("v"), ox.Bind(&o.vertical)),
	})
	if !ok {
		return res
	}
	if long {
		o.modes, o.owners, o.vertical = true, true, true
	}
	if len(paths) == 0 {
		return ulopt.Usage(inv, "pathname argument is missing")
	}
	n := &namei{
		inv: inv, o: o, out: bufio.NewWriter(inv.Stdout),
		users: make(map[int]string), groups: make(map[int]string),
	}
	status := 0
	for _, p := range paths {
		if ctx.Err() != nil {
			_ = n.out.Flush()
			return applet.Canceled(ctx)
		}
		n.links, n.entries, n.stopped = 0, nil, false
		n.walk(p, "", 0)
		if _, err := inv.Stat(p); err != nil || n.failed() {
			status = 1
		}
		if n.links > maxLinks {
			quotestyle.Errorf(inv, "%s: exceeded limit of symlinks", p)
			status = 1
		}
		n.print(p)
		if err := n.out.Flush(); err != nil {
			return inv.WriteError(err)
		}
	}
	return applet.Exit(status)
}

// entry is one name of a path.
type entry struct {
	name  string
	level int
	// info describes the file, and err is the error of a name without one.
	info  fs.FileInfo
	err   error
	mount bool
	// target is the text of a symbolic link.
	target string
	link   bool
	user   string
	group  string
}

// namei holds the state of a run.
type namei struct {
	inv *applet.Invocation
	o   options
	out *bufio.Writer

	// entries holds the names of the path, and links counts its symbolic
	// links. stopped is true after an error that ends the path.
	entries []entry
	links   int
	stopped bool

	// users and groups hold the names that are known already, and userWidth
	// and groupWidth the width of the longest one.
	users, groups         map[int]string
	userWidth, groupWidth int
}

// failed reports whether the path has a name without a file.
func (n *namei) failed() bool {
	k := len(n.entries)
	return k > 0 && n.entries[k-1].err != nil
}

// walk walks the path p, which starts in the folder dir, or in the working
// directory when dir is "". It returns the path of its last file.
func (n *namei) walk(p, dir string, level int) string {
	if p == "" {
		// The reference shows nothing for the empty path.
		n.add("", "", level, syscall.ENOENT)
	}
	if strings.HasPrefix(p, "/") {
		dir = "/"
		n.add(dir, "/", level, nil)
	}
	for name := range strings.SplitSeq(p, "/") {
		if name == "" {
			continue
		}
		if n.stopped {
			break
		}
		full := name
		switch {
		case dir == "/":
			full = "/" + name
		case dir != "":
			full = dir + "/" + name
		}
		var err error
		if name == "." || name == ".." {
			err = n.search(dir)
		}
		e := n.add(full, name, level, err)
		if !e.link || n.o.noLinks || n.stopped {
			dir = full
			continue
		}
		if n.links > maxLinks {
			n.stopped = true
			break
		}
		// The walk continues at the target, and the next name of p is a
		// name in it.
		dir = n.walk(e.target, dir, level+1)
	}
	return dir
}

// search reports whether the user can search the folder dir. The file system of
// the invocation resolves "." and ".." from the text of the path, and so it
// does not search the folder.
func (n *namei) search(dir string) error {
	if dir == "" {
		dir = "."
	}
	fsys, name, err := n.inv.Resolve(dir)
	if err != nil {
		return err //nolint:wrapcheck // the message names the file
	}
	if err := vfs.Access(fsys, name, vfs.AccessExec); !errors.Is(err, errors.ErrUnsupported) {
		return err //nolint:wrapcheck // as above
	}
	return nil
}

// add adds the file at the path full to the entries, with the name name. err
// is an error of the name that is known already.
func (n *namei) add(full, name string, level int, err error) *entry {
	e := entry{name: name, level: level, err: err}
	if e.err == nil {
		e.info, e.err = n.inv.Lstat(full)
	}
	if e.err == nil && e.info.Mode()&fs.ModeSymlink != 0 {
		e.link = true
		n.links++
		e.target, e.err = n.readLink(full)
	}
	if e.err == nil && n.o.mounts && e.info.IsDir() {
		e.mount, _ = mountpoint.IsMount(n.inv, full, e.info)
	}
	if e.err == nil && n.o.owners {
		e.user, e.group = n.owner(e.info)
	}
	n.stopped = n.stopped || e.err != nil
	n.entries = append(n.entries, e)
	return &n.entries[len(n.entries)-1]
}

// readLink returns the text of the symbolic link p.
func (n *namei) readLink(p string) (string, error) {
	fsys, name, err := n.inv.Resolve(p)
	if err != nil {
		return "", err //nolint:wrapcheck // the message names the file
	}
	s, err := fs.ReadLink(fsys, name)
	if err == nil && s == "" {
		return "", syscall.ENOENT
	}
	return s, err //nolint:wrapcheck // as above
}

// owner returns the names of the owner and the group of the file of info, or
// "?" on a system that does not give them.
func (n *namei) owner(info fs.FileInfo) (user, group string) {
	st, ok := vfs.StatOf(info)
	if !ok {
		n.userWidth, n.groupWidth = max(n.userWidth, 1), max(n.groupWidth, 1)
		return "?", "?"
	}
	db := n.inv.Host.Users
	if user, ok = n.users[st.UID]; !ok {
		user = strconv.Itoa(st.UID)
		if db != nil {
			if u, err := db.LookupUser("", st.UID, true); err == nil {
				user = u.Name
			}
		}
		n.users[st.UID] = user
		n.userWidth = max(n.userWidth, columns(user))
	}
	if group, ok = n.groups[st.GID]; !ok {
		group = strconv.Itoa(st.GID)
		if db != nil {
			if g, err := db.LookupGroup("", st.GID, true); err == nil {
				group = g.Name
			}
		}
		n.groups[st.GID] = group
		n.groupWidth = max(n.groupWidth, columns(group))
	}
	return user, group
}

// columns returns the number of columns of the name s.
func columns(s string) int {
	w := 0
	for _, r := range s {
		w += max(width.Rune(r), 0)
	}
	return w
}

// print writes the entries of the path p.
func (n *namei) print(p string) {
	show := func(s string) string { return quotestyle.Terminal(n.inv, 1, s) }
	n.out.WriteString("f: " + show(p) + "\n")
	for i := range n.entries {
		e := &n.entries[i]
		indent := strings.Repeat(" ", 2*e.level)
		if e.err != nil {
			w := 1 + n.fieldWidth() + 1
			if !n.o.vertical {
				w++
			}
			n.out.WriteString(indent + strings.Repeat(" ", w) + show(e.name) + " - " + errorText(e.err) + "\n")
			continue
		}
		if !n.o.vertical {
			n.out.WriteString(indent + " ")
		}
		kind := kindOf(e)
		if n.o.modes {
			kind += mode.String(mode.FromFileMode(e.info.Mode()))
		}
		n.out.WriteString(kind + " ")
		if n.o.owners {
			n.out.WriteString(pad(e.user, n.userWidth) + " " + pad(e.group, n.groupWidth) + " ")
		}
		if n.o.vertical {
			n.out.WriteString(indent)
		}
		n.out.WriteString(show(e.name))
		if e.link {
			n.out.WriteString(" -> " + show(e.target))
		}
		n.out.WriteByte('\n')
	}
}

// fieldWidth returns the columns of the fields before a name.
func (n *namei) fieldWidth() int {
	w := 1
	if n.o.modes {
		w = 10
	}
	if n.o.owners {
		w += n.userWidth + n.groupWidth + 2
	}
	return w
}

// pad returns s with spaces up to w columns.
func pad(s string, w int) string {
	return s + strings.Repeat(" ", max(w-columns(s), 0))
}

// errorText returns the text of the error err of a name.
func errorText(err error) string {
	return applet.ErrorText(applet.Unwrap(err))
}

// kindOf returns the letter of the kind of the file e.
func kindOf(e *entry) string {
	switch t := e.info.Mode(); {
	case e.mount:
		return "D"
	case t.IsDir():
		return "d"
	case t&fs.ModeSymlink != 0:
		return "l"
	case t&fs.ModeCharDevice != 0:
		return "c"
	case t&fs.ModeDevice != 0:
		return "b"
	case t&fs.ModeSocket != 0:
		return "s"
	case t&fs.ModeNamedPipe != 0:
		return "p"
	case t.IsRegular():
		return "-"
	}
	return "?"
}
