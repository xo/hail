//go:build linux && !wasip2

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

import (
	"bytes"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// foregroundName returns the name of the program in front, or nothing.
func (p *pane) foregroundName() string {
	group, ok := p.foregroundGroup()
	if !ok {
		return ""
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", group))
	if err != nil {
		return ""
	}
	name, _, _ := bytes.Cut(b, []byte{0})
	return string(name)
}

// foregroundPath returns the directory of the program in front, or nothing.
// When the program is gone, it is the one of the first program.
func (p *pane) foregroundPath() string {
	group, ok := p.foregroundGroup()
	if !ok {
		return ""
	}
	dir, err := os.Readlink(fmt.Sprintf("/proc/%d/cwd", group))
	if err == nil {
		return dir
	}
	if sid, ok := p.askTerminal(unix.TIOCGSID); ok {
		if dir, err = os.Readlink(fmt.Sprintf("/proc/%d/cwd", sid)); err == nil {
			return dir
		}
	}
	return ""
}
