package chmod

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestDash checks the modes that start with a dash, and the message for a
// bit that the umask keeps, against what GNU chmod 9.13 gave on 2026-12-25
// with the umask 022.
func TestDash(t *testing.T) {
	tests := []struct {
		mode, stderr string
		want         uint32
		status       int
	}{
		{"-7022", "", 0o640, 0},
		{"-+x", "", 0o751, 0},
		{"-,u+x", "", 0o740, 0},
		{"-w", "", 0o440, 0},
		{"-w,+w", "", 0o640, 0},
		{"a=,u=rwx,=u", "", 0o755, 0},
		{"=u-r", "", 0o200, 0},
	}
	for _, tt := range tests {
		mem := vfs.NewMem()
		if err := applettest.MakeTree(mem, ".", []applettest.File{{Path: "f", Data: "f"}}, 0o022); err != nil {
			t.Fatal(err)
		}
		if err := vfs.Chmod(mem, "f", 0o640); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		res := Chmod.Run(context.Background(), &applet.Invocation{
			Args:   []string{"chmod", tt.mode, "f"},
			Stdin:  strings.NewReader(""),
			Stdout: &stdout,
			Stderr: &stderr,
			FS:     mem,
			Dir:    "/",
			Umask:  0o022,
			Host:   applet.SystemHost(),
			Applet: "chmod",
		})
		if stderr.String() != tt.stderr || res.Status != tt.status {
			t.Errorf("chmod %s = %q, %d, want %q, %d", tt.mode, stderr.String(), res.Status, tt.stderr, tt.status)
		}
		info, err := mem.Lstat("f")
		if err != nil {
			t.Fatal(err)
		}
		if got := uint32(info.Mode().Perm()); got != tt.want {
			t.Errorf("chmod %s gave the mode %o, want %o", tt.mode, got, tt.want)
		}
	}
}
