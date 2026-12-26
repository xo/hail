//go:build unix && !wasip2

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
	"syscall"

	"golang.org/x/sys/unix"
)

// startPipe starts the command of pipe-pane with one socket for its input and
// its output.
func (s *server) startPipe(line string, in, out bool) (*pipe, *os.Process, error) {
	ours, theirs, err := commandSocket()
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = theirs.Close() }()
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		_ = ours.Close()
		return nil, nil, fmt.Errorf("opening a file: %w", err)
	}
	defer func() { _ = null.Close() }()
	files := []*os.File{null, null, null}
	// As in C tmux, output of the pane goes to the socket with the flag -I too.
	// The command does not read it.
	q := &pipe{to: ours}
	if out {
		files[0] = theirs
	}
	if in {
		files[1], q.from = theirs, ours
	}
	process, err := os.StartProcess(s.systemShell(), []string{"sh", "-c", line}, &os.ProcAttr{
		Env: s.config.Env, Files: files, Sys: &syscall.SysProcAttr{Setpgid: true},
	})
	if err != nil {
		_ = ours.Close()
		return nil, nil, fmt.Errorf("starting a command: %w", err)
	}
	return q, process, nil
}

// commandSocket returns the two ends of a socket. The end of the server does not
// block, so that a close ends its reads and writes.
func commandSocket() (ours, theirs *os.File, err error) {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("making a socket: %w", err)
	}
	unix.CloseOnExec(fds[0])
	unix.CloseOnExec(fds[1])
	if err := unix.SetNonblock(fds[0], true); err != nil {
		_, _ = unix.Close(fds[0]), unix.Close(fds[1])
		return nil, nil, fmt.Errorf("changing a socket: %w", err)
	}
	return os.NewFile(uintptr(fds[0]), "pipe"), os.NewFile(uintptr(fds[1]), "command"), nil
}
