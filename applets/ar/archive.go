package ar

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/xo/hail/vfs"
)

// The marks of the format.
const (
	magic     = "!<arch>\n"
	thinMagic = "!<thin>\n"
	fileMagic = "`\n"
	headerLen = 60
)

// maxShort is the length of the longest name that fits a header, which
// keeps one byte for the "/" at the end of the name.
const maxShort = 15

// maxTable bounds the table of long names, and maxInlineName the name of
// a member of BSD, so that a damaged size takes no memory.
const (
	maxTable      = 64 << 20
	maxInlineName = 64 << 10
)

// The errors of the format.
var (
	errFormat    = errors.New("file format not recognized")
	errMalformed = errors.New("malformed archive")
	errThin      = errors.New("thin archives are not supported")
	errTooLarge  = errors.New("the archive is too large for a symbol table of 32 bits")
)

// member is one member of an archive, or a file that goes into one.
type member struct {
	name string
	date int64
	uid  int
	gid  int
	mode uint32
	size int64

	// data reads the bytes of a member of the archive that ar read.
	data io.ReaderAt
	// file is the path of a file to add, or "" for a member of the
	// archive that ar read.
	file string
	// off is where the data starts in the archive that ar read.
	off int64
	// cut is true when the archive ends before the data does.
	cut bool
}

// field returns the field of the header h from byte i to byte j, without
// the spaces after it.
func field(h []byte, i, j int) string {
	return strings.TrimRight(string(h[i:j]), " ")
}

// number returns the number in base base of a field, or 0 for a field
// that holds none, as strtol gives it.
func number(s string, base int) int64 {
	n, err := strconv.ParseInt(strings.TrimSpace(s), base, 64)
	if err != nil {
		return 0
	}
	return n
}

// readArchive reads the headers of the archive r of the size size.
func readArchive(r io.ReaderAt, size int64) ([]*member, error) {
	head := make([]byte, len(magic))
	if _, err := r.ReadAt(head, 0); err != nil && err != io.EOF {
		return nil, err
	}
	switch string(head) {
	case magic:
	case thinMagic:
		return nil, errThin
	default:
		return nil, errFormat
	}
	var members []*member
	var table []byte
	h := make([]byte, headerLen)
	for off := int64(len(magic)); off < size; {
		if size-off < headerLen {
			if len(members) == 0 {
				return nil, errFormat
			}
			// ar takes a few bytes after the last member as the end.
			break
		}
		if _, err := r.ReadAt(h, off); err != nil && err != io.EOF {
			return nil, err
		}
		n, err := strconv.ParseInt(field(h, 48, 58), 10, 64)
		if string(h[58:]) != fileMagic || err != nil || n < 0 {
			return nil, errMalformed
		}
		start := off + headerLen
		m := &member{
			date: number(field(h, 16, 28), 10),
			uid:  int(number(field(h, 28, 34), 10)),
			gid:  int(number(field(h, 34, 40), 10)),
			mode: uint32(number(field(h, 40, 48), 8)),
			size: n, off: start, cut: n > size-start,
		}
		raw := field(h, 0, 16)
		switch {
		case raw == "/" || raw == "/SYM64/" || strings.HasPrefix(raw, "__.SYMDEF"):
			// The symbol table. ar makes a new one when it writes.
			m = nil
		case raw == "//" || raw == "ARFILENAMES/":
			if m.cut || n > maxTable {
				return nil, errMalformed
			}
			table = make([]byte, n)
			if _, err := r.ReadAt(table, start); err != nil && err != io.EOF {
				return nil, err
			}
			m = nil
		case strings.HasPrefix(raw, "#1/"):
			// BSD keeps a long name at the start of the data.
			k := number(raw[3:], 10)
			if k < 0 || k > n || k > maxInlineName || m.cut {
				return nil, errMalformed
			}
			name := make([]byte, k)
			if _, err := r.ReadAt(name, start); err != nil && err != io.EOF {
				return nil, err
			}
			m.name, _, _ = strings.Cut(string(name), "\x00")
			m.off += k
			m.size -= k
		case len(raw) > 1 && raw[0] == '/' && raw[1] >= '0' && raw[1] <= '9':
			m.name = longName(table, number(raw[1:], 10))
		default:
			m.name, _, _ = strings.Cut(raw, "/")
		}
		if m != nil {
			m.data = io.NewSectionReader(r, m.off, m.size)
			members = append(members, m)
		}
		if n > size-start {
			break
		}
		off = start + n + n&1
	}
	return members, nil
}

