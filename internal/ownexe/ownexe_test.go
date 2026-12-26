package ownexe

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

const childVar = "HAIL_TEST_OWNEXE"

func TestMain(m *testing.M) {
	if os.Getenv(childVar) == "" {
		os.Exit(m.Run())
	}
	exe, err := Path()
	if err != nil {
		exe = err.Error()
	}
	_, _ = os.Stdout.WriteString(exe)
	os.Exit(0)
}

func TestLoginNames(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no login shell")
	}
	for _, tt := range []struct {
		arg0, shell string
		want        []string
	}{
		{"hail", "/usr/local/bin/hail", nil},
		{"-hail", "/usr/local/bin/hail", []string{"/usr/local/bin/hail", "hail"}},
		{"-hail", "/bin/ksh", []string{"hail"}},
		{"-hail", "hail", []string{"hail"}},
		{"-hail", "", []string{"hail"}},
		{"-", "/bin/ksh", nil},
	} {
		if got := loginNames(tt.arg0, tt.shell); !slices.Equal(got, tt.want) {
			t.Errorf("loginNames(%q, %q) = %q, want %q", tt.arg0, tt.shell, got, tt.want)
		}
	}
}

// TestLoginShell starts this program with the name of a login shell.
func TestLoginShell(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no login shell")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe = filepath.Clean(exe)
	for _, env := range [][]string{
		{"SHELL=" + exe, "PATH=/usr/bin:/bin"},
		{"SHELL=/bin/sh", "PATH=" + filepath.Dir(exe) + ":/usr/bin:/bin"},
	} {
		c := exec.Command(exe)
		c.Args = []string{"-" + filepath.Base(exe)}
		c.Env = append(env, childVar+"=1")
		out, err := c.Output()
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != exe {
			t.Errorf("with %q, the path is %q, want %q", env, out, exe)
		}
	}
}
