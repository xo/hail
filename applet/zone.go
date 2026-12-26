package applet

import (
	"encoding/binary"
	"errors"
	"io"
	"path"
	"strings"
	"time"
)

// ZoneDir is the folder of the time zone files, when TZDIR does not name
// another.
const ZoneDir = "/usr/share/zoneinfo"

// maxZoneFile bounds what a zone file can hold, so that TZ=/dev/zero ends.
const maxZoneFile = 1 << 20

// errZoneSize is the error of a zone file larger than maxZoneFile.
var errZoneSize = errors.New("zone file too large")

// Zone returns the time zone of inv, as glibc reads it from TZ. See
// [Invocation.LoadZone].
func (inv *Invocation) Zone() *time.Location {
	tz, set := inv.Env.Lookup("TZ")
	return inv.LoadZone(tz, set)
}

// LoadZone returns the time zone that the value tz of TZ names, as glibc
// reads it, such as for TZ="..." at the start of a date for date -d. set is
// false when TZ is not set. It reads every zone file through the file
// system of inv, and the folder of the zone files from TZDIR. When TZ is not
// set, a system without /etc/localtime gives its zone through the part Zone of
// Host. See [LoadZone].
func (inv *Invocation) LoadZone(tz string, set bool) *time.Location {
	if !set && inv.Host.Zone != nil {
		return inv.Host.Zone.SystemZone()
	}
	return LoadZone(tz, set, inv.readZone, inv.Env.Get("TZDIR"))
}

// readZone reads the zone file at the absolute path p through the file
// system of inv.
func (inv *Invocation) readZone(p string) ([]byte, error) {
	f, err := inv.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, maxZoneFile+1))
	if err != nil {
		return nil, err
	}
	if len(buf) > maxZoneFile {
		return nil, errZoneSize
	}
	return buf, nil
}

// LoadZone returns the time zone that the value tz of TZ names, as glibc
// reads it. set is false when TZ is not set. read reads a file by its
// absolute path. dir is the folder of the zone files, from TZDIR, or "" for
// [ZoneDir].
//
// When TZ is not set, the zone is the file /etc/localtime, and UTC when
// that file cannot be read. A leading ':' is dropped. An empty TZ is UTC. A
// value that names a zone file is that zone. Any other value is read as a
// POSIX TZ string, such as "EST5EDT,M3.2.0,M11.1.0" or "<+03>-3". A value
// that is not valid gives UTC with the name that it starts with, as glibc
// gives it. A name that read does not find comes from the database of
// time zones that is built into the program, when that database holds it.
func LoadZone(tz string, set bool, read func(string) ([]byte, error), dir string) *time.Location {
	if dir == "" {
		dir = ZoneDir
	}
	if !set {
		if buf, err := read("/etc/localtime"); err == nil {
			if loc, err := time.LoadLocationFromTZData("Local", buf); err == nil {
				return loc
			}
		}
		return time.UTC
	}
	name := strings.TrimPrefix(tz, ":")
	if name == "" {
		return time.FixedZone("UTC", 0)
	}
	if loc := loadZoneFile(name, read, dir); loc != nil {
		return loc
	}
	if loc := builtinZone(name); loc != nil {
		return loc
	}
	return posixZone(name)
}

// builtinZone returns the zone name from the database of time zones that
// is built into the program, or nil when it holds no such zone. The
// maintainer decided on 2026-12-07 that an applet falls back to this
// database when the system has no zone file, such as on Windows or in a
// container without one.
//
// time.LoadLocation tries the zone folders of the host before the database
// that is built in. A name that the file system of the invocation lacks can
// so come from the host. Its rules are those of the same zone.
func builtinZone(name string) *time.Location {
	// time.LoadLocation gives time.Local for "Local" and refuses a path.
	if name == "" || name == "Local" || strings.HasPrefix(name, "/") {
		return nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil
	}
	return loc
}

