package lsfd

import (
	"encoding/binary"
	"strconv"
	"strings"
)

// call is a system call that waits for descriptors.
type call int

const (
	callPoll call = iota + 1
	callSelect
)

// waitCalls gives the calls that wait for descriptors, by the number that each
// architecture has for them. The numbers come from the headers of the kernel,
// which are under the Linux-syscall-note.
var waitCalls = map[string]map[int]call{
	"amd64":   {7: callPoll, 271: callPoll, 23: callSelect, 270: callSelect},
	"386":     {168: callPoll, 309: callPoll, 414: callPoll, 142: callSelect, 308: callSelect, 413: callSelect},
	"arm":     {168: callPoll, 336: callPoll, 414: callPoll, 142: callSelect, 335: callSelect, 413: callSelect},
	"arm64":   {73: callPoll, 72: callSelect},
	"riscv64": {73: callPoll, 72: callSelect},
	"loong64": {73: callPoll, 72: callSelect},
	"ppc64le": {167: callPoll, 281: callPoll, 142: callSelect, 280: callSelect},
	"s390x":   {168: callPoll, 302: callPoll, 142: callSelect, 301: callSelect},
}

// maxWaits bounds the descriptors of one call. No process can have more open
// files than this, unless the system was told otherwise.
const maxWaits = 1 << 20

// polls adds the descriptors that t waits for in poll or select to t.waits.
func (g *gatherer) polls(t *task) {
	if g.probe == nil {
		return
	}
	name := "syscall"
	if tid := t.folder(); tid != 0 {
		name = "task/" + strconv.Itoa(tid) + "/syscall"
	}
	b, err := g.procs.ReadFile(t.pid, name)
	if err != nil {
		return
	}
	read := func(addr uint64, size int) []byte {
		b := make([]byte, size)
		n, _ := g.probe.ReadMemory(t.tid, addr, b)
		return b[:n]
	}
	for _, fd := range waits(g.probe.Arch(), string(b), read) {
		t.waits[fd] = true
	}
}

// waits returns the descriptors that a thread waits for on the architecture
// arch. text is its file syscall: the number of the call and its arguments. read
// reads its memory.
func waits(arch, text string, read func(addr uint64, size int) []byte) []int {
	f := strings.Fields(text)
	if len(f) < 5 {
		return nil
	}
	n, err := strconv.Atoi(f[0])
	if err != nil {
		return nil
	}
	var args [4]uint64
	for i := range args {
		if args[i], err = strconv.ParseUint(strings.TrimPrefix(f[i+1], "0x"), 16, 64); err != nil {
			return nil
		}
	}
	var fds []int
	switch waitCalls[arch][n] {
	case callPoll:
		// A struct pollfd has the descriptor, and two numbers of 16 bits.
		const size = 8
		b := read(args[0], int(min(args[1], maxWaits))*size)
		for ; len(b) >= size; b = b[size:] {
			if fd := int32(binary.NativeEndian.Uint32(b)); fd >= 0 {
				fds = append(fds, int(fd))
			}
		}
	case callSelect:
		count := int(min(args[0]&0xffffffff, maxWaits))
		word := 8
		if arch == "386" || arch == "arm" {
			word = 4
		}
		for _, addr := range args[1:] {
			if addr == 0 {
				continue
			}
			b := read(addr, (count+word*8-1)/(word*8)*word)
			for fd := 0; fd < count && fd/8 < len(b)/word*word; fd++ {
				w := b[fd/(word*8)*word:]
				var bits uint64
				if word == 8 {
					bits = binary.NativeEndian.Uint64(w)
				} else {
					bits = uint64(binary.NativeEndian.Uint32(w))
				}
				if bits>>(fd%(word*8))&1 != 0 {
					fds = append(fds, fd)
				}
			}
		}
	}
	return fds
}
