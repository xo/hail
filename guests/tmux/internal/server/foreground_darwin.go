/*
 * Copyright (c) 2009 Joshua Elsasser <josh@elsasser.org>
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
	"unsafe"

	"golang.org/x/sys/unix"
)

// The values and the layouts of proc_pidinfo, from sys/proc_info.h. The library
// has no other way to call it without cgo.
const (
	procInfoCall      = 336 // SYS_proc_info
	procCallPIDInfo   = 2
	procShortInfo     = 13
	procShortInfoSize = 64
	procShortInfoName = 16
	procPaths         = 9
	procPathsSize     = 2352
	procPathsDir      = 152

	getSession = 0x40047463 // TIOCGSID
)

// processInfo fills buf with a kind of data about a process, all of it.
func processInfo(pid, kind int, buf []byte) bool {
	n, _, errno := unix.Syscall6(procInfoCall, procCallPIDInfo, uintptr(pid), uintptr(kind), 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return errno == 0 && int(n) == len(buf)
}

// foregroundName returns the name of the program in front, or nothing.
func (p *pane) foregroundName() string {
	group, ok := p.foregroundGroup()
	if !ok {
		return ""
	}
	var buf [procShortInfoSize]byte
	if !processInfo(group, procShortInfo, buf[:]) {
		return ""
	}
	return unix.ByteSliceToString(buf[procShortInfoName:][:16])
}

// foregroundPath returns the directory of the program in front, or nothing.
// When the program is gone, it is the one of the first program.
func (p *pane) foregroundPath() string {
	group, ok := p.foregroundGroup()
	if !ok {
		return ""
	}
	var buf [procPathsSize]byte
	if !processInfo(group, procPaths, buf[:]) {
		if group, ok = p.askTerminal(getSession); !ok || !processInfo(group, procPaths, buf[:]) {
			return ""
		}
	}
	return unix.ByteSliceToString(buf[procPathsDir:][:unix.PathMax])
}
