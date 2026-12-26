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
	"unsafe"

	"golang.org/x/sys/unix"
)

// kernelProcess is the start of struct kinfo_proc of sys/sysctl.h. The kernel
// copies as much of it as a program asks for.
type kernelProcess struct {
	_          [12]uint64
	_, _, flag int32      // eflag, signal
	pid, _, _  int32      // ppid, session
	_, _       int32      // group, terminalGroup
	_, _, _, _ uint32     // uid, ruid, gid, rgid
	_          [16]uint32 // groups
	_, _       int16      // groupCount, job
	device     uint32
	cpu, _, _  uint32 // seconds, microsecs
	_          int32  // ticks
	_, _       uint32 // percent, swapTime
	sleep      uint32
	_          int32 // schedule
	_          [4]uint64
	_, _       int32     // traceFlag, hold
	_          [4]uint32 // signals
	state      int8
	_, _, _    uint8  // priority, user, nice
	_, _       uint16 // exit, account
	name       [24]byte
}

// The kinds of a request, the states of a process and a flag.
const (
	kernelTree       = 1  // CTL_KERN
	kernelProcessDir = 78 // KERN_PROC_CWD
	processByGroup   = 2  // KERN_PROC_PGRP

	processIdle    = 1
	processRuns    = 2
	processStopped = 4
	processDead    = 6
	processOnCPU   = 7

	processInterruptible = 0x80 // P_SINTR
)

// maxProcesses is how many records the server asks for at most.
const maxProcesses = 1 << 16

func processesOf(group int, device uint64) []process {
	var list []process
	size := int(unsafe.Sizeof(kernelProcess{}))
	for _, k := range readRecords[kernelProcess]("kern.proc", processByGroup, group, size, maxProcesses) {
		if k.device != uint32(device) {
			continue
		}
		name := unix.ByteSliceToString(k.name[:])
		list = append(list, process{
			pid: k.pid, cpu: k.cpu, sleep: k.sleep, name: name, tieBreaker: name,
			interruptible: k.flag&processInterruptible != 0,
			runnable:      k.state == processRuns || k.state == processIdle || k.state == processOnCPU,
			stopped:       k.state == processStopped || k.state == processDead,
		})
	}
	return list
}

// sysctl is the function of the package unix. Its exported functions accept
// only the names of a table, and the directory of a process is not in it. A
// system call without the C library is not possible on OpenBSD.
//
//go:linkname sysctl golang.org/x/sys/unix.sysctl
func sysctl(mib []int32, old *byte, oldlen *uintptr, value *byte, newlen uintptr) error

// foregroundPath returns the directory of the program in front, or nothing.
func (p *pane) foregroundPath() string {
	group, ok := p.foregroundGroup()
	if !ok {
		return ""
	}
	buf := make([]byte, 4*unix.PathMax)
	n := uintptr(len(buf))
	if err := sysctl([]int32{kernelTree, kernelProcessDir, int32(group)}, &buf[0], &n, nil, 0); err != nil {
		return ""
	}
	return unix.ByteSliceToString(buf[:n])
}
