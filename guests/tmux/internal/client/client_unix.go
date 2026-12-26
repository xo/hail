//go:build unix && !wasip2

package client

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/guests/tmux/internal/cerr"
	"github.com/xo/hail/guests/tmux/internal/flags"
	"github.com/xo/hail/guests/tmux/internal/imsg"
	"github.com/xo/hail/guests/tmux/internal/proto"
)

// nonblock lets the open of a named pipe return at once.
const nonblock = syscall.O_NONBLOCK

// dropped are the signals that tmux ignores. The client catches them and does
// nothing, because Go cannot take back signal.Ignore, and the program that exec
// starts would then ignore them too.
var dropped = []os.Signal{syscall.SIGPIPE, syscall.SIGTSTP, syscall.SIGTTIN, syscall.SIGTTOU, syscall.SIGQUIT}

// watchSignals turns the signals of tmux into events.
func (c *client) watchSignals() func() {
	drop := make(chan os.Signal, 1)
	signal.Notify(drop, dropped...)
	ch := make(chan os.Signal, 16)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGHUP, syscall.SIGCONT, syscall.SIGTERM, syscall.SIGWINCH,
		syscall.SIGUSR1, syscall.SIGUSR2)
	end := make(chan struct{})
	go func() {
		for {
			select {
			case s := <-ch:
				c.events <- s
			case <-end:
				return
			}
		}
	}()
	return func() { signal.Stop(ch); signal.Stop(drop); close(end) }
}

func (c *client) handleSignal(s os.Signal) {
	c.Log.Printf("signal: %v", s)
	if !c.attached {
		control := c.Flags&flags.Control != 0
		switch {
		case s == syscall.SIGINT && control:
		case s == syscall.SIGINT, s == syscall.SIGTERM, s == syscall.SIGHUP:
			if !control {
				c.status = 1
			}
			c.done = true
		}
		return
	}
	switch s {
	case syscall.SIGHUP:
		c.reason, c.status = reasonLostTTY, 1
		c.send(proto.TypeExiting, nil)
	case syscall.SIGTERM:
		if !c.suspended {
			c.reason = reasonTerminated
		}
		c.status = 1
		c.send(proto.TypeExiting, nil)
	case syscall.SIGWINCH:
		c.send(proto.TypeResize, nil)
	case syscall.SIGCONT:
		c.send(proto.TypeWakeup, nil)
		c.suspended = false
	}
}

// suspend stops this process. tmux uses SIGTSTP here. Go keeps its handler for
// that signal, even after signal.Reset, so SIGTSTP stops nothing. The shell
// gives the status 147 for this signal and 148 for the other one.
func (c *client) suspend() { _ = syscall.Kill(os.Getpid(), syscall.SIGSTOP) }

// lock runs the command that locks the terminal, and waits for its end.
func (c *client) lock(command string) {
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.Env = c.Stdin, c.Stdout, c.Stderr, c.Env
	if err := cmd.Run(); err != nil {
		c.Log.Printf("lock: %v", err)
	}
}

// waitForInput waits for input when err says that there is none now. The server
// turns off the blocking mode of the files, and this process shares them.
func waitForInput(f *os.File, err error) bool {
	if !errors.Is(err, syscall.EAGAIN) {
		return false
	}
	raw, err := f.SyscallConn()
	if err != nil {
		return false
	}
	var failed error
	err = raw.Control(func(fd uintptr) {
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
		for {
			if _, failed = unix.Poll(fds, -1); !errors.Is(failed, unix.EINTR) {
				return
			}
		}
	})
	return err == nil && failed == nil
}

// restoreStreams turns the blocking mode on again for the next program.
func (c *client) restoreStreams() {
	for _, f := range []*os.File{c.Stdin, c.Stdout, c.Stderr} {
		if f == nil {
			continue
		}
		if raw, err := f.SyscallConn(); err == nil {
			_ = raw.Control(func(fd uintptr) { _ = unix.SetNonblock(int(fd), false) })
		}
	}
}

func hangUpParent() {
	if pid := os.Getppid(); pid > 1 {
		_ = syscall.Kill(pid, syscall.SIGHUP)
	}
}

// exec becomes the shell that runs command. It returns only when that fails.
func (c *client) exec(shell, command string) int {
	name := filepath.Base(shell)
	if c.Flags&flags.Login != 0 {
		name = "-" + name
	}
	vars := make([]string, 0, len(c.Env)+1)
	for _, v := range c.Env {
		if !strings.HasPrefix(v, "SHELL=") {
			vars = append(vars, v)
		}
	}
	vars = append(vars, "SHELL="+shell)
	// The three files go to the descriptors 0 to 2, in case the caller gave
	// others.
	for i, f := range []*os.File{c.Stdin, c.Stdout, c.Stderr} {
		if fd := int(f.Fd()); fd != i {
			_ = unix.Dup2(fd, i)
		}
	}
	c.restoreStreams()
	err := syscall.Exec(shell, []string{name, "-c", command}, vars)
	c.Log.Printf("fatal: %s: execl failed", cerr.Text(err))
	return 1
}

// sendTerminal passes the standard input and output to the server.
func (c *client) sendTerminal() {
	for _, s := range []struct {
		t proto.Type
		f *os.File
	}{{proto.TypeIdentifyStdin, c.Stdin}, {proto.TypeIdentifyStdout, c.Stdout}} {
		if err := c.peer.Send(s.t, nil, s.f); err != nil {
			c.Log.Printf("%v", err)
		}
	}
}

// lockServer takes the lock that lets one client start the server. It returns
// again when another client held the lock, which can have started it.
func (c *client) lockServer() (lock *os.File, again bool) {
	f, err := os.OpenFile(c.SocketPath+".lock", os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		c.Log.Printf("open failed: %v", err)
		return nil, false
	}
	err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if !errors.Is(err, unix.EWOULDBLOCK) {
		return f, false
	}
	for errors.Is(unix.Flock(int(f.Fd()), unix.LOCK_EX), unix.EINTR) {
	}
	_ = f.Close()
	return nil, true
}

func (c *client) dial() (*imsg.Conn, error) {
	if c.SocketPath == "" {
		return nil, syscall.ECONNREFUSED // Go does not connect to it
	}
	if len(c.SocketPath) >= len(unix.RawSockaddrUnix{}.Path) {
		return nil, syscall.ENAMETOOLONG
	}
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: c.SocketPath, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("connecting to the server: %w", err)
	}
	return imsg.NewConn(conn), nil
}

// connect returns a connection to the server, and starts one when the command
// can do so.
func (c *client) connect() (*imsg.Conn, error) {
	if c.Activated {
		return c.StartServer(nil)
	}
	var lock *os.File
	defer func() {
		if lock != nil {
			_ = lock.Close()
		}
	}()
	for locked := false; ; {
		conn, err := c.dial()
		if err == nil {
			return conn, nil
		}
		c.Log.Printf("connect failed: %v", err)
		if !errors.Is(err, syscall.ECONNREFUSED) && !errors.Is(err, syscall.ENOENT) ||
			c.Flags&flags.NoStartServer != 0 || c.Flags&flags.StartServer == 0 {
			return nil, err
		}
		if !locked {
			var again bool
			if lock, again = c.lockServer(); !again {
				// Another client can have started the server and let the lock
				// go since the last try. So try once more.
				locked = true
			}
			continue
		}
		if lock != nil {
			if err := os.Remove(c.SocketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("removing the old socket: %w", err)
			}
		}
		return c.StartServer(lock)
	}
}
