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
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/char"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/json"
	"github.com/xo/hail/guests/tmux/internal/proto"
	"github.com/xo/hail/guests/tmux/internal/term"
)

// expandName expands a name that the user gave, and cleans it.
func (it *item) expandName(text, what string) (string, error) {
	text = it.expandFor(text, it.client, nil, nil, nil)
	if !char.Valid(text) {
		return "", fmt.Errorf("invalid %s name: %s", what, text)
	}
	name, _ := cleanName(text, cleanFlags{noSlash: true})
	return name, nil
}

// fail prints an error and ends the command.
func (it *item) fail(format string, args ...any) result {
	it.errorf(format, args...)
	return resultError
}

func (it *item) cmdHasSession(*cmdlang.Args) result {
	return resultNormal // the target exists
}

func (it *item) cmdStartServer(*cmdlang.Args) result { return resultNormal }

func (it *item) cmdKillServer(*cmdlang.Args) result {
	s := it.srv
	s.after(0, s.shutDown)
	return resultNormal
}

func (it *item) cmdNewSession(args *cmdlang.Args) result {
	s, c := it.srv, it.client
	_, hasName := args.Get('n')
	if args.Has('t') && (args.Len() != 0 || hasName) {
		return it.fail("command or window name given with target")
	}
	var windowName, name string
	var err error
	if text, ok := args.Get('n'); ok {
		if windowName, err = it.expandName(text, "window"); err != nil {
			return it.fail("%v", err)
		}
	}
	_, named := args.Get('s')
	if text, ok := args.Get('s'); ok {
		if name, err = it.expandName(text, "session"); err != nil {
			return it.fail("%v", err)
		}
	}
	if args.Has('A') {
		ses := it.target.session
		if named {
			ses = s.findSession(name)
		}
		if ses != nil {
			a := attach{target: "$" + strconv.FormatUint(uint64(ses.id), 10), hasTarget: true, detach: args.Has('D'), kill: args.Has('X'), keepEnviron: args.Has('E')}
			a.cwd, a.hasCwd = args.Get('c')
			a.flags, a.hasFlags = args.Get('f')
			return it.attachSession(a)
		}
	}
	if named && s.findSession(name) != nil {
		return it.fail("duplicate session: %s", name)
	}

	// The session can be a part of a group.
	groupName, grouped := args.Get('t')
	with := it.target.session
	var group *sessionGroup
	prefix := ""
	if grouped {
		if with == nil {
			group = s.findGroup(groupName)
		} else {
			group = with.group()
		}
		switch {
		case group != nil:
			prefix = group.name
		case with != nil:
			prefix = with.name
		case !char.Valid(groupName):
			return it.fail("invalid session group name: %s", groupName)
		default:
			prefix, _ = cleanName(groupName, cleanFlags{noSlash: true})
		}
	} else {
		with = nil
	}

	detached := args.Has('d') || c == nil
	attachedAlready := c != nil && c.session != nil
	control := c != nil && c.flags&clientControl != 0
	cwd := s.cwdOf(c, nil)
	if text, ok := args.Get('c'); ok {
		cwd = it.expandFor(text, c, nil, nil, nil)
	}
	var modes *term.Modes
	if !detached && !attachedAlready {
		if c.tty.hasDevice() && !control {
			if c.isNested() {
				return it.fail("sessions should be nested with care, unset $TMUX to force")
			}
			if modes, err = c.tty.device.original(); err != nil {
				return it.fail("open terminal failed: %v", err)
			}
		}
		if err := c.open(); err != nil {
			return it.fail("open terminal failed: %v", err)
		}
	}

	size, given, err := it.newSessionSize(args, detached || control)
	if err != nil {
		return it.fail("%v", err)
	}
	o := s.sessionOptions.NewChild()
	if given != "" {
		o.SetText("default-size", given, false)
	}
	env := &environ.Env{}
	if c != nil && !args.Has('E') {
		env.Update(c.environ, s.sessionOptions.Texts("update-environment"))
	}
	for _, v := range args.FlagValues('e') {
		env.Put(v.Text, 0)
	}
	_ = size // the window asks for its own size
	ses := s.newSession(sessionConfig{name: name, named: named, prefix: prefix, cwd: cwd, environ: env, options: o, modes: modes})

	if group == nil && with == nil {
		sp := &spawn{item: it, session: ses, name: windowName, hasName: hasName, args: args.Vector(), index: -1}
		if !detached {
			sp.client = c
		}
		sp.cwd, sp.hasCwd = args.Get('c')
		if _, err := sp.window(); err != nil {
			ses.destroy(false)
			return it.fail("create window failed: %v", err)
		}
	}
	if grouped {
		switch {
		case group == nil && with == nil:
			group = s.newGroup(groupName)
		case group == nil:
			text := with.name
			for i := 1; s.findGroup(text) != nil; i++ {
				text = with.name + "-" + strconv.Itoa(i)
			}
			group = s.newGroup(text)
			s.addToGroup(group, with)
		}
		s.addToGroup(group, ses)
	}
	s.fireSession("session-created", ses)

	if !detached {
		if text, ok := args.Get('f'); ok {
			c.setFlags(text)
		}
		if !attachedAlready {
			if !control {
				c.send(proto.TypeReady, nil)
			}
		} else if c.session != nil {
			c.lastSession = c.session
		}
		c.setSession(ses)
		if it.state.flags&stateRepeat == 0 {
			c.setTable("")
		}
	}
	if args.Has('P') {
		format, ok := args.Get('F')
		if !ok {
			format = "#{session_name}:"
		}
		it.printf("%s", it.expandFor(format, c, ses, ses.current, nil))
	}
	if !detached {
		c.flags |= clientAttached
	}
	t := targetOfSession(ses, 0)
	if !args.Has('d') {
		it.state.current = t
	}
	it.fireHook(&t, "after-new-session")
	if s.configured.done {
		s.showCauses(ses)
	}
	return resultNormal
}

