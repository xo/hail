package lsof

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/regex"
	"github.com/xo/hail/vfs"
)

// fakeTape is a system of Linux with the process 7, whose files a test names.
func fakeTape(files map[string]string) tape {
	tp := tape{
		"pids": "7", `file 7 "stat"`: "7 (demo) S 1 7 7 0 -1 0", `file 7 "status"`: "Name:\tdemo\nUid:\t0\t0\t0\t0\n",
		`stat 7 "."`: "2147484013 0 dev=0,9 ino=1 nlink=9 uid=0 rdev=0,0", `dir 7 "fd"`: "3", `link 7 "fd/3"`: "/w/f",
		`file 7 "fdinfo/3"`:     "pos:\t0\nflags:\t0100002\n",
		`file self "mountinfo"`: "1 0 0:31 / / rw - btrfs none rw\n",
	}
	for k, v := range files {
		tp[k] = v
	}
	return tp
}

// info returns a description of a file for a tape.
func info(dev, ino int) string {
	return fmt.Sprintf("420 5 dev=0,%d ino=%d nlink=1 uid=0 rdev=0,0", dev, ino)
}

// folderInfo returns a description of a folder for a tape.
func folderInfo(ino int) string {
	return fmt.Sprintf("2147484141 5 dev=0,9 ino=%d nlink=1 uid=0 rdev=0,0", ino)
}

// socketInfo is the description of a socket for a tape.
const socketInfo = "16777645 0 dev=0,8 ino=5 nlink=1 uid=0 rdev=0,0"