// longName returns the name at off in the table of long names, or "" when
// off is outside it.
func longName(table []byte, off int64) string {
	if off < 0 || off >= int64(len(table)) {
		return ""
	}
	name, _, _ := strings.Cut(string(table[off:]), "\n")
	return strings.TrimSuffix(name, "/")
}

// header returns the header of a member with the field name name.
func header(name string, date int64, uid, gid int, mode uint32, size int64) string {
	return fmt.Sprintf("%-16.16s%-12.12s%-6.6s%-6.6s%-8.8s%-10d%s", name, strconv.FormatInt(date, 10),
		strconv.Itoa(uid), strconv.Itoa(gid), strconv.FormatUint(uint64(mode), 8), size, fileMagic)
}

// layout holds the tables of an archive that ar writes.
type layout struct {
	fields []string
	names  string
}

// newLayout gives each member its name in its header, and puts the long
// names in a table.
func newLayout(members []*member) layout {
	var l layout
	var b strings.Builder
	for _, m := range members {
		if len(m.name) <= maxShort {
			l.fields = append(l.fields, m.name+"/")
			continue
		}
		l.fields = append(l.fields, "/"+strconv.Itoa(b.Len()))
		b.WriteString(m.name + "/\n")
	}
	if b.Len()%2 != 0 {
		b.WriteByte('\n')
	}
	l.names = b.String()
	return l
}

// writeArchive writes the members to w. open gives the data of a member.
// symbols is true for an archive with a symbol table, whose date is date.
func writeArchive(w io.Writer, members []*member, symbols bool, date int64, open func(*member) (io.ReaderAt, func(), error)) error {
	l := newLayout(members)
	bw := bufio.NewWriterSize(w, 64*1024)
	bw.WriteString(magic)
	if symbols {
		index, err := symbolTable(members, l, date, open)
		if err != nil {
			return err
		}
		bw.WriteString(index)
	}
	if l.names != "" {
		fmt.Fprintf(bw, "%-48s%-10d%s%s", "//", len(l.names), fileMagic, l.names)
	}
	for i, m := range members {
		r, closeIt, err := open(m)
		if err != nil {
			return err
		}
		bw.WriteString(header(l.fields[i], m.date, m.uid, m.gid, m.mode, m.size))
		n, err := io.Copy(bw, io.NewSectionReader(r, 0, m.size))
		closeIt()
		if err != nil {
			return err
		}
		if n != m.size {
			return &readError{m, io.ErrUnexpectedEOF}
		}
		if m.size%2 != 0 {
			bw.WriteByte('\n')
		}
	}
	return bw.Flush()
}

// readError is an error of a read of a file that ar adds.
type readError struct {
	m   *member
	err error
}

func (e *readError) Error() string {
	return "reading " + e.m.file + ": " + e.err.Error()
}

func (e *readError) Unwrap() error {
	return e.err
}

// symbolTable returns the member "/" of the archive, which gives a linker
// the member of each symbol, or "" when no member defines one.
func symbolTable(members []*member, l layout, date int64, open func(*member) (io.ReaderAt, func(), error)) (string, error) {
	var owners []int
	var names strings.Builder
	for i, m := range members {
		r, closeIt, err := open(m)
		if err != nil {
			return "", err
		}
		for _, s := range symbols(r, m.size) {
			owners = append(owners, i)
			names.WriteString(s + "\x00")
		}
		closeIt()
	}
	if len(owners) == 0 {
		return "", nil
	}
	if names.Len()%2 != 0 {
		names.WriteByte(0)
	}
	size := int64(4 + 4*len(owners) + names.Len())
	off := int64(len(magic)) + headerLen + size
	if l.names != "" {
		off += headerLen + int64(len(l.names))
	}
	starts := make([]int64, len(members))
	for i, m := range members {
		starts[i] = off
		off += headerLen + m.size + m.size&1
	}
	if off > 1<<32-1 {
		return "", errTooLarge
	}
	buf := []byte(header("/", date, 0, 0, 0, size))
	buf = binary.BigEndian.AppendUint32(buf, uint32(len(owners)))
	for _, i := range owners {
		buf = binary.BigEndian.AppendUint32(buf, uint32(starts[i]))
	}
	return string(buf) + names.String(), nil
}

// readerAt returns a reader of the file f at any offset. It reads a file
// that gives none into memory.
func readerAt(f vfs.File) (io.ReaderAt, error) {
	if r, ok := f.(io.ReaderAt); ok {
		return r, nil
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	return strings.NewReader(string(b)), nil
}
