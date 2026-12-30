package objfile

import (
	"encoding/binary"
	"errors"
)

// The numbers of the format ELF that the reader and the applets use. They are
// in the specification of System V and in the supplements of the processors.
const (
	TypeRel  = 1
	TypeExec = 2
	TypeDyn  = 3
	TypeCore = 4

	SectionNull      = 0
	SectionProgbits  = 1
	SectionSymtab    = 2
	SectionStrtab    = 3
	SectionRela      = 4
	SectionHash      = 5
	SectionDynamic   = 6
	SectionNote      = 7
	SectionNobits    = 8
	SectionRel       = 9
	SectionDynsym    = 11
	SectionGroup     = 17
	SectionExtIndex  = 18
	SectionRelr      = 19
	SectionGNUHash   = 0x6ffffff6
	SectionVerdef    = 0x6ffffffd
	SectionVerneed   = 0x6ffffffe
	SectionVersym    = 0x6fffffff
	SectionLowProc   = 0x70000000
	SectionARMAttrs  = 0x70000003
	SectionMIPSRegs  = 0x70000006
	SectionMIPSFlags = 0x7000002a

	FlagWrite      = 0x1
	FlagAlloc      = 0x2
	FlagExec       = 0x4
	FlagMerge      = 0x10
	FlagStrings    = 0x20
	FlagInfo       = 0x40
	FlagTLS        = 0x400
	FlagCompressed = 0x800

	IndexUndef     = 0
	IndexLow       = 0xff00
	IndexAbs       = 0xfff1
	IndexCommon    = 0xfff2
	IndexExtension = 0xffff

	BindLocal  = 0
	BindGlobal = 1
	BindWeak   = 2
	BindUnique = 10

	SymNone    = 0
	SymObject  = 1
	SymFunc    = 2
	SymSection = 3
	SymFile    = 4
	SymCommon  = 5
	SymTLS     = 6
	SymIFunc   = 10

	SegmentLoad    = 1
	SegmentDynamic = 2
	SegmentInterp  = 3
	SegmentNote    = 4
	SegmentPhdr    = 6
	SegmentTLS     = 7

	Machine386       = 3
	MachineMIPS      = 8
	MachinePPC       = 20
	MachinePPC64     = 21
	MachineS390      = 22
	MachineARM       = 40
	MachineX8664     = 62
	MachineAArch64   = 183
	MachineRISCV     = 243
	MachineBPF       = 247
	MachineLoongArch = 258
	MachineSPARC     = 2
	MachineSPARC32   = 18
	MachineSPARCV9   = 43
)

// ELF is a file in the format ELF.
type ELF struct {
	Source
	Ident [16]byte
	// Wide is true for a file of 64 bits.
	Wide  bool
	Order binary.ByteOrder

	// These fields are those of the header.
	Type, Machine              uint16
	Version                    uint32
	Entry, ProgOff, SectOff    uint64
	Flags                      uint32
	HeaderSize                 uint16
	ProgSize, ProgNum          uint16
	SectSize, SectNum, StrSect uint16

	// Count and StrIndex are the number of sections and the section of
	// their names, also for a file with more than 65279 sections.
	Count, StrIndex uint64
	// Segs is the number of segments, also for a file with more than 65534.
	Segs     uint64
	Sections []ELFSection
	Segments []ELFSegment
}

// ELFSection is the header of a section.
type ELFSection struct {
	// Name is the name. NameOK is false when the file has none for it.
	Name   string
	NameOK bool

	NameOff, Type         uint32
	Flags, Addr, Off, Len uint64
	Link, Info            uint32
	Align, Entry          uint64
}

// ELFSegment is the header of a segment.
type ELFSegment struct {
	Type, Flags              uint32
	Off, VAddr, PAddr        uint64
	FileLen, MemLen, Aligned uint64
}

// ELFSymbol is one entry of a table of symbols.
type ELFSymbol struct {
	NameOff     uint32
	Info, Other byte
	// Section is the index of the section. Raw is the index as the entry
	// holds it, which is IndexExtension when another table holds the index.
	Section     uint32
	Raw         uint16
	Value, Size uint64
}

// Bind returns the binding of the symbol.
func (s ELFSymbol) Bind() byte { return s.Info >> 4 }

// Kind returns the type of the symbol.
func (s ELFSymbol) Kind() byte { return s.Info & 15 }

// Reserved reports whether the index of the section is one of the reserved
// numbers, such as IndexAbs.
func (s ELFSymbol) Reserved() bool {
	return s.Raw >= IndexLow && s.Raw != IndexExtension
}

// IsELF reports whether src starts as a file in the format ELF.
func IsELF(src Source) bool {
	b := src.Upto(0, 4)
	return string(b) == "\x7fELF"
}

