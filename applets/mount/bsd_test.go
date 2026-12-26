//go:build darwin || dragonfly || freebsd || netbsd || openbsd

package mount

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// runReal runs an applet on the system, as a whole process does.
func runReal(t *testing.T, args ...string) (string, int) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
		FS: vfs.OS(), Dir: "/", Env: applet.Environ{"LC_ALL=C", "PATH=/bin:/usr/bin:/sbin:/usr/sbin"},
		Umask: 0o22, Host: applet.SystemHost(), Runner: &applet.ProcessRunner{Umask: 0o22, Starter: self},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := Mount
	if args[0] == "umount" {
		cmd = Umount
	}
	st := cmd.Run(ctx, inv).Status
	return out.String(), st
}

// TestRealList checks that the list of the system holds the root.
func TestRealList(t *testing.T) {
	out, st := runReal(t, "mount")
	if st != 0 || !strings.Contains(out, " on / type ") {
		t.Errorf("got %q, %d", out, st)
	}
}

// TestRealUmount checks the message for a folder that is no mount. It changes
// nothing.
func TestRealUmount(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	out, st := runReal(t, "umount", dir)
	if st == 0 || !strings.HasPrefix(out, "umount: "+dir+": ") {
		t.Errorf("got %q, %d", out, st)
	}
}

// TestRealMount mounts a file system in memory and takes it away. These
// systems have no namespaces for mounts, so the test runs only as root and
// when HAIL_TEST_MOUNT is 1, for a VM.
func TestRealMount(t *testing.T) {
	if os.Getenv("HAIL_TEST_MOUNT") != "1" || os.Geteuid() != 0 {
		t.Skip("needs root and HAIL_TEST_MOUNT=1")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"mount", "-t", "tmpfs", "-o", "nosuid", "tmpfs", dir}
	fstype := "tmpfs"
	if runtime.GOOS == "openbsd" {
		// The kernel of OpenBSD has no tmpfs.
		args = []string{"mount", "-t", "mfs", "-o", "nosuid,-s=8m", "swap", dir}
		fstype = "mfs"
	}
	t.Cleanup(func() {
		if out, _ := runReal(t, "mount"); strings.Contains(out, " on "+dir+" ") {
			out, st := runReal(t, "umount", "-f", dir)
			t.Errorf("the mount was still there: %q, %d", out, st)
		}
	})
	if out, st := runReal(t, args...); st != 0 {
		t.Fatalf("%q: got %q, %d", args, out, st)
	}
	list, st := runReal(t, "mount", "-t", fstype)
	if st != 0 || !strings.Contains(list, " on "+dir+" type "+fstype+" (rw") || !strings.Contains(list, "nosuid") {
		t.Errorf("got the list %q, %d", list, st)
	}
	if out, st := runReal(t, "umount", dir); st != 0 {
		t.Errorf("umount: got %q, %d", out, st)
	}
}
