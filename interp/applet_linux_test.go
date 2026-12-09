package interp

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/flock"
)

// appletProbe is an applet that writes to its standard error what the
// shell gave it.
var appletProbe = &applet.Command{Name: "appletprobe", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
	_, fd3 := inv.Descriptor(3)
	fmt.Fprintf(inv.Stderr, "umask=%04o dir=%s x=%s y=%s term=%v fd3=%v\n",
		inv.Umask, filepath.Base(inv.Dir), inv.Env.Get("X"), inv.Env.Get("Y"), inv.IsTerminal(1), fd3)
	return applet.Exit(3)
}}

// runApplets runs script in a shell that runs the applets flock and
// appletprobe for a name that PATH does not find, as applet_fallback asks.
// PATH holds only true.
func runApplets(t *testing.T, dir, script string, env ...string) result {
	t.Helper()
	bin := t.TempDir()
	for _, p := range []string{"/usr/bin/true", "/bin/true"} {
		if _, err := os.Stat(p); err == nil {
			if err := os.Symlink(p, filepath.Join(bin, "true")); err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	var stdout, stderr bytes.Buffer
	sh := New(Config{
		Name:   "bash",
		Env:    append([]string{"PATH=" + bin, "HOME=" + dir}, env...),
		Dir:    dir,
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		Umask:  0o022,
		Path:   "/bin/hail",
		Self:   self,
		Applets: func(name string) *applet.Command {
			switch name {
			case "flock":
				return flock.Flock
			case "appletprobe":
				return appletProbe
			}
			return nil
		},
	})
	if err := sh.Shopt("applet_fallback", true); err != nil {
		t.Fatal(err)
	}
	status := sh.RunString(script)
	sh.close()
	return result{stdout: stdout.String(), stderr: stderr.String(), status: status}
}

// appletLockScript locks a file through a descriptor of the shell, with
// flock in the process of the shell, as in bash with flock of util-linux.
const appletLockScript = `exec 9>f
flock 9; echo lock=$?
(exec 7>f; flock -n 7; echo other=$?)
flock -u 9; echo unlock=$?
(exec 7>f; flock -n 7; echo after=$?)
flock 9; (exec 7>f; flock -n 7; echo held=$?)
flock -n 8 2>&1; echo bad=$?
flock 9 true; echo cmd=$?
[ -f 9 ] && echo made
`

// appletLockOut is what bash with flock of util-linux 2.42 prints for
// appletLockScript.
const appletLockOut = `lock=0
other=1
unlock=0
after=0
held=1
flock: 8: Bad file descriptor
bad=65
cmd=0
made
`

// TestAppletDescriptors checks that an applet in the process of the shell
// gets the descriptors of the shell above 2, so that flock locks the file
// of a descriptor that exec opened. Where bash and flock are on PATH, the
// test runs the script under bash too.
func TestAppletDescriptors(t *testing.T) {
	r := runApplets(t, t.TempDir(), appletLockScript)
	if r.stdout != appletLockOut || r.stderr != "" || r.status != 0 {
		t.Errorf("hail printed %q and %q with status %d, want %q", r.stdout, r.stderr, r.status, appletLockOut)
	}
	bash := bash53()
	if bash == "" || !onPath("flock") {
		return
	}
	dir := t.TempDir()
	out, _, err := runOutput(bash, []string{"bash", "-c", appletLockScript}, []string{"PATH=" + os.Getenv("PATH")}, dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if out != appletLockOut {
		t.Errorf("bash printed %q, want %q", out, appletLockOut)
	}
}

// onPath reports whether a file named name is in a directory of PATH.
func onPath(name string) bool {
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		if fi, err := os.Stat(filepath.Join(dir, name)); err == nil && !fi.IsDir() {
			return true
		}
	}
	return false
}

// TestAppletState checks that an applet gets the umask, the directory and
// the exported variables of the shell, a terminal on its standard output
// as a terminal, and the status that it returns.
func TestAppletState(t *testing.T) {
	ptm, pts := openPty(t)
	defer ptm.Close()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := `umask 027; cd sub; export X=1; Y=2
appletprobe; echo $?
appletprobe >"$PTS" 3>/dev/null
(umask 077; X=3 appletprobe)
appletprobe 3>&-
`
	r := runApplets(t, dir, script, "PTS="+pts)
	wantErr := `umask=0027 dir=sub x=1 y= term=false fd3=false
umask=0027 dir=sub x=1 y= term=true fd3=true
umask=0077 dir=sub x=3 y= term=false fd3=false
umask=0027 dir=sub x=1 y= term=false fd3=false
`
	if r.stdout != "3\n" || r.stderr != wantErr {
		t.Errorf("got %q and %q, want %q and %q", r.stdout, r.stderr, "3\n", wantErr)
	}
}

// openPty opens a new pseudo-terminal, and returns its master and the path
// of its slave.
func openPty(t *testing.T) (*os.File, string) {
	t.Helper()
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		unix.Close(fd)
		t.Skipf("unlocking the pseudo-terminal: %v", err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		unix.Close(fd)
		t.Skipf("finding the pseudo-terminal: %v", err)
	}
	return os.NewFile(uintptr(fd), "/dev/ptmx"), fmt.Sprintf("/dev/pts/%d", n)
}
