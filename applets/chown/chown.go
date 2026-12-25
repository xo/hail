// Package chown holds the applets chown and chgrp, which follow chown and
// chgrp of GNU coreutils (D47, D51). Names of users and groups come from
// inv.Host.Users. With -R they walk the tree with directories that are
// open, and never follow a symbolic link that GNU does not follow (D56).
package chown

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/walk"
	"github.com/xo/hail/vfs"
	"github.com/xo/ox"
)

// Chown is the applet chown.
var Chown = &applet.Command{Name: "chown", Run: runChown}

// Chgrp is the applet chgrp.
var Chgrp = &applet.Command{Name: "chgrp", Run: runChgrp}

// Owner is an owner and a group that chown sets or matches. An ID of -1 is
// not given.
type Owner struct {
	UID, GID int
	// User and Group are the texts of the IDs for a message: the name
	// that the spec gave, or the number.
	User, Group string
}

// ErrInvalidUser, ErrInvalidGroup and ErrInvalidSpec are the errors of
// [ParseOwner].
var (
	ErrInvalidUser  = errors.New("invalid user")
	ErrInvalidGroup = errors.New("invalid group")
	ErrInvalidSpec  = errors.New("invalid spec")
)

// maxID is the largest ID that chown takes. GNU refuses 2^32-1, which is
// the value -1 of chown(2).
const maxID = 1<<32 - 2

// ParseOwner reads the spec OWNER[:[GROUP]] of chown, as GNU chown reads
// it: names or numbers, a name first, "+N" only as a number, ":" alone or
// "" for neither, and "OWNER:" for the login group of OWNER. A "." in place
// of ":" is taken when the whole spec is not a user name, and warn is
// true then.
func ParseOwner(users applet.Users, spec string) (o Owner, warn bool, err error) {
	o = Owner{UID: -1, GID: -1}
	user, group, colon := strings.Cut(spec, ":")
	if !colon {
		if u, g, dot := strings.Cut(spec, "."); dot && users != nil {
			if _, lerr := users.LookupUser(spec, 0, false); lerr != nil {
				user, group, colon, warn = u, g, true, true
			}
		}
	}
	if user != "" {
		u, err := lookupUser(users, user)
		switch {
		case err != nil && colon && group == "" && !warn:
			return o, false, ErrInvalidSpec
		case err != nil:
			return o, false, ErrInvalidUser
		}
		o.UID, o.User = u.UID, user
		if n, ok := number(user); ok && n == u.UID {
			o.User = idText(n)
		}
		if colon && group == "" {
			if u.GID == -1 {
				return o, false, ErrInvalidSpec
			}
			o.GID = u.GID
			o.Group = idText(u.GID)
			if users != nil {
				if g, err := users.LookupGroup("", u.GID, true); err == nil {
					o.Group = g.Name
				}
			}
		}
	}
	if group != "" {
		gid, name, err := lookupGroup(users, group)
		if err != nil {
			return o, false, ErrInvalidGroup
		}
		o.GID, o.Group = gid, name
	}
	return o, warn, nil
}

