//go:build !wasip2

package proc

import (
	"bytes"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	// settleWait is the longest wait of SettleSignals.
	settleWait = 100 * time.Millisecond
	// settlePause is the time between two looks.
	settlePause = 20 * time.Microsecond
)

// SettleSignals waits until the handler ran for each signal of sigs that
// reached the process before the call. After that, a call of [signal.Stop]
// makes sure that os/signal sent them to their channels.
//
// A signal can be late in two places: the kernel holds it for the process, or
// a thread took it and did not run the handler to its end. On a busy host, a
// thread can wait a few milliseconds for a CPU in both. The file status of the
// process shows the first, and the file stat of a thread the second, because
// the handlers of Go and of TinyGo block the signal while they run.
//
// Every thread counts. The kernel gives a signal to the main thread first, but
// a program that sends one and then ends also causes SIGCHLD. The kernel can
// give that one to a second thread, which then takes the first signal too.
//
// A thread that sleeps with a signal blocked does not run a handler. It keeps
// the signal blocked, and nothing waits for it.
func SettleSignals(sigs ...syscall.Signal) {
	var want uint64
	for _, sig := range sigs {
		want |= 1 << (uint(sig) - 1)
	}
	if want == 0 {
		return
	}
	settle.mu.Lock()
	defer settle.mu.Unlock()
	// A signal goes from the process to a thread, and never back, so the
	// threads come second.
	deadline := time.Now().Add(settleWait)
	n, holds := settle.process(want)
	for holds && time.Now().Before(deadline) {
		time.Sleep(settlePause)
		n, holds = settle.process(want)
	}
	if n == 0 {
		return
	}
	for settle.find(n); !settle.wait(want, deadline); {
		// A thread ended, and a new one can hide behind the number.
		settle.find(-1)
	}
}

// settler holds the files that SettleSignals reads. They stay open, because
// to open one for each thread takes four times as long as to read it, and the
// shell calls SettleSignals after each program.
type settler struct {
	mu sync.Mutex
	// status is the file status of the process, and is open when opened is
	// true.
	status int
	opened bool
	// threads holds the file stat of each thread.
	threads map[string]int
	buf     [4096]byte
}

var settle settler

// process returns the number of the threads, and reports whether a signal of
// want waits in the kernel for the process and the main thread does not block
// it. The number is 0 when the system does not say it.
func (s *settler) process(want uint64) (int, bool) {
	if !s.opened {
		fd, err := unix.Open("/proc/self/status", unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			return 0, false
		}
		s.status, s.opened = fd, true
	}
	n, err := unix.Pread(s.status, s.buf[:], 0)
	if err != nil {
		return 0, false
	}
	return readSignalStatus(s.buf[:n], want)
}

// find opens the file of each new thread, unless n files are open already.
func (s *settler) find(n int) {
	if len(s.threads) == n {
		return
	}
	if s.threads == nil {
		s.threads = make(map[string]int)
	}
	for _, tid := range threadIDs() {
		if _, ok := s.threads[tid]; ok {
			continue
		}
		if fd, err := unix.Open("/proc/self/task/"+tid+"/stat", unix.O_RDONLY|unix.O_CLOEXEC, 0); err == nil {
			s.threads[tid] = fd
		}
	}
}

// wait waits until no thread runs a handler of a signal of want, or until
// deadline. It returns false when it found a thread that ended.
func (s *settler) wait(want uint64, deadline time.Time) bool {
	all := true
	for tid, fd := range s.threads {
		handles, err := s.handles(fd, want)
		for handles && time.Now().Before(deadline) {
			time.Sleep(settlePause)
			handles, err = s.handles(fd, want)
		}
		if err != nil {
			_ = unix.Close(fd)
			delete(s.threads, tid)
			all = false
		}
	}
	return all
}

// handles reports whether the thread with the file fd runs with a signal of
// want blocked, as in a handler. The error says that the thread ended.
func (s *settler) handles(fd int, want uint64) (bool, error) {
	n, err := unix.Pread(fd, s.buf[:], 0)
	if err == unix.EINTR {
		return true, nil
	}
	return err == nil && statHandles(s.buf[:n], want), err
}

// readSignalStatus is process for the text of the file status.
func readSignalStatus(b []byte, want uint64) (threads int, holds bool) {
	var pending, blocked uint64
	for line := range bytes.Lines(b) {
		name, value, _ := bytes.Cut(line, []byte(":"))
		switch string(name) {
		case "Threads":
			threads, _ = strconv.Atoi(string(bytes.TrimSpace(value)))
		case "ShdPnd":
			pending = signalMask(bytes.TrimSpace(value))
		case "SigBlk":
			blocked = signalMask(bytes.TrimSpace(value))
		}
	}
	return threads, pending&^blocked&want != 0
}

// threadIDs returns the identifiers of the threads of the process.
func threadIDs() []string {
	fd, err := unix.Open("/proc/self/task", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = unix.Close(fd) }()
	var tids []string
	buf := make([]byte, 4096)
	for {
		n, err := unix.Getdents(fd, buf)
		if err != nil || n <= 0 {
			return tids
		}
		_, _, tids = unix.ParseDirent(buf[:n], -1, tids)
	}
}

// statHandles is handles for the text of the file stat.
func statHandles(b []byte, want uint64) bool {
	// The second field is the name of the thread in parentheses, which can
	// hold any character. The state is the third field, and the signals 1 to
	// 31 that the thread blocks are the field 32, as a decimal number.
	const state, blocked = 0, 32 - 3
	fields := bytes.Fields(b[bytes.LastIndexByte(b, ')')+1:])
	if len(fields) <= blocked || len(fields[state]) != 1 || bytes.Contains([]byte("STtIZX"), fields[state]) {
		return false
	}
	n, _ := strconv.ParseUint(string(fields[blocked]), 10, 64)
	return n&want != 0
}

// signalMask reads a set of signals. MIPS has 128 signals, and the last 64
// bits hold the first ones.
func signalMask(b []byte) uint64 {
	if len(b) > 16 {
		b = b[len(b)-16:]
	}
	n, _ := strconv.ParseUint(string(b), 16, 64)
	return n
}
