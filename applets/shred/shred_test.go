package shred

import (
	"bytes"
	"context"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of shred and compares the answers with GNU
// shred.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Shred)
}

// TestPasses writes passes over a file and checks the size and the last
// pass.
func TestPasses(t *testing.T) {
	tests := []struct {
		args []string
		size int64
		// zero is true when the file holds only zeros at the end.
		zero bool
		mode uint32
	}{
		{args: []string{"shred", "f"}, size: 4096},
		{args: []string{"shred", "-x", "f"}, size: 5},
		{args: []string{"shred", "-n", "25", "-z", "f"}, size: 4096, zero: true},
		{args: []string{"shred", "-s", "1K", "-z", "f"}, size: 1024},
		{args: []string{"shred", "-f", "-n", "1", "f"}, size: 4096, mode: 0o444},
	}
	for _, test := range tests {
		mem := vfs.NewMemAs(1000, 1000, nil)
		if err := mem.Mkdir("w", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := mem.Chown("w", 1000, 1000); err != nil {
			t.Fatal(err)
		}
		if err := applettest.MakeTree(mem, "w", []applettest.File{{Path: "f", Data: "hello"}}, 0o022); err != nil {
			t.Fatal(err)
		}
		if test.mode != 0 {
			if err := mem.Chmod("w/f", 0o444); err != nil {
				t.Fatal(err)
			}
		}
		var stderr bytes.Buffer
		inv := &applet.Invocation{
			Args:   test.args,
			Stdout: &bytes.Buffer{},
			Stderr: &stderr,
			FS:     mem,
			Dir:    "/w",
			Env:    applet.Environ(nil),
			Applet: "shred",
		}
		if res := Shred.Run(context.Background(), inv); res.Status != 0 {
			t.Errorf("%q: status %d: %s", test.args, res.Status, stderr.String())
			continue
		}
		if test.mode != 0 {
			info, _ := mem.Stat("w/f")
			if info.Mode().Perm() != 0o200 {
				t.Errorf("%q: mode %v, want 0200", test.args, info.Mode())
			}
			_ = mem.Chmod("w/f", 0o644)
		}
		data, err := mem.ReadFile("w/f")
		if err != nil {
			t.Fatal(err)
		}
		if int64(len(data)) != test.size {
			t.Errorf("%q: size %d, want %d", test.args, len(data), test.size)
		}
		if test.zero && !bytes.Equal(data, make([]byte, len(data))) {
			t.Errorf("%q: the file holds more than zeros", test.args)
		}
		if bytes.HasPrefix(data, []byte("hello")) {
			t.Errorf("%q: the data stays", test.args)
		}
	}
}

func TestPlan(t *testing.T) {
	s := &shredder{passes: 25, zero: true}
	list := s.plan()
	if len(list) != 26 || list[0] != random || list[24] != random || list[10] != random || list[25] != 0 {
		t.Errorf("plan %x", list)
	}
}
