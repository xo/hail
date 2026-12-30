package client

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"golang.org/x/sys/windows"

	"github.com/xo/hail/guests/tmux/internal/flags"
	"github.com/xo/hail/guests/tmux/internal/imsg"
	"github.com/xo/hail/guests/tmux/internal/term"
)

const nonblock = 0

// watchSignals turns Ctrl-C and the end of the console into events.
func (c *client) watchSignals() func() {
	ch := make(chan os.Signal, 16)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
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
	return func() { signal.Stop(ch); close(end) }
}

func (c *client) handleSignal(s os.Signal) {
	if c.attached || s == os.Interrupt && c.Flags&flags.Control != 0 {
		return
	}
	if c.Flags&flags.Control == 0 {
		c.status = 1
	}
	c.done = true
}

// suspend does nothing, because a process of Windows cannot stop.
func (c *client) suspend() {}

func (c *client) lock(command string) {
	// Git Bash and hail give the name in upper case.
	shell := cmp.Or(env(c.Env, "ComSpec"), env(c.Env, "COMSPEC"))
	if code := c.exec(shell, command); code != 0 {
		c.Log.Printf("lock: status %d", code)
	}
}

func hangUpParent() {}

func waitForInput(*os.File, error) bool { return false }

func (c *client) restoreStreams() {}

// exec runs command with the shell and waits, because a process of Windows
// cannot become another program.
func (c *client) exec(shell, command string) int {
	cmd := exec.Command(shell, "-c", command)
	cmd.Stdin, cmd.Stdout, cmd.Stderr, cmd.Env = c.Stdin, c.Stdout, c.Stderr, c.Env
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		return ee.ExitCode()
	case err != nil:
		c.Log.Printf("%v", err)
		return 1
	}
	return 0
}

// sendTerminal tells the server the size of the console, which the client keeps
// (D103).
func (c *client) sendTerminal() {
	if !term.IsTerminal(c.Stdin) || c.Flags&flags.Control != 0 {
		return
	}
	d, err := term.OpenConsole(c.Stdin)
	if err != nil {
		c.Log.Printf("%v", err)
		return
	}
	c.useConsole(d)
}

// connect returns a connection to the server, and starts one when the command
// can do so.
func (c *client) connect() (*imsg.Conn, error) {
	conn, err := c.dial()
	if err == nil {
		return conn, nil
	}
	c.Log.Printf("connect failed: %v", err)
	if c.Flags&flags.NoStartServer != 0 || c.Flags&flags.StartServer == 0 {
		return nil, err
	}
	lock, err := c.lockServer()
	if err != nil {
		c.Log.Printf("%v", err)
		return c.StartServer(nil)
	}
	defer func() { _ = lock.Close() }()
	// Another client can have started the server while this one waited.
	if conn, err := c.dial(); err == nil {
		return conn, nil
	}
	return c.StartServer(lock)
}

func (c *client) dial() (*imsg.Conn, error) {
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: c.SocketPath, Net: "unix"})
	switch {
	case errors.Is(err, windows.WSAECONNREFUSED), errors.Is(err, windows.WSAENETUNREACH):
		// Windows says one of these for a missing file too.
		if _, serr := os.Stat(c.SocketPath); errors.Is(serr, os.ErrNotExist) {
			return nil, fmt.Errorf("connecting to the server: %w", syscall.ENOENT)
		}
		return nil, fmt.Errorf("connecting to the server: %w", syscall.ECONNREFUSED)
	case err != nil:
		return nil, fmt.Errorf("connecting to the server: %w", err)
	}
	return imsg.NewConn(conn), nil
}

// lockServer waits for the lock that lets one client start the server. The end
// of the file, or of the process, gives it back.
func (c *client) lockServer() (*os.File, error) {
	f, err := os.OpenFile(c.SocketPath+".lock", os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening the lock: %w", err)
	}
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, new(windows.Overlapped)); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("taking the lock: %w", err)
	}
	return f, nil
}
