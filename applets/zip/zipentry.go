package zip

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// This file writes one entry of a listing of zipinfo, short or verbose.

// The systems that make entries, by the number that the entry holds.
const (
	hostFAT   = 0
	hostAmiga = 1
	hostVMS   = 2
	hostCMS   = 4
	hostHPFS  = 6
	hostNTFS  = 11
	hostAcorn = 13
	hostVFAT  = 14
	hostMVS   = 15
	hostTheos = 18
	hostAthe  = 30
	// hostCount is the number after the last system.
	hostCount = 31
)

// hosts holds the short and the long name of each system. A system without
// a long name has no name.
var hosts = [hostCount + 1][2]string{
	{"fat", "MS-DOS, OS/2 or NT FAT"},
	{"ami", "Amiga"},
	{"vms", "VMS"},
	{"unx", "Unix"},
	{"cms", "VM/CMS"},
	{"atr", "Atari ST"},
	{"hpf", "OS/2 or NT HPFS"},
	{"mac", "Macintosh HFS"},
	{"zzz", "Z-System"},
	{"cpm", "CP/M"},
	{"t20", "TOPS-20"},
	{"ntf", "NTFS"},
	{"qds", "SMS/QDOS"},
	{"aco", "Acorn RISC OS"},
	{"vft", "Win32 VFAT"},
	{"mvs", "MVS"},
	{"be ", "BeOS"},
	{"nsk", "Tandem NSK"},
	{"ths", "Theos"},
	{"osx", "Mac OS/X (Darwin)"},
	hostAthe: {"ath", "AtheOS"},
}

// methods holds the short and the long name of each method of compression,
// by its number.
var methods = map[uint16][2]string{
	0:  {"stor", "none (stored)"},
	1:  {"shrk", "shrunk"},
	2:  {"re:1", "reduced (factor 1)"},
	3:  {"re:2", "reduced (factor 2)"},
	4:  {"re:3", "reduced (factor 3)"},
	5:  {"re:4", "reduced (factor 4)"},
	6:  {"i4:2", "imploded"},
	7:  {"tokn", "tokenized"},
	8:  {"defN", "deflated"},
	9:  {"d64N", "deflated (enhanced-64k)"},
	10: {"dcli", "imploded (PK DCL)"},
	12: {"bzp2", "bzipped"},
	14: {"lzma", "LZMA-ed"},
	18: {"ters", "tersed (IBM)"},
	19: {"lz77", "LZ77-compressed (IBM)"},
	97: {"wavp", "WavPacked"},
	98: {"ppmd", "PPMd-ed"},
}

// The methods with fields of their own in a listing.
const (
	methodImplode   = 6
	methodDeflate   = 8
	methodDeflate64 = 9
)

// hostName returns the short name of the system n.
func hostName(n byte) string {
	if n := min(n, hostCount); hosts[n][0] != "" {
		return hosts[n][0]
	}
	return "???"
}

// hostLong returns the long name of the system n.
func hostLong(n byte) string {
	if n := min(n, hostCount); hosts[n][1] != "" {
		return hosts[n][1]
	}
	return "unknown (" + strconv.Itoa(int(n)) + ")"
}

// shortMethod returns the name of the method of e for a short line, with
// the part of the method that the flags give.
func (e *dirEntry) shortMethod() string {
	m, ok := methods[e.method]
	switch {
	case !ok && e.method > 999:
		return fmt.Sprintf("%04X", e.method)
	case !ok:
		return fmt.Sprintf("u%03d", e.method)
	}
	switch e.method {
	case methodImplode:
		w, t := "4", "2"
		if e.flags&2 != 0 {
			w = "8"
		}
		if e.flags&4 != 0 {
			t = "3"
		}
		return "i" + w + ":" + t
	case methodDeflate, methodDeflate64:
		return m[0][:3] + string("NXFS"[e.flags>>1&3])
	}
	return m[0]
}