// number reads s as an ID: digits, after an optional "+".
func number(s string) (int, bool) {
	t := strings.TrimPrefix(s, "+")
	if t == "" || strings.Trim(t, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseUint(t, 10, 64)
	if err != nil || n > maxID {
		return 0, false
	}
	return int(n), true
}

// lookupUser finds the user s: a name, or a number.
func lookupUser(users applet.Users, s string) (applet.User, error) {
	if !strings.HasPrefix(s, "+") && users != nil {
		if u, err := users.LookupUser(s, 0, false); err == nil {
			return u, nil
		}
	}
	n, ok := number(s)
	if !ok {
		return applet.User{}, ErrInvalidUser
	}
	if users != nil {
		if u, err := users.LookupUser("", n, true); err == nil {
			return u, nil
		}
	}
	return applet.User{UID: n, GID: -1}, nil
}

// idText returns the ID id in decimal. An ID is 32 bits without a sign,
// and a system of 32 bits holds an ID from 2^31 up in an int as a negative
// number.
func idText(id int) string {
	return strconv.FormatUint(uint64(uint32(id)), 10)
}

// lookupGroup finds the group s, and returns its ID and its text for a
// message.
func lookupGroup(users applet.Users, s string) (int, string, error) {
	if !strings.HasPrefix(s, "+") && users != nil {
		if g, err := users.LookupGroup(s, 0, false); err == nil {
			return g.GID, s, nil
		}
	}
	n, ok := number(s)
	if !ok {
		return 0, "", ErrInvalidGroup
	}
	return n, idText(n), nil
}

// verbosity says which changes chown reports.
type verbosity int

// The kinds of verbosity.
const (
	quietly verbosity = iota
	changes
	verbose
)

// changer changes the owners for one run of chown or chgrp.
type changer struct {
	// preserve refuses to go into the root directory with -R.
	preserve bool
	inv      *applet.Invocation
	out      *bufio.Writer
	to       Owner
	from     Owner
	report   verbosity
	silent   bool
	// deref is -1 by default, 0 with -h and 1 with --dereference.
	deref int
	// noDeref is true when a symbolic link is changed itself.
	noDeref bool
	// chgrp is true for chgrp, which names only the group.
	chgrp bool
}

// options holds the flags that chown and chgrp share.
type options struct {
	c         *changer
	from      string
	ref       string
	recursive bool
	preserve  bool
	follow    walk.Follow
}

// flags returns the flags of chown and chgrp.
func (o *options) flags() *ox.FlagSet {
	c := o.c
	report := func(v verbosity) func(*ox.Context) {
		return func(*ox.Context) { c.report = v }
	}
	setFollow := func(f walk.Follow) func(*ox.Context) {
		return func(*ox.Context) { o.follow = f }
	}
	return ox.Flags().
		Hook("changes", "like --verbose, but report only a change", report(changes), ox.Short("c")).
		Bool("silent", "print fewer messages", ox.Short("f"), ox.Aliases("quiet"), ox.Bind(&c.silent)).
		Hook("verbose", "report each file", report(verbose), ox.Short("v")).
		Hook("dereference", "change the file that a symbolic link names (the default)", func(*ox.Context) { c.deref = 1 }).
		Hook("no-dereference", "change a symbolic link itself, and not the file that it names", func(*ox.Context) { c.deref = 0 }, ox.Short("h")).
		String("from", "change only a file whose owner and group match CURRENT_OWNER:CURRENT_GROUP", ox.Spec("CURRENT_OWNER:CURRENT_GROUP"), ox.Bind(&o.from)).
		Hook("no-preserve-root", "treat / as any other directory (the default)", func(*ox.Context) { o.preserve = false }).
		Hook("preserve-root", "refuse to work on / with -R", func(*ox.Context) { o.preserve = true }).
		String("reference", "take the owner and the group of RFILE", ox.Spec("RFILE"), ox.Bind(&o.ref)).
		Bool("recursive", "change the files under each directory too", ox.Short("R"), ox.Bind(&o.recursive)).
		Hook("H", "with -R, follow a symbolic link to a directory on the command line", setFollow(walk.CommandLine), ox.Short("H"), ox.ShortOnly()).
		Hook("L", "with -R, follow each symbolic link to a directory", setFollow(walk.Logical), ox.Short("L"), ox.ShortOnly()).
		Hook("P", "with -R, follow no symbolic link (the default)", setFollow(walk.Physical), ox.Short("P"), ox.ShortOnly())
}

// newChanger returns a changer for inv.
func newChanger(inv *applet.Invocation, chgrp bool) *changer {
	none := Owner{UID: -1, GID: -1}
	return &changer{inv: inv, to: none, from: none, deref: -1, chgrp: chgrp}
}

// runChown runs chown.
func runChown(ctx context.Context, inv *applet.Invocation) applet.Result {
	c := newChanger(inv, false)
	o := &options{c: c}
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "change the owner and the group of each FILE",
		Operands: "[OWNER][:[GROUP]] FILE...",
		Flags:    o.flags(),
	})
	if !ok {
		return res
	}
	if !c.parseFrom(o.from) {
		return applet.Exit(1)
	}
	if o.ref == "" {
		if len(ops) == 0 {
			return inv.Usage(1, "missing operand")
		}
		spec := ops[0]
		ops = ops[1:]
		if len(ops) == 0 {
			return inv.Usage(1, "missing operand after %s", inv.Quote(spec))
		}
		to, warn, err := ParseOwner(inv.Host.Users, spec)
		if err != nil {
			inv.Errorf("%s: %s", err, inv.Quote(spec))
			return applet.Exit(1)
		}
		if warn {
			inv.Errorf("warning: '.' should be ':': %s", inv.Quote(spec))
		}
		c.to = to
	}
	return c.run(ctx, o, ops)
}

// runChgrp runs chgrp.
func runChgrp(ctx context.Context, inv *applet.Invocation) applet.Result {
	c := newChanger(inv, true)
	o := &options{c: c}
	ops, res, ok := inv.Parse(applet.Spec{
		Usage:    "change the group of each FILE to GROUP",
		Operands: "GROUP FILE...",
		Flags:    o.flags(),
	})
	if !ok {
		return res
	}
	if !c.parseFrom(o.from) {
		return applet.Exit(1)
	}
	if o.ref == "" {
		if len(ops) == 0 {
			return inv.Usage(1, "missing operand")
		}
		spec := ops[0]
		ops = ops[1:]
		if len(ops) == 0 {
			return inv.Usage(1, "missing operand after %s", inv.Quote(spec))
		}
		if spec != "" {
			gid, name, err := lookupGroup(inv.Host.Users, spec)
			if err != nil {
				inv.Errorf("invalid group: %s", inv.Quote(spec))
				return applet.Exit(1)
			}
			c.to.GID, c.to.Group = gid, name
		}
	}
	return c.run(ctx, o, ops)
}

