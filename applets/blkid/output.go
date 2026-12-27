package blkid

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applets/internal/superblock"
)

// write writes the tags of the device p in the format of --output.
func (f *finder) write(p string, tags []superblock.Tag) {
	first := f.shown == 0
	f.shown++
	switch f.format {
	case "value":
		for _, t := range tags {
			f.out.WriteString(f.show(t.Value) + "\n")
		}
	case "device":
		f.out.WriteString(f.show(p) + "\n")
	case "export":
		if !first {
			f.out.WriteByte('\n')
		}
		if len(tags) > 0 {
			f.out.WriteString("DEVNAME=" + f.show(p) + "\n")
		}
		for _, t := range tags {
			f.out.WriteString(t.Name + "=" + f.show(f.exported(t.Value)) + "\n")
		}
	case "udev":
		if !first {
			f.out.WriteByte('\n')
		}
		f.writeUdev(tags)
	case "json":
		f.writeJSON(p, tags, first)
	case "list":
		f.writeList(p, tags)
	default:
		if len(tags) > 0 {
			f.out.WriteString(f.show(p) + ":")
		}
		for _, t := range tags {
			f.out.WriteString(" " + t.Name + `="` + f.show(f.quoted(t.Value)) + `"`)
		}
		f.out.WriteByte('\n')
	}
}

// end writes the end of the output.
func (f *finder) end() {
	if f.format != "json" {
		return
	}
	if f.shown == 0 {
		f.out.WriteString("{\n   \"blkid\": [\n\n   ]\n}\n")
		return
	}
	f.out.WriteString("\n      }\n   ]\n}\n")
}

// writeJSON writes a device as an object of the list "blkid".
func (f *finder) writeJSON(p string, tags []superblock.Tag, first bool) {
	if first {
		f.out.WriteString("{\n   \"blkid\": [\n      {\n")
	} else {
		f.out.WriteString("\n      },{\n")
	}
	if len(tags) == 0 {
		return
	}
	f.out.WriteString(`         "device": ` + f.jsonString(p))
	for _, t := range tags {
		f.out.WriteString(",\n         \"" + strings.ToLower(t.Name) + `": ` + f.jsonString(t.Value))
	}
}

// writeList writes a line of the format list. A word that is too long for its
// column takes the room of the next ones.
func (f *finder) writeList(p string, tags []superblock.Tag) {
	over := 0
	word := func(s string, width int) {
		width = max(0, width-over)
		f.out.WriteString(s + strings.Repeat(" ", max(0, width-len(s))+1))
		over = max(0, len(s)-width)
	}
	if name := f.show(p); len(name) > 10 {
		f.out.WriteString(name + "\n" + strings.Repeat(" ", 11))
	} else {
		word(name, 10)
	}
	word(f.show(superblock.Get(tags, "TYPE")), 7)
	word(f.show(superblock.Get(tags, "LABEL")), 8)
	word(f.show(f.mountPoint(p)), 14)
	f.out.WriteString(f.show(superblock.Get(tags, "UUID")) + "\n")
}

// encode returns s with ^ before a control character, and with M- before a
// byte that is not ASCII, as cat -v shows it.
func encode(s string) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if c >= 0x80 {
			b.WriteString("M-")
			c -= 0x80
		}
		if c < ' ' || c == 0x7f {
			b.WriteByte('^')
			c ^= 0x40
		}
		b.WriteByte(c)
	}
	return b.String()
}

// quoted returns s as the format full writes it between quotes.
func (f *finder) quoted(s string) string {
	if f.noEncoding {
		return s
	}
	return escape(encode(s), `"\`)
}

// exported returns s as a word of the shell, for the format export.
func (f *finder) exported(s string) string {
	if f.noEncoding {
		return s
	}
	return escape(encode(s), "\"\\`$'<> ")
}

// escape returns s with \ before each character in set.
func escape(s, set string) string {
	var b strings.Builder
	for i := range len(s) {
		if strings.IndexByte(set, s[i]) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// writeUdev writes the tags with the names that udev gives them.
func (f *finder) writeUdev(tags []superblock.Tag) {
	for _, t := range tags {
		name := "ID_FS_" + t.Name
		switch t.Name {
		case "PTUUID":
			name = "ID_PART_TABLE_UUID"
		case "PTTYPE":
			name = "ID_PART_TABLE_TYPE"
		case "PARTUUID":
			name = "ID_FS_PARTUUID"
		case "PARTLABEL":
			name = "ID_FS_PARTLABEL"
		case "LABEL", "LABEL_FATBOOT", "LABEL_SUB", "UUID", "UUID_SUB":
			f.out.WriteString(name + "=" + f.show(plainWord(t.Value)) + "\n" + name + "_ENC=" + f.show(udevWord(t.Value)) + "\n")
			continue
		default:
			switch {
			case strings.HasPrefix(t.Name, "PART_ENTRY_"):
				name = "ID_" + t.Name
			case strings.HasSuffix(t.Name, "_IO_SIZE"), strings.HasSuffix(t.Name, "_SECTOR_SIZE"),
				t.Name == "ALIGNMENT_OFFSET", t.Name == "DAX", t.Name == "DISKSEQ":
				name = "ID_IOLIMIT_" + t.Name
			}
		}
		f.out.WriteString(name + "=" + f.show(udevWord(t.Value)) + "\n")
	}
}

// udevWord returns s with \xNN for each byte that is not safe in the name of
// a file.
func udevWord(s string) string {
	var b strings.Builder
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		c := s[0]
		if n > 1 || c < utf8.RuneSelf && r != utf8.RuneError &&
			(c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || strings.IndexByte("#+-.:=@_", c) >= 0) {
			b.WriteString(s[:n])
		} else {
			fmt.Fprintf(&b, `\x%02x`, c)
		}
		s = s[n:]
	}
	return b.String()
}

// plainWord returns s with _ for each run of spaces and for each byte that is
// not UTF-8. It drops the spaces around s.
func plainWord(s string) string {
	const space = " \t\n\v\f\r"
	var b strings.Builder
	blank := false
	for s = strings.Trim(s, space); len(s) > 0; {
		r, n := utf8.DecodeRuneInString(s)
		switch isSpace := n == 1 && strings.IndexByte(space, s[0]) >= 0; {
		case isSpace && blank:
		case isSpace, r == utf8.RuneError && n == 1:
			b.WriteByte('_')
		default:
			b.WriteString(s[:n])
		}
		blank = n == 1 && strings.IndexByte(space, s[0]) >= 0
		s = s[n:]
	}
	return b.String()
}
