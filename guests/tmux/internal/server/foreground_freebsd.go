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

// kernelProcess is struct kinfo_proc of sys/user.h.
type kernelProcess struct {
	size, _                int32        // layout
	_, _, _, _, _, _, _, _ uintptr      // args, paddr, addr, trace, text, fd, vm, wchan
	pid, _, _, _           int32        // ppid, group, terminalGroup
	_, _                   int32        // session, terminalSession
	_, _                   int16        // job
	_                      uint32       // oldDevice
	_                      [4][4]uint32 // signals
	_, _, _, _, _          uint32       // uid, ruid, svuid, rgid, svgid
	_, _                   int16        // groupCount
	_                      [16]uint32   // groups
	_                      uintptr      // virtual
	_, _, _, _, _          uintptr      // resident, swapped, textSize, dataSize, stack
	_, _                   uint16       // exit, account
	_, cpu, sleep, _, _    uint32       // percent, swapTime, copies
	_                      uint64       // runTime
	_, _                   unix.Timeval // start, childTime
	_, _                   uintptr      // flag, kernelFlag
	_                      int32        // traceFlag
	state, _, _, _         int8         // nice, lock, queue
	_, _                   uint8        // oldCPU, oldLastCPU
	_                      [17]byte     // thread
	_                      [9]byte      // waitMessage
	_                      [18]byte     // login
	_                      [9]byte      // lockName
	name                   [20]byte
	_                      [17]byte // emulation
	_                      [18]byte // loginClass
	_                      [4]byte  // moreThread
	_                      [38]byte
	_                      [2]int32
	_, _                   int32 // reaper, reaperTree
	device                 uint64
}

// The states of a process.
const (
	processIdle    = 1
	processRuns    = 2
	processStopped = 4
	processZombie  = 5
)

func processesOf(group int, device uint64) []process {
	var list []process
	b := readRecords[byte]("kern.proc.pgrp", group)
	for {
		var k kernelProcess
		if len(b) < int(unsafe.Sizeof(k)) {
			return list
		}
		copy(unsafe.Slice((*byte)(unsafe.Pointer(&k)), unsafe.Sizeof(k)), b)
		// Each record starts with its size, which is more than the part here.
		if int(k.size) < int(unsafe.Sizeof(k)) || int(k.size) > len(b) {
			return list
		}
		b = b[k.size:]
		if k.device != device {
			continue
		}
		name := unix.ByteSliceToString(k.name[:])
		list = append(list, process{
			pid: k.pid, cpu: k.cpu, sleep: k.sleep, name: name, tieBreaker: name,
			runnable: k.state == processRuns || k.state == processIdle,
			stopped:  k.state == processStopped || k.state == processZombie,
		})
	}
}

// openFilePath is the place of the path in struct kinfo_file.
const openFilePath = 368

// foregroundPath returns the directory of the program in front, or nothing.
func (p *pane) foregroundPath() string {
	group, ok := p.foregroundGroup()
	if !ok {
		return ""
	}
	b, err := unix.SysctlRaw("kern.proc.cwd", group)
	if err != nil || len(b) < openFilePath {
		return ""
	}
	return unix.ByteSliceToString(b[openFilePath:])
}
