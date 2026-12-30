package combine

import (
	"context"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/moreutils/moretest"
)

// TestGolden runs the cases of combine and compares the answers with combine of
// moreutils.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Combine)
}

// TestDirectory checks that combine does not read a directory as an empty
// file, as the reference does.
func TestDirectory(t *testing.T) {
	inv := moretest.Tree(t, applettest.File{Path: "a", Data: "x\n"})
	for _, op := range []string{"and", "not", "or", "xor"} {
		if res, _, errOut := moretest.Run(context.Background(), Combine, inv, "a", op, "tmp"); res != applet.Exit(2) || errOut != "tmp: Is a directory\n" {
			t.Errorf("%s: %v, %q", op, res, errOut)
		}
	}
}
