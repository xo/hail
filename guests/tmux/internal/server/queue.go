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
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
	"github.com/xo/hail/guests/tmux/internal/key"
)

// result is what a command says when it returns.
type result uint8

const (
	resultNormal result = iota
	resultError
	// resultWait stops the queue until something calls proceed.
	resultWait
	// resultWaitBackground stops only the commands that came with this one. The
	// keys of an attached client go on.
	resultWaitBackground
)

func (r result) waits() bool { return r == resultWait || r == resultWaitBackground }

// itemFlags say where an item is in its life.
type itemFlags uint8

const (
	itemFired itemFlags = 1 << iota
	itemWaiting
	// itemKey is a key that a prompt can take, and itemPrompt an item that
	// waits for keys.
	itemKey
	itemPrompt
	itemKeyOffered
)

// stateFlags say how a command started.
type stateFlags uint8

const (
	stateRepeat stateFlags = 1 << iota
	stateControl
	stateNoHooks
)

// guardState is the state of a reply in control mode that starts late.
type guardState uint8

const (
	guardNone guardState = iota
	guardPending
	guardOpen
	guardError
)

// keyEvent is a key that a client sent.
type keyEvent struct {
	client *client
	key    key.Code
	mouse  key.MouseEvent
	// data holds the bytes of a paste.
	data []byte
	// offered and consumed say what a prompt did with the key.
	offered, consumed bool
}

func noEvent() keyEvent { return keyEvent{key: key.None} }

// state is what a list of commands starts with. Its commands share it, and one
// can change the target of the next.
type state struct {
	flags   stateFlags
	formats *formats
	event   keyEvent
	current target
}

func newState(current target, event keyEvent, flags stateFlags) *state {
	st := &state{flags: flags, event: event, current: noTarget(0)}
	if current.valid() {
		st.current = noTarget(0).copyOf(current)
	}
	return st
}

// withTarget returns a copy of the state with another target. The formats do not
// go along.
func (st *state) withTarget(current target) *state { return newState(current, st.event, st.flags) }

func (st *state) addFormat(s *server, name, value string) {
	if st.formats == nil {
		st.formats = s.newFormats(nil, nil, 0)
	}
	st.formats.add(name, value)
}

func (st *state) addFormats(s *server, ft *formats) {
	if st.formats == nil {
		st.formats = s.newFormats(nil, nil, 0)
	}
	st.formats.merge(ft)
}

// sequence is one run of commands. After an error, the commands behind it in
// the same sequence do not run.
type sequence struct {
	// root is the first sequence of a list. A command that runs later because
	// of another has the root of that one. The root holds the item that all of
	// them wait for.
	root *sequence
	wait *item
}

// item is one command, or one function, in a queue.
type item struct {
	srv   *server
	queue *queue

	client, targetClient *client

	state          *state
	sequence       *sequence
	source, target target
	flags          itemFlags
	guard          guardState
	number         uint32
	time           time.Time

	// command is nil for a function.
	command *cmdlang.Command
	fn      func(*item) result
	name    string
	// key is the key of an item with the flag itemKey.
	key *keyEvent
}

// queue holds the commands of one client, or those of the server.
type queue struct {
	srv *server
	// client is nil for the queue of the server.
	client  *client
	current *item
	waiting *item
	items   []*item
}

// callback returns an item that calls fn.
func (s *server) callback(name string, fn func(*item) result) []*item {
	return []*item{{srv: s, name: name, fn: fn, state: newState(noTarget(0), noEvent(), 0)}}
}

// errorItems returns an item that prints an error.
func (s *server) errorItems(text string) []*item {
	return s.callback("error", func(it *item) result {
		it.errorf("%s", text)
		return resultNormal
	})
}

// commandItems returns the items for a list of commands. The state can be nil.
func (s *server) commandItems(list *cmdlang.List, st *state) []*item {
	if st == nil {
		st = newState(noTarget(0), noEvent(), 0)
	}
	items := make([]*item, 0, len(list.Commands()))
	for _, c := range list.Commands() {
		items = append(items, &item{srv: s, name: c.Entry().Name, command: c, state: st})
	}
	if len(items) == 0 {
		return s.callback("empty", func(*item) result { return resultNormal })
	}
	return items
}

// insert puts items into the queue at a place, and gives each its sequence and
// its client.
func (q *queue) insert(at int, root *sequence, c *client, items []*item) *item {
	var seq *sequence
	for _, it := range items {
		if seq == nil || it.command != nil && it.command.StartsSequence() {
			seq = &sequence{root: root}
			if root == nil {
				root = seq
				seq.root = seq
			}
		}
		it.sequence, it.client, it.queue = seq, c, q
	}
	q.items = slices.Insert(q.items, at, items...)
	return items[len(items)-1]
}

// append puts items at the end, and returns the last.
func (q *queue) append(items []*item) *item { return q.insert(len(q.items), nil, q.client, items) }

// insertAfter puts items behind it, and returns the last. While a command of the
// queue of the server runs, its client is the one that it found, and the items
// get that one.
func (it *item) insertAfter(items []*item) *item {
	q := it.queue
	return q.insert(slices.Index(q.items, it)+1, it.sequence.root, it.client, items)
}

