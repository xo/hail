package find

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/echo"
	"github.com/xo/hail/applets/truefalse"
)

// programs are the programs that the cases of find run.
var programs = applettest.Programs{"true": truefalse.True, "false": truefalse.False, "echo": echo.Echo}

// TestGolden runs the cases of find and compares the answers with GNU find.
func TestGolden(t *testing.T) {
	applettest.GoldenRunner(t, Find, "find", programs)
}