// TestOwnBehavior checks what hail does otherwise than lsof, and what lsof
// cannot answer: it ends with a fault for some hosts, and for -r with a count.
func TestOwnBehavior(t *testing.T) {
	const title = "COMMAND PID USER FD   TYPE DEVICE SIZE/OFF NODE NAME\n"
	sockets := `{"Sockets":[{"Family":4,"State":10,"Local":"127.0.0.1:22","Peer":"0.0.0.0:0","Inode":5}]}`
	for _, test := range []struct {
		name, args string
		files      map[string]string
		out        string
		status     int
	}{
		{"locks of both types", "lsof -a -d 3 -p 7", map[string]string{
			`stat 7 "fd/3"`: info(9, 4), `file 0 "locks"`: "1: POSIX  ADVISORY  WRITE 7 00:09:4 0 4\n2: POSIX  ADVISORY  READ 7 00:09:4 6 9\n",
		}, title + "demo      7 root 3uu  REG    0,9        5    4 /w/f\n", 0},
		{"a lock on btrfs", "lsof -a -d 3 -p 7", map[string]string{
			`stat 7 "fd/3"`: info(33, 4), `file 0 "locks"`: "1: FLOCK  ADVISORY  WRITE 7 00:1f:4 0 EOF\n",
		}, title + "demo      7 root 3uW  REG   0,33        5    4 /w/f\n", 0},
		{"a lock on another file with the inode", "lsof -a -d 3 -p 7", map[string]string{
			`stat 7 "fd/3"`: info(9, 4), `file self "mountinfo"`: "1 0 0:9 / / rw - tmpfs none rw\n2 1 0:31 / /b rw - btrfs none rw\n",
			`file 0 "locks"`: "1: FLOCK  ADVISORY  WRITE 7 00:1f:4 0 EOF\n",
		}, title + "demo      7 root 3u   REG    0,9        5    4 /w/f\n", 0},
		{"a map of another tree of folders", "lsof -a -d mem -p 7", map[string]string{
			`file 7 "maps"`: "1000-2000 r-xp 00000000 00:09 4 /lib/x\n", `link self "ns/mnt"`: "mnt:[1]", `link 7 "ns/mnt"`: "mnt:[2]",
			`stat 7 "root/lib/x"`: info(9, 4), `stat fs "/lib/x"`: info(9, 8),
		}, strings.Replace(title, "FD ", " FD ", 1) + "demo      7 root mem    REG    0,9        5    4 /lib/x\n", 0},
		{"a host by name", "lsof -n -i4TCP@localhost:ssh", map[string]string{
			`stat 7 "fd/3"`: socketInfo, `link 7 "fd/3"`: "socket:[5]", "sockets tcp 0": sockets,
		}, title + "demo      7 root 3u  IPv4      5      0t0  TCP 127.0.0.1:ssh (LISTEN)\n", 0},
		{"a name of a socket with a space", "lsof -U", map[string]string{
			`stat 7 "fd/3"`: socketInfo, `link 7 "fd/3"`: "socket:[5]",
			"sockets unix 0": `{"Sockets":[{"State":10,"Type":1,"Path":"/w/a b","Inode":5}]}`,
		}, title + "demo      7 root 3u  unix             0t0    5 /w/a b type=STREAM (LISTEN)\n", 0},
		{"a cycle of -r", "lsof -r5c2m%H:%M:%S -a -d 3 -p 7 -Fn", map[string]string{`stat 7 "fd/3"`: info(9, 4)},
			"p7\nn/w/f\nm03:04:05\np7\nn/w/f\nm03:04:10\n", 0},
		{"the names of files that a terminal can follow", "lsof -a -d 3 -p 7 -Fn", map[string]string{
			`stat 7 "fd/3"`: info(9, 4), `link 7 "fd/3"`: "/w/\x1b[31m\u009b\u200bé\xff",
		}, "p7\nn/w/^[[31m\\xc2\\x9b\\xe2\\x80\\x8bé\\xff\n", 0},
		{"JSON of a terminal", "lsof -a -d 3 -p 7 -j -Fn", map[string]string{
			`stat 7 "fd/3"`: info(9, 4), `link 7 "fd/3"`: "/w/\x1b\u009b\"",
		}, `{"pid":7,"name":"/w/\u001b\u009b\""}` + "\n", 0},
		{"a file twice", "lsof -t f /w/f", map[string]string{
			`stat 7 "fd/3"`: info(9, 4), `stat fs "/w/f"`: info(9, 4), `lstat fs "/w/f"`: info(9, 4),
		}, "7\n", 0},
		{"a folder behind a link", "lsof -xl +D . -Fn", map[string]string{
			`stat 7 "fd/3"`: info(9, 4), `stat fs "/w"`: folderInfo(1), `lstat fs "/w"`: folderInfo(1), `dir fs "/w"`: `["\"l\""]`,
			`stat fs "/w/l"`: folderInfo(2), `lstat fs "/w/l"`: "134218239 1 dev=0,9 ino=3 nlink=1 uid=0 rdev=0,0", `dir fs "/w/l"`: `["\"f\""]`,
			`stat fs "/w/l/f"`: info(9, 4), `lstat fs "/w/l/f"`: info(9, 4),
		}, "p7\nn./l/f\n", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			tp := fakeTape(test.files)
			var out, errOut bytes.Buffer
			inv := fakeRun(tp, test.args, &out, &errOut)
			inv.Host.SocketTable = kindless{tp}
			status := Lsof.Run(t.Context(), inv).Status
			if out.String() != test.out || errOut.Len() > 0 || status != test.status {
				t.Errorf("got %q, %q and %d\nwant %q and %d", out.String(), errOut.String(), status, test.out, test.status)
			}
		})
	}
}

// kindless is tapeSockets for the entries of a test, which do not name their
// kind. A kind without entries has no sockets.
type kindless struct{ tape tape }

func (n kindless) ListSockets(ctx context.Context, q applet.SocketQuery) (*applet.SocketList, error) {
	list, err := tapeSockets(n).ListSockets(ctx, q)
	if err != nil {
		return &applet.SocketList{}, nil
	}
	for i := range list.Sockets {
		list.Sockets[i].Kind = q.Kind
	}
	return list, nil
}

// fakeRun returns the call args over the tape tp.
func fakeRun(tp tape, args string, out, errOut *bytes.Buffer) *applet.Invocation {
	return &applet.Invocation{
		Args: strings.Fields(args), Applet: "lsof", FS: tapeFS{tp}, Dir: "/w", Env: applet.Environ{"LC_ALL=C.UTF-8", "TZ=UTC"},
		Stdin: strings.NewReader(""), Stdout: out, Stderr: errOut,
		Host: applet.Host{Procs: tapeProcs{tp}, SocketTable: tapeSockets{tp}, Users: rootUsers{}, Resolver: localResolver{}, Clock: &stillClock{now: sceneTime}},
	}
}

// pathProcs is a part Procs as on another system than Linux, which gives the
// paths of the open files, and no links to them. fds is nil on a system that
// gives no open files.
type pathProcs struct {
	fds map[string]string
}