// short writes the line of e for -s, -m and -l.
func (i *informer) short(e *dirEntry) {
	kind := byte('b')
	if e.internal&1 != 0 {
		kind = 't'
	}
	if e.encrypted() {
		kind -= 'a' - 'A'
	}
	// An entry of an old zip has a field of times only in the header
	// before its data, and a bit of the attributes says so.
	hasExtra := len(e.extra) > 0 || e.external&0x8000 != 0 &&
		(e.madeHost == creatorUnix || e.madeHost == hostHPFS || e.madeHost == hostNTFS)
	extended := e.flags&flagExtended != 0
	extra := byte('-')
	switch {
	case hasExtra && extended:
		extra = 'X'
	case hasExtra:
		extra = 'x'
	case extended:
		extra = 'l'
	}
	fmt.Fprintf(i.out, "%s %s %8d %c%c", e.attrs(), hostName(e.madeHost), e.size, kind, extra)
	switch i.o.format {
	case infoMedium:
		c := e.csize
		if e.encrypted() {
			c -= encryptHeader
		}
		// The part of 5 thousandths rounds toward zero, as in the C code.
		fmt.Fprintf(i.out, "%3d%%", (permille(e.size, c)+5)/10)
	case infoLong:
		fmt.Fprintf(i.out, " %8d", e.csize)
	}
	fmt.Fprintf(i.out, " %s %s ", e.shortMethod(), i.time(e))
	i.name(e.name)
}

// clock is a date and a time as an entry holds it, which need not exist.
type clock struct {
	year, month, day, hour, min, sec int
}

// dosClock returns the date and the time of MS-DOS of e.
func (e *dirEntry) dosClock() clock {
	d := e.dos
	return clock{int(d>>25) + 1980, int(d >> 21 & 15), int(d >> 16 & 31), int(d >> 11 & 31), int(d >> 5 & 63), int(d << 1 & 62)}
}

// clockOf returns the date and the time of t.
func clockOf(t time.Time) clock {
	y, m, d := t.Date()
	h, n, s := t.Clock()
	return clock{y, int(m), d, h, n, s}
}

// monthName returns the short name of the month of c, or its number when
// there is no such month.
func (c clock) monthName() string {
	if c.month < 1 || c.month > 12 {
		return fmt.Sprintf("%03d", c.month)
	}
	return time.Month(c.month).String()[:3]
}

// long returns c for a verbose listing.
func (c clock) long() string {
	return fmt.Sprintf("%d %s %d %02d:%02d:%02d", c.year, c.monthName(), c.day, c.hour, c.min, c.sec)
}

// time returns the time of e for a short line.
func (i *informer) time(e *dirEntry) string {
	c := e.dosClock()
	if t, ok := e.unixTime(); ok {
		c = clockOf(time.Unix(t, 0).In(i.loc))
	}
	if i.o.decimal {
		return fmt.Sprintf("%04d%02d%02d.%02d%02d%02d", c.year, c.month, c.day, c.hour, c.min, c.sec)
	}
	return fmt.Sprintf("%02d-%s-%02d %02d:%02d", c.year%100, c.monthName(), c.day, c.hour, c.min)
}

// isDOS reports whether the system of e has the attributes of MS-DOS.
func (e *dirEntry) isDOS() bool {
	switch e.madeHost {
	case hostFAT, hostHPFS, hostNTFS, hostVFAT, hostCMS, hostMVS, hostAcorn:
		return true
	}
	return false
}

// attrs returns the attributes and the version of e, in 15 columns or more.
func (e *dirEntry) attrs() string {
	mode := e.external >> 16
	version := fmt.Sprintf("%d.%d", e.madeVer/10, e.madeVer%10)
	var s string
	switch {
	case e.madeHost == hostVMS:
		s = strings.Join(vmsRights(mode), ",")
		if len(s) >= 12 {
			return fmt.Sprintf("%-15s", s)
		}
	case e.madeHost == hostAmiga:
		s = amigaMode(mode)
	case e.madeHost == hostTheos:
		t, ok := theosTypes[mode>>12]
		if !ok {
			t[0] = "?"
		}
		s = t[0] + theosRights(mode)
	case e.isDOS() && !e.dosWithMode():
		s = e.dosAttrs()
	default:
		s = modeText(mode, 'S')
	}
	return fmt.Sprintf("%-12s%-3s", s, version)
}

// dosWithMode reports whether e of MS-DOS has a mode of Unix that says the
// same as its attributes.
func (e *dirEntry) dosWithMode() bool {
	want := uint32(0o400)
	if e.external&1 == 0 {
		want |= 0o200
	}
	if e.external&0x10 != 0 {
		want |= 0o100
	}
	return e.madeHost == hostFAT && e.external>>16&0o700 == want
}

