//go:build linux

package nsenter

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// asEnv makes the binary of the tests run as nsenter: as a standalone binary with
// the value "alone", and as a link to hail with "hail".
const asEnv = "HAIL_TEST_NSENTER"

// TestMain lets the binary of the tests be the starter, and nsenter itself.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	switch as := os.Getenv(asEnv); as {
	case "alone":
		os.Args[0] = "nsenter"
		applet.Main(Nsenter)
	case "hail":
		applet.MainArgs(Nsenter, append([]string{"nsenter"}, os.Args[1:]...), true)
	}
	os.Exit(m.Run())
}

// space holds the flags of the namespaces of a target.
const space = 0x02000000 | 0x08000000 | 0x04000000 | 0x40000000 | 0x20000000 | 0x00020000

// startTarget starts script in new namespaces of its own, as root in a user
// namespace, or as the user of the test when root is false. It returns the
// process ID after the script wrote a line. The target ends with the test. The
// test skips where the user cannot make a user namespace.
func startTarget(t *testing.T, root bool, script string) int {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("the cases are for a user that is not root")
	}
	in, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	uid, gid := 0, 0
	if !root {
		uid, gid = os.Geteuid(), os.Getegid()
	}
	p, err := proc.Start("/bin/sh", []string{"sh", "-c", script + "\necho ready; read x"}, &proc.Attr{
		Dir: "/usr", Env: []string{"PATH=/usr/bin:/bin", "TARGET=yes"}, Files: []*os.File{in, out, os.Stderr},
		Namespaces: &proc.Namespaces{
			// clone(2) makes no time namespace.
			Clone: cloneNewUser | space, Unshare: kinds[clock].flag, UIDMap: []proc.IDMap{{Inner: uid, Outer: os.Geteuid(), Count: 1}},
			GIDMap: []proc.IDMap{{Inner: gid, Outer: os.Getegid(), Count: 1}},
		},
	})
	_, _ = in.Close(), out.Close()
	if err != nil {
		_, _ = w.Close(), r.Close()
		t.Skipf("this host gives no user namespace to a user: %v", err)
	}
	t.Cleanup(func() {
		_, _ = w.Close(), r.Close()
		_, _ = p.Wait()
	})
	_ = r.SetReadDeadline(time.Now().Add(time.Minute))
	buf := make([]byte, 64)
	if n, err := r.Read(buf); err != nil || !strings.HasPrefix(string(buf[:n]), "ready") {
		// AppArmor of Ubuntu takes the rights in the namespace away.
		t.Skipf("the target cannot set up its namespaces: %q, %v", buf[:n], err)
	}
	return p.Pid
}

// answer is what a run gave.
type answer struct {
	code int
	out  string
}