func (pathProcs) PIDs() ([]int, error) { return []int{7}, nil }

func (p pathProcs) ReadFile(_ int, name string) ([]byte, error) {
	text, ok := map[string]string{
		"stat": "7 (demo) S 1 7 7 0 -1 0", "status": "Name:\tdemo\nUid:\t501\t501\t501\t501\n",
		"maps": "1000-2000 r-xp 00000000 00:00 0 /bin/demo\n3000-4000 r-xp 00000000 00:00 0 /lib/x\n", "fdinfo/1": "pos:\t0\nflags:\t01\n",
	}[name]
	if !ok {
		return nil, errors.ErrUnsupported
	}
	return []byte(text), nil
}

func (p pathProcs) ReadLink(_ int, name string) (string, error) {
	if s, ok := map[string]string{"cwd": "/w", "exe": "/bin/demo"}[name]; ok {
		return s, nil
	}
	if s, ok := p.fds[strings.TrimPrefix(name, "fd/")]; ok {
		return s, nil
	}
	return "", errors.ErrUnsupported
}

func (p pathProcs) ReadDir(int, string) ([]string, error) {
	if p.fds == nil {
		return nil, errors.ErrUnsupported
	}
	return []string{"1"}, nil
}

// ownedTable is a part SocketTable that names the owners of a socket, and has
// no table of UDP.
type ownedTable struct{ fd int }

func (o ownedTable) ListSockets(_ context.Context, q applet.SocketQuery) (*applet.SocketList, error) {
	if q.Kind != applet.SocketTCP {
		return nil, errors.ErrUnsupported
	}
	return &applet.SocketList{Sockets: []applet.Socket{{
		Kind: applet.SocketTCP, Family: 4, State: applet.SocketListening, Local: netip.MustParseAddrPort("127.0.0.1:22"),
		Peer: netip.MustParseAddrPort("0.0.0.0:0"), Owners: []applet.SocketOwner{{PID: 7, FD: o.fd}},
	}}}, nil
}

// TestOtherSystems checks lsof over the parts of the systems without /proc.
func TestOtherSystems(t *testing.T) {
	tp := tape{}
	for i, name := range []string{"/w", "/w/out", "/bin/demo", "/lib/x"} {
		tp[fileKey("stat", name[1:])] = info(3, i+1)
		tp[fileKey("lstat", name[1:])] = info(3, i+1)
	}
	const (
		partial = "lsof: WARNING: this system gives only the open files with a path, and the sockets. Pipes and other files without a path are not here.\n"
		none    = "lsof: WARNING: this system does not list the open files of a process. Only the working folder, the program, the maps and the sockets that it gives are here.\n"
		tables  = "lsof: WARNING: this system does not list the sockets of UDP, UNIX.\n"
	)
	for _, test := range []struct {
		name, args  string
		fds         map[string]string
		fd          int
		out, errOut string
		status      int
	}{
		{"open files with a path", "lsof -Pp 7", map[string]string{"1": "/w/out"}, 4, `COMMAND PID USER  FD   TYPE DEVICE SIZE/OFF NODE NAME
demo      7  501 cwd    REG    0,3        5    1 /w
demo      7  501 txt    REG    0,3        5    3 /bin/demo
demo      7  501 mem    REG    0,3        5    4 /lib/x
demo      7  501   1w   REG    0,3        5    2 /w/out
demo      7  501   4u  IPv4                  TCP localhost:22 (LISTEN)
`, tables + partial, 0},
		{"a descriptor that is not known", "lsof -a -nPi -p 7", map[string]string{"1": "/w/out"}, -1, `COMMAND PID USER FD   TYPE DEVICE SIZE/OFF NODE NAME
demo      7  501 ?u  IPv4                  TCP 127.0.0.1:22 (LISTEN)
`, tables, 0},
		{"no open files", "lsof -wp 7 -Ffn", nil, 4, "p7\nfcwd\nn/w\nftxt\nn/bin/demo\nfmem\nn/lib/x\nf4\nnlocalhost:ssh\n", "", 0},
		{"no open files, with the message", "lsof -a -p 7 -d cwd -Fn", nil, 4, "p7\nn/w\n", tables + none, 0},
		{"a file by name", "lsof -t out", map[string]string{"1": "/w/out"}, 4, "7\n", "", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			inv := fakeRun(tp, test.args, &out, &errOut)
			inv.Host.Procs, inv.Host.SocketTable = pathProcs{test.fds}, ownedTable{test.fd}
			status := Lsof.Run(t.Context(), inv).Status
			if out.String() != test.out || errOut.String() != test.errOut || status != test.status {
				t.Errorf("got\n%s%s%d\nwant\n%s%s%d", out.String(), errOut.String(), status, test.out, test.errOut, test.status)
			}
		})
	}
}