// parseFrom reads the spec of --from. It reports whether it passed.
func (c *changer) parseFrom(spec string) bool {
	if spec == "" {
		return true
	}
	f, _, err := ParseOwner(c.inv.Host.Users, spec)
	if err != nil {
		c.inv.Errorf("%s: %s", err, c.inv.Quote(spec))
		return false
	}
	c.from = f
	return true
}

// run changes the files ops, after --reference.
func (c *changer) run(ctx context.Context, o *options, ops []string) applet.Result {
	inv := c.inv
	if o.recursive && o.follow == walk.Physical {
		if c.deref == 1 {
			inv.Errorf("-R --dereference requires either -H or -L")
			return applet.Exit(1)
		}
		c.deref = 0
	}
	c.noDeref = c.deref == 0
	if o.ref != "" {
		if len(ops) == 0 {
			return inv.Usage(1, "missing operand")
		}
		info, err := inv.Stat(o.ref)
		st, ok := vfs.StatOf(info)
		if err == nil && !ok {
			err = errors.ErrUnsupported
		}
		if err != nil {
			inv.Errorf("failed to get attributes of %s: %s", inv.QuoteAlways(o.ref), applet.ErrorText(err))
			return applet.Exit(1)
		}
		c.to.GID, c.to.Group = st.GID, c.groupName(st.GID)
		if !c.chgrp {
			c.to.UID, c.to.User = st.UID, c.userName(st.UID)
		}
	}
	c.out = bufio.NewWriter(inv.Stdout)
	status := 0
	for _, p := range ops {
		if ctx.Err() != nil {
			break
		}
		if o.recursive && o.preserve {
			if inv.IsRoot(p) {
				walk.RefuseRoot(inv, p)
				status = 1
				continue
			}
		}
		c.preserve = o.recursive && o.preserve
		if !c.file(ctx, p, o.recursive, o.follow) {
			status = 1
		}
	}
	if err := c.out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(status)
}

// file changes the file p, and the files under it with recursive. A
// directory changes after its entries, as GNU chown -R does.
func (c *changer) file(ctx context.Context, p string, recursive bool, follow walk.Follow) bool {
	if !recursive {
		follow = walk.Logical
		if c.noDeref {
			follow = walk.Physical
		}
	}
	ok := true
	err := walk.Walk(ctx, c.inv, p, walk.Options{Follow: follow, Post: recursive}, func(e *walk.Entry) error {
		switch {
		case c.preserve && !e.Post && e.Err == nil && walk.Root(c.inv, e.Path, e.Info):
			// A symbolic link can lead to the root directory.
			ok = false
			return walk.SkipDir
		case !recursive:
			if !c.entry(e) {
				ok = false
			}
			return walk.SkipDir
		case e.Post:
			if follow == walk.Logical && errors.Is(e.Err, walk.ErrLoop) {
				// -L goes past a loop without a word, as GNU does.
				e.Err = nil
			}
			if e.Err != nil {
				c.fail("cannot read directory %s", e.Path, e.Err)
				ok = false
				e.Err = nil
			}
			if !c.entry(e) {
				ok = false
			}
		case e.Err != nil || !e.Info.IsDir():
			if !c.entry(e) {
				ok = false
			}
		}
		return nil
	})
	return ok && (err == nil || errors.Is(err, walk.SkipDir))
}

// fail writes the message format about the file p and the error err,
// unless -f is given.
func (c *changer) fail(format, p string, err error) {
	if !c.silent {
		c.inv.Errorf(format+": %s", c.inv.QuoteAlways(p), applet.ErrorText(err))
	}
}

// userName returns the name of the user uid, or its number.
func (c *changer) userName(uid int) string {
	if c.inv.Host.Users != nil {
		if u, err := c.inv.Host.Users.LookupUser("", uid, true); err == nil {
			return u.Name
		}
	}
	return idText(uid)
}

// groupName returns the name of the group gid, or its number.
func (c *changer) groupName(gid int) string {
	if c.inv.Host.Users != nil {
		if g, err := c.inv.Host.Users.LookupGroup("", gid, true); err == nil {
			return g.Name
		}
	}
	return idText(gid)
}

// groupOnly reports whether the change names a group and no owner, so that
// the messages name only the group.
func (c *changer) groupOnly() bool {
	return c.to.UID == -1 && c.to.GID != -1
}

