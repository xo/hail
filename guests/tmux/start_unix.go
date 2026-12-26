//go:build unix && !tinygo && !wasip2

package tmux

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/guests/tmux/internal/cerr"
	"github.com/xo/hail/guests/tmux/internal/client"
	"github.com/xo/hail/guests/tmux/internal/flags"
	"github.com/xo/hail/guests/tmux/internal/imsg"
	"github.com/xo/hail/guests/tmux/internal/server"
	"github.com/xo/hail/guests/tmux/internal/systemd"
)

// The descriptors that startServer gives a server.
const (
	clientFD = 3
	lockFD   = 4
)

// configPaths are the files that configure a server.
const configPaths = "/etc/tmux.conf:~/.tmux.conf:$XDG_CONFIG_HOME/tmux/tmux.conf:~/.config/tmux/tmux.conf"

// socketDirs are the folders that can hold the folder of the sockets.
func (s *setup) socketDirs() []string { return s.expandPaths("$TMUX_TMPDIR:/tmp/") }

// privateDir returns the folder of this user in base, and makes it.
func (s *setup) privateDir(base string) (string, error) {
	ids, err := s.inv.Host.Users.IDs()
	if err != nil {
		return "", fmt.Errorf("couldn't read the user (%s)", cerr.Text(err))
	}
	uid := ids.UID
	dir := fmt.Sprintf("%s/tmux-%d", base, uid)
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", fmt.Errorf("couldn't create directory %s (%s)", dir, cerr.Text(err))
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", fmt.Errorf("couldn't read directory %s (%s)", dir, cerr.Text(err))
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != uid || info.Mode().Perm()&0o007 != 0 {
		return "", fmt.Errorf("directory %s has unsafe permissions", dir)
	}
	return dir, nil
}

// user returns the entry of this user in the list of users, or an empty one.
func (s *setup) user() applet.User {
	users := s.inv.Host.Users
	ids, err := users.IDs()
	if err != nil {
		return applet.User{}
	}
	u, err := users.LookupUser("", ids.UID, true)
	if err != nil {
		return applet.User{}
	}
	return u
}

func (s *setup) homeDir() string {
	if home := s.getenv("HOME"); home != "" {
		return home
	}
	return s.user().Home
}

// defaultShell returns the shell of a new pane.
func (s *setup) defaultShell() string {
	if shell := s.getenv("SHELL"); server.CheckShell(shell, s.name()) {
		return shell
	}
	if shell := s.user().Shell; server.CheckShell(shell, s.name()) {
		return shell
	}
	return "/bin/sh"
}

// startServer starts a server as a second process, and returns the connection
// to it. With the flag -D, this process is the server.
func (s *setup) startServer(lock *os.File) (*imsg.Conn, error) {
	cfg := s.serverConfig()
	if s.flags&flags.NoFork != 0 {
		// systemd can have passed the socket, which is in the way of nothing.
		cfg.Lock, cfg.Stderr = lock, s.stderr
		if err := s.adoptSocket(&cfg); err != nil {
			return nil, err
		}
		return nil, &client.ServedError{Status: server.Run(cfg)}
	}
	if len(s.inv.Self) == 0 {
		return nil, errNoSelf
	}
	cfg.Locked = lock != nil
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("writing the configuration of the server: %w", err)
	}
	ours, theirs, err := socketPair()
	if err != nil {
		return nil, err
	}
	defer func() { _ = theirs.Close() }()
	if err := s.spawn(data, theirs, lock); err != nil {
		_ = ours.Close()
		return nil, err
	}
	conn, err := net.FileConn(ours)
	_ = ours.Close()
	if err != nil {
		return nil, fmt.Errorf("using the connection to the server: %w", err)
	}
	return imsg.NewConn(conn.(*net.UnixConn)), nil //nolint:forcetypeassert // socketPair makes no other kind
}

func socketPair() (a, b *os.File, err error) {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("making a connection for the server: %w", err)
	}
	unix.CloseOnExec(fds[0])
	unix.CloseOnExec(fds[1])
	return os.NewFile(uintptr(fds[0]), "server"), os.NewFile(uintptr(fds[1]), "client"), nil
}

// spawn starts the server in a session of its own.
func (s *setup) spawn(data []byte, conn, lock *os.File) error {
	r, w, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("making a pipe for the server: %w", err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("opening the output of the server: %w", err)
	}
	defer func() { _ = null.Close() }()
	files := []*os.File{r, null, null, conn}
	if lock != nil {
		files = append(files, lock)
	}
	// The title of the process in a list of processes, as C tmux sets it.
	name := s.name()
	if runtime.GOOS == "openbsd" {
		// The server finds its own program by this name (docs/TMUX.md).
		name = s.inv.Self[0]
	}
	argv := append([]string{name}, s.inv.Self[1:]...)
	argv = append(argv, serverWord, "("+s.socketPath+")")
	p, err := os.StartProcess(s.inv.Self[0], argv, &os.ProcAttr{
		Dir: s.dir, Env: append([]string{}, s.vars...), Files: files, Sys: &syscall.SysProcAttr{Setsid: true},
	})
	if err != nil {
		return fmt.Errorf("starting the server: %w", err)
	}
	_ = r.Close()
	if _, err := w.Write(data); err != nil {
		return fmt.Errorf("writing the configuration of the server: %w", err)
	}
	// The server lives on. Its parent, which is this process, does not wait.
	_ = p.Release()
	return nil
}

// adopt takes the descriptors that spawn gave this process.
func (p *program) adopt(cfg *server.Config) error {
	cfg.Stderr = p.stderr
	f := os.NewFile(clientFD, "client")
	conn, err := net.FileConn(f)
	_ = f.Close()
	if err != nil {
		return fmt.Errorf("using the connection to the client: %w", err)
	}
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return fmt.Errorf("using the connection to the client: %w", os.ErrInvalid)
	}
	cfg.Client = imsg.NewConn(uc)
	if cfg.Locked {
		unix.CloseOnExec(lockFD)
		cfg.Lock = os.NewFile(lockFD, cfg.SocketPath+".lock")
	}
	return nil
}

func (s *setup) adoptSocket(cfg *server.Config) error {
	fd, err := systemd.SocketFD(s.inv.PID(), s.getenv)
	if err != nil || fd == 0 {
		return err //nolint:wrapcheck // its text says all
	}
	unix.CloseOnExec(fd)
	f := os.NewFile(uintptr(fd), "socket")
	l, err := net.FileListener(f)
	_ = f.Close()
	if err != nil {
		return fmt.Errorf("using the socket of systemd: %w", err)
	}
	ul, ok := l.(*net.UnixListener)
	if !ok {
		return fmt.Errorf("using the socket of systemd: %w", os.ErrInvalid)
	}
	cfg.Listener = ul
	return nil
}
