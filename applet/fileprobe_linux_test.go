//go:build linux && !wasip2

package applet

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"github.com/xo/hail/vfs"
)

// TestFileProbe asks the kernel about the process of the test.
func TestFileProbe(t *testing.T) {
	part, pid := hostFileProbe(), os.Getpid()
	switch info, text, err := part.PIDFD(pid); {
	case errors.Is(err, syscall.ENOSYS), errors.Is(err, syscall.EPERM):
		t.Logf("the kernel gives no pidfd: %v", err)
	case err != nil:
		t.Errorf("PIDFD: %v", err)
	default:
		if st, ok := vfs.StatOf(info); !ok || st.Ino == 0 {
			t.Errorf("PIDFD describes %+v", st)
		}
		if !strings.Contains(string(text), fmt.Sprintf("Pid:\t%d\n", pid)) {
			t.Errorf("PIDFD: the text %q does not name the process %d", text, pid)
		}
	}
	for _, p := range []TaskPart{TaskMemory, TaskFiles, TaskFolders} {
		switch same, err := part.Shares(pid, pid, p); {
		case errors.Is(err, syscall.ENOSYS), errors.Is(err, syscall.EPERM):
			t.Logf("the kernel compares no processes: %v", err)
		case err != nil || !same:
			t.Errorf("Shares(%d): %v, %v", p, same, err)
		}
	}
	want := []byte("words in the memory")
	got := make([]byte, len(want))
	switch n, err := part.ReadMemory(pid, uint64(uintptr(unsafe.Pointer(&want[0]))), got); {
	case errors.Is(err, syscall.ENOSYS), errors.Is(err, syscall.EPERM):
		t.Logf("the kernel shows no memory: %v", err)
	case err != nil || n != len(want) || !bytes.Equal(got, want):
		t.Errorf("ReadMemory: %q, %d, %v", got[:n], n, err)
	}
	if n, err := part.ReadMemory(pid, 0, got); err == nil {
		t.Errorf("ReadMemory at the address 0 gave %d bytes", n)
	}
	if n, err := part.TunNamespace(pid, 0); err == nil {
		t.Errorf("TunNamespace of a file that is no interface gave %d", n)
	}
}
