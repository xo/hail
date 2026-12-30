package vfs

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestExtents(t *testing.T) {
	answer := func(list ...extent) []byte {
		buf := make([]byte, fiemapHeader+4*fiemapExtent)
		binary.NativeEndian.PutUint32(buf[20:], uint32(len(list)))
		for i, e := range list {
			if i == 4 {
				break
			}
			b := buf[fiemapHeader+i*fiemapExtent:]
			binary.NativeEndian.PutUint64(b, e.logical)
			binary.NativeEndian.PutUint64(b[8:], e.physical)
			binary.NativeEndian.PutUint64(b[16:], e.length)
			binary.NativeEndian.PutUint32(b[40:], e.flags)
		}
		return buf
	}
	one, two := extent{0, 1 << 20, 4096, 0}, extent{4096, 1 << 30, 4096, extentLast}
	moved, inline := extent{4096, 1 << 31, 4096, extentLast}, extent{0, 0, 100, extentLast | 0x200}
	tests := []struct {
		name       string
		a, b       []byte
		same, last bool
	}{
		{"same", answer(one, two), answer(one, two), true, true},
		{"more to come", answer(one), answer(one), true, false},
		{"other blocks", answer(one, two), answer(one, moved), false, false},
		{"other length", answer(one, two), answer(one), false, false},
		{"inline", answer(inline), answer(inline), false, false},
		{"empty", answer(), answer(), false, false},
		{"short", nil, make([]byte, 20), false, false},
		// The count of the answer is more than the memory holds.
		{"count", answer(one, two, one, two, one, two), answer(one, two, one, two), true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			same, last := sameExtents(parseExtents(tt.a), parseExtents(tt.b))
			if same != tt.same || last != tt.last {
				t.Errorf("got %v, %v, want %v, %v", same, last, tt.same, tt.last)
			}
		})
	}
}

// TestDedupe shares the blocks of two files of the system, on a file system
// that can do it.
func TestDedupe(t *testing.T) {
	dir := t.TempDir()
	open := func(name string, data []byte) *os.File {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.OpenFile(p, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
	data := bytes.Repeat([]byte("0123456789abcdef"), 1<<14)
	other := bytes.Clone(data)
	other[100] = 'x'
	a, b, c := open("a", data), open("b", data), open("c", other)
	same, err := Dedupe(b, a, int64(len(data)))
	switch {
	case errors.Is(err, errors.ErrUnsupported), errors.Is(err, syscall.ENOTTY), errors.Is(err, syscall.EINVAL):
		t.Skipf("the file system cannot share blocks: %v", err)
	case err != nil || !same:
		t.Fatalf("Dedupe: %v, %v", same, err)
	}
	if shared, err := SharesBlocks(a, b); err != nil || !shared {
		t.Errorf("SharesBlocks after Dedupe: %v, %v", shared, err)
	}
	if same, err := Dedupe(c, a, int64(len(data))); err != nil || same {
		t.Errorf("Dedupe of other data: %v, %v", same, err)
	}
	if shared, err := SharesBlocks(a, c); err != nil || shared {
		t.Errorf("SharesBlocks of other data: %v, %v", shared, err)
	}
	if got, err := os.ReadFile(c.Name()); err != nil || !bytes.Equal(got, other) {
		t.Errorf("Dedupe changed a file with other data: %v", err)
	}
}
