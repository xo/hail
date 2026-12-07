package dos2unix

import (
	"bytes"
	"context"
	"io/fs"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of dos2unix and compares the answers with
// dos2unix 7.5.7.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Dos2unix)
}

// TestGoldenUnix2dos runs the cases of unix2dos and compares the answers
// with unix2dos of dos2unix 7.5.7.
func TestGoldenUnix2dos(t *testing.T) {
	applettest.Golden(t, Unix2dos)
}

// runMem runs cmd with the arguments args in the folder /w of mem, and
// returns the standard output, the standard error and the result.
func runMem(t *testing.T, cmd *applet.Command, mem *vfs.Mem, stdin string, args ...string) (string, string, applet.Result) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args:   args,
		Stdin:  strings.NewReader(stdin),
		Stdout: &stdout,
		Stderr: &stderr,
		FS:     mem,
		Dir:    "/w",
		Env:    applet.Environ{"LC_ALL=C"},
		Umask:  0o022,
		Host:   applet.Host{},
		Applet: cmd.Name,
		Direct: true,
	}
	res := cmd.Run(context.Background(), inv)
	return stdout.String(), stderr.String(), res
}

// newMem returns a file system in memory as the user uid, with the folder
// w and the files files in it, each with the mode 0644.
func newMem(t *testing.T, uid int, files map[string]string) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMemAs(uid, uid, nil)
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		f, err := vfs.OpenFile(mem, "w/"+name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return mem
}

// TestUsage holds what dos2unix 7.5.7 does with an option that it does
// not know: it writes its whole help to the standard output, and gives the
// status 1. The help of hail is in its own words, so it is not a golden
// case.
func TestUsage(t *testing.T) {
	for _, args := range [][]string{
		{"dos2unix", "-z"},
		{"dos2unix", "--zzz", "f"},
		{"dos2unix", "-gb", "f"},
		{"dos2unix", "-kq", "f"},
		{"dos2unix", "--convmode=mac", "f"},
		{"dos2unix", "-"},
	} {
		mem := newMem(t, 1000, map[string]string{"f": "a\r\n"})
		out, errText, res := runMem(t, Dos2unix, mem, "", args...)
		if res.Status != 1 || errText != "" || !strings.HasPrefix(out, "Usage: dos2unix [OPTION]...") {
			t.Errorf("%v: status %d, stdout %q, stderr %q", args, res.Status, out, errText)
		}
		if data, _ := fs.ReadFile(mem, "w/f"); string(data) != "a\r\n" {
			t.Errorf("%v: f = %q, want it unchanged", args, data)
		}
	}
	// An unknown option after a file stops the run after the file.
	mem := newMem(t, 1000, map[string]string{"f": "a\r\n"})
	if _, _, res := runMem(t, Dos2unix, mem, "", "dos2unix", "f", "-z"); res.Status != 1 {
		t.Errorf("status %d, want 1", res.Status)
	}
	if data, _ := fs.ReadFile(mem, "w/f"); string(data) != "a\n" {
		t.Errorf("f = %q, want %q", data, "a\n")
	}
}

// TestHelpVersion checks that --help, -V and -L end the run with the
// status 0.
func TestHelpVersion(t *testing.T) {
	for _, tt := range []struct {
		cmd  *applet.Command
		args []string
		want string
	}{
		{Dos2unix, []string{"dos2unix", "-h"}, "Usage: dos2unix "},
		{Unix2dos, []string{"unix2dos", "--help", "-z"}, "Usage: unix2dos "},
		{Dos2unix, []string{"dos2unix", "-V"}, "dos2unix 7.5.7\n"},
		{Unix2dos, []string{"unix2dos", "--version"}, "unix2dos 7.5.7\n"},
		{Dos2unix, []string{"dos2unix", "-L"}, "This dos2unix is an applet of hail"},
	} {
		out, errText, res := runMem(t, tt.cmd, newMem(t, 1000, nil), "", tt.args...)
		if res.Status != 0 || errText != "" || !strings.HasPrefix(out, tt.want) {
			t.Errorf("%v: status %d, stdout %q, stderr %q", tt.args, res.Status, out, errText)
		}
	}
}

