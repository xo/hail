// Package id holds the applets id, groups, whoami and logname, which follow
// those of GNU coreutils (D47, D51). They read the IDs of the process and
// the databases of users and groups from the part Users of the host, which
// reads /etc/passwd and /etc/group and no module of NSS.
package id

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// The applets of this package.
var (
	Id      = &applet.Command{Name: "id", Run: runID}
	Groups  = &applet.Command{Name: "groups", Run: runGroups}
	Whoami  = &applet.Command{Name: "whoami", Run: runWhoami}
	Logname = &applet.Command{Name: "logname", Run: runLogname}
)

// who holds the IDs of a user or of the process.
type who struct {
	name             string
	ruid, euid       int
	rgid, egid       int
	groups           []int
	user, groupsUser bool
}

// users returns the part Users of the host of inv.
func users(inv *applet.Invocation) (applet.Users, error) {
	if inv.Host.Users == nil {
		return nil, errors.ErrUnsupported
	}
	return inv.Host.Users, nil
}

// process returns the IDs of the process, with the effective group first
// in the list of groups, as mgetgroups of gnulib gives them.
func process(u applet.Users) (*who, error) {
	ids, err := u.IDs()
	if err != nil {
		return nil, err
	}
	w := &who{ruid: ids.UID, euid: ids.EUID, rgid: ids.GID, egid: ids.EGID}
	w.groups = dedup(append([]int{ids.EGID}, ids.Groups...))
	return w, nil
}

// lookup returns the IDs of the user that the operand s names, by name or
// by number, with the groups of the database.
func lookup(u applet.Users, s string) (*who, error) {
	usr, err := u.LookupUser(s, 0, false)
	if err != nil {
		n, nerr := strconv.Atoi(s)
		if nerr != nil || n < 0 {
			return nil, err
		}
		if usr, err = u.LookupUser("", n, true); err != nil {
			return nil, err
		}
	}
	w := &who{name: usr.Name, ruid: usr.UID, euid: usr.UID, rgid: usr.GID, egid: usr.GID, user: true}
	w.groups = []int{usr.GID}
	if gl, ok := u.(applet.GroupLister); ok {
		gs, err := gl.UserGroups(usr.Name, usr.GID)
		if err != nil {
			return nil, err
		}
		for _, g := range gs {
			w.groups = append(w.groups, g.GID)
		}
	}
	w.groups = dedup(w.groups)
	return w, nil
}

