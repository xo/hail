package nm

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestTerminalNames checks that a name of a symbol sends no control character
// to a terminal, and that a pipe gets the name as it is.
func TestTerminalNames(t *testing.T) {
	c, err := applettest.ReadCases(filepath.Join("..", ".."), "nm")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range c.Cases {
		if k.Name != "a name with control characters" {
			continue
		}
		for _, args := range [][]string{{"nm", "esc.o"}, {"nm", "-A", "esc.o"}, {"nm", "-P", "esc.o"}, {"nm", "-f", "sysv", "esc.o"}, {"nm", "-j", "esc.o"}} {
			k.Args, k.Terminal = args, nil
			got, err := applettest.Run(Nm, &k)
			if err != nil || !strings.Contains(got.Stdout, "e\x1b[1mn") {
				t.Errorf("%q to a pipe = %+v, %v", args, got, err)
			}
			k.Terminal = &applettest.Terminal{Stdout: true}
			got, err = applettest.Run(Nm, &k)
			if err != nil || strings.Contains(got.Stdout, "\x1b") || !strings.Contains(got.Stdout, `e\033[1mn`) {
				t.Errorf("%q to a terminal = %+v, %v", args, got, err)
			}
		}
		return
	}
	t.Fatal("no case with control characters")
}
