package mount

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/disks/diskstest"
	"github.com/xo/hail/applets/internal/superblock/samples"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// runSteps ends the process when args ask for the commands of
// namespace_test.go. Only Linux has it.
var runSteps func(args []string)

// TestMain lets the binary of the tests be the starter of the programs that
// run in new namespaces, and one of these programs.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	if runSteps != nil {
		runSteps(os.Args)
	}
	os.Exit(m.Run())
}

// TestGolden runs the cases of mount and umount and compares the answers with
// those of util-linux.
func TestGolden(t *testing.T) {
	for _, test := range []struct {
		name string
		cmd  *applet.Command
	}{{"mount", Mount}, {"umount", Umount}} {
		t.Run(test.name, func(t *testing.T) {
			applettest.GoldenFile(t, test.cmd, test.name)
		})
	}
}

// fakeMounter records the calls and answers them with err.
type fakeMounter struct {
	requests []applet.MountRequest
	unmounts []string
	how      []applet.UnmountFlags
	loops    []applet.LoopRequest
	detached []string
	closed   int
	// mountErr and unmountErr return the error of a call.
	mountErr   func(applet.MountRequest) error
	unmountErr func(string) error
	loopErr    error
	loop       applet.Loop
}

func (m *fakeMounter) Mount(r applet.MountRequest) error {
	m.requests = append(m.requests, r)
	if m.mountErr != nil {
		return m.mountErr(r)
	}
	return nil
}

func (m *fakeMounter) Unmount(target string, how applet.UnmountFlags) error {
	m.unmounts = append(m.unmounts, target)
	m.how = append(m.how, how)
	if m.unmountErr != nil {
		return m.unmountErr(target)
	}
	return nil
}

// fakeLoops records the loop devices that mount asks for.
type fakeLoops struct {
	applet.Loops
	m *fakeMounter
}

func (l fakeLoops) Attach(r applet.LoopRequest) (applet.Loop, error) {
	m := l.m
	m.loops = append(m.loops, r)
	if m.loopErr != nil {
		return applet.Loop{}, m.loopErr
	}
	loop := m.loop
	if loop.Path == "" {
		loop.Path = "/dev/loop7"
	}
	loop.Close = func() error { m.closed++; return nil }
	return loop, nil
}

func (l fakeLoops) Detach(path string) error {
	l.m.detached = append(l.m.detached, path)
	return nil
}

// fakeRunner records the programs that mount runs.
type fakeRunner struct {
	argv   [][]string
	status int
}

func (r *fakeRunner) Run(_ context.Context, _ *applet.Invocation, argv []string) (applet.Result, error) {
	r.argv = append(r.argv, slices.Clone(argv))
	return applet.Exit(r.status), nil
}

// world is a system in memory.
type world struct {
	t      *testing.T
	mem    *diskstest.FS
	m      *fakeMounter
	run    *fakeRunner
	system string
	points applet.Mounts
	env    applet.Environ
	uid    int
	// terminal makes the outputs a terminal.
	terminal bool
}

// table is the table of the mounts of a world.
const table = `20 1 8:1 / / rw,relatime shared:1 - ext4 /dev/sda1 rw,errors=remount-ro
21 20 0:20 / /proc rw,nosuid,nodev,noexec shared:2 - proc proc rw
22 20 0:21 / /tmp rw,nosuid,nodev - tmpfs tmpfs rw,size=1024k
23 20 8:1 /srv/data /mnt/bind rw,relatime - ext4 /dev/sda1 rw,errors=remount-ro
24 22 0:22 / /tmp/a\040b rw - tmpfs none rw
25 20 7:3 / /mnt/image ro - squashfs /dev/loop3 ro
26 25 0:23 / /mnt/image/x rw - tmpfs none rw
27 20 0:24 / /mnt/remote rw - fuse.sshfs host:/x rw,user_id=0
`

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, mem: diskstest.New(), m: &fakeMounter{}, run: &fakeRunner{}, system: "Linux"}
	for _, d := range []string{"/proc/self", "/etc", "/dev/disk/by-label", "/dev/disk/by-uuid", "/dev/disk/by-partuuid", "/dev/mapper", "/sbin", "/usr/sbin", "/run/mount", "/tmp/a b", "/mnt/bind", "/mnt/image/x", "/mnt/remote", "/mnt/new", "/srv/data", "/sys/block/loop3/loop", "/home"} {
		for i, r := range d + "/" {
			if r != '/' || i == 0 {
				continue
			}
			if err := w.mem.Mkdir(d[1:i], 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
				t.Fatal(err)
			}
		}
	}
	w.write("/proc/self/mountinfo", table)
	w.write("/proc/filesystems", "nodev\ttmpfs\nnodev\tproc\nnodev\toverlay\n\text4\n\tsquashfs\n\tvfat\n")
	w.write("/sys/block/loop3/loop/backing_file", "/srv/image\n")
	w.write("/sys/block/loop3/loop/offset", "0\n")
	w.write("/sys/block/loop3/loop/sizelimit", "0\n")
	w.write("/sys/block/loop3/ro", "0\n")
	for name, number := range map[string]uint64{"sda1": 0x801, "sdb1": 0x811, "loop3": 0x703} {
		if err := w.mem.Mknod("dev/"+name, fs.ModeDevice|0o660, number); err != nil {
			t.Fatal(err)
		}
	}
	if runtime.GOOS != "windows" {
		// A name with a backslash is no name of a file on Windows.
		w.link("../../sdb1", `/dev/disk/by-label/my\x20disk`)
	}
	w.link("../../sdb1", "/dev/disk/by-uuid/1234-ABCD")
	w.link("../../sda1", "/dev/disk/by-label/root")
	return w
}

func (w *world) write(name, data string) {
	w.t.Helper()
	w.mem.Write(name[1:], data)
}

// disk adds the partition name1 of the disk name, with the content data.
func (w *world) disk(name, data string) {
	w.t.Helper()
	w.mem.Disk(name, 8, 32, strings.NewReader(""), 0)
	w.mem.Partition(name, name+"1", 1, 8, 33, 2048, strings.NewReader(data), int64(len(data)))
}

func (w *world) link(to, name string) {
	w.t.Helper()
	if err := vfs.Symlink(w.mem, to, name[1:]); err != nil {
		w.t.Fatal(err)
	}
}