// TestSearchLimit checks that lsof lists nothing after a search with -c that takes
// too many steps (D120). It changes the limit of the package, so it does not run
// beside other tests.
func TestSearchLimit(t *testing.T) {
	old := regex.SetDefaultLimit(1)
	defer regex.SetDefaultLimit(old)
	const want = "lsof: -c (.).*\\1: the regular expression takes too many steps\n"
	var out, errOut bytes.Buffer
	st := Lsof.Run(t.Context(), fakeRun(fakeTape(nil), `lsof -c /(.).*\1/`, &out, &errOut)).Status
	if out.Len() != 0 || errOut.String() != want || st != 1 {
		t.Errorf("got %q, %q, %d, want nothing, %q, 1", out.String(), errOut.String(), st, want)
	}
}

// TestRepeat checks that -r ends when its context ends, and that +r ends with
// the first empty listing.
func TestRepeat(t *testing.T) {
	tp := fakeTape(map[string]string{`stat 7 "fd/3"`: info(9, 4)})
	var out, errOut bytes.Buffer
	inv := fakeRun(tp, "lsof -r1 -a -p 7 -d 3 -t", &out, &errOut)
	ctx, cancel := context.WithCancel(t.Context())
	inv.Host.Clock = &endingClock{stillClock: &stillClock{now: sceneTime}, left: 3, end: cancel}
	Lsof.Run(ctx, inv)
	if want := strings.Repeat("7\n=======\n", 3); out.String() != want {
		t.Errorf("-r wrote %q, want %q", out.String(), want)
	}
	out.Reset()
	inv = fakeRun(tp, "lsof +r1 -a -p 7 -d 3 -t", &out, &errOut)
	inv.Host.Clock = &endingClock{stillClock: &stillClock{now: sceneTime}, left: 2, end: func() { tp["pids"] = "" }}
	if status := Lsof.Run(t.Context(), inv).Status; status != 0 || out.String() != "7\n=======\n7\n=======\n" {
		t.Errorf("+r wrote %q with the status %d", out.String(), status)
	}
}

// endingClock is a clock that calls end in its sleep number left.
type endingClock struct {
	*stillClock
	left int
	end  func()
}

func (c *endingClock) Sleep(ctx context.Context, d time.Duration) error {
	if c.left--; c.left <= 0 {
		c.end()
	}
	return c.stillClock.Sleep(ctx, d)
}

// TestHelp checks the texts that lsof has in the words of hail.
func TestHelp(t *testing.T) {
	for _, test := range []struct {
		args, out, errOut string
		status            int
	}{
		{"lsof -h", "", usageText + helpText, 0},
		{"lsof -F?", "", fieldHelp, 0},
		{"lsof -Z", "", "lsof: illegal option character: Z\n" + usageText + moreHelp, 1},
		{"lsof -E", "", "lsof: hail does not have the option -E, for the ends of pipes and sockets\n" + usageText + moreHelp, 1},
	} {
		var out, errOut bytes.Buffer
		status := Lsof.Run(t.Context(), fakeRun(tape{}, test.args, &out, &errOut)).Status
		if out.String() != test.out || errOut.String() != test.errOut || status != test.status {
			t.Errorf("%s gave %q, %q and %d", test.args, out.String(), errOut.String(), status)
		}
	}
}

