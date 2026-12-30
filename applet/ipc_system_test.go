//go:build !js && !wasip1 && !wasip2

package applet

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"runtime"
	"strconv"
	"syscall"
	"testing"
)

// ipcRow returns the line of the object id in the file name of /proc, by the
// names of the columns, and nil when it is not there.
func ipcRow(t *testing.T, name, column string, id int) map[string]string {
	t.Helper()
	b, err := SystemHost().Procs.ReadFile(0, name)
	if err != nil {
		t.Fatal(err)
	}
	head, rest, _ := bytes.Cut(b, []byte("\n"))
	names := bytes.Fields(head)
	for line := range bytes.Lines(rest) {
		row := make(map[string]string)
		for i, f := range bytes.Fields(line) {
			row[string(names[i])] = string(f)
		}
		if row[column] == strconv.Itoa(id) {
			return row
		}
	}
	return nil
}

// TestSystemIPC makes an object of each kind on the system itself, finds it in
// the list, and removes it, also when the test fails.
func TestSystemIPC(t *testing.T) {
	ipc := SystemHost().IPC
	mk, ok := ipc.(ObjectMaker)
	switch runtime.GOOS {
	case "linux", "darwin", "freebsd", "netbsd", "openbsd":
		if !ok {
			t.Fatal("the system has System V IPC, but no ObjectMaker")
		}
	default:
		if _, err := SystemHost().Procs.ReadFile(0, "sysvipc/msg"); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("the list of queues gave %v, want an error of a system without them", err)
		}
		return
	}
	for _, tt := range []struct {
		kind         IPCKind
		file, column string
		size         uint64
		sizeColumn   string
	}{
		{IPCQueue, "sysvipc/msg", "msqid", 0, "cbytes"},
		{IPCSemaphores, "sysvipc/sem", "semid", 2, "nsems"},
		{IPCShared, "sysvipc/shm", "shmid", 8192, "size"},
	} {
		key := int32(rand.Uint32() | 1)
		id, err := mk.Make(tt.kind, key, tt.size, 0o640)
		if errors.Is(err, syscall.ENOSYS) || errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EPERM) {
			// A jail or a kernel without the kind, or a full table.
			t.Logf("%s: %v", tt.file, err)
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tt.file, err)
			continue
		}
		t.Cleanup(func() { _ = ipc.Remove(tt.kind, id) })
		row := ipcRow(t, tt.file, tt.column, id)
		if row == nil {
			t.Errorf("%s: the object %d is not in the list", tt.file, id)
			continue
		}
		t.Logf("%s: %v", tt.file, row)
		uid := strconv.Itoa(syscall.Geteuid())
		if row["key"] != strconv.Itoa(int(key)) || row["perms"] != "640" || row["uid"] != uid || row["cuid"] != uid ||
			row[tt.sizeColumn] != strconv.FormatUint(tt.size, 10) || row["ctime"] == "0" {
			t.Errorf("%s: got %v for the key %d and the user %s", tt.file, row, key, uid)
		}
		if _, err := mk.Make(tt.kind, key, tt.size, 0o640); !errors.Is(err, syscall.EEXIST) {
			t.Errorf("%s: a second object with the key gave %v", tt.file, err)
		}
		if tt.kind == IPCSemaphores {
			s, err := ipc.Semaphore(id, 1)
			if err != nil || s != (Semaphore{}) {
				t.Errorf("got the semaphore %+v, %v", s, err)
			}
			if _, err := ipc.Semaphore(id, 2); err == nil {
				t.Error("the semaphore 2 of a set of two gave no error")
			}
		}
		if err := ipc.Remove(tt.kind, id); err != nil {
			t.Errorf("%s: %v", tt.file, err)
		}
		if row := ipcRow(t, tt.file, tt.column, id); row != nil {
			t.Errorf("%s: the object is still in the list: %v", tt.file, row)
		}
	}
	for name := range ipcFiles {
		b, err := SystemHost().Procs.ReadFile(0, name)
		if err != nil || len(bytes.Fields(b)) == 0 {
			t.Errorf("%s: got %q, %v", name, b, err)
		}
		if name == "sys/kernel/sem" {
			t.Logf("%s: %s", name, b)
		}
	}
}

// TestSystemPosixIPC makes a message queue of POSIX on Linux and removes it.
func TestSystemPosixIPC(t *testing.T) {
	ipc := SystemHost().IPC
	p, ok := ipc.(PosixIPC)
	if ok != (runtime.GOOS == "linux") {
		t.Fatalf("got a PosixIPC: %v", ok)
	}
	if !ok {
		return
	}
	name := "/hail-test-" + strconv.FormatUint(rand.Uint64(), 36)
	if err := p.MakeQueue(name, 0o600); err != nil {
		t.Skipf("no queue: %v", err)
	}
	t.Cleanup(func() { _ = ipc.UnlinkQueue(name) })
	if n, err := p.QueueMessages(name); n != 0 || err != nil {
		t.Errorf("got %d messages, %v", n, err)
	}
	if err := p.MakeQueue(name, 0o600); err != nil {
		t.Errorf("the queue that is there: %v", err)
	}
	if err := ipc.UnlinkQueue(name); err != nil {
		t.Error(err)
	}
	if _, err := p.QueueMessages(name); err == nil {
		t.Error("a queue that is gone gave no error")
	}
}
