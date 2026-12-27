package applet

import (
	"encoding/hex"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/vfs"
)

// fakeSource is a procSource with fixed answers.
type fakeSource struct {
	procs []procInfo
	calls int
	err   error
}

func (f *fakeSource) list() ([]procInfo, error) { return f.procs, f.err }

func (f *fakeSource) one(pid int) (procInfo, error) {
	f.calls++
	for _, p := range f.procs {
		if p.pid == pid {
			return p, nil
		}
	}
	return procInfo{}, syscall.ESRCH
}

func (f *fakeSource) args(pid int) ([]string, error)    { return []string{"sh", "", "-c"}, nil }
func (f *fakeSource) environ(pid int) ([]string, error) { return nil, syscall.EPERM }
func (f *fakeSource) link(pid int, name string) (string, error) {
	if _, err := f.one(pid); err != nil {
		return "", err
	}
	return "/" + name, nil
}

func (f *fakeSource) files(pid int) ([]procFile, error) {
	f.calls++
	return []procFile{{0, "/dev/null", true, false}, {7, "/tmp/x", true, true}, {8, "/tmp/y", false, true}}, nil
}

func (f *fakeSource) maps(pid int) ([]procMap, error) {
	return []procMap{
		{start: 0x1000, end: 0x3000, offset: 0x2000, perms: "r-xp", inode: 7, path: "/bin/sh", rss: 4096, dirty: 1024},
		{start: 0x5000, end: 0x6000, perms: "rw-p"},
	}, nil
}

func (f *fakeSource) boot() (time.Time, error)  { return time.Unix(1000, 0), nil }
func (f *fakeSource) mounts() ([]string, error) { return []string{"/", "/a b"}, nil }
func (f *fakeSource) ttyName(tty uint64) (string, bool) {
	return "cons0", tty == 99
}

func (f *fakeSource) system() (procSystem, error) {
	return procSystem{
		now: time.Unix(1090, 5e8), boot: time.Unix(1000, 0), load: [3]float64{1.5, 0.25, 0}, lastPID: 50, pidMax: 99999,
		cpus: []cpuTimes{{1, 2, 3, 400, 5}, {10, 20, 30, 4000, 50}},
		mem: memSizes{total: 1 << 30, free: 1 << 20, available: 2 << 20, buffers: 3 << 20, cached: 4 << 20, active: 5 << 20,
			inactive: 6 << 20, swapTotal: 7 << 20, swapFree: 8 << 20},
		interrupts: 1, switches: 2, forks: 3, faults: 4, majorFaults: 5, pageIn: 6 << 10, pageOut: 7 << 10, swapIn: 8 << 12, swapOut: 9 << 12,
	}, nil
}

// fakeProcs returns a hostProcs over three processes, and the source.
func fakeProcs() (*hostProcs, *fakeSource) {
	src := &fakeSource{procs: []procInfo{
		{pid: 0, comm: "kernel"},
		{
			pid: 50, ppid: 1, pgrp: 40, session: 42, tty: 0x500, tpgid: 41, uids: [3]int{1000, 1001, 1002}, gids: [3]int{100, 101, 102},
			groups: []int{5, 6}, state: 'D', comm: "a (b) c", forked: true, super: true, minflt: 11, majflt: 12,
			utime: 1020 * time.Millisecond, stime: 2030 * time.Millisecond, cutime: 3 * time.Second, cstime: 4 * time.Second,
			nice: -5, threads: 7, cpu: 2, start: time.Unix(1010, 0), vsize: 1 << 20, rss: 40960, shared: 8192,
			text: 12288, data: 16384, stack: 20480, wchan: "select", pending: 1, blocked: 2, ignored: 4, caught: 8,
		},
		{pid: 1, uids: [3]int{noID, noID, noID}, gids: [3]int{noID, noID, noID}, tpgid: noID, state: 'R', comm: "init"},
	}}
	h := newHostProcs(src, 16)
	h.dev = vfs.NewMem()
	return h, src
}

func TestHostProcsUserName(t *testing.T) {
	h, src := fakeProcs()
	src.procs[2].user = "DWM-1"
	for pid, want := range map[int]string{1: "DWM-1", 50: "", 99: ""} {
		if got, ok := h.UserName(pid); got != want || ok != (want != "") {
			t.Errorf("process %d: got %q, %v, want %q", pid, got, ok, want)
		}
	}
}