// what returns the name of what the change changes, for a message.
func (c *changer) what() string {
	if c.groupOnly() {
		return "group"
	}
	return "ownership"
}

// old returns the current owner of a file for a message: the group when
// the change names only a group, the owner and the group when the change names a group, and the
// owner otherwise.
func (c *changer) old(st *vfs.FileStat) string {
	switch {
	case c.groupOnly():
		return c.groupName(st.GID)
	case c.to.GID != -1:
		return c.userName(st.UID) + ":" + c.groupName(st.GID)
	}
	return c.userName(st.UID)
}

// target returns the new owner for a message, as the spec gave it.
func (c *changer) target() string {
	if c.groupOnly() {
		return c.to.Group
	}
	s := c.to.User
	if c.to.GID != -1 {
		s += ":" + c.to.Group
	}
	return s
}

// failed writes the line of -v for the file p, whose owner chown could not
// read.
func (c *changer) failed(p string) {
	if c.report != verbose {
		return
	}
	if t := c.target(); t != "" {
		c.line("failed to change "+c.what()+" of %s to %s\n", p, t)
		return
	}
	c.line("failed to change ownership of %s\n", p)
}

// entry changes the owner of the file of e. It reports whether it passed.
func (c *changer) entry(e *walk.Entry) bool {
	if e.Err != nil {
		c.fail("cannot access %s", e.Path, e.Err)
		c.failed(e.Path)
		return false
	}
	info := e.Info
	link := info.Mode()&fs.ModeSymlink != 0
	byPath := false
	if e.Parent != nil && !c.noDeref {
		// A link in the tree that the walk followed, or that -H leaves,
		// changes the file that it names, by its path.
		if li, err := e.Parent.Lstat(e.Name); err == nil && li.Mode()&fs.ModeSymlink != 0 {
			byPath = true
			t, err := c.inv.Stat(e.Path)
			if err != nil {
				c.fail("cannot dereference %s", e.Path, err)
				c.failed(e.Path)
				return false
			}
			info = t
		}
	} else if e.Parent == nil && link && !c.noDeref {
		_, err := c.inv.Stat(e.Path)
		c.fail("cannot dereference %s", e.Path, err)
		c.failed(e.Path)
		return false
	}
	st, ok := vfs.StatOf(info)
	switch {
	case !ok && c.to.UID == -1 && c.to.GID == -1 && c.from.UID == -1 && c.from.GID == -1:
		// An empty owner changes nothing, so it needs no owner to read,
		// as on Windows.
		if c.report == verbose {
			c.line("ownership of %s retained\n", e.Path)
		}
		return true
	case !ok:
		c.fail("cannot access %s", e.Path, errors.ErrUnsupported)
		return false
	}
	if c.from.UID != -1 && st.UID != c.from.UID || c.from.GID != -1 && st.GID != c.from.GID {
		if c.report == verbose {
			c.line("ownership of %s retained as %s\n", e.Path, c.old(st))
		}
		return true
	}
	uid, gid := c.to.UID, c.to.GID
	changed := uid != -1 && uid != st.UID || gid != -1 && gid != st.GID
	var err error
	if uid != -1 || gid != -1 {
		switch {
		case byPath:
			fsys, name, rerr := c.inv.Resolve(e.Path)
			if err = rerr; err == nil {
				err = vfs.Chown(fsys, name, uid, gid)
			}
		case e.Parent != nil:
			err = e.Parent.Lchown(e.Name, uid, gid)
		case c.noDeref:
			err = vfs.Lchown(e.FS, e.FSName, uid, gid)
		default:
			err = vfs.Chown(e.FS, e.FSName, uid, gid)
		}
	}
	what := c.what()
	switch {
	case err != nil:
		doing := "ownership"
		if uid == -1 {
			doing = "group"
		}
		c.fail("changing "+doing+" of %s", e.Path, err)
		if c.report == verbose {
			c.line("failed to change "+what+" of %s from %s to %s\n", e.Path, c.old(st), c.target())
		}
		return false
	case changed && c.report != quietly:
		c.line("changed "+what+" of %s from %s to %s\n", e.Path, c.old(st), c.target())
	case !changed && c.report == verbose && uid == -1 && gid == -1:
		c.line("ownership of %s retained\n", e.Path)
	case !changed && c.report == verbose:
		c.line(what+" of %s retained as %s\n", e.Path, c.old(st))
	}
	return true
}

// line writes a line of -v or -c about the file p. The format names the
// kind of change and holds a %s for p after it, such as "changed group of
// %s".
func (c *changer) line(format, p string, args ...any) {
	fmt.Fprintf(c.out, format, append([]any{c.inv.QuoteAlways(p)}, args...)...)
	// A message on the standard error comes after the lines before it.
	_ = c.out.Flush()
}
