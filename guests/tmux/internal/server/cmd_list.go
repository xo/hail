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
	"strconv"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/key"
)

// This file has the commands that list something.

// sortFlags reads the flags -O and -r.
func (it *item) sortFlags(args *cmdlang.Args) (sortCriteria, bool) {
	name, given := args.Get('O')
	by := sortCriteria{order: parseSortOrder(name), reversed: args.Has('r')}
	if given && by.order == sortNone {
		it.errorf("invalid sort order")
		return by, false
	}
	return by, true
}

// template returns the value of the flag -F, or fallback.
func template(args *cmdlang.Args, fallback string) string {
	if text, ok := args.Get('F'); ok {
		return text
	}
	return fallback
}

// printOne prints the line of one object, unless the filter of the flag -f
// leaves it out. set says what the line is about.
func (it *item) printOne(args *cmdlang.Args, text string, set func(ft *formats)) {
	ft := it.srv.newFormats(it.client, it, 0)
	set(ft)
	if filter, ok := args.Get('f'); ok && !formatTrue(ft.expand(filter)) {
		return
	}
	it.printf("%s", ft.expand(text))
}

func (ft *formats) addLine(i int) { ft.add("line", strconv.Itoa(i)) }

func (it *item) cmdListSessions(args *cmdlang.Args) result {
	by, ok := it.sortFlags(args)
	if !ok {
		return resultError
	}
	text := template(args, "#{session_name}: #{session_windows} windows (created #{t:session_created})"+
		"#{?session_grouped, (group ,}#{session_group}#{?session_grouped,),}#{?session_attached, (attached),}")
	for i, ses := range it.srv.sortedSessions(by) {
		it.printOne(args, text, func(ft *formats) {
			ft.addLine(i)
			ft.defaults(it.client, ses, nil, nil)
		})
	}
	return resultNormal
}

func (it *item) cmdListWindows(args *cmdlang.Args) result {
	by, ok := it.sortFlags(args)
	if !ok {
		return resultError
	}
	const size = "#{window_index}: #{window_name}#{window_raw_flags} (#{window_panes} panes) [#{window_width}x#{window_height}] "
	list, text := []*link(nil), ""
	if args.Has('a') {
		list, text = it.srv.allLinks(), "#{session_name}:"+size
	} else {
		list, text = it.target.session.links, size+"[layout #{window_layout}] #{window_id}#{?window_active, (active),}"
	}
	text = template(args, text)
	for i, l := range sortedLinks(list, by) {
		it.printOne(args, text, func(ft *formats) {
			ft.addLine(i)
			ft.defaults(it.client, l.session, l, nil)
		})
	}
	return resultNormal
}

func (it *item) cmdListPanes(args *cmdlang.Args) result {
	by, ok := it.sortFlags(args)
	if !ok {
		return resultError
	}
	text := "#{pane_index}: [#{pane_width}x#{pane_height}#{?pane_floating_flag, #{pane_x}#,#{pane_y}#,#{pane_z}}] " +
		"[history #{history_size}/#{history_limit}, #{history_bytes} bytes] #{pane_id}" +
		"#{?pane_active, (active),}#{?pane_dead, (dead),}"
	var list []*link
	switch {
	case args.Has('a'):
		list, text = it.srv.allLinks(), "#{session_name}:#{window_index}."+text
	case args.Has('s'):
		list, text = it.target.session.links, "#{window_index}."+text
	default:
		list = []*link{it.target.link}
	}
	text = template(args, text)
	// The flags -O and -r sort the panes of each window.
	for _, l := range list {
		ses := l.session
		if !args.Has('a') {
			ses = it.target.session
		}
		for i, p := range l.window.sortedPanes(by) {
			it.printOne(args, text, func(ft *formats) {
				ft.addLine(i)
				ft.defaults(it.client, ses, l, p)
			})
		}
	}
	return resultNormal
}

