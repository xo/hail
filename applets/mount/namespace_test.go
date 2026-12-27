//go:build linux && !wasip2

package mount

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/mountpoint"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// The tests of this file make real mounts. They never touch the mounts of the
// host: the binary of the tests starts itself in a new user, mount and PID
// namespace, and refuses to work when the mount namespace is not a new one.

// stepsArg is the first argument of the binary in the namespaces.
const (
	stepsArg = "hail-mount-steps"
	loopArg  = "hail-mount-loop"
	tagArg   = "hail-mount-tag"
)

func init() {
	runSteps = func(args []string) {
		if len(args) == 5 && args[1] == loopArg {
			os.Exit(loopSteps(args[2], args[3], args[4]))
		}
		if len(args) == 5 && args[1] == tagArg {
			os.Exit(tagSteps(args[2], args[3], args[4]))
		}
		if len(args) == 5 && args[1] == stepsArg {
			os.Exit(steps(args[2], args[3], args[4]))
		}
	}
}

// step is one command in the namespaces. $D in an argument stands for the
// folder of the test.
type step struct {
	args []string
	// do changes files before the command.
	do func(dir string) error
	// status and mounts are the status of the command, and the mounts below
	// the folder after it: the target, the options that the applet gave, the
	// type and the source. mounts is "-" when the test does not know them.
	status int
	mounts []string
	// optional is true for a command that a container can refuse.
	optional bool
}

func mkdirs(names ...string) func(string) error {
	return func(dir string) error {
		for _, n := range names {
			if err := os.MkdirAll(filepath.Join(dir, n), 0o755); err != nil {
				return err
			}
		}
		return nil
	}
}

func touch(names ...string) func(string) error {
	return func(dir string) error {
		for _, n := range names {
			if err := os.WriteFile(filepath.Join(dir, n), nil, 0o644); err != nil {
				return err
			}
		}
		return nil
	}
}

func both(fs ...func(string) error) func(string) error {
	return func(dir string) error {
		for _, f := range fs {
			if err := f(dir); err != nil {
				return err
			}
		}
		return nil
	}
}

func words(s string) []string { return strings.Fields(s) }

// unknown says that a step does not check the mounts.
var unknown = []string{"-"}

