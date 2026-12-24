package sshagent

import (
	"context"
	"crypto/rand"
	"crypto/sha512"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/sshkey"
	"github.com/xo/hail/vfs"
)

// The folders of the socket, as -A takes them.
const (
	userDir   = "user:.ssh/agent"
	sharedDir = "shared:/tmp"
)

// maxPath is the length of the longest path of a socket on Linux. The BSD
// systems and macOS allow 104 bytes, and their kernel gives the error.
const maxPath = 107

// letters are the characters of the random part of a name. Their count is
// 62, as in OpenSSH, which picks one with the byte modulo 62.
const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

// socket is the socket of an agent.
type socket struct {
	net.Listener
	inv *applet.Invocation
	// path is the path of the socket, and dir the folder that the agent
	// made for it alone, or "".
	path, dir string
}

// remove removes the socket, and its folder when it has one of its own.
func (s *socket) remove(log *sshkey.Log) {
	for _, p := range []string{s.path, s.dir} {
		if p == "" {
			continue
		}
		fsys, name, err := s.inv.Resolve(p)
		if err == nil {
			err = vfs.Remove(fsys, name)
		}
		if err != nil {
			log.Errorf("agent_listener_cleanup: unlink \"%s\": %s", p, sshkey.ErrorText(err))
			return
		}
	}
}

// randomName returns n random characters of letters.
func randomName(n int) (string, error) {
	out := make([]byte, 0, n)
	var b [32]byte
	for len(out) < n {
		if _, err := rand.Read(b[:]); err != nil {
			return "", fmt.Errorf("reading random bytes: %w", err)
		}
		for _, c := range b {
			// The bytes above the last multiple would make the first
			// letters more frequent.
			if len(out) < n && int(c) < 256/len(letters)*len(letters) {
				out = append(out, letters[int(c)%len(letters)])
			}
		}
	}
	return string(out), nil
}

// hostHash returns the part of the name of a socket that tells the host.
func hostHash(inv *applet.Invocation) string {
	name := ""
	if s := inv.Host.System; s != nil {
		if u, err := s.Uname(); err == nil {
			name = u.Nodename
		}
	}
	sum := sha512.Sum512([]byte(name))
	out := make([]byte, 10)
	for i := range out {
		out[i] = letters[int(sum[i])%len(letters)]
	}
	return string(out)
}

// bind opens the socket at the path p, which must not exist, for the user
// alone. The errors name it name.
func bind(ctx context.Context, inv *applet.Invocation, p, name string) (net.Listener, error) {
	if len(p) > maxPath {
		return nil, fmt.Errorf("path \"%s\" too long for Unix domain socket", name)
	}
	if _, err := inv.Lstat(p); err == nil {
		// Some systems give another error for a file that is no socket.
		return nil, fmt.Errorf("cannot bind to path %s: %w", name, syscall.EADDRINUSE)
	}
	l, err := inv.SocketsOf().Listen(ctx, "unix", p)
	if err != nil {
		return nil, fmt.Errorf("cannot bind to path %s: %w", name, rootError(err))
	}
	fsys, rel, err := inv.Resolve(p)
	if err == nil {
		// The umask of the agent already leaves the socket to the user.
		err = vfs.Chmod(fsys, rel, 0o600)
	}
	if err != nil && !errors.Is(err, errors.ErrUnsupported) {
		_ = l.Close()
		_ = vfs.Remove(fsys, rel)
		return nil, fmt.Errorf("setting the mode of %s: %w", name, err)
	}
	return l, nil
}

// rootError returns the error of the system inside err.
func rootError(err error) error {
	var no syscall.Errno
	if errors.As(err, &no) {
		return no
	}
	return applet.Unwrap(err)
}

// listen opens the socket of the agent: at the path at, or, when it is "",
// in the folder that spec names as -A takes it.
func listen(ctx context.Context, inv *applet.Invocation, at, spec string) (*socket, error) {
	if at != "" {
		l, err := bind(ctx, inv, inv.Abs(at), at)
		if err != nil {
			return nil, fmt.Errorf("unix_listener: %w", err)
		}
		return &socket{Listener: l, inv: inv, path: inv.Abs(at)}, nil
	}
	dir, shared, err := expandSpec(inv, spec)
	if err != nil {
		return nil, err
	}
	if shared {
		return listenShared(ctx, inv, dir)
	}
	if err := makeDirs(inv, dir); err != nil {
		return nil, fmt.Errorf("agent_listener_user: failed to create agent socket parent directory: %w", err)
	}
	for {
		tail, err := randomName(10)
		if err != nil {
			return nil, err
		}
		p := dir + "/s." + hostHash(inv) + ".local." + strconv.Itoa(inv.PID()) + "." + tail
		l, err := bind(ctx, inv, p, p)
		if errors.Is(err, syscall.EADDRINUSE) && ctx.Err() == nil {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("unix_listener_tmp: %w", err)
		}
		return &socket{Listener: l, inv: inv, path: p}, nil
	}
}

