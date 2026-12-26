package applet

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/xo/hail/vfs"
)

// TestFileProcsOpenFile checks that Stat describes an open file that has no
// name any more, and that Getxattr reads the protocol of a socket.
func TestFileProcsOpenFile(t *testing.T) {
	name := filepath.Join(t.TempDir(), "f")
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString("hello"); err != nil {
		t.Fatal(err)
	}
	want, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	p, link := &FileProcs{FS: vfs.OS()}, "fd/"+strconv.Itoa(int(f.Fd()))
	got, err := p.Stat(os.Getpid(), link, true)
	if err != nil || got.Size() != 5 {
		t.Fatalf("Stat gave %v, %v", got, err)
	}
	a, _ := vfs.StatOf(got)
	b, _ := vfs.StatOf(want)
	if a.Ino != b.Ino || a.Dev != b.Dev || a.Nlink != 0 {
		t.Errorf("Stat gave %+v, want the inode of %+v and no links", a, b)
	}
	if got, err := p.Stat(os.Getpid(), link, false); err != nil || got.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("Stat of the link gave %v, %v", got, err)
	}
	if _, err := p.Stat(os.Getpid(), "fd/99999", true); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Stat of a descriptor that is not open gave %v", err)
	}

	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, unix.IPPROTO_TCP)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	v, err := p.Getxattr(os.Getpid(), "fd/"+strconv.Itoa(fd), "system.sockprotoname")
	if err != nil || string(v) != "TCP\x00" {
		t.Errorf("Getxattr gave %q, %v", v, err)
	}
}
