package sysdev

import (
	"bytes"
	"compress/gzip"
	"io"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/idlist"
)

// This file reads pci.ids and usb.ids, the lists of the names of devices.
// Those of the system come first, because they can be newer than the copy that
// hail carries (D125). Both have one form:
//
//	1234  A vendor
//		5678  A device of the vendor
//			1234 0001  A device of another maker with that chip
//	C 02  A class
//		00  A subclass
//			01  A programming interface

// maxList bounds the size of a list. pci.ids has some 1.7 megabytes.
const maxList = 64 << 20

// listDirs holds the folders where the systems keep the lists: Arch Linux,
// Fedora and Debian, then FreeBSD, NetBSD and the packages of OpenBSD and
// macOS.
var listDirs = []string{
	"/usr/share/hwdata", "/usr/share/misc", "/usr/share", "/var/lib/usbutils",
	"/usr/local/share/pciids", "/usr/local/share/usbids", "/usr/local/share/hwdata",
	"/usr/local/share/misc", "/usr/local/share", "/usr/pkg/share/hwdata",
	"/usr/pkg/share/misc", "/usr/pkg/share", "/opt/homebrew/share/hwdata",
	"/opt/homebrew/share/misc", "/opt/homebrew/share",
}

// List is a list of names. A nil list knows no name.
type List struct {
	// blocks holds the lines below each line of the first level, by the key
	// of that line, such as "1234" or "C 02". The name comes first.
	blocks map[string]string
}

// FindList reads the file name from the first folder of the system that holds
// it. The file can also have the suffix .gz. A file without a name of a vendor or
// a class does not count. When there is none, FindList returns what carried
// gives, which is the copy in hail.
func FindList(inv *applet.Invocation, name string, carried func() *List) *List {
	for _, dir := range listDirs {
		for _, suffix := range []string{"", ".gz"} {
			if l, err := ReadList(inv, dir+"/"+name+suffix); err == nil && len(l.blocks) > 0 {
				return l
			}
		}
	}
	return carried()
}

// ReadList reads the list in the file p.
func ReadList(inv *applet.Invocation, p string) (*List, error) {
	f, err := inv.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxList))
	if err != nil {
		return nil, err
	}
	if bytes.HasPrefix(b, []byte{0x1f, 0x8b}) {
		z, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, err
		}
		if b, err = io.ReadAll(io.LimitReader(z, maxList)); err != nil {
			return nil, err
		}
	}
	return ParseList(string(b)), nil
}

// ReadPacked reads the copy of a list that hail carries. It returns nil when the
// copy is broken, which a test excludes.
func ReadPacked(data string) *List {
	text, err := idlist.Unpack(data)
	if err != nil {
		return nil
	}
	return ParseList(text)
}

// ParseList reads the text of a list.
func ParseList(text string) *List {
	l := &List{blocks: make(map[string]string)}
	key, start := "", 0
	end := func(at int) {
		if key != "" {
			if _, ok := l.blocks[key]; !ok {
				l.blocks[key] = text[start:at]
			}
		}
		key = ""
	}
	for at := 0; at < len(text); {
		next := len(text)
		if i := strings.IndexByte(text[at:], '\n'); i >= 0 {
			next = at + i + 1
		}
		if c := text[at]; c != '\t' && c != '#' && c != '\n' && c != '\r' {
			end(at)
			if k, _, ok := cutName(text[at:next]); ok {
				key, start = k, at+len(k)
			}
		}
		at = next
	}
	end(len(text))
	return l
}

// cutName splits a line of a list into its key and its name, which two
// blanks separate.
func cutName(line string) (key, name string, ok bool) {
	key, name, ok = strings.Cut(strings.TrimRight(line, "\r\n"), "  ")
	return key, strings.TrimLeft(name, " "), ok && key != ""
}

// Name returns the name of the keys keys, one for each level, such as "C 02",
// "00". It returns "" when the list has none.
func (l *List) Name(keys ...string) string {
	if l == nil || len(keys) == 0 {
		return ""
	}
	block, ok := l.blocks[keys[0]]
	if !ok {
		return ""
	}
	line, block, _ := strings.Cut(block, "\n")
	if len(keys) == 1 {
		return strings.TrimSpace(line)
	}
	// level is the number of keys whose lines came. A line of a lower level
	// ends the search.
	level := 1
	for block != "" {
		line, block, _ = strings.Cut(block, "\n")
		rest := strings.TrimLeft(line, "\t")
		depth := len(line) - len(rest)
		if depth == 0 || rest == "" || rest[0] == '#' {
			continue
		}
		if depth < level {
			return ""
		}
		if depth > level {
			continue
		}
		if k, name, ok := cutName(rest); ok && k == keys[level] {
			if level++; level == len(keys) {
				return name
			}
		}
	}
	return ""
}
