package lsof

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
	"github.com/xo/hail/vfs"
)

// tape holds what a system answered to the applet, so that a test can give
// the same answers on another system. A key names a call, such as
// `link 14 "fd/10"`, and the value is the answer, or "!" and an error.
type tape map[string]string

// tapeErrors are the errors that a tape can hold.
var tapeErrors = map[string]error{
	"ENOENT": syscall.ENOENT, "EACCES": syscall.EACCES, "EPERM": syscall.EPERM, "ESRCH": syscall.ESRCH, "EINVAL": syscall.EINVAL,
	"ENOTDIR": syscall.ENOTDIR, "UNSUPPORTED": errors.ErrUnsupported,
}

// add keeps the answer value or err for key.
func (t tape) add(key, value string, err error) {
	if err != nil {
		value = "!UNSUPPORTED"
		for name, e := range tapeErrors {
			if name != "UNSUPPORTED" && errors.Is(err, e) {
				value = "!" + name
			}
		}
	}
	t[key] = value
}

// get returns the answer for key. A key that is not there is a file that is
// not there.
func (t tape) get(key string) (string, error) {
	v, ok := t[key]
	if !ok {
		return "", syscall.ENOENT
	}
	if name, bad := strings.CutPrefix(v, "!"); bad {
		return "", tapeErrors[name]
	}
	return v, nil
}

// writeTo writes the tape as lines, sorted.
func (t tape) writeTo(w io.Writer) error {
	for _, k := range slices.Sorted(maps.Keys(t)) {
		if _, err := fmt.Fprintf(w, "%s = %s\n", k, strconv.QuoteToASCII(t[k])); err != nil {
			return err
		}
	}
	return nil
}

// readFrom adds the lines of r.
func (t tape) readFrom(r io.Reader) error {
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

// openTape reads the tape in the file name of testdata.
func openTape(t *testing.T, name string) tape {
	t.Helper()
	f, err := os.Open("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tp := make(tape)
	if err := tp.readFrom(f); err != nil {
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

// tapeInfo is a description of a file from a tape.
type tapeInfo struct {
	name string
	size int64
	mode fs.FileMode
	st   vfs.FileStat
}

func (i *tapeInfo) Name() string       { return i.name }
func (i *tapeInfo) Size() int64        { return i.size }
func (i *tapeInfo) Mode() fs.FileMode  { return i.mode }
func (i *tapeInfo) ModTime() time.Time { return time.Time{} }
func (i *tapeInfo) IsDir() bool        { return i.mode.IsDir() }
func (i *tapeInfo) Sys() any           { return &i.st }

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
	a, b := deviceParts(st.Dev)
	c, d := deviceParts(st.Rdev)
	return fmt.Sprintf(infoFormat, info.Mode(), info.Size(), a, b, st.Ino, st.Nlink, st.UID, c, d), nil
}

// info returns the description for key.
func (t tape) info(key, name string) (fs.FileInfo, error) {
	v, err := t.get(key)
	if err != nil {
		return nil, err
	}
	i := &tapeInfo{name: path.Base(name)}
	var a, b, c, d uint32
	if _, err := fmt.Sscanf(v, infoFormat, &i.mode, &i.size, &a, &b, &i.st.Ino, &i.st.Nlink, &i.st.UID, &c, &d); err != nil {
		return nil, fmt.Errorf("reading a tape: %s: %w", key, err)
	}
	i.st.Dev, i.st.Rdev = joinDevice(a, b), joinDevice(c, d)
	return i, nil
}

// tapeProcs is a part Procs that answers from a tape.
type tapeProcs struct{ tape tape }

func (p tapeProcs) PIDs() ([]int, error) {
	v, err := p.tape.get("pids")
	var pids []int
	for _, s := range strings.Fields(v) {
		n, _ := strconv.Atoi(s)
		pids = append(pids, n)
	}
	return pids, err
}

func (p tapeProcs) ReadFile(pid int, name string) ([]byte, error) {
	v, err := p.tape.get(procKey("file", pid, name))
	return []byte(v), err
}

func (p tapeProcs) ReadLink(pid int, name string) (string, error) {
	return p.tape.get(procKey("link", pid, name))
}

func (p tapeProcs) ReadDir(pid int, name string) ([]string, error) {
	v, err := p.tape.get(procKey("dir", pid, name))
	return strings.Fields(v), err
}

func (p tapeProcs) Stat(pid int, name string, _ bool) (fs.FileInfo, error) {
	return p.tape.info(procKey("stat", pid, name), name)
}

func (p tapeProcs) Getxattr(pid int, name, attr string) ([]byte, error) {
	v, err := p.tape.get(procKey("xattr", pid, name+" "+attr))
	return []byte(v), err
}

// tapeFS is a file system that answers from a tape.
type tapeFS struct{ tape tape }

func (f tapeFS) Resolve(p string) (fs.FS, string, error) {
	return f, strings.TrimPrefix(cmp.Or(path.Clean(p), "."), "/"), nil
}

// fileKey returns the key of a call about the path name.
func fileKey(call, name string) string {
	return call + " fs " + strconv.QuoteToASCII("/"+strings.TrimPrefix(name, "."))
}

func (f tapeFS) Open(name string) (fs.File, error) {
	text, ok := map[string]string{"etc/hosts": hosts, "etc/services": services}[name]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.ENOENT}
	}
	return &tapeFile{Reader: strings.NewReader(text), info: &tapeInfo{name: name, size: int64(len(text))}}, nil
}

func (f tapeFS) Stat(name string) (fs.FileInfo, error) {
	return f.tape.info(fileKey("stat", name), name)
}

func (f tapeFS) Lstat(name string) (fs.FileInfo, error) {
	return f.tape.info(fileKey("lstat", name), name)
}

func (f tapeFS) ReadLink(name string) (string, error) { return f.tape.get(fileKey("link", name)) }

func (f tapeFS) ReadDir(name string) ([]fs.DirEntry, error) {
	v, err := f.tape.get(fileKey("dir", name))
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
		entries[i] = fs.FileInfoToDirEntry(&tapeInfo{name: n})
	}
	return entries, nil
}

