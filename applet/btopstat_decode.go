package applet

import "strconv"

// This file turns the structures that the calls of a system return into
// the counters of btopstat.go. Like procdecode.go, it holds tables of
// offsets, which are those of a system with pointers of 64 bits.

// The size of struct devstat of FreeBSD and the offsets of its fields, from
// <sys/devicestat.h>. The table kern.devstat.all starts with a number of 8
// bytes, which counts its changes.
const (
	fbsdDevHead   = 8
	fbsdDevSize   = 288
	fbsdDevName   = 44
	fbsdDevUnit   = 60
	fbsdDevBytes  = 64
	fbsdDevBusy   = 192
	fbsdDevType   = 260
	fbsdDevPass   = 0x100 // DEVSTAT_TYPE_PASS
	fbsdDevKind   = 0x00f // DEVSTAT_TYPE_MASK
	fbsdDevCDROM  = 0x005 // DEVSTAT_TYPE_CDROM
	fbsdDevRead   = 1     // DEVSTAT_READ
	fbsdDevWrite  = 2     // DEVSTAT_WRITE
	statNameLen   = 16
	secondInNanos = 1e9
)

// decodeDevstat returns the counters of the disks in b, the table
// kern.devstat.all of FreeBSD.
func decodeDevstat(b []byte) ([]DiskCounter, error) {
	if len(b) < fbsdDevHead || (len(b)-fbsdDevHead)%fbsdDevSize != 0 {
		return nil, errLayout
	}
	var disks []DiskCounter
	for b = b[fbsdDevHead:]; len(b) > 0; b = b[fbsdDevSize:] {
		r := record(b[:fbsdDevSize])
		kind := r.u32(fbsdDevType)
		if kind&fbsdDevPass != 0 || kind&fbsdDevKind != 0 && kind&fbsdDevKind != fbsdDevCDROM {
			// A pass device counts the work of its disk again.
			continue
		}
		disks = append(disks, DiskCounter{
			Name:    r.text(fbsdDevName, statNameLen) + strconv.Itoa(r.i32(fbsdDevUnit)),
			Read:    r.u64(fbsdDevBytes + 8*fbsdDevRead),
			Written: r.u64(fbsdDevBytes + 8*fbsdDevWrite),
			// struct bintime holds seconds, and a fraction of 1/2^64 of a
			// second.
			Busy: r.u64(fbsdDevBusy)*secondInNanos + r.u64(fbsdDevBusy+8)>>32*secondInNanos>>32,
		})
	}
	return disks, nil
}

// The size of struct io_sysctl of NetBSD and the offsets of its fields,
// from <sys/iostat.h>.
const (
	nbsdIOSize    = 128
	nbsdIOType    = 20
	nbsdIOTime    = 64
	nbsdIORead    = 80
	nbsdIOWritten = 96
)

// decodeIOStats returns the counters of the disks in b, the table
// hw.iostats of NetBSD. The type 0 is a disk.
func decodeIOStats(b []byte) ([]DiskCounter, error) {
	if len(b)%nbsdIOSize != 0 {
		return nil, errLayout
	}
	var disks []DiskCounter
	for ; len(b) > 0; b = b[nbsdIOSize:] {
		r := record(b[:nbsdIOSize])
		if r.u32(nbsdIOType) != 0 {
			continue
		}
		disks = append(disks, DiskCounter{
			Name: r.text(0, statNameLen), Read: r.u64(nbsdIORead), Written: r.u64(nbsdIOWritten),
			Busy: uint64(r.timeval32(nbsdIOTime)),
		})
	}
	return disks, nil
}

// The size of struct diskstats of OpenBSD and the offsets of its fields,
// from <sys/disk.h>.
const (
	obsdDiskSize    = 112
	obsdDiskRead    = 48
	obsdDiskWritten = 56
	obsdDiskTime    = 96
)

// decodeDiskstats returns the counters of the disks in b, the table
// hw.diskstats of OpenBSD.
func decodeDiskstats(b []byte) ([]DiskCounter, error) {
	if len(b)%obsdDiskSize != 0 {
		return nil, errLayout
	}
	var disks []DiskCounter
	for ; len(b) > 0; b = b[obsdDiskSize:] {
		r := record(b[:obsdDiskSize])
		disks = append(disks, DiskCounter{
			Name: r.text(0, statNameLen), Read: r.u64(obsdDiskRead), Written: r.u64(obsdDiskWritten),
			Busy: uint64(r.timeval(obsdDiskTime)),
		})
	}
	return disks, nil
}

// winPerformanceSize is the size of DISK_PERFORMANCE of Windows.
const winPerformanceSize = 88

// decodeDiskPerformance returns the counters of the drive name in b, a
// DISK_PERFORMANCE. The times count 100 nanoseconds.
func decodeDiskPerformance(name string, b []byte) (DiskCounter, bool) {
	const read, written, idle, query, tick = 0, 8, 32, 56, 100
	if len(b) < winPerformanceSize {
		return DiskCounter{}, false
	}
	r := record(b)
	d := DiskCounter{Name: name, Read: r.u64(read), Written: r.u64(written)}
	if now, free := r.u64(query), r.u64(idle); now > free {
		d.Busy = (now - free) * tick
	}
	return d, true
}

// decodePowerStatus returns the battery in b, a SYSTEM_POWER_STATUS of
// Windows, or nil when there is none.
func decodePowerStatus(b []byte) *Battery {
	const (
		online, flags, percent, seconds = 0, 1, 2, 4
		charging, none, unknown         = 8, 128, 255
	)
	r := record(b)
	if len(b) < 12 || r.u8(flags)&none != 0 || r.u8(percent) > 100 {
		// The flags of an unknown state have the bit of no battery too.
		return nil
	}
	bat := &Battery{Name: "BAT0", Percent: float64(r.u8(percent))}
	switch {
	case r.u8(flags)&charging != 0:
		bat.State = BatteryCharging
	case r.u8(online) == 0:
		bat.State = BatteryDischarging
		if s := r.u32(seconds); s != 1<<32-1 {
			bat.Seconds = int64(s)
		}
	case r.u8(online) != unknown:
		bat.State = BatteryFull
	}
	return bat
}

// macCoreSize is the size of struct processor_cpu_load_info of macOS, which
// has the fields of struct host_cpu_load_info.
const macCoreSize = macCPUSize

// decodeCoreLoads returns the times of each processor in b, an array of
// struct processor_cpu_load_info.
func decodeCoreLoads(b []byte) []cpuTimes {
	var cpus []cpuTimes
	for ; len(b) >= macCoreSize; b = b[macCoreSize:] {
		cpus = append(cpus, decodeCPULoad(b[:macCoreSize]))
	}
	return cpus
}

// kelvinTenths returns the degrees Celsius of n tenths of a kelvin, as
// FreeBSD gives a temperature.
func kelvinTenths(n int32) float64 {
	return float64(n)/10 - 273.15
}
