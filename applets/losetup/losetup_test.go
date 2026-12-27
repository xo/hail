package losetup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/disks/diskstest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of losetup and compares the answers with those of
// util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Losetup)
}

// device is a loop device of a fake system.
type device struct {
	file                                            string
	offset, limit                                   uint64
	autoclear, partscan, dio, readOnly, unused, bad bool
	sector                                          int
	noNode                                          bool
}

// world is a fake system of Linux. No call reaches a loop device of the host.
type world struct {
	fs *diskstest.FS
	// calls holds the calls of the part Loops, and err is what each returns.
	calls []string
	err   error
	last  applet.LoopRequest
	// closed counts the devices that losetup let go.
	closed int
	// status is what a device tells, or nil for a user who cannot ask.
	status   *applet.LoopStatus
	system   string
	terminal bool
	env      applet.Environ
}

func newWorld(devices map[int]device) *world {
	w := &world{fs: diskstest.New(), system: "Linux"}
	w.fs.Write("srv/image", strings.Repeat("x", 1024))
	w.fs.Write("srv/short", "x")
	w.fs.Write("srv/odd", strings.Repeat("x", 1000))
	for n, d := range devices {
		w.add(n, d)
	}
	return w
}

// add adds the loop device n as /sys of Linux shows it.
func (w *world) add(n int, d device) {
	name := fmt.Sprintf("loop%d", n)
	w.fs.Disk(name, 7, uint64(n), strings.NewReader(""), 0)
	if d.noNode {
		if err := w.fs.Remove("dev/" + name); err != nil {
			panic(err)
		}
	}
	for file, data := range d.files(n) {
		w.fs.Write("sys/block/"+name+"/"+file, data+"\n")
	}
}

// files returns the files of the device n in its folder of /sys.
func (d device) files(n int) map[string]string {
	bit := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	files := map[string]string{
		"dev": fmt.Sprintf("7:%d", n), "ro": bit(d.readOnly), "size": "0",
		"queue/logical_block_size": fmt.Sprint(max(d.sector, 512)),
	}
	if !d.unused {
		files["loop/backing_file"] = d.file
		files["loop/offset"], files["loop/sizelimit"] = fmt.Sprint(d.offset), fmt.Sprint(d.limit)
		files["loop/autoclear"], files["loop/partscan"], files["loop/dio"] = bit(d.autoclear), bit(d.partscan), bit(d.dio)
	}
	return files
}

func (w *world) call(format string, args ...any) error {
	w.calls = append(w.calls, fmt.Sprintf(format, args...))
	return w.err
}

func (w *world) Free() (string, error)      { return "/dev/loop7", w.call("free") }
func (w *world) Detach(p string) error      { return w.call("detach %s", p) }
func (w *world) Keep(p string) error        { return w.call("keep %s", p) }
func (w *world) SetCapacity(p string) error { return w.call("capacity %s", p) }
func (w *world) Remove(p string) error      { return w.call("remove %s", p) }

func (w *world) SetSectorSize(p string, n uint64) error { return w.call("sector %s %d", p, n) }
func (w *world) SetDirectIO(p string, on bool) error    { return w.call("direct %s %t", p, on) }

func (w *world) Attach(r applet.LoopRequest) (applet.Loop, error) {
	w.last = r
	if err := w.call("attach"); err != nil {
		return applet.Loop{}, err
	}
	p := r.Device
	if p == "" {
		p = "/dev/loop7"
	}
	return applet.Loop{Path: p, Close: func() error { w.closed++; return nil }}, nil
}

func (w *world) Status(string) (applet.LoopStatus, error) {
	if w.status == nil {
		return applet.LoopStatus{}, syscall.EACCES
	}
	return *w.status, nil
}

// do runs losetup, and returns the output, the errors and the status.
func (w *world) do(args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: append([]string{"losetup"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: w.fs, Dir: "/srv", Env: append(applet.Environ{"LC_ALL=C"}, w.env...),
		Host: applet.Host{System: &applet.FixedSystem{Info: applet.Uname{Sysname: w.system}}, Loops: w},
	}
	if w.terminal {
		inv.Host.Terms = applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 80}, &stdout, &stderr)
	}
	st := Losetup.Run(context.Background(), inv).Status
	return stdout.String(), stderr.String(), st
}

