//go:build linux

package compat

// This file ports how src/execution.rs of brush-test-harness runs a case
// that sets pty, in run_command_with_pty. brush does it with the crates
// expectrl 0.9.0 and ptyprocess 0.5.0, and this file follows them where
// they change the answer.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// ptySupported is true where the harness can run a case on a
// pseudo-terminal.
const ptySupported = true

// The size of the terminal of a case, as ptyprocess sets it.
const (
	ptyCols = 80
	ptyRows = 24
)

// ptyExpectTimeout is how long one wait of a case waits when the case sets
// no timeout_in_seconds. It is the default of expectrl. brush gives the
// time limit of the case to each wait, and not to the case as a whole.
const ptyExpectTimeout = 10 * time.Second

// ptyExitGrace is how long runPty waits for the shell to end after the end
// of its output, before it sends SIGTERM, and again after SIGTERM, before it
// kills the session.
const ptyExitGrace = 2 * time.Second

// The lines of the input of a case that set pty. Every other line is text
// to type, sent with no line feed.
const (
	// ptyExpect starts a line that waits for the text after it.
	ptyExpect = "#expect:"
	// ptySend starts a line that sends the key named after it.
	ptySend = "#send:"
	// ptyExpectPrompt is a line that waits for the prompt.
	ptyExpectPrompt = "#expect-prompt"
)

// ptyPrompt is the prompt that #expect-prompt waits for. It is PS1 of
// BaseEnv.
const ptyPrompt = "test$ "

// ptyKeys holds the keys that a line #send: names, in lower case, as brush
// sends them. brush sends a line feed for Enter, where a terminal sends a
// carriage return. A key that is not here sends nothing.
var ptyKeys = map[string]string{
	"ctrl+c": "\x03",
	"ctrl+d": "\x04",
	"tab":    "\t",
	"enter":  "\n",
}

// The errors of expectrl, as it writes them. A failed wait puts one in the
// errors of the answer.
var (
	errExpectTimeout = errors.New("Reached a timeout for expect type of command")
	errExpectEOF     = errors.New("EOF was reached; the read may successed later")
)

// runPty runs a case on a new pseudo-terminal, which is the controlling
// terminal of a new session that the shell leads. It goes through the input
// of the case line by line: it types text, sends keys and waits for text, as
// the lines say. Then it waits for the shell to close the terminal. Each
// wait ends at the time limit of the case.
//
// The output of the answer is all that the shell wrote to the terminal, the
// echo of what was typed among it, cleaned by Readable. A wait that fails
// ends the case: the answer then has the exit status 1, the output up to
// then, and the error in place of the errors, as in brush. Otherwise the
// errors are empty, because the terminal carries both outputs.
func runPty(cmd *exec.Cmd, c *Case) (GoldenCase, error) {
	timeout := ptyExpectTimeout
	if c.TimeoutInSeconds != 0 {
		timeout = time.Duration(c.TimeoutInSeconds) * time.Second
	}
	leader, follower, err := openPty()
	if err != nil {
		return GoldenCase{}, err
	}
	defer unix.Close(leader)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = follower, follower, follower
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	err = cmd.Start()
	follower.Close()
	if err != nil {
		return GoldenCase{}, err
	}
	pid := cmd.Process.Pid
	t := &ptyTerm{fd: leader, timeout: timeout}
	out, failed := t.play(c)
	if !failed {
		// The shell closed the terminal. brush sends SIGTERM to a shell
		// that has not ended yet, and waits. A shell that closed the
		// terminal is often still in the middle of its exit, so runPty
		// first gives it ptyExitGrace.
		exited := waitExited(pid)
		select {
		case <-exited:
		case <-time.After(ptyExitGrace):
			_ = unix.Kill(pid, unix.SIGTERM)
			select {
			case <-exited:
			case <-time.After(ptyExitGrace):
			}
		}
	}
	killSession(pid)
	err = cmd.Wait()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		return GoldenCase{}, err
	}
	if !failed {
		setStatus(&out, cmd.ProcessState)
	}
	out.Stdout = Readable(t.log)
	return out, nil
}

// openPty opens a pseudo-terminal of ptyCols by ptyRows, with the settings
// that Linux gives a new one. It returns the descriptor of the leader side,
// in non-blocking mode, and the follower side as a file for the shell.
func openPty() (int, *os.File, error) {
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, nil, fmt.Errorf("opening /dev/ptmx: %w", err)
	}
	fail := func(what string, err error) (int, *os.File, error) {
		_ = unix.Close(fd)
		return -1, nil, fmt.Errorf("%s: %w", what, err)
	}
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		return fail("unlocking the pseudo-terminal", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		return fail("reading the number of the pseudo-terminal", err)
	}
	ws := &unix.Winsize{Row: ptyRows, Col: ptyCols}
	if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, ws); err != nil {
		return fail("setting the size of the terminal", err)
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		return fail("setting non-blocking mode", err)
	}
	name := "/dev/pts/" + strconv.Itoa(n)
	ffd, err := unix.Open(name, unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		return fail("opening "+name, err)
	}
	return fd, os.NewFile(uintptr(ffd), name), nil
}

