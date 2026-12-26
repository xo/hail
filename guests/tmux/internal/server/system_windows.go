package server

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/xo/hail/guests/tmux/internal/environ"
	"github.com/xo/hail/guests/tmux/internal/imsg"
)

const rootDir = `C:\`

// listenUnix makes the socket. A file that is there already goes away. The
// client holds a lock, so no other server uses it. The access list of the
// folder protects the socket, because Windows ignores a mode.
func listenUnix(path string, _ bool) (*net.UnixListener, error) {
	_ = os.Remove(path)
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, fmt.Errorf("making the socket: %w", err)
	}
	l.SetUnlinkOnClose(false)
	return l, nil
}

// markSocket does nothing, because a socket of Windows has no execute bit.
func markSocket(string, bool) {}

// catchSignals handles the end of the console. It returns a function that ends
// this.
func (s *server) catchSignals() func() {
	ch := make(chan os.Signal, 16)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	go func() {
		for sig := range ch {
			s.post(func() {
				s.log.Printf("signal: %v", sig)
				s.shutDown()
			})
		}
	}()
	return func() {
		signal.Stop(ch)
		close(ch)
	}
}

func terminate(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		_ = p.Kill()
		_ = p.Release()
	}
}

// systemShell returns the first sh on PATH, or an empty string (D110).
func (s *server) systemShell() string {
	if path := lookPath("sh", "", s.environ); filepath.IsAbs(path) && isExecutable(path) {
		return path
	}
	return ""
}

// commandShell returns the shell that runs a command line for a user whose
// shell this is. PowerShell and cmd.exe read a command in another way than sh,
// so they never get one (D110).
func (s *server) commandShell(shell string) string {
	switch programName(shell) {
	case "sh", "bash", "dash", "ksh", "zsh", "hail":
		return shell
	}
	return s.systemShell()
}

// programName returns the name of a program without its folder and its
// extension. The case of a name has no meaning.
func programName(path string) string {
	return strings.TrimSuffix(strings.ToLower(filepath.Base(path)), ".exe")
}

// jobAttributes keeps a job from opening a window for its console.
func jobAttributes() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}

func canEnter(dir string) bool {
	st, err := os.Stat(dir)
	return err == nil && st.IsDir()
}

func isExecutable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// lookPath returns the path of a program. A name without an extension gets each
// one of PATHEXT. When there is none, it returns the name. It does not look in
// the working directory, which a program of another user can be in.
func lookPath(name, dir string, env *environ.Env) string {
	if name == "" {
		return name
	}
	folders := []string{""}
	if !strings.ContainsAny(name, `\/:`) {
		path, _ := env.Find("PATH")
		folders = filepath.SplitList(path.Value)
	}
	list, ok := env.Find("PATHEXT")
	if !ok || list.Value == "" {
		list.Value = ".COM;.EXE;.BAT;.CMD"
	}
	var ends []string
	for _, e := range strings.Split(list.Value, ";") {
		if e != "" {
			ends = append(ends, strings.ToLower(e))
		}
	}
	if slices.Contains(ends, strings.ToLower(filepath.Ext(name))) {
		ends = []string{""}
	}
	for _, d := range folders {
		file := filepath.Join(d, name)
		if !filepath.IsAbs(file) {
			if len(folders) != 1 || dir == "" {
				continue
			}
			file = filepath.Join(dir, file)
		}
		for _, e := range ends {
			if isExecutable(file + e) {
				return file + e
			}
		}
	}
	return name
}

// Windows has no list of users who are logged in to a terminal.
func (p *pane) addUtmp()    {}
func (p *pane) removeUtmp() {}

// userNumber makes a number of a security identifier (SID). The rest of the
// server compares numbers, as on Unix. It is never negative.
func userNumber(sid *windows.SID) int {
	sum := sha256.Sum256([]byte(sid.String()))
	return int(binary.LittleEndian.Uint32(sum[:]) &^ (1 << 31))
}

func ownUser() int {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return -1
	}
	return userNumber(u.User.Sid)
}

// getPeerPID asks a socket for the process at its other end
// (SIO_AF_UNIX_GETPEERPID).
const getPeerPID = 0x58000100

// peerUser returns the user at the other end of a connection, or -1 when the
// system does not say.
func peerUser(conn *imsg.Conn) (uid int, name string) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return -1, ""
	}
	var pid, n uint32
	var ierr error
	err = raw.Control(func(fd uintptr) {
		ierr = windows.WSAIoctl(windows.Handle(fd), getPeerPID, nil, 0, (*byte)(unsafe.Pointer(&pid)), uint32(unsafe.Sizeof(pid)), &n, nil, 0)
	})
	if err != nil || ierr != nil || pid == 0 {
		return -1, ""
	}
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return -1, ""
	}
	defer func() { _ = windows.CloseHandle(p) }()
	var t windows.Token
	if err := windows.OpenProcessToken(p, windows.TOKEN_QUERY, &t); err != nil {
		return -1, ""
	}
	defer func() { _ = t.Close() }()
	u, err := t.GetTokenUser()
	if err != nil {
		return -1, ""
	}
	name, _, _, err = u.User.Sid.LookupAccount("")
	if err != nil {
		name = ""
	}
	return userNumber(u.User.Sid), name
}

// LookPath returns the path of a program for the environment of a user, or the
// name when there is none.
func LookPath(name string, env *environ.Env) string { return lookPath(name, "", env) }
