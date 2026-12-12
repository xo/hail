package applet

import (
	"encoding/binary"
	"errors"
	"testing"

	"github.com/xo/hail/vfs"
)

// TestNamedSystem checks that a NamedSystem gives the fields that it holds,
// and finds the identifier of its host in /etc/hostid or /etc/hosts, as
// gethostid of glibc finds it (W140).
func TestNamedSystem(t *testing.T) {
	m := vfs.NewMem()
	if err := m.Mkdir("etc", 0o755); err != nil {
		t.Fatal(err)
	}
	s := &NamedSystem{FS: m, Info: Uname{Sysname: "Linux", Nodename: "page"}}
	if u, err := s.Uname(); err != nil || u != s.Info {
		t.Errorf("Uname = %+v, %v, want %+v", u, err, s.Info)
	}
	if usable, installed, err := s.NumCPU(); err != nil || usable < 1 || usable != installed {
		t.Errorf("NumCPU = %d, %d, %v, want one count of at least 1", usable, installed, err)
	}
	if _, err := s.HostID(); !errors.Is(err, ErrNotFound) {
		t.Errorf("HostID with no files: %v, want ErrNotFound", err)
	}
	write := func(name, data string) {
		f, err := m.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	write("etc/hosts", "127.0.0.1 localhost\n127.0.1.1 page\n")
	if id, err := s.HostID(); err != nil || id != 0x007f0101 {
		t.Errorf("HostID from /etc/hosts = %08x, %v, want 007f0101", id, err)
	}
	write("etc/hostid", "\x01\x02\x03\x04")
	want := binary.NativeEndian.Uint32([]byte{1, 2, 3, 4})
	if id, err := s.HostID(); err != nil || id != want {
		t.Errorf("HostID from /etc/hostid = %08x, %v, want %08x", id, err, want)
	}
}