// realSteps are the commands. The forms with options after the operands are
// those of pacstrap and arch-chroot.
var realSteps = []step{
	{args: words("mount -t tmpfs base $D"), mounts: []string{"$D rw,relatime tmpfs base"}},
	{do: both(mkdirs("root/proc", "root/sys", "root/dev", "root/run", "root/etc", "a", "b", "c", "with space", "low", "up", "work"), touch("root/etc/resolv.conf", "resolv", "file")),
		args: words("mount proc $D/root/proc -t proc -o nosuid,noexec,nodev"), mounts: unknown, optional: true},
	{args: words("umount $D/root/proc"), mounts: []string{"$D rw,relatime tmpfs base"}, optional: true},
	{args: words("mount dev $D/root/dev -t tmpfs -o mode=0755,nosuid"), mounts: []string{"$D rw,relatime tmpfs base", "$D/root/dev rw,nosuid,relatime tmpfs dev"}},
	{do: both(mkdirs("root/dev/shm", "root/dev/pts"), touch("root/dev/null")),
		args: words("mount devpts $D/root/dev/pts -t devpts -o mode=0620,nosuid,noexec"), mounts: unknown, optional: true},
	{args: words("mount shm $D/root/dev/shm -t tmpfs -o mode=1777,strictatime,nodev,nosuid"), mounts: unknown},
	{args: words("umount $D/root/dev/pts"), mounts: []string{"$D rw,relatime tmpfs base", "$D/root/dev rw,nosuid,relatime tmpfs dev", "$D/root/dev/shm rw,nosuid,nodev tmpfs shm"}, optional: true},
	{args: words("mount /dev/null $D/root/dev/null --bind"), mounts: unknown},
	{args: words("mount $D/resolv $D/root/etc/resolv.conf --bind -o X-mount.nocanonicalize=target"), mounts: unknown},
	{args: words("mount $D/root $D/root --bind"), mounts: unknown},
	{args: words("umount $D/root $D/root/etc/resolv.conf $D/root/dev/null"), mounts: []string{"$D rw,relatime tmpfs base", "$D/root/dev rw,nosuid,relatime tmpfs dev", "$D/root/dev/shm rw,nosuid,nodev tmpfs shm"}},
	{args: words("umount --lazy $D/root/dev/shm $D/root/dev"), mounts: []string{"$D rw,relatime tmpfs base"}},
	{args: words("mount /sys $D/root/sys --rbind"), mounts: unknown, optional: true},
	{args: words("umount --lazy $D/root/sys"), mounts: []string{"$D rw,relatime tmpfs base"}, optional: true},
	{args: words("mount $D/a $D/root/run --bind --make-private"), mounts: []string{"$D rw,relatime tmpfs base", "$D/root/run rw,relatime tmpfs base"}},
	{args: words("umount $D/root/run"), mounts: []string{"$D rw,relatime tmpfs base"}},

	{args: words("mount -t tmpfs one $D/a -o size=1m,ro"), mounts: []string{"$D rw,relatime tmpfs base", "$D/a ro,relatime tmpfs one"}},
	{args: words("mount -o remount,rw,noexec one $D/a"), mounts: []string{"$D rw,relatime tmpfs base", "$D/a rw,noexec,relatime tmpfs one"}},
	{args: words("mount -o remount,bind,ro $D/a"), mounts: []string{"$D rw,relatime tmpfs base", "$D/a ro,noexec,relatime tmpfs one"}},
	{args: words("mount --move $D/a $D/b"), mounts: []string{"$D rw,relatime tmpfs base", "$D/b ro,noexec,relatime tmpfs one"}},
	{args: words("mount --make-shared $D/b"), mounts: []string{"$D rw,relatime tmpfs base", "$D/b ro,noexec,relatime shared tmpfs one"}},
	{args: words("mount --make-rprivate $D/b"), mounts: []string{"$D rw,relatime tmpfs base", "$D/b ro,noexec,relatime tmpfs one"}},
	{args: words("umount -v $D/b"), mounts: []string{"$D rw,relatime tmpfs base"}},
	{args: words("umount $D/b"), status: 32, mounts: []string{"$D rw,relatime tmpfs base"}},
	{args: words("mount -t overlay ov $D/c -o lowerdir=$D/low,upperdir=$D/up,workdir=$D/work"), mounts: unknown, optional: true},
	{args: words("umount $D/c"), mounts: []string{"$D rw,relatime tmpfs base"}, optional: true},
	{args: words("mount -t tmpfs x $D/no"), status: 32, mounts: []string{"$D rw,relatime tmpfs base"}},
	{args: words("mount -t tmpfs x $D/a -o hail=1"), status: 32, mounts: []string{"$D rw,relatime tmpfs base"}},
	{args: words("mount -t zfoo x $D/a"), status: 32, mounts: []string{"$D rw,relatime tmpfs base"}},

	// The cases of mountpoint (W292).
	{args: words("mount --bind $D/a $D/b"), mounts: unknown},
	{args: words("mountpoint $D/b"), mounts: unknown},
	{args: words("mountpoint $D/a"), status: 32, mounts: unknown},
	{args: words("mount --bind $D/resolv $D/file"), mounts: unknown},
	{args: words("mountpoint $D/file"), mounts: unknown},
	{args: words("mountpoint $D/resolv"), status: 32, mounts: unknown},
	{args: []string{"mount", "--bind", "$D/a", "$D/with space"}, mounts: unknown},
	{args: []string{"mountpoint", "$D/with space"}, mounts: unknown},
	{do: func(dir string) error { return os.Symlink("b", filepath.Join(dir, "link")) },
		args: words("mountpoint $D/link"), mounts: unknown},
	{args: words("mountpoint --nofollow $D/link"), status: 32, mounts: unknown},
	{args: words("mountpoint --nofollow $D/b"), mounts: unknown},
	{do: mkdirs("old/x"), args: words("mount --bind $D/a $D/old/x"), mounts: unknown},
	{do: func(dir string) error { return os.Rename(filepath.Join(dir, "old"), filepath.Join(dir, "new")) },
		args: words("mountpoint $D/new/x"), mounts: unknown},
	{args: words("mountpoint -d $D/new/x"), mounts: unknown},
	{args: words("mountpoint $D/new"), status: 32, mounts: unknown},
	{args: words("umount -R $D"), mounts: nil},
}

// answer is what a step gave.
type answer struct {
	Status int
	Output string
	Mounts []string
	Err    string
}

