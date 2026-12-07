package tar

import (
	"fmt"
	"strconv"
	"strings"
)

// blockSize is the size of a block of a tar archive.
const blockSize = 512

// The types of a member, as the header holds them.
const (
	typeReg      = '0'
	typeLink     = '1'
	typeSymlink  = '2'
	typeChar     = '3'
	typeBlock    = '4'
	typeDir      = '5'
	typeFifo     = '6'
	typeLongName = 'L'
	typeLongLink = 'K'
	typePax      = 'x'
)

// The formats that tar writes.
const (
	formatGNU    = "gnu"
	formatOldGNU = "oldgnu"
	formatUstar  = "ustar"
	formatPosix  = "posix"
	formatV7     = "v7"
)

// member is what tar writes in the header of one member.
type member struct {
	name, link   string
	typ          byte
	mode         int64
	uid, gid     int64
	size         int64
	mtime        int64
	uname, gname string
	devMajor     int64
	devMinor     int64
}

// encode returns the blocks of the header of m in the format format,
// with the blocks of a long name or of an extended header before it. It
// returns an error for a name that the format cannot hold.
func encode(m *member, format string) ([]byte, error) {
	var out []byte
	name, link := m.name, m.link
	var prefix string
	switch format {
	case formatGNU, formatOldGNU:
		if len(name) > 100 {
			out = append(out, longBlocks(typeLongName, name)...)
			name = name[:100]
		}
		if len(link) > 100 {
			out = append(out, longBlocks(typeLongLink, link)...)
			link = link[:100]
		}
	case formatUstar, formatV7:
		if len(link) > 100 {
			return nil, fmt.Errorf("link name is too long")
		}
		if len(name) > 100 {
			if format == formatV7 {
				return nil, fmt.Errorf("file name is too long (max 99); not dumped")
			}
			p, n, ok := split(name)
			if !ok {
				return nil, fmt.Errorf("file name is too long (cannot be split); not dumped")
			}
			prefix, name = p, n
		}
	case formatPosix:
		var recs string
		if len(name) > 100 {
			if p, n, ok := split(name); ok {
				prefix, name = p, n
			} else {
				recs += paxRecord("path", m.name)
				name = name[:100]
			}
		}
		if len(link) > 100 {
			recs += paxRecord("linkpath", link)
			link = link[:100]
		}
		if recs != "" {
			x := &member{name: paxName(m.name), typ: typePax, mode: 0o644, size: int64(len(recs)), mtime: m.mtime}
			hdr := header(x, x.name, "", "", formatPosix)
			out = append(out, hdr...)
			out = append(out, pad([]byte(recs))...)
		}
	}
	return append(out, header(m, name, link, prefix, format)...), nil
}

// header returns the one block of the header of m, with the name name, the
// link link and the prefix prefix of ustar.
func header(m *member, name, link, prefix, format string) []byte {
	b := make([]byte, blockSize)
	copy(b[0:100], name)
	mode, typ := m.mode, m.typ
	if format == formatOldGNU {
		// The format oldgnu holds the type of the file in the mode too,
		// as stat(2) gives it.
		mode |= typeBits(typ)
	}
	if format == formatV7 && typ == typeReg {
		typ = 0
	}
	octal(b[100:108], mode)
	octal(b[108:116], m.uid)
	octal(b[116:124], m.gid)
	octal(b[124:136], m.size)
	octal(b[136:148], m.mtime)
	b[156] = typ
	copy(b[157:257], link)
	switch format {
	case formatGNU, formatOldGNU:
		copy(b[257:265], "ustar  \x00")
	case formatUstar, formatPosix:
		copy(b[257:265], "ustar\x0000")
	}
	if format != formatV7 {
		copy(b[265:297], m.uname)
		copy(b[297:329], m.gname)
		if m.typ == typeChar || m.typ == typeBlock {
			octal(b[329:337], m.devMajor)
			octal(b[337:345], m.devMinor)
		}
		copy(b[345:500], prefix)
	}
	copy(b[148:156], "        ")
	sum := 0
	for _, c := range b {
		sum += int(c)
	}
	copy(b[148:156], fmt.Sprintf("%06o\x00 ", sum))
	return b
}

// octal writes n in octal into the field f, with zeros before it and a NUL
// after it. A number too large for the field is written in base 256, as
// GNU tar writes it.
func octal(f []byte, n int64) {
	s := strconv.FormatInt(n, 8)
	if n < 0 || len(s) > len(f)-1 {
		for i := len(f) - 1; i > 0; i-- {
			f[i] = byte(n)
			n >>= 8
		}
		f[0] = 0x80
		return
	}
	copy(f, strings.Repeat("0", len(f)-1-len(s))+s)
	f[len(f)-1] = 0
}

// typeBits returns the bits of the type of a file in a mode, for the
// type typ of a member.
func typeBits(typ byte) int64 {
	switch typ {
	case typeReg, typeLink:
		return 0o100000
	case typeSymlink:
		return 0o120000
	case typeChar:
		return 0o20000
	case typeBlock:
		return 0o60000
	case typeDir:
		return 0o40000
	case typeFifo:
		return 0o10000
	}
	return 0
}

// longBlocks returns the blocks of a GNU long name or long link name s.
func longBlocks(typ byte, s string) []byte {
	m := &member{name: "././@LongLink", typ: typ, mode: 0o644, size: int64(len(s) + 1), uname: "root", gname: "root"}
	out := header(m, m.name, "", "", formatGNU)
	return append(out, pad(append([]byte(s), 0))...)
}

// split splits the long name of ustar into a prefix of at most 155 bytes
// and a name of at most 100, at a slash.
func split(name string) (string, string, bool) {
	for i := len(name) - 1; i > 0; i-- {
		if name[i] != '/' {
			continue
		}
		if i <= 155 && len(name)-i-1 <= 100 && len(name)-i-1 > 0 {
			return name[:i], name[i+1:], true
		}
	}
	return "", "", false
}

// paxRecord returns the record key=value of a pax extended header, with
// its length first.
func paxRecord(key, value string) string {
	body := " " + key + "=" + value + "\n"
	n := len(body)
	for {
		s := strconv.Itoa(n) + body
		if len(s) == n {
			return s
		}
		n = len(s)
	}
}

// paxName returns the name of the extended header of the member name, as
// GNU tar names it: dir/PaxHeaders/base.
func paxName(name string) string {
	dir, base := "", strings.TrimSuffix(name, "/")
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		dir, base = base[:i+1], base[i+1:]
	}
	n := dir + "PaxHeaders/" + base
	if len(n) > 100 {
		n = n[:100]
	}
	return n
}

// pad returns b padded with zeros to a whole number of blocks.
func pad(b []byte) []byte {
	if r := len(b) % blockSize; r != 0 {
		b = append(b, make([]byte, blockSize-r)...)
	}
	return b
}
