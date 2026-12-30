// Package tapes holds what a system said about its processes and their open
// files, for the tests of the applets that list open files. A test records a
// tape from real processes once, and gives the same answers to an applet on
// every system.
package tapes

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/openfiles"
	"github.com/xo/hail/vfs"
)

// Tape holds what a system answered to the applet, so that a test can give
// the same answers on another system. A key names a call, such as
// `link 14 "fd/10"`, and the value is the answer, or "!" and an error.
type Tape map[string]string

// knownErrors are the errors that a tape can hold.
var knownErrors = map[string]error{
	"ENOENT": syscall.ENOENT, "EACCES": syscall.EACCES, "EPERM": syscall.EPERM, "ESRCH": syscall.ESRCH, "EINVAL": syscall.EINVAL,
	"ENOTDIR": syscall.ENOTDIR, "EFAULT": syscall.EFAULT, "UNSUPPORTED": errors.ErrUnsupported,
}

// Add keeps the answer value or err for key.
func (t Tape) Add(key, value string, err error) {
	if err != nil {
		value = "!UNSUPPORTED"
		for name, e := range knownErrors {
			if name != "UNSUPPORTED" && errors.Is(err, e) {
				value = "!" + name
			}
		}
	}
	t[key] = value
}

// get returns the answer for key. A key that is not there is a file that is
// not there.
func (t Tape) get(key string) (string, error) {
	v, ok := t[key]
	if !ok {
		return "", syscall.ENOENT
	}
	if name, bad := strings.CutPrefix(v, "!"); bad {
		return "", knownErrors[name]
	}
	return v, nil
}

// Write writes the tape as lines, sorted.
func (t Tape) Write(w io.Writer) error {
	for _, k := range slices.Sorted(maps.Keys(t)) {
		if _, err := fmt.Fprintf(w, "%s = %s\n", k, strconv.QuoteToASCII(t[k])); err != nil {
			return err
		}
	}
	return nil
}

// Read adds the lines of r.
func (t Tape) Read(r io.Reader) error {
	s := bufio.NewScanner(r)
	s.Buffer(nil, 4<<20)
	for s.Scan() {
		k, v, ok := strings.Cut(s.Text(), " = ")
		if !ok {
			return fmt.Errorf("reading a tape: the line %.80q has no value", s.Text())
		}
		v, err := strconv.Unquote(v)
		if err != nil {
			return fmt.Errorf("reading a tape: the line of %s: %w", k, err)
		}
		t[k] = v
	}
	return s.Err()
}

// Open reads the tape in the file name of testdata.
func Open(t *testing.T, name string) Tape {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tp := make(Tape)
	if err := tp.Read(f); err != nil {
		t.Fatal(err)
	}
	return tp
}

// procKey returns the key of a call about the file name of the process pid.
// The process of the test has another number in each run.
func procKey(call string, pid int, name string) string {
	who := strconv.Itoa(pid)
	if pid == os.Getpid() {
		who = "self"
	}
	return call + " " + who + " " + strconv.QuoteToASCII(name)
}

// info is a description of a file from a tape.
type info struct {
	name string
	size int64
	mode fs.FileMode
	st   vfs.FileStat
}

func (i *info) Name() string       { return i.name }
func (i *info) Size() int64        { return i.size }
func (i *info) Mode() fs.FileMode  { return i.mode }
func (i *info) ModTime() time.Time { return time.Time{} }
func (i *info) IsDir() bool        { return i.mode.IsDir() }
func (i *info) Sys() any           { return &i.st }

const infoFormat = "%d %d dev=%d,%d ino=%d nlink=%d uid=%d rdev=%d,%d"

// encodeInfo returns what a tape holds of info.
func encodeInfo(info fs.FileInfo, err error) (string, error) {
	if err != nil {
		return "", err
	}
	st, ok := vfs.StatOf(info)
	if !ok {
		return "", errors.New("the system gives no inode")
	}
	a, b := openfiles.DeviceParts(st.Dev)
	c, d := openfiles.DeviceParts(st.Rdev)
	return fmt.Sprintf(infoFormat, info.Mode(), info.Size(), a, b, st.Ino, st.Nlink, st.UID, c, d), nil
}