func TestHostProcsFiles(t *testing.T) {
	h, _ := fakeProcs()
	for _, test := range []struct {
		pid        int
		name, want string
	}{
		{50, "stat", "50 (a (b) c) D 1 40 42 1280 41 320 11 0 12 0 102 203 300 400 15 -5 7 0 1000 1048576 10 18446744073709551615 0 12288 0 0 0 1 2 4 8 1 0 0 17 2 0 0 0 0 0 0 0 0 0 0 0 0 0\n"},
		{1, "stat", "1 (init) R 0 0 0 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 0 0 0 18446744073709551615 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n"},
		{50, "status", "Name:\ta (b) c\nTgid:\t50\nPid:\t50\nPPid:\t1\nUid:\t1000\t1001\t1002\t1001\nGid:\t100\t101\t102\t101\nGroups:\t5 6 \n" +
			"VmSize:\t    1024 kB\nVmRSS:\t      40 kB\nRssAnon:\t      32 kB\nRssFile:\t       8 kB\nVmData:\t      16 kB\nVmStk:\t      20 kB\nVmExe:\t      12 kB\n" +
			"Threads:\t7\nSigPnd:\t0000000000000000\nShdPnd:\t0000000000000001\nSigBlk:\t0000000000000002\nSigIgn:\t0000000000000004\nSigCgt:\t0000000000000008\n"},
		{1, "status", "Name:\tinit\nTgid:\t1\nPid:\t1\nPPid:\t0\nThreads:\t1\nSigPnd:\t0000000000000000\nShdPnd:\t0000000000000000\n" +
			"SigBlk:\t0000000000000000\nSigIgn:\t0000000000000000\nSigCgt:\t0000000000000000\n"},
		{50, "comm", "a (b) c\n"},
		{50, "wchan", "select"},
		{50, "cmdline", "sh\x00\x00-c\x00"},
		{50, "maps", "00001000-00003000 r-xp 00002000 00:00 7" + strings.Repeat(" ", 34) + "/bin/sh\n00005000-00006000 rw-p 00000000 00:00 0\n"},
		{50, "smaps", "00001000-00003000 r-xp 00002000 00:00 7" + strings.Repeat(" ", 34) + "/bin/sh\n" +
			"Size: 8 kB\nRss: 4 kB\nShared_Dirty: 0 kB\nPrivate_Dirty: 1 kB\n" +
			"00005000-00006000 rw-p 00000000 00:00 0\nSize: 4 kB\nRss: 0 kB\nShared_Dirty: 0 kB\nPrivate_Dirty: 0 kB\n"},
		{50, "mountinfo", "1 0 0:1 / / rw - none none rw\n2 0 0:2 / /a\\040b rw - none none rw\n"},
		{50, "fdinfo/7", "pos:\t0\nflags:\t02\n"},
		{50, "fdinfo/8", "pos:\t0\nflags:\t01\n"},
		{0, "uptime", "90.50 44.00\n"},
		{0, "loadavg", "1.50 0.25 0.00 1/3 50\n"},
		{0, "stat", "cpu  11 22 33 4400 0 55 0 0 0 0\ncpu0 1 2 3 400 0 5 0 0 0 0\ncpu1 10 20 30 4000 0 50 0 0 0 0\n" +
			"intr 1\nctxt 2\nbtime 1000\nprocesses 3\nprocs_running 1\nprocs_blocked 1\n"},
		{0, "vmstat", "pgpgin 6\npgpgout 7\npswpin 8\npswpout 9\npgfault 4\npgmajfault 5\n"},
		{0, "sys/kernel/pid_max", "99999\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			b, err := h.ReadFile(test.pid, test.name)
			if err != nil {
				t.Fatal(err)
			}
			equal(t, test.name, string(b), test.want)
		})
	}
	b, err := h.ReadFile(0, "meminfo")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"MemTotal:        1048576 kB\n", "SwapFree:           7168 kB\n", "Cached:             4096 kB\n"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("meminfo has no line %q:\n%s", want, b)
		}
	}
}

func TestHostProcsErrors(t *testing.T) {
	h, src := fakeProcs()
	read := func(pid int, name string) error { _, err := h.ReadFile(pid, name); return err }
	link := func(pid int, name string) error { _, err := h.ReadLink(pid, name); return err }
	dir := func(pid int, name string) error { _, err := h.ReadDir(pid, name); return err }
	for _, test := range []struct {
		name string
		err  error
		want error
	}{
		{"a process that is not there", read(51, "stat"), fs.ErrNotExist},
		{"a process below 0", read(-1, "stat"), fs.ErrNotExist},
		{"a file of another user", read(50, "environ"), syscall.EPERM},
		{"a file of Linux alone", read(50, "cgroup"), errors.ErrUnsupported},
		{"the sockets", read(0, "net/tcp"), errors.ErrUnsupported},
		{"a file of the system", read(0, "modules"), fs.ErrNotExist},
		{"a descriptor that is not open", read(50, "fdinfo/9"), fs.ErrNotExist},
		{"a link of Linux alone", link(50, "ns/net"), errors.ErrUnsupported},
		{"a link of a process that is not there", link(51, "cwd"), fs.ErrNotExist},
		{"the threads", dir(50, "task"), errors.ErrUnsupported},
	} {
		if !errors.Is(test.err, test.want) {
			t.Errorf("%s: got %v, want %v", test.name, test.err, test.want)
		}
	}
	src.err = syscall.EPERM
	if _, err := h.PIDs(); !errors.Is(err, syscall.EPERM) {
		t.Errorf("a list that fails: got %v", err)
	}
}

