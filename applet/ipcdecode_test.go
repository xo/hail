package applet

import (
	"errors"
	"maps"
	"slices"
	"testing"
)

// ipcSamples holds an entry of each kind for each system. The offsets are
// those of the headers of the system for amd64 and arm64.
func ipcSamples() map[string][3]sample {
	return map[string][3]sample{
		"freebsd": {
			IPCQueue: make(sample, 120).u32(0, 3).u32(4, 4).u32(8, 1).u32(12, 2).u16(16, 0o100640).u16(18, 5).u64(24, 0xffffffffcafe0001).
				u64(48, 30).u64(56, 2).u64(64, 2048).u32(72, 100).u32(76, 101).u64(80, 11).u64(88, 12).u64(96, 13),
			IPCSemaphores: make(sample, 80).u32(0, 3).u32(4, 4).u32(8, 1).u32(12, 2).u16(16, 0o1640).u16(18, 5).u64(24, 7).
				u16(40, 6).u64(48, 11).u64(56, 13),
			IPCShared: make(sample, 104).u32(0, 3).u32(4, 4).u32(8, 1).u32(12, 2).u16(16, 0xc00|0o640).u16(18, 5).u64(24, 7).
				u64(32, 1<<33).u32(40, 100).u32(44, 101).u32(48, 2).u64(56, 11).u64(64, 12).u64(72, 13),
		},
		"netbsd": {
			IPCQueue: make(sample, 96).u64(0, 0xffffffffcafe0001).u32(8, 1).u32(12, 2).u32(16, 3).u32(20, 4).u32(24, 0o640).u16(28, 5).
				u64(32, 2).u64(40, 2048).u64(48, 30).u32(56, 100).u32(60, 101).u64(64, 11).u64(72, 12).u64(80, 13),
			IPCSemaphores: make(sample, 56).u64(0, 7).u32(8, 1).u32(12, 2).u32(16, 3).u32(20, 4).u32(24, 0o1640).u16(28, 5).
				u16(32, 6).u64(40, 11).u64(48, 13),
			IPCShared: make(sample, 80).u64(0, 7).u32(8, 1).u32(12, 2).u32(16, 3).u32(20, 4).u32(24, 0xc00|0o640).u16(28, 5).
				u64(32, 1<<33).u32(40, 100).u32(44, 101).u64(48, 11).u64(56, 12).u64(64, 13).u32(72, 2),
		},
		"openbsd": {
			IPCQueue: make(sample, 160).u32(0, 3).u32(4, 4).u32(8, 1).u32(12, 2).u32(16, 0o640).u16(20, 5).u64(24, 0xffffffffcafe0001).
				u64(48, 30).u64(56, 2).u64(64, 2048).u32(72, 100).u32(76, 101).u64(80, 11).u64(96, 12).u64(112, 13),
			IPCSemaphores: make(sample, 112).u32(0, 3).u32(4, 4).u32(8, 1).u32(12, 2).u32(16, 0o640).u16(20, 5).u64(24, 7).
				u16(40, 6).u64(48, 11).u64(64, 13),
			IPCShared: make(sample, 104).u32(0, 3).u32(4, 4).u32(8, 1).u32(12, 2).u32(16, 0o640).u16(20, 5).u64(24, 7).
				u32(32, 1<<30).u32(36, 100).u32(40, 101).u16(44, 2).u64(48, 11).u64(64, 12).u64(80, 13),
		},
		"darwin": {
			IPCQueue: make(sample, 116).u32(0, 1).u32(4, 2).u32(8, 3).u32(12, 4).u16(16, 0o640).u16(18, 5).u32(20, 0xcafe0001).
				u64(32, 30).u64(40, 2).u64(48, 2048).u32(56, 100).u32(60, 101).u64(64, 11).u64(76, 12).u64(88, 13),
			IPCSemaphores: make(sample, 72).u32(0, 1).u32(4, 2).u32(8, 3).u32(12, 4).u16(16, 0o1640).u16(18, 5).u32(20, 7).
				u16(28, 6).u64(32, 11).u64(44, 13),
			IPCShared: make(sample, 76).u32(0, 1).u32(4, 2).u32(8, 3).u32(12, 4).u16(16, 0xc00|0o640).u16(18, 5).u32(20, 7).
				u64(24, 1<<33).u32(32, 100).u32(36, 101).u16(40, 2).u64(44, 11).u64(52, 12).u64(60, 13),
		},
	}
}

