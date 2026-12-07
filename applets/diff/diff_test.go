package diff

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of diff and compares the answers with GNU diff.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Diff)
}

// runMem runs diff with the arguments args in a file system in memory that
// holds the files files, each with the time mtime, in the zone UTC.
func runMem(t *testing.T, files map[string]string, mtime time.Time, args ...string) (string, string, int) {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		f, err := mem.OpenFile("w/"+name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
		f.Close()
		if err := mem.Chtimes("w/"+name, mtime, mtime, true); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args:   append([]string{"diff"}, args...),
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		FS:     mem,
		Dir:    "/w",
		Env:    applet.Environ{"LC_ALL=C", "TZ=UTC"},
		Host:   applet.SystemHost(),
		Applet: "diff",
		Direct: true,
	}
	res := Diff.Run(context.Background(), inv)
	return stdout.String(), stderr.String(), res.Status
}

// TestHeaderTimes checks the times in the headers of -u and -c, which the
// cases cannot hold, because they change with each run.
func TestHeaderTimes(t *testing.T) {
	mtime := time.Date(2026, 3, 4, 5, 6, 7, 123456789, time.UTC)
	files := map[string]string{"a": "1\n", "b c": "2\n"}
	out, _, status := runMem(t, files, mtime, "-u", "a", "b c")
	want := "--- a\t2026-03-04 05:06:07.123456789 +0000\n+++ \"b c\"\t2026-03-04 05:06:07.123456789 +0000\n@@ -1 +1 @@\n-1\n+2\n"
	if out != want || status != 1 {
		t.Errorf("-u: %q, %d, want %q, 1", out, status, want)
	}
	out, _, _ = runMem(t, files, mtime, "-c", "a", "b c")
	want = "*** a\tWed Mar  4 05:06:07 2026\n--- \"b c\"\tWed Mar  4 05:06:07 2026\n"
	if !strings.HasPrefix(out, want) {
		t.Errorf("-c: %q, want the prefix %q", out, want)
	}
	out, _, _ = runMem(t, files, mtime, "-u", "-L", "x", "a", "b c")
	want = "--- x\n+++ \"b c\"\t2026-03-04 05:06:07.123456789 +0000\n"
	if !strings.HasPrefix(out, want) {
		t.Errorf("one label: %q, want the prefix %q", out, want)
	}
}

// TestVersion checks that -v is --version, as in GNU diff.
func TestVersion(t *testing.T) {
	out, _, status := runMem(t, nil, time.Time{}, "-v")
	if !strings.HasPrefix(out, "diff (GNU diffutils) 3.12\n") || status != 0 {
		t.Errorf("-v: %q, %d", out, status)
	}
}

// TestScan checks how the old form -NUM comes out of the arguments.
func TestScan(t *testing.T) {
	tests := []struct {
		args   []string
		out    []string
		digits int
	}{
		{[]string{"-5", "a", "b"}, []string{"a", "b"}, 5},
		{[]string{"-u12", "a"}, []string{"-u", "a"}, 12},
		{[]string{"-U1", "a"}, []string{"-U1", "a"}, -1},
		{[]string{"-C", "2", "a"}, []string{"-C", "2", "a"}, -1},
		{[]string{"-x5", "a"}, []string{"-x5", "a"}, -1},
		{[]string{"--", "-5"}, []string{"--", "-5"}, -1},
		{[]string{"-qv"}, []string{"-q", "--version"}, -1},
		{[]string{"--label", "-5", "-3"}, []string{"--label", "-5"}, 3},
	}
	for _, tt := range tests {
		out, digits, _ := scan(tt.args, nil)
		if strings.Join(out, " ") != strings.Join(tt.out, " ") || digits != tt.digits {
			t.Errorf("scan(%q) = %q, %d, want %q, %d", tt.args, out, digits, tt.out, tt.digits)
		}
	}
}

// TestLargeFiles checks that two large files with many changes end in
// time, with a script that turns the first into the second.
func TestLargeFiles(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 4000
	}
	a := make([]int, n)
	b := make([]int, n)
	x := uint32(1)
	for i := range a {
		x = x*1103515245 + 12345
		a[i] = int(x>>16) % 3
		x = x*1103515245 + 12345
		b[i] = int(x>>16) % 3
	}
	ca, cb := compare(nil, a, b, a, b, 0, false)
	i, j := 0, 0
	for i < n || j < n {
		switch {
		case i < n && ca[i]:
			i++
		case j < n && cb[j]:
			j++
		case i < n && j < n && a[i] == b[j]:
			i++
			j++
		default:
			t.Fatalf("lines %d and %d do not change but differ", i, j)
		}
	}
}
