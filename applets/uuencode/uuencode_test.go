package uuencode

import (
	"context"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of uuencode and compares the answers with
// uuencode of GNU sharutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Uuencode)
}

// TestGoldenDecode runs the cases of uudecode and compares the answers with
// uudecode of GNU sharutils.
func TestGoldenDecode(t *testing.T) {
	applettest.Golden(t, Uudecode)
}

// TestRoundTrip checks that uudecode gives back what uuencode wrote, in
// both forms, for inputs of each length up to three lines.
func TestRoundTrip(t *testing.T) {
	for _, flags := range [][]string{nil, {"-m"}} {
		for n := 0; n <= 3*lineBytes+1; n++ {
			data := make([]byte, n)
			for i := range data {
				data[i] = byte(i*7 + n)
			}
			enc := run(t, Uuencode, string(data), append(append([]string{"uuencode"}, flags...), "x")...)
			dec := run(t, Uudecode, enc, "uudecode", "-o", "-")
			if dec != string(data) {
				t.Fatalf("%q, %d bytes: got %q from\n%s", flags, n, dec, enc)
			}
		}
	}
}

// run runs the applet cmd with the arguments args and the input stdin, and
// returns its output.
func run(t *testing.T, cmd *applet.Command, stdin string, args ...string) string {
	t.Helper()
	var out, errText strings.Builder
	inv := &applet.Invocation{
		Args:   args,
		Stdin:  strings.NewReader(stdin),
		Stdout: &out,
		Stderr: &errText,
		FS:     applettest.System(vfs.NewMem()),
		Dir:    "/",
		Umask:  0o022,
		Applet: cmd.Name,
	}
	res := cmd.Run(context.Background(), inv)
	if res.Status != 0 || errText.Len() > 0 {
		t.Fatalf("%q: status %d: %s", args, res.Status, errText.String())
	}
	return out.String()
}