// program makes the helper name, which the fake runner runs.
func (w *world) program(name string) {
	w.t.Helper()
	w.write(name, "#!/bin/sh\n")
	if err := vfs.Chmod(w.mem, name[1:], 0o755); err != nil {
		w.t.Fatal(err)
	}
}

// do runs an applet, and returns the output, the errors and the status.
func (w *world) do(args ...string) (string, string, int) {
	w.t.Helper()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args: args, Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: w.mem, Dir: "/", Env: append(applet.Environ{"LC_ALL=C"}, w.env...), Umask: 0o22, Runner: w.run,
		Host: applet.Host{
			Users:  &applet.FileUsers{FS: w.mem, Process: &applet.IDs{EUID: w.uid}},
			System: &applet.FixedSystem{Info: applet.Uname{Sysname: w.system}},
			Mounts: w.points, Mounter: w.m, Loops: fakeLoops{m: w.m},
		},
	}
	if w.terminal {
		inv.Host.Terms = applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 80}, &stdout, &stderr)
	}
	cmd := Mount
	if args[0] == "umount" {
		cmd = Umount
	}
	st := cmd.Run(context.Background(), inv).Status
	return stdout.String(), stderr.String(), st
}

// last returns the last request, and fails without one.
func (w *world) last() applet.MountRequest {
	w.t.Helper()
	if len(w.m.requests) == 0 {
		w.t.Fatal("no call was made")
	}
	return w.m.requests[len(w.m.requests)-1]
}

// TestList checks the list of mount.
func TestList(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"mount", "-t", "tmpfs"}, "tmpfs on /tmp type tmpfs (rw,nosuid,nodev,size=1024k)\nnone on /tmp/a b type tmpfs (rw)\nnone on /mnt/image/x type tmpfs (rw)\n"},
		{[]string{"mount", "-t", "noext4,tmpfs,proc,fuse.sshfs"}, "/dev/loop3 on /mnt/image type squashfs (ro,x-made=1)\n"},
		{[]string{"mount", "-l", "-t", "ext4"}, "/dev/sda1 on / type ext4 (rw,relatime,errors=remount-ro) [root]\n/dev/sda1 on /mnt/bind type ext4 (rw,relatime,errors=remount-ro) [root]\n"},
	}
	w := newWorld(t)
	w.write("/run/mount/utab", "ID=25 SRC=/dev/loop3 TARGET=/mnt/image ROOT=/ OPTS=x-made=1\n")
	for _, test := range tests {
		if out, errs, st := w.do(test.args...); out != test.want || errs != "" || st != 0 {
			t.Errorf("%q: got %q, %q, %d; want %q", test.args, out, errs, st, test.want)
		}
	}
	if len(w.m.requests) > 0 {
		t.Errorf("the list made calls: %v", w.m.requests)
	}
}

// points gives a table as the calls of macOS and Windows do.
type points []applet.MountPoint

func (p points) Mounts() ([]applet.MountPoint, error) { return p, nil }

// TestListOfHost checks the list on a system that gives its mounts by a call.
func TestListOfHost(t *testing.T) {
	w := newWorld(t)
	w.system = "Darwin"
	w.points = points{{Source: "/dev/disk1s1", Target: "/", Type: "apfs", ReadOnly: true, Options: "local"}, {Source: "map -hosts", Target: "/net", Type: "autofs"}}
	want := "/dev/disk1s1 on / type apfs (ro,local)\nmap -hosts on /net type autofs (rw)\n"
	if out, errs, st := w.do("mount"); out != want || errs != "" || st != 0 {
		t.Errorf("got %q, %q, %d; want %q", out, errs, st, want)
	}
}

// TestNoTable checks that a system without a table gives a message, and not
// an empty list.
func TestNoTable(t *testing.T) {
	w := newWorld(t)
	if err := w.mem.Remove("proc/self/mountinfo"); err != nil {
		t.Fatal(err)
	}
	out, errs, st := w.do("mount")
	if out != "" || !strings.HasPrefix(errs, "mount: cannot read the table of mounts: ") || st != 1 {
		t.Errorf("got %q, %q, %d", out, errs, st)
	}
}

// TestTerminal checks that no control character of a name reaches a terminal
// (D82).
func TestTerminal(t *testing.T) {
	w := newWorld(t)
	w.terminal = true
	w.write("/proc/self/mountinfo", "20 1 0:1 / /\\033[31mx rw - tmpfs \x1b]0;y\a rw,z=\x1b[2J\n")
	w.m.mountErr = func(applet.MountRequest) error { return &applet.MountError{Step: applet.StepMount, Err: syscall.EPERM} }
	w.m.unmountErr = func(string) error { return syscall.EBUSY }
	for _, args := range [][]string{
		{"mount"}, {"umount", "\x1b[31mx"}, {"mount", "-t", "tmpfs", "\x1b[1m", "/no\x1b[31m"}, {"mount", "\x1b[31mq"}, {"umount", "-R", "\x1b[31mq"},
	} {
		out, errs, _ := w.do(args...)
		if out+errs == "" || strings.ContainsAny(out+errs, "\x1b\a\r") {
			t.Errorf("%q: got %q, %q", args, out, errs)
		}
	}
}

