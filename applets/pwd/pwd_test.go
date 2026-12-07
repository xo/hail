package pwd

import (
	"bytes"
	"context"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of pwd and compares the answers with GNU pwd.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Pwd)
}

// TestLink checks pwd in a directory reached through a symbolic link.
func TestLink(t *testing.T) {
	mem := vfs.NewMem()
	for _, d := range []string{"w", "w/real"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := vfs.Symlink(mem, "real", "w/lnk"); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args []string
		env  []string
		want string
	}{
		{[]string{"pwd"}, []string{"PWD=/w/lnk"}, "/w/real\n"},
		{[]string{"pwd", "-L"}, []string{"PWD=/w/lnk"}, "/w/lnk\n"},
		{[]string{"pwd", "-L"}, []string{"PWD=/w/lnk/."}, "/w/real\n"},
		{[]string{"pwd", "-L"}, []string{"PWD=/w/lnk/../lnk"}, "/w/real\n"},
		{[]string{"pwd"}, []string{"PWD=/w/lnk", "POSIXLY_CORRECT=1"}, "/w/lnk\n"},
		{[]string{"pwd", "-L"}, []string{"PWD=/w"}, "/w/real\n"},
	} {
		var out bytes.Buffer
		inv := &applet.Invocation{Args: tt.args, Stdout: &out, Stderr: &out, Stdin: strings.NewReader(""),
			FS: mem, Dir: "/w/lnk", Env: tt.env, Applet: "pwd"}
		if res := Pwd.Run(context.Background(), inv); res.Status != 0 || out.String() != tt.want {
			t.Errorf("%v %v: %d %q, want %q", tt.env, tt.args, res.Status, out.String(), tt.want)
		}
	}
}