// TestActions checks the calls of each action.
func TestActions(t *testing.T) {
	devices := map[int]device{0: {file: "/srv/image"}, 1: {file: "/x", offset: 512}, 10: {file: "/y"}, 3: {unused: true}}
	tests := []struct {
		args  string
		out   string
		calls string
	}{
		{"-f", "/dev/loop7\n", "free"},
		{"-d /dev/loop1 loop0", "", "detach /dev/loop1,detach /dev/loop0"},
		{"-D", "", "detach /dev/loop0,detach /dev/loop1,detach /dev/loop10"},
		{"-c /dev/loop1", "", "capacity /dev/loop1"},
		{"-b 4K loop1", "", "sector /dev/loop1 4096"},
		{"--direct-io loop1", "", "direct /dev/loop1 true"},
		{"--direct-io=off loop1", "", "direct /dev/loop1 false"},
		{"--remove loop3 loop1", "", "remove /dev/loop3,remove /dev/loop1"},
		{"-f image", "", "attach"},
		{"-f --show image", "/dev/loop7\n", "attach"},
		{"--show loop3 image", "/dev/loop3\n", "attach"},
	}
	for _, tt := range tests {
		w := newWorld(devices)
		out, errs, st := w.do(strings.Fields(tt.args)...)
		if got := strings.Join(w.calls, ","); out != tt.out || errs != "" || st != 0 || got != tt.calls {
			t.Errorf("%s: got %q, %q, %d, the calls %q, want %q, %q", tt.args, out, errs, st, got, tt.out, tt.calls)
		}
	}
	for _, tt := range tests {
		w := newWorld(devices)
		w.err = fmt.Errorf("LOOP: %w", syscall.EBUSY)
		if out, errs, st := w.do(strings.Fields(tt.args)...); out != "" || !strings.HasSuffix(errs, ": Device or resource busy\n") || st != 1 {
			t.Errorf("%s after an error: got %q, %q, %d", tt.args, out, errs, st)
		}
	}
}

// TestCreate checks what the part Loops gets for a new device.
func TestCreate(t *testing.T) {
	w := newWorld(nil)
	if err := vfs.Symlink(w.fs.Mem, "image", "srv/link"); err != nil {
		t.Fatal(err)
	}
	args := strings.Fields("/dev/loop5 link -o 1K --sizelimit 2KB -r -P -b 1024 --direct-io --loop-ref name")
	if out, errs, st := w.do(args...); out != "" || errs != "" || st != 0 || w.closed != 1 {
		t.Fatalf("got %q, %q, %d, closed %d", out, errs, st, w.closed)
	}
	want := applet.LoopRequest{
		File: "/srv/image", Device: "/dev/loop5", Offset: 1024, SizeLimit: 2000, ReadOnly: true, Keep: true,
		PartScan: true, DirectIO: true, SectorSize: 1024, Ref: "name",
	}
	if !reflect.DeepEqual(w.last, want) {
		t.Errorf("got %+v, want %+v", w.last, want)
	}
	for _, tt := range []struct{ args, errs string }{
		{"-f missing", "losetup: missing: failed to set up loop device: No such file or directory\n"},
		{"loop5 missing", "losetup: /dev/loop5: failed to set up loop device: No such file or directory\n"},
		{"-f /srv", "losetup: /srv: failed to set up loop device: Is a directory\n"},
		{"-f -b 0 image", "losetup: image: failed to set up loop device: Invalid argument\n"},
	} {
		w := newWorld(nil)
		if _, errs, st := w.do(strings.Fields(tt.args)...); errs != tt.errs || st != 1 || len(w.calls) != 0 {
			t.Errorf("%s: got %q, %d, %q, want %q", tt.args, errs, st, w.calls, tt.errs)
		}
	}
	for name, want := range map[string]string{"short": "fewer than 512 bytes", "odd": "does not end at a sector", "image": ""} {
		if _, errs, st := newWorld(nil).do("-f", name); st != 0 || (want == "") != (errs == "") || !strings.Contains(errs, want) {
			t.Errorf("%s: got %q, %d", name, errs, st)
		}
	}
}

