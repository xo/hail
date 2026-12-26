/*
 * Copyright (c) 2009 Nicholas Marriott <nicholas.marriott@gmail.com>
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

// This file translates cmd-pipe-pane.c of tmux (D107).

package server

import (
	"os"

	"github.com/xo/hail/guests/tmux/internal/cerr"
	"github.com/xo/hail/guests/tmux/internal/cmdlang"
)

// pipe is the command of pipe-pane.
type pipe struct {
	pid int
	// from has the output of the command, and to its input. They can be one
	// file. One that the command does not use is nil.
	from, to *os.File
	reader   *source
	writer   *stream
}

// write gives output of the pane to the command.
func (q *pipe) write(b []byte) {
	if q.writer == nil {
		return
	}
	q.writer.Write(b) //nolint:errcheck // a stream takes all
}

// isBusy reports whether the command has not taken all of the output.
func (q *pipe) isBusy() bool { return q != nil && q.writer != nil && q.writer.pending() != 0 }

// close closes the files of the command, which can go on. Output that it did not
// take is lost.
func (q *pipe) close() {
	if q == nil {
		return
	}
	q.reader.close()
	q.writer.close()
	for _, f := range []*os.File{q.from, q.to} {
		if f != nil {
			_ = f.Close() // it can be closed twice
		}
	}
}

func (it *item) cmdPipePane(args *cmdlang.Args) result {
	s, p := it.srv, it.target.pane
	if p.exited() {
		return it.fail("target pane has exited")
	}
	old := p.pipe
	if old != nil {
		old.close()
		if p.pipe = nil; p.canEnd() {
			s.destroyPane(p, true)
			return resultNormal
		}
	}
	line, _ := args.Text(0)
	if line == "" || args.Has('o') && old != nil {
		return resultNormal
	}
	in := args.Has('I')
	out := !in || args.Has('O')
	line = it.targetFormats(0).expandTime(line)
	q, process, err := s.startPipe(line, in, out)
	if err != nil {
		return it.fail("fork error: %s", cerr.Text(err))
	}
	go func() { _, _ = process.Wait() }() // nobody asks for the status
	q.pid = process.Pid
	p.pipe, p.piped = q, p.parsed

	alive := func() bool { return p.pipe == q && p.flags&paneDestroyed == 0 }
	ended := func(err error) {
		if alive() {
			p.logf("pipe ended: %v", err)
			q.close()
			p.pipe = nil
			p.checkEnd()
		}
	}
	if q.to != nil {
		q.writer = s.newStream(q.to, func() {
			if alive() {
				p.checkEnd()
			}
		}, ended)
	}
	if q.from != nil {
		q.reader = s.newSource(q.from, func(b []byte) {
			p.send(b)
			q.reader.resume()
			p.checkEnd()
		}, ended)
	}
	return resultNormal
}
