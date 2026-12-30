//go:build !tinygo && !js && !wasip1

package tmux

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/xo/hail/guests/tmux/internal/client"
	"github.com/xo/hail/guests/tmux/internal/flags"
	"github.com/xo/hail/guests/tmux/internal/imsg"
	"github.com/xo/hail/guests/tmux/internal/server"
)

// configPaths are the files that configure a server. There is none for the
// whole system, because on Windows each user can make a folder at the root of a
// drive.
const configPaths = "~/.tmux.conf:$XDG_CONFIG_HOME/tmux/tmux.conf:~/.config/tmux/tmux.conf"

// startLimit is how long a new server can take to connect to its client.
const startLimit = 30 * time.Second

// socketDirs are the folders that can hold the folder of the sockets.
func (s *setup) socketDirs() []string {
	return []string{s.getenv("TMUX_TMPDIR"), s.getenv("LOCALAPPDATA"), s.getenv("TEMP")}
}

// privateDir returns the folder of this user in base, and makes it. Its access
// list lets no other user in, because Windows ignores the mode of a socket.
func (s *setup) privateDir(base string) (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("couldn't read the user (%w)", err)
	}
	sid := user.User.Sid
	sd, err := windows.SecurityDescriptorFromString("O:" + sid.String() + "D:P(A;OICI;FA;;;" + sid.String() + ")")
	if err != nil {
		return "", fmt.Errorf("couldn't make an access list (%w)", err)
	}
	// The end of the identifier tells the users of one computer apart. The
	// check of the owner does not depend on it.
	dir := filepath.Join(base, "tmux-"+strconv.FormatUint(uint64(sid.SubAuthority(uint32(sid.SubAuthorityCount())-1)), 10))
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return "", fmt.Errorf("couldn't create directory %s (%w)", dir, err)
	}
	attrs := &windows.SecurityAttributes{SecurityDescriptor: sd}
	attrs.Length = uint32(unsafe.Sizeof(*attrs))
	if err := windows.CreateDirectory(name, attrs); err == nil {
		return dir, nil
	} else if !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return "", fmt.Errorf("couldn't create directory %s (%w)", dir, err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", fmt.Errorf("couldn't read directory %s (%w)", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	have, err := windows.GetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return "", fmt.Errorf("couldn't read directory %s (%w)", dir, err)
	}
	owner, _, err := have.Owner()
	if err != nil || !owner.Equals(sid) || !onlyFor(have, sid) {
		return "", fmt.Errorf("directory %s has unsafe permissions", dir)
	}
	return dir, nil
}

// onlyFor reports whether an access list lets in nobody but a user, the system
// and the administrators, who can take each file anyway.
func onlyFor(sd *windows.SECURITY_DESCRIPTOR, user *windows.SID) bool {
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return false
	}
	for i := range uint32(acl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return false
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !sid.Equals(user) &&
			!sid.IsWellKnown(windows.WinLocalSystemSid) && !sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
			return false
		}
	}
	return true
}

func (s *setup) homeDir() string {
	if home := s.getenv("HOME"); filepath.IsAbs(home) {
		return home
	}
	return s.getenv("USERPROFILE")
}

// defaultShell returns the shell of a new pane (D110).
func (s *setup) defaultShell() string {
	if shell := s.getenv("SHELL"); server.CheckShell(shell, s.name()) {
		return shell
	}
	for _, name := range []string{"pwsh.exe", "powershell.exe"} {
		if shell := server.LookPath(name, s.env); server.CheckShell(shell, s.name()) {
			return shell
		}
	}
	if dir, err := windows.GetSystemDirectory(); err == nil {
		return filepath.Join(dir, "cmd.exe")
	}
	return cmp.Or(s.getenv("ComSpec"), s.getenv("COMSPEC"))
}

// startServer starts a server as a second process, and returns the connection
// to it. With the flag -D, this process is the server.
func (s *setup) startServer(lock *os.File) (*imsg.Conn, error) {
	cfg := s.serverConfig()
	if s.flags&flags.NoFork != 0 {
		cfg.Lock, cfg.Stderr = lock, s.stderr
		return nil, &client.ServedError{Status: server.Run(cfg)}
	}
	if len(s.inv.Self) == 0 {
		return nil, errNoSelf
	}
	// Windows has no pair of connected sockets. So the server connects to a
	// socket of this client, which is in the same private folder.
	path := s.socketPath + "." + strconv.Itoa(s.inv.PID())
	_ = os.Remove(path)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("making a connection for the server: %w", err)
	}
	defer func() { _ = l.Close() }() // this removes the file
	cfg.ClientSocket = path
	data, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("writing the configuration of the server: %w", err)
	}
	ready, err := s.spawn(data)
	if err != nil {
		return nil, err
	}
	defer func() { _ = ready.Close() }()
	_ = l.SetDeadline(time.Now().Add(startLimit))
	conn, err := l.AcceptUnix()
	if err != nil {
		return nil, fmt.Errorf("waiting for the server: %w", err)
	}
	// The server closes its end of this pipe when it listens on its socket. The
	// lock of this client must last until then.
	_, _ = io.Copy(io.Discard, ready)
	return imsg.NewConn(conn), nil
}

// spawn starts the server, away from the console and the job of this process.
// The end of the file that it returns says that the server listens.
func (s *setup) spawn(data []byte) (*os.File, error) {
	r, w, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("making a pipe for the server: %w", err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	ready, theirs, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("making a pipe for the server: %w", err)
	}
	defer func() { _ = theirs.Close() }()
	argv := append(append([]string{}, s.inv.Self[1:]...), serverWord, "("+s.socketPath+")")
	start := func(more uint32) error {
		cmd := exec.Command(s.inv.Self[0], argv...)
		cmd.Stdin, cmd.Stdout, cmd.Dir, cmd.Env = r, theirs, s.dir, append([]string{}, s.vars...)
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP | more}
		if err := cmd.Start(); err != nil {
			return err //nolint:wrapcheck // the caller adds the rest
		}
		return cmd.Process.Release() //nolint:wrapcheck // as above
	}
	// Without the flag, the server ends with a login over SSH. A job can forbid
	// the flag.
	if err = start(windows.CREATE_BREAKAWAY_FROM_JOB); errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		err = start(0)
	}
	if err != nil {
		_ = ready.Close()
		return nil, fmt.Errorf("starting the server: %w", err)
	}
	_ = r.Close()
	if _, err := w.Write(data); err != nil {
		_ = ready.Close()
		return nil, fmt.Errorf("writing the configuration of the server: %w", err)
	}
	return ready, nil
}

// adopt connects to the client that started this process.
func (p *program) adopt(cfg *server.Config) error {
	cfg.Stderr, cfg.Lock = io.Discard, p.stdout
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: cfg.ClientSocket, Net: "unix"})
	if err != nil {
		return fmt.Errorf("connecting to the client: %w", err)
	}
	cfg.Client = imsg.NewConn(conn)
	return nil
}