// dosAttrs returns the attributes of MS-DOS of e.
func (e *dirEntry) dosAttrs() string {
	a := e.external
	b := []byte("-rw----")
	set := func(bit uint32, k int, c byte) {
		if a&bit != 0 {
			b[k] = c
		}
	}
	set(0x01, 2, '-')
	set(0x02, 5, 'h')
	set(0x04, 6, 's')
	set(0x20, 4, 'a')
	set(0x10, 0, 'd')
	set(0x10, 3, 'x')
	if a&0x08 != 0 {
		b[0] = 'V'
		return string(b)
	}
	if k := strings.LastIndexByte(e.name, '.'); k >= 0 && len(e.name) >= k+4 {
		switch strings.ToLower(e.name[k+1 : k+4]) {
		case "com", "exe", "btm", "cmd", "bat":
			b[3] = 'x'
		}
	}
	return string(b)
}

// vmsRights returns the rights of VMS of the mode mode, for the owner, the
// group and the others.
func vmsRights(mode uint32) []string {
	var out []string
	for shift := 6; shift >= 0; shift -= 3 {
		m, s := mode>>shift, ""
		if m&4 != 0 {
			s += "R"
		}
		if m&2 != 0 {
			s += "W"
		}
		if m&1 != 0 {
			s += "E"
		}
		if m&2 != 0 {
			s += "D"
		}
		out = append(out, s)
	}
	return out
}

// amigaMode returns the mode mode of an Amiga.
func amigaMode(mode uint32) string {
	b := []byte("?--------")
	switch mode & 0o6000 {
	case 0o4000:
		b[0] = 'd'
	case 0o2000:
		b[0] = '-'
	}
	for k, c := range []byte("hsparwed") {
		if mode&(0o200>>k) != 0 {
			b[k+1] = c
		}
	}
	return string(b)
}

// theosTypes holds the short and the long name of each type of a file of
// Theos, by the high 4 bits of its mode. A character device has no long
// name.
var theosTypes = map[uint32][2]string{
	0x2: {"C", "???         "},
	0x4: {"D", "Directory   "},
	0x5: {"L", "Library     "},
	0x8: {"S", "Sequential  "},
	0x9: {"R", "Direct      "},
	0xa: {"K", "Keyed       "},
	0xb: {"I", "Indexed     "},
	0xd: {"P", " 86 program "},
	0xe: {"2", "286 program "},
	0xf: {"3", "386 program "},
}

// theosRights returns the rights of Theos of the mode mode. A letter stands
// for a bit that is not set.
func theosRights(mode uint32) string {
	b := []byte("HMWREXWR")
	for k, bit := range []uint32{0x400, 0x800, 0x2, 0x4, 0x200, 0x40, 0x80, 0x100} {
		if mode&bit != 0 {
			b[k] = '.'
		}
	}
	return string(b)
}

// modeText returns the mode mode of Unix as ls shows it. noExec is the
// letter of a file that sets its group and that the group cannot run:
// zipinfo writes "S" in a short line and "l" in a verbose listing.
func modeText(mode uint32, noExec byte) string {
	b := []byte("?---------")
	switch mode & 0o170000 {
	case 0o040000:
		b[0] = 'd'
	case 0o100000:
		b[0] = '-'
	case 0o120000:
		b[0] = 'l'
	case 0o060000:
		b[0] = 'b'
	case 0o020000:
		b[0] = 'c'
	case 0o010000:
		b[0] = 'p'
	case 0o140000:
		b[0] = 's'
	}
	for k, c := range []byte("rwxrwxrwx") {
		if mode&(0o400>>k) != 0 {
			b[k+1] = c
		}
	}
	special := func(bit uint32, k int, set, unset byte) {
		switch {
		case mode&bit == 0:
		case b[k] == 'x':
			b[k] = set
		default:
			b[k] = unset
		}
	}
	special(0o4000, 3, 's', 'S')
	special(0o2000, 6, 's', noExec)
	special(0o1000, 9, 't', 'T')
	return string(b)
}

