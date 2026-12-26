package unshare

import (
	"bytes"
	"context"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/echo"
	"github.com/xo/hail/applets/internal/wrap/wraptest"
	"github.com/xo/hail/applets/truefalse"
	"github.com/xo/hail/proc"
)

// TestMain lets the binary of the tests be the starter of realRun, which a
// build by Go needs for --mount-proc and --propagation.
func TestMain(m *testing.M) {
	proc.RunStarter(os.Args)
	os.Exit(m.Run())
}

// runner runs the programs of the cases as a user that is not root.
var runner = wraptest.User{Programs: applettest.Programs{"true": truefalse.True, "false": truefalse.False, "echo": echo.Echo}}

// TestGolden runs the cases of unshare and compares the answers with
// unshare of util-linux.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Unshare, "unshare", runner)
}

// lockedBuffer is a buffer that two tasks of the runner write at once.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// realRun runs args with real programs, as a whole process does, and
// returns the status and the output.
func realRun(t *testing.T, cmd *applet.Command, args ...string) (int, string) {
	t.Helper()
	out := &lockedBuffer{}
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	inv := &applet.Invocation{
		Args: args, Stdin: strings.NewReader(""), Stdout: out, Stderr: out,
		FS: vfs.OS(), Dir: dir, Env: applet.Environ{"LC_ALL=C", "PATH=" + os.Getenv("PATH")},
		Umask: 0o22, Host: applet.SystemHost(), Runner: &applet.ProcessRunner{Umask: 0o22, Starter: self},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var res applet.Result
	if cmd != nil {
		res = cmd.Run(ctx, inv)
	} else {
		r, err := inv.Runner.Run(ctx, inv, args)
		if err != nil {
			t.Skipf("%q: %v", args, err)
		}
		res = r
	}
	if res.Signal != 0 {
		return 128 + int(res.Signal), out.String()
	}
	return res.Status, out.String()
}

// TestNamespaces runs real programs in namespaces as a user that is not
// root, and compares the answers with unshare of util-linux where it is
// on PATH.
func TestNamespaces(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("namespaces are a feature of Linux")
	}
	if os.Geteuid() == 0 {
		t.Skip("the cases are for a user that is not root")
	}
	// Ubuntu 24.04 lets a user make a user namespace, but AppArmor takes
	// the capabilities in it away. Then unshare of util-linux cannot write
	// its uid_map, and a mount namespace fails.
	if st, out := realRun(t, Unshare, "unshare", "-rm", "true"); st != 0 {
		t.Skipf("this host gives no user namespace to a user: %d %q", st, out)
	}
	finder := &applet.Invocation{FS: vfs.OS(), Dir: "/", Env: applet.Environ{"PATH=" + os.Getenv("PATH")}}
	_, refErr := finder.LookPath("unshare")
	if refErr == nil {
		if st, out := realRun(t, nil, "unshare", "-rm", "true"); st != 0 {
			t.Skipf("unshare of util-linux gets no user namespace on this host: %d %q", st, out)
		}
	}
	uid, gid := strconv.Itoa(os.Geteuid()), strconv.Itoa(os.Getegid())
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"-r", "id", "-u"}, "0\n"},
		{[]string{"-r", "id", "-g"}, "0\n"},
		{[]string{"-U", "id", "-u"}, "65534\n"},
		{[]string{"-c", "id", "-u"}, uid + "\n"},
		{[]string{"-c", "id", "-g"}, gid + "\n"},
		{[]string{"--map-user=5", "id", "-u"}, "5\n"},
		{[]string{"--map-group=7", "id", "-g"}, "7\n"},
		{[]string{"-r", "--map-user=5", "id", "-u"}, "5\n"},
		{[]string{"-rmu", "sh", "-c", "hostname hail-test && hostname"}, "hail-test\n"},
		{[]string{"-rpf", "sh", "-c", "echo $$"}, "1\n"},
		{[]string{"-rp", "sh", "-c", "test $$ != 1 && sh -c 'echo $$; true'; true"}, "1\n"},
		{[]string{"-rn", "sh", "-c", "grep -c lo: /proc/net/dev"}, "1\n"},
		{[]string{"-r", "--keep-caps", "sh", "-c", "grep -c 'CapAmb:.*[1-9a-f]' /proc/self/status"}, "1\n"},
		{[]string{"-r", "sh", "-c", "grep CapAmb /proc/self/status"}, "CapAmb:\t0000000000000000\n"},
		{[]string{"-r", "-S", "0", "id", "-u"}, "0\n"},
		{[]string{"-r", "-S", "5", "id"}, "unshare: setuid() failed: Invalid argument\n"},
		{[]string{"-r", "-G", "0", "id"}, "unshare: setgroups failed: Operation not permitted\n"},
		{[]string{"-r", "--root", "/", "--wd", "/usr", "pwd"}, "/usr\n"},
		{[]string{"-r", "--wd", "/", "pwd"}, "/\n"},
		{[]string{"-m", "true"}, "unshare: unshare failed: Operation not permitted\n"},
		{[]string{"--root", "/", "true"}, "unshare: cannot change root directory to '/': Operation not permitted\n"},
		{[]string{"-r", "sh", "-c", "exit 3"}, ""},
		{[]string{"-rf", "sh", "-c", "kill -TERM $$"}, ""},
		{[]string{"-rpf", "--mount-proc", "sh", "-c", "set -- /proc/[0-9]*; echo $#"}, "1\n"},
		{[]string{"-rpf", "--mount-proc", "--root", "/", "--wd", "/usr", "sh", "-c", "pwd; set -- /proc/[0-9]*; echo $#"}, "/usr\n1\n"},
		{[]string{"-rpf", "--mount-proc=/nonexistent", "true"}, "unshare: mount /nonexistent failed: No such file or directory\n"},
		{[]string{"-r", "--mount-proc", "true"}, "unshare: mount /proc failed: Operation not permitted\n"},
		{[]string{"-rm", "--propagation", "shared", "sh", "-c", "awk '$5 == \"/\"' /proc/self/mountinfo | grep -c shared:"}, "1\n"},
		{[]string{"-rm", "--propagation", "slave", "sh", "-c", "awk '$5 == \"/\"' /proc/self/mountinfo | grep -c master:"}, "1\n"},
		{[]string{"-rm", "sh", "-c", "awk '$5 == \"/\"' /proc/self/mountinfo | grep -c 'shared:\\|master:'"}, "0\n"},
		{[]string{"-rpf", "--mount-proc", "--propagation", "slave", "-S", "0", "id", "-u"}, "0\n"},
		{[]string{"-rpf", "--mount-proc", "-S", "5", "id", "-u"}, "unshare: setuid() failed: Invalid argument\n"},
		{[]string{"-rp", "--mount-proc", "true"}, "unshare: mount /proc failed: Operation not permitted\n"},
		// The user is not root in the namespace, so the starter must keep
		// its capabilities until it mounted proc, and the program has none.
		{[]string{"-cpf", "--mount-proc", "sh", "-c", "echo $$; grep -c 'Cap[IPEA].*: *\t*0*$' /proc/self/status"}, "1\n4\n"},
		{[]string{"-rm", "--propagation", "slave", "--keep-caps", "sh", "-c", "grep -c 'CapAmb:.*[1-9a-f]' /proc/self/status"}, "1\n"},
		{[]string{"-U", "--setgroups", "deny", "cat", "/proc/self/setgroups"}, "deny\n"},
		{[]string{"--map-users", "0:0:0", "cat", "/proc/self/setgroups"}, "allow\n"},
		{[]string{"-rT", "--boottime", "70", "--monotonic", "-1", "--boottime", "50", "sh", "-c", "awk '{print $1, $2, $3}' /proc/self/timens_offsets"}, "monotonic -1 0\nboottime 50 0\n"},
		{[]string{"-rTp", "--boottime", "50", "sh", "-c", "sh -c 'echo $$; grep -c \"boottime *50 *0\" /proc/self/timens_offsets; true'; true"}, "1\n1\n"},
		{[]string{"-rT", "--boottime", "100000000000", "true"}, "unshare: failed to write to /proc/self/timens_offsets: Numerical result out of range\n"},
	}
	for _, test := range tests {
		args := append([]string{"unshare"}, test.args...)
		st, out := realRun(t, Unshare, args...)
		if out != test.want {
			t.Errorf("%q: got %d, %q; want %q", test.args, st, out, test.want)
		}
		if refErr != nil {
			continue
		}
		rst, rout := realRun(t, nil, args...)
		if st != rst || out != rout {
			t.Errorf("%q: got %d, %q; unshare of util-linux gave %d, %q", test.args, st, out, rst, rout)
		}
	}
}
