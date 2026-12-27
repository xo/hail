package utmp

import (
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"strings"
)

// Form is the form of the records of a log of logins. Each system has its
// own. The code reads every form on every system, so that a file from
// another system shows too, and so that the tests of a form run everywhere.
type Form struct {
	name string
	// size is the size of a record, or 0 for utx.log of FreeBSD, whose
	// records differ in size.
	size int
	// parse reads a record. It gives a boot, a shutdown and a change of the
	// clock the names and the lines that Linux gives them.
	parse func(b []byte) Record
	// valid reports whether b looks like a record of the form. Only a file
	// of another form fails it.
	valid func(b []byte) bool
}

// String returns the name of the form.
func (f *Form) String() string { return f.name }

// The forms.
var (
	// Linux384 is struct utmp of glibc on most processors: x86, 32-bit
	// ARM, RISC-V and others. The time has 32 bits, also on 64-bit systems.
	Linux384 = &Form{name: "Linux", size: Size, parse: parseLinux, valid: validLinux}
	// Linux400 is struct utmp of glibc on ARM and LoongArch of 64 bits.
	Linux400 = &Form{name: "Linux with times of 64 bits", size: 400, parse: parseLinux400, valid: validLinux400}
	// FreeBSD is utx.log of FreeBSD. Each record has its length before it,
	// and has no zeros at its end.
	FreeBSD = &Form{name: "FreeBSD", parse: parseFreeBSD, valid: validFreeBSD}
	// FreeBSD197 is utx.active and utx.lastlogin of FreeBSD, whose records
	// are whole and have no length.
	FreeBSD197 = &Form{name: "FreeBSD utx.active", size: maxFreeBSD, parse: parseFreeBSD, valid: validFreeBSD197}
	// NetBSD520 and NetBSD516 are wtmpx and utmpx of NetBSD, on systems of
	// 64 and of 32 bits.
	NetBSD520 = &Form{name: "NetBSD", size: 520, parse: parseNetBSD, valid: validNetBSD}
	NetBSD516 = &Form{name: "NetBSD of 32 bits", size: 516, parse: parseNetBSD, valid: validNetBSD}
	// NetBSD40 is the older files wtmp and utmp of NetBSD.
	NetBSD40 = &Form{name: "NetBSD wtmp", size: 40, parse: parseOld(8, 8, 16), valid: validOld(8, 8, 16)}
	// MacOS is /var/run/utmpx of macOS. Its older logins are in another
	// place, which the part Logins of the host reads.
	MacOS = &Form{name: "macOS", size: 628, parse: parseMacOS, valid: validMacOS}
	// OpenBSD is wtmp and utmp of OpenBSD.
	OpenBSD = &Form{name: "OpenBSD", size: 304, parse: parseOld(8, 32, 256), valid: validOld(8, 32, 256)}
)

// forms holds each form, in the order in which detect prefers them.
var forms = []*Form{Linux384, Linux400, FreeBSD, FreeBSD197, NetBSD520, NetBSD516, NetBSD40, MacOS, OpenBSD}

// maxFreeBSD is the size of the longest record of utx.log.
const maxFreeBSD = 197

// detect returns the form of a file of size bytes that starts with the bytes
// head. It takes native, the form of the system, unless another form fits
// more of the records in head, or fits as many and leaves no part of a
// record at the end of the file.
func detect(head []byte, size int64, native *Form, all []*Form) *Form {
	best, most, whole := native, native.fit(head), native.exact(size)
	for _, f := range all {
		n, e := f.fit(head), f.exact(size)
		if n > most || n == most && n > 0 && e && !whole {
			best, most, whole = f, n, e
		}
	}
	return best
}

// exact reports whether size bytes hold a number of whole records.
func (f *Form) exact(size int64) bool {
	return f.size != 0 && size%int64(f.size) == 0
}

// fit returns the part of the records in head, in percent, that look like
// records of the form. A record of zeros says nothing about the form, so it
// does not count. The utmp files of NetBSD and OpenBSD have a place for each
// terminal, and most of the places are zeros.
func (f *Form) fit(head []byte) int {
	n, ok := 0, 0
	for len(head) > 0 {
		rec, rest, whole := f.cut(head)
		if !whole {
			break
		}
		head = rest
		if f.size != 0 && blank(rec) {
			continue
		}
		n++
		if f.valid(rec) {
			ok++
		}
	}
	if n == 0 {
		return 0
	}
	return ok * 100 / n
}

