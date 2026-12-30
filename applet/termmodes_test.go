package applet

import "testing"

// TestModeBits changes flags of one system to those of another and back. A flag
// that has no pair stays as it is.
func TestModeBits(t *testing.T) {
	pairs := []bitPair{{0x1, 0x100}, {0x1800, 0x4}, {0x2, 0x8000_0000}}
	const other = 0x40
	if got := toLinux(0x100|0x4|other, pairs); got != 0x1|0x1800 {
		t.Errorf("toLinux gives %#x", got)
	}
	// 0x800 is only a part of the field 0x1800, so the flag is off.
	if got := fromLinux(0x100|0x4|other, 0x2|0x800, pairs); got != 0x8000_0000|other {
		t.Errorf("fromLinux gives %#x", got)
	}
}