// The errors of the two tables of headers.
var (
	ErrSections = errors.New("bad section headers")
	ErrSegments = errors.New("bad program headers")
)

// NewELF reads the header of the file src, and no more.
func NewELF(src Source) (*ELF, error) {
	id, err := src.Bytes(0, 16)
	if err != nil || string(id[:4]) != "\x7fELF" {
		return nil, ErrFormat
	}
	f := &ELF{Source: src, Ident: [16]byte(id), Wide: id[4] == 2, Order: binary.LittleEndian}
	if id[5] == 2 {
		f.Order = binary.BigEndian
	}
	size := uint64(52)
	if f.Wide {
		size = 64
	}
	h, err := src.Bytes(0, size)
	if err != nil {
		return nil, ErrCut
	}
	o := f.Order
	f.Type, f.Machine, f.Version = o.Uint16(h[16:]), o.Uint16(h[18:]), o.Uint32(h[20:])
	if f.Wide {
		f.Entry, f.ProgOff, f.SectOff = o.Uint64(h[24:]), o.Uint64(h[32:]), o.Uint64(h[40:])
		h = h[48:]
	} else {
		f.Entry, f.ProgOff, f.SectOff = uint64(o.Uint32(h[24:])), uint64(o.Uint32(h[28:])), uint64(o.Uint32(h[32:]))
		h = h[36:]
	}
	f.Flags = o.Uint32(h)
	f.HeaderSize, f.ProgSize, f.ProgNum = o.Uint16(h[4:]), o.Uint16(h[6:]), o.Uint16(h[8:])
	f.SectSize, f.SectNum, f.StrSect = o.Uint16(h[10:]), o.Uint16(h[12:]), o.Uint16(h[14:])
	f.Count, f.StrIndex, f.Segs = uint64(f.SectNum), uint64(f.StrSect), uint64(f.ProgNum)
	return f, nil
}

// Unit returns the size of an address, 4 or 8.
func (f *ELF) Unit() uint64 {
	if f.Wide {
		return 8
	}
	return 4
}

// Word reads an address or an offset at the start of b, of the size that
// Unit gives.
func (f *ELF) Word(b []byte) uint64 {
	if f.Wide {
		return f.Order.Uint64(b)
	}
	return uint64(f.Order.Uint32(b))
}

// LoadSections reads the headers of the sections and their names. After an
// error, Sections is empty.
func (f *ELF) LoadSections() error {
	if f.SectOff == 0 {
		return nil
	}
	want := uint64(40)
	if f.Wide {
		want = 64
	}
	if uint64(f.SectSize) != want {
		return ErrSections
	}
	b, err := f.Bytes(f.SectOff, want)
	switch {
	case err != nil && f.SectNum == 0:
		return nil
	case err != nil:
		return ErrSections
	}
	// Large counts are in the first header, which holds nothing else.
	first := f.section(b)
	if f.SectNum == 0 {
		f.Count = first.Len
	}
	if f.StrSect == IndexExtension {
		f.StrIndex = uint64(first.Link)
	}
	if f.ProgNum == 0xffff && first.Info != 0 {
		f.Segs = uint64(first.Info)
	}
	if f.Count > (f.Size()-f.SectOff)/want {
		return ErrSections
	}
	b, err = f.Bytes(f.SectOff, f.Count*want)
	if err != nil {
		return ErrSections
	}
	f.Sections = make([]ELFSection, f.Count)
	for i := range f.Sections {
		f.Sections[i] = f.section(b[uint64(i)*want:])
	}
	if f.StrIndex == 0 || f.StrIndex >= f.Count {
		return nil
	}
	b, err = f.Data(int(f.StrIndex))
	if err != nil {
		return nil
	}
	names := string(b)
	for i := range f.Sections {
		s := &f.Sections[i]
		s.Name, s.NameOK = cString(names, uint64(s.NameOff))
	}
	return nil
}

// section reads one header of a section.
func (f *ELF) section(b []byte) ELFSection {
	o := f.Order
	s := ELFSection{NameOff: o.Uint32(b), Type: o.Uint32(b[4:])}
	if f.Wide {
		s.Flags, s.Addr, s.Off, s.Len = o.Uint64(b[8:]), o.Uint64(b[16:]), o.Uint64(b[24:]), o.Uint64(b[32:])
		s.Link, s.Info, s.Align, s.Entry = o.Uint32(b[40:]), o.Uint32(b[44:]), o.Uint64(b[48:]), o.Uint64(b[56:])
		return s
	}
	s.Flags, s.Addr, s.Off, s.Len = uint64(o.Uint32(b[8:])), uint64(o.Uint32(b[12:])), uint64(o.Uint32(b[16:])), uint64(o.Uint32(b[20:]))
	s.Link, s.Info, s.Align, s.Entry = o.Uint32(b[24:]), o.Uint32(b[28:]), uint64(o.Uint32(b[32:])), uint64(o.Uint32(b[36:]))
	return s
}

