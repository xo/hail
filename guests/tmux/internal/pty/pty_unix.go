//go:build unix && !wasip2

package pty

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// Terminal is a pseudo-terminal with a program in it.
//
// Read its output until io.EOF while Wait runs. On macOS and the BSDs, a
// program does not end before somebody reads its output. The end of the
// program and the end of the output are two events, and either can come
// first. On Linux, a process that the program left keeps the output open.
type Terminal struct {
	leader *os.File
	name   string
	cmd    *exec.Cmd
}

// Start opens a pseudo-terminal and starts c in it. The program leads a new
// session, and the terminal is its controlling terminal.
func Start(c Command) (*Terminal, error) {
	fd, name, err := open()
	if err != nil {
		return nil, fmt.Errorf("opening a pseudo-terminal: %w", err)
	}
	// With this mode, Close ends a Read that waits.
	if err := unix.SetNonblock(fd, true); err != nil {
		_ = unix.Close(fd)
		return nil, fmt.Errorf("setting the mode of %s: %w", name, err)
	}
	t := &Terminal{leader: os.NewFile(uintptr(fd), name), name: name}
	if err := t.start(c); err != nil {
		_ = t.leader.Close()
		return nil, err
	}
	return t, nil
}

// start starts the program c in the terminal.
func (t *Terminal) start(c Command) error {
	follower, err := os.OpenFile(t.name, os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return fmt.Errorf("opening the terminal: %w", err)
	}
	defer func() { _ = follower.Close() }()
	// C tmux sets the modes in the child, between fork and exec. Go runs no
	// code there, so this sets them before the child exists.
	if err := setModes(follower, c); err != nil {
		return fmt.Errorf("setting the modes of %s: %w", t.name, err)
	}
	t.cmd = &exec.Cmd{
		Path: c.Path, Args: c.Args, Dir: c.Dir, Env: c.Env,
		Stdin: follower, Stdout: follower, Stderr: follower,
		SysProcAttr: &syscall.SysProcAttr{Setsid: true, Setctty: true},
	}
	if t.cmd.Env == nil {
		// Without this, exec.Cmd gives the environment of this process.
		t.cmd.Env = []string{}
	}
	if err := t.cmd.Start(); err != nil {
		return fmt.Errorf("starting %s: %w", c.Path, err)
	}
	return nil
}

// setModes sets the size and the modes of the terminal f. macOS sets no size
// through the leader before the follower is open.
func setModes(f *os.File, c Command) error {
	return control(f, func(fd int) error {
		if err := unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, winsize(c.Size)); err != nil {
			return fmt.Errorf("setting the size: %w", err)
		}
		modes, err := unix.IoctlGetTermios(fd, getTermios)
		if err != nil {
			return fmt.Errorf("reading the modes: %w", err)
		}
		modes.Iflag |= utf8Input
		if c.Erase != 0 {
			modes.Cc[unix.VERASE] = c.Erase
		}
		if err := unix.IoctlSetTermios(fd, setTermios, modes); err != nil {
			return fmt.Errorf("writing the modes: %w", err)
		}
		return nil
	})
}

// control calls fn with the descriptor of f and leaves the mode of f alone.
func control(f *os.File, fn func(fd int) error) error {
	raw, err := f.SyscallConn()
	if err != nil {
		return fmt.Errorf("reading the descriptor: %w", err)
	}
	var ferr error
	if err := raw.Control(func(fd uintptr) { ferr = fn(int(fd)) }); err != nil {
		// This is the only cause, and its error is private to package os.
		return fmt.Errorf("using the descriptor: %w", os.ErrClosed)
	}
	return ferr
}

func winsize(s Size) *unix.Winsize {
	return &unix.Winsize{Row: s.Rows, Col: s.Cols, Xpixel: s.XPixel, Ypixel: s.YPixel}
}

// Read reads output of the program. It returns io.EOF at its end.
func (t *Terminal) Read(b []byte) (int, error) {
	n, err := t.leader.Read(b)
	switch {
	case err == nil:
		return n, nil
	case errors.Is(err, io.EOF), errors.Is(err, unix.EIO):
		// Linux reports the end as EIO.
		return n, io.EOF
	}
	return n, fmt.Errorf("reading the terminal: %w", err)
}

// Write writes input of the program.
func (t *Terminal) Write(b []byte) (int, error) {
	n, err := t.leader.Write(b)
	if err != nil {
		return n, fmt.Errorf("writing to the terminal: %w", err)
	}
	return n, nil
}

// SetSize sets the size of the terminal. The program gets SIGWINCH.
func (t *Terminal) SetSize(s Size) error {
	err := control(t.leader, func(fd int) error {
		return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, winsize(s))
	})
	if err != nil {
		return fmt.Errorf("setting the size of %s: %w", t.name, err)
	}
	return nil
}

// Name returns the path of the terminal, such as /dev/pts/3.
func (t *Terminal) Name() string { return t.name }

// PID returns the process ID of the program.
func (t *Terminal) PID() int { return t.cmd.Process.Pid }

// Wait waits for the end of the program. Call it once.
func (t *Terminal) Wait() (Status, error) {
	err := t.cmd.Wait()
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) {
		return Status{}, fmt.Errorf("waiting for %s: %w", t.cmd.Path, err)
	}
	ws, ok := t.cmd.ProcessState.Sys().(syscall.WaitStatus)
	if ok && ws.Signaled() {
		return Status{Signal: int(ws.Signal())}, nil
	}
	return Status{Code: uint32(t.cmd.ProcessState.ExitCode())}, nil
}

// Close closes the terminal, and the program gets SIGHUP. It does not wait
// for the program.
func (t *Terminal) Close() error {
	if err := t.leader.Close(); err != nil {
		return fmt.Errorf("closing the terminal: %w", err)
	}
	return nil
}