// listenShared opens the socket in a new folder of its own, which only the
// user can enter, in the folder parent, such as /tmp.
func listenShared(ctx context.Context, inv *applet.Invocation, parent string) (*socket, error) {
	for {
		tail, err := randomName(12)
		if err != nil {
			return nil, err
		}
		dir := strings.TrimSuffix(parent, "/") + "/ssh-" + tail
		fsys, name, err := inv.Resolve(dir)
		if err == nil {
			err = vfs.Mkdir(fsys, name, 0o700)
		}
		if errors.Is(err, fs.ErrExist) && ctx.Err() == nil {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("agent_listener_shared: failed to create temporary directory in \"%s\": %w", parent, err)
		}
		p := dir + "/agent.local." + strconv.Itoa(inv.PID())
		l, err := bind(ctx, inv, p, p)
		if err != nil {
			_ = vfs.Remove(fsys, name)
			return nil, fmt.Errorf("unix_listener: %w", err)
		}
		return &socket{Listener: l, inv: inv, path: p, dir: dir}, nil
	}
}

// makeDirs makes the folder dir and those above it, for the user alone.
func makeDirs(inv *applet.Invocation, dir string) error {
	if fi, err := inv.Stat(dir); err == nil {
		if !fi.IsDir() {
			return &fs.PathError{Op: "mkdir", Path: dir, Err: syscall.ENOTDIR}
		}
		return nil
	}
	if up := path.Dir(dir); up != dir {
		if err := makeDirs(inv, up); err != nil {
			return err
		}
	}
	fsys, name, err := inv.Resolve(dir)
	if err != nil {
		return err
	}
	if err := vfs.Mkdir(fsys, name, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// home returns the home directory of the user: $HOME, or that of the
// database of users. ssh-agent looks at $HOME first, unlike ssh-add.
func home(inv *applet.Invocation) string {
	if h := inv.Env.Get("HOME"); h != "" {
		return h
	}
	return sshkey.Home(inv)
}

// expandSpec returns the folder that the value spec of -A names, and
// whether each agent makes a folder of its own there. %h is the home
// directory, %u the name of the user, %U the number of the user and %% a
// percent sign.
func expandSpec(inv *applet.Invocation, spec string) (dir string, shared bool, err error) {
	dir, shared = strings.CutPrefix(spec, "shared:")
	switch {
	case shared && !strings.HasPrefix(dir, "/"):
		return "", false, errors.New("agent_listener: shared agent socket paths must be absolute")
	case shared:
	default:
		rest, ok := strings.CutPrefix(spec, "user:")
		if !ok {
			return "", false, fmt.Errorf("agent_listener: unsupported agent path specification %s", spec)
		}
		dir = rest
	}
	base := home(inv)
	if base == "" {
		return "", false, errors.New("Couldn't determine home directory")
	}
	var sb strings.Builder
	for i := 0; i < len(dir); i++ {
		if dir[i] != '%' {
			sb.WriteByte(dir[i])
			continue
		}
		i++
		var c byte
		if i < len(dir) {
			c = dir[i]
		}
		uid, name := owner(inv)
		switch c {
		case '%':
			sb.WriteByte('%')
		case 'h':
			sb.WriteString(base)
		case 'u':
			sb.WriteString(name)
		case 'U':
			sb.WriteString(strconv.Itoa(uid))
		default:
			return "", false, errors.New("expand_pathspec: failed to percent-expand agent socket directory")
		}
	}
	if dir, err = sshkey.HomePath(inv, sb.String()); err != nil {
		return "", false, fmt.Errorf("expand_pathspec: failed to user-expand agent socket directory: %w", err)
	}
	if !strings.HasPrefix(dir, "/") {
		dir = strings.TrimSuffix(base, "/") + "/" + dir
	}
	return dir, shared, nil
}

// owner returns the number and the name of the user.
func owner(inv *applet.Invocation) (int, string) {
	u := inv.Host.Users
	if u == nil {
		return -1, ""
	}
	ids, err := u.IDs()
	if err != nil {
		return -1, ""
	}
	e, err := u.LookupUser("", ids.UID, true)
	if err != nil {
		return ids.UID, ""
	}
	return ids.UID, e.Name
}

// removeStale removes the sockets of agents that ended without removing
// them, from the folder of the user that spec names. It leaves a socket
// that is younger than an hour, that has a listener, or, unless all is
// set, that comes from another host, whose listener it cannot see.
func removeStale(ctx context.Context, inv *applet.Invocation, spec string, all bool, log *sshkey.Log) {
	if !strings.HasPrefix(spec, "user:") {
		return
	}
	dir, _, err := expandSpec(inv, spec)
	if err != nil {
		log.Errorf("%s", errorText(err))
		return
	}
	fsys, name, err := inv.Resolve(dir)
	if err != nil {
		return
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Errorf("agent_cleanup_stale: opendir \"%s\": %s", dir, sshkey.ErrorText(err))
		}
		return
	}
	limit := inv.Now().Add(-time.Hour)
	prefix := "s." + hostHash(inv) + "."
	for _, e := range entries {
		if ctx.Err() != nil {
			return
		}
		p := dir + "/" + e.Name()
		fi, err := inv.Lstat(p)
		if err != nil || fi.Mode()&fs.ModeSocket == 0 || fi.ModTime().After(limit) ||
			!all && !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		c, err := inv.SocketsOf().Dial(ctx, "unix", "", p, time.Second)
		if err == nil {
			_ = c.Close()
			continue
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			continue
		}
		if fsys, name, err := inv.Resolve(p); err == nil {
			_ = vfs.Remove(fsys, name)
		}
	}
}

// errorText returns the text of an error of listen: its own words with the
// text of the error of the system at the end.
func errorText(err error) string {
	var no syscall.Errno
	if errors.As(err, &no) {
		if head, ok := strings.CutSuffix(err.Error(), no.Error()); ok {
			return head + applet.ErrorText(no)
		}
	}
	return err.Error()
}