// fireHook fires an event for a command, with its arguments.
func (it *item) fireHook(t *target, name string) {
	if it.state.flags&stateNoHooks != 0 {
		return
	}
	p := &payload{item: it, target: noTarget(0)}
	if t != nil && t.valid() {
		p.setTarget(*t)
	}
	args := it.command.Args()
	p.setString("arguments", args.String())
	for i := range args.Len() {
		text, _ := args.Text(i)
		p.setString(fmt.Sprintf("argument_%d", i), text)
	}
	for _, flag := range args.Flags() {
		value, ok := args.Get(flag)
		if !ok {
			value = "1"
		}
		p.setString("flag_"+string(rune(flag)), value)
		for i, v := range args.FlagValues(flag) {
			p.setString(fmt.Sprintf("flag_%c_%d", flag, i), v.String())
		}
	}
	it.srv.fire(name, p)
}

func (it *item) control() bool { return it.state.flags&stateControl != 0 }

// openGuard starts a reply that waited for its first line.
func (it *item) openGuard() {
	if it.guard == guardPending {
		it.guard = guardOpen
		it.writeGuard("begin")
	}
}

func (it *item) closeGuard(word string) {
	it.openGuard()
	it.writeGuard(word)
	it.guard = guardNone
}

// writeGuard writes the line that starts or ends a reply in control mode.
func (it *item) writeGuard(word string) {
	if c := it.client; c != nil && c.flags&clientControl != 0 {
		c.control.writeGuard(word, it.time, it.number, it.control())
	}
}

// proceed lets the queue go on after an item that waited.
func (it *item) proceed() {
	switch it.guard {
	case guardNone:
	case guardError:
		it.closeGuard("error")
	default:
		it.closeGuard("end")
	}
	if it.queue.waiting == it {
		it.queue.waiting = nil
	}
	if root := it.sequence.root; root.wait == it {
		root.wait = nil
	}
	it.flags &^= itemWaiting
	it.srv.after(0, func() {})
}

// promptKey returns the next key behind an item with a prompt that the prompt
// did not see.
func (q *queue) promptKey(it *item) *item {
	if it.flags&itemPrompt == 0 {
		return nil
	}
	for _, next := range q.items[slices.Index(q.items, it)+1:] {
		if next.sequence.root.wait != nil {
			continue
		}
		if next.flags&itemWaiting != 0 {
			return nil
		}
		if next.flags&(itemKey|itemKeyOffered) == itemKey {
			return next
		}
	}
	return nil
}

func (q *queue) remove(it *item) {
	q.items = slices.DeleteFunc(q.items, func(o *item) bool { return o == it })
}

// removeSequence removes the commands after one that failed.
func (it *item) removeSequence() {
	q := it.queue
	i := slices.Index(q.items, it) + 1
	q.items = append(q.items[:i:i], slices.DeleteFunc(slices.Clone(q.items[i:]), func(o *item) bool {
		return o.sequence == it.sequence
	})...)
}

func (q *queue) nextItem() *item {
	if q.waiting != nil {
		return q.waiting
	}
	for _, it := range q.items {
		if it.sequence.root.wait == nil {
			return it
		}
	}
	return nil
}

// run runs the items until the queue is empty or waits. It returns how many it
// ran.
func (q *queue) run() int {
	count := 0
	for {
		it := q.nextItem()
		q.current = it
		if it == nil {
			return count
		}
		if it.flags&itemWaiting != 0 {
			// A prompt can take the keys behind it. A key that it does not
			// take keeps its place.
			next := q.promptKey(it)
			if next == nil {
				return count
			}
			next.flags |= itemKeyOffered
			if next.key == nil || q.srv.offerKey(next, next.key) {
				continue
			}
			it = next
			q.current = it
		}
		if it.flags&itemFired == 0 {
			q.srv.nextItem++
			it.time, it.number = time.Now(), q.srv.nextItem
			var r result
			if it.command != nil {
				if r = it.fire(); r == resultError {
					it.removeSequence()
				}
			} else {
				r = it.fn(it)
			}
			it.flags |= itemFired
			if r.waits() {
				it.flags |= itemWaiting
				c := q.client
				if r == resultWait || c == nil || c.session == nil || c.flags&clientControl != 0 {
					q.waiting = it
					return count
				}
				it.sequence.root.wait = it
				count++
				continue
			}
			count++
		}
		q.remove(it)
	}
}

// running returns the item that runs now, or nil.
func (q *queue) running() *item {
	if q.current == nil || q.current.flags&itemWaiting != 0 {
		return nil
	}
	return q.current
}

// logCommand adds the command to the messages of the server.
func (it *item) logCommand() {
	c, s := it.client, it.srv
	if c == nil {
		s.addMessage("command: %s", it.command)
		return
	}
	user := ""
	if c.uid != s.uid && c.uid >= 0 {
		if user = "[unknown]"; c.user != "" {
			user = "[" + c.user + "]"
		}
	}
	if e := it.state.event.key; c.session != nil && e != key.None {
		s.addMessage("%s%s key %s: %s", c.name, user, e.Text(keyChars{s.chars}, false), it.command)
		return
	}
	s.addMessage("%s%s command: %s", c.name, user, it.command)
}