// info returns the description for key.
func (t Tape) info(key, name string) (fs.FileInfo, error) {
	v, err := t.get(key)
	if err != nil {
		return nil, err
	}
	i := &info{name: path.Base(name)}
	var a, b, c, d uint32
	if _, err := fmt.Sscanf(v, infoFormat, &i.mode, &i.size, &a, &b, &i.st.Ino, &i.st.Nlink, &i.st.UID, &c, &d); err != nil {
		return nil, fmt.Errorf("reading a tape: %s: %w", key, err)
	}
	i.st.Dev, i.st.Rdev = openfiles.JoinDevice(a, b), openfiles.JoinDevice(c, d)
	return i, nil
}

// Procs is a part Procs that answers from a tape.
type Procs struct{ Tape Tape }

func (p Procs) PIDs() ([]int, error) {
	v, err := p.Tape.get("pids")
	var pids []int
	for _, s := range strings.Fields(v) {
		n, _ := strconv.Atoi(s)
		pids = append(pids, n)
	}
	return pids, err
}

func (p Procs) ReadFile(pid int, name string) ([]byte, error) {
	v, err := p.Tape.get(procKey("file", pid, name))
	return []byte(v), err
}

func (p Procs) ReadLink(pid int, name string) (string, error) {
	return p.Tape.get(procKey("link", pid, name))
}

func (p Procs) ReadDir(pid int, name string) ([]string, error) {
	v, err := p.Tape.get(procKey("dir", pid, name))
	return strings.Fields(v), err
}

func (p Procs) Stat(pid int, name string, _ bool) (fs.FileInfo, error) {
	return p.Tape.info(procKey("stat", pid, name), name)
}

func (p Procs) Getxattr(pid int, name, attr string) ([]byte, error) {
	v, err := p.Tape.get(procKey("xattr", pid, name+" "+attr))
	return []byte(v), err
}

// FS is a file system that answers from a tape.
type FS struct{ Tape Tape }

func (f FS) Resolve(p string) (fs.FS, string, error) {
	return f, strings.TrimPrefix(cmp.Or(path.Clean(p), "."), "/"), nil
}

// FileKey returns the key of a call about the path name.
func FileKey(call, name string) string {
	return call + " fs " + strconv.QuoteToASCII("/"+strings.TrimPrefix(name, "."))
}

func (f FS) Open(name string) (fs.File, error) {
	text, ok := map[string]string{"etc/hosts": Hosts, "etc/services": Services}[name]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.ENOENT}
	}
	return &file{Reader: strings.NewReader(text), info: &info{name: name, size: int64(len(text))}}, nil
}

func (f FS) Stat(name string) (fs.FileInfo, error) {
	return f.Tape.info(FileKey("stat", name), name)
}

func (f FS) Lstat(name string) (fs.FileInfo, error) {
	return f.Tape.info(FileKey("lstat", name), name)
}

func (f FS) ReadLink(name string) (string, error) { return f.Tape.get(FileKey("link", name)) }

func (f FS) ReadDir(name string) ([]fs.DirEntry, error) {
	v, err := f.Tape.get(FileKey("dir", name))
	if err != nil {
		return nil, err
	}
	var names []string
	if err := json.Unmarshal([]byte(v), &names); err != nil {
		return nil, err
	}
	entries := make([]fs.DirEntry, len(names))
	for i, n := range names {
		n, _ = strconv.Unquote(n)
		entries[i] = fs.FileInfoToDirEntry(&info{name: n})
	}
	return entries, nil
}

// file is an open file of a FS.
type file struct {
	*strings.Reader
	info fs.FileInfo
}

func (f *file) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *file) Close() error               { return nil }

// Sockets is a part SocketTable that answers from a tape.
type Sockets struct{ Tape Tape }

// socketKey returns the key of the query q.
func socketKey(q applet.SocketQuery) string {
	return "sockets " + q.Kind.String() + " " + strconv.Itoa(q.Family)
}