// blank reports whether b holds only zeros.
func blank(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

// cut returns the first record of b, without its length, and what follows
// it. whole is false when b holds only a part of a record.
func (f *Form) cut(b []byte) (rec, rest []byte, whole bool) {
	n := f.size
	if n == 0 {
		if len(b) < 2 {
			return nil, nil, false
		}
		n = int(binary.BigEndian.Uint16(b))
		b = b[2:]
	}
	if len(b) < n {
		return nil, nil, false
	}
	return b[:n], b[n:], true
}

// parseLinux reads a record of [Linux384]. The time counts as a number
// without a sign, as util-linux takes it, so it lasts until 2106.
func parseLinux(b []byte) Record {
	r := Parse(b)
	r.Sec = int64(uint32(r.Sec))
	return r
}

// validLinux reports whether b looks like a record of Linux.
func validLinux(b []byte) bool {
	return binary.LittleEndian.Uint16(b) <= Accounting && b[2] == 0 && b[3] == 0 && binary.LittleEndian.Uint32(b[344:]) < 1e6
}

// parseLinux400 reads a record of [Linux400].
func parseLinux400(b []byte) Record {
	r := Parse(b)
	le := binary.LittleEndian
	r.Session = int(int64(le.Uint64(b[336:])))
	r.Sec = int64(le.Uint64(b[344:]))
	r.Usec = int64(le.Uint64(b[352:]))
	copy(r.Addr[:], b[360:376])
	return r
}

// validLinux400 reports whether b looks like a record of [Linux400].
func validLinux400(b []byte) bool {
	le := binary.LittleEndian
	return le.Uint16(b) <= Accounting && b[2] == 0 && b[3] == 0 && plausible(le.Uint64(b[344:])) && le.Uint64(b[352:]) < 1e6
}

// plausible reports whether sec is a time from 1970 to 2242.
func plausible(sec uint64) bool { return sec < 1<<33 }

// boot, shutdown and clock give r the names that Linux gives such records.
func (r *Record) boot()     { r.Type, r.User, r.Line = BootTime, "reboot", "~" }
func (r *Record) shutdown() { r.Type, r.User, r.Line = RunLevel, "shutdown", "~" }
func (r *Record) clock(typ int) {
	r.Type, r.User, r.Line = typ, "date", "|"
	if typ == NewTime {
		r.Line = "{"
	}
}

// AddrOf returns the address that the text host is, for a form that holds no
// address, and zeros for a name.
func AddrOf(host string) (a [16]byte) {
	ip, err := netip.ParseAddr(host)
	switch {
	case err != nil:
	case ip.Unmap().Is4():
		v4 := ip.Unmap().As4()
		copy(a[:], v4[:])
	default:
		a = ip.As16()
	}
	return a
}

// parseFreeBSD reads a record of [FreeBSD]. A record can end before its last
// field, and the rest is then zeros. The record of a logout has no line: it
// has the ID of its login.
func parseFreeBSD(b []byte) Record {
	var buf [maxFreeBSD]byte
	copy(buf[:], b)
	be := binary.BigEndian
	us := be.Uint64(buf[1:])
	r := Record{
		PID:  int(int32(be.Uint32(buf[17:]))),
		User: cstring(buf[21:53]),
		Line: cstring(buf[53:69]),
		Host: cstring(buf[69:197]),
		Sec:  int64(us / 1e6),
		Usec: int64(us % 1e6),
	}
	r.ID = cstring(buf[9:17])
	r.Key = "id " + hex.EncodeToString(buf[9:17])
	r.Addr = AddrOf(r.Host)
	switch buf[0] {
	case 1:
		r.boot()
	case 2:
		r.clock(OldTime)
	case 3:
		r.clock(NewTime)
	case 4:
		r.Type = UserProcess
	case 5:
		r.Type = InitProcess
	case 6:
		r.Type = LoginProcess
	case 7:
		r.Type = DeadProcess
	case 8:
		r.shutdown()
	}
	return r
}

// validFreeBSD reports whether b looks like a record of [FreeBSD].
func validFreeBSD(b []byte) bool {
	return len(b) >= 9 && len(b) <= maxFreeBSD && b[0] <= 8 && plausible(binary.BigEndian.Uint64(b[1:])/1e6)
}

// validFreeBSD197 reports whether b looks like a record of [FreeBSD197]. No
// length precedes the record, so it also compares the strings.
func validFreeBSD197(b []byte) bool {
	return validFreeBSD(b) && text(b[21:53]) && text(b[53:69]) && text(b[69:])
}

// parseNetBSD reads a record of [NetBSD520] or [NetBSD516].
func parseNetBSD(b []byte) Record {
	le := binary.LittleEndian
	r := Record{
		User:        cstring(b[0:32]),
		ID:          cstring(b[32:36]),
		Line:        cstring(b[36:68]),
		Host:        cstring(b[68:324]),
		Session:     int(le.Uint16(b[324:])),
		PID:         int(int32(le.Uint32(b[328:]))),
		Termination: int(le.Uint16(b[332:])),
		Exit:        int(le.Uint16(b[334:])),
		Sec:         int64(le.Uint64(b[464:])),
		Usec:        int64(int32(le.Uint32(b[472:]))),
	}
	// The address is a sockaddr of BSD: a length, a family and a port come
	// before it.
	switch sa := b[336:464]; sa[1] {
	case 2:
		copy(r.Addr[:4], sa[4:8])
	case 24:
		copy(r.Addr[:], sa[8:24])
	default:
		r.Addr = AddrOf(r.Host)
	}
	r.setType(int(le.Uint16(b[326:])))
	if r.Type == RunLevel && r.User != "shutdown" {
		// NetBSD has the new and the old run level in the place of the
		// status, and Linux has them in that of the process.
		r.PID = r.Termination&0xff | r.Exit&0xff<<8
	}
	return r
}

// validNetBSD reports whether b looks like a record of wtmpx of NetBSD.
func validNetBSD(b []byte) bool {
	le := binary.LittleEndian
	return le.Uint16(b[326:]) <= 11 && plausible(le.Uint64(b[464:])) && le.Uint32(b[472:]) < 1e6 && text(b[:32]) && text(b[36:68])
}

// parseMacOS reads a record of [MacOS].
func parseMacOS(b []byte) Record {
	le := binary.LittleEndian
	r := Record{
		User: cstring(b[0:256]),
		ID:   cstring(b[256:260]),
		Line: cstring(b[260:292]),
		PID:  int(int32(le.Uint32(b[292:]))),
		Sec:  int64(le.Uint32(b[300:])),
		Usec: int64(le.Uint32(b[304:])),
		Host: cstring(b[308:564]),
	}
	r.Addr = AddrOf(r.Host)
	r.setType(int(le.Uint16(b[296:])))
	return r
}

// validMacOS reports whether b looks like a record of [MacOS].
func validMacOS(b []byte) bool {
	le := binary.LittleEndian
	return le.Uint16(b[296:]) <= 11 && le.Uint32(b[304:]) < 1e6 && text(b[:256]) && text(b[260:292])
}

// setType gives r the type typ of utmpx.h of NetBSD and macOS. They number
// the two changes of the clock the other way round than Linux, and have a
// type for a shutdown. A record of accounting, and the one at the start of a
// file, become empty.
func (r *Record) setType(typ int) {
	switch typ {
	case 2:
		r.boot()
	case 3:
		r.clock(OldTime)
	case 4:
		r.clock(NewTime)
	case 11:
		r.shutdown()
	case RunLevel, InitProcess, LoginProcess, UserProcess, DeadProcess:
		r.Type = typ
		r.special()
	default:
		*r = Record{Sec: r.Sec, Usec: r.Usec}
	}
}

// special gives a record whose line says what it is, such as "~" for a boot,
// the type of Linux.
func (r *Record) special() {
	switch {
	case r.Line == "~" && r.User == "reboot":
		r.boot()
	case r.Line == "~" && r.User == "shutdown":
		r.shutdown()
	case r.Line == "|":
		r.clock(OldTime)
	case r.Line == "{":
		r.clock(NewTime)
	}
}

// parseOld returns the function that reads a record without a type: a line, a
// name and a host of the sizes line, name and host, and a time of 64 bits. An
// empty name is a logout. With an empty line too, the record is empty.
func parseOld(line, name, host int) func(b []byte) Record {
	return func(b []byte) Record {
		r := Record{
			Type:  UserProcess,
			Line:  cstring(b[:line]),
			User:  cstring(b[line : line+name]),
			Host:  cstring(b[line+name : line+name+host]),
			Sec:   int64(binary.LittleEndian.Uint64(b[line+name+host:])),
			NoPID: true,
		}
		r.Addr = AddrOf(r.Host)
		switch {
		case r.User == "" && r.Line == "":
			r.Type = Empty
		case r.User == "":
			r.Type = DeadProcess
		}
		r.special()
		return r
	}
}

// validOld returns the function that reports whether b looks like a record of
// parseOld.
func validOld(line, name, host int) func(b []byte) bool {
	return func(b []byte) bool {
		return plausible(binary.LittleEndian.Uint64(b[line+name+host:])) && b[0] != 0 && text(b[:line]) && text(b[line:line+name])
	}
}

// text reports whether b is a string of ASCII with only zeros after it.
func text(b []byte) bool {
	s := cstring(b)
	for _, c := range b[len(s):] {
		if c != 0 {
			return false
		}
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return r < ' ' || r > '~' })
}
