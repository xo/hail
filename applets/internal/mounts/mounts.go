// Package mounts reads the table of the mounts of the process, for df, lsblk,
// mount, umount and mountpoint. macOS, Windows and the BSD systems give it by
// a call, through the part Mounts of the host. Linux gives it in
// /proc/self/mountinfo, or in /proc/self/mounts.
package mounts

import (
	"io"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
)

// maxTable is the size of the table that Read takes at most.
const maxTable = 1 << 24

// Entry is one mount.
type Entry struct {
	// ID and Parent number the mount and the mount that it is on. They are
	// 0 without mountinfo.
	ID, Parent int
	// Major and Minor are the number of the device of the file system.
	// HasDev is false when the table does not give it.
	Major, Minor uint64
	HasDev       bool
	// Root is the folder of the file system that the mount shows.
	Root string
	// Target is the place of the mount.
	Target string
	// Source is the device or the name that the file system comes from.
	Source string
	// Type is the type of the file system.
	Type string
	// Attrs holds the options of the mount, and Super those of the file
	// system. Without mountinfo, Attrs holds them all.
	Attrs, Super string
	// Shared is true when a mount below this one shows in its copies too.
	Shared bool
	// Remote is true when the system says that the file system is on
	// another host.
	Remote bool
}

// Dev returns the number of the device as stat(2) of Linux gives it.
func (e *Entry) Dev() uint64 {
	return e.Major<<8&0xfff00 | e.Major<<32&^0xfffffffffff | e.Minor&0xff | e.Minor<<12&^0xfffff
}

// Options returns the options of the mount and of the file system in one
// list, which starts with ro or rw.
func (e *Entry) Options() string {
	mode := "rw"
	var list []string
	for _, s := range [...]string{e.Attrs, e.Super} {
		for o := range strings.SplitSeq(s, ",") {
			switch o {
			case "ro":
				mode = "ro"
			case "", "rw":
			default:
				list = append(list, o)
			}
		}
	}
	return strings.Join(append([]string{mode}, list...), ",")
}

// Read returns the mounts in the order of the system, in which a mount comes
// after the mount that it is on. It fails when the system has no table.
func Read(inv *applet.Invocation) ([]Entry, error) {
	if h := inv.Host.Mounts; h != nil {
		points, err := h.Mounts()
		if err != nil {
			return nil, err
		}
		list := make([]Entry, 0, len(points))
		for _, p := range points {
			attrs := "rw"
			if p.ReadOnly {
				attrs = "ro"
			}
			if p.Options != "" {
				attrs += "," + p.Options
			}
			list = append(list, Entry{Root: "/", Target: p.Target, Source: p.Source, Type: p.Type, Attrs: attrs, Remote: p.Remote})
		}
		return list, nil
	}
	data, err := readFile(inv, "/proc/self/mountinfo")
	if err == nil {
		return ParseMountinfo(data), nil
	}
	if data, err := readFile(inv, "/proc/self/mounts"); err == nil {
		return ParseMounts(data), nil
	}
	return nil, err
}

// readFile reads the file p, up to maxTable bytes.
func readFile(inv *applet.Invocation, p string) (string, error) {
	f, err := inv.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxTable))
	return string(b), err
}

// ParseMountinfo reads the lines of /proc/self/mountinfo. One space is
// between two fields, and a field can be empty, such as the source of a tmpfs
// that has no name.
func ParseMountinfo(data string) []Entry {
	var list []Entry
	for line := range strings.SplitSeq(data, "\n") {
		f := strings.Split(line, " ")
		if len(f) < 10 {
			continue
		}
		sep := slices.Index(f[6:], "-") + 6
		if sep < 6 || sep+2 >= len(f) {
			continue
		}
		e := Entry{Root: Unescape(f[3]), Target: Unescape(f[4]), Attrs: f[5], Type: Unescape(f[sep+1]), Source: Unescape(f[sep+2])}
		e.Shared = slices.ContainsFunc(f[6:sep], func(s string) bool { return strings.HasPrefix(s, "shared:") })
		e.ID, _ = strconv.Atoi(f[0])
		e.Parent, _ = strconv.Atoi(f[1])
		if sep+3 < len(f) {
			// An option can hold a space only as an escape.
			e.Super = f[sep+3]
		}
		if a, b, ok := strings.Cut(f[2], ":"); ok {
			var err1, err2 error
			e.Major, err1 = strconv.ParseUint(a, 10, 32)
			e.Minor, err2 = strconv.ParseUint(b, 10, 32)
			e.HasDev = err1 == nil && err2 == nil
		}
		list = append(list, e)
	}
	return list
}

// ParseMounts reads the lines of /proc/self/mounts.
func ParseMounts(data string) []Entry {
	var list []Entry
	for line := range strings.SplitSeq(data, "\n") {
		f := strings.Split(line, " ")
		if len(f) < 3 {
			continue
		}
		e := Entry{Root: "/", Source: Unescape(f[0]), Target: Unescape(f[1]), Type: Unescape(f[2])}
		if len(f) > 3 {
			e.Attrs = f[3]
		}
		list = append(list, e)
	}
	return list
}

// Unescape reads the octal escapes of a field of a table of mounts, such as
// \040 for a space.
func Unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// At returns the mount that is on top at the path target, which has no
// symbolic link, or nil when nothing is mounted there.
func At(list []Entry, target string) *Entry {
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].Target == target {
			return &list[i]
		}
	}
	return nil
}

// Of returns the mount that holds the path p, which has no symbolic link, or
// nil when the table does not say it.
func Of(list []Entry, p string) *Entry {
	for {
		if e := At(list, p); e != nil || p == "/" || p == "." {
			return e
		}
		p = path.Dir(p)
	}
}
