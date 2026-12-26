/*
 * Copyright (c) 2009 Tiago Cunha <me@tiagocunha.org>
 * Copyright (c) 2009 Nicholas Marriott <nicm@openbsd.org>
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

// This file translates cmd-run-shell.c and cmd-if-shell.c of tmux (D107).

package server

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/xo/hail/guests/tmux/internal/cmdlang"
)

// shellRun is one run-shell that waits for its time or for its program.
type shellRun struct {
	srv *server
	// name is the one of the flag -n, by which another run-shell cancels this
	// one before its time.
	name  string
	timer *timer

	// item waits for the end. It is nil with the flag -b.
	item   *item
	client *client
	// line is the command line, when hasLine is set. commands takes its place
	// with the flag -C.
	line     string
	hasLine  bool
	commands *prepared

	session *session
	cwd     string
	flags   jobFlags
	// pane is the number of the pane that shows the output, or -1.
	pane int64
}

// parseDelay reads a number of seconds as strtod(3) does.
func parseDelay(text string) (time.Duration, bool) {
	number := strings.TrimLeft(text, " \t\n\v\f\r")
	if strings.Contains(number, "_") {
		return 0, false // only Go takes it
	}
	if hex := strings.ToLower(strings.TrimLeft(number, "+-")); strings.HasPrefix(hex, "0x") && !strings.Contains(hex, "p") {
		number += "p0" // only Go needs it
	}
	d, err := strconv.ParseFloat(number, 64)
	if math.IsNaN(d) || d < 0 || d > math.MaxInt32 || err != nil && d == 0 {
		return 0, false
	}
	return time.Duration(d * float64(time.Second)), true
}

func (it *item) cmdRunShell(args *cmdlang.Args) result {
	s, t := it.srv, it.target
	r := &shellRun{srv: s, session: t.session, pane: -1}
	if name, ok := args.Get('n'); ok {
		if r.name = it.expand(name); r.name == "" {
			return it.fail("empty timer name")
		}
	}
	text, delayed := args.Get('d')
	delay, ok := parseDelay(text)
	if delayed && !ok {
		return it.fail("invalid delay time: %s", text)
	}
	if r.name != "" {
		s.cancelShellRun(r.name)
	}
	if !delayed && args.Len() == 0 {
		return resultNormal
	}
	wait := !args.Has('b')
	if r.client = it.targetClient; wait {
		r.client, r.item = it.client, it
	} else {
		r.flags |= jobNoWait
	}
	if args.Has('E') {
		r.flags |= jobStderr
	}
	line, given := args.Text(0)
	switch {
	case !given:
	case args.Has('C'):
		r.commands = it.prepare(0, wait, it.expand)
	default:
		ft := it.targetFormats(0)
		for i := 1; i < args.Len(); i++ {
			value, _ := args.Text(i)
			ft.add(strconv.Itoa(i), value)
		}
		r.line, r.hasLine = ft.expand(line), true
	}
	if args.Has('t') && t.pane != nil {
		r.pane = int64(t.pane.id)
	}
	if cwd, ok := args.Get('c'); ok {
		r.cwd = it.expand(cwd)
	} else {
		r.cwd = s.cwdOf(it.client, t.session)
	}
	if r.name != "" {
		s.shellRuns = append(s.shellRuns, r)
	}
	r.timer = s.after(delay, r.run)
	if wait {
		return resultWaitBackground
	}
	return resultNormal
}

// cancelShellRun ends the run-shell with a name that waits for its time.
func (s *server) cancelShellRun(name string) {
	i := slices.IndexFunc(s.shellRuns, func(r *shellRun) bool { return r.name == name })
	if i < 0 {
		return
	}
	r := s.shellRuns[i]
	r.timer.stop()
	r.end()
}

// end forgets the name and lets the command go on.
func (r *shellRun) end() {
	r.forget()
	if r.item != nil {
		r.item.proceed()
	}
}

func (r *shellRun) forget() {
	s := r.srv
	s.shellRuns = slices.DeleteFunc(slices.Clone(s.shellRuns), func(o *shellRun) bool { return o == r })
}

func (r *shellRun) run() {
	s := r.srv
	r.forget()
	switch {
	case r.commands != nil:
		s.runPrepared(r.commands, r.item, r.client)
	case r.hasLine:
		_, err := s.startJob(jobConfig{
			command: r.line, session: r.session, cwd: s.usableDir(r.cwd), flags: r.flags, completed: r.completed,
		})
		if err == nil {
			return
		}
		s.reportLater(r.item, r.client, "failed to run command: "+r.line)
	}
	r.end()
}

// prepared is an argument with commands that run later, with the client and the
// target of the command that has it.
type prepared struct {
	*cmdlang.Prepared
	parser *cmdlang.Parser
}

// prepare reads the argument at index. wait says that the command waits for the
// commands.
func (it *item) prepare(index int, wait bool, expand func(string) string) *prepared {
	s, c, t := it.srv, it.targetClient, it.target
	var from *item
	if wait {
		from = it
	}
	p := &prepared{Prepared: it.command.Prepare(index, "", expand), parser: s.parserFor(c, from)}
	p.parser.Expand = func(text string) string {
		at := t
		if !at.valid() {
			at = s.targetOfClient(c, 0)
		}
		ft := s.newFormats(c, from, formatNoJobs)
		ft.defaults(c, at.session, at.link, at.pane)
		return ft.expand(text)
	}
	return p
}

// list returns the commands, in which argv replaces the places of a template.
func (p *prepared) list(argv []string) (*cmdlang.List, error) {
	return p.Commands(p.parser, argv)
}

// reportLater shows an error of a command that ran before. The item is nil when
// nothing waits.
func (s *server) reportLater(it *item, c *client, text string) {
	switch {
	case it != nil:
		it.errorf("%s", text)
	case c != nil && c.session != nil:
		c.showMessage(message{delay: -1, ignoreStyles: true}, "%s", upperFirst(text))
	default:
		s.addMessage("message: %s", upperFirst(text)) // the client is gone
	}
}

// runPrepared runs commands after an item, or in the queue of a client when
// nothing waits. The client can be nil.
func (s *server) runPrepared(p *prepared, it *item, c *client) {
	list, err := p.list(nil)
	switch {
	case err != nil:
		s.reportLater(it, c, err.Error())
	case it != nil:
		it.insertAfter(s.commandItems(list, it.state))
	case c != nil:
		c.queue.append(s.commandItems(list, nil))
	default:
		s.queue.append(s.commandItems(list, nil))
	}
}

// completed shows the output of the program and how it ended.
func (r *shellRun) completed(j *job) {
	for line := range bytes.Lines(j.takeOutput()) {
		line, _, _ = bytes.Cut(bytes.TrimSuffix(line, []byte("\n")), []byte{0})
		r.print(string(line))
	}
	switch st := j.status; {
	case st.Signal != 0:
		r.print(fmt.Sprintf("'%s' terminated by signal %d", r.line, st.Signal))
	case st.Code != 0:
		r.print(fmt.Sprintf("'%s' returned %d", r.line, st.Code))
	}
	if r.item == nil {
		return
	}
	if c := r.item.client; c != nil && c.session == nil {
		c.exitStatus = shellStatus(j.status)
	}
	r.item.proceed()
}

// print shows a line of the output in the pane that the user named, or to the
// client.
func (r *shellRun) print(line string) {
	s := r.srv
	var p *pane
	if r.pane >= 0 {
		p = s.findPane(uint32(r.pane))
	}
	if p == nil {
		if r.item != nil {
			r.item.printf("%s", line)
			return
		}
		if c := r.client; c != nil && c.session != nil {
			p = c.session.current.window.active
		}
		if p == nil {
			p = s.anyTarget(0).pane
		}
		if p == nil {
			return
		}
	}
	if v := p.openView(); v != nil {
		v.add(line, true)
	}
}

func (it *item) cmdIfShell(args *cmdlang.Args) result {
	s := it.srv
	text, _ := args.Text(0)
	line := it.expand(text)
	if args.Has('F') {
		which := 1
		if line == "" || line[0] == '0' {
			if which = 2; args.Len() < 3 {
				return resultNormal
			}
		}
		list, err := it.prepare(which, false, nil).list(nil)
		if err != nil {
			return it.fail("%v", err)
		}
		it.insertAfter(s.commandItems(list, it.state))
		return resultNormal
	}
	c, wait := it.targetClient, (*item)(nil)
	if !args.Has('b') {
		c, wait = it.client, it
	}
	then := it.prepare(1, wait != nil, nil)
	var otherwise *prepared
	if args.Len() == 3 {
		otherwise = it.prepare(2, wait != nil, nil)
	}
	cwd := s.cwdOf(it.client, it.target.session)
	_, err := s.startJob(jobConfig{
		command: line, session: it.target.session, cwd: s.usableDir(cwd),
		completed: func(j *job) {
			chosen := then
			if j.status.Signal != 0 || j.status.Code != 0 {
				chosen = otherwise
			}
			if chosen != nil {
				s.runPrepared(chosen, wait, c)
			}
			if wait != nil {
				wait.proceed()
			}
		},
	})
	if err != nil {
		return it.fail("failed to run command: %s", line)
	}
	if wait != nil {
		return resultWaitBackground
	}
	return resultNormal
}
