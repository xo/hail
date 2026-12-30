package lsfd

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/openfiles/tapes"
)

// info returns a description of a file for a tape.
func info(mode fs.FileMode, dev, rdev string) string {
	return fmt.Sprintf("%d 80 dev=%s ino=7 nlink=1 uid=5 rdev=%s", mode, dev, rdev)
}

// socketInfo returns a description of the socket inode for a tape.
func socketInfo(inode int) string {
	return fmt.Sprintf("%d 0 dev=0,8 ino=%d nlink=1 uid=5 rdev=0,0", fs.ModeSocket, inode)
}

// fakeTape is a system with the process 7, which has one file of each kind that
// the scene of the goldens cannot have.
func fakeTape() tapes.Tape {
	tp := tapes.Tape{
		"pids": "7", `file 7 "stat"`: "7 (demo) S 1 7 7 0 -1 0", `file 7 "status"`: "Name:\tdemo\nUid:\t1000\t5\t0\t0\n",
		`file 7 "mountinfo"`:                   "1 0 8:2 / / rw - ext4 none rw\n2 1 0:31 / /b rw - btrfs none rw\n3 1 0:40 / /n\\040m rw - nfs4 x:/y rw\n",
		`link 7 "ns/mnt"`:                      "mnt:[1]",
		`stat fs "/b"`:                         info(fs.ModeDir, "0,32", "0,0"),
		`file 0 "devices"`:                     "Character devices:\n  4 /dev/vc/0\n  4 tty\n 10 misc\n189 usb_device\n\nBlock devices:\n  8 sd\n253 device-mapper\n",
		`file 0 "misc"`:                        "232 kvm\n",
		`file 0 "tty/drivers"`:                 "serial /dev/ttyS 4 64-95 serial\n/dev/vc/0 /dev/vc/0 4 0 system:vtmaster\nbad line\n",
		`file 0 "partitions"`:                  "major minor  #blocks  name\n\n   8        2  100 sda2\n 253        0  50 dm-0\n",
		`link 7 "ns/net"`:                      "net:[2]",
		`stat 7 "ns/net"`:                      info(0, "0,4", "0,0"),
		`file 7 "net/udplite"`:                 "title\n 1: 0100007F:0035 00000000:0000 07 0:0 0:0 0 5 0 70 2 0 0\n",
		`file 7 "net/unix"`:                    "title\n0: 2 0 00010000 0001 01 72 /run/a\n",
		`file 7 "net/netlink"`:                 "title\n0 19 -5 1 0 0 0 2 0 73\n",
		`xattr 7 "fd/9 system.sockprotoname"`:  "UDP-Lite\x00",
		`xattr 7 "fd/10 system.sockprotoname"`: "AF_VSOCK\x00",
		`xattr 7 "fd/11 system.sockprotoname"`: "UNIX\x00",
		`xattr 7 "fd/12 system.sockprotoname"`: "NETLINK\x00",
		"sockets vsock 0":                      fmt.Sprintf(`{"Sockets":[{"Kind":%d,"Type":5,"State":1,"LocalID":2,"LocalPort":10,"PeerID":4294967295,"PeerPort":4294967295,"Inode":71}]}`, applet.SocketVsock),
		"socketns 7 9":                         "77",
	}
	var fds []string
	for fd, f := range []struct{ link, info, fdinfo string }{
		{"/dev/sda2", info(fs.ModeDevice, "0,6", "8,2"), "mnt_id:\t1\n"},
		{"/dev/sr0", info(fs.ModeDevice, "0,6", "11,0"), ""},
		{"/f", info(0, "8,2", "0,0"), ""},
		{"/b/f", info(0, "0,32", "0,0"), ""},
		{"/n m/f", info(0, "0,40", "0,0"), ""},
		{"/dev/ttyS1", info(fs.ModeDevice|fs.ModeCharDevice, "0,6", "4,65"), ""},
		{"/dev/bus/usb/001/002", info(fs.ModeDevice|fs.ModeCharDevice, "0,6", "189,1"), ""},
		{"/dev/kvm", info(fs.ModeDevice|fs.ModeCharDevice, "0,6", "10,232"), ""},
		{"/dev/fuse", info(fs.ModeDevice|fs.ModeCharDevice, "0,6", "10,229"), ""},
		{"socket:[70]", socketInfo(70), ""},
		{"socket:[71]", socketInfo(71), ""},
		{"socket:[72]", socketInfo(72), ""},
		{"socket:[73]", socketInfo(73), ""},
		{"anon_inode:bpf-map", info(0, "0,16", "0,0"), "map_type:\t3\nmap_id:\t41\n"},
		{"anon_inode:bpf-prog", info(0, "0,16", "0,0"), "prog_type:\t99\nprog_tag:\tabc\nprog_id:\t42\n"},
		{"anon_inode:[signalfd]", info(0, "0,16", "0,0"), "sigmask:\t0000000000000000\n"},
		{"anon_inode:[timerfd]", info(0, "0,16", "0,0"), "clockid: 8\nit_value: (3, 5)\nit_interval: (0, 20)\n"},
		{"/queue", info(0, "0,20", "0,0"), ""},
		{"/x\n\x1b[31m", info(0, "8,2", "0,0"), "lock:\t1: POSIX  ADVISORY  READ 7 08:02:7 0 EOF\n"},
	} {
		n := fmt.Sprint(fd)
		fds = append(fds, n)
		tp[`link 7 "fd/`+n+`"`], tp[`stat 7 "fd/`+n+`"`] = f.link, f.info
		tp[`file 7 "fdinfo/`+n+`"`] = "pos:\t0\nflags:\t0100002\n" + f.fdinfo
	}
	tp[`dir 7 "fd"`] = strings.Join(fds, " ")
	return tp
}

