/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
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

package server

import (
	"strings"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/proto"
)

func (it *item) cmdSwitchClient(args *cmdlang.Args) result {
	s, c, tc := it.srv, it.client, it.targetClient
	readOnly := c != nil && c.flags&clientReadOnly != 0
	if readOnly && c != tc {
		return it.fail("%v", errReadOnly)
	}
	text, _ := args.Get('t')
	kind, flags := cmdlang.FindSession, cmdlang.FindPreferUnattached
	if strings.ContainsAny(text, ":.%") || text == "=" {
		kind, flags = cmdlang.FindPane, 0
	}
	t, ok := it.findTarget(text, kind, flags)
	if !ok {
		return resultError
	}
	ses, l, p := t.session, t.link, t.pane
	if readOnly && (l != ses.current || p != nil && p != p.window.active) {
		return it.fail("%v", errReadOnly)
	}
	if args.Has('r') {
		if tc.flags&clientReadOnly == 0 {
			tc.flags |= clientReadOnly | clientIgnoreSize
		} else {
			if c != nil && c.uid != s.uid {
				return it.fail("%v", errReadOnly)
			}
			tc.flags &^= clientReadOnly | clientIgnoreSize
		}
	}
	if name, ok := args.Get('T'); ok {
		if s.keyTable(name, false) == nil {
			return it.fail("table %s doesn't exist", name)
		}
		tc.setTable(name)
		return resultNormal
	}

	name, _ := args.Get('O')
	order := sortCriteria{order: parseSortOrder(name), reversed: args.Has('r')}
	if order.order == sortNone && args.Has('O') {
		return it.fail("invalid sort order")
	}
	what := ""
	switch {
	case args.Has('n'):
		what, ses = "next", tc.session.neighbor(1, order)
	case args.Has('p'):
		what, ses = "previous", tc.session.neighbor(-1, order)
	case args.Has('l'):
		what, ses = "last", tc.lastSession
		if ses != nil && !s.sessionAlive(ses) {
			ses = nil
		}
	case c == nil:
		return resultNormal
	case l != nil:
		if p != nil && p != l.window.active {
			l.window.goTo(p, args.Has('Z'), func(bool) {})
		}
		ses.selectLink(l)
		it.state.current = targetOfSession(ses, 0)
	}
	if ses == nil {
		return it.fail("can't find %s session", what)
	}
	if !args.Has('E') && tc.flags&clientReadOnly == 0 {
		ses.environ.Update(tc.environ, ses.options.Texts("update-environment"))
	}
	tc.setSession(ses)
	if it.state.flags&stateRepeat == 0 {
		tc.setTable("")
	}
	return resultNormal
}

func (it *item) cmdDetachClient(args *cmdlang.Args) result {
	c, tc := it.client, it.targetClient
	if c != nil && c.flags&clientReadOnly != 0 && (args.Has('s') || args.Has('a') || c != tc) {
		return it.fail("%v", errReadOnly)
	}
	how := proto.TypeDetach
	if args.Has('P') {
		how = proto.TypeDetachKill
	}
	command, hasCommand := args.Get('E')
	leave := func(c *client) {
		if hasCommand {
			c.exec(command)
		} else {
			c.detach(how)
		}
	}
	switch {
	case args.Has('s'):
		if ses := it.source.session; ses != nil {
			for _, o := range it.srv.clients {
				if o.session == ses {
					leave(o)
				}
			}
		}
	case args.Has('a'):
		for _, o := range it.srv.clients {
			if o.session != nil && o != tc {
				leave(o)
			}
		}
	default:
		leave(tc)
	}
	return resultNormal
}

func (it *item) cmdSuspendClient(*cmdlang.Args) result {
	if tc := it.targetClient; tc.tty.hasDevice() && !tc.tty.device.canSuspend() {
		return it.fail("cannot suspend a client on this system")
	}
	it.targetClient.suspend()
	return resultNormal
}

func (it *item) cmdLockServer(*cmdlang.Args) result {
	it.srv.lockAll()
	it.srv.recalculateSizes()
	return resultNormal
}

func (it *item) cmdLockSession(*cmdlang.Args) result {
	it.srv.lockSession(it.target.session)
	it.srv.recalculateSizes()
	return resultNormal
}

func (it *item) cmdLockClient(*cmdlang.Args) result {
	it.targetClient.lock()
	it.srv.recalculateSizes()
	return resultNormal
}