func TestHostProcsList(t *testing.T) {
	h, src := fakeProcs()
	now := time.Unix(1090, 0)
	h.now = func() time.Time { return now }
	pids, err := h.PIDs()
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "processes", pids, []int{1, 50})
	read := func() {
		t.Helper()
		for _, name := range []string{"stat", "status", "comm"} {
			if _, err := h.ReadFile(50, name); err != nil {
				t.Fatal(err)
			}
		}
	}
	read()
	equal(t, "calls after the first read", src.calls, 0)
	// A second read of stat asks the system, so a loop that waits for the
	// process sees its end.
	read()
	equal(t, "calls after the second read", src.calls, 1)
	now = now.Add(2 * time.Second)
	if _, err := h.ReadFile(50, "comm"); err != nil {
		t.Fatal(err)
	}
	equal(t, "calls after the list is old", src.calls, 2)
}

func TestHostProcsLinks(t *testing.T) {
	h, src := fakeProcs()
	src.calls = 0
	names, err := h.ReadDir(50, "fd")
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "descriptors", names, []string{"0", "7", "8"})
	for name, want := range map[string]string{"cwd": "/cwd", "exe": "/exe", "fd/7": "/tmp/x"} {
		got, err := h.ReadLink(50, name)
		if err != nil || got != want {
			t.Errorf("%s: got %q and %v, want %q", name, got, err, want)
		}
	}
	equal(t, "calls for the files and the two links", src.calls, 3)
	if s, ok := h.TTYName(99); s != "cons0" || !ok {
		t.Errorf("the console: got %q and %v", s, ok)
	}
	if s, ok := h.TTYName(98); s != "" || ok {
		t.Errorf("no terminal: got %q and %v", s, ok)
	}
}

// TestTTYNameDevice finds the name of a real terminal by its number.
func TestTTYNameDevice(t *testing.T) {
	h, _ := fakeProcs()
	h.dev = vfs.OS()
	found := false
	for _, name := range []string{"tty0", "tty1", "console", "ttyp0", "ttyv0"} {
		fsys, rel, err := h.dev.Resolve("/dev/" + name)
		if err != nil {
			continue
		}
		fi, err := fs.Stat(fsys, rel)
		if err != nil {
			continue
		}
		st, ok := vfs.StatOf(fi)
		if !ok || fi.Mode()&fs.ModeCharDevice == 0 {
			continue
		}
		found = true
		if got, ok := h.TTYName(int64(st.Rdev)); !ok || got != name {
			t.Errorf("%s: got %q and %v", name, got, ok)
		}
	}
	if !found {
		t.Skip("no terminal in /dev")
	}
}

// TestDecodeTimespec reads kern.boottime as NetBSD 11.1 on amd64 gave it.
// The nanoseconds are not microseconds, which would add 925 s.
func TestDecodeTimespec(t *testing.T) {
	b, err := hex.DecodeString("74902d6b000000005d522c3700000000")
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeTimespec(b)
	if want := time.Unix(1798148212, 925651549); err != nil || !got.Equal(want) {
		t.Errorf("decodeTimespec = %v, %v, want %v", got, err, want)
	}
	if _, err := decodeTimespec(b[:8]); err == nil {
		t.Error("8 bytes gave no error")
	}
}

// fileMapSource is a fakeSource that reads the maps of files alone, as the
// source of macOS does.
type fileMapSource struct{ *fakeSource }

func (fileMapSource) fileMaps(int) ([]procMap, error) {
	return []procMap{{path: "/lib/x"}}, nil
}

// TestFileMaps checks that FileMaps gives the maps that have a file, and that
// it asks a source for these maps alone when the source can.
func TestFileMaps(t *testing.T) {
	h, src := fakeProcs()
	paths := func(h *hostProcs) []string {
		b, err := h.FileMaps(1)
		if err != nil {
			t.Errorf("FileMaps gave the error %v", err)
		}
		var paths []string
		for line := range strings.Lines(string(b)) {
			f := strings.Fields(line)
			paths = append(paths, f[len(f)-1])
		}
		return paths
	}
	if got := paths(h); !slices.Equal(got, []string{"/bin/sh"}) {
		t.Errorf("FileMaps has the files %q", got)
	}
	if got := paths(newHostProcs(fileMapSource{src}, 16)); !slices.Equal(got, []string{"/lib/x"}) {
		t.Errorf("FileMaps of files alone has the files %q", got)
	}
}