// newSessionSize returns the size of a new session, and the value of
// default-size that the flags -x and -y ask for.
func (it *item) newSessionSize(args *cmdlang.Args, useDefault bool) (size windowSize, given string, err error) {
	s, c := it.srv, it.client
	read := func(flag byte, what string, fallback, own int) (int, bool, error) {
		text, ok := args.Get(flag)
		if !ok {
			return fallback, false, nil
		}
		if text == "-" {
			if c != nil {
				return own, true, nil
			}
			return fallback, true, nil
		}
		n, err := cmdlang.ParseNumber(text, 1, math.MaxUint16)
		if err != nil {
			return 0, true, fmt.Errorf("%s %w", what, err)
		}
		return int(n), true, nil
	}
	var ownWidth, ownHeight int
	if c != nil {
		ownWidth, ownHeight = c.tty.size()
	}
	width, hasWidth, err := read('x', "width", 80, ownWidth)
	if err != nil {
		return size, "", err
	}
	height, hasHeight, err := read('y', "height", 24, ownHeight)
	if err != nil {
		return size, "", err
	}
	if !useDefault {
		size.width, size.height = ownWidth, ownHeight
		if size.height > 0 && s.sessionOptions.Number("status") != 0 {
			size.height--
		}
	} else if n, _ := fmt.Sscanf(s.sessionOptions.Text("default-size"), "%dx%d", &size.width, &size.height); n != 2 {
		size.width, size.height = width, height
	} else {
		if hasWidth {
			size.width = width
		}
		if hasHeight {
			size.height = height
		}
	}
	size.width, size.height = max(size.width, 1), max(size.height, 1)
	if hasWidth || hasHeight {
		if !hasWidth {
			width = size.width
		}
		if !hasHeight {
			height = size.height
		}
		given = fmt.Sprintf("%dx%d", width, height)
	}
	return size, given, nil
}

// attach says how a client goes to a session.
type attach struct {
	target    string
	hasTarget bool
	// detach sends the other clients away, and kill ends their parents too.
	detach, kill, readOnly bool
	keepEnviron            bool
	cwd                    string
	hasCwd                 bool
	flags                  string
	hasFlags               bool
}

func (it *item) cmdAttachSession(args *cmdlang.Args) result {
	a := attach{detach: args.Has('d'), kill: args.Has('x'), readOnly: args.Has('r'), keepEnviron: args.Has('E')}
	a.target, a.hasTarget = args.Get('t')
	a.cwd, a.hasCwd = args.Get('c')
	a.flags, a.hasFlags = args.Get('f')
	return it.attachSession(a)
}

var errReadOnly = errors.New("client is read-only")