// TestUnreadable holds what dos2unix 7.5.7 printed for a file that it
// cannot read, as a user who is not root. The status is the errno of the
// last error.
func TestUnreadable(t *testing.T) {
	mem := newMem(t, 1000, map[string]string{"ro": "a\r\n", "g": "b\r\n"})
	if err := mem.Chmod("w/ro", 0); err != nil {
		t.Fatal(err)
	}
	_, errText, res := runMem(t, Dos2unix, mem, "", "dos2unix", "nofile", "ro", "g")
	want := "dos2unix: nofile: No such file or directory\n" +
		"dos2unix: Skipping nofile, not a regular file.\n" +
		"dos2unix: ro: Permission denied\n" +
		"dos2unix: problems converting file ro\n" +
		"dos2unix: converting file g to Unix format...\n"
	if errText != want || res.Status != 13 {
		t.Errorf("stderr %q, status %d\nwant %q, status 13", errText, res.Status, want)
	}
	_, _, res = runMem(t, Dos2unix, mem, "", "dos2unix", "ro", "nofile")
	if res.Status != 2 {
		t.Errorf("status %d, want 2", res.Status)
	}
	// A folder that cannot be written holds no temporary file.
	mem = newMem(t, 1000, nil)
	if err := mem.Mkdir("w/d", 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := vfs.OpenFile(mem, "w/d/f", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write([]byte("a\r\n"))
	_ = f.Close()
	if err := mem.Chmod("w/d", 0o555); err != nil {
		t.Fatal(err)
	}
	_, errText, res = runMem(t, Dos2unix, mem, "", "dos2unix", "d/f")
	want = "dos2unix: Failed to open temporary output file: Permission denied\n" +
		"dos2unix: problems converting file d/f\n"
	if errText != want || res.Status != 13 {
		t.Errorf("stderr %q, status %d\nwant %q, status 13", errText, res.Status, want)
	}
}

// TestRenameFails holds what dos2unix 7.5.7 printed when its temporary
// file cannot take the place of the output file, such as a folder. The
// name of the temporary file is random.
func TestRenameFails(t *testing.T) {
	mem := newMem(t, 1000, map[string]string{"f": "a\r\n"})
	if err := mem.Mkdir("w/sub", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := mem.Mkdir("w/sub/x", 0o755); err != nil {
		t.Fatal(err)
	}
	_, errText, res := runMem(t, Dos2unix, mem, "", "dos2unix", "-n", "f", "sub")
	re := regexp.MustCompile(`^dos2unix: problems renaming '\./d2utmp[A-Za-z0-9]{6}' to 'sub': (Is a directory|Directory not empty|File exists)\n` +
		`          output file remains in '\./d2utmp[A-Za-z0-9]{6}'\n` +
		`dos2unix: problems converting file f to file sub\n$`)
	if !re.MatchString(errText) || res.Status == 0 {
		t.Errorf("stderr %q, status %d", errText, res.Status)
	}
}

// TestKeep checks that a converted file keeps its time with -k, and its
// owner when root converts it.
func TestKeep(t *testing.T) {
	mem := newMem(t, 0, map[string]string{"f": "a\r\n", "g": "b\r\n"})
	old := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	for _, n := range []string{"w/f", "w/g"} {
		if err := vfs.Chtimes(mem, n, old, old, true); err != nil {
			t.Fatal(err)
		}
		if err := mem.Chown(n, 1000, 1001); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"dos2unix", "-k", "f"}, {"dos2unix", "g"}} {
		if _, errText, res := runMem(t, Dos2unix, mem, "", args...); res.Status != 0 {
			t.Fatalf("status %d, stderr %q", res.Status, errText)
		}
	}
	for _, n := range []string{"w/f", "w/g"} {
		fi, err := fs.Stat(mem, n)
		if err != nil {
			t.Fatal(err)
		}
		st, ok := vfs.StatOf(fi)
		if !ok || st.UID != 1000 || st.GID != 1001 {
			t.Errorf("%s: owner %+v, want 1000:1001", n, st)
		}
		if got := fi.ModTime().Equal(old); got != (n == "w/f") {
			t.Errorf("%s: time %v, kept %v", n, fi.ModTime(), got)
		}
	}
}

// TestQuiet checks that -q hides the messages and gives the status 0.
func TestQuiet(t *testing.T) {
	mem := newMem(t, 1000, map[string]string{"f": "a\x01\r\n"})
	_, errText, res := runMem(t, Dos2unix, mem, "", "dos2unix", "-q", "--error-binary", "nofile", "f", "-c", "mac", "-v", "f")
	if errText != "" || res.Status != 0 {
		t.Errorf("stderr %q, status %d", errText, res.Status)
	}
}