// steps runs the commands with the applets, or with the programs of the
// system when which is "reference". It writes the answers as JSON.
func steps(which, dir, outside string) int {
	ns, err := os.Readlink("/proc/self/ns/mnt")
	if err != nil || ns == outside || os.Getpid() != 1 {
		fmt.Fprintln(os.Stderr, "not in new namespaces")
		return 2
	}
	enc := json.NewEncoder(os.Stdout)
	for _, s := range realSteps {
		var a answer
		if s.do != nil {
			if err := s.do(dir); err != nil {
				a.Err = err.Error()
			}
		}
		if a.Err == "" {
			a = runStep(which, dir, s)
		}
		if enc.Encode(a) != nil {
			return 1
		}
	}
	return 0
}

// loopSteps mounts the image of an ext4 file system through a loop device, as
// root in a new mount namespace.
func loopSteps(image, dir, outside string) int {
	ns, err := os.Readlink("/proc/self/ns/mnt")
	if err != nil || ns == outside {
		fmt.Fprintln(os.Stderr, "not in a new mount namespace")
		return 2
	}
	used := func() string {
		files, _ := filepath.Glob("/sys/block/loop*/loop/backing_file")
		for _, f := range files {
			if b, err := os.ReadFile(f); err == nil && strings.TrimSpace(string(b)) == image {
				return f
			}
		}
		return ""
	}
	for _, s := range []step{
		{args: []string{"mount", image, dir}, mounts: []string{"$D rw,relatime ext4"}},
		{args: []string{"umount", dir}},
		{args: []string{"mount", "-o", "loop,ro", image, dir}, mounts: []string{"$D ro,relatime ext4"}},
		{args: []string{"umount", "-d", dir}},
	} {
		a := runStep("applets", dir, s)
		for i := range a.Mounts {
			// The number of the loop device is not known.
			a.Mounts[i] = a.Mounts[i][:strings.LastIndexByte(a.Mounts[i], ' ')]
		}
		// When another program reads the device, such as udev, the kernel frees it
		// after that program closes it.
		for i := 0; len(s.mounts) == 0 && used() != "" && i < 100; i++ {
			time.Sleep(100 * time.Millisecond)
		}
		if a.Status != 0 || !slices.Equal(a.Mounts, s.mounts) || (len(s.mounts) > 0) != (used() != "") {
			fmt.Fprintf(os.Stderr, "%q: got %+v, loop device %q\n", s.args, a, used())
			return 1
		}
	}
	return 0
}

// tagSteps mounts the entries of an fstab that name a device by its label and
// its UUID. The folder has a fake /sys and an image of an ext2. A user cannot
// mount a block device in a namespace, so the entries have the type tmpfs,
// which takes any device as its name.
func tagSteps(which, dir, outside string) int {
	ns, err := os.Readlink("/proc/self/ns/mnt")
	if err != nil || ns == outside || os.Getpid() != 1 {
		fmt.Fprintln(os.Stderr, "not in new namespaces")
		return 2
	}
	enc := json.NewEncoder(os.Stdout)
	for _, s := range tagCommands {
		a := runStep(which, dir, s)
		if a.Err == "" && s.do != nil {
			if err := s.do(dir); err != nil {
				a.Err = err.Error()
			}
		}
		if enc.Encode(a) != nil {
			return 1
		}
	}
	return 0
}

// tagCommands are the commands of tagSteps. A function do runs after its
// command here.
var tagCommands = []step{
	{args: words("mount -t tmpfs dev /dev"), do: func(dir string) error {
		b, err := os.ReadFile(filepath.Join(dir, "image"))
		if err != nil {
			return err
		}
		return os.WriteFile("/dev/hail1", b, 0o600)
	}},
	{args: words("mount --rbind $D/sys /sys")},
	{args: words("mount -a -T $D/fstab"), mounts: []string{"$D/label rw,relatime tmpfs /dev/hail1", "$D/uuid rw,relatime tmpfs /dev/hail1"}},
	{args: words("umount UUID=12345678-9ABC-DEF0-1234-56789abcdef0"), mounts: []string{"$D/label rw,relatime tmpfs /dev/hail1"}},
	{args: words("umount LABEL=my_ext2"), mounts: nil},
	{args: words("mount -T $D/fstab $D/uuid"), mounts: []string{"$D/uuid rw,relatime tmpfs /dev/hail1"}},
	{args: words("mount LABEL=none $D/label -t tmpfs"), status: 1, mounts: []string{"$D/uuid rw,relatime tmpfs /dev/hail1"}},
}

