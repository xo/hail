// Package arfile reads the archives of ar: the format of System V and GNU,
// the names of BSD, and thin archives. The applets ar, ranlib, nm, size and
// readelf share it. An archive can come from anyone, so each size has a
// bound.
package arfile

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"strconv"
	"strings"
)

// The marks of the format.
const (
	Magic     = "!<arch>\n"
	ThinMagic = "!<thin>\n"
	FileMagic = "`\n"
	HeaderLen = 60
)

// maxTable bounds the table of long names and the table of symbols, and
// maxInlineName the name of a member of BSD, so that a damaged size takes no
// memory.
const (
	maxTable      = 64 << 20
	maxInlineName = 64 << 10
)

// The errors of the format.
var (
	ErrFormat    = errors.New("file format not recognized")
	ErrMalformed = errors.New("malformed archive")
)

// Member is one member of an archive.
type Member struct {
	Name string
	Date int64
	UID  int
	GID  int
	Mode uint32
	Size int64

	// Data reads the bytes of the member. It is nil in a thin archive, whose
	// members are files beside the archive.
	Data io.ReaderAt
	// Start is where the header of the member starts, and Off where its
	// data starts.
	Start, Off int64
	// Cut is true when the archive ends before the data does.
	Cut bool
}

// Archive is an archive.
type Archive struct {
	// Thin is true for a thin archive.
	Thin    bool
	Members []*Member
	// index is the member that holds the table of symbols, or nil, and kind
	// the form of the table.
	index *Member
	kind  string
}

// Symbol is one entry of the table of symbols, which leads a linker to the
// member that defines a symbol.
type Symbol struct {
	Name string
	// Start is where the header of the member starts.
	Start int64
}

// Field returns the field of the header h from byte i to byte j, without
// the spaces after it.
func Field(h []byte, i, j int) string {
	return strings.TrimRight(string(h[i:j]), " ")
}

// Number returns the number in base base of a field, or 0 for a field
// that holds none, as strtol gives it.
func Number(s string, base int) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), base, 64)
	if err != nil {
		return 0
	}
	return n
}

// Is reports whether r starts as an archive.
func Is(r io.ReaderAt) bool {
	head := make([]byte, len(Magic))
	n, _ := r.ReadAt(head, 0)
	return n == len(head) && (string(head) == Magic || string(head) == ThinMagic)
}

// Read reads the headers of the archive r of the size size.
func Read(r io.ReaderAt, size int64) (*Archive, error) {
	head := make([]byte, len(Magic))
	if _, err := r.ReadAt(head, 0); err != nil && err != io.EOF {
		return nil, err
	}
	a := &Archive{}
	switch string(head) {
	case Magic:
	case ThinMagic:
		a.Thin = true
	default:
		return nil, ErrFormat
	}
	var table []byte
	h := make([]byte, HeaderLen)
	for off := int64(len(Magic)); off < size; {
		if size-off < HeaderLen {
			if len(a.Members) == 0 {
				return nil, ErrFormat
			}
			// ar takes a few bytes after the last member as the end.
			break
		}
		if _, err := r.ReadAt(h, off); err != nil && err != io.EOF {
			return nil, err
		}
		n, err := strconv.ParseInt(Field(h, 48, 58), 10, 64)
		if string(h[58:]) != FileMagic || err != nil || n < 0 {
			return nil, ErrMalformed
		}
		start := off + HeaderLen
		m := &Member{
			Date: Number(Field(h, 16, 28), 10),
			UID:  int(Number(Field(h, 28, 34), 10)),
			GID:  int(Number(Field(h, 34, 40), 10)),
			Mode: uint32(Number(Field(h, 40, 48), 8)),
			Size: n, Start: off, Off: start, Cut: n > size-start,
		}
		// stored is true when the data of the member is in the archive.
		stored := !a.Thin
		raw := Field(h, 0, 16)
		switch {
		case raw == "/" || raw == "/SYM64/" || strings.HasPrefix(raw, "__.SYMDEF"):
			// An archive of Windows has a second member "/", with the
			// same symbols in another form.
			if a.index == nil {
				m.Data = io.NewSectionReader(r, m.Off, min(n, size-start))
				a.index, a.kind = m, raw
			}
			m, stored = nil, true
		case raw == "//" || raw == "ARFILENAMES/":
			if m.Cut || n > maxTable {
				return nil, ErrMalformed
			}
			table = make([]byte, n)
			if _, err := r.ReadAt(table, start); err != nil && err != io.EOF {
				return nil, err
			}
			m, stored = nil, true
		case strings.HasPrefix(raw, "#1/"):
			// BSD keeps a long name at the start of the data.
			k := Number(raw[3:], 10)
			if k < 0 || k > n || k > maxInlineName || m.Cut {
				return nil, ErrMalformed
			}
			name := make([]byte, k)
			if _, err := r.ReadAt(name, start); err != nil && err != io.EOF {
				return nil, err
			}
			m.Name, _, _ = strings.Cut(string(name), "\x00")
			m.Off += k
			m.Size -= k
			if strings.HasPrefix(m.Name, "__.SYMDEF") {
				if a.index == nil {
					m.Data = io.NewSectionReader(r, m.Off, m.Size)
					a.index, a.kind = m, m.Name
				}
				m = nil
			}
		case len(raw) > 1 && raw[0] == '/' && raw[1] >= '0' && raw[1] <= '9':
			m.Name = longName(table, Number(raw[1:], 10))
		default:
			m.Name, _, _ = strings.Cut(raw, "/")
		}
		if m != nil {
			if stored {
				m.Data = io.NewSectionReader(r, m.Off, m.Size)
			}
			a.Members = append(a.Members, m)
		}
		if !stored {
			off = start
			continue
		}
		if n > size-start {
			break
		}
		off = start + n + n&1
	}
	return a, nil
}