// loadZoneFile returns the zone of the file name, absolute or under dir, or
// nil when there is none.
func loadZoneFile(name string, read func(string) ([]byte, error), dir string) *time.Location {
	if name == "" {
		return nil
	}
	p := name
	if !strings.HasPrefix(name, "/") {
		p = path.Join(dir, name)
	}
	buf, err := read(p)
	if err != nil {
		return nil
	}
	loc, err := time.LoadLocationFromTZData(name, buf)
	if err != nil {
		return nil
	}
	return loc
}

// posixZone returns the zone of the POSIX TZ string tz.
func posixZone(tz string) *time.Location {
	std, rest, ok := tzName(tz)
	if !ok {
		return time.FixedZone("", 0)
	}
	off, rest, ok := tzOffset(rest)
	if !ok {
		return time.FixedZone(std, 0)
	}
	if rest == "" {
		return time.FixedZone(std, -off)
	}
	// A zone with summer time. time holds the rules of a POSIX TZ string
	// only in the footer of a zone file, so build a file with one type and
	// that footer.
	loc, err := time.LoadLocationFromTZData(tz, tzif(std, -off, tz))
	if err != nil {
		return time.FixedZone(std, -off)
	}
	// Go ignores a footer whose rules it cannot read. glibc then uses the
	// rules of a zone without rules.
	if names, _, ok := strings.Cut(tz, ","); ok && !changes(loc) {
		if l, err := time.LoadLocationFromTZData(tz, tzif(std, -off, names)); err == nil {
			return l
		}
	}
	return loc
}

// changes reports whether the clock of loc changes within a year.
func changes(loc *time.Location) bool {
	for m := time.January; m <= time.December; m++ {
		if time.Date(2001, m, 1, 0, 0, 0, 0, loc).IsDST() {
			return true
		}
	}
	return false
}

// tzName reads the name at the start of a POSIX TZ string: three letters
// or more, or any text in < and >.
func tzName(s string) (name, rest string, ok bool) {
	if strings.HasPrefix(s, "<") {
		end := strings.IndexByte(s, '>')
		if end < 4 {
			return "", s, false
		}
		return s[1:end], s[end+1:], true
	}
	n := 0
	for n < len(s) && (s[n] >= 'a' && s[n] <= 'z' || s[n] >= 'A' && s[n] <= 'Z') {
		n++
	}
	if n < 3 {
		return "", s, false
	}
	return s[:n], s[n:], true
}

// tzOffset reads the offset of a POSIX TZ string, [+-]hh[:mm[:ss]], in
// seconds west of UTC. glibc takes no more than 24 hours.
func tzOffset(s string) (off int, rest string, ok bool) {
	sign := 1
	switch {
	case strings.HasPrefix(s, "-"):
		sign, s = -1, s[1:]
	case strings.HasPrefix(s, "+"):
		s = s[1:]
	}
	var parts [3]int
	for i := range parts {
		n := 0
		for n < len(s) && n < 2 && s[n] >= '0' && s[n] <= '9' {
			parts[i] = parts[i]*10 + int(s[n]-'0')
			n++
		}
		if n == 0 {
			if i == 0 {
				return 0, s, false
			}
			break
		}
		s = s[n:]
		if i == 2 || !strings.HasPrefix(s, ":") {
			break
		}
		s = s[1:]
	}
	parts[0] = min(parts[0], 24)
	return sign * (parts[0]*3600 + parts[1]*60 + parts[2]), s, true
}

// tzif returns a zone file of version 2 with no transitions, one type of
// the name name and the offset off east of UTC, and the footer footer.
func tzif(name string, off int, footer string) []byte {
	var b []byte
	// The blocks of version 1 and version 2 are the same when they hold
	// no transition.
	block := func() {
		b = append(b, "TZif2"...)
		b = append(b, make([]byte, 15)...)
		// isutcnt, isstdcnt, leapcnt, timecnt, typecnt, charcnt.
		for _, n := range []int{0, 0, 0, 0, 1, len(name) + 1} {
			b = binary.BigEndian.AppendUint32(b, uint32(n))
		}
		b = binary.BigEndian.AppendUint32(b, uint32(int32(off)))
		b = append(b, 0, 0)
		b = append(b, name...)
		b = append(b, 0)
	}
	block()
	block()
	b = append(b, '\n')
	b = append(b, footer...)
	b = append(b, '\n')
	return b
}