// verbose writes every field of e. next is the offset after the data of the
// entry before, or 0 when it is not known. verbose returns the offset after
// the data of e.
func (i *informer) verbose(e *dirEntry, next uint64) uint64 {
	if e.offset != next && next > 0 {
		fmt.Fprintf(i.out, "  There are an extra %d bytes preceding this file.\n\n", int64(e.offset-next))
	}
	next = e.offset + localLen + uint64(e.nameLen) + uint64(len(e.extra)) + e.csize
	line := func(label, format string, args ...any) {
		fmt.Fprintf(i.out, "  %-48s"+format+"\n", append([]any{label}, args...)...)
	}
	_, _ = i.out.WriteString("  ")
	i.name(e.name)
	_, _ = i.out.WriteString("\n")
	line("offset of local header from start of archive:", "%d", e.offset)
	line("", "(%016Xh) bytes", e.offset)
	line("file system or operating system of origin:", "%s", hostLong(e.madeHost))
	line("version of encoding software:", "%d.%d", e.madeVer/10, e.madeVer%10)
	line("minimum file system compatibility required:", "%s", hostLong(e.needHost))
	line("minimum software version required to extract:", "%d.%d", e.needVer/10, e.needVer%10)
	method := "unknown (" + strconv.Itoa(int(e.method)) + ")"
	if m, ok := methods[e.method]; ok {
		method = m[1]
	}
	line("compression method:", "%s", method)
	switch e.method {
	case methodImplode:
		s := e.shortMethod()
		line("size of sliding dictionary (implosion):", "%cK", s[1])
		line("number of Shannon-Fano trees (implosion):", "%c", s[3])
	case methodDeflate, methodDeflate64:
		line("compression sub-type (deflation):", "%s", []string{"normal", "maximum", "fast", "superfast"}[e.flags>>1&3])
	}
	security, extended := "not encrypted", "no"
	if e.encrypted() {
		security = "encrypted"
	}
	if e.flags&flagExtended != 0 {
		extended = "yes"
	}
	line("file security status:", "%s", security)
	line("extended local header:", "%s", extended)
	line("file last modified on (DOS date/time):", "%s", e.dosClock().long())
	if t, ok := e.unixTime(); ok {
		at := time.Unix(t, 0)
		line("file last modified on (UT extra field modtime):", "%s local", clockOf(at.In(i.loc)).long())
		line("file last modified on (UT extra field modtime):", "%s UTC", clockOf(at.UTC()).long())
	}
	line("32-bit CRC value (hex):", "%08x", e.crc)
	line("compressed size:", "%d bytes", e.csize)
	line("uncompressed size:", "%d bytes", e.size)
	line("length of filename:", "%d characters", e.nameLen)
	line("length of extra field:", "%d bytes", len(e.extra))
	line("length of file comment:", "%d characters", len(e.comment))
	line("disk number on which file begins:", "disk %d", uint64(e.disk)+1)
	kind := "binary"
	switch {
	case e.internal&1 != 0:
		kind = "text"
	case e.internal&2 != 0:
		kind = "ebcdic"
	}
	line("apparent file type:", "%s", kind)
	i.verboseAttrs(e)
	if len(e.extra) > 0 {
		next = i.extra(e, next)
	}
	next = i.oldExtra(e, next)
	if len(e.comment) == 0 {
		_, _ = i.out.WriteString("\n  There is no file comment.\n")
		return next
	}
	_, _ = i.out.WriteString("\n------------------------- file comment begins ----------------------------\n")
	i.text(e.comment, false)
	_, _ = i.out.WriteString("-------------------------- file comment ends -----------------------------\n")
	return next
}

// verboseAttrs writes the attributes of e, those of its system first.
func (i *informer) verboseAttrs(e *dirEntry) {
	mode := e.external >> 16
	switch {
	case e.madeHost == hostVMS:
		r := vmsRights(mode)
		// The system has the rights of the owner.
		fmt.Fprintf(i.out, "  VMS file attributes (%06o octal):             (%s,%s)\n", mode, r[0], strings.Join(r, ","))
	case e.madeHost == hostAmiga:
		fmt.Fprintf(i.out, "  Amiga file attributes (%06o octal):           %s\n", mode, amigaMode(mode))
	case e.madeHost == hostTheos:
		t, ok := theosTypes[mode>>12]
		if !ok {
			t[1] = "???         "
		}
		fmt.Fprintf(i.out, "  Theos file attributes (%04X hex):               %s%s\n", mode, t[1], theosRights(mode))
	case e.isDOS():
		fmt.Fprintf(i.out, "  non-MSDOS external file attributes:             %06X hex\n", e.external>>8)
	default:
		fmt.Fprintf(i.out, "  Unix file attributes (%06o octal):            %s\n", mode, modeText(mode, 'l'))
	}
	dos := e.external & 0xff
	names := ""
	switch dos {
	case 0:
		names = "none"
	case 1:
		names = "read-only"
	default:
		for k, s := range []string{"rdo ", "hid ", "sys ", "lab ", "dir ", "arc ", "lnk ", "exe"} {
			if dos&(1<<k) != 0 {
				names += s
			}
		}
	}
	fmt.Fprintf(i.out, "  MS-DOS file attributes (%02X hex):                %s\n", dos, names)
}

