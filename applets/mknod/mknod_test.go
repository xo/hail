package mknod

import (
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestMknod runs the cases of mknod and compares the answers with GNU
// mknod.
func TestMknod(t *testing.T) {
	applettest.Golden(t, Mknod)
}

// TestMkfifo runs the cases of mkfifo and compares the answers with GNU
// mkfifo.
func TestMkfifo(t *testing.T) {
	applettest.Golden(t, Mkfifo)
}

// TestMakedev checks device numbers against makedev(3) of glibc.
func TestMakedev(t *testing.T) {
	for _, tt := range []struct{ major, minor, want uint64 }{
		{1, 3, 0x103},
		{8, 0, 0x800},
		{0xfff, 0xfffff, 0xffffffff},
		{0x1000, 0x100, 0x100000100000},
	} {
		if got := Makedev(tt.major, tt.minor); got != tt.want {
			t.Errorf("Makedev(%#x, %#x) = %#x, want %#x", tt.major, tt.minor, got, tt.want)
		}
	}
}
