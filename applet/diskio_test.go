package applet

import (
	"encoding/binary"
	"errors"
	"reflect"
	"runtime"
	"testing"
	"time"
)

// putRecord returns a record of size bytes with the numbers of n32 and n64
// at their offsets, and the text name at the offset at.
func putRecord(size, at int, name string, n32 map[int]uint32, n64 map[int]uint64) []byte {
	b := make([]byte, size)
	copy(b[at:], name)
	for off, n := range n32 {
		binary.NativeEndian.PutUint32(b[off:], n)
	}
	for off, n := range n64 {
		binary.NativeEndian.PutUint64(b[off:], n)
	}
	return b
}

// TestDecodeFreeBSDDisks reads a disk and the pass device of the same disk.
func TestDecodeFreeBSDDisks(t *testing.T) {
	const half = 1 << 63
	disk := putRecord(freebsdDiskSize, 44, "ada", map[int]uint32{60: 1, 260: 0x20}, map[int]uint64{
		72: 4096, 80: 8192, 88: 512, 104: 3, 112: 4, 120: 5,
		144: 1, 152: half, 160: 2, 176: 0, 184: half, 192: 3, 200: half,
	})
	pass := putRecord(freebsdDiskSize, 44, "pass", map[int]uint32{260: 0x120}, nil)
	table := append(append(make([]byte, 8), disk...), pass...)
	got, err := decodeFreeBSDDisks(table)
	want := []DiskCounter{{
		Name: "ada1", ReadBytes: 4096, WriteBytes: 8192, DiscardBytes: 512, Reads: 3, Writes: 4, Discards: 5,
		ReadTime: 1500 * time.Millisecond, WriteTime: 2 * time.Second, DiscardTime: 500 * time.Millisecond,
		QueueTime: 4 * time.Second, BusyTime: 3500 * time.Millisecond,
		Has: DiskDiscards | DiskTimes | DiskQueue | DiskBusy,
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
	for _, n := range []int{0, 7, 9, len(table) - 1} {
		if _, err := decodeFreeBSDDisks(table[:n]); !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%d bytes: got %v", n, err)
		}
	}
}

// TestDecodeNetBSDDisks reads a disk and a tape.
func TestDecodeNetBSDDisks(t *testing.T) {
	disk := putRecord(netbsdDiskSize, 0, "wd0", map[int]uint32{64: 2, 68: 500000, 112: 1, 116: 250000, 120: 3}, map[int]uint64{
		72: 10, 80: 20480, 88: 5, 96: 5120,
	})
	tape := putRecord(netbsdDiskSize, 0, "st0", map[int]uint32{20: 1}, nil)
	nfs := putRecord(netbsdDiskSize, 0, "nfs0", nil, nil)
	got, err := decodeNetBSDDisks(append(append(tape, nfs...), disk...))
	want := []DiskCounter{{
		Name: "wd0", Reads: 10, ReadBytes: 20480, Writes: 5, WriteBytes: 5120,
		QueueTime: 4250 * time.Millisecond, BusyTime: 2500 * time.Millisecond, Has: DiskQueue | DiskBusy,
	}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
	if _, err := decodeNetBSDDisks(disk[:100]); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("a part of a record: got %v", err)
	}
}

// TestDecodeOpenBSDDisks reads a disk.
func TestDecodeOpenBSDDisks(t *testing.T) {
	disk := putRecord(openbsdDiskSize, 0, "sd0", nil, map[int]uint64{24: 7, 32: 8, 48: 4096, 56: 512, 96: 1, 104: 500000})
	got, err := decodeOpenBSDDisks(disk)
	want := []DiskCounter{{Name: "sd0", Reads: 7, Writes: 8, ReadBytes: 4096, WriteBytes: 512, BusyTime: 1500 * time.Millisecond, Has: DiskBusy}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v, want %+v", got, err, want)
	}
	if _, err := decodeOpenBSDDisks(disk[:50]); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("a part of a record: got %v", err)
	}
}

// TestDecodeWindowsDisk reads a disk that was idle for 40 of the 50 ms since
// the start of the system.
func TestDecodeWindowsDisk(t *testing.T) {
	b := make([]byte, 88)
	for off, n := range map[int]uint64{0: 1 << 20, 8: 1 << 19, 16: 30000, 24: 50000, 32: 400000, 56: 1500000} {
		binary.LittleEndian.PutUint64(b[off:], n)
	}
	binary.LittleEndian.PutUint32(b[40:], 11)
	binary.LittleEndian.PutUint32(b[44:], 12)
	got, ok := decodeWindowsDisk("sda", b, 1000000)
	want := DiskCounter{
		Name: "sda", Reads: 11, Writes: 12, ReadBytes: 1 << 20, WriteBytes: 1 << 19,
		ReadTime: 3 * time.Millisecond, WriteTime: 5 * time.Millisecond, QueueTime: 8 * time.Millisecond, BusyTime: 10 * time.Millisecond,
		Has: DiskTimes | DiskQueue | DiskBusy,
	}
	if !ok || got != want {
		t.Errorf("got %+v, %v, want %+v", got, ok, want)
	}
	if _, ok := decodeWindowsDisk("sda", b[:63], 0); ok {
		t.Error("a part of a record: got a disk")
	}
}

// TestSystemDiskIO reads the counters of the system of the test.
func TestSystemDiskIO(t *testing.T) {
	disks, err := SystemHost().DiskIO.DiskCounters()
	switch runtime.GOOS {
	case "linux":
		if !errors.Is(err, ErrDiskFiles) {
			t.Errorf("got %v, want %v", err, ErrDiskFiles)
		}
		return
	case "freebsd", "netbsd", "openbsd", "windows":
	default:
		if !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("got %v, want %v", err, errors.ErrUnsupported)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	reads := uint64(0)
	for _, d := range disks {
		t.Logf("%+v", d)
		reads += d.Reads
		if d.Name == "" || d.Reads > 0 && d.ReadBytes == 0 || d.BusyTime < 0 || d.QueueTime < 0 {
			t.Errorf("got %+v", d)
		}
	}
	// The system started from a disk.
	if reads == 0 {
		t.Errorf("got %d disks, none with a read", len(disks))
	}
}
