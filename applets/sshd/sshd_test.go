package sshd

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of sshd and compares the answers with OpenSSH.
func TestGolden(t *testing.T) {
	applettest.Golden(t, inHome("/home/me"))
}