func (it *item) cmdListClients(args *cmdlang.Args) result {
	by, ok := it.sortFlags(args)
	if !ok {
		return resultError
	}
	text := template(args, "#{client_name}: #{session_name} [#{client_width}x#{client_height} #{client_termname}] "+
		"#{?#{!=:#{client_uid},#{uid}},[user #{?client_user,#{client_user},#{client_uid},}] ,}"+
		"#{?client_flags,(,}#{client_flags}#{?client_flags,),}")
	for i, c := range it.srv.sortedClients(by) {
		if c.session == nil || args.Has('t') && c.session != it.target.session {
			continue
		}
		it.printOne(args, text, func(ft *formats) {
			ft.addLine(i)
			ft.defaults(c, nil, nil, nil)
		})
	}
	return resultNormal
}

func (it *item) cmdListBuffers(args *cmdlang.Args) result {
	by, ok := it.sortFlags(args)
	if !ok {
		return resultError
	}
	text := template(args, `#{buffer_name}: #{buffer_size} bytes: "#{buffer_sample}"`)
	for _, b := range it.srv.sortedBuffers(by) {
		it.printOne(args, text, func(ft *formats) { ft.source.buffer = b })
	}
	return resultNormal
}

func (it *item) cmdListCommands(args *cmdlang.Args) result {
	text := "#{command_list_name}#{?command_list_alias, (#{command_list_alias}),} #{command_list_usage}"
	switch n := args.Count('h'); {
	case n > 1:
		text += "\n    #{command_list_description}"
	case n == 1:
		text = "#{p|#{command_list_name_width}:command_list_name} #{command_list_description}"
	}
	text = template(args, text)
	var list []*cmdlang.Entry
	if name, ok := args.Text(0); ok {
		entry, err := cmdlang.Find(name)
		if err != nil {
			return it.fail("%v", err)
		}
		list = []*cmdlang.Entry{entry}
	} else {
		for entry := range cmdlang.Entries() {
			list = append(list, entry)
		}
	}
	width := 0
	for _, entry := range list {
		width = max(width, len(entry.Name))
	}
	ft := it.srv.newFormats(it.client, it, 0)
	ft.defaults(nil, nil, nil, nil)
	ft.add("command_list_name_width", strconv.Itoa(width))
	for _, entry := range list {
		ft.add("command_list_name", entry.Name)
		ft.add("command_list_alias", entry.Alias)
		ft.add("command_list_usage", entry.Usage)
		ft.add("command_list_description", entry.Description)
		if line := ft.expand(text); line != "" {
			it.printf("%s", line)
		}
	}
	return resultNormal
}

// keysToList returns the bindings that the flags of list-keys ask for.
func (it *item) keysToList(args *cmdlang.Args, by sortCriteria) ([]*binding, bool) {
	s := it.srv
	var list []*binding
	if name, ok := args.Get('T'); ok {
		t := s.keyTable(name, false)
		if t == nil {
			it.errorf("table %s doesn't exist", name)
			return nil, false
		}
		return sortedBindings(t.bindings, by), true
	}
	if args.Has('N') {
		for _, name := range [...]string{"prefix", "root"} {
			if t := s.keyTable(name, false); t != nil {
				list = append(list, sortedBindings(t.bindings, by)...)
			}
		}
		return list, true
	}
	for _, t := range s.tables {
		list = append(list, t.bindings...)
	}
	return sortedBindings(list, by), true
}

