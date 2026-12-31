package applet_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// printArgvZero is the variable that makes the binary of the test print its
// own name.
const printArgvZero = "HAIL_TEST_PRINT_ARGV_ZERO"

func init() {
	if os.Getenv(printArgvZero) != "" {
		_, _ = os.Stdout.WriteString(os.Args[0])
		os.Exit(0)
	}
}

// TestArgvZero checks that a program gets its own path in the form of Windows
// when an applet starts it by a path of the shell. ssh.exe starts itself again
// by that path, and Windows does not find /c/Windows.
func TestArgvZero(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := append(applet.Environ(os.Environ()), printArgvZero+"=1")
	run := func(name, arg0 string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{Dir: vfs.HostMSYS().Shell(t.TempDir()), Env: env, FS: vfs.OS(), Stdout: &stdout, Stderr: &stderr}
		res, err := new(applet.ProcessRunner).RunAttr(t.Context(), inv, []string{name}, applet.ProcAttr{Arg0: arg0})
		if err != nil || res.Status != 0 {
			t.Fatalf("%s: %v, %+v: %s", name, err, res, stderr.String())
		}
		return stdout.String()
	}
	if got := run(vfs.HostMSYS().Shell(exe), ""); !strings.EqualFold(got, exe) {
		t.Errorf("the program got the name %q, want %q", got, exe)
	}
	if got := run(vfs.HostMSYS().Shell(exe), "other"); got != "other" {
		t.Errorf("the program got the name %q, want the one of Arg0", got)
	}
}
