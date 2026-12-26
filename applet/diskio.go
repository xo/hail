package applet

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// DiskIO counts what the disks do, for iostat.
type DiskIO interface {
	// DiskCounters returns the counters of the disks, in the order of the
	// system. On Linux it fails with ErrDiskFiles.
	DiskCounters() ([]DiskCounter, error)
}

// ErrDiskFiles is the error of a system that counts the requests of its
// disks in the files of /proc and /sys.
var ErrDiskFiles = errors.New("the files of /proc and /sys count the requests of the disks")

// DiskCounter holds the counters of a disk, which grow from the start of the
// system or from the time when it found the disk.
type DiskCounter struct {
	Name string
	// Reads, Writes and Discards are the finished requests, and ReadBytes,
	// WriteBytes and DiscardBytes their sizes.
	Reads, Writes, Discards             uint64
	ReadBytes, WriteBytes, DiscardBytes uint64
	// ReadTime, WriteTime and DiscardTime are the sums of the times that
	// the requests took.
	ReadTime, WriteTime, DiscardTime time.Duration
	// QueueTime is the sum of the times of all requests.
	QueueTime time.Duration
	// BusyTime is the time with a request in progress.
	BusyTime time.Duration
	// Has says which counters the system gives.
	Has DiskCounts
}

// DiskCounts is a set of the counters of a disk that not every system gives.
type DiskCounts uint8

// The counters that not every system gives.
const (
	// DiskDiscards is for Discards and DiscardBytes.
	DiskDiscards DiskCounts = 1 << iota
	// DiskTimes is for ReadTime and WriteTime, and for DiscardTime where
	// there are discards.
	DiskTimes
	// DiskQueue is for QueueTime.
	DiskQueue
	// DiskBusy is for BusyTime.
	DiskBusy
)

// The sizes of the records, on a system of 64 bits.
const (
	// freebsdDiskSize is the size of struct devstat of sys/devicestat.h.
	freebsdDiskSize = 288
	// netbsdDiskSize is the size of struct io_sysctl of sys/iostat.h.
	netbsdDiskSize = 128
	// openbsdDiskSize is the size of struct diskstats of sys/disk.h.
	openbsdDiskSize = 112
)

// nameSize is the size of the name in the records of the BSD systems.
const nameSize = 16

// decodeFreeBSDDisks reads kern.devstat.all: a number of the generation, and
// a struct devstat for each device.
func decodeFreeBSDDisks(b []byte) ([]DiskCounter, error) {
	if len(b) < 8 || (len(b)-8)%freebsdDiskSize != 0 {
		return nil, fmt.Errorf("reading kern.devstat.all: a table of %d bytes: %w", len(b), errors.ErrUnsupported)
	}
	var disks []DiskCounter
	for b = b[8:]; len(b) > 0; b = b[freebsdDiskSize:] {
		r := record(b[:freebsdDiskSize])
		// The low bits hold the kind of the device: 0 is a disk, 5 a CD
		// and 14 a floppy disk. 0x100 is another way to a device.
		kind := r.u32(260)
		if kind&0x100 != 0 || kind&0xf != 0 && kind&0xf != 5 && kind&0xf != 14 && kind&0xf != 12 {
			continue
		}
		// Each table has a counter for requests without data, reads,
		// writes and discards.
		d := DiskCounter{
			Name:      cText(b[44:44+nameSize]) + strconv.Itoa(int(int32(r.u32(60)))),
			ReadBytes: r.u64(72), WriteBytes: r.u64(80), DiscardBytes: r.u64(88),
			Reads: r.u64(104), Writes: r.u64(112), Discards: r.u64(120),
			ReadTime: binaryTime(r, 144), WriteTime: binaryTime(r, 160), DiscardTime: binaryTime(r, 176),
			BusyTime: binaryTime(r, 192),
			Has:      DiskDiscards | DiskTimes | DiskQueue | DiskBusy,
		}
		d.QueueTime = d.ReadTime + d.WriteTime + d.DiscardTime
		disks = append(disks, d)
	}
	return disks, nil
}

