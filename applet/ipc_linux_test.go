//go:build linux && !wasip2

package applet

import (
	"errors"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// TestQueueBytes makes a private message queue, lowers its msg_qbytes with
// IPC_SET, and reads it back through QueueBytes. A host that has no System
// V IPC skips the test.
func TestQueueBytes(t *testing.T) {
	const ipcPrivate, ipcCreat, ipcSet = 0, 0o1000, 1
	r, _, errno := unix.Syscall(unix.SYS_MSGGET, ipcPrivate, ipcCreat|0o600, 0)
	if errno != 0 {
		t.Skipf("msgget: %v", errno)
	}
	id := int(r)
	defer func() { _ = systemIPC{}.Remove(IPCQueue, id) }()
	want, err := systemIPC{}.QueueBytes(id)
	if err != nil {
		t.Fatal(err)
	}
	if want == 0 {
		t.Fatal("msg_qbytes is 0")
	}
	// Read the whole struct, lower msg_qbytes in place, and set it.
	var buf [64]uint64
	if errno := msgStat(id, &buf); errno != 0 {
		t.Fatal(errno)
	}
	b := unsafe.Slice((*byte)(unsafe.Pointer(&buf[0])), len(buf)*8)
	found := false
	for i := 0; i+8 <= len(b); i += int(unsafe.Sizeof(uintptr(0))) {
		var v uint64
		if unsafe.Sizeof(uintptr(0)) == 8 {
			v = *(*uint64)(unsafe.Pointer(&b[i]))
		} else {
			v = uint64(*(*uint32)(unsafe.Pointer(&b[i])))
		}
		if v == want {
			if unsafe.Sizeof(uintptr(0)) == 8 {
				*(*uint64)(unsafe.Pointer(&b[i])) = want - 1
			} else {
				*(*uint32)(unsafe.Pointer(&b[i])) = uint32(want - 1)
			}
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("msg_qbytes %d is not in the struct", want)
	}
	p := uintptr(unsafe.Pointer(&buf[0]))
	_, _, errno = unix.Syscall(unix.SYS_MSGCTL, uintptr(id), ipcSet|ipc64, p)
	if errno == syscall.EINVAL {
		_, _, errno = unix.Syscall(unix.SYS_MSGCTL, uintptr(id), ipcSet, p)
	}
	if errno != 0 {
		t.Fatal(errno)
	}
	got, err := systemIPC{}.QueueBytes(id)
	if err != nil || got != want-1 {
		t.Errorf("got %d, %v, want %d", got, err, want-1)
	}
	if _, err := (systemIPC{}).QueueBytes(-1); !errors.Is(err, syscall.EINVAL) {
		t.Errorf("an id of -1 gave %v, want EINVAL", err)
	}
}