// TestTagInNamespace mounts LABEL= and UUID= of an fstab with the calls of the
// kernel, on a system without /dev/disk.
func TestTagInNamespace(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := mkdirs("sys/block/hail1", "label", "uuid")(dir); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"image": image(t, "ext2"), "sys/block/hail1/size": "2048\n",
		"fstab": "LABEL=my_ext2 " + dir + "/label tmpfs size=1m 0 0\nUUID=12345678-9abc-def0-1234-56789abcdef0 " + dir + "/uuid tmpfs size=1m 0 0\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	dec := json.NewDecoder(startIn(t, userNamespace(), tagArg, "applets", dir))
	for i, s := range tagCommands {
		var a answer
		if err := dec.Decode(&a); err != nil {
			t.Fatal(err)
		}
		if i == 0 && a.Status == 32 && strings.Contains(a.Output, "permission denied") {
			t.Skipf("this host lets no user mount in a namespace: %s", a.Output)
		}
		if a.Err != "" || a.Status != s.status || !slices.Equal(a.Mounts, s.mounts) {
			t.Errorf("%q: got %+v, want the status %d and the mounts %q", s.args, a, s.status, s.mounts)
		}
	}
}

// userNamespace returns a new user namespace in which the user is root.
func userNamespace() *proc.Namespaces {
	return &proc.Namespaces{
		Clone:  syscall.CLONE_NEWUSER,
		UIDMap: []proc.IDMap{{Inner: 0, Outer: os.Geteuid(), Count: 1}},
		GIDMap: []proc.IDMap{{Inner: 0, Outer: os.Getegid(), Count: 1}},
	}
}

func runStep(which, dir string, s step) (a answer) {
	args := slices.Clone(s.args)
	for i := range args {
		args[i] = strings.ReplaceAll(args[i], "$D", dir)
	}
	self, err := os.Executable()
	if err != nil {
		return answer{Err: err.Error()}
	}
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
		FS: vfs.OS(), Dir: "/", Env: applet.Environ{"LC_ALL=C", "PATH=" + os.Getenv("PATH")},
		Umask: 0o22, Host: applet.SystemHost(), Runner: &applet.ProcessRunner{Umask: 0o22, Starter: self},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if which == "reference" {
		res, err := inv.Runner.Run(ctx, inv, args)
		if err != nil {
			a.Err = err.Error()
		}
		a.Status = res.Status
	} else {
		cmd := map[string]*applet.Command{"mount": Mount, "umount": Umount, "mountpoint": mountpoint.Mountpoint}[args[0]]
		a.Status = cmd.Run(ctx, inv).Status
	}
	a.Output = strings.ReplaceAll(out.String(), dir, "$D")
	table, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		a.Err = err.Error()
	}
	for line := range strings.Lines(string(table)) {
		f := strings.Fields(line)
		sep := slices.Index(f, "-")
		if len(f) < 9 || sep < 6 || sep+2 >= len(f) || f[4] != dir && !strings.HasPrefix(f[4], dir+"/") {
			continue
		}
		entry := strings.Replace(f[4], dir, "$D", 1) + " " + f[5]
		for _, tag := range f[6:sep] {
			name, _, _ := strings.Cut(tag, ":")
			entry += " " + name
		}
		a.Mounts = append(a.Mounts, entry+" "+f[sep+1]+" "+f[sep+2])
	}
	return a
}

// startIn starts this binary with args in the namespaces ns, and returns its
// output. The identity of the mount namespace of the test is the last
// argument.
func startIn(t *testing.T, ns *proc.Namespaces, args ...string) *bytes.Buffer {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	outside, err := os.Readlink("/proc/self/ns/mnt")
	if err != nil {
		t.Skip(err)
	}
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
		FS: vfs.OS(), Dir: "/", Env: applet.Environ{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}, Umask: 0o22, Host: applet.SystemHost(),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ns.Clone |= syscall.CLONE_NEWPID | syscall.CLONE_NEWNS
	ns.Pdeathsig = int(syscall.SIGKILL)
	// The mounts of the child never show outside.
	ns.Propagation = syscall.MS_REC | syscall.MS_PRIVATE
	runner := &applet.ProcessRunner{Umask: 0o22, Starter: self}
	argv := append(append([]string{self}, args...), outside)
	res, err := runner.RunAttr(ctx, inv, argv, applet.ProcAttr{Namespaces: ns})
	if err != nil {
		t.Skipf("this host gives no namespaces: %v", err)
	}
	if res.Status != 0 {
		t.Fatalf("the steps ended with %d: %s", res.Status, stderr.String())
	}
	return &stdout
}

