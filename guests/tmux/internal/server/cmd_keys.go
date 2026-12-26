/*
 * Copyright (c) 2007 Nicholas Marriott <nicholas.marriott@gmail.com>
 * Copyright (c) 2008 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates cmd-bind-key.c, cmd-unbind-key.c and cmd-send-keys.c of tmux (D107).

package server

import (
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/key"
)

// parseKey returns the key with a name. It returns false when there is none.
func (s *server) parseKey(name string) (key.Code, bool) {
	k := key.Parse(name, keyChars{s.chars})
	return k, k != key.None && k != key.Unknown
}

// keyTableName returns the table that the flags -T and -n name.
func keyTableName(args *cmdlang.Args) string {
	if name, ok := args.Get('T'); ok {
		return name
	}
	if args.Has('n') {
		return "root"
	}
	return "prefix"
}

func (it *item) cmdBindKey(args *cmdlang.Args) result {
	s := it.srv
	name, _ := args.Text(0)
	k, ok := s.parseKey(name)
	if !ok {
		return it.fail("unknown key: %s", name)
	}
	b := binding{key: k, table: keyTableName(args), repeat: args.Has('r')}
	b.note, b.hasNote = args.Get('N')
	values := args.Values()[1:]
	var err error
	switch {
	case len(values) == 0:
	case len(values) == 1 && values[0].Kind == cmdlang.KindCommands:
		b.commands = values[0].List
	case len(values) == 1:
		b.commands, err = s.parser(nil).String(nil, values[0].Text)
	default:
		b.commands, err = s.parser(nil).Arguments(nil, values)
	}
	if err != nil {
		return it.fail("%v", err)
	}
	s.bind(b)
	return resultNormal
}

func (it *item) cmdUnbindKey(args *cmdlang.Args) result {
	s := it.srv
	fail := func(format string, a ...any) result {
		if !args.Has('q') {
			it.errorf(format, a...)
		}
		return resultError
	}
	name, given := args.Text(0)
	table := keyTableName(args)
	missing := func() bool { return s.keyTable(table, false) == nil }
	if args.Has('a') {
		switch {
		case given:
			return fail("key given with -a")
		case missing():
			return fail("table %s doesn't exist", table)
		}
		s.removeTable(table)
		return resultNormal
	}
	if !given {
		return fail("missing key")
	}
	k, ok := s.parseKey(name)
	switch {
	case !ok:
		return fail("unknown key: %s", name)
	case args.Has('T') && missing():
		return fail("table %s doesn't exist", table)
	}
	s.unbind(table, k)
	return resultNormal
}

// injectKey sends one key for send-keys. The commands that it starts come after
// an item, which can be nil. It returns the item for the next key, or nil when
// the program cannot get the key.
func (it *item) injectKey(after *item, toClient bool, k key.Code) *item {
	s, tc, t := it.srv, it.targetClient, it.target
	if toClient {
		if tc == nil {
			return it
		}
		if last := tc.handleKeyAfter(&keyEvent{key: k | key.Sent}, after); last != nil {
			return last
		}
		return it
	}
	name := t.pane.modeTable()
	if name == "" {
		if !t.pane.key(tc, t.session, t.link, k, nil) {
			return nil
		}
		return it
	}
	if b := s.keyTable(name, true).find(k); b != nil {
		return s.runBinding(b, after, tc, nil, t)
	}
	return after
}

// injectText sends an argument of send-keys: a key, or each character of a text.
func (it *item) injectText(after *item, args *cmdlang.Args, text string) *item {
	s, toClient := it.srv, args.Has('K')
	if args.Has('H') {
		n, ok := parseHexByte(text)
		if !ok {
			return it
		}
		return it.injectKey(after, toClient, key.Literal|key.Code(n))
	}
	if !args.Has('l') {
		if k, ok := s.parseKey(text); ok {
			if after = it.injectKey(after, toClient, k); after != nil {
				return after
			}
		}
	}
	for _, d := range s.chars.Split(text) {
		k := key.Code(d.Bytes[0])
		if d.Size > 1 || k > 0x7f {
			c, ok := s.chars.Pack(&d)
			if !ok {
				continue
			}
			k = key.Code(c)
		}
		after = it.injectKey(after, toClient, k)
	}
	return after
}

// parseHexByte reads a number of one byte as strtol(3) does.
func parseHexByte(text string) (byte, bool) {
	text = strings.TrimLeft(text, " \t\n\v\f\r")
	text, minus := strings.CutPrefix(text, "-")
	if !minus {
		text = strings.TrimPrefix(text, "+")
	}
	if len(text) > 1 && text[0] == '0' && text[1]|0x20 == 'x' {
		text = text[2:]
	}
	n, err := strconv.ParseUint(text, 16, 64)
	if err != nil || n > 0xff || minus && n != 0 {
		return 0, false
	}
	return byte(n), true
}

func (it *item) cmdSendPrefix(args *cmdlang.Args) result {
	if it.lacksWrite(args) {
		return it.fail("%v", errReadOnly)
	}
	name := "prefix"
	if args.Has('2') {
		name = "prefix2"
	}
	it.injectKey(it, false, key.Code(it.target.session.options.Number(name)))
	return resultNormal
}

// lacksWrite reports whether the client is one that can only read, and that did
// not press a key for this command.
func (it *item) lacksWrite(args *cmdlang.Args) bool {
	c := it.client
	return c != nil && c.flags&clientReadOnly != 0 && it.srv.queue.running() != it &&
		(c != it.targetClient || !args.Has('X'))
}

func (it *item) cmdSendKeys(args *cmdlang.Args) result {
	s, tc, t, e := it.srv, it.targetClient, it.target, &it.state.event
	p := t.pane
	command, toClient, repeat := args.Has('X'), args.Has('K'), args.Has('N')
	if it.lacksWrite(args) ||
		!command && !args.Has('M') && toClient && tc != nil && tc.flags&clientReadOnly != 0 {
		return it.fail("%v", errReadOnly)
	}
	var m commander
	if len(p.modes) > 0 {
		m, _ = p.modes[0].(commander)
	}
	count := 1
	if repeat {
		n, err := args.Number('N', 1, 1000, it.expand)
		if err != nil {
			return it.fail("repeat count %v", err)
		}
		count = int(n)
		if len(p.modes) > 0 && (command || args.Len() == 0) {
			if m == nil {
				return it.fail("not in a mode")
			}
			p.modes[0].base().prefix = count
		}
	}
	if command {
		if m == nil {
			return it.fail("not in a mode")
		}
		mouse := &e.mouse
		if !mouse.Valid {
			mouse = nil
		}
		m.command(tc, t.session, t.link, args, mouse)
		return resultNormal
	}
	if args.Has('M') {
		ses, _, p := s.mousePane(&e.mouse)
		if p == nil {
			return it.fail("no mouse target")
		}
		p.key(tc, ses, t.link, e.mouse.Key, &e.mouse)
		return resultNormal
	}
	if args.Has('R') {
		p.palette.Clear()
		p.parser.Reset(true)
		p.flags |= paneStyleChanged | paneThemeChanged | paneRedraw
	}
	if args.Len() == 0 {
		if repeat || args.Has('R') {
			return resultNormal
		}
		var after *item
		if toClient {
			after = it
		}
		it.injectKey(after, toClient, e.key)
		return resultNormal
	}
	after := it
	for _, text := range slices.Repeat(args.Vector(), count) {
		after = it.injectText(after, args, text)
	}
	return resultNormal
}