func (it *item) cmdListKeys(args *cmdlang.Args) result {
	s, tc := it.srv, it.targetClient
	chars := keyChars{s.chars}
	name, filtered := args.Text(0)
	only := key.Unknown
	if filtered {
		if only = key.Parse(name, chars); only == key.Unknown {
			return it.fail("invalid key: %s", name)
		}
		only &= key.MaskKey | key.MaskModifiers
	}
	by, ok := it.sortFlags(args)
	if !ok {
		return resultError
	}
	all, ok := it.keysToList(args, by)
	if !ok {
		return resultError
	}

	prefix, ok := args.Get('P')
	if !ok {
		if k := key.Code(s.sessionOptions.Number("prefix")); k != key.None { //nolint:gosec // the option holds a key
			prefix = k.Text(chars, false)
		}
	}
	single, notes := args.Has('1'), args.Has('N')
	var list []*binding
	for _, b := range all {
		if filtered && b.key&(key.MaskKey|key.MaskModifiers) != only || notes && !args.Has('a') && !b.hasNote {
			continue
		}
		list = append(list, b)
	}
	if filtered && len(list) == 0 {
		return it.fail("unknown key: %s", name)
	}
	if single && len(list) > 1 {
		list = list[:1]
	}

	keyWidth, tableWidth, repeats := 0, 0, false
	for _, b := range list {
		keyWidth = max(keyWidth, s.chars.Width(b.key.Text(chars, false)))
		tableWidth = max(tableWidth, s.chars.Width(b.table))
		repeats = repeats || b.repeat
	}
	ft := s.newFormats(it.client, it, 0)
	ft.defaults(tc, nil, nil, nil)
	ft.add("notes_only", strconv.Itoa(number(notes)))
	ft.add("key_has_repeat", strconv.Itoa(number(repeats)))
	ft.add("key_string_width", strconv.Itoa(keyWidth))
	ft.add("key_table_width", strconv.Itoa(tableWidth))
	text := template(args, "#{?notes_only,#{key_prefix} #{p|#{key_string_width}:key_string} #{?key_note,#{key_note},#{key_command}},"+
		"bind-key #{?key_has_repeat,#{?key_repeat,-r,  },} -T #{p|#{key_table_width}:key_table} "+
		"#{p|#{key_string_width}:#{q|a:key_string}} #{key_command}}")
	for _, b := range list {
		ft.add("key_repeat", strconv.Itoa(number(b.repeat)))
		ft.add("key_note", b.note)
		ft.add("key_prefix", prefix)
		ft.add("key_table", b.table)
		ft.add("key_string", b.key.Text(chars, false))
		ft.add("key_command", b.commands.Print(cmdlang.PrintEscaped|cmdlang.PrintOneSequence))
		line := ft.expand(text)
		if single && tc != nil && tc.flags&clientControl == 0 {
			tc.showMessage(message{delay: -1, ignoreStyles: true}, "%s", line)
		} else if line != "" {
			it.printf("%s", line)
		}
	}
	return resultNormal
}

// printTerminals prints what the server knows of the terminals of the clients,
// or of the one of only. It returns whether there is one.
func (it *item) printTerminals(only *client) bool {
	n := 0
	for _, t := range it.srv.openTerminals() {
		if only != nil && t != only.tty {
			continue
		}
		name, flags, lines := t.describe()
		it.printf("Terminal %d: %s for %s, flags=0x%x:", n, name, t.client.name, flags)
		n++
		for _, line := range lines {
			it.printf("%s", line)
		}
	}
	return n > 0
}

func (it *item) cmdShowMessages(args *cmdlang.Args) result {
	blank := false
	if args.Has('T') {
		var only *client
		if args.Has('t') {
			only = it.targetClient
		}
		blank = it.printTerminals(only)
	}
	if args.Has('J') {
		it.printJobs(blank)
	}
	if args.Has('T') || args.Has('J') {
		return resultNormal
	}
	ft := it.targetFormats(0)
	for i := len(it.srv.messages) - 1; i >= 0; i-- {
		m := &it.srv.messages[i]
		ft.add("message_text", m.text)
		ft.add("message_number", strconv.FormatUint(uint64(m.number), 10))
		ft.addTime("message_time", m.at)
		it.printf("%s", ft.expand("#{t/p:message_time}: #{message_text}"))
	}
	return resultNormal
}