// TestKinds checks the files that the scene of the goldens cannot have, and
// what hail does otherwise than the reference: it names the owner of a file.
func TestKinds(t *testing.T) {
	for _, test := range []struct{ filter, columns, want string }{
		{"FD >= 0", "FD,TYPE,SOURCE,NAME", `FD TYPE SOURCE NAME
0 BLK sda2 /dev/sda2
1 BLK 11:0 /dev/sr0
2 REG sda2 /f
3 REG btrfs:32 /b/f
4 REG nfs4 /n\x20m/f
5 CHR ttyS:65 /dev/ttyS1
6 CHR usb_device:1 /dev/bus/usb/001/002
7 CHR misc:kvm /dev/kvm
8 CHR misc:229 /dev/fuse
9 UDP-Lite sockfs state=close\x20laddr=127.0.0.1:53
10 AF_VSOCK sockfs state=established\x20type=seqpacket\x20laddr=host:10\x20raddr=*:*
11 UNIX sockfs state=listen\x20path=/run/a\x20type=stream
12 NETLINK sockfs protocol=ecryptfs\x20lport=4294967291\x20groups=1
13 bpf-map anon_inodefs id=41\x20type=prog-array
14 bpf-prog anon_inodefs id=42\x20type=unknown(99)\x20tag=abc
15 signalfd anon_inodefs anon_inode:[signalfd]
16 timerfd anon_inodefs clockid=realtime-alarm\x20remaining=3.000000005\x20interval=0.000000020
17 mqueue mqueue /queue
18 REG sda2 /x\x0a\x1b[31m
`},
		{"FD < 9", "UID,USER,OWNER,FUID,MNTID,DEVTYPE,PARTITION,BLKDRV,CHRDRV,MISCDEV", `UID USER OWNER FUID MNTID DEVTYPE PARTITION BLKDRV CHRDRV MISCDEV
5 5 5 5 1 blk sda2 sd  
5 5 5 5 0 blk 11:0 11  
5 5 5 5 0 nodev sda2   
5 5 5 5 0 nodev 0:32   
5 5 5 5 0 nodev 0:40   
5 5 5 5 0 char 0:6  /dev/vc/0 
5 5 5 5 0 char 0:6  usb_device 
5 5 5 5 0 char 0:6  misc kvm
5 5 5 5 0 char 0:6  misc 229
`},
		{"FD > 8 and FD < 13", "UDPLITE.LADDR,UDPLITE.LPORT,INET.RADDR,SOCK.NETNS,VSOCK.LADDR,VSOCK.RCID,VSOCK.LPORT,SOCK.SHUTDOWN,UNIX.IPEER", `UDPLITE.LADDR UDPLITE.LPORT INET.RADDR SOCK.NETNS VSOCK.LADDR VSOCK.RCID VSOCK.LPORT SOCK.SHUTDOWN UNIX.IPEER
127.0.0.1:53 53 0.0.0.0 77    ?? 
    host:10 4294967295 10 ?? 
       ?? 
       ?? 
`},
		{"FD == 13 or FD == 14 or FD == 16 or FD == 18", "BPF-MAP.TYPE.RAW,BPF-PROG.TAG,SIGNALFD.MASK,TIMERFD.CLOCKID,XMODE", `BPF-MAP.TYPE.RAW BPF-PROG.TAG SIGNALFD.MASK TIMERFD.CLOCKID XMODE
3    rw----
 abc   rw----
   realtime-alarm rw----
    rw--l-
`},
	} {
		got := replay(t, fakeTape(), "lsfd -r -p 7 -o "+test.columns+" -Q '"+test.filter+"'", [2]int{})
		if got.Stdout != test.want || got.Stderr != "" || got.Status != 0 {
			t.Errorf("%s: got\n%s%swant\n%s", test.columns, got.Stdout, got.Stderr, test.want)
		}
	}
}

