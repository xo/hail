package errno

import (
	"context"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of errno with the errors of Linux on every
// system, and compares the answers with errno of moreutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, &applet.Command{Name: "errno", Run: func(_ context.Context, inv *applet.Invocation) applet.Result {
		return run(inv, linuxTable)
	}})
}

// TestHostTable checks the errors of the system that runs the test: each
// error has a name, a number and a text, no name comes twice, and the names
// that every system has are there with the numbers of package syscall.
func TestHostTable(t *testing.T) {
	table := hostTable()
	names := make(map[string]int)
	for _, e := range table {
		if _, twice := names[e.name]; twice {
			t.Errorf("%s comes twice", e.name)
		}
		names[e.name] = e.num
		if e.num <= 0 || e.text == "" || e.text != strings.TrimSpace(e.text) || strings.HasPrefix(strings.ToLower(e.text), "err") && !strings.Contains(e.text, " ") {
			t.Errorf("%s has the number %d and the text %q", e.name, e.num, e.text)
		}
	}
	for _, n := range []string{"EPERM", "ENOENT", "EAGAIN", "EWOULDBLOCK", "ENOTSUP", "EOPNOTSUPP", "EPROTO", "EILSEQ", "ENOTEMPTY", "ELOOP"} {
		if names[n] == 0 {
			t.Errorf("%s is not there", n)
		}
	}
	for n, want := range map[string]int{"EPERM": 1, "ENOENT": 2, "EACCES": 13, "EEXIST": 17, "EINVAL": 22, "EPIPE": 32} {
		if names[n] != want {
			t.Errorf("%s has the number %d, want %d", n, names[n], want)
		}
	}
	for _, e := range table {
		// Package syscall writes "errno 106" for an error that it does not know.
		if e.text == "" || strings.HasPrefix(e.text, "Errno ") {
			t.Errorf("%s has the text %q", e.name, e.text)
		}
	}
	if len(table) < 75 {
		t.Errorf("the table has %d errors", len(table))
	}
	switch runtime.GOOS {
	case "windows", "js", "wasip1":
		// Package syscall of Go has numbers of its own there.
		return
	}
	// Each of these systems has one number for EAGAIN and EWOULDBLOCK, and
	// package syscall for wasip1 has only the first name.
	for n, e := range map[string]syscall.Errno{
		"EAGAIN": syscall.EAGAIN, "EWOULDBLOCK": syscall.EAGAIN, "EDEADLK": syscall.EDEADLK, "ENOTSUP": syscall.ENOTSUP,
		"EOPNOTSUPP": syscall.EOPNOTSUPP, "EPROTO": syscall.EPROTO, "EILSEQ": syscall.EILSEQ, "ETIMEDOUT": syscall.ETIMEDOUT,
		"ENOTEMPTY": syscall.ENOTEMPTY, "ECONNREFUSED": syscall.ECONNREFUSED, "ELOOP": syscall.ELOOP, "ENAMETOOLONG": syscall.ENAMETOOLONG,
	} {
		if names[n] != int(e) {
			t.Errorf("%s has the number %d, want %d", n, names[n], int(e))
		}
	}
}

// TestHostRun checks that the applet uses the errors of the system.
func TestHostRun(t *testing.T) {
	var out, errOut strings.Builder
	inv := &applet.Invocation{Args: []string{"errno", "eperm", "2"}, Applet: "errno", Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut}
	res := Errno.Run(context.Background(), inv)
	if got, want := out.String(), "EPERM 1 Operation not permitted\nENOENT 2 No such file or directory\n"; got != want || res.Status != 0 || errOut.String() != "" {
		t.Errorf("output %q, %q, status %d, want %q", got, errOut.String(), res.Status, want)
	}
}

// TestWindowsTable checks the errors of Windows on every system.
func TestWindowsTable(t *testing.T) {
	table := windowsTable()
	for _, e := range table {
		if e.text == "" {
			t.Errorf("%s has no text", e.name)
		}
	}
	if !slices.IsSortedFunc(table, func(a, b entry) int { return a.num - b.num }) {
		t.Error("the numbers are not in order")
	}
	for arg, want := range map[string]entry{
		"etimedout": {"ETIMEDOUT", 138, "Connection timed out"},
		"41":        {"ENOTEMPTY", 41, "Directory not empty"},
		"36":        {"EDEADLK", 36, "Resource deadlock avoided"},
		"strUncate": {"STRUNCATE", 80, "String was truncated"},
	} {
		if e, known, _ := lookUp(table, arg); !known || *e != want {
			t.Errorf("%s gives %v, want %v", arg, e, want)
		}
	}
}

// TestWrongOption checks that a wrong option ends errno with the status 1.
// The reference goes on and gives 0.
func TestWrongOption(t *testing.T) {
	var out, errOut strings.Builder
	inv := &applet.Invocation{Args: []string{"errno", "-z", "2"}, Applet: "errno", Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut}
	res := run(inv, linuxTable)
	if want := "errno: invalid option -- 'z'\nTry 'errno --help' for more information.\n"; res.Status != 1 || out.String() != "" || errOut.String() != want {
		t.Errorf("output %q, %q, status %d, want %q", out.String(), errOut.String(), res.Status, want)
	}
}