// dedup drops each ID of list that came before.
func dedup(list []int) []int {
	var out []int
	seen := make(map[int]bool)
	for _, g := range list {
		if !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	return out
}

// namer looks up names and reports the IDs without one.
type namer struct {
	inv    *applet.Invocation
	u      applet.Users
	failed bool
}

// user returns the name of the user uid, or the number with an error.
func (n *namer) user(uid int) (string, bool) {
	usr, err := n.u.LookupUser("", uid, true)
	if err != nil {
		n.inv.Errorf("cannot find name for user ID %d", uid)
		n.failed = true
		return strconv.Itoa(uid), false
	}
	return usr.Name, true
}

// group returns the name of the group gid, or the number with an error.
func (n *namer) group(gid int) (string, bool) {
	grp, err := n.u.LookupGroup("", gid, true)
	if err != nil {
		n.inv.Errorf("cannot find name for group ID %d", gid)
		n.failed = true
		return strconv.Itoa(gid), false
	}
	return grp.Name, true
}

// quiet returns the name of the user or group id for the default format
// of id, or "" when it has none. It reports no error.
func (n *namer) quiet(id int, isGroup bool) string {
	if isGroup {
		if g, err := n.u.LookupGroup("", id, true); err == nil {
			return g.Name
		}
		return ""
	}
	if u, err := n.u.LookupUser("", id, true); err == nil {
		return u.Name
	}
	return ""
}

// runID runs id.
func runID(_ context.Context, inv *applet.Invocation) applet.Result {
	var ctxFlag, group, groups, name, real, user, zero bool
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "print the user and group IDs of each USER, or of the process",
		Operands: "[USER]...",
		Flags: ox.Flags().
			Hook("a", "ignored", func(*ox.Context) {}, ox.Short("a"), ox.ShortOnly()).
			Bool("context", "print only the security context of the process", ox.Short("Z"), ox.Bind(&ctxFlag)).
			Bool("group", "print only the effective group ID", ox.Short("g"), ox.Bind(&group)).
			Bool("groups", "print every group ID", ox.Short("G"), ox.Bind(&groups)).
			Bool("name", "print a name in place of a number, with -u, -g and -G", ox.Short("n"), ox.Bind(&name)).
			Bool("real", "print the real ID in place of the effective ID, with -u, -g and -G", ox.Short("r"), ox.Bind(&real)).
			Bool("user", "print only the effective user ID", ox.Short("u"), ox.Bind(&user)).
			Bool("zero", "end each entry with a NUL byte, not a space, outside the default format", ox.Short("z"), ox.Bind(&zero)),
	})
	if !ok {
		return res
	}
	if ctxFlag {
		inv.Errorf("--context (-Z) works only on an SELinux-enabled kernel")
		return applet.Exit(1)
	}
	only := 0
	for _, b := range []bool{user, group, groups} {
		if b {
			only++
		}
	}
	switch {
	case only > 1:
		inv.Errorf(`cannot print "only" of more than one choice`)
		return applet.Exit(1)
	case (name || real) && only == 0:
		inv.Errorf("printing only names or real IDs requires -u, -g, or -G")
		return applet.Exit(1)
	case zero && only == 0:
		inv.Errorf("option --zero not permitted in default format")
		return applet.Exit(1)
	}
	u, err := users(inv)
	if err != nil {
		inv.Errorf("%s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	out := bufio.NewWriter(inv.Stdout)
	n := &namer{inv: inv, u: u}
	delim, end := byte(' '), byte('\n')
	if zero {
		delim, end = 0, 0
	}
	status := 0
	targets := operands
	if len(targets) == 0 {
		targets = []string{""}
	}
	for _, t := range targets {
		var w *who
		switch {
		case len(operands) == 0:
			w, err = process(u)
		case t == "":
			err = applet.ErrNotFound
		default:
			w, err = lookup(u, t)
		}
		if err != nil {
			out.Flush()
			if errors.Is(err, applet.ErrNotFound) {
				inv.Errorf("%s: no such user", inv.Quote(t))
			} else {
				inv.Errorf("%s", applet.ErrorText(err))
			}
			status = 1
			continue
		}
		uid, gid := w.euid, w.egid
		if real {
			uid, gid = w.ruid, w.rgid
		}
		switch {
		case user:
			s := strconv.Itoa(uid)
			if name {
				out.Flush()
				s, _ = n.user(uid)
			}
			out.WriteString(s)
			out.WriteByte(end)
		case group:
			s := strconv.Itoa(gid)
			if name {
				out.Flush()
				s, _ = n.group(gid)
			}
			out.WriteString(s)
			out.WriteByte(end)
		case groups:
			for i, g := range groupList(w) {
				if i > 0 && !zero {
					out.WriteByte(delim)
				}
				s := strconv.Itoa(g)
				if name {
					out.Flush()
					s, _ = n.group(g)
				}
				out.WriteString(s)
				if zero {
					out.WriteByte(0)
				}
			}
			if !zero {
				out.WriteByte('\n')
			} else if len(operands) > 1 {
				out.WriteByte(0)
			}
		default:
			out.WriteString(n.full(w))
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if n.failed {
		status = 1
	}
	return applet.Exit(status)
}

// groupList returns the groups of w as id -G prints them: the real group,
// the effective group when it differs, and then the others.
func groupList(w *who) []int {
	list := []int{w.rgid}
	if w.egid != w.rgid {
		list = append(list, w.egid)
	}
	for _, g := range w.groups {
		if g != w.rgid && g != w.egid {
			list = append(list, g)
		}
	}
	return list
}

// full returns the default format of id for w.
func (n *namer) full(w *who) string {
	id := func(label string, v int, isGroup bool) string {
		s := fmt.Sprintf("%s=%d", label, v)
		if nm := n.quiet(v, isGroup); nm != "" {
			s += "(" + nm + ")"
		}
		return s
	}
	s := id("uid", w.ruid, false) + " " + id("gid", w.rgid, true)
	if w.euid != w.ruid {
		s += " " + id("euid", w.euid, false)
	}
	if w.egid != w.rgid {
		s += " " + id("egid", w.egid, true)
	}
	s += " groups="
	for i, g := range groupList(w) {
		if i > 0 {
			s += ","
		}
		s += id("", g, true)[1:]
	}
	return s + "\n"
}

// runGroups runs groups.
func runGroups(_ context.Context, inv *applet.Invocation) applet.Result {
	operands, res, ok := inv.Parse(applet.Spec{
		Usage:    "print the groups of each USERNAME, or of the process",
		Operands: "[USERNAME]...",
	})
	if !ok {
		return res
	}
	u, err := users(inv)
	if err != nil {
		inv.Errorf("%s", applet.ErrorText(err))
		return applet.Exit(1)
	}
	out := bufio.NewWriter(inv.Stdout)
	n := &namer{inv: inv, u: u}
	status := 0
	targets := operands
	if len(targets) == 0 {
		targets = []string{""}
	}
	for _, t := range targets {
		var w *who
		switch {
		case len(operands) == 0:
			w, err = process(u)
		case t == "":
			err = applet.ErrNotFound
		default:
			w, err = lookup(u, t)
		}
		if err != nil {
			out.Flush()
			if errors.Is(err, applet.ErrNotFound) {
				inv.Errorf("%s: no such user", inv.Quote(t))
			} else {
				inv.Errorf("%s", applet.ErrorText(err))
			}
			status = 1
			continue
		}
		if t != "" {
			out.WriteString(t + " : ")
		}
		for i, g := range groupList(w) {
			if i > 0 {
				out.WriteByte(' ')
			}
			out.Flush()
			s, _ := n.group(g)
			out.WriteString(s)
		}
		out.WriteByte('\n')
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	if n.failed {
		status = 1
	}
	return applet.Exit(status)
}

// runWhoami runs whoami.
func runWhoami(_ context.Context, inv *applet.Invocation) applet.Result {
	operands, res, ok := inv.Parse(applet.Spec{
		Usage: "print the name of the effective user",
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		return inv.Usage(1, "extra operand %s", inv.Quote(operands[0]))
	}
	u, err := users(inv)
	if err == nil {
		var ids applet.IDs
		if ids, err = u.IDs(); err == nil {
			var usr applet.User
			if usr, err = u.LookupUser("", ids.EUID, true); err != nil {
				inv.Errorf("cannot find name for user ID %d", ids.EUID)
				return applet.Exit(1)
			}
			return line(inv, usr.Name)
		}
	}
	inv.Errorf("%s", applet.ErrorText(err))
	return applet.Exit(1)
}

// runLogname runs logname.
func runLogname(_ context.Context, inv *applet.Invocation) applet.Result {
	operands, res, ok := inv.Parse(applet.Spec{
		Usage: "print the name of the user who logged in",
	})
	if !ok {
		return res
	}
	if len(operands) > 0 {
		return inv.Usage(1, "extra operand %s", inv.Quote(operands[0]))
	}
	if ln, ok := inv.Host.Users.(applet.LoginNamer); ok {
		if name, err := ln.LoginName(); err == nil {
			return line(inv, name)
		}
	}
	inv.Errorf("no login name")
	return applet.Exit(1)
}

// line writes s and a newline.
func line(inv *applet.Invocation, s string) applet.Result {
	if _, err := fmt.Fprintln(inv.Stdout, s); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}
