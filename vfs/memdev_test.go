package vfs

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"syscall"
	"testing"
)

// TestMemDevices checks that a Mem gives the memory devices of Linux what
// Linux gives them, and reads any other device as an empty file (W139).
func TestMemDevices(t *testing.T) {
	m := NewMemAs(0, 0, nil)
	for _, d := range []struct {
		name         string
		major, minor uint64
	}{
		{"null", 1, 3}, {"zero", 1, 5}, {"full", 1, 7}, {"random", 1, 8},
		{"urandom", 1, 9}, {"other", 4, 5},
	} {
		if err := m.Mknod(d.name, fs.ModeDevice|fs.ModeCharDevice|0o666, d.major<<8|d.minor); err != nil {
			t.Fatal(err)
		}
	}
	read := func(name string, n int) ([]byte, error) {
		f, err := m.OpenFile(name, O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		buf := make([]byte, n)
		got, err := io.ReadFull(f, buf)
		return buf[:got], err
	}
	write := func(name string) error {
		f, err := m.OpenFile(name, O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		_, err = f.Write([]byte("x"))
		return err
	}
	for _, name := range []string{"null", "other"} {
		if b, err := read(name, 4); len(b) != 0 || err != io.EOF {
			t.Errorf("read of %s = %q, %v, want an empty file", name, b, err)
		}
	}
	for _, name := range []string{"zero", "full"} {
		if b, err := read(name, 1<<16); err != nil || !bytes.Equal(b, make([]byte, 1<<16)) {
			t.Errorf("read of %s = %d bytes, %v, want zero bytes", name, len(b), err)
		}
	}
	for _, name := range []string{"random", "urandom"} {
		a, err := read(name, 32)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := read(name, 32)
		if bytes.Equal(a, b) || bytes.Equal(a, make([]byte, 32)) {
			t.Errorf("reads of %s = %x and %x, want random bytes", name, a, b)
		}
	}
	for _, name := range []string{"null", "zero", "random", "urandom", "other"} {
		if err := write(name); err != nil {
			t.Errorf("write to %s: %v, want it dropped", name, err)
		}
	}
	if err := write("full"); !errors.Is(err, syscall.ENOSPC) {
		t.Errorf("write to full: %v, want ENOSPC", err)
	}
	if b, err := m.ReadFile("null"); len(b) != 0 || err != nil {
		t.Errorf("ReadFile of null = %q, %v, want an empty file", b, err)
	}
}
