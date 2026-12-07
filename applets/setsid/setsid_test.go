package setsid

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/cat"
	"github.com/xo/hail/applets/internal/wrap/wraptest"
	"github.com/xo/hail/applets/printf"
	"github.com/xo/hail/applets/truefalse"
)

// runner runs the programs of the cases as a user that is not root.
var runner = wraptest.User{Programs: applettest.Programs{
	"true": truefalse.True, "false": truefalse.False, "printf": printf.Printf, "cat": cat.Cat,
}}

// TestGolden runs the cases of setsid and compares the answers with setsid
// of util-linux.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Setsid, "setsid", runner)
}
