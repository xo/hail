//go:build unix && !wasip2

package server

import (
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/guests/tmux/internal/term"
)

// terminalFile is the file of the terminal of a client. The server reads and
// writes it without a wait. A goroutine only waits until the file is ready, so
// the server knows at each moment what the terminal has.
type terminalFile struct {
	srv   *server
	file  *os.File
	raw   syscall.RawConn
	modes *term.Modes

	// readable and writable run on the goroutine of the server after
	// waitReadable and waitWritable.
	readable, writable func()
	reading, writing   bool
	closed             atomic.Bool
}

// newTerminalFile takes a copy of the descriptor of f. modes are the ones that
// the terminal has before the server changes them.
func newTerminalFile(s *server, f *os.File, modes *term.Modes, readable, writable func()) (terminalDevice, error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return nil, fmt.Errorf("reading the descriptor: %w", err)
	}
	fd := -1
	var ferr error
	if err := raw.Control(func(old uintptr) { fd, ferr = unix.FcntlInt(old, unix.F_DUPFD_CLOEXEC, 0) }); err != nil {
		return nil, fmt.Errorf("copying the descriptor: %w", err)
	}
	if ferr != nil {
		return nil, fmt.Errorf("copying the descriptor: %w", ferr)
	}
	// The os package only waits for a file that does not block when it starts.
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("changing the descriptor: %w", err)
	}
	t := &terminalFile{srv: s, file: os.NewFile(uintptr(fd), f.Name()), modes: modes, readable: readable, writable: writable}
	if t.raw, err = t.file.SyscallConn(); err != nil {
		_ = t.file.Close()
		return nil, fmt.Errorf("reading the descriptor: %w", err)
	}
	return t, nil
}

func (t *terminalFile) close() {
	t.closed.Store(true)
	_ = t.file.Close() // the server wrote all that matters
}

func (t *terminalFile) size() (term.Size, error) { return term.GetSize(t.file) } //nolint:wrapcheck // it says what failed

func (t *terminalFile) canSuspend() bool { return true }

func (t *terminalFile) original() (*term.Modes, error) { return term.Get(t.file) } //nolint:wrapcheck // the user reads its text

func (t *terminalFile) erase() byte { return t.modes.Erase() }

func (t *terminalFile) setRaw() error {
	err := t.setBlocking(false)
	if merr := t.modes.ForAttachedClient().Set(t.file); merr != nil {
		return errors.Join(err, merr)
	}
	return errors.Join(err, term.DropOutput(t.file))
}

func (t *terminalFile) restore() error { return t.modes.Set(t.file) } //nolint:wrapcheck // it says what failed

func (t *terminalFile) release() error { return t.setBlocking(true) }

// setBlocking changes the file for the other programs that have it.
func (t *terminalFile) setBlocking(on bool) error {
	var err error
	if cerr := t.raw.Control(func(fd uintptr) { err = unix.SetNonblock(int(fd), !on) }); cerr != nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("changing the descriptor: %w", err)
	}
	return nil
}

func (t *terminalFile) waitReadable() {
	if !t.reading {
		t.reading = true
		go t.wait(t.raw.Read, unix.POLLIN, func() { t.reading = false; t.readable() })
	}
}

func (t *terminalFile) waitWritable() {
	if !t.writing {
		t.writing = true
		go t.wait(t.raw.Write, unix.POLLOUT, func() { t.writing = false; t.writable() })
	}
}

// wait posts fn when the file is ready. It does nothing after the file closed.
func (t *terminalFile) wait(until func(func(uintptr) bool) error, events int16, fn func()) {
	ready := false
	err := until(func(fd uintptr) bool {
		ready = pollFile(int(fd), events, 0, nil)
		return ready
	})
	// The runtime cannot wait for each kind of terminal on each system.
	for err != nil && !ready && !t.closed.Load() {
		const step = 200 * time.Millisecond
		cerr := t.raw.Control(func(fd uintptr) { ready = pollFile(int(fd), events, step, nil) })
		if cerr != nil {
			return
		}
	}
	if ready && !t.closed.Load() {
		t.srv.post(func() {
			if !t.closed.Load() {
				fn()
			}
		})
	}
}

// pollFile reports whether a descriptor is ready, or has an error that a read
// or a write then tells. The wait also ends when wake is ready. It can be nil.
func pollFile(fd int, events int16, wait time.Duration, wake *os.File) bool {
	list := []unix.PollFd{{Fd: int32(fd), Events: events}} //nolint:gosec // a descriptor is small
	if wake != nil {
		list = append(list, unix.PollFd{Fd: int32(wake.Fd()), Events: unix.POLLIN}) //nolint:gosec // as above
	}
	n, err := unix.Poll(list, int(wait/time.Millisecond))
	if err != nil {
		return !errors.Is(err, unix.EINTR)
	}
	return n > 0 && list[0].Revents != 0
}

// read reads what is there. again says that there is nothing.
func (t *terminalFile) read(b []byte) (n int, again bool, err error) {
	return t.try(func(fd int) (int, error) { return unix.Read(fd, b) })
}

// write writes as much as the terminal takes. again says that it takes
// nothing now.
func (t *terminalFile) write(b []byte) (n int, again bool, err error) {
	if len(b) == 0 {
		return 0, false, nil
	}
	return t.try(func(fd int) (int, error) { return unix.Write(fd, b) })
}

func (t *terminalFile) try(fn func(int) (int, error)) (n int, again bool, err error) {
	cerr := t.raw.Control(func(fd uintptr) {
		for {
			if n, err = fn(int(fd)); !errors.Is(err, unix.EINTR) {
				return
			}
		}
	})
	switch {
	case cerr != nil:
		return 0, false, fmt.Errorf("using the terminal: %w", cerr)
	case errors.Is(err, unix.EAGAIN):
		return 0, true, nil
	case err != nil:
		return 0, false, fmt.Errorf("using the terminal: %w", err)
	}
	return n, false, nil
}

// writeNow writes b at once (tty_raw). It gives up when the terminal takes
// nothing for a short time.
func (t *terminalFile) writeNow(b []byte) {
	for tries := 0; tries < 5 && len(b) > 0; tries++ {
		n, _, err := t.write(b)
		if err != nil {
			return
		}
		if b = b[n:]; len(b) > 0 {
			time.Sleep(100 * time.Microsecond)
		}
	}
}
