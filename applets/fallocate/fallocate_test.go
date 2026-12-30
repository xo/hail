package fallocate

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of fallocate and compares the answers with
// fallocate of util-linux.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Fallocate)
}

func TestHuman(t *testing.T) {
	tests := []struct {
		n    uint64
		want string
	}{
		{0, "0 B"},
		{15, "15 B"},
		{1023, "1023 B"},
		{1024, "1 KiB"},
		{1536, "1.5 KiB"},
		{1100, "1.1 KiB"},
		{1048575, "1024 KiB"},
		{3 << 30, "3 GiB"},
	}
	for _, test := range tests {
		if got := Human(test.n); got != test.want {
			t.Errorf("Human(%d) = %q, want %q", test.n, got, test.want)
		}
	}
}

// TestNumeric checks a length and the message in a locale with a comma as the
// decimal sign.
func TestNumeric(t *testing.T) {
	for length, want := range map[string]string{
		"1,5K": "f: 1,5 KiB (1536 bytes) allocated.\n",
		"1.5K": "fallocate: invalid length\n",
	} {
		mem := vfs.NewMem()
		applettest.CommaLocale(t, mem)
		var out bytes.Buffer
		inv := &applet.Invocation{
			Args: []string{"fallocate", "-v", "-x", "-l", length, "f"}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
			FS: mem, Dir: "/", Env: applettest.NumericEnv(mem), Host: applet.SystemHost(),
		}
		st := Fallocate.Run(context.Background(), inv).Status
		if out.String() != want || (st == 0) != (length == "1,5K") {
			t.Errorf("-l %s: got %q, %d, want %q", length, out.String(), st, want)
		}
	}
}
