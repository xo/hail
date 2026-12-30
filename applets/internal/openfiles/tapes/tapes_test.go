package tapes

import (
	"io/fs"
	"testing"

	"github.com/xo/hail/applets/internal/openfiles"
	"github.com/xo/hail/vfs"
)

// TestInfoText checks that a description of a file goes through a tape.
func TestInfoText(t *testing.T) {
	tp := Tape{}
	in := &info{name: "x", size: 5, mode: 0o644 | fs.ModeCharDevice | fs.ModeDevice, st: vfs.FileStat{Dev: openfiles.JoinDevice(8, 2), Ino: 7, Nlink: 1, UID: 3, Rdev: openfiles.JoinDevice(1, 3)}}
	s, err := encodeInfo(in, nil)
	tp.Add("k", s, err)
	out, err := tp.info("k", "x")
	if err != nil || out.Mode() != in.mode || out.Size() != 5 || *out.Sys().(*vfs.FileStat) != in.st {
		t.Errorf("got %+v, %v", out, err)
	}
}
