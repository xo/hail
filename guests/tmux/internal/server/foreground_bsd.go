//go:build freebsd || openbsd || netbsd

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
	"cmp"
	"errors"
	"os"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// process is what tmux compares of a process.
type process struct {
	pid              int32
	runnable         bool
	stopped          bool
	interruptible    bool
	cpu, sleep       uint32
	name, tieBreaker string
}

func compareBool(a, b bool) int { return cmp.Compare(number(a), number(b)) }

// compareProcesses returns more than 0 when a is more likely the program that
// the user sees than b (cmp_procs).
func compareProcesses(a, b process) int {
	return cmp.Or(
		compareBool(a.runnable, b.runnable),
		compareBool(b.stopped, a.stopped),
		cmp.Compare(a.cpu, b.cpu),
		cmp.Compare(b.sleep, a.sleep),
		compareBool(a.interruptible, b.interruptible),
		strings.Compare(b.tieBreaker, a.tieBreaker),
		cmp.Compare(a.pid, b.pid),
	)
}

// foregroundName returns the name of the program in front, or nothing.
func (p *pane) foregroundName() string {
	st, err := os.Stat(p.ttyName)
	if err != nil {
		return ""
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok {
		return ""
	}
	group, ok := p.foregroundGroup()
	if !ok {
		return ""
	}
	list := processesOf(group, uint64(sys.Rdev)) //nolint:unconvert // the type depends on the system
	if len(list) == 0 {
		return ""
	}
	return slices.MaxFunc(list, compareProcesses).name
}

// readRecords returns the records that a sysctl gives. The list can grow
// between the question for its size and the answer, so it tries again.
func readRecords[T any](name string, args ...int) []T {
	for range 8 {
		b, err := unix.SysctlRaw(name, args...)
		if errors.Is(err, unix.ENOMEM) {
			continue
		}
		size := int(unsafe.Sizeof(*new(T)))
		if err != nil || len(b) < size {
			return nil
		}
		list := make([]T, len(b)/size)
		copy(unsafe.Slice((*byte)(unsafe.Pointer(&list[0])), len(list)*size), b)
		return list
	}
	return nil
}
