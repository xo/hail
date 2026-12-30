package ipc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"strings"
	"syscall"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestIpcmkGolden runs the cases of ipcmk that make no object, and compares
// the answers with util-linux.
func TestIpcmkGolden(t *testing.T) { applettest.Golden(t, Ipcmk) }

// makerIPC is a part IPC that makes objects. The first taken keys belong to
// other objects.
type makerIPC struct {
	fakeIPC
	taken int
	made  []string
	keys  map[int32]bool
}

func (f *makerIPC) Make(kind applet.IPCKind, key int32, size uint64, mode uint32) (int, error) {
	if f.keys == nil {
		f.keys = make(map[int32]bool)
	}
	if key == 0 || f.keys[key] {
		return 0, errors.New("the key is not new")
	}
	f.keys[key] = true
	if f.taken > 0 {
		f.taken--
		return 0, syscall.EEXIST
	}
	f.made = append(f.made, fmt.Sprintf("%d %d %o", kind, size, mode))
	return 40 + len(f.made), nil
}

func (f *makerIPC) MakeQueue(name string, mode uint32) error {
	f.made = append(f.made, fmt.Sprintf("%s %o", name, mode))
	return nil
}

func (*makerIPC) QueueMessages(string) (int64, error) { return 0, nil }

// TestIpcmkMakes makes objects on a host in memory.
func TestIpcmkMakes(t *testing.T) {
	mem, host := memHost(t, map[string]string{"dev/shm/old": "text", "dev/shm/sem.old": "text"})
	ipc := &makerIPC{taken: 3}
	host.IPC = ipc
	tests := []struct {
		args         []string
		stdout, made string
	}{
		{[]string{"-M", "4K", "-Q", "-S", "3", "-p", "600"}, "Shared memory id: 41\nMessage queue id: 42\nSemaphore id: 43\n", "2 4096 600|0 0 600|1 3 600"},
		{[]string{"-m", "10", "-q", "-s", "-n", "/new", "-p", "640"}, "POSIX shared memory name: /new\nPOSIX message queue name: /new\nPOSIX semaphore name: /new\n", "/new 640"},
		{[]string{"-m", "10", "-s", "-n", "old"}, "POSIX shared memory name: old\nPOSIX semaphore name: old\n", ""},
		{[]string{"-s", "-n", "a\x1b[1m"}, "POSIX semaphore name: a\\033[1m\n", ""},
	}
	for _, tt := range tests {
		ipc.made = nil
		out, errs, st := run(Ipcmk, mem, host, tt.args...)
		if out != tt.stdout || errs != "" || st != 0 {
			t.Errorf("%q: got %q, %q, %d, want %q", tt.args, out, errs, st, tt.stdout)
		}
		if got := strings.Join(ipc.made, "|"); got != tt.made {
			t.Errorf("%q: got the objects %q, want %q", tt.args, got, tt.made)
		}
	}
	for name, want := range map[string]string{
		"dev/shm/new": "\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00", "dev/shm/old": "text\x00\x00\x00\x00\x00\x00",
		"dev/shm/sem.old": "text",
	} {
		b, err := fs.ReadFile(mem, name)
		if err != nil || string(b) != want {
			t.Errorf("%s: got %q, %v, want %q", name, b, err, want)
		}
	}
	entries, err := fs.ReadDir(mem, "dev/shm")
	if err != nil || len(entries) != 5 {
		t.Errorf("got %v, %v, want five files", entries, err)
	}
	if st, err := fs.Stat(mem, "dev/shm/sem.new"); err != nil || st.Mode().Perm() != 0o640 || st.Size() == 0 {
		t.Errorf("got the semaphore %v, %v", st, err)
	}
}

// TestIpcmkTries checks that ipcmk ends when every key has an object.
func TestIpcmkTries(t *testing.T) {
	mem, host := memHost(t, nil)
	ipc := &makerIPC{taken: math.MaxInt}
	host.IPC = ipc
	out, errs, st := run(Ipcmk, mem, host, "-Q")
	if out != "" || errs != "ipcmk: create message queue failed: File exists\n" || st != 1 {
		t.Errorf("got %q, %q, %d", out, errs, st)
	}
}

// TestSemaphoreText checks the file of a semaphore of each size of int.
func TestSemaphoreText(t *testing.T) {
	for bits, want := range map[int][3]int{64: {32, 8, 128}, 32: {16, 4, 128}} {
		b := semaphoreText(bits)
		if len(b) != want[0] || binary.NativeEndian.Uint32(b[want[1]:]) != uint32(want[2]) {
			t.Errorf("%d bits: got % x", bits, b)
		}
	}
}

// noIPC is the host of a system without the objects.
type noIPC struct{ applet.Procs }

func (noIPC) ReadFile(int, string) ([]byte, error) { return nil, errors.ErrUnsupported }

// refusingIPC is the part IPC of such a system.
type refusingIPC struct{ fakeIPC }

func (refusingIPC) Make(applet.IPCKind, int32, uint64, uint32) (int, error) {
	return 0, errors.ErrUnsupported
}

// TestNoObjects checks that each applet says that a system has no objects,
// and does not write an empty list.
func TestNoObjects(t *testing.T) {
	mem := vfs.NewMem()
	for _, ipc := range []applet.IPC{&fakeIPC{}, &refusingIPC{}} {
		host := applet.Host{Procs: noIPC{}, IPC: ipc}
		for _, tt := range []struct {
			cmd  *applet.Command
			args []string
		}{
			{Ipcs, nil}, {Ipcs, []string{"-l"}}, {Ipcs, []string{"-q", "-i", "1"}},
			{Lsipc, nil}, {Lsipc, []string{"-m"}}, {Lsipc, []string{"-q", "-J"}}, {Lsipc, []string{"-s", "-i", "1"}},
			{Lsipc, []string{"-M"}}, {Lsipc, []string{"-Q"}}, {Lsipc, []string{"-S", "-N", "x"}}, {Lsipc, []string{"-Q", "-g"}},
			{Ipcmk, []string{"-M", "1"}}, {Ipcmk, []string{"-Q"}}, {Ipcmk, []string{"-S", "1"}},
			{Ipcmk, []string{"-m", "1", "-n", "x"}}, {Ipcmk, []string{"-q", "-n", "/x"}}, {Ipcmk, []string{"-s", "-n", "x"}},
		} {
			out, errs, st := run(tt.cmd, mem, host, tt.args...)
			if out != "" || st != 1 || !strings.Contains(errs, "has no") {
				t.Errorf("%s %q: got %q, %q, %d", tt.cmd.Name, tt.args, out, errs, st)
			}
		}
	}
}