// TestRequests checks the calls that mount makes for its operands.
func TestRequests(t *testing.T) {
	private := []applet.PropagationChange{{To: applet.PropagationPrivate}}
	tests := []struct {
		name string
		args []string
		want applet.MountRequest
	}{
		{"options after the operands", []string{"mount", "proc", "/mnt/new", "-t", "proc", "-o", "nosuid,noexec,nodev"},
			applet.MountRequest{Op: applet.MountNew, Source: "proc", Target: "/mnt/new", Type: "proc", Set: applet.AttrNoSUID | applet.AttrNoExec | applet.AttrNoDev}},
		{"data of the file system", []string{"mount", "shm", "/mnt/new", "-t", "tmpfs", "-o", "mode=1777,strictatime,nodev"},
			applet.MountRequest{Op: applet.MountNew, Source: "shm", Target: "/mnt/new", Type: "tmpfs", Set: applet.AttrStrictAtime | applet.AttrNoDev, Options: []string{"mode=1777"}}},
		{"a bind mount that is private", []string{"mount", "/srv/data", "/mnt/new", "--bind", "--make-private"},
			applet.MountRequest{Op: applet.MountBind, Source: "/srv/data", Target: "/mnt/new", Propagation: private}},
		{"a bind mount of a tree", []string{"mount", "--rbind", "srv/data", "mnt/new"},
			applet.MountRequest{Op: applet.MountBind, Source: "/srv/data", Target: "/mnt/new", Recursive: true}},
		{"a target as given", []string{"mount", "/srv/data", "/mnt/link", "--bind", "-o", "X-mount.nocanonicalize=target"},
			applet.MountRequest{Op: applet.MountBind, Source: "/srv/data", Target: "/mnt/link", TargetLinks: applet.LinksAbove}},
		{"a target through a link", []string{"mount", "/srv/data", "/mnt/link", "--bind"},
			applet.MountRequest{Op: applet.MountBind, Source: "/srv/data", Target: "/mnt/new"}},
		{"a move", []string{"mount", "-M", "/tmp", "/mnt/new"},
			applet.MountRequest{Op: applet.MountMove, Source: "/tmp", Target: "/mnt/new"}},
		{"a change of the propagation", []string{"mount", "--make-rslave", "/mnt/bind"},
			applet.MountRequest{Op: applet.MountNone, Source: "none", Target: "/mnt/bind", Propagation: []applet.PropagationChange{{To: applet.PropagationSlave, Recursive: true}}}},
		{"a label", []string{"mount", "-L", "my disk", "/mnt/new", "-t", "ext4", "-r"},
			applet.MountRequest{Op: applet.MountNew, Source: "/dev/sdb1", Target: "/mnt/new", Type: "ext4", Set: applet.AttrReadOnly, Options: []string{"ro"}}},
		{"a UUID", []string{"mount", `UUID="1234-abcd"`, "/mnt/new", "-t", "vfat"},
			applet.MountRequest{Op: applet.MountNew, Source: "/dev/sdb1", Target: "/mnt/new", Type: "vfat"}},
		{"a prefix", []string{"mount", "--target-prefix", "/mnt", "-t", "tmpfs", "x", "/new"},
			applet.MountRequest{Op: applet.MountNew, Source: "x", Target: "/mnt/new", Type: "tmpfs"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && test.name == "a label" {
				t.Skip("the label has a space, which is a backslash in the name of its link")
			}
			w := newWorld(t)
			w.link("new", "/mnt/link")
			if out, errs, st := w.do(test.args...); out != "" || errs != "" || st != 0 {
				t.Fatalf("got %q, %q, %d", out, errs, st)
			}
			got := w.last()
			want := test.want
			if !equalRequest(got, want) {
				t.Errorf("got  %+v\nwant %+v", got, want)
			}
		})
	}
}

func equalRequest(a, b applet.MountRequest) bool {
	return a.Op == b.Op && a.Source == b.Source && a.Target == b.Target && a.SourceLinks == b.SourceLinks && a.TargetLinks == b.TargetLinks &&
		a.Type == b.Type && slices.Equal(a.Options, b.Options) && a.Set == b.Set && a.Clear == b.Clear && a.SetAll == b.SetAll && a.ClearAll == b.ClearAll &&
		a.Recursive == b.Recursive && slices.Equal(a.Propagation, b.Propagation)
}

// TestRemount checks that a remount keeps the options that the mount has.
func TestRemount(t *testing.T) {
	w := newWorld(t)
	if out, errs, st := w.do("mount", "-o", "remount,noexec", "/tmp"); out != "" || errs != "" || st != 0 {
		t.Fatalf("got %q, %q, %d", out, errs, st)
	}
	r := w.last()
	if r.Op != applet.MountRemount || r.Set != applet.AttrNoSUID|applet.AttrNoDev|applet.AttrNoExec || r.Clear&applet.AttrReadOnly == 0 || !slices.Contains(r.Options, "size=1024k") || !slices.Contains(r.Options, "rw") {
		t.Errorf("got %+v", r)
	}
	if _, errs, st := w.do("mount", "-o", "remount,bind,ro", "/mnt/bind"); errs != "" || st != 0 {
		t.Fatalf("got %q, %d", errs, st)
	}
	if r = w.last(); r.Op != applet.MountAttrs || r.Set&applet.AttrReadOnly == 0 {
		t.Errorf("got %+v", r)
	}
}

