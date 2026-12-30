//go:build !js && !wasip1 && !wasip2 && !windows

package applet

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"github.com/xo/hail/vfs"
)

// TestSystemFileLocks locks a file and finds the lock in the list of the
// system. The lock ends with the file, also when the test fails.
func TestSystemFileLocks(t *testing.T) {
	src, ok := SystemHost().Procs.(FileLocker)
	if !ok {
		if runtime.GOOS != "linux" {
			t.Error("the part Procs is no FileLocker")
		}
		return
	}
	_, err := src.FileLocks()
	if errors.Is(err, errors.ErrUnsupported) {
		if runtime.GOOS == "freebsd" {
			t.Skip("FreeBSD before 13.2 has no kern.lockf")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "locked"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.FcntlFlock(f.Fd(), syscall.F_SETLK, &syscall.Flock_t{Type: syscall.F_WRLCK, Start: 3, Len: 4}); err != nil {
		t.Fatal(err)
	}
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	id, _, _ := vfs.FileID(info)
	locks, err := src.FileLocks()
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range locks {
		if l.PID == os.Getpid() && l.Inode == id[1] {
			t.Logf("got %+v", l)
			if l.Type != "POSIX" || l.Mode != "WRITE" || l.Start != 3 || l.End != 6 {
				t.Errorf("got %+v", l)
			}
			return
		}
	}
	t.Errorf("the lock is not in the list %+v", locks)
}