func (s Sockets) ListSockets(_ context.Context, q applet.SocketQuery) (*applet.SocketList, error) {
	v, err := s.Tape.get(socketKey(q))
	if err != nil {
		return nil, errors.ErrUnsupported
	}
	out := &applet.SocketList{}
	return out, json.Unmarshal([]byte(v), out)
}

// Probe is a part FileProbe that answers from a tape.
type Probe struct{ Tape Tape }

func (p Probe) PIDFD(pid int) (fs.FileInfo, []byte, error) {
	info, err := p.Tape.info(procKey("pidfd", pid, "stat"), "pidfd")
	if err != nil {
		return nil, nil, err
	}
	text, err := p.Tape.get(procKey("pidfd", pid, "fdinfo"))
	return info, []byte(text), err
}

func (p Probe) Shares(pid, tid int, part applet.TaskPart) (bool, error) {
	v, err := p.Tape.get(fmt.Sprintf("shares %d %d %d", pid, tid, part))
	return v == "true", err
}

func (p Probe) ReadMemory(pid int, addr uint64, b []byte) (int, error) {
	v, err := p.Tape.get(fmt.Sprintf("memory %d %#x %d", pid, addr, len(b)))
	return copy(b, v), err
}

func (p Probe) TunNamespace(pid, fd int) (uint64, error) {
	return p.Tape.number(fmt.Sprintf("tun %d %d", pid, fd))
}

func (Probe) PageSize() int { return 4096 }
func (Probe) Arch() string  { return "amd64" }

// number returns the number for key.
func (t Tape) number(key string) (uint64, error) {
	v, err := t.get(key)
	if err != nil {
		return 0, err
	}
	return strconv.ParseUint(v, 10, 64)
}

// Namespaces is a part Namespaces that answers from a tape, about sockets alone.
type Namespaces struct{ Tape Tape }

func (Namespaces) Namespace(any) (*applet.Namespace, error) { return nil, errors.ErrUnsupported }

func (n Namespaces) SocketNamespace(pid, fd int) (*applet.Namespace, error) {
	id, err := n.Tape.number(fmt.Sprintf("socketns %d %d", pid, fd))
	if err != nil {
		return nil, err
	}
	return &applet.Namespace{Kind: applet.NetNamespace, ID: id}, nil
}

// RootUsers is a part Users with the user root alone, who runs the applet.
type RootUsers struct{}

func (RootUsers) IDs() (applet.IDs, error) { return applet.IDs{}, nil }

func (RootUsers) LookupUser(name string, uid int, byID bool) (applet.User, error) {
	if byID && uid != 0 || !byID && name != "root" {
		return applet.User{}, applet.ErrNotFound
	}
	return applet.User{Name: "root"}, nil
}

func (RootUsers) LookupGroup(string, int, bool) (applet.Group, error) {
	return applet.Group{}, applet.ErrNotFound
}

// Hosts and Services are the files /etc/hosts and /etc/services of a tape.
const (
	Hosts    = "127.0.0.1 localhost\n::1 localhost\n"
	Services = "ssh 22/tcp\ndomain 53/tcp\ndomain 53/udp\nhttp-alt 8080/tcp\nmdns 5353/udp\n"
)

// Resolver knows localhost alone.
type Resolver struct{}

func (Resolver) Lookup(_ context.Context, network, host string) ([]string, error) {
	if host != "localhost" {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return map[string][]string{"ip": {"127.0.0.1", "::1"}, "ip4": {"127.0.0.1"}, "ip6": {"::1"}}[network], nil
}

func (Resolver) LookupCNAME(context.Context, string) (string, error) {
	return "", errors.ErrUnsupported
}

func (Resolver) LookupAddr(_ context.Context, addr string) (string, error) {
	if addr != "127.0.0.1" && addr != "::1" {
		return "", &net.DNSError{Err: "no such host", Name: addr, IsNotFound: true}
	}
	return "localhost", nil
}

// Clock is a clock whose sleeps take no time and only count.
type Clock struct {
	mu  sync.Mutex
	now time.Time
}

// NewClock returns a clock that starts at now.
func NewClock(now time.Time) *Clock { return &Clock{now: now} }

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *Clock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return ctx.Err()
}