// TestIPCTable checks the text of each kind of object for each system. The
// first entry is free, so the ID of the second has the index 1.
func TestIPCTable(t *testing.T) {
	const id = "327681" // 5<<16 | 1
	for goos, samples := range ipcSamples() {
		perms, size := "1640", "8589934592"
		if goos == "openbsd" {
			perms, size = "640", "1073741824"
		}
		for kind, want := range [...]string{
			IPCQueue:      "-889323519 " + id + " 640 30 2 100 101 1 2 3 4 11 12 13 2048",
			IPCSemaphores: "7 " + id + " 640 6 1 2 3 4 11 13",
			IPCShared:     "7 " + id + " " + perms + " " + size + " 101 100 2 1 2 3 4 11 12 13",
		} {
			l := ipcLayouts[goos][kind]
			if len(samples[kind]) != l.size {
				t.Errorf("%s %d: the entry has %d bytes, want %d", goos, kind, l.size, len(samples[kind]))
			}
			data := append(make([]byte, l.head+l.size), samples[kind]...)
			got := string(ipcTable(goos, IPCKind(kind), data))
			equal(t, goos, got, string(ipcHeader(IPCKind(kind)))+want+"\n")
			// A table that ends in an entry must not end hail.
			for n := range data {
				_ = ipcTable(goos, IPCKind(kind), data[:n])
			}
		}
	}
}

// TestIPCLimit checks the limits of each system.
func TestIPCLimit(t *testing.T) {
	msg := make(sample, 24).u32(0, 2048).u32(4, 40).u32(8, 4096)
	want := map[string]string{
		"sys/kernel/msgmax": "2048\n", "sys/kernel/msgmni": "40\n", "sys/kernel/msgmnb": "4096\n",
		"sys/kernel/sem": "60\t61\t62\t63\n", "sys/kernel/shmmax": "4194304\n", "sys/kernel/shmmni": "32\n", "sys/kernel/shmall": "1024\n",
	}
	sem := make(sample, 40).u32(4, 63).u32(8, 61).u32(16, 60).u32(20, 62)
	for goos, infos := range map[string][3]sample{
		"netbsd":  {msg, sem, make(sample, 24).u64(0, 4194304).u32(8, 1).u32(12, 32).u32(16, 8).u32(20, 1024)},
		"openbsd": {msg, make(sample, 40).u32(0, 63).u32(4, 61).u32(12, 60).u32(16, 62), make(sample, 20).u32(0, 4194304).u32(8, 32).u32(16, 1024)},
		"darwin":  {msg, sem, make(sample, 40).u64(0, 4194304).u64(16, 32).u64(32, 1024)},
	} {
		for _, name := range slices.Sorted(maps.Keys(want)) {
			info := infos[ipcFiles[name]]
			got, err := ipcLimit(goos, name, info)
			if err != nil || string(got) != want[name] {
				t.Errorf("%s %s: got %q, %v, want %q", goos, name, got, err, want[name])
			}
			if _, err := ipcLimit(goos, name, info[:1]); !errors.Is(err, errors.ErrUnsupported) {
				t.Errorf("%s %s: a short structure gave %v", goos, name, err)
			}
		}
	}
}

// TestDecodeFreeBSDLocks reads records of kern.lockf.
func TestDecodeFreeBSDLocks(t *testing.T) {
	lock := func(size, rw, kind, pid uint32, dev, file, start, length uint64, path string) sample {
		s := make(sample, size)
		s.u32(0, size).u32(4, rw).u32(8, kind).u32(12, pid).u64(24, dev).u64(40, file).u64(48, start).u64(56, length)
		copy(s[64:], path)
		return s
	}
	b := slices.Concat(
		lock(72, 1, 2, 100, 0x0000010000004117, 9, 0, 0, "/a"),
		lock(80, 2, 1, 0, 0x5d, 10, 0, 0, "/var/run/x"),
		lock(64, 2, 3, 7, 0x5d, 11, 5, 10, ""),
	)
	got, err := decodeFreeBSDLocks(b)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "the locks", got, []FileLock{
		{PID: 100, Type: "POSIX", Mode: "READ", Major: 0x141, Minor: 0x17, Inode: 9, Path: "/a"},
		{PID: -1, Type: "FLOCK", Mode: "WRITE", Minor: 0x5d, Inode: 10, Path: "/var/run/x"},
		{PID: -1, Type: "REMOTE", Mode: "WRITE", Minor: 0x5d, Inode: 11, Start: 5, End: 14},
	})
	for _, bad := range [][]byte{b[:3], b[:71], append(slices.Clone(b), 1), make([]byte, 64)} {
		if _, err := decodeFreeBSDLocks(bad); err == nil {
			t.Errorf("a list of %d bytes gave no error", len(bad))
		}
	}
}
