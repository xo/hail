//go:build linux && !tinygo

package netstat

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applets/internal/sockets/sockettest"
)

var record = flag.Bool("record", false, "write testdata/golden.yaml with the answers of netstat of net-tools")

// release is the release of the reference.
const release = "net-tools 2.10"

// needReference skips the test when the program netstat on PATH is not the
// reference, or when the system gives this user no namespace. Ubuntu refuses
// one to a user without rights.
func needReference(t *testing.T) {
	t.Helper()
	b, err := exec.Command("netstat", "-V").Output()
	if first, _, _ := strings.Cut(string(b), "\n"); err != nil || first != release {
		t.Skipf("the program netstat on PATH is not %s", release)
	}
	if out, err := exec.Command("unshare", "-rmn", "true").CombinedOutput(); err != nil {
		t.Skipf("no namespace: %v: %s", err, out)
	}
}

// script puts the files of the test over those of the host, in a namespace.
const script = `for f in services protocols hosts passwd; do mount --bind "$0/etc/$f" "/etc/$f" || exit 99; done
cd / && mount --bind "$0/proc" /proc && exec "$@"`

// runReference runs the reference on a system with files.
func runReference(t *testing.T, files map[string]string, run string) answer {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "proc"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		to := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			t.Fatal(err)
		}
		var err error
		if strings.HasSuffix(name, "/") {
			err = os.Symlink(files[name], to)
		} else {
			err = os.WriteFile(to, []byte(files[name]), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "unshare", append([]string{"-rmn", "sh", "-c", script, dir}, strings.Fields(run)...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C.UTF-8"}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	status := cmd.ProcessState.ExitCode()
	if ctx.Err() != nil || status == 99 || status < 0 {
		t.Skipf("%s: %v: %s", run, err, stderr.String())
	}
	return answer{Run: run, Stdout: stdout.String(), Stderr: maskUsage(stderr.String()), Status: status}
}

// TestRecord writes the answers of the reference to the cases, with the flag
// -record.
func TestRecord(t *testing.T) {
	if !*record {
		t.Skip("the flag -record is not there")
	}
	needReference(t)
	var runs []string
	readYAML(t, "cases.yaml", &runs)
	var b strings.Builder
	lines := func(name, s string) {
		if s == "" {
			return
		}
		fmt.Fprintf(&b, "  %s:\n", name)
		for l := range strings.SplitSeq(strings.TrimSuffix(s, "\n"), "\n") {
			fmt.Fprintf(&b, "  - %q\n", l)
		}
	}
	for _, run := range runs {
		files, args := split(run)
		a := runReference(t, files, args)
		fmt.Fprintf(&b, "- run: %q\n", run)
		lines("stdout", a.Stdout)
		lines("stderr", a.Stderr)
		fmt.Fprintf(&b, "  status: %d\n", a.Status)
	}
	if err := os.WriteFile(filepath.Join("testdata", "golden.yaml"), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestReference compares the applet with the reference on the cases, when the
// reference is there.
func TestReference(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	needReference(t)
	var runs []string
	readYAML(t, "cases.yaml", &runs)
	for _, run := range runs {
		files, args := split(run)
		if got, want := runNetstat(t, files, args), runReference(t, files, args); got != want {
			t.Errorf("%s:\ngot  %+v\nwant %+v", run, got, want)
		}
	}
}

// TestLive compares the applet with the reference on real sockets, in a
// namespace of the network.
func TestLive(t *testing.T) {
	needReference(t)
	sockettest.Live(t, Netstat, []string{
		"netstat -an", "netstat -tulpn", "netstat -tan6W", "netstat -xanp", "netstat -xl", "netstat -wane", "netstat -aneep",
		"netstat -gn", "netstat -i", "netstat -rn", "netstat -rnee", "netstat -r6n", "netstat -s", "netstat -s6",
	})
}