// oldExtra writes a line about the times that an old zip puts only in the
// header before the data of e. It returns the offset after the data of e,
// from the offset next.
func (i *informer) oldExtra(e *dirEntry, next uint64) uint64 {
	if e.external&0x8000 == 0 {
		return next
	}
	const format = "\n  There %s a local extra field with ID 0x%04x (%s) and\n  %d data bytes (%s).\n"
	const name = "old Info-ZIP Unix/OS2/NT"
	const times = "GMT modification/access times only"
	owner := e.external&0x4000 != 0
	switch {
	case e.madeHost == creatorUnix || e.madeHost == hostHPFS || e.madeHost == hostNTFS:
		n, what := 8, times
		if owner {
			n, what = 12, "GMT modification/access times and Unix UID/GID"
		}
		fmt.Fprintf(i.out, format, "is", extraUnixOld, name, n, what)
		if next > 0 {
			next += uint64(n)
		}
	case e.madeHost == hostFAT && !owner:
		fmt.Fprintf(i.out, format, "may be", extraUnixOld, name, 8, times)
	}
	return next
}

// The IDs of the other fields of the extra data that zipinfo reads.
const (
	extraOS2      = 0x0009
	extraJLMac    = 0x07c8
	extraZipIt    = 0x2605
	extraZipIt2   = 0x2705
	extraMac3     = 0x334d
	extraTandem   = 0x4154
	extraNTSD     = 0x4453
	extraMD5      = 0x4b46
	extraACL      = 0x4c41
	extraIZVMS    = 0x4d49
	extraSmartZip = 0x4d63
	extraAOSVS    = 0x5356
	extraComment  = 0x6375
	extraBeOS     = 0x6542
	extraAtheOS   = 0x7441
	extraQDOS     = 0xfb4a
)

// extraNames holds the name of each field of the extra data.
var extraNames = map[uint16]string{
	extraZip64:    "PKWARE 64-bit sizes",
	0x0007:        "PKWARE AV",
	extraOS2:      "OS/2",
	0x000a:        "PKWARE Win32",
	0x000c:        "PKWARE VMS",
	extraPKUnix:   "PKWARE Unix",
	extraJLMac:    "old Info-ZIP Macintosh",
	extraZipIt:    "ZipIt Macintosh",
	extraZipIt2:   "ZipIt Macintosh (short)",
	extraMac3:     "new Info-ZIP Macintosh",
	extraTandem:   "Tandem NSK",
	0x4341:        "Acorn SparkFS",
	extraNTSD:     "Security Descriptor",
	0x4704:        "VM/CMS",
	0x470f:        "MVS",
	extraMD5:      "Fred Kantor MD5",
	extraACL:      "OS/2 ACL",
	extraIZVMS:    "Info-ZIP VMS",
	extraSmartZip: "SmartZip Macintosh",
	extraAOSVS:    "AOS/VS",
	extTimeID:     "universal time",
	extraUnixOld:  "old Info-ZIP Unix/OS2/NT",
	extraComment:  "UTF8 entry comment",
	extraBeOS:     "BeOS",
	0x6854:        "Theos",
	extraUnicode:  "UTF8 path name",
	extraAtheOS:   "AtheOS",
	0x756e:        "ASi Unix",
	extraUnix2:    "Unix UID/GID (16-bit)",
	extraUnix3:    "Unix UID/GID (any size)",
	extraQDOS:     "SMS/QDOS",
}

