/*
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

package server

import (
	"slices"
	"strings"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
)

// appendTo adds items to the queue of a client, or to the one of the server when
// there is no client.
func (s *server) appendTo(c *client, items []*item) {
	if c == nil {
		s.queue.append(items)
	} else {
		c.queue.append(items)
	}
}

// commandPrompt is a prompt of command-prompt.
type commandPrompt struct {
	srv *server
	// waiting is the command that waits for the prompt, or nil.
	waiting  *item
	commands *cmdlang.Prepared
	parser   *cmdlang.Parser
	flags    promptFlags
	// pane is nil for a prompt in the status line.
	pane *pane
	// labels and inputs belong together. The answers are those to the first
	// ones.
	labels, inputs []string
	answers        []string
}

func (it *item) cmdCommandPrompt(args *cmdlang.Args) result {
	tc, p := it.targetClient, it.target.pane
	inPane := args.Has('P')
	if inPane && (p == nil || p.prompt != nil) || !inPane && tc.prompt != nil {
		return resultNormal
	}
	wait := !args.Has('b') && !args.Has('i')
	q := &commandPrompt{srv: it.srv}
	var expand func(string) string
	if args.Has('F') {
		expand = it.expand
	}
	q.commands = it.command.Prepare(0, "%1", expand)
	if q.parser = it.srv.parser(tc); wait {
		q.waiting = it
		q.parser = it.srv.parserFor(tc, it)
	}
	if inPane {
		q.pane = p
	}
	q.setLabels(args)

	kind := promptCommand
	if text, ok := args.Get('T'); ok {
		if kind, ok = parsePromptType(text); !ok {
			return it.fail("unknown type: %s", text)
		}
	}
	switch {
	case args.Has('1'):
		q.flags = promptSingle
	case args.Has('N'):
		q.flags = promptNumeric
	case args.Has('i'):
		q.flags = promptIncremental
	case args.Has('k'):
		q.flags = promptOneKey
	case args.Has('e'):
		q.flags = promptBackspaceExit
	}
	if args.Has('C') {
		q.flags |= promptNoFreeze
	}
	if inPane {
		q.flags |= promptInPane
	}
	cfg := promptConfig{
		target: &it.target, label: q.labels[0], input: q.inputs[0], kind: kind, flags: q.flags,
		answer: q.answer, free: q.free,
	}
	if inPane {
		p.setPrompt(tc, cfg)
	} else {
		if args.Has('I') && !args.Has('t') && it.state.current.valid() {
			cfg.target = &it.state.current
		}
		tc.setPrompt(cfg)
	}
	if !wait {
		return resultNormal
	}
	it.flags |= itemPrompt
	return resultWait
}

// setLabels takes the labels and the inputs from the flags -p and -I.
func (q *commandPrompt) setLabels(args *cmdlang.Args) {
	labels, given := args.Get('p')
	space := " "
	if !given {
		if args.Len() != 0 {
			labels = "(" + q.commands.Name() + ")"
		} else {
			labels, space = ":", ""
		}
	}
	inputs, _ := args.Get('I')
	if args.Has('l') {
		q.labels, q.inputs = []string{labels}, []string{inputs}
		return
	}
	q.labels = strings.Split(labels, ",")
	for i := range q.labels {
		q.labels[i] += space
	}
	q.inputs = make([]string, len(q.labels))
	copy(q.inputs, strings.Split(inputs, ","))
}

// answer runs the commands with the answers, or asks for the next one.
func (q *commandPrompt) answer(c *client, a promptAnswer) bool {
	incremental := q.flags&promptIncremental != 0
	last := a.result == promptKeyClose
	if a.canceled || a.result == promptKeyMove || last && incremental {
		q.free()
		return false
	}
	argv := append(slices.Clone(q.answers), a.text)
	if last {
		q.answers = argv
		if i := len(argv); i < len(q.labels) {
			if q.pane != nil {
				q.pane.updatePrompt(q.labels[i], q.inputs[i])
			} else {
				c.updatePrompt(q.labels[i], q.inputs[i])
			}
			return true
		}
	}
	list, err := q.commands.Commands(q.parser, argv)
	switch {
	case err != nil:
		q.srv.appendTo(c, q.srv.errorItems(err.Error()))
	case q.waiting == nil:
		q.srv.appendTo(c, q.srv.commandItems(list, nil))
	default:
		q.waiting.insertAfter(q.srv.commandItems(list, q.waiting.state))
	}
	if incremental {
		return true
	}
	q.free()
	return false
}

// free lets the command go on that waits for the prompt.
func (q *commandPrompt) free() {
	if it := q.waiting; it != nil {
		q.waiting = nil
		it.proceed()
	}
}

func (it *item) cmdConfirmBefore(args *cmdlang.Args) result {
	s, tc := it.srv, it.targetClient
	list, err := it.command.Prepare(0, "", it.expand).Commands(s.parser(tc), nil)
	if err != nil {
		return it.fail("%v", err)
	}
	confirm := "y"
	if text, ok := args.Get('c'); ok {
		if len(text) != 1 || text[0] <= 31 || text[0] >= 127 {
			return it.fail("invalid confirm key")
		}
		confirm = text
	}
	label, ok := args.Get('p')
	switch commands := list.Commands(); {
	case ok:
		label += " "
	case len(commands) == 0:
		label = "Confirm? (" + confirm + "/n) "
	default:
		label = "Confirm '" + commands[0].Entry().Name + "'? (" + confirm + "/n) "
	}

	wait := !args.Has('b')
	waiting := it
	if !wait {
		waiting = nil
	}
	finish := func(status int) {
		w := waiting
		if w == nil {
			return
		}
		waiting = nil
		if c := w.client; c != nil && c.session == nil {
			c.exitStatus = status
		}
		w.proceed()
	}
	enter := args.Has('y')
	tc.setPrompt(promptConfig{
		target: &it.target, label: label, flags: promptSingle,
		answer: func(_ *client, a promptAnswer) bool {
			if tc.flags&clientDead != 0 || a.canceled ||
				!strings.HasPrefix(a.text, confirm) && (!enter || !strings.HasPrefix(a.text, "\r")) {
				finish(1)
				return false
			}
			if waiting == nil {
				tc.queue.append(s.commandItems(list, nil))
			} else {
				waiting.insertAfter(s.commandItems(list, waiting.state))
			}
			finish(0)
			return false
		},
		free: func() { finish(1) },
	})
	if !wait {
		return resultNormal
	}
	it.flags |= itemPrompt
	return resultWait
}

// promptTypesFlag returns the types that the flag -T names, or all.
func (it *item) promptTypesFlag(args *cmdlang.Args) ([]promptType, bool) {
	text, ok := args.Get('T')
	if !ok {
		return []promptType{promptCommand, promptSearch}, true
	}
	t, ok := parsePromptType(text)
	if !ok {
		it.errorf("invalid type: %s", text)
	}
	return []promptType{t}, ok
}

func (it *item) cmdShowPromptHistory(args *cmdlang.Args) result {
	list, ok := it.promptTypesFlag(args)
	if !ok {
		return resultError
	}
	for _, t := range list {
		it.printf("History for %s:\n", t)
		for i, line := range it.srv.history[t] {
			it.printf("%d: %s", i+1, line)
		}
		it.printf("%s", "")
	}
	return resultNormal
}

func (it *item) cmdClearPromptHistory(args *cmdlang.Args) result {
	list, ok := it.promptTypesFlag(args)
	if !ok {
		return resultError
	}
	for _, t := range list {
		it.srv.history.clear(t)
	}
	return resultNormal
}