// TestSystem finds the files and the sockets of this process on the system
// that runs the test.
func TestSystem(t *testing.T) {
	name := filepath.Join(t.TempDir(), "held")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	run := func(args ...string) (string, string, int) {
		inv := applet.Process(Lsof)
		var out, errOut bytes.Buffer
		inv.Args, inv.Stdout, inv.Stderr = append([]string{"lsof"}, args...), &out, &errOut
		status := Lsof.Run(t.Context(), inv).Status
		return out.String(), errOut.String(), status
	}
	pid := fmt.Sprint(os.Getpid())
	out, errOut, status := run("-a", "-p", pid, "-d", "cwd,txt", "-Ffn")
	if strings.Contains(errOut, "reading the processes") {
		t.Skipf("the system gives no processes: %s", errOut)
	}
	want := "\nftxt\n"
	if runtime.GOOS == "openbsd" {
		// OpenBSD does not give the path of a program.
		want = "\nfcwd\n"
	}
	if status != 0 || !strings.Contains(out, want) {
		t.Errorf("%q of this process is not there: %q, %q, %d", want, out, errOut, status)
	}
	switch runtime.GOOS {
	case "linux", "darwin", "freebsd":
		if out, errOut, status := run("-t", name); strings.TrimSpace(out) != pid || status != 0 {
			t.Errorf("lsof -t %s gave %q, %q, %d", name, out, errOut, status)
		}
	}
	if runtime.GOOS == "netbsd" && os.Getuid() != 0 {
		t.Skip("NetBSD names the process of a socket to root only")
	}
	// The package net of TinyGo does not say which port it got.
	l, err := applet.SystemHost().Sockets.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if errors.Is(err, errors.ErrUnsupported) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	addr := l.Addr().String()
	out, errOut, status = run("-a", "-nP", "-iTCP@"+addr, "-p", pid)
	if strings.Contains(errOut, "does not list the sockets of TCP") {
		t.Skip("the system gives no table of TCP")
	}
	if status != 0 || !strings.Contains(out, "TCP "+addr+" (LISTEN)") {
		t.Errorf("the listener %s is not there: %q, %q, %d", addr, out, errOut, status)
	}
}

// FuzzRun checks that no command line and no file of /proc makes lsof fail
// without a status, or write a control character.
func FuzzRun(f *testing.F) {
	f.Add("-p 7 -F0", "1000-2000 r-xp 00000000 00:09 4 /lib/x\n", "pos:\t0\nflags:\t02\ntfd: 4\n", "1: POSIX  ADVISORY  WRITE 7 00:09:4 0 EOF\n", "/w/f")
	f.Add("-J -iTCP@[::1]:1-5,ssh -sTCP:^LISTEN", "x", "flags:", ": : :", "anon_inode:[eventpoll]")
	f.Add("+fg +L2 -K -r1c2 +c 3 f /", "0-0 - 0 a:b 5 /x (deleted)", "", "", "socket:[5]")
	f.Add("-J", "", "", "", ":[")
	f.Fuzz(func(t *testing.T, args, maps, fdinfo, locks, link string) {
		tp := fakeTape(map[string]string{
			`file 7 "maps"`: maps, `file 7 "fdinfo/3"`: fdinfo, `file 0 "locks"`: locks, `link 7 "fd/3"`: strings.TrimLeft(link, "!"),
			`stat 7 "fd/3"`: info(9, 4), `file self "mountinfo"`: maps,
		})
		var out, errOut bytes.Buffer
		inv := fakeRun(tp, "lsof "+args, &out, &errOut)
		// A repetition ends with its context.
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		inv.Host.Clock = &endingClock{stillClock: &stillClock{now: sceneTime}, left: 3, end: cancel}
		res := Lsof.Run(ctx, inv)
		if res.Status != 0 && res.Status != 1 && ctx.Err() == nil {
			t.Errorf("the status is %d", res.Status)
		}
		for _, r := range strings.ReplaceAll(out.String()+errOut.String(), "\x00", "") {
			if r < ' ' && r != '\n' || r >= 0x7f && r < 0xa0 {
				t.Fatalf("the output has the character %U: %q", r, out.String()+errOut.String())
			}
		}
	})
}

// TestInfoText checks that a description of a file goes through a tape.
func TestInfoText(t *testing.T) {
	tp := tape{}
	in := &tapeInfo{name: "x", size: 5, mode: 0o644 | fs.ModeCharDevice | fs.ModeDevice, st: vfs.FileStat{Dev: joinDevice(8, 2), Ino: 7, Nlink: 1, UID: 3, Rdev: joinDevice(1, 3)}}
	s, err := encodeInfo(in, nil)
	tp.add("k", s, err)
	out, err := tp.info("k", "x")
	if err != nil || out.Mode() != in.mode || out.Size() != 5 || *out.Sys().(*vfs.FileStat) != in.st {
		t.Errorf("got %+v, %v", out, err)
	}
}