// TestNoOverlap checks --nooverlap.
func TestNoOverlap(t *testing.T) {
	for _, tt := range []struct {
		name, args string
		device     device
		out, errs  string
		calls      string
	}{
		{"the same part", "-L -f --show image", device{file: "/srv/image"}, "/dev/loop4\n", "", "keep /dev/loop4"},
		{"a part inside", "-L -f --show -o 512 image", device{file: "/srv/image"}, "", "losetup: image: overlapping loop device exists\n", ""},
		{"a part beside", "-L -f --show -o 512 image", device{file: "/srv/image", limit: 512}, "/dev/loop7\n", "", "attach"},
		{"another file", "-L -f --show image", device{file: "/srv/odd"}, "/dev/loop7\n", "", "attach"},
		{"a device that cannot be written", "-L -f --show image", device{file: "/srv/image", readOnly: true}, "", "losetup: image: overlapping read-only loop device exists\n", ""},
		{"both read-only", "-L -r -f --show image", device{file: "/srv/image", readOnly: true}, "/dev/loop4\n", "", "keep /dev/loop4"},
	} {
		w := newWorld(map[int]device{4: tt.device})
		out, errs, st := w.do(strings.Fields(tt.args)...)
		if out != tt.out || errs != tt.errs || (st == 0) != (tt.errs == "") || strings.Join(w.calls, ",") != tt.calls {
			t.Errorf("%s: got %q, %q, %d, %q", tt.name, out, errs, st, w.calls)
		}
	}
}

// TestStatus checks what losetup shows of a device that tells its status.
func TestStatus(t *testing.T) {
	w := newWorld(map[int]device{0: {file: "/srv/image", offset: 512}, 1: {file: "/srv/odd"}, 3: {unused: true}})
	info, err := fs.Stat(w.fs, "srv/image")
	if err != nil {
		t.Fatal(err)
	}
	st, _ := vfs.StatOf(info)
	w.status = &applet.LoopStatus{Major: uint32(st.Dev >> 8), Minor: uint32(st.Dev & 0xff), Inode: st.Ino, Ref: "ref"}
	want := fmt.Sprintf("/dev/loop0: [%04d]:%d (/srv/image), offset 512\n", st.Dev, st.Ino)
	if out, errs, st := w.do("loop0"); out != want || errs != "" || st != 0 {
		t.Errorf("got %q, %q, %d, want %q", out, errs, st, want)
	}
	want = fmt.Sprintf("BACK-INO BACK-MAJ BACK-MIN REF\n%d %d %d ref\n", st.Ino, st.Dev>>8, st.Dev&0xff)
	if out, errs, st := w.do("--raw", "-O", "back-ino,BACK-MAJ,BACK-MIN,REF", "loop0"); out != want || errs != "" || st != 0 {
		t.Errorf("got %q, %q, %d, want %q", out, errs, st, want)
	}
	// The number of the file counts, not its path.
	if out, _, _ := w.do("-n", "-O", "NAME", "-j", "image"); out != "/dev/loop0\n/dev/loop1\n" {
		t.Errorf("-j with the status: got %q", out)
	}
	w.status = nil
	if out, _, _ := w.do("-n", "-O", "NAME", "-j", "image"); out != "/dev/loop0\n" {
		t.Errorf("-j without the status: got %q", out)
	}
	for args, want := range map[string]string{
		"loop3":     "losetup: /dev/loop3: No such device or address\n",
		"loop9":     "losetup: /dev/loop9: No such file or directory\n",
		"-l loop9":  "losetup: /dev/loop9: No such file or directory\n",
		"/srv/odd":  "losetup: /srv/odd: Inappropriate ioctl for device\n",
		"-l -O X":   "losetup: unknown column: X\n",
		"-l -O NO,": "losetup: unknown column: NO,\n",
	} {
		if out, errs, st := w.do(strings.Fields(args)...); out != "" || errs != want || st != 1 {
			t.Errorf("%s: got %q, %q, %d, want %q", args, out, errs, st, want)
		}
	}
}

// TestTerminal checks that no control character of a path reaches a terminal
// (D82).
func TestTerminal(t *testing.T) {
	w := newWorld(map[int]device{0: {file: "/x\x1b[31m\u009b\n"}})
	w.terminal = true
	for _, args := range []string{"-a", "-l", "-J", "--raw", "loop0", "/dev/\x1b[31m", "-d \x1b[31m", "-O \x1b[31m", "-f \x1b[31m"} {
		out, errs, _ := w.do(strings.Split(args, " ")...)
		for _, r := range out + errs {
			if r < ' ' && r != '\n' || r >= 0x7f && r < 0xa0 {
				t.Errorf("%q writes the character %q: %q, %q", args, r, out, errs)
				break
			}
		}
	}
}