// extra writes the fields of the extra data of e. It returns the offset
// after the data of e, from the offset next. The offset changes because the
// header before the data has longer fields, and it is 0 when a field does
// not say how long that one is.
func (i *informer) extra(e *dirEntry, next uint64) uint64 {
	_, _ = i.out.WriteString("\n  The central-directory extra field contains:")
	for _, f := range fields(e.extra) {
		if f.size > len(f.data) {
			i.warn("\n\n  error: EF data block (type 0x%04x) size %d exceeds remaining extra field\n"+
				"         space %d; block length has been truncated.\n", f.id, f.size, len(f.data))
		}
		add := uint64(0)
		switch f.id {
		case extraZip64:
			if e.offset>>32 != 0 {
				// The header before the data does not hold the offset.
				if add = ^uint64(7); len(f.data) == 8 {
					add = ^uint64(11)
				}
			}
			next += add
		case extraUnixOld:
			if e.madeHost == creatorUnix && next > 0 {
				next += 4
			}
		case extraUnix2:
			if next > 0 {
				next += 4
			}
		}
		name, ok := extraNames[f.id]
		if !ok {
			name = "unknown"
		}
		fmt.Fprintf(i.out, "\n  - A subfield with ID 0x%04x (%s) and %d data bytes", f.id, name, len(f.data))
		var done bool
		if next, done = i.field(f, next); !done {
			i.bytes(f.data)
		}
		_ = i.out.WriteByte('.')
	}
	_ = i.out.WriteByte('\n')
	return next
}

// bytes writes the first bytes of a field of the extra data.
func (i *informer) bytes(d []byte) {
	switch {
	case len(d) == 0:
		return
	case len(d) <= 24:
		_, _ = i.out.WriteString(":\n   ")
	default:
		_, _ = i.out.WriteString(".  The first\n    20 are:  ")
		d = d[:20]
	}
	for _, c := range d {
		fmt.Fprintf(i.out, " %02x", c)
	}
}

// field writes what the field f says. It returns the offset after the data
// of the entry, from the offset next, and false when it wrote nothing
// because it does not know the field.
func (i *informer) field(f field, next uint64) (uint64, bool) {
	le, d := binary.LittleEndian, f.data
	// attributes writes the size of the attributes of a file, which can
	// be compressed.
	attributes := func(raw bool, format string) {
		un := ""
		if raw {
			un = "un"
			if next > 0 {
				next += uint64(le.Uint32(d))
			}
		} else {
			next = 0
		}
		fmt.Fprintf(i.out, format, le.Uint32(d), un)
	}
	fork := func(isData bool) string {
		if isData {
			return "Data-fork"
		}
		return "Resource-fork"
	}
	switch id := f.id; {
	case id == extraOS2 && len(d) >= 4:
		fmt.Fprintf(i.out, ".\n    The local extra field has %d bytes of OS/2 extended attributes.\n"+
			"    (May not match OS/2 \"dir\" amount due to storage method)", le.Uint32(d))
		return 0, true
	case id == extraACL && len(d) >= 4:
		fmt.Fprintf(i.out, ".\n    The local extra field has %d bytes of access control list information", le.Uint32(d))
		return 0, true
	case id == extraNTSD && len(d) >= 4:
		fmt.Fprintf(i.out, ".\n    The local extra field has %d bytes of NT security descriptor data", le.Uint32(d))
		return 0, true
	case id == extraIZVMS && len(d) >= 8:
		i.vms(d)
	case id == extTimeID:
		if len(d) == 0 {
			return next, true
		}
		var types []string
		for k, s := range []string{"modification", "access", "creation"} {
			if d[0]&(1<<k) == 0 {
				continue
			}
			types = append(types, s)
			if k > 0 && next > 0 {
				next += 4
			}
		}
		s := "s"
		if len(types) == 1 {
			s = ""
		}
		if len(types) > 0 {
			fmt.Fprintf(i.out, ".\n    The local extra field has UTC/GMT %s time%s", strings.Join(types, "/"), s)
		}
	case (id == extraUnicode || id == extraComment) && len(d) >= 5:
		version, crc, data := d[0], le.Uint32(d[1:]), d[5:]
		if len(data) <= 24 {
			fmt.Fprintf(i.out, ".\n    The UTF8 data of the extra field (V%d, ASCII name CRC `%08x') are:\n   ", version, crc)
		} else {
			fmt.Fprintf(i.out, ". The first\n    24 UTF8 bytes in the extra field (V%d, ASCII name CRC `%08x') are:\n   ", version, crc)
			data = data[:24]
		}
		for _, c := range data {
			fmt.Fprintf(i.out, " %02x", c)
		}
	case id == extraMac3 && len(d) >= 14:
		flags, bits := le.Uint16(d[4:]), 32
		if flags&8 != 0 {
			bits = 64
		}
		attributes(flags&4 != 0, ".\n    The local extra field has %d bytes of %scompressed Macintosh\n    finder attributes")
		fmt.Fprintf(i.out, ".\n    File is marked as %s, File Dates are in %d Bit", fork(flags&1 != 0), bits)
		i.macType(d[6:])
	case id == extraZipIt2 && len(d) >= 5 && string(d[:4]) == "ZPIT":
		if len(d) >= 12 {
			i.macType(d[4:])
		}
	case id == extraZipIt && len(d) >= 5 && string(d[:4]) == "ZPIT":
		if n := int(d[4]); len(d) >= n+13 {
			fmt.Fprintf(i.out, ".\n    The Mac long filename is %s", cString(d[5:5+n]))
			i.macType(d[5+n:])
		}
	case id == extraJLMac && len(d) >= 40 && string(d[:4]) == "JLEE":
		i.macType(d[4:])
		fmt.Fprintf(i.out, ".\n    File is marked as %s", fork(d[31]&1 != 0))
	case id == extraSmartZip && len(d) == 64 && string(d[:4]) == "dZip":
		i.macType(d[4:])
		fmt.Fprintf(i.out, ".\n    The Mac long filename is %s", cString(d[33:33+min(int(d[32]), 31)]))
	case (id == extraAtheOS || id == extraBeOS) && len(d) >= 5:
		attributes(d[4]&1 != 0, ".\n    The local extra field has %d bytes of %scompressed "+extraNames[id]+" file attributes")
	case id == extraQDOS && len(d) >= 4:
		fmt.Fprintf(i.out, ".\n    The QDOS extra field subtype is `%s'", d[:4])
	case id == extraAOSVS && len(d) >= 5:
		fmt.Fprintf(i.out, ".\n    The AOS/VS extra field revision is %d.%d", d[4]/10, d[4]%10)
	case id == extraTandem && len(d) == 20:
		kind, code := d[18]>>5&3, binary.BigEndian.Uint16(d)
		switch {
		case kind == 0 && code == 101:
			kind = 4
		case kind == 0 && code == 100:
			kind = 5
		}
		fmt.Fprintf(i.out, ".\n    The file was originally a Tandem %s file, with file code %d",
			[]string{"Unstructured", "Relative", "Entry Sequenced", "Key Sequenced", "Edit", "Object"}[kind], code)
	case id == extraMD5 && len(d) >= 19:
		_, _ = i.out.WriteString(".\n    The 128-bit MD5 signature is ")
		for k := 15; k >= 0; k-- {
			fmt.Fprintf(i.out, "%02x", d[k])
		}
	default:
		return next, false
	}
	return next, true
}

