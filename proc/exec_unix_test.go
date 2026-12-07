//go:build unix && (!tinygo || linux)

package proc

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// helperExec reads args as the arguments of a starter after the
// descriptor, and replaces the test binary with the program through Exec.
// It writes the error of Exec to descriptor 2 and returns 4.
func helperExec(args []string) int {
	attr := &Attr{Env: os.Environ()}
	if len(args) > 0 && strings.HasPrefix(args[0], "out=") {
		f, err := os.Create(args[0][4:])
		if err != nil {
			return 2
		}
		attr.Files = []*os.File{os.Stdin, f, os.Stderr}
		args = args[1:]
	}
	report := false
	if len(args) > 0 && strings.HasPrefix(args[0], "dir=") {
		attr.Dir = args[0][4:]
		attr.SetUmask, attr.Umask = true, 0o077
		args = args[1:]
		report = true
	}
	st, err := parseStarter(args)
	if err != nil {
		_, _ = os.Stderr.WriteString(err.Error() + "\n")
		return 2
	}
	attr.Settings = st.settings
	err = Exec(st.path, st.argv, attr)
	var ae *AttrError
	if errors.As(err, &ae) {
		_, _ = os.Stderr.WriteString("setting " + string(ae.Setting) + ": " + ae.Err.Error() + "\n")
	} else {
		_, _ = os.Stderr.WriteString("exec: " + err.Error() + "\n")
	}
	if report {
		wd, _ := os.Getwd()
		mask := syscall.Umask(0)
		_, _ = os.Stderr.WriteString("dir=" + wd + " umask=" + strconv.FormatInt(int64(mask), 8) + "\n")
	}
	return 4
}

// TestExecSearch finds a program on PATH as execvp does, and gives ENOENT
// and EACCES as it does.
func TestExecSearch(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/noexec", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, want string }{
		{"no-such-program", "exec: " + syscall.ENOENT.Error()},
		{"noexec", "exec: " + syscall.EACCES.Error()},
		{"", "exec: " + syscall.ENOENT.Error()},
	} {
		cmd := exec.Command(self(t), helperArg, "exec", "search", "--", c.name, c.name)
		cmd.Env = []string{"PATH=" + dir + ":/usr/bin"}
		out, _ := cmd.CombinedOutput()
		if got := strings.TrimSpace(string(out)); got != c.want {
			t.Errorf("%q: got %q, want %q", c.name, got, c.want)
		}
	}
}

// TestExecFiles gives the program another standard output through Exec,
// and gives the old one back when execve fails.
func TestExecFiles(t *testing.T) {
	out := t.TempDir() + "/out"
	cmd := exec.Command(self(t), helperArg, "exec", "out="+out, "--", sh, "sh", "-c", "echo to-file")
	got, err := cmd.CombinedOutput()
	if err != nil || len(got) != 0 {
		t.Errorf("got %q, %v", got, err)
	}
	if b, _ := os.ReadFile(out); string(b) != "to-file\n" {
		t.Errorf("file holds %q", b)
	}
	cmd = exec.Command(self(t), helperArg, "exec", "out="+out, "--", "/no/such/file", "x")
	got, _ = cmd.CombinedOutput()
	if want := "exec: " + syscall.ENOENT.Error() + "\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestExecRestores gives back the working directory and the umask when
// execve fails (D57).
func TestExecRestores(t *testing.T) {
	start, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	cmd := exec.Command(self(t), helperArg, "exec", "dir="+other, "--", "/no/such/file", "x")
	cmd.Dir = start
	// The child inherits the umask of the test.
	mask := syscall.Umask(0)
	syscall.Umask(mask)
	got, _ := cmd.CombinedOutput()
	want := "exec: " + syscall.ENOENT.Error() + "\ndir=" + start + " umask=" + strconv.FormatInt(int64(mask), 8) + "\n"
	if string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
