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

package server

import "golang.org/x/sys/unix"

// askTerminal runs a request about the terminal of the pane.
func (p *pane) askTerminal(request uint) (int, bool) {
	if p.terminal == nil {
		return 0, false
	}
	conn, err := p.terminal.File().SyscallConn()
	if err != nil {
		return 0, false
	}
	var n int
	var failed error
	if err := conn.Control(func(fd uintptr) { n, failed = unix.IoctlGetInt(int(fd), request) }); err != nil || failed != nil {
		return 0, false
	}
	return n, true
}

// foregroundGroup returns the group of the program in front (tcgetpgrp).
func (p *pane) foregroundGroup() (int, bool) { return p.askTerminal(unix.TIOCGPGRP) }
