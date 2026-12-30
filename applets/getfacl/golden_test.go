package getfacl

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of getfacl and compares the answers with those of
// the reference.
func TestGolden(t *testing.T) { applettest.Golden(t, Getfacl) }

// TestGoldenSetfacl runs the cases of setfacl and compares the answers with
// those of the reference.
func TestGoldenSetfacl(t *testing.T) { applettest.Golden(t, Setfacl) }