// binaryTime reads a struct bintime at the offset off of r: seconds, and a
// fraction of a second in units of 2^-64.
func binaryTime(r record, off int) time.Duration {
	sec, frac := r.u64(off), r.u64(off+8)
	return time.Duration(sec)*time.Second + time.Duration((frac>>32)*uint64(time.Second)>>32)
}

// decodeNetBSDDisks reads hw.iostats, a table of struct io_sysctl.
func decodeNetBSDDisks(b []byte) ([]DiskCounter, error) {
	if len(b)%netbsdDiskSize != 0 {
		return nil, fmt.Errorf("reading hw.iostats: a table of %d bytes: %w", len(b), errors.ErrUnsupported)
	}
	pair := func(r record, off int) time.Duration {
		return time.Duration(r.u32(off))*time.Second + time.Duration(r.u32(off+4))*time.Microsecond
	}
	var disks []DiskCounter
	for ; len(b) > 0; b = b[netbsdDiskSize:] {
		r := record(b[:netbsdDiskSize])
		// 0 is a disk, 1 a tape and 2 a mounted NFS. The kernel can leave
		// 0 for all of them, and then only the name says what it is.
		name := cText(b[:nameSize])
		driver := strings.TrimRight(name, "0123456789")
		if r.u32(20) != 0 || driver == "st" || driver == "nfs" {
			continue
		}
		disks = append(disks, DiskCounter{
			Name:  name,
			Reads: r.u64(72), ReadBytes: r.u64(80), Writes: r.u64(88), WriteBytes: r.u64(96),
			// The kernel sums the times of the requests that wait, and
			// of those that the disk works on.
			QueueTime: pair(r, 112) + pair(r, 120),
			BusyTime:  pair(r, 64),
			Has:       DiskQueue | DiskBusy,
		})
	}
	return disks, nil
}

// decodeOpenBSDDisks reads hw.diskstats, a table of struct diskstats.
func decodeOpenBSDDisks(b []byte) ([]DiskCounter, error) {
	if len(b)%openbsdDiskSize != 0 {
		return nil, fmt.Errorf("reading hw.diskstats: a table of %d bytes: %w", len(b), errors.ErrUnsupported)
	}
	var disks []DiskCounter
	for ; len(b) > 0; b = b[openbsdDiskSize:] {
		r := record(b[:openbsdDiskSize])
		disks = append(disks, DiskCounter{
			Name:  cText(b[:nameSize]),
			Reads: r.u64(24), Writes: r.u64(32), ReadBytes: r.u64(48), WriteBytes: r.u64(56),
			BusyTime: time.Duration(r.u64(96))*time.Second + time.Duration(r.u64(104))*time.Microsecond,
			Has:      DiskBusy,
		})
	}
	return disks, nil
}

// windowsDiskSize is the size of the fields of DISK_PERFORMANCE that
// decodeWindowsDisk reads.
const windowsDiskSize = 64

// windowsTick is the unit of a time of Windows.
const windowsTick = 100 * time.Nanosecond

// decodeWindowsDisk reads the DISK_PERFORMANCE of a disk of a system that
// started at the time boot, in units of 100 ns since 1601. ok is false when
// b is too short.
func decodeWindowsDisk(name string, b []byte, boot uint64) (d DiskCounter, ok bool) {
	if len(b) < windowsDiskSize {
		return d, false
	}
	n64 := binary.LittleEndian.Uint64
	n32 := binary.LittleEndian.Uint32
	d = DiskCounter{
		Name:      name,
		ReadBytes: n64(b), WriteBytes: n64(b[8:]),
		ReadTime: time.Duration(n64(b[16:])) * windowsTick, WriteTime: time.Duration(n64(b[24:])) * windowsTick,
		Reads: uint64(n32(b[40:])), Writes: uint64(n32(b[44:])),
		Has: DiskTimes | DiskQueue | DiskBusy,
	}
	d.QueueTime = d.ReadTime + d.WriteTime
	// The disk counts the time without a request, up to the time of the
	// query.
	if idle, now := n64(b[32:]), n64(b[56:]); now > boot && now-boot > idle {
		d.BusyTime = time.Duration(now-boot-idle) * windowsTick
	}
	return d, true
}