// vms writes a field of a file of VMS.
func (i *informer) vms(d []byte) {
	le := binary.LittleEndian
	kinds := map[string]string{
		"VFAB": "FAB", "VALL": "XABALL", "VFHC": "XABFHC", "VDAT": "XABDAT",
		"VRDT": "XABRDT", "VPRO": "XABPRO", "VKEY": "XABKEY", "VMSV": "version",
	}
	kind, ok := kinds[string(d[:4])]
	if !ok {
		kind = "unknown"
	}
	version := ""
	if kind == "version" && len(d) >= 16 {
		version = " (" + cString(d[12:16]) + ")"
	}
	fmt.Fprintf(i.out, ".  The extra\n    field is %s and has %d bytes of VMS %s information%s",
		[]string{"stored", "run-length encoded", "deflated", "compressed(?)"}[min(le.Uint16(d[4:])&7, 3)], le.Uint16(d[6:]), kind, version)
}

// macType writes the type and the creator of a file of a Macintosh, which
// the 8 bytes at the start of d hold.
func (i *informer) macType(d []byte) {
	for _, c := range d[:8] {
		if c < ' ' || c > '~' {
			fmt.Fprintf(i.out, ".\n    The associated file has type code `0x%x' and creator code `0x%x'",
				binary.BigEndian.Uint32(d), binary.BigEndian.Uint32(d[4:]))
			return
		}
	}
	fmt.Fprintf(i.out, ".\n    The associated file has type code `%s' and creator code `%s'", d[:4], d[4:8])
}

// cString returns the text of d before its first NUL.
func cString(d []byte) string {
	s, _, _ := strings.Cut(string(d), "\x00")
	return s
}