// tapeFile is an open file of a tapeFS.
type tapeFile struct {
	*strings.Reader
	info fs.FileInfo
}

func (f *tapeFile) Stat() (fs.FileInfo, error) { return f.info, nil }
func (f *tapeFile) Close() error               { return nil }

// tapeSockets is a part SocketTable that answers from a tape.
type tapeSockets struct{ tape tape }

// socketKey returns the key of the query q.
func socketKey(q applet.SocketQuery) string {
	return "sockets " + q.Kind.String() + " " + strconv.Itoa(q.Family)
}

func (s tapeSockets) ListSockets(_ context.Context, q applet.SocketQuery) (*applet.SocketList, error) {
	v, err := s.tape.get(socketKey(q))
	if err != nil {
		return nil, errors.ErrUnsupported
	}
	out := &applet.SocketList{}
	return out, json.Unmarshal([]byte(v), out)
}

// rootUsers is a part Users with the user root alone, who runs the applet.
type rootUsers struct{}

func (rootUsers) IDs() (applet.IDs, error) { return applet.IDs{}, nil }

func (rootUsers) LookupUser(name string, uid int, byID bool) (applet.User, error) {
	if byID && uid != 0 || !byID && name != "root" {
		return applet.User{}, applet.ErrNotFound
	}
	return applet.User{Name: "root"}, nil
}

func (rootUsers) LookupGroup(string, int, bool) (applet.Group, error) {
	return applet.Group{}, applet.ErrNotFound
}

// hosts and services are files of the scene.
const (
	hosts    = "127.0.0.1 localhost\n::1 localhost\n"
	services = "ssh 22/tcp\ndomain 53/tcp\ndomain 53/udp\nhttp-alt 8080/tcp\nmdns 5353/udp\n"
)

// localResolver knows localhost alone.
type localResolver struct{}

func (localResolver) Lookup(_ context.Context, network, host string) ([]string, error) {
	if host != "localhost" {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	return map[string][]string{"ip": {"127.0.0.1", "::1"}, "ip4": {"127.0.0.1"}, "ip6": {"::1"}}[network], nil
}

func (localResolver) LookupCNAME(context.Context, string) (string, error) {
	return "", errors.ErrUnsupported
}

func (localResolver) LookupAddr(_ context.Context, addr string) (string, error) {
	if addr != "127.0.0.1" && addr != "::1" {
		return "", &net.DNSError{Err: "no such host", Name: addr, IsNotFound: true}
	}
	return "localhost", nil
}

// stillClock is a clock whose sleeps take no time and only count.
type stillClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *stillClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *stillClock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	return ctx.Err()
}