// inNamespaces runs the steps in new namespaces.
func inNamespaces(t *testing.T, which string) []answer {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(startIn(t, userNamespace(), stepsArg, which, dir))
	var list []answer
	for range realSteps {
		var a answer
		if err := dec.Decode(&a); err != nil {
			t.Fatal(err)
		}
		list = append(list, a)
	}
	return list
}

// TestNamespace makes real mounts in new namespaces, and compares the applets
// with mount, umount and mountpoint of util-linux where they are on PATH.
func TestNamespace(t *testing.T) {
	got := inNamespaces(t, "applets")
	if first := got[0]; first.Status == 32 && strings.Contains(first.Output, "permission denied") {
		// AppArmor of Ubuntu takes the capabilities away.
		t.Skipf("this host lets no user mount in a namespace: %s", first.Output)
	}
	for i, s := range realSteps {
		a := got[i]
		if a.Err != "" {
			t.Errorf("%q: %s", s.args, a.Err)
			continue
		}
		if s.optional && a.Status != 0 {
			t.Logf("%q: not possible here: %s", s.args, a.Output)
			continue
		}
		if a.Status != s.status {
			t.Errorf("%q: got %d, %q; want %d", s.args, a.Status, a.Output, s.status)
		}
		if !slices.Equal(s.mounts, unknown) && !slices.Equal(a.Mounts, s.mounts) {
			t.Errorf("%q: got the mounts\n%s\nwant\n%s", s.args, strings.Join(a.Mounts, "\n"), strings.Join(s.mounts, "\n"))
		}
	}
	t.Run("reference", func(t *testing.T) {
		requireReference(t)
		for i, want := range inNamespaces(t, "reference") {
			a := got[i]
			if a.Status != want.Status || a.Output != want.Output || !slices.Equal(a.Mounts, want.Mounts) || want.Err != "" {
				t.Errorf("%q: got  %+v\nwant %+v", realSteps[i].args, a, want)
			}
		}
	})
}

// TestLoopDevice mounts a file through a loop device of the kernel. A loop
// device belongs to the whole host, and needs root, so the test runs only
// when HAIL_TEST_MOUNT is 1.
func TestLoopDevice(t *testing.T) {
	if os.Getenv("HAIL_TEST_MOUNT") != "1" || os.Geteuid() != 0 {
		t.Skip("needs root and HAIL_TEST_MOUNT=1")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	image := filepath.Join(dir, "image")
	if err := os.WriteFile(image, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(image, 8<<20); err != nil {
		t.Fatal(err)
	}
	inv := &applet.Invocation{
		Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{},
		FS: vfs.OS(), Dir: "/", Env: applet.Environ{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}, Umask: 0o22, Host: applet.SystemHost(),
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if res, err := (&applet.ProcessRunner{Umask: 0o22, Starter: self}).Run(ctx, inv, []string{"mkfs.ext4", "-q", "-F", image}); err != nil || res.Status != 0 {
		t.Skipf("cannot make a file system: %v, %d", err, res.Status)
	}
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	startIn(t, &proc.Namespaces{}, loopArg, image, target)
}

// referenceVersion is the version of util-linux that the applets follow.
const referenceVersion = "2.42.4"

// requireReference skips the test when the programs on PATH are not those of
// util-linux 2.42.4.
func requireReference(t *testing.T) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mount", "umount", "mountpoint"} {
		var out bytes.Buffer
		inv := &applet.Invocation{
			Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			FS: vfs.OS(), Dir: "/", Env: applet.Environ{"LC_ALL=C", "PATH=" + os.Getenv("PATH")}, Host: applet.SystemHost(),
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, err := (&applet.ProcessRunner{Umask: 0o22, Starter: self}).Run(ctx, inv, []string{name, "--version"})
		cancel()
		if err != nil || !strings.Contains(out.String(), "util-linux "+referenceVersion) {
			t.Skipf("%s on PATH is not that of util-linux %s: %v %q", name, referenceVersion, err, out.String())
		}
	}
}
