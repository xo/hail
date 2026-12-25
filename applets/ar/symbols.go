package ar

import (
	"encoding/binary"
	"io"
)

// The parts of the format ELF that symbols reads. The package debug/elf
// reads far more, and adds 140 KB to a build.
const (
	elfClass32     = 1
	elfClass64     = 2
	elfLittle      = 1
	elfBig         = 2
	elfSymbolTable = 2 // SHT_SYMTAB, the type of the table of symbols
	elfNoBits      = 8 // SHT_NOBITS, a section without data in the file
	elfUndefined   = 0 // SHN_UNDEF, the section of a symbol from elsewhere
	elfGlobal      = 1 // STB_GLOBAL
	elfWeak        = 2 // STB_WEAK
	// elfUnique is STB_GNU_UNIQUE, the binding of a symbol that one
	// process holds once.
	elfUnique = 10
)

// elfFile is an object file in the format ELF.
type elfFile struct {
	r     io.ReaderAt
	size  int64
	order binary.ByteOrder
	wide  bool
	// shoff is the place of the headers of the sections, shsize the size
	// of one, and shnum their number.
	shoff, shsize, shnum uint64
}

// elfSection is the header of a section.
type elfSection struct {
	kind, link   uint32
	offset, size uint64
}

// symbols returns the symbols that the object file r of the size size
// defines for a linker: the global, the weak and the common symbols of an
// ELF file, in the order of its table. It returns none for another file.
func symbols(r io.ReaderAt, size int64) []string {
	f, ok := openELF(r, size)
	if !ok {
		return nil
	}
	for i := range f.shnum {
		s, ok := f.section(i)
		if !ok {
			return nil
		}
		if s.kind == elfSymbolTable {
			return f.names(s)
		}
	}
	return nil
}

// openELF reads the header of the file r of the size size, or returns false
// when r is not a file in the format ELF.
func openELF(r io.ReaderAt, size int64) (*elfFile, bool) {
	f := &elfFile{r: r, size: size}
	ident, ok := f.read(0, 16)
	if !ok || string(ident[:4]) != "\x7fELF" || ident[6] != 1 {
		return nil, false
	}
	switch ident[4] {
	case elfClass32:
	case elfClass64:
		f.wide = true
	default:
		return nil, false
	}
	switch ident[5] {
	case elfLittle:
		f.order = binary.LittleEndian
	case elfBig:
		f.order = binary.BigEndian
	default:
		return nil, false
	}
	var want uint64
	if f.wide {
		h, ok := f.read(0, 64)
		if !ok {
			return nil, false
		}
		f.shoff = f.order.Uint64(h[40:])
		f.shsize, f.shnum = uint64(f.order.Uint16(h[58:])), uint64(f.order.Uint16(h[60:]))
		want = 64
	} else {
		h, ok := f.read(0, 52)
		if !ok {
			return nil, false
		}
		f.shoff = uint64(f.order.Uint32(h[32:]))
		f.shsize, f.shnum = uint64(f.order.Uint16(h[46:])), uint64(f.order.Uint16(h[48:]))
		want = 40
	}
	if f.shoff == 0 || f.shoff > uint64(size) || f.shsize < want {
		return nil, false
	}
	if f.shnum == 0 {
		// A file with 65280 sections or more has their number in the
		// size of the section 0.
		f.shnum = 1
		s, ok := f.section(0)
		if !ok {
			return nil, false
		}
		f.shnum = s.size
	}
	return f, true
}

// read returns n bytes of the file at the place off, or false when the file
// does not hold them.
func (f *elfFile) read(off, n uint64) ([]byte, bool) {
	size := uint64(f.size)
	if off > size || n > size-off {
		return nil, false
	}
	b := make([]byte, n)
	// ReadAt can return io.EOF with the last bytes of the file.
	if k, _ := f.r.ReadAt(b, int64(off)); uint64(k) != n {
		return nil, false
	}
	return b, true
}

// section returns the header of the section i.
func (f *elfFile) section(i uint64) (elfSection, bool) {
	if i >= f.shnum || i > uint64(f.size)/f.shsize {
		return elfSection{}, false
	}
	h, ok := f.read(f.shoff+i*f.shsize, f.shsize)
	if !ok {
		return elfSection{}, false
	}
	s := elfSection{kind: f.order.Uint32(h[4:])}
	if f.wide {
		s.offset, s.size, s.link = f.order.Uint64(h[24:]), f.order.Uint64(h[32:]), f.order.Uint32(h[40:])
	} else {
		s.offset, s.size, s.link = uint64(f.order.Uint32(h[16:])), uint64(f.order.Uint32(h[20:])), f.order.Uint32(h[24:])
	}
	return s, true
}

// data returns the data of the section s.
func (f *elfFile) data(s elfSection) ([]byte, bool) {
	if s.kind == elfNoBits {
		return nil, false
	}
	return f.read(s.offset, s.size)
}

// names returns the names of the symbols of the table s that a linker can
// use.
func (f *elfFile) names(s elfSection) []string {
	entry := 16
	if f.wide {
		entry = 24
	}
	table, ok := f.data(s)
	if !ok || len(table)%entry != 0 || s.link == 0 {
		return nil
	}
	strs, ok := f.section(uint64(s.link))
	if !ok {
		return nil
	}
	text, ok := f.data(strs)
	if !ok {
		return nil
	}
	var names []string
	// The first symbol of a table is empty.
	for i := entry; i < len(table); i += entry {
		e := table[i:]
		info, section := e[12], f.order.Uint16(e[14:])
		if f.wide {
			info, section = e[4], f.order.Uint16(e[6:])
		}
		switch info >> 4 {
		case elfGlobal, elfWeak, elfUnique:
		default:
			continue
		}
		if name := cString(text, f.order.Uint32(e)); section != elfUndefined && name != "" {
			names = append(names, name)
		}
	}
	return names
}

// cString returns the string of text at the place off, which ends before a
// zero byte. It returns "" when text holds no such string.
func cString(text []byte, off uint32) string {
	if uint64(off) >= uint64(len(text)) {
		return ""
	}
	for i := int(off); i < len(text); i++ {
		if text[i] == 0 {
			return string(text[off:i])
		}
	}
	return ""
}