// TestFstab checks the mounts that the fstab gives.
func TestFstab(t *testing.T) {
	const fstab = "# a comment\nLABEL=root / ext4 defaults 0 1\n" +
		"UUID=1234-ABCD /mnt/new vfat ro,noauto,password=hunter2 0 0\n" +
		"tmpfs /tmp tmpfs defaults\n" +
		"data /mnt/a\\040b tmpfs size=1m,_netdev\n" +
		"/dev/none /mnt/gone ext4 nofail\n" +
		"/dev/sdb2 none swap sw\n" +
		"wrong\n" +
		"/dev/sdb1 /mnt/number ext4 ro 1x 0\n"
	setup := func(t *testing.T) *world {
		w := newWorld(t)
		w.write("/etc/fstab", fstab)
		if err := w.mem.Mkdir("mnt/a b", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := w.mem.Mkdir("mnt/gone", 0o755); err != nil {
			t.Fatal(err)
		}
		return w
	}
	const warning = "mount: /etc/fstab: parse error at line 8 -- ignored\nmount: /etc/fstab: parse error at line 9 -- ignored\n"
	t.Run("a target", func(t *testing.T) {
		w := setup(t)
		if _, errs, st := w.do("mount", "/mnt/new"); errs != warning || st != 0 {
			t.Fatalf("got %q, %d", errs, st)
		}
		if r := w.last(); r.Source != "/dev/sdb1" || r.Type != "vfat" || r.Set != applet.AttrReadOnly || !slices.Contains(r.Options, "password=hunter2") {
			t.Errorf("got %+v", r)
		}
	})
	t.Run("a source", func(t *testing.T) {
		w := setup(t)
		if _, errs, st := w.do("mount", "/dev/sdb1", "-w"); errs != warning || st != 0 {
			t.Fatalf("got %q, %d", errs, st)
		}
		if r := w.last(); r.Target != "/mnt/new" || r.Set != 0 {
			t.Errorf("got %+v", r)
		}
	})
	t.Run("all", func(t *testing.T) {
		w := setup(t)
		// The device of an entry with nofail does not exist.
		w.m.mountErr = func(r applet.MountRequest) error {
			if r.Source == "/dev/none" {
				return &applet.MountError{Step: applet.StepType, Err: syscall.ENOENT}
			}
			return nil
		}
		out, errs, st := w.do("mount", "-a", "-v")
		want := "/                        : ignored\n/mnt/new                 : ignored\n/tmp                     : already mounted\n" +
			"/mnt/a b                 : successfully mounted\nnone                     : ignored\n"
		if out != want || errs != warning || st != 0 {
			t.Errorf("got %q, %q, %d; want %q", out, errs, st, want)
		}
	})
	t.Run("all with a failure", func(t *testing.T) {
		w := setup(t)
		w.m.mountErr = func(applet.MountRequest) error { return &applet.MountError{Step: applet.StepMount, Err: syscall.EPERM} }
		if _, errs, st := w.do("mount", "-a", "-t", "tmpfs"); !strings.Contains(errs, "mount: /mnt/a b: permission denied.\n") || st != 32 {
			t.Errorf("got %q, %d", errs, st)
		}
		w.m.mountErr = func(r applet.MountRequest) error {
			if r.Type == "ext4" {
				return &applet.MountError{Step: applet.StepMount, Err: syscall.EPERM}
			}
			return nil
		}
		if _, _, st := w.do("mount", "-a"); st != 64 {
			t.Errorf("some mounts failed: got %d, want 64", st)
		}
	})
	t.Run("a filter on the options", func(t *testing.T) {
		w := setup(t)
		if out, _, st := w.do("mount", "-a", "-O", "_netdev"); out != "" || st != 0 {
			t.Errorf("got %q, %d", out, st)
		}
		if len(w.m.requests) != 1 || w.last().Target != "/mnt/a b" {
			t.Errorf("got %+v", w.m.requests)
		}
		if w.do("mount", "-a", "-O", "no_netdev", "-t", "tmpfs"); len(w.m.requests) != 1 {
			t.Errorf("got %+v", w.m.requests)
		}
	})
	t.Run("the environment", func(t *testing.T) {
		w := setup(t)
		w.write("/etc/other", "x /mnt/new tmpfs\n")
		w.env = applet.Environ{"LIBMOUNT_FSTAB=/etc/other"}
		if _, errs, st := w.do("mount", "/mnt/new"); errs != "" || st != 0 || w.last().Type != "tmpfs" {
			t.Errorf("got %q, %d", errs, st)
		}
	})
}

// TestPassword checks that no message shows the value of an option.
func TestPassword(t *testing.T) {
	w := newWorld(t)
	for _, err := range []error{syscall.EINVAL, syscall.EPERM, syscall.ENODEV, syscall.EIO, syscall.E2BIG, errors.ErrUnsupported} {
		w.m.mountErr = func(applet.MountRequest) error { return &applet.MountError{Step: applet.StepConfig, Err: err} }
		for _, options := range []string{"password=hunter2", "password=hunter2,offset=hunter2", "password=hunter2,X-mount.mkdir=hunter2", "password=hunter2,=hunter2"} {
			out, errs, st := w.do("mount", "-v", "-t", "cifs", "//host/share", "/mnt/new", "-o", options)
			if strings.Contains(out+errs, "hunter2") || errs == "" || st == 0 {
				t.Errorf("%v, %s: got %q, %q, %d", err, options, out, errs, st)
			}
		}
	}
}

// TestMessages checks the messages and the statuses of failed calls.
func TestMessages(t *testing.T) {
	step := func(name string, err error, text ...string) error {
		return &applet.MountError{Step: name, Err: err, Messages: text}
	}
	tests := []struct {
		args []string
		err  error
		want string
	}{
		{[]string{"mount", "-t", "tmpfs", "x", "/mnt/new"}, step(applet.StepConfig, syscall.EINVAL, "tmpfs: Unknown parameter 'foo'"), "mount: /mnt/new: fsconfig() failed: tmpfs: Unknown parameter 'foo'."},
		{[]string{"mount", "-t", "zfoo", "x", "/mnt/new"}, step(applet.StepType, syscall.ENODEV), "mount: /mnt/new: unknown filesystem type 'zfoo'."},
		{[]string{"mount", "-t", "ext4", "/dev/sdb1", "/mnt/new"}, step(applet.StepMount, syscall.EBUSY), "mount: /mnt/new: /dev/sdb1 already mounted or mount point busy."},
		{[]string{"mount", "-t", "ext4", "/dev/sdb1", "/mnt/new"}, step(applet.StepMount, syscall.EIO), "mount: /mnt/new: can't read superblock on /dev/sdb1."},
		{[]string{"mount", "-t", "ext4", "/dev/sdz", "/mnt/new"}, step(applet.StepMount, syscall.ENOENT), "mount: /mnt/new: special device /dev/sdz does not exist."},
		{[]string{"mount", "-t", "tmpfs", "x", "/mnt/no"}, step(applet.StepTarget, syscall.ENOENT), "mount: /mnt/no: mount point does not exist."},
		{[]string{"mount", "-t", "nfs", "h:/x", "/mnt/new"}, step(applet.StepMount, syscall.EINVAL), "mount: /mnt/new: bad option; for several filesystems (e.g. nfs, cifs) you might need a /sbin/mount.<type> helper program."},
		{[]string{"mount", "-t", "ext4", "/dev/sdb1", "/mnt/new", "-w"}, step(applet.StepMount, syscall.EROFS), "mount: /mnt/new: /dev/sdb1 is write-protected but explicit read-write mode requested."},
	}
	for _, test := range tests {
		w := newWorld(t)
		w.m.mountErr = func(applet.MountRequest) error { return test.err }
		if _, errs, st := w.do(test.args...); errs != test.want+"\n"+kernelLogHint || st != 32 {
			t.Errorf("%q: got %q, %d; want %q", test.args, errs, st, test.want)
		}
	}
	w := newWorld(t)
	w.uid = 1000
	w.m.mountErr = func(applet.MountRequest) error { return step(applet.StepMount, syscall.EPERM) }
	if _, errs, st := w.do("mount", "-t", "tmpfs", "x", "/mnt/new"); !strings.HasPrefix(errs, "mount: /mnt/new: must be superuser to use mount.\n") || st != 32 {
		t.Errorf("got %q, %d", errs, st)
	}
	if _, errs, st := w.do("mount", "LABEL=no", "/mnt/new"); errs != "mount: /mnt/new: can't find LABEL=no.\n" || st != 1 {
		t.Errorf("got %q, %d", errs, st)
	}
}

// TestWriteProtected checks that a device without write access is mounted
// read-only, with a warning.
func TestWriteProtected(t *testing.T) {
	w := newWorld(t)
	w.m.mountErr = func(r applet.MountRequest) error {
		if r.Set&applet.AttrReadOnly == 0 {
			return &applet.MountError{Step: applet.StepMount, Err: syscall.EROFS}
		}
		return nil
	}
	if _, errs, st := w.do("mount", "-t", "ext4", "/dev/sdb1", "/mnt/new"); errs != "mount: /mnt/new: WARNING: source write-protected, mounted read-only.\n" || st != 0 {
		t.Errorf("got %q, %d", errs, st)
	}
}

// image returns the content of a sample.
func image(t testing.TB, name string) string {
	t.Helper()
	img, err := samples.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	b := make([]byte, img.Size)
	if _, err := img.ReadAt(b, 0); err != nil && !errors.Is(err, io.EOF) {
		t.Fatal(err)
	}
	return string(b)
}

// TestGuess checks the type that mount finds on a device without -t.
func TestGuess(t *testing.T) {
	for _, tt := range []struct{ sample, fstype string }{
		{"ext2", "ext2"}, {"ext4c", "ext4"}, {"fat12", "vfat"}, {"sqfs", "squashfs"}, {"erofs", "erofs"}, {"iso", "iso9660"}, {"udfcd", "udf"},
	} {
		w := newWorld(t)
		w.disk("sdc", image(t, tt.sample))
		if _, errs, st := w.do("mount", "/dev/sdc1", "/mnt/new"); errs != "" || st != 0 {
			t.Errorf("%s: got %q, %d", tt.sample, errs, st)
			continue
		}
		if got := w.last().Type; got != tt.fstype {
			t.Errorf("%s: got the type %q, want %q", tt.sample, got, tt.fstype)
		}
	}
	// A device with two file systems is not one to guess about.
	w := newWorld(t)
	both := []byte(image(t, "iso"))
	copy(both, image(t, "fat12")[:512])
	copy(both[1024:], image(t, "ext2")[1024:4096])
	w.disk("sdc", string(both))
	if _, errs, st := w.do("mount", "/dev/sdc1", "/mnt/new"); !strings.Contains(errs, "more") || st != 32 {
		t.Errorf("two file systems: got %q, %d", errs, st)
	}
	// The types of -o X-mount.auto-fstypes leave one of them.
	if _, errs, st := w.do("mount", "-o", "X-mount.auto-fstypes=ext2", "/dev/sdc1", "/mnt/new"); errs != "" || st != 0 || w.last().Type != "ext2" {
		t.Errorf("one type of two: got %q, %d", errs, st)
	}
}

// TestTagWithoutLinks checks LABEL= and UUID= on a system without the links of
// udev in /dev/disk.
func TestTagWithoutLinks(t *testing.T) {
	w := newWorld(t)
	w.disk("sdc", image(t, "ext2"))
	w.write("/etc/fstab", "LABEL=my_ext2 /mnt/new ext2 noauto 0 0\n")
	for _, args := range [][]string{
		{"mount", "LABEL=my_ext2", "/mnt/new"},
		{"mount", "-L", "my_ext2", "/mnt/new"},
		{"mount", "UUID=12345678-9ABC-DEF0-1234-56789ABCDEF0", "/mnt/new"},
		{"mount", "-U", "12345678-9abc-def0-1234-56789abcdef0", "/mnt/new"},
		{"mount", "/mnt/new"},
	} {
		w.m.requests = nil
		if _, errs, st := w.do(args...); errs != "" || st != 0 || len(w.m.requests) != 1 {
			t.Errorf("%q: got %q, %d, %+v", args, errs, st, w.m.requests)
			continue
		}
		if r := w.last(); r.Source != "/dev/sdc1" || r.Type != "ext2" {
			t.Errorf("%q: got %+v", args, r)
		}
	}
	w.write("/proc/self/mountinfo", table+"99 25 8:33 / /mnt/new rw - ext2 /dev/sdc1 rw\n")
	if _, errs, st := w.do("umount", "LABEL=my_ext2"); errs != "" || st != 0 || !slices.Equal(w.m.unmounts, []string{"/mnt/new"}) {
		t.Errorf("umount: got %q, %d, %q", errs, st, w.m.unmounts)
	}
}

// TestLoop checks the loop device of a file. It runs no call of the system.
func TestLoop(t *testing.T) {
	setup := func(t *testing.T) *world {
		w := newWorld(t)
		w.write("/srv/image", image(t, "sqfs"))
		w.write("/srv/disk", image(t, "ext4c"))
		w.write("/srv/text", "hello")
		return w
	}
	t.Run("a file with a file system", func(t *testing.T) {
		w := setup(t)
		w.write("/dev/loop7", image(t, "ext4c"))
		if out, errs, st := w.do("mount", "/srv/disk", "/mnt/new", "-v"); out != "mount: /srv/disk mounted on /mnt/new.\n" || errs != "" || st != 0 {
			t.Fatalf("got %q, %q, %d", out, errs, st)
		}
		if r := w.last(); r.Source != "/dev/loop7" || r.Type != "ext4" {
			t.Errorf("got %+v", r)
		}
		if len(w.m.loops) != 1 || w.m.loops[0].File != "/srv/disk" || w.m.closed != 1 {
			t.Errorf("got %+v, closed %d", w.m.loops, w.m.closed)
		}
	})
	t.Run("a part of a file", func(t *testing.T) {
		w := setup(t)
		if _, errs, st := w.do("mount", "/srv/disk", "/mnt/new", "-t", "ext4", "-o", "loop=/dev/loop5,offset=1M,sizelimit=2KB,ro"); errs != "" || st != 0 {
			t.Fatalf("got %q, %d", errs, st)
		}
		want := applet.LoopRequest{File: "/srv/disk", Device: "/dev/loop5", Offset: 1 << 20, SizeLimit: 2000, ReadOnly: true}
		if len(w.m.loops) != 1 || w.m.loops[0] != want {
			t.Errorf("got %+v, want %+v", w.m.loops, want)
		}
		if r := w.last(); !slices.Equal(r.Options, []string{"ro"}) {
			t.Errorf("the kernel got the options %q", r.Options)
		}
	})
	t.Run("a device that shows the file", func(t *testing.T) {
		w := setup(t)
		if _, errs, st := w.do("mount", "/srv/image", "/mnt/new", "-t", "squashfs"); errs != "" || st != 0 {
			t.Fatalf("got %q, %d", errs, st)
		}
		if r := w.last(); r.Source != "/dev/loop3" || len(w.m.loops) != 0 {
			t.Errorf("got %+v, %+v", r, w.m.loops)
		}
		_, errs, st := w.do("mount", "/srv/image", "/mnt/new", "-t", "squashfs", "-o", "offset=512")
		if errs != "mount: /mnt/new: overlapping loop device exists for /srv/image\n" || st != 32 {
			t.Errorf("got %q, %d", errs, st)
		}
	})
	t.Run("a file that cannot be written", func(t *testing.T) {
		w := setup(t)
		w.m.loop.ReadOnly = true
		if _, errs, st := w.do("mount", "/srv/disk", "/mnt/new", "-t", "ext4"); !strings.Contains(errs, "WARNING: source write-protected") || st != 0 || w.last().Set&applet.AttrReadOnly == 0 {
			t.Errorf("got %q, %d", errs, st)
		}
		if _, errs, st := w.do("mount", "/srv/disk", "/mnt/new", "-t", "ext4", "-w"); !strings.Contains(errs, "explicit read-write mode requested") || st != 32 {
			t.Errorf("got %q, %d", errs, st)
		}
	})
	t.Run("no loop device", func(t *testing.T) {
		w := setup(t)
		w.m.loopErr = syscall.EPERM
		if _, errs, st := w.do("mount", "-o", "loop", "/srv/disk", "/mnt/new"); errs != "mount: /mnt/new: failed to set up loop device for /srv/disk: Operation not permitted\n" || st != 32 || len(w.m.requests) != 0 {
			t.Errorf("got %q, %d", errs, st)
		}
	})
	t.Run("a file without a file system", func(t *testing.T) {
		w := setup(t)
		w.m.mountErr = func(applet.MountRequest) error { return &applet.MountError{Step: applet.StepMount, Err: errNotBlock} }
		if _, errs, st := w.do("mount", "-t", "ext4", "/srv/text", "/mnt/new"); !strings.Contains(errs, "/srv/text is not a block device; try \"-o loop\".") || st != 32 || len(w.m.loops) != 0 {
			t.Errorf("got %q, %d", errs, st)
		}
	})
	t.Run("umount -d", func(t *testing.T) {
		w := setup(t)
		if _, errs, st := w.do("umount", "-d", "/mnt/image"); errs != "" || st != 0 || !slices.Equal(w.m.detached, []string{"/dev/loop3"}) {
			t.Errorf("got %q, %d, %q", errs, st, w.m.detached)
		}
	})
}

// TestHelpers checks the programs that mount and umount run for a type.
func TestHelpers(t *testing.T) {
	w := newWorld(t)
	w.program("/sbin/mount.fuse")
	w.program("/usr/sbin/umount.fuse.sshfs")
	w.program("/mnt/new/mount.zfoo")
	w.env = applet.Environ{"PATH=/mnt/new"}
	tests := []struct {
		args, want []string
	}{
		{[]string{"mount", "-t", "fuse.sshfs", "h:/x", "/mnt/new", "-o", "noauto,nosuid,x-y=1,_netdev,port=2", "-v", "-n", "-s"},
			[]string{"/sbin/mount.fuse", "h:/x", "/mnt/new", "-s", "-n", "-v", "-o", "rw,nosuid,_netdev,port=2", "-t", "fuse.sshfs"}},
		{[]string{"umount", "-l", "-f", "/mnt/remote"}, []string{"/usr/sbin/umount.fuse.sshfs", "/mnt/remote", "-l", "-f"}},
	}
	for _, test := range tests {
		w.run.argv, w.run.status = nil, 7
		if out, errs, st := w.do(test.args...); out != "" || errs != "" || st != 7 {
			t.Errorf("%q: got %q, %q, %d", test.args, out, errs, st)
		}
		if len(w.run.argv) != 1 || !slices.Equal(w.run.argv[0], test.want) {
			t.Errorf("%q: got %q, want %q", test.args, w.run.argv, test.want)
		}
	}
	// Neither -i nor a program on PATH runs one.
	w.run.argv = nil
	w.do("mount", "-i", "-t", "fuse.sshfs", "h:/x", "/mnt/new")
	w.do("umount", "-i", "/mnt/remote")
	w.do("mount", "-t", "zfoo", "x", "/mnt/new")
	if len(w.run.argv) != 0 || len(w.m.requests) != 2 || len(w.m.unmounts) != 1 {
		t.Errorf("got %q, %+v, %q", w.run.argv, w.m.requests, w.m.unmounts)
	}
}

// TestUmount checks the calls of umount.
func TestUmount(t *testing.T) {
	tests := []struct {
		args []string
		want []string
		out  string
	}{
		{[]string{"umount", "/tmp/a b", "/tmp"}, []string{"/tmp/a b", "/tmp"}, ""},
		{[]string{"umount", "-v", "tmp/"}, []string{"/tmp"}, "umount: /tmp (tmpfs) unmounted\n"},
		{[]string{"umount", "/dev/loop3"}, []string{"/mnt/image"}, ""},
		{[]string{"umount", "-R", "/mnt/image"}, []string{"/mnt/image/x", "/mnt/image"}, ""},
		{[]string{"umount", "-a", "-t", "tmpfs"}, []string{"/mnt/image/x", "/tmp/a b", "/tmp"}, ""},
		{[]string{"umount", "-a", "-O", "errors=remount-ro"}, []string{"/mnt/bind", "/"}, ""},
		{[]string{"umount", "-A", "/dev/sda1"}, []string{"/mnt/bind", "/"}, ""},
		{[]string{"umount", "--fake", "-v", "/tmp"}, nil, "umount: /tmp unmounted\n"},
	}
	for _, test := range tests {
		w := newWorld(t)
		if out, errs, st := w.do(test.args...); out != test.out || errs != "" || st != 0 {
			t.Errorf("%q: got %q, %q, %d", test.args, out, errs, st)
		}
		if !slices.Equal(w.m.unmounts, test.want) {
			t.Errorf("%q: got %q, want %q", test.args, w.m.unmounts, test.want)
		}
	}
	w := newWorld(t)
	w.do("umount", "--lazy", "-f", "/tmp")
	if !slices.Equal(w.m.how, []applet.UnmountFlags{applet.UnmountLazy | applet.UnmountForce}) {
		t.Errorf("got the flags %v", w.m.how)
	}
}

// TestUmountErrors checks the failures of umount.
func TestUmountErrors(t *testing.T) {
	w := newWorld(t)
	w.m.unmountErr = func(p string) error {
		if p == "/mnt/new" {
			return syscall.EINVAL
		}
		return syscall.EBUSY
	}
	tests := []struct {
		args   []string
		want   string
		status int
	}{
		{[]string{"umount", "/tmp"}, "umount: /tmp: target is busy.\n", 32},
		{[]string{"umount", "mnt/new"}, "umount: mnt/new: not mounted.\n", 32},
		{[]string{"umount", "-q", "mnt/new"}, "", 32},
		{[]string{"umount", "/tmp", "/mnt/new"}, "umount: /tmp: target is busy.\numount: /mnt/new: not mounted.\n", 64},
		{[]string{"umount", "-R", "/mnt/new"}, "umount: /mnt/new: not mounted\n", 1},
		{[]string{"umount", "-R", "/mnt/no"}, "umount: /mnt/no: not found\n", 1},
	}
	for _, test := range tests {
		if _, errs, st := w.do(test.args...); errs != test.want || st != test.status {
			t.Errorf("%q: got %q, %d; want %q, %d", test.args, errs, st, test.want, test.status)
		}
	}
	w.m.requests = nil
	if out, errs, st := w.do("umount", "-r", "-v", "/tmp"); out != "umount: /tmp remounted read-only\n" || errs != "" || st != 0 || w.last().Op != applet.MountRemount || w.last().Set != applet.AttrReadOnly {
		t.Errorf("got %q, %q, %d", out, errs, st)
	}
	w.uid = 1000
	w.m.unmountErr = func(string) error { return syscall.EPERM }
	if _, errs, st := w.do("umount", "/tmp"); errs != "umount: /tmp: must be superuser to unmount.\n" || st != 32 {
		t.Errorf("got %q, %d", errs, st)
	}
}

// TestBSD checks the programs and the calls of macOS and the BSD systems.
func TestBSD(t *testing.T) {
	setup := func(t *testing.T, system string) *world {
		w := newWorld(t)
		w.system = system
		w.points = points{{Source: "/dev/sda1", Target: "/", Type: "ffs"}, {Source: "tmpfs", Target: "/tmp", Type: "tmpfs"}}
		w.program("/sbin/mount_tmpfs")
		w.program("/sbin/mount_msdos")
		w.program("/sbin/mount_null")
		return w
	}
	tests := []struct {
		system     string
		args, want []string
	}{
		{"NetBSD", []string{"mount", "-t", "tmpfs", "tmpfs", "/mnt/new", "-o", "nosuid,noauto,-s=1m", "-r"}, []string{"/sbin/mount_tmpfs", "-o", "nosuid,ro", "-s", "1m", "tmpfs", "/mnt/new"}},
		{"NetBSD", []string{"mount", "--bind", "/srv/data", "/mnt/new"}, []string{"/sbin/mount_null", "/srv/data", "/mnt/new"}},
		{"OpenBSD", []string{"mount", "/dev/sdb1", "/mnt/new"}, []string{"/sbin/mount_msdos", "/dev/sdb1", "/mnt/new"}},
		{"Darwin", []string{"mount", "-o", "remount,ro", "/tmp"}, []string{"/sbin/mount_tmpfs", "-o", "ro,update", "/tmp"}},
	}
	for _, test := range tests {
		w := setup(t, test.system)
		if err := w.mem.Remove("dev/sdb1"); err != nil {
			t.Fatal(err)
		}
		w.write("/dev/sdb1", image(t, "fat12"))
		if out, errs, st := w.do(test.args...); out != "" || errs != "" || st != 0 {
			t.Errorf("%s, %q: got %q, %q, %d", test.system, test.args, out, errs, st)
		}
		if len(w.run.argv) != 1 || !slices.Equal(w.run.argv[0], test.want) {
			t.Errorf("%s, %q: got %q, want %q", test.system, test.args, w.run.argv, test.want)
		}
	}
	w := setup(t, "FreeBSD")
	if _, errs, st := w.do("mount", "-t", "fdescfs", "-o", "noexec,linrdlnk", "fdescfs", "/mnt/new"); errs != "" || st != 0 {
		t.Fatalf("got %q, %d", errs, st)
	}
	if r := w.last(); r.Type != "fdescfs" || r.Set != applet.AttrNoExec || !slices.Equal(r.Options, []string{"linrdlnk"}) {
		t.Errorf("got %+v", r)
	}
	if _, errs, st := w.do("umount", "/tmp"); errs != "" || st != 0 || !slices.Equal(w.m.unmounts, []string{"/tmp"}) {
		t.Errorf("got %q, %d, %q", errs, st, w.m.unmounts)
	}
	for _, args := range [][]string{{"--make-shared", "/tmp"}, {"--move", "/tmp", "/mnt/new"}, {"--rbind", "/srv", "/mnt/new"}, {"-o", "loop", "/srv/x", "/mnt/new"}} {
		w := setup(t, "OpenBSD")
		if _, errs, st := w.do(append([]string{"mount"}, args...)...); !strings.Contains(errs, "OpenBSD ") || st != 1 || len(w.m.requests)+len(w.run.argv) != 0 {
			t.Errorf("%q: got %q, %d", args, errs, st)
		}
	}
}

// TestOtherSystem checks that a system without these calls says so.
func TestOtherSystem(t *testing.T) {
	w := newWorld(t)
	w.system = "Windows_NT"
	for _, args := range [][]string{{"mount", "-t", "tmpfs", "x", "/mnt/new"}, {"umount", "/tmp"}, {"umount", "-a"}} {
		if _, errs, st := w.do(args...); errs != args[0]+": hail cannot change the mounts of this system\n" || st != 1 || len(w.m.requests)+len(w.m.unmounts) != 0 {
			t.Errorf("%q: got %q, %d", args, errs, st)
		}
	}
}

// TestMkdir checks -m and the options that give the target a mode.
func TestMkdir(t *testing.T) {
	w := newWorld(t)
	if _, errs, st := w.do("mount", "-m=0750", "-t", "tmpfs", "x", "/mnt/p/q", "-o", "X-mount.mode=0700"); errs != "" || st != 0 {
		t.Fatalf("got %q, %d", errs, st)
	}
	for name, mode := range map[string]fs.FileMode{"mnt/p": 0o750, "mnt/p/q": 0o700} {
		if info, err := fs.Stat(w.mem, name); err != nil || info.Mode().Perm() != mode {
			t.Errorf("%s: got %v, %v; want %v", name, info, err, mode)
		}
	}
	w.do("mount", "-f", "-m", "-t", "tmpfs", "x", "/mnt/r")
	if _, err := fs.Stat(w.mem, "mnt/r"); err == nil {
		t.Error("--fake made a folder")
	}
}

// TestParseSize checks the sizes of offset= and sizelimit=.
func TestParseSize(t *testing.T) {
	for s, want := range map[string]uint64{"0": 0, "512": 512, "1K": 1024, "1k": 1024, "2MiB": 2 << 20, "3GB": 3e9, "15E": 15 << 60} {
		if got, err := parseSize(s); err != nil || got != want {
			t.Errorf("%s: got %d, %v; want %d", s, got, err, want)
		}
	}
	for _, s := range []string{"", "x", "-1", "1X", "1KiBx", "16E", "99999999999999999999", "1 K"} {
		if got, err := parseSize(s); err == nil {
			t.Errorf("%q: got %d, want an error", s, got)
		}
	}
}

// TestOptions checks which option counts, and what a helper gets.
func TestOptions(t *testing.T) {
	for in, want := range map[string]string{
		"ro,rw":              "rw",
		"user,exec":          "user,nosuid,nodev,exec",
		"user=me,suid":       "user=me,suid",
		`a="x,y",b`:          `a="x,y",b`,
		"uid=1,uid=2":        "uid=1,uid=2",
		"noauto,auto,,nodev": "auto,nodev",
	} {
		list, err := splitOptions(in)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, o := range normalizeOptions(list) {
			got = append(got, o.String())
		}
		if s := strings.Join(got, ","); s != want {
			t.Errorf("%s: got %s, want %s", in, s, want)
		}
	}
}

// TestMatch checks -t and -O.
func TestMatch(t *testing.T) {
	for _, test := range []struct {
		fstype, pattern string
		want            bool
	}{
		{"ext4", "", true}, {"ext4", "ext4,xfs", true}, {"ext4", "xfs", false}, {"ext4", "noext4,xfs", false}, {"xfs", "noext4,xfs", false},
		{"xfs", "noext4,noxfs", false}, {"tmpfs", "noext4", true}, {"none", "notmpfs,none", false},
	} {
		if got := matchType(test.fstype, test.pattern); got != test.want {
			t.Errorf("%s in %s: got %v", test.fstype, test.pattern, got)
		}
	}
	have, _ := splitOptions("rw,_netdev,uid=5")
	for pattern, want := range map[string]bool{"": true, "_netdev": true, "no_netdev": false, "uid=5,rw": true, "uid=6": false, "nouser": true, "uid": true} {
		if got := matchOptions(have, pattern); got != want {
			t.Errorf("%s: got %v", pattern, got)
		}
	}
}

// FuzzMount runs mount -a and mount with options from the fuzzer, with an
// fstab, a table of mounts and a device from it too. No run can panic, send a
// control character to a terminal, or show the value of the password.
func FuzzMount(f *testing.F) {
	f.Add("ro,nosuid,size=1m", "LABEL=x\\040y /mnt/new tmpfs defaults 0 0\n", table, "XFSB")
	f.Add(`a="b,c",offset=1K,loop=/dev/loop1`, "/srv/disk /mnt/new auto loop,nofail\n/ / none bind\n", "1 2 3:4 / / rw\n", "")
	f.Add("remount,bind,ro=recursive,X-mount.mkdir=0700,=", "a\n\\999 \\0 x\n", "", "\x00")
	f.Add("user,exec,X-mount.owner=root,rshared", "", "1 0 0:1 / /a\\012b rw shared:1 - \x1b[31m \x1b x\n", "S")
	f.Fuzz(func(t *testing.T, options, fstab, mountinfo, device string) {
		const secret = "hunter2secret"
		if strings.Contains(options+fstab+mountinfo+device, secret) || len(options)+len(fstab)+len(mountinfo)+len(device) > 1<<16 {
			t.Skip()
		}
		w := newWorld(t)
		w.terminal = true
		w.write("/etc/fstab", fstab)
		w.write("/proc/self/mountinfo", mountinfo)
		w.write("/run/mount/utab", mountinfo)
		w.write("/srv/disk", device)
		w.m.mountErr = func(r applet.MountRequest) error {
			if len(r.Options)%2 == 0 {
				return nil
			}
			return &applet.MountError{Step: applet.StepConfig, Err: syscall.EINVAL}
		}
		for _, args := range [][]string{
			{"mount"}, {"mount", "-l"}, {"mount", "-a", "-v", "-O", options},
			{"mount", "-v", "-o", "password=" + secret, "-o", options, "/srv/disk", "/mnt/new"},
			{"mount", "-o", "remount,password=" + secret, "-o", options, "/tmp"},
			{"umount", "-a", "-v", "-O", options}, {"umount", "-R", "/tmp"},
		} {
			out, errs, st := w.do(args...)
			if strings.Contains(out+errs, secret) {
				t.Errorf("%q shows the password: %q, %q", args, out, errs)
			}
			for _, r := range out + errs {
				if r < ' ' && r != '\n' || r >= 0x7f && r < 0xa0 {
					t.Errorf("%q writes the character %q: %q, %q", args, r, out, errs)
					break
				}
			}
			if st < 0 || st > maxStatus || st == 0 && errs != "" && !strings.Contains(errs, "WARNING") && !strings.Contains(errs, "ignored") {
				t.Errorf("%q: got the status %d with %q", args, st, errs)
			}
		}
	})
}