// TestWidth checks that a terminal cuts the names, and that --notruncate and
// --hyperlink do what they say. No byte of a name gets into a link.
func TestWidth(t *testing.T) {
	run := func(args ...string) string {
		var out, errOut bytes.Buffer
		tp := fakeTape()
		inv := &applet.Invocation{
			Args: append([]string{"lsfd", "-n", "-p", "7", "-o", "FD,NAME", "-Q", "FD == 18 or FD == 11"}, args...), Applet: "lsfd", FS: tapes.FS{Tape: tp},
			Env: applet.Environ{"LC_ALL=C.UTF-8"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut,
			Host: applet.Host{Procs: tapes.Procs{Tape: tp}, FileProbe: tapes.Probe{Tape: tp}, Terms: applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 12}, &out)},
		}
		if res := Lsfd.Run(t.Context(), inv); res.Status != 0 || errOut.Len() > 0 {
			t.Errorf("%q: status %d, %s", args, res.Status, errOut.String())
		}
		return out.String()
	}
	for _, test := range []struct {
		args []string
		want string
	}{
		{nil, "11 state=lis\n18 /x\\x0a\\x1\n"},
		{[]string{"-u"}, "11 state=listen path=/run/a type=stream\n18 /x\\x0a\\x1b[31m\n"},
		{[]string{"-u", "--hyperlink"}, "11 state=listen path=/run/a type=stream\n18 \x1b]8;;file:///x%0A%1B%5B31m\x1b\\/x\\x0a\\x1b[31m\x1b]8;;\x1b\\\n"},
		{[]string{"-u", "--hyperlink=never"}, "11 state=listen path=/run/a type=stream\n18 /x\\x0a\\x1b[31m\n"},
	} {
		if got := run(test.args...); got != test.want {
			t.Errorf("%q: got %q, want %q", test.args, got, test.want)
		}
	}
}

// TestUsage checks the runs that write no table.
func TestUsage(t *testing.T) {
	for _, test := range []struct {
		run, out, err string
		status        int
	}{
		{"lsfd word", "", "Try 'lsfd --help' for more information.\n", 1},
		{"lsfd -p -", "", "lsfd: garbage at the end of pid specification: -\n", 1},
		{"lsfd -p +-3", "", "lsfd: garbage at the end of pid specification: +-3\n", 1},
		{"lsfd -p '+7,\t-0' -o PID,FD -Q 'FD == 1' -n", "7 1\n", "", 0},
	} {
		got := replay(t, fakeTape(), strings.ReplaceAll(test.run, `\t`, "\t"), [2]int{})
		if got.Stdout != test.out || got.Stderr != test.err || got.Status != test.status {
			t.Errorf("%s: got %q, %q, %d, want %q, %q, %d", test.run, got.Stdout, got.Stderr, got.Status, test.out, test.err, test.status)
		}
	}
	got := replay(t, fakeTape(), "lsfd -H", [2]int{})
	if n := strings.Count(got.Stdout, "\n"); n != len(columns) || !strings.Contains(got.Stdout, "KTHREAD <boolean> whether") || got.Status != 0 {
		t.Errorf("-H wrote %d lines, status %d", n, got.Status)
	}
}

// TestFlags checks the flags whose numbers differ between the architectures.
func TestFlags(t *testing.T) {
	for _, test := range []struct {
		arch string
		bits uint64
		want string
	}{
		{"amd64", 0o100002, "rdwr,largefile"},
		{"amd64", 0o6250001, "wronly,dsync,direct,directory,cloexec,_sync"},
		{"arm64", 0o6250001, "wronly,dsync,direct,directory,cloexec,_sync"},
		{"amd64", 0o440000, "direct,nofollow"},
		{"arm64", 0o440000, "largefile,directory"},
		{"arm64", 0o300000, "direct,nofollow"},
		{"riscv64", 0o300000, "largefile,directory"},
		{"ppc64le", 0o600000, "direct,largefile"},
		{"amd64", 0o37777777777 &^ 3, "creat,excl,noctty,trunc,append,nonblock,dsync,fasync,direct,largefile,directory,nofollow,noatime,cloexec,_sync,path,_tmpfile"},
	} {
		if got := openFlags(test.arch, test.bits); got != test.want {
			t.Errorf("%s %#o: got %s, want %s", test.arch, test.bits, got, test.want)
		}
	}
}

