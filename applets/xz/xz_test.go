package xz

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of xzcat, lzcat, unxz and unlzma, and compares
// the answers with xz of XZ Utils 5.8.4.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Xzcat)
	applettest.Golden(t, Unxz)
}

// TestUnsupported checks the messages of what the applets do not do.
func TestUnsupported(t *testing.T) {
	for _, test := range []struct {
		args []string
		err  string
	}{
		{[]string{"xzcat", "-z"}, "xzcat: Compression support was disabled at build time\n"},
		{[]string{"unxz", "--format=raw", "a"}, "unxz: Decompression of the raw format is not supported by this applet\n"},
		{[]string{"xzcat", "-l", "a"}, "xzcat: --list is not supported by this applet\n"},
		{[]string{"xzcat", "--info-memory"}, "xzcat: --info-memory is not supported by this applet\n"},
		{[]string{"xzcat", "--filters-help"}, "xzcat: --filters-help is not supported by this applet\n"},
		{[]string{"xzcat", "-qq", "-z"}, ""},
	} {
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args: test.args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut,
			FS: vfs.NewMem(), Dir: "/", Env: applet.Environ{"LC_ALL=C"},
		}
		res := Xzcat.Run(context.Background(), inv)
		if out.String() != "" || errOut.String() != test.err || res.Status != 1 {
			t.Errorf("%q: got %q, %q, %d; want \"\", %q, 1", test.args, out.String(), errOut.String(), res.Status, test.err)
		}
	}
}

// TestHelp checks that -h and -H write the help, and -V the version.
func TestHelp(t *testing.T) {
	for _, args := range [][]string{{"xzcat", "-h"}, {"xzcat", "-H"}, {"xzcat", "--long-help"}, {"xzcat", "-V"}} {
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args: args, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &errOut,
			FS: vfs.NewMem(), Dir: "/", Env: applet.Environ{"LC_ALL=C"}, Applet: "xzcat", Direct: true,
		}
		res := Xzcat.Run(context.Background(), inv)
		want := "xzcat decompress .xz, .lzma and .lz files\n\nUsage:\n  xzcat [OPTION]... [FILE]...\n"
		if args[1] == "-V" {
			want = "xz (XZ Utils) 5.8.4\n"
		}
		if !strings.HasPrefix(out.String(), want) || errOut.String() != "" || res.Status != 0 {
			t.Errorf("%q: got %q, %q, %d", args, out.String(), errOut.String(), res.Status)
		}
	}
}