// findFlag finds the target that a flag of the command names.
func (it *item) findFlag(spec cmdlang.Target) (target, bool) {
	if spec.Flag == 0 {
		return it.srv.targetOfClient(it.targetClient, 0), true
	}
	text, _ := it.command.Args().Get(spec.Flag)
	t, ok := it.findTarget(text, spec.Type, spec.Flags)
	if !ok {
		return noTarget(0), false
	}
	return t, true
}

// fire runs a command with all that comes before and after it.
func (it *item) fire() result {
	s, c := it.srv, it.client
	if c != nil && c.flags&clientDead != 0 {
		return resultError
	}
	entry := it.command.Entry()
	if s.configured.done {
		it.logCommand()
	}
	if c != nil && c.flags&clientControl != 0 && entry.Flags&cmdlang.DeferGuard != 0 {
		it.guard = guardPending
	} else {
		it.writeGuard("begin")
	}
	r := it.execute(entry)
	it.client = c
	if r.waits() && it.guard == guardPending {
		// The output of panes can reach the client during the wait.
		return r
	}
	if r == resultError {
		it.fireHook(it.hookTarget(), "command-error")
		it.closeGuard("error")
	} else {
		it.closeGuard("end")
	}
	return r
}

func (it *item) execute(entry *cmdlang.Entry) result {
	c := it.client
	if it.control() && c != nil && c.flags&clientReadOnly != 0 && entry.Flags&cmdlang.ReadOnly == 0 {
		it.errorf("client is read-only")
		return resultError
	}
	if c == nil {
		it.client = it.currentClient(true)
	}
	quiet := entry.Flags&cmdlang.ClientCanFail != 0
	args := it.command.Args()
	switch {
	case entry.Flags&(cmdlang.ClientCFlag|cmdlang.ClientTFlag) != 0:
		flag := byte('t')
		if entry.Flags&cmdlang.ClientCFlag != 0 {
			flag = 'c'
		}
		name, given := args.Get(flag)
		it.targetClient = it.findTargetClient(name, given, quiet)
		if it.targetClient == nil && !quiet {
			return resultError
		}
	default:
		it.targetClient = it.currentClient(true)
	}
	var ok bool
	if it.source, ok = it.findFlag(entry.Source); !ok {
		return resultError
	}
	if it.target, ok = it.findFlag(entry.Target); !ok {
		return resultError
	}
	run := commandFunc(entry.Name)
	if run == nil {
		it.errorf("%s: not in this version of the port", entry.Name)
		return resultError
	}
	r := run(it, args)
	if r != resultError && entry.Flags&cmdlang.AfterHook != 0 {
		if t := it.hookTarget(); t != nil {
			it.fireHook(t, "after-"+entry.Name)
		}
	}
	return r
}

// hookTarget returns the target of the hook that comes after the command, or nil.
func (it *item) hookTarget() *target {
	switch t := it.srv.targetOfClient(it.client, 0); {
	case it.target.valid():
		return &it.target
	case it.state.current.valid():
		return &it.state.current
	case t.session != nil:
		return &t
	}
	return nil
}

// write shows output of the command. In an attached client, it opens a view on
// top of the pane.
func (it *item) write(b []byte) {
	it.openGuard()
	it.srv.printTo(it.client, true, b)
}

// printf shows one line of output.
func (it *item) printf(format string, args ...any) { it.write(fmt.Appendf(nil, format, args...)) }

// errorf shows an error. While the server reads its configuration, it keeps the
// error for later.
func (it *item) errorf(format string, args ...any) {
	text := fmt.Sprintf(format, args...)
	s, c := it.srv, it.client
	s.log.Printf("error: %s", text)
	it.openGuard()
	if it.guard == guardOpen {
		it.guard = guardError
	}
	switch {
	case c == nil:
		if it.command != nil {
			if file, line := it.command.Source(); file != "" {
				text = fmt.Sprintf("%s:%d: %s", file, line, text)
			}
		}
		if s.configured.done {
			s.addMessage("message: %s", text)
		} else {
			s.addCause("%s", text) //nolint:errcheck // the caller has it
		}
	case c.session == nil || c.flags&clientControl != 0:
		s.addMessage("%s message: %s", c.name, text)
		if c.flags&clientUTF8 == 0 {
			text = it.srv.chars.Sanitize(text)
		}
		if c.flags&clientControl != 0 {
			c.control.writeLine(text)
		} else {
			c.writeError(text + "\n")
		}
		c.exitStatus = 1
	default:
		c.showMessage(message{delay: -1, ignoreStyles: true}, "%s", upperFirst(text))
	}
}

func upperFirst(text string) string {
	if text == "" || text[0] >= 0x80 {
		return text
	}
	return string(unicode.ToUpper(rune(text[0]))) + strings.TrimPrefix(text, text[:1])
}