// TestOtherSystem checks the message on a system without loop devices.
func TestOtherSystem(t *testing.T) {
	for system, want := range map[string]string{
		"Darwin": "Use hdiutil", "FreeBSD": "Use mdconfig", "NetBSD": "Use vnconfig", "OpenBSD": "Use vnconfig", "Windows_NT": "no loop devices",
	} {
		w := newWorld(nil)
		w.system = system
		for _, args := range [][]string{nil, {"-a"}, {"-f", "image"}} {
			if out, errs, st := w.do(args...); out != "" || !strings.Contains(errs, want) || st != 1 || len(w.calls) != 0 {
				t.Errorf("%s, %q: got %q, %q, %d", system, args, out, errs, st)
			}
		}
	}
}

// TestSystemLoops checks that the part Loops of another system fails
// with ErrUnsupported, and that losetup of Linux names the reason for a wrong
// device. It gives the part no path of a loop device.
func TestSystemLoops(t *testing.T) {
	l := applet.SystemHost().Loops
	if l == nil {
		t.Fatal("the host has no part Loops")
	}
	dir := t.TempDir()
	for name, err := range map[string]error{
		"Detach": l.Detach(dir), "Keep": l.Keep(dir), "SetCapacity": l.SetCapacity(dir),
		"SetSectorSize": l.SetSectorSize(dir, 512), "SetDirectIO": l.SetDirectIO(dir, true), "Remove": l.Remove(dir),
	} {
		if !errors.Is(err, errors.ErrUnsupported) && !errors.Is(err, syscall.ENOTTY) {
			t.Errorf("%s of a folder: got %v", name, err)
		}
	}
	if _, err := l.Status(dir); !errors.Is(err, errors.ErrUnsupported) && !errors.Is(err, syscall.ENOTTY) {
		t.Errorf("Status of a folder: got %v", err)
	}
}

// TestRealDevice sets up, changes and detaches a loop device of the kernel.
// The device belongs to the whole host, and needs root, so the test runs only
// when HAIL_TEST_LOOP is 1.
func TestRealDevice(t *testing.T) {
	if os.Getenv("HAIL_TEST_LOOP") != "1" || runtime.GOOS != "linux" || os.Geteuid() != 0 {
		t.Skip("needs Linux, root and HAIL_TEST_LOOP=1")
	}
	image := filepath.Join(t.TempDir(), "image")
	if err := os.WriteFile(image, make([]byte, 4<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	do := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"losetup"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
			FS: vfs.OS(), Dir: "/", Env: applet.Environ{"LC_ALL=C"}, Host: applet.SystemHost(),
		}
		if st := Losetup.Run(context.Background(), inv).Status; st != 0 || stderr.Len() > 0 {
			t.Errorf("%q: got %d, %q", args, st, stderr.String())
		}
		return stdout.String()
	}
	device := strings.TrimSpace(do("-f", "--show", "-o", "1M", "--sizelimit", "1M", image))
	if !strings.HasPrefix(device, "/dev/loop") {
		t.Fatalf("got the device %q", device)
	}
	detached := false
	defer func() {
		if !detached {
			do("-d", device)
		}
	}()
	columns := func() string {
		return do("-n", "--raw", "-O", "NAME,OFFSET,SIZELIMIT,AUTOCLEAR,RO,LOG-SEC,BACK-FILE", device)
	}
	if got, want := columns(), device+" 1048576 1048576 0 0 512 "+image+"\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := do("-n", "-O", "NAME", "-j", image); got != device+"\n" {
		t.Errorf("-j: got %q", got)
	}
	do("-c", device)
	do("-b", "4096", device)
	if got, want := columns(), device+" 1048576 1048576 0 0 4096 "+image+"\n"; got != want {
		t.Errorf("after -b: got %q, want %q", got, want)
	}
	do("-d", device)
	detached = true
	// When another program reads the device, such as udev, the kernel detaches it
	// after that program closes it.
	got := do("-j", image)
	for i := 0; got != "" && i < 100; i++ {
		time.Sleep(100 * time.Millisecond)
		got = do("-j", image)
	}
	if got != "" {
		t.Errorf("10 seconds after -d: got %q", got)
	}
}