// start starts nsenter in the way as, which is a value of asEnv or the path of the
// reference, with its output on w.
func start(as string, env, args []string, w *os.File) (*proc.Process, error) {
	path := as
	env = append([]string{"PATH=/usr/bin:/bin", "LC_ALL=C"}, env...)
	if !strings.HasPrefix(as, "/") {
		self, err := os.Executable()
		if err != nil {
			return nil, err
		}
		path = self
		env = append(env, asEnv+"="+as)
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	defer null.Close()
	return proc.Start(path, append([]string{"nsenter"}, args...), &proc.Attr{Dir: "/", Env: env, Files: []*os.File{null, w, w}})
}

// run runs nsenter in the way as, and returns its answer.
func runAs(t *testing.T, as string, env []string, args ...string) answer {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	p, err := start(as, env, args, w)
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(time.Minute, func() { _ = syscall.Kill(p.Pid, syscall.SIGKILL) })
	defer timer.Stop()
	out, err := io.ReadAll(io.LimitReader(r, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	st, err := p.Wait()
	if err != nil {
		t.Fatal(err)
	}
	return answer{status(st), string(out)}
}

// status returns the status that a shell gives for st.
func status(st proc.Status) int {
	if s, ok := st.Signal.(syscall.Signal); ok && s != 0 {
		return 128 + int(s)
	}
	return st.Code
}

// reference returns the path of nsenter of util-linux 2.42.4, or "" when the host
// has none.
func reference(t *testing.T) string {
	t.Helper()
	inv := &applet.Invocation{FS: vfs.OS(), Dir: "/", Env: applet.Environ{"PATH=/usr/bin:/bin"}}
	path, err := inv.LookPath("nsenter")
	if err != nil {
		return ""
	}
	if a := runAs(t, path, nil, "--version"); a.out != "nsenter from util-linux 2.42.4\n" {
		return ""
	}
	return path
}

// TestEnter enters the namespaces of a target that the test made, as a link to
// hail and as a standalone binary, and compares the answers with nsenter of
// util-linux where the host has the version that the applet follows.
func TestEnter(t *testing.T) {
	pid := startTarget(t, true, "hostname hail-target; mount -t tmpfs none /mnt; echo inside >/mnt/file; cd /mnt")
	mine := startTarget(t, false, ":")
	ref := reference(t)
	target := strconv.Itoa(pid)
	ns := "/proc/" + target + "/ns/"
	uid := strconv.Itoa(os.Geteuid())
	// The target has a map of one ID and so no right to set its groups.
	keep := func(args ...string) []string {
		return append([]string{"--preserve-credentials", "-t", target}, args...)
	}
	const failed = 1
	tests := []struct {
		args []string
		code int
		out  string
	}{
		{keep("-U", "id", "-u"), 0, "0\n"},
		{keep("-U", "-u", "hostname"), 0, "hail-target\n"},
		{keep("-U", "-m", "sh", "-c", "pwd; cat /mnt/file"), 0, "/\ninside\n"},
		{keep("-a", "-w", "sh", "-c", "pwd; cat file"), 0, "/mnt\ninside\n"},
		{keep("-a", "-r", "-w", "cat", "file"), 0, "inside\n"},
		{keep("-a", "-W/mnt", "cat", "file"), 0, "inside\n"},
		{keep("-U", "pwd"), 0, "/\n"},
		{keep("-U", "-w/usr/bin", "pwd"), 0, "/usr/bin\n"},
		{keep("-U", "-r/", "-W/usr", "pwd"), 0, "/usr\n"},
		{keep("-U", "-r/", "-W", "pwd"), 0, "/\n"},
		{keep("-U", "-T", "readlink", "/proc/self/ns/time"), 0, link(t, ns+"time")},
		{keep("-a", "readlink", "/proc/self/ns/user"), 0, link(t, ns+"user")},
		{keep("-U", "-n"+ns+"net", "readlink", "/proc/self/ns/net"), 0, link(t, ns+"net")},
		{[]string{"--preserve-credentials", "--user=" + ns + "user", "--net=" + ns + "net", "readlink", "/proc/self/ns/net"}, 0, link(t, ns+"net")},
		{keep("-U", "-p", "sh", "-c", "echo $PPID; [ $$ -lt 50 ] && echo small"), 0, "0\nsmall\n"},
		{keep("-U", "-p", "-F", "sh", "-c", "[ $$ -gt 50 ] && echo large; exit 4"), 4, "large\n"},
		{keep("-U", "-e", "sh", "-c", "echo $TARGET"), 0, "yes\n"},
		{keep("-U", "-S", "0", "id", "-u"), 0, "0\n"},
		{keep("-U", "-S", "follow", "-G", "follow", "id", "-u"), 0, "0\n"},
		{keep("-U", "-S", "5", "id"), failed, "nsenter: setuid() failed: Invalid argument\n"},
		{keep("-U", "-G", "5", "id"), failed, "nsenter: setgid() failed: Invalid argument\n"},
		{[]string{"-t", target, "-U", "id"}, failed, "nsenter: setgroups failed: Operation not permitted\n"},
		{[]string{"-t", target, "-n", "id"}, failed, "nsenter: reassociate to namespaces failed: Operation not permitted\n"},
		{[]string{"--net=" + ns + "net", "id"}, failed, "nsenter: reassociate to namespace 'ns/net' failed: Operation not permitted\n"},
		{keep("-U", "-n"+ns+"uts", "id"), failed, "nsenter: reassociate to namespace 'ns/net' failed: Invalid argument\n"},
		{keep("--user-parent", "id"), failed, "nsenter: reassociate to namespace 'ns/user' failed: Invalid argument\n"},
		{keep("-U", "-r/etc/passwd", "id"), failed, "nsenter: change directory by root file descriptor failed: Not a directory\n"},
		{keep("-U", "-w/etc/passwd", "id"), failed, "nsenter: change directory by working directory file descriptor failed: Not a directory\n"},
		{keep("-U", "-W/nonexistent", "id"), failed, "nsenter: cannot open current working directory: No such file or directory\n"},
		{keep("-U", "--wdns=", "id"), failed, "nsenter: cannot open current working directory: No such file or directory\n"},
		{[]string{"-t", target + ":1", "-U", "id"}, failed, "nsenter: failed to obtain a valid file descriptor for PID " + target + ": No such process\n"},
		{keep("-U", "hail-no-such-program"), 127, "nsenter: failed to execute hail-no-such-program: No such file or directory\n"},
		{keep("-U", "/etc/passwd"), 126, "nsenter: failed to execute /etc/passwd: Permission denied\n"},
		{keep("-U", ""), 127, "nsenter: failed to execute : No such file or directory\n"},
		{keep("-U", "sh", "-c", "kill -TERM $$"), 143, ""},
		{keep("-U", "-p", "sh", "-c", "kill -KILL $$"), 137, ""},
		{[]string{"--preserve-credentials", "-t", strconv.Itoa(mine), "-U", "id", "-u"}, 0, uid + "\n"},
	}
	for _, test := range tests {
		ways := []string{"hail", "alone"}
		if ref != "" {
			ways = append(ways, ref)
		}
		for _, way := range ways {
			if got := runAs(t, way, nil, test.args...); got != (answer{test.code, test.out}) {
				t.Errorf("%s: %q: got %d, %q, want %d, %q", way, test.args, got.code, got.out, test.code, test.out)
			}
		}
	}
	// The applet enters the user namespace of a file before those of the target,
	// and nsenter fails.
	for _, way := range []string{"hail", "alone"} {
		if got := runAs(t, way, nil, keep("-a", "--user="+ns+"user", "hostname")...); got != (answer{0, "hail-target\n"}) {
			t.Errorf("%s: got %+v", way, got)
		}
	}
}

// link returns the target of the link name, and a newline.
func link(t *testing.T, name string) string {
	t.Helper()
	s, err := os.Readlink(name)
	if err != nil {
		t.Fatal(err)
	}
	return s + "\n"
}

// TestShell tests the shell that runs without a program.
func TestShell(t *testing.T) {
	target := strconv.Itoa(startTarget(t, true, ":"))
	ways := []string{"hail", "alone"}
	if ref := reference(t); ref != "" {
		ways = append(ways, ref)
	}
	for _, way := range ways {
		args := []string{"--preserve-credentials", "-t", target, "-U"}
		got := runAs(t, way, []string{"SHELL=/bin/sh", "ENV="}, args...)
		if got.code != 0 {
			t.Errorf("%s: got %+v", way, got)
		}
		if got := runAs(t, way, []string{"SHELL=sh"}, args...); got != (answer{127, "nsenter: failed to execute sh: No such file or directory\n"}) {
			t.Errorf("%s: a shell without a folder: got %+v", way, got)
		}
	}
}

// TestSignals tests that a signal for nsenter reaches the program, that the ones
// of the terminal do not end nsenter, and that nsenter ends as the program ends.
func TestSignals(t *testing.T) {
	target := strconv.Itoa(startTarget(t, true, ":"))
	const script = `trap 'echo usr1' USR1; trap 'echo term; exit 9' TERM; echo ready; while :; do sleep 0.05; done`
	for _, way := range []string{"hail", "alone"} {
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		p, err := start(way, nil, []string{"--preserve-credentials", "-t", target, "-U", "sh", "-c", script}, w)
		_ = w.Close()
		if err != nil {
			t.Fatal(err)
		}
		timer := time.AfterFunc(time.Minute, func() { _ = syscall.Kill(p.Pid, syscall.SIGKILL) })
		var seen bytes.Buffer
		wait := func(text string) {
			buf := make([]byte, 256)
			_ = r.SetReadDeadline(time.Now().Add(time.Minute))
			for !strings.Contains(seen.String(), text) && seen.Len() < 1<<16 {
				n, err := r.Read(buf)
				seen.Write(buf[:n])
				if err != nil {
					t.Fatalf("%s: got %q and %v, want %q", way, seen.String(), err, text)
				}
			}
		}
		wait("ready\n")
		_ = syscall.Kill(p.Pid, syscall.SIGINT)
		_ = syscall.Kill(p.Pid, syscall.SIGUSR1)
		wait("usr1\n")
		_ = syscall.Kill(p.Pid, syscall.SIGTERM)
		wait("term\n")
		if st, err := p.Wait(); err != nil || status(st) != 9 {
			t.Errorf("%s: got %v, %v, want the status 9", way, st, err)
		}
		timer.Stop()
		_ = r.Close()
	}
}

// TestFiles tests the namespaces that no path names.
func TestFiles(t *testing.T) {
	pid := startTarget(t, true, ":")
	files := applet.SystemHost().NamespaceFiles
	p, err := files.Process(pid, 0)
	if err != nil {
		t.Skipf("this kernel has no descriptor of a process: %v", err)
	}
	defer p.Close()
	fi, err := p.Stat()
	if err != nil {
		t.Fatal(err)
	}
	ino := fi.Sys().(*syscall.Stat_t).Ino
	if again, err := files.Process(pid, ino); err != nil {
		t.Errorf("Process with its own inode: %v", err)
	} else {
		_ = again.Close()
	}
	if again, err := files.Process(pid, ino+1); err == nil {
		_ = again.Close()
		t.Error("Process took another inode")
	}
	// The parent of the user namespace of the target is that of the test.
	u, err := os.Open(fmt.Sprintf("/proc/%d/ns/user", pid))
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	parent, err := files.UserParent(u)
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	a, err := parent.Stat()
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.Stat("/proc/self/ns/user")
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(a, b) {
		t.Error("the parent is another namespace")
	}
	if _, err := files.UserParent(parent); err == nil {
		t.Error("the namespace of the test has a parent that it can see")
	}
}

// TestByID opens the network namespace of the test by its number.
func TestByID(t *testing.T) {
	own, err := os.Open("/proc/self/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	defer own.Close()
	// NS_GET_ID of linux/nsfs.h.
	const nsGetID = 0x8008b70d
	var id uint64
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, own.Fd(), nsGetID, uintptr(unsafe.Pointer(&id))); errno != 0 {
		t.Skipf("this kernel gives a namespace no number: %v", errno)
	}
	files := applet.SystemHost().NamespaceFiles
	f, err := files.ByID(id)
	if err != nil {
		t.Skipf("this kernel opens no namespace by its number: %v", err)
	}
	defer f.Close()
	a, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	b, err := own.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(a, b) {
		t.Error("ByID opened another namespace")
	}
	if f, err := files.ByID(1<<64 - 1); err == nil {
		_ = f.Close()
		t.Error("ByID opened a namespace that does not exist")
	}
}
