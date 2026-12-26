/*
 * Copyright (c) 2011 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates the jobs of format.c of tmux (D107).

package format

import (
	"bytes"
	"cmp"
	"slices"
	"strings"
	"time"
)

const (
	// maxOutput is the longest line of a job that is kept. C has no such limit.
	maxOutput = 1 << 20
	// keepJob is how long the output of a job stays after its last run.
	keepJob = 3600
)

// Jobs are the commands of #() that one client runs, or the server for the
// formats without a client. It keeps the last line of the output of each, and
// runs a command at most once in a second.
type Jobs struct {
	run    func(command string, out *Output) (stop func(), ok bool)
	redraw func()
	jobs   map[jobKey]*job
}

type jobKey struct {
	tag     uint32
	command string
}

type job struct {
	expanded string
	known    bool

	// last is the second of the last run, or of the last redraw.
	last int64
	// out is the last line. It has no use before hasOut.
	out     string
	hasOut  bool
	updated bool
	// status says that a status line shows the output.
	status bool

	// running is where the output of the running command goes, or nil.
	running *Output
	stop    func()
}

// NewJobs returns an empty set of jobs. run starts a shell command, sends what
// it prints to out and closes out at its end. It must not write to out before
// it returns. stop ends the command. run reports false when the command did
// not start. redraw draws the status line of the client again, and is nil
// without a client.
func NewJobs(run func(command string, out *Output) (stop func(), ok bool), redraw func()) *Jobs {
	return &Jobs{run: run, redraw: redraw, jobs: map[jobKey]*job{}}
}

// Output takes the output of one run of a command. It ignores what comes after
// the end of the job.
type Output struct {
	jobs *Jobs
	job  *job
	now  func() time.Time
	rest []byte
}

// Write takes the next part of the output. It returns len(p) and no error.
func (o *Output) Write(p []byte) (int, error) {
	if o.job.running != o {
		return len(p), nil
	}
	o.rest = append(o.rest, p...)
	line, ok := "", false
	for {
		next, more := o.line()
		if !more {
			break
		}
		line, ok = next, true
	}
	if len(o.rest) > maxOutput {
		o.rest = o.rest[:maxOutput]
	}
	if !ok {
		return len(p), nil
	}

	j := o.job
	j.updated = true
	j.out, j.hasOut = line, true
	if now := o.now().Unix(); j.status && j.last != now {
		o.jobs.draw()
		j.last = now
	}
	return len(p), nil
}

// line takes one line from the rest. A sequence of newlines and carriage
// returns ends it.
func (o *Output) line() (string, bool) {
	i := bytes.IndexAny(o.rest, "\r\n")
	if i < 0 {
		return "", false
	}
	line := cut(string(o.rest[:i]))
	o.rest = bytes.TrimLeft(o.rest[i:], "\r\n")
	return line, true
}

// Close ends the job. A last line without a newline counts too. It returns no
// error.
func (o *Output) Close() error {
	j := o.job
	if j.running != o {
		return nil
	}
	j.running, j.stop = nil, nil
	line := cut(string(o.rest))
	o.rest = nil
	if line != "" || !j.updated {
		j.out, j.hasOut = line, true
	}
	if j.status {
		o.jobs.draw()
		j.status = false
	}
	return nil
}

func (js *Jobs) draw() {
	if js.redraw != nil {
		js.redraw()
	}
}

// end stops the command of a job, if it runs.
func (j *job) end() {
	if j.running == nil {
		return
	}
	stop := j.stop
	j.running, j.stop = nil, nil
	if stop != nil {
		stop()
	}
}

// get returns the last output of a command, and runs it when that is due. Both
// the command and its output are formats, but neither can run a job.
func (js *Jobs) get(s *state, command string) string {
	key := jobKey{s.tree.Tag, command}
	j := js.jobs[key]
	if j == nil {
		j = &job{}
		js.jobs[key] = j
	}

	next := *s
	next.flags = next.flags&^withTime | withoutJobs | withoutAnimation
	expanded := next.expand(command)
	force := j.running == nil && s.tree.Flags&Force != 0
	if !j.known || expanded != j.expanded {
		j.expanded, j.known = expanded, true
		force = true
	}

	clock := s.tree.engine.now
	now := clock().Unix()
	if force {
		j.end()
	}
	if force || j.running == nil && j.last != now {
		out := &Output{jobs: js, job: j, now: clock}
		if stop, ok := js.run(expanded, out); ok {
			j.running, j.stop = out, stop
		} else {
			j.out, j.hasOut = "<'"+command+"' didn't start>", true
		}
		j.last = now
		j.updated = false
	} else if j.running != nil && now-j.last > 1 && !j.hasOut {
		j.out, j.hasOut = "<'"+command+"' not ready>", true
	}

	if s.tree.Flags&Status != 0 {
		j.status = true
	}
	return next.expand(j.out)
}

// Tidy forgets the jobs that did not run in the last hour, and stops their
// commands. The server calls it once in an hour.
func (js *Jobs) Tidy(now time.Time) {
	js.remove(func(j *job) bool {
		return j.last <= now.Unix() && now.Unix()-j.last >= keepJob
	})
}

// Close stops and forgets every job. The server calls it when the client goes
// away.
func (js *Jobs) Close() {
	js.remove(func(*job) bool { return true })
}

func (js *Jobs) remove(old func(*job) bool) {
	keys := make([]jobKey, 0, len(js.jobs))
	for key, j := range js.jobs {
		if old(j) {
			keys = append(keys, key)
		}
	}
	slices.SortFunc(keys, func(a, b jobKey) int {
		return cmp.Or(cmp.Compare(a.tag, b.tag), strings.Compare(a.command, b.command))
	})
	for _, key := range keys {
		j := js.jobs[key]
		delete(js.jobs, key)
		j.end()
	}
}
