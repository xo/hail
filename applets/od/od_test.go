package od

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of od and compares the answers with GNU od.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Od)
}

// TestLimit checks that od -N reads no byte after its limit, so that the next
// program gets them, as with GNU od 9.13.
func TestLimit(t *testing.T) {
	in := strings.NewReader("abcdefg\n")
	var stdout bytes.Buffer
	res := Od.Run(context.Background(), &applet.Invocation{
		Args:   []string{"od", "-An", "-c", "-j1", "-N2"},
		Stdin:  in,
		Stdout: &stdout,
		Stderr: &stdout,
		FS:     vfs.NewMem(),
		Dir:    "/",
		Applet: "od",
	})
	if want := "   b   c\n"; stdout.String() != want || res.Status != 0 {
		t.Errorf("od = %q, %d, want %q", stdout.String(), res.Status, want)
	}
	if rest, err := io.ReadAll(in); err != nil || string(rest) != "defg\n" {
		t.Errorf("rest = %q, %v", rest, err)
	}
}