func (it *item) attachSession(a attach) result {
	s, c := it.srv, it.client
	if len(s.sessions) == 0 {
		return it.fail("no sessions")
	}
	if c == nil {
		return resultNormal
	}
	readOnly := c.flags&clientReadOnly != 0
	if readOnly && (a.detach || a.kill || a.hasCwd) {
		return it.fail("%v", errReadOnly)
	}
	if c.isNested() {
		return it.fail("sessions should be nested with care, unset $TMUX to force")
	}
	kind, flags := cmdlang.FindSession, cmdlang.FindPreferUnattached
	if strings.ContainsAny(a.target, ":.") {
		kind, flags = cmdlang.FindPane, 0
	}
	t, ok := it.findTarget(a.target, kind, flags)
	if !ok {
		return resultError
	}
	ses, l, p := t.session, t.link, t.pane
	if readOnly && (l != ses.current || p != nil && p != p.window.active) {
		return it.fail("%v", errReadOnly)
	}
	if l != nil {
		if p != nil {
			p.window.redrawActiveSwitch(p, true)
			p.window.setActive(p, true)
		}
		ses.selectLink(l)
		if p != nil {
			it.state.current = targetOfLinkPane(l, p, 0)
		} else {
			it.state.current = targetOfLink(l, 0)
		}
	}
	if a.hasCwd {
		ses.cwd = it.expandFor(a.cwd, c, ses, l, p)
	}
	if a.hasFlags {
		c.setFlags(a.flags)
	}
	if a.readOnly {
		if readOnly && c.uid != s.uid {
			return it.fail("%v", errReadOnly)
		}
		c.flags |= clientReadOnly | clientIgnoreSize
	}
	c.lastSession = c.session
	first := c.session == nil
	if first {
		if err := c.open(); err != nil {
			return it.fail("open terminal failed: %v", err)
		}
	}
	if a.detach || a.kill {
		how := proto.TypeDetach
		if a.kill {
			how = proto.TypeDetachKill
		}
		for _, o := range slices.Clone(s.clients) {
			if o.session == ses && o != c {
				o.detach(how)
			}
		}
	}
	if !a.keepEnviron && c.flags&clientReadOnly == 0 {
		ses.environ.Update(c.environ, ses.options.Texts("update-environment"))
	}
	c.setSession(ses)
	if first || it.state.flags&stateRepeat == 0 {
		c.setTable("")
	}
	if first {
		if c.flags&clientControl == 0 {
			c.send(proto.TypeReady, nil)
		}
		s.fireClient("client-attached", c)
		c.flags |= clientAttached
	}
	if s.configured.done {
		s.showCauses(ses)
	}
	return resultNormal
}

func (it *item) cmdDisplayMessage(args *cmdlang.Args) result {
	s, t, tc := it.srv, it.target, it.targetClient
	if args.Has('I') && !args.Has('j') {
		if t.pane == nil {
			return resultNormal
		}
		wait, err := t.pane.startInput(it)
		switch {
		case err != nil:
			return it.fail("%v", err)
		case wait:
			return resultWait
		}
		return resultNormal
	}
	if args.Has('F') && args.Len() != 0 {
		return it.fail("only one of -F or argument must be given")
	}
	delay := int64(-1)
	if args.Has('d') {
		var err error
		if delay, err = args.Number('d', 0, math.MaxUint32, nil); err != nil {
			return it.fail("delay %v", err)
		}
	}
	format, ok := args.Text(0)
	if !ok {
		format, ok = args.Get('F')
	}
	if !ok && !args.Has('j') {
		format = "[#{session_name}] #{window_index}:#{window_name}, current pane #{pane_index} - (%H:%M %d-%b-%y)"
	}
	// The flag -c is for the formats of the client too. Without it, the target
	// client is the current one, which can be in another session.
	var c *client
	if tc != nil && (args.Has('c') || tc.session == t.session) {
		c = tc
	} else if t.session != nil {
		c = s.bestClient(t.session)
	}
	ft := s.newFormats(it.client, it, 0)
	if args.Has('v') {
		ft.Flags |= formatVerbose
		ft.Print = func(line string) { it.printf("%s", line) }
	}
	ft.defaults(c, t.session, t.link, t.pane)
	if args.Has('a') && !args.Has('j') {
		ft.Each(func(name, value string) { it.printf("%s=%s", name, value) })
		return resultNormal
	}
	text := format
	if !args.Has('l') {
		text = ft.expandTime(format)
	}
	if args.Has('j') {
		n, err := json.Parse(text)
		if err != nil {
			return it.fail("%v", err)
		}
		text = n.String()
	}
	switch {
	case it.client == nil:
		it.errorf("%s", text)
	case args.Has('p'):
		it.printf("%s", text)
	case tc != nil && tc.flags&clientControl != 0:
		s.printTo(tc, false, []byte("%message "+text))
	case tc != nil:
		tc.showMessage(message{delay: int(delay), ignoreKeys: args.Has('N'), noFreeze: args.Has('C')}, "%s", text)
	}
	return resultNormal
}
