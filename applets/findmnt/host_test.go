//go:build !js && !wasip1

package findmnt

import (
	"bytes"
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// TestHost runs findmnt on the mounts of this system. It checks only what
// holds on each system: there is a mount, and the folder of the test is on
// one.
func TestHost(t *testing.T) {
	dir := t.TempDir()
	findmnt := func(args ...string) string {
		var stdout, stderr bytes.Buffer
		res := run(context.Background(), &applet.Invocation{
			Args: append([]string{"findmnt"}, args...), Stdin: strings.NewReader(""), Stdout: &stdout, Stderr: &stderr,
			FS: vfs.OS(), Dir: dir, Host: applet.SystemHost(), Applet: "findmnt", Direct: true,
		})
		if res.Status != 0 || stdout.Len() == 0 || stderr.Len() > 0 {
			t.Errorf("%q: status %d, %q, %s", args, res.Status, stdout.String(), stderr.String())
		}
		t.Logf("%q\n%s", args, stdout.String())
		return stdout.String()
	}
	findmnt()
	var got struct{ Filesystems []map[string]any }
	if err := json.Unmarshal([]byte(findmnt("-lJ")), &got); err != nil || len(got.Filesystems) == 0 {
		t.Errorf("the JSON has %d mounts: %v", len(got.Filesystems), err)
	}
	target := strings.TrimSuffix(findmnt("-funo", "TARGET", "-T", dir), "\n")
	if again := findmnt("-Recvruno", "SOURCE,TARGET,FSTYPE,OPTIONS,FSROOT", target); !strings.Contains(again, " "+target+" ") && !strings.Contains(target, " ") {
		t.Errorf("the mount %q is not in %q", target, again)
	}
	if runtime.GOOS != "windows" {
		if got := findmnt("-funo", "TARGET", "/"); got != "/\n" {
			t.Errorf("the root is %q", got)
		}
	}
}
