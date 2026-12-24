package cygpath

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// TestConvert converts paths with the rules of D36.
func TestConvert(t *testing.T) {
	rules := vfs.MSYS{Root: `C:\hail`, Mounts: []vfs.Mount{{Path: "/tmp", Native: `C:\Users\me\Temp`}}}
	for _, tt := range []struct{ in, unix, windows, mixed string }{
		{"/c/Users/me", "/c/Users/me", `C:\Users\me`, "C:/Users/me"},
		{`C:\Users\me`, "/c/Users/me", `C:\Users\me`, "C:/Users/me"},
		{"C:/Users/me", "/c/Users/me", `C:\Users\me`, "C:/Users/me"},
		{"/c", "/c", `C:\`, "C:/"},
		{`C:\`, "/c", `C:\`, "C:/"},
		{"/tmp/x", "/tmp/x", `C:\Users\me\Temp\x`, "C:/Users/me/Temp/x"},
		{`C:\Users\me\Temp\x`, "/tmp/x", `C:\Users\me\Temp\x`, "C:/Users/me/Temp/x"},
		{"/etc/x", "/etc/x", `C:\hail\etc\x`, "C:/hail/etc/x"},
		{"//server/share/x", "//server/share/x", `\\server\share\x`, "//server/share/x"},
		{`\\server\share\x`, "//server/share/x", `\\server\share\x`, "//server/share/x"},
		{"a/b c", "a/b c", `a\b c`, "a/b c"},
		{`a\b`, "a/b", `a\b`, "a/b"},
		{".", ".", ".", "."},
	} {
		for to, want := range map[form]string{formShell: tt.unix, formWindows: tt.windows, formMixed: tt.mixed} {
			if got := convert(rules, to, tt.in); got != want {
				t.Errorf("convert(%q) to %d = %q, want %q", tt.in, to, got, want)
			}
		}
	}
}

// TestRun runs the applet with its flags.
func TestRun(t *testing.T) {
	for _, tt := range []struct {
		args, out, err string
		status         int
	}{
		{`C:\a D:/b`, "/c/a\n/d/b\n", "", 0},
		{"-u C:/a", "/c/a\n", "", 0},
		{"-w /c/a /d/b", "C:\\a\nD:\\b\n", "", 0},
		{"--mixed /c/a", "C:/a\n", "", 0},
		{"-w -- -x/y", "-x\\y\n", "", 0},
		{"", "", "cygpath: missing operand\nTry 'cygpath --help' for more information.\n", 1},
	} {
		var stdout, stderr bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"cygpath"}, strings.Fields(tt.args)...), Stdin: strings.NewReader(""),
			Stdout: &stdout, Stderr: &stderr, Applet: "cygpath",
		}
		st := Cygpath.Run(context.Background(), inv).Status
		if st != tt.status || stdout.String() != tt.out || stderr.String() != tt.err {
			t.Errorf("%s: got %d %q %q, want %d %q %q", tt.args, st, stdout.String(), stderr.String(), tt.status, tt.out, tt.err)
		}
	}
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{Args: []string{"cygpath", "", "C:/a"}, Stdout: &stdout, Stderr: &stderr, Applet: "cygpath"}
	if st := Cygpath.Run(context.Background(), inv).Status; st != 1 || stdout.String() != "/c/a\n" || stderr.String() != "cygpath: cannot convert an empty path\n" {
		t.Errorf("an empty path: got %d %q %q", st, stdout.String(), stderr.String())
	}
}
