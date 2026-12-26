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
	"fmt"
	"os"
)

// startPipe starts the command of pipe-pane with a pipe for its input and one
// for its output.
func (s *server) startPipe(line string, in, out bool) (*pipe, *os.Process, error) {
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("opening a file: %w", err)
	}
	theirs := []*os.File{null}
	defer func() {
		for _, f := range theirs {
			_ = f.Close()
		}
	}()
	files := []*os.File{null, null, null}
	q := &pipe{}
	if out {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, nil, fmt.Errorf("making a pipe: %w", err)
		}
		files[0], q.to = r, w
		theirs = append(theirs, r)
	}
	if in {
		r, w, err := os.Pipe()
		if err != nil {
			q.close()
			return nil, nil, fmt.Errorf("making a pipe: %w", err)
		}
		files[1], q.from = w, r
		theirs = append(theirs, w)
	}
	process, err := os.StartProcess(s.systemShell(), []string{"sh", "-c", line}, &os.ProcAttr{
		Env: s.config.Env, Files: files, Sys: jobAttributes(),
	})
	if err != nil {
		q.close()
		return nil, nil, fmt.Errorf("starting a command: %w", err)
	}
	return q, process, nil
}
