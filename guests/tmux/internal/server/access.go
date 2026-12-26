/*
 * Copyright (c) 2021 Holland Schutte, Jayson Morberg
 * Copyright (c) 2021 Dallas Lyons <dallasdlyons@gmail.com>
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF MIND, USE, DATA OR PROFITS, WHETHER
 * IN AN ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING
 * OUT OF OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

// This file translates server-acl.c and cmd-server-access.c of tmux (D107).

package server

import (
	"cmp"
	"os/user"
	"slices"
	"strconv"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
)

// accessID is a user or a group.
type accessID struct {
	group bool
	id    int
}

// access says what a user or a group can do. The one who runs the server, and
// root, can always do all.
type access struct {
	accessID
	name     string
	readOnly bool
}

// accessList has the users first, and each kind in the order of the number.
type accessList []*access

func (l accessList) search(id accessID) (int, bool) {
	return slices.BinarySearchFunc(l, id, func(a *access, id accessID) int {
		switch {
		case a.group == id.group:
			return cmp.Compare(a.id, id.id)
		case a.group:
			return 1
		}
		return -1
	})
}

func (l accessList) find(id accessID) *access {
	if i, ok := l.search(id); ok {
		return l[i]
	}
	return nil
}

// allow adds a user or a group, and returns the entry.
func (l *accessList) allow(id accessID, name string) *access {
	i, ok := l.search(id)
	if !ok {
		*l = slices.Insert(*l, i, &access{accessID: id, name: name})
	}
	return (*l)[i]
}

func (l *accessList) deny(id accessID) {
	if i, ok := l.search(id); ok {
		*l = slices.Delete(*l, i, i+1)
	}
}

// startAccess lets root and the user of the server in.
func (s *server) startAccess() {
	s.access.allow(accessID{id: 0}, "root")
	name := "unknown"
	if u, err := user.LookupId(strconv.Itoa(s.uid)); err == nil {
		name = u.Username
	} else if u, err := user.Current(); err == nil {
		name = u.Username
	}
	s.access.allow(accessID{id: s.uid}, name)
}

// accessOf returns the entry for a client, or nil when it has no access. The
// entry of a user comes before the one of its group.
func (c *client) accessOf() *access {
	l := c.srv.access
	if c.uid == -1 {
		return nil
	}
	if a := l.find(accessID{id: c.uid}); a != nil {
		return a
	}
	if c.gid == -1 {
		return nil
	}
	return l.find(accessID{group: true, id: c.gid})
}

const accessDenied = "access not allowed"

// checkAccess is for a new client.
func (c *client) checkAccess() {
	switch a := c.accessOf(); {
	case a == nil:
		c.exitMessage, c.exitStatus = accessDenied, 1
		c.flags |= clientExit
	case a.readOnly:
		c.flags |= clientReadOnly
	}
}

// accessChanged gives each client the rights that it has now.
func (s *server) accessChanged() {
	for _, c := range s.clients {
		switch a := c.accessOf(); {
		case a == nil:
			if c.flags&clientExit == 0 {
				c.exitMessage = accessDenied
				c.flags |= clientExit
			}
		case a.readOnly:
			c.flags |= clientReadOnly
		default:
			c.flags &^= clientReadOnly
		}
	}
}

func (it *item) printAccess() {
	for _, a := range it.srv.access {
		kind, rights := 'U', 'W'
		if a.group {
			kind = 'G'
		} else if a.id == 0 {
			continue
		}
		if a.readOnly {
			rights = 'R'
		}
		it.printf("%s (%c,%c)", a.name, kind, rights)
	}
}

func (it *item) cmdServerAccess(args *cmdlang.Args) result {
	s := it.srv
	if args.Has('l') {
		it.printAccess()
		return resultNormal
	}
	text, ok := args.Text(0)
	if !ok {
		return it.fail("missing user or group argument")
	}
	text = it.expandFor(text, it.targetClient, nil, nil, nil)
	kind, id, name := "user", accessID{group: args.Has('g')}, ""
	if id.group {
		kind = "group"
		if g, err := user.LookupGroup(text); err == nil {
			id.id, ok = accountNumber(g.Gid)
			name = g.Name
		} else {
			ok = false
		}
	} else if u, err := user.Lookup(text); err == nil {
		id.id, ok = accountNumber(u.Uid)
		name = u.Username
	} else {
		ok = false
	}
	switch {
	case !ok:
		return it.fail("unknown %s: %s", kind, text)
	case !id.group && (id.id == 0 || id.id == s.uid):
		return it.fail("%s owns the server, can't change access", name)
	case args.Has('a') && args.Has('d'):
		return it.fail("-a and -d cannot be used together")
	case args.Has('w') && args.Has('r'):
		return it.fail("-r and -w cannot be used together")
	}
	known := s.access.find(id) != nil
	switch {
	case args.Has('d'):
		if !known {
			return it.fail("%s %s not found", kind, name)
		}
		s.access.deny(id)
		s.accessChanged()
		return resultNormal
	case args.Has('a') && known:
		return it.fail("%s %s is already added", kind, name)
	}
	if args.Has('a') || args.Has('r') || args.Has('w') {
		a := s.access.allow(id, name)
		if args.Has('r') || args.Has('w') {
			a.readOnly = args.Has('r')
			s.accessChanged()
		}
	}
	return resultNormal
}