// longName returns the name at off in the table of long names, or "" when
// off is outside it.
func longName(table []byte, off int64) string {
	if off < 0 || off >= int64(len(table)) {
		return ""
	}
	name, _, _ := bytes.Cut(table[off:min(int64(len(table)), off+maxInlineName)], []byte{'\n'})
	return strings.TrimSuffix(string(name), "/")
}

// HasIndex reports whether the archive has a table of symbols.
func (a *Archive) HasIndex() bool {
	return a.index != nil
}

// Wide reports whether the table of symbols has offsets of 64 bits.
func (a *Archive) Wide() bool {
	return a.kind == "/SYM64/"
}

// IndexSize returns the size of the table of symbols in bytes.
func (a *Archive) IndexSize() int64 {
	if a.index == nil {
		return 0
	}
	return a.index.Size
}

// Index returns the table of symbols. It has no entry when the archive has no
// such table.
func (a *Archive) Index() ([]Symbol, error) {
	m := a.index
	if m == nil {
		return nil, nil
	}
	if m.Cut || m.Size > maxTable {
		return nil, ErrMalformed
	}
	b := make([]byte, m.Size)
	if n, err := m.Data.ReadAt(b, 0); int64(n) != m.Size {
		return nil, err
	}
	if strings.HasPrefix(a.kind, "__.SYMDEF") {
		return bsdIndex(b)
	}
	width := 4
	number := func(b []byte) uint64 { return uint64(binary.BigEndian.Uint32(b)) }
	if a.kind == "/SYM64/" {
		width, number = 8, binary.BigEndian.Uint64
	}
	if len(b) < width {
		return nil, ErrMalformed
	}
	count := number(b)
	b = b[width:]
	if count > uint64(len(b)/width) {
		return nil, ErrMalformed
	}
	places, names := b[:int(count)*width], b[int(count)*width:]
	out := make([]Symbol, 0, count)
	for i := range int(count) {
		end := bytes.IndexByte(names[:min(len(names), maxInlineName)], 0)
		if end < 0 {
			return nil, ErrMalformed
		}
		out = append(out, Symbol{Name: string(names[:end]), Start: int64(number(places[i*width:]))})
		names = names[end+1:]
	}
	return out, nil
}

// bsdIndex reads the table of symbols of BSD and macOS: the size of the
// entries, the entries, and the names. Each entry holds the place of a name
// and the place of a member.
func bsdIndex(b []byte) ([]Symbol, error) {
	if len(b) < 4 {
		return nil, ErrMalformed
	}
	size := binary.LittleEndian.Uint32(b)
	b = b[4:]
	if uint64(size) > uint64(len(b)) || size%8 != 0 || len(b)-int(size) < 4 {
		return nil, ErrMalformed
	}
	entries, names := b[:size], b[size+4:]
	out := make([]Symbol, 0, size/8)
	for ; len(entries) > 0; entries = entries[8:] {
		at := binary.LittleEndian.Uint32(entries)
		if uint64(at) >= uint64(len(names)) {
			return nil, ErrMalformed
		}
		name := names[at:min(uint64(len(names)), uint64(at)+maxInlineName)]
		text, _, _ := bytes.Cut(name, []byte{0})
		out = append(out, Symbol{Name: string(text), Start: int64(binary.LittleEndian.Uint32(entries[4:]))})
	}
	return out, nil
}