// TestWaits checks the descriptors that a thread waits for, and arguments that
// lie.
func TestWaits(t *testing.T) {
	order := binary.NativeEndian
	var polls []byte
	for _, fd := range []int32{4, -1, 9} {
		polls = order.AppendUint32(polls, uint32(fd))
		polls = append(polls, 1, 0, 0, 0)
	}
	long := order.AppendUint64(order.AppendUint64(nil, 1<<3|1<<63), 1<<1|1<<9)
	short := order.AppendUint32(order.AppendUint32(nil, 1<<3|1<<31), 1<<1)
	memory := map[uint64][]byte{0x10: polls, 0x20: long, 0x30: short}
	read := func(addr uint64, size int) []byte {
		if size > maxWaits*8 {
			t.Fatalf("a read of %d bytes", size)
		}
		b := memory[addr]
		return b[:min(size, len(b))]
	}
	for _, test := range []struct {
		arch, text string
		want       []int
	}{
		{"amd64", "7 0x10 0x3 0xffffffff 0x0 0x0 0x0 0x7ff 0x40", []int{4, 9}},
		{"amd64", "271 0x10 0x2 0x0 0x0 0x0 0x0 0x7ff 0x40", []int{4}},
		{"amd64", "7 0x10 0xffffffffffffffff 0x0 0x0 0x0 0x0 0x7ff 0x40", []int{4, 9}},
		{"amd64", "7 0x99 0x3 0x0 0x0 0x0 0x0 0x7ff 0x40", nil},
		{"amd64", "23 0x42 0x20 0x0 0x0 0x0 0x0 0x7ff 0x40", []int{3, 63, 65}},
		{"amd64", "270 0x4a 0x0 0x20 0x20 0x0 0x0 0x7ff 0x40", []int{3, 63, 65, 73, 3, 63, 65, 73}},
		{"amd64", "23 0xffffffffffffffff 0x20 0x0 0x0 0x0 0x0 0x7ff 0x40", []int{3, 63, 65, 73}},
		{"arm64", "73 0x10 0x3 0x0 0x0 0x0 0x0 0x7ff 0x40", []int{4, 9}},
		{"arm64", "7 0x10 0x3 0x0 0x0 0x0 0x0 0x7ff 0x40", nil},
		{"arm", "142 0x28 0x30 0x0 0x0 0x0 0x0 0x7ff 0x40", []int{3, 31, 33}},
		{"amd64", "running", nil},
		{"amd64", "-1 0x7ff 0x40", nil},
		{"amd64", "7 x y z w v u", nil},
		{"", "", nil},
	} {
		if got := waits(test.arch, test.text, read); !slices.Equal(got, test.want) {
			t.Errorf("%s %s: got %v, want %v", test.arch, test.text, got, test.want)
		}
	}
}

// TestUnsupported checks the message of a system other than Linux.
func TestUnsupported(t *testing.T) {
	var out, errOut bytes.Buffer
	inv := &applet.Invocation{Args: []string{"lsfd"}, Applet: "lsfd", Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut}
	res := Lsfd.Run(t.Context(), inv)
	if want := "lsfd: cannot list the open files: unsupported operation on " + runtime.GOOS + "\n"; res.Status != 1 || out.Len() > 0 || errOut.String() != want {
		t.Errorf("status %d, %q, %q", res.Status, out.String(), errOut.String())
	}
}

// TestSystem lists the files of this process.
func TestSystem(t *testing.T) {
	name := filepath.Join(t.TempDir(), "held")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	inv := applet.Process(Lsfd)
	var out, errOut bytes.Buffer
	inv.Args, inv.Stdout, inv.Stderr = []string{"lsfd", "-n", "-r", "-p", fmt.Sprint(os.Getpid()), "-o", "FD,MODE,TYPE,NAME", "-Q", `NAME =~ "held$"`}, &out, &errOut
	res := Lsfd.Run(t.Context(), inv)
	if runtime.GOOS != "linux" {
		if want := "lsfd: cannot list the open files: unsupported operation on " + runtime.GOOS + "\n"; res.Status != 1 || errOut.String() != want {
			t.Errorf("status %d, %q", res.Status, errOut.String())
		}
		return
	}
	if want := fmt.Sprintf("%d rw- REG %s\n", f.Fd(), name); res.Status != 0 || out.String() != want || errOut.Len() > 0 {
		t.Errorf("got %q, %q, %d, want %q", out.String(), errOut.String(), res.Status, want)
	}
}
