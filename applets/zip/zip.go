// Package zip holds the applets unzip, zipinfo, funzip and zipgrep, which
// follow Info-ZIP UnZip 6.00, and zip, which follows Info-ZIP Zip 3.0 (D47, D51).
// unzip and zip read and write the format with archive/zip. zipinfo, which
// unzip -Z runs too, reads the central directory itself, because it shows
// fields that archive/zip does not give.
//
// unzip lists, tests and extracts an archive. It never writes outside the
// folder of the extraction, as the applet tar does (D56). It removes a
// leading "/" and each ".." part of a name, and it makes a symbolic link
// of the archive only at the end, so that no member is written through
// it. Until then an empty file holds the place of the link.
//
// zip writes the bytes of archive/zip and compress/flate, which can differ
// from the bytes of Info-ZIP. Each program reads what the other writes
// (D63). Info-ZIP walks a folder in the order of the file system, and zip
// walks it in the order of the names, as tar does.
package zip

import (
	"archive/zip"
	"encoding/binary"
	"time"

	"github.com/xo/hail/applet"
)

// The applets.
var (
	// Unzip is the applet unzip.
	Unzip = &applet.Command{Name: "unzip", Run: runUnzip}
	// Zipinfo is the applet zipinfo.
	Zipinfo = &applet.Command{Name: "zipinfo", Run: runZipinfo}
	// Funzip is the applet funzip.
	Funzip = &applet.Command{Name: "funzip", Run: runFunzip}
	// Zip is the applet zip.
	Zip = &applet.Command{Name: "zip", Run: runZip}
)

// extTimeID is the ID of the extra field of the extended time stamp of
// Info-ZIP, which holds the time of a file as seconds since 1970.
const extTimeID = 0x5455

// creatorUnix is the system of a member that Unix made, in the high byte
// of the version that made it.
const creatorUnix = 3

// unixTime returns the time of the extra field of the extended time stamp
// in extra, and false when extra has none.
func unixTime(extra []byte) (time.Time, bool) {
	for len(extra) >= 4 {
		id := binary.LittleEndian.Uint16(extra)
		size := int(binary.LittleEndian.Uint16(extra[2:]))
		extra = extra[4:]
		if size > len(extra) {
			break
		}
		field := extra[:size]
		extra = extra[size:]
		if id != extTimeID || len(field) < 5 || field[0]&1 == 0 {
			continue
		}
		return time.Unix(int64(int32(binary.LittleEndian.Uint32(field[1:]))), 0), true
	}
	return time.Time{}, false
}

// modTime returns the time of the member f in the zone loc: the extended
// time stamp, or else the time of MS-DOS, which holds the local time of
// the system that wrote it.
func modTime(f *zip.FileHeader, loc *time.Location) time.Time {
	if t, ok := unixTime(f.Extra); ok {
		return t.In(loc)
	}
	d, t := f.ModifiedDate, f.ModifiedTime
	return time.Date(int(d>>9)+1980, time.Month(d>>5&0xf), int(d&0x1f), int(t>>11), int(t>>5&0x3f), int(t&0x1f)*2, 0, loc)
}

// dosTime returns the date and the time of MS-DOS of t.
func dosTime(t time.Time) (date, clock uint16) {
	if t.Year() < 1980 {
		t = time.Date(1980, 1, 1, 0, 0, 0, 0, t.Location())
	}
	if t.Year() > 2107 {
		t = time.Date(2107, 12, 31, 23, 59, 58, 0, t.Location())
	}
	date = uint16(t.Year()-1980)<<9 | uint16(t.Month())<<5 | uint16(t.Day())
	clock = uint16(t.Hour())<<11 | uint16(t.Minute())<<5 | uint16(t.Second()/2)
	return date, clock
}

// isUnix reports whether the member f holds the mode of a Unix file.
func isUnix(f *zip.FileHeader) bool {
	return f.CreatorVersion>>8 == creatorUnix && f.ExternalAttrs>>16 != 0
}

// match reports whether the name name matches the wildcard p of Info-ZIP.
// "*" matches any text, "/" too, "?" matches one character, "[...]" one
// of a set, with "!" or "^" first for the others, and "\" takes the next
// character as it is.
func match(p, name string) bool {
	// star and next are where to go on after the last "*".
	star, next := -1, -1
	i, j := 0, 0
	for j < len(name) || i < len(p) {
		if i < len(p) && step(p, &i, name, &j, &star, &next) {
			continue
		}
		if star >= 0 && next < len(name) {
			next++
			i, j = star+1, next
			continue
		}
		return false
	}
	return true
}

// step matches the part of the pattern p at i with the name at j. It
// moves both and returns true when they match.
func step(p string, i *int, name string, j, star, next *int) bool {
	more := *j < len(name)
	switch c := p[*i]; c {
	case '*':
		*star, *next = *i, *j
		*i++
		return true
	case '?':
		if more {
			*i++
			*j++
			return true
		}
	case '[':
		if !more {
			return false
		}
		if ok, n := matchSet(p[*i:], name[*j]); n > 0 {
			if ok {
				*i += n
				*j++
			}
			return ok
		}
		if name[*j] == '[' {
			*i++
			*j++
			return true
		}
	case '\\':
		if *i+1 < len(p) && more && name[*j] == p[*i+1] {
			*i += 2
			*j++
			return true
		}
	default:
		if more && name[*j] == c {
			*i++
			*j++
			return true
		}
	}
	return false
}

// matchSet matches the character c with the set at the start of p, such
// as "[a-c]". It returns the length of the set, or 0 when p holds no
// whole set.
func matchSet(p string, c byte) (bool, int) {
	i := 1
	neg := false
	if i < len(p) && (p[i] == '!' || p[i] == '^') {
		neg = true
		i++
	}
	ok := false
	for first := true; i < len(p); first = false {
		if p[i] == ']' && !first {
			return ok != neg, i + 1
		}
		lo := p[i]
		if lo == '\\' && i+1 < len(p) {
			i++
			lo = p[i]
		}
		hi := lo
		if i+2 < len(p) && p[i+1] == '-' && p[i+2] != ']' {
			hi = p[i+2]
			i += 2
		}
		if lo <= c && c <= hi {
			ok = true
		}
		i++
	}
	return false, 0
}

// permille returns the part of n in thousandths that compression saved
// when it gave m, rounded as Info-ZIP rounds it. It is negative for a
// loss.
func permille(n, m uint64) int {
	if n == 0 {
		return 0
	}
	// scale and unit keep a large product inside 64 bits. The result has
	// 32 bits, as in Info-ZIP.
	scale, unit := uint64(1000), n
	if n > 2000000 {
		scale, unit = 1, n/1000
	}
	if n >= m {
		return int(int32((scale*(n-m) + unit/2) / unit))
	}
	return -int(int32((scale*(m-n) + unit/2) / unit))
}

// percent returns the permille p as a percentage, rounded.
func percent(p int) int {
	if p < 0 {
		return -((-p + 5) / 10)
	}
	return (p + 5) / 10
}