// LoadSegments reads the headers of the segments. After an error, Segments is
// empty.
func (f *ELF) LoadSegments() error {
	if f.ProgOff == 0 || f.Segs == 0 {
		return nil
	}
	want := uint64(32)
	if f.Wide {
		want = 56
	}
	if uint64(f.ProgSize) != want || f.ProgOff > f.Size() || f.Segs > (f.Size()-f.ProgOff)/want {
		return ErrSegments
	}
	b, err := f.Bytes(f.ProgOff, f.Segs*want)
	if err != nil {
		return ErrSegments
	}
	o := f.Order
	f.Segments = make([]ELFSegment, f.Segs)
	for i := range f.Segments {
		h, s := b[uint64(i)*want:], &f.Segments[i]
		s.Type = o.Uint32(h)
		if f.Wide {
			s.Flags = o.Uint32(h[4:])
			s.Off, s.VAddr, s.PAddr = o.Uint64(h[8:]), o.Uint64(h[16:]), o.Uint64(h[24:])
			s.FileLen, s.MemLen, s.Aligned = o.Uint64(h[32:]), o.Uint64(h[40:]), o.Uint64(h[48:])
			continue
		}
		s.Off, s.VAddr, s.PAddr = uint64(o.Uint32(h[4:])), uint64(o.Uint32(h[8:])), uint64(o.Uint32(h[12:]))
		s.FileLen, s.MemLen = uint64(o.Uint32(h[16:])), uint64(o.Uint32(h[20:]))
		s.Flags, s.Aligned = o.Uint32(h[24:]), uint64(o.Uint32(h[28:]))
	}
	return nil
}

// Data returns the bytes of the section i as the file holds them.
func (f *ELF) Data(i int) ([]byte, error) {
	if i < 0 || i >= len(f.Sections) {
		return nil, ErrBad
	}
	s := &f.Sections[i]
	if s.Type == SectionNobits {
		return nil, nil
	}
	return f.Bytes(s.Off, s.Len)
}

// Strings returns the table of strings of the section that the section i
// links to.
func (f *ELF) Strings(i int) (string, error) {
	link := int(f.Sections[i].Link)
	if link == 0 || link >= len(f.Sections) {
		return "", ErrBad
	}
	b, err := f.Data(link)
	return string(b), err
}

// SymbolSize returns the size of an entry of a table of symbols.
func (f *ELF) SymbolSize() uint64 {
	if f.Wide {
		return 24
	}
	return 16
}

// Symbols returns the entries of the table of symbols in the section i.
func (f *ELF) Symbols(i int) ([]ELFSymbol, error) {
	b, err := f.Data(i)
	if err != nil {
		return nil, err
	}
	syms := f.ParseSymbols(b)
	for j := range f.Sections {
		s := &f.Sections[j]
		if s.Type != SectionExtIndex || int(s.Link) != i {
			continue
		}
		ext, err := f.Data(j)
		if err != nil {
			break
		}
		for k := range syms {
			if syms[k].Raw == IndexExtension && len(ext) >= k*4+4 {
				syms[k].Section = f.Order.Uint32(ext[k*4:])
			}
		}
		break
	}
	return syms, nil
}

// ParseSymbols returns the entries of symbols in b.
func (f *ELF) ParseSymbols(b []byte) []ELFSymbol {
	size, o := int(f.SymbolSize()), f.Order
	syms := make([]ELFSymbol, len(b)/size)
	for k := range syms {
		e, s := b[k*size:], &syms[k]
		s.NameOff = o.Uint32(e)
		if f.Wide {
			s.Info, s.Other, s.Raw = e[4], e[5], o.Uint16(e[6:])
			s.Value, s.Size = o.Uint64(e[8:]), o.Uint64(e[16:])
		} else {
			s.Value, s.Size = uint64(o.Uint32(e[4:])), uint64(o.Uint32(e[8:]))
			s.Info, s.Other, s.Raw = e[12], e[13], o.Uint16(e[14:])
		}
		s.Section = uint32(s.Raw)
	}
	return syms
}

// Text returns the string at the place off of the table b, or false when the
// table does not hold it.
func Text(b string, off uint64) (string, bool) {
	return cString(b, off)
}

// Find returns the index of the first section of the type kind, or -1.
func (f *ELF) Find(kind uint32) int {
	for i := range f.Sections {
		if f.Sections[i].Type == kind {
			return i
		}
	}
	return -1
}
