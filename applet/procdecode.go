package applet

import (
	"encoding/binary"
	"time"
)

// This file and the files procdecode_*.go turn the structures that the
// calls of a system return into the types of hostprocs.go. Each structure
// is a table of offsets, and not a Go struct, so that the code builds and
// its tests run on every system. The offsets hold for the systems with
// pointers of 64 bits. amd64 and arm64 have the same ones, because each
// field sits at a multiple of its size on both.

// record is the bytes of a structure of C, in the byte order of the
// machine. A read past its end gives 0, so that a short structure of
// another release cannot stop an applet.
type record []byte

// at returns the n bytes of r at the offset off, or nil.
func (r record) at(off, n int) []byte {
	if off < 0 || n < 0 || off > len(r) || n > len(r)-off {
		return nil
	}
	return r[off : off+n]
}

// u8, u16, u32 and u64 return the unsigned number at the offset off.
func (r record) u8(off int) uint8 {
	if b := r.at(off, 1); b != nil {
		return b[0]
	}
	return 0
}

func (r record) u16(off int) uint16 {
	if b := r.at(off, 2); b != nil {
		return binary.NativeEndian.Uint16(b)
	}
	return 0
}

func (r record) u32(off int) uint32 {
	if b := r.at(off, 4); b != nil {
		return binary.NativeEndian.Uint32(b)
	}
	return 0
}

func (r record) u64(off int) uint64 {
	if b := r.at(off, 8); b != nil {
		return binary.NativeEndian.Uint64(b)
	}
	return 0
}

// i32 returns the signed number of 32 bits at the offset off, such as an
// ID of a process.
func (r record) i32(off int) int {
	return int(int32(r.u32(off)))
}

// id returns the ID of a user or a group at the offset off.
func (r record) id(off int) int {
	return int(r.u32(off))
}

// text returns the string of at most n bytes at the offset off, up to its
// first NUL.
func (r record) text(off, n int) string {
	if off < 0 || off >= len(r) {
		return ""
	}
	return cText(r[off:min(off+n, len(r))])
}

// cText returns the bytes of b up to the first NUL.
func cText(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

// timeval returns the struct timeval at the offset off, whose seconds have
// 64 bits. The microseconds have 32 bits on NetBSD and macOS, and 64 on
// FreeBSD, where the first 32 hold them on amd64 and arm64.
func (r record) timeval(off int) time.Duration {
	return seconds(r.u64(off), uint64(r.u32(off+8)))
}

// timeval32 returns the pair of seconds and microseconds of 32 bits at the
// offset off.
func (r record) timeval32(off int) time.Duration {
	return seconds(uint64(r.u32(off)), uint64(r.u32(off+4)))
}

// maxSeconds is the largest number of seconds that a time.Duration holds.
const maxSeconds = 1<<63/uint64(time.Second) - 1

// seconds returns sec seconds and usec microseconds. A number that does not
// fit gives 0.
func seconds(sec, usec uint64) time.Duration {
	if sec > maxSeconds || usec >= 1e6 {
		return 0
	}
	return time.Duration(sec)*time.Second + time.Duration(usec)*time.Microsecond
}

// epoch returns the time d after 1970, or the zero time when d is 0.
func epoch(d time.Duration) time.Time {
	if d == 0 {
		return time.Time{}
	}
	return time.Unix(0, int64(d))
}

// number returns the number that a sysctl gives in 4 or in 8 bytes.
func number(b []byte) uint64 {
	switch r := record(b); len(b) {
	case 4:
		return uint64(r.u32(0))
	case 8:
		return r.u64(0)
	}
	return 0
}

// loads returns the averages of the load of struct loadavg, which FreeBSD,
// NetBSD, OpenBSD and macOS share: three numbers of 32 bits, and a long that
// divides them.
func loads(b []byte) (av [3]float64) {
	// The long has 4 bytes on a system of 32 bits.
	if len(b) <= 16 {
		return av
	}
	r, scale := record(b), number(b[16:])
	if scale == 0 {
		return av
	}
	for i := range av {
		av[i] = float64(r.u32(4*i)) / float64(scale)
	}
	return av
}

// The states of a processor in kern.cp_time of FreeBSD and NetBSD.
const (
	cpUser = iota
	cpNice
	cpSys
	cpIntr
	cpIdle
	cpStates
)

// cpTimes returns the times of the processors in b, which holds five
// numbers of 64 bits for each. hz is the number of their ticks in a second.
func cpTimes(b []byte, hz int) []cpuTimes {
	if hz <= 0 {
		hz = 100
	}
	r := record(b)
	var cpus []cpuTimes
	for off := 0; off+cpStates*8 <= len(b); off += cpStates * 8 {
		t := func(state int) uint64 {
			n, h := r.u64(off+8*state), uint64(hz)
			return n/h*100 + n%h*100/h
		}
		cpus = append(cpus, cpuTimes{user: t(cpUser), nice: t(cpNice), system: t(cpSys), idle: t(cpIdle), irq: t(cpIntr)})
	}
	return cpus
}

// protection returns the permissions of a map as Linux shows them. The BSD
// systems and macOS give the bits 1, 2 and 4 for read, write and execute.
func protection(bits uint32, shared bool) string {
	b := []byte("---p")
	for i, c := range []byte("rwx") {
		if bits&(1<<i) != 0 {
			b[i] = c
		}
	}
	if shared {
		b[3] = 's'
	}
	return string(b)
}

// pages returns the bytes of n pages of size bytes. A count that is wrong,
// such as a count below 0, gives 0.
func pages(n uint64, size uint64) uint64 {
	if size != 0 && n > 1<<62/size {
		return 0
	}
	return n * size
}