// ptyTerm is the leader side of the terminal of a case.
type ptyTerm struct {
	fd      int
	timeout time.Duration
	// log holds every byte that was read, and pending the bytes that no
	// wait has used yet.
	log, pending []byte
	// eof is true when the shell closed the terminal.
	eof bool
}

// play goes through the input of the case, and then waits for the shell to
// close the terminal. It returns the answer so far, and true when a wait or
// a write failed.
func (t *ptyTerm) play(c *Case) (GoldenCase, bool) {
	fail := func(format string, args ...any) (GoldenCase, bool) {
		return GoldenCase{ExitCode: 1, Stderr: Text(fmt.Sprintf(format, args...))}, true
	}
	if c.Stdin != nil {
		for line := range strings.Lines(*c.Stdin) {
			// As lines() of Rust, which brush uses, drops "\n" and "\r\n".
			line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			switch {
			case strings.HasPrefix(line, ptyExpect):
				want := strings.TrimPrefix(line, ptyExpect)
				if err := t.expect(want); err != nil {
					return fail("failed to expect '%s': %v", want, err)
				}
			case strings.HasPrefix(line, ptySend):
				key := ptyKeys[strings.ToLower(strings.TrimPrefix(line, ptySend))]
				if err := t.send(key); err != nil {
					return fail("failed to send '%s': %v", line, err)
				}
			case strings.TrimSpace(line) == ptyExpectPrompt:
				if err := t.expect(ptyPrompt); err != nil {
					return fail("failed to expect prompt: %v", err)
				}
			default:
				if err := t.send(line); err != nil {
					return fail("failed to send '%s': %v", line, err)
				}
			}
		}
	}
	if err := t.expectEOF(); err != nil {
		return fail("failed to expect EOF: %v", err)
	}
	return GoldenCase{}, false
}

// expect waits until the output that no wait has used holds want, and then
// uses the output up to the end of want. It fails after the timeout, and
// when the shell closes the terminal before want comes. As in expectrl, an
// empty want matches only when some output is pending.
func (t *ptyTerm) expect(want string) error {
	return t.wait(func() bool {
		if len(t.pending) == 0 {
			return false
		}
		i := bytes.Index(t.pending, []byte(want))
		if i < 0 {
			return false
		}
		t.pending = t.pending[i+len(want):]
		return true
	})
}

// expectEOF waits until the shell closes the terminal, and uses all the
// output. It fails after the timeout.
func (t *ptyTerm) expectEOF() error {
	return t.wait(func() bool {
		if !t.eof {
			return false
		}
		t.pending = nil
		return true
	})
}

// wait reads the output until match reports true. It fails after the
// timeout, and when the shell closed the terminal and match still reports
// false.
func (t *ptyTerm) wait(match func() bool) error {
	stop := time.Now().Add(t.timeout)
	for {
		if err := t.readAvailable(); err != nil {
			return err
		}
		if match() {
			return nil
		}
		if t.eof {
			return errExpectEOF
		}
		left := time.Until(stop)
		if left <= 0 {
			return errExpectTimeout
		}
		if err := t.poll(unix.POLLIN, left); err != nil {
			return err
		}
	}
}

// readAvailable reads all the output that is there now. Linux fails the read
// with EIO when the last follower side closed.
func (t *ptyTerm) readAvailable() error {
	buf := make([]byte, 4096)
	for !t.eof {
		n, err := unix.Read(t.fd, buf)
		switch {
		case n > 0:
			t.log = append(t.log, buf[:n]...)
			t.pending = append(t.pending, buf[:n]...)
		case errors.Is(err, unix.EAGAIN):
			return nil
		case errors.Is(err, unix.EINTR):
		case err == nil, errors.Is(err, unix.EIO):
			t.eof = true
		default:
			return fmt.Errorf("IO error %w", err)
		}
	}
	return nil
}

// send writes text to the terminal, as typed. The kernel holds what the
// shell does not read yet, so a write waits only when that buffer is full,
// and at most for the timeout.
func (t *ptyTerm) send(text string) error {
	b := []byte(text)
	stop := time.Now().Add(t.timeout)
	for len(b) > 0 {
		n, err := unix.Write(t.fd, b)
		if n > 0 {
			b = b[n:]
		}
		switch {
		case err == nil, errors.Is(err, unix.EINTR):
		case errors.Is(err, unix.EAGAIN):
			left := time.Until(stop)
			if left <= 0 {
				return errExpectTimeout
			}
			if err := t.poll(unix.POLLOUT, left); err != nil {
				return err
			}
		default:
			return fmt.Errorf("IO error %w", err)
		}
	}
	return nil
}

// poll waits until the terminal is ready for events, or until wait passes.
func (t *ptyTerm) poll(events int16, wait time.Duration) error {
	fds := []unix.PollFd{{Fd: int32(t.fd), Events: events}}
	ms := int(wait / time.Millisecond)
	if ms < 1 {
		ms = 1
	}
	if _, err := unix.Poll(fds, ms); err != nil && !errors.Is(err, unix.EINTR) {
		return fmt.Errorf("IO error %w", err)
	}
	return nil
}
