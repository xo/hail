// Package utmptest writes utmp files and logs of logins in the form of each
// system, for the tests of the package utmp and of its applets.
package utmptest

import (
	"encoding/binary"
	"fmt"

	"github.com/xo/hail/applets/internal/utmp"
)

// Record returns r as a record of the form f. The numbers of the types are
// those of Linux, except that a record of the user shutdown has the type of
// a shutdown where the form has one.
func Record(f *utmp.Form, r utmp.Record) []byte {
	switch f {
	case utmp.Linux384:
		return r.Bytes()
	case utmp.Linux400:
		return linux400(r)
	case utmp.FreeBSD:
		return freeBSD(r)
	case utmp.FreeBSD197:
		return append(freeBSD(r)[2:], make([]byte, 199-len(freeBSD(r)))...)
	case utmp.NetBSD520:
		return netBSD(r, 520)
	case utmp.NetBSD516:
		return netBSD(r, 516)
	case utmp.NetBSD40:
		return old(r, 8, 8, 16)
	case utmp.MacOS:
		return macOS(r)
	case utmp.OpenBSD:
		return old(r, 8, 32, 256)
	}
	panic(fmt.Sprintf("no form %v", f))
}

// Log returns the records recs as a log of the form f, the oldest first.
func Log(f *utmp.Form, recs ...utmp.Record) []byte {
	var b []byte
	if f == utmp.MacOS {
		// The file starts with a record that names its version.
		b = append(b, macOS(utmp.Record{User: "utmpx-1.00", Type: 10})...)
	}
	for _, r := range recs {
		b = append(b, Record(f, r)...)
	}
	return b
}

// System returns the records recs as the file that holds who is logged in on
// the system goos, and its path. The path is empty for a system that has no
// such file.
func System(goos string, recs ...utmp.Record) (path string, data []byte) {
	files := utmp.Files(goos)
	if len(files) == 0 {
		return "", nil
	}
	return files[0].Path, Log(files[0].Form, recs...)
}

// linux400 writes struct utmp of glibc on ARM of 64 bits.
func linux400(r utmp.Record) []byte {
	b := make([]byte, 400)
	copy(b, r.Bytes()[:336])
	le := binary.LittleEndian
	le.PutUint64(b[336:], uint64(r.Session))
	le.PutUint64(b[344:], uint64(r.Sec))
	le.PutUint64(b[352:], uint64(r.Usec))
	copy(b[360:], r.Addr[:])
	return b
}

// freeBSD writes a record of utx.log of FreeBSD, without the zeros at its
// end. The record of a logout has only its ID and its process.
func freeBSD(r utmp.Record) []byte {
	var b [197]byte
	be := binary.BigEndian
	be.PutUint64(b[1:], uint64(r.Sec*1e6+r.Usec))
	switch {
	case r.Type == utmp.BootTime:
		b[0] = 1
	case r.Type == utmp.OldTime:
		b[0] = 2
	case r.Type == utmp.NewTime:
		b[0] = 3
	case r.User == "shutdown":
		b[0] = 8
	case r.Type == utmp.DeadProcess:
		b[0] = 7
		copy(b[9:17], r.ID)
		be.PutUint32(b[17:], uint32(r.PID))
	default:
		b[0] = 4
		copy(b[9:17], r.ID)
		be.PutUint32(b[17:], uint32(r.PID))
		copy(b[21:53], r.User)
		copy(b[53:69], r.Line)
		copy(b[69:197], r.Host)
	}
	n := len(b)
	for n > 1 && b[n-1] == 0 {
		n--
	}
	return append(be.AppendUint16(nil, uint16(n)), b[:n]...)
}

// systemV returns the type of r in utmpx.h of NetBSD and macOS.
func systemV(r utmp.Record) uint16 {
	switch {
	case r.Type == utmp.OldTime:
		return 3
	case r.Type == utmp.NewTime:
		return 4
	case r.User == "shutdown":
		return 11
	}
	return uint16(r.Type)
}

// netBSD writes a record of wtmpx of NetBSD, of size bytes.
func netBSD(r utmp.Record, size int) []byte {
	b := make([]byte, size)
	le := binary.LittleEndian
	if r.Type != utmp.DeadProcess {
		copy(b[0:32], r.User)
	}
	copy(b[32:36], r.ID)
	copy(b[36:68], r.Line)
	copy(b[68:324], r.Host)
	le.PutUint16(b[326:], systemV(r))
	le.PutUint32(b[328:], uint32(r.PID))
	if r.Addr != [16]byte{} {
		if [12]byte(r.Addr[4:]) == [12]byte{} {
			b[336], b[337] = 16, 2
			copy(b[340:], r.Addr[:4])
		} else {
			b[336], b[337] = 28, 24
			copy(b[344:], r.Addr[:])
		}
	}
	le.PutUint64(b[464:], uint64(r.Sec))
	le.PutUint32(b[472:], uint32(r.Usec))
	return b
}

// macOS writes a record of utmpx of macOS.
func macOS(r utmp.Record) []byte {
	b := make([]byte, 628)
	le := binary.LittleEndian
	copy(b[0:256], r.User)
	copy(b[256:260], r.ID)
	copy(b[260:292], r.Line)
	le.PutUint32(b[292:], uint32(r.PID))
	le.PutUint16(b[296:], systemV(r))
	le.PutUint32(b[300:], uint32(r.Sec))
	le.PutUint32(b[304:], uint32(r.Usec))
	copy(b[308:564], r.Host)
	return b
}

// old writes a record without a type, with a line, a name and a host of the
// sizes line, name and host.
func old(r utmp.Record, line, name, host int) []byte {
	b := make([]byte, line+name+host+8)
	copy(b[:line], r.Line)
	if r.Type != utmp.DeadProcess {
		copy(b[line:line+name], r.User)
	}
	copy(b[line+name:line+name+host], r.Host)
	binary.LittleEndian.PutUint64(b[line+name+host:], uint64(r.Sec))
	return b
}
