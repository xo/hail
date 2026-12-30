package objfile

import (
	"encoding/binary"
	"strconv"
	"strings"
)

// The numbers of the format PE and COFF that the reader uses. They are in the
// specification of Microsoft.
const (
	coffCode      = 0x20
	coffData      = 0x40
	coffZero      = 0x80
	coffInfo      = 0x200
	coffRemove    = 0x800
	coffDiscard   = 0x02000000
	coffExecute   = 0x20000000
	coffWrite     = 0x80000000
	coffExternal  = 2
	coffStatic    = 3
	coffLabel     = 6
	coffFunction  = 101
	coffFileName  = 103
	coffSection   = 104
	coffWeak      = 105
	coffDebugSect = -2
)

// coffMachines holds the processors whose files the reader takes, and whether
// each is one of 64 bits.
var coffMachines = map[uint16]bool{
	0x014c: false, 0x8664: true, 0x01c0: false, 0x01c2: false, 0x01c4: false,
	0xaa64: true, 0xa641: true, 0xa64e: true, 0x6264: true, 0x5064: true, 0x5032: false,
	0x0200: true,
}

// bigClass is the identifier of an object file with 32 bits for the number of
// a section.
const bigClass = "\xc7\xa1\xba\xd1\xee\xba\xa9\x4b\xaf\x20\xfa\xf6\x6a\xa4\xdc\xb8"

// coff is a file in the format PE or COFF.
type coff struct {
	Source
	sections []Section
	symOff   uint64
	symNum   uint64
	// big is true for a file with 32 bits for the number of a section.
	big  bool
	strs string
}

// openCOFF reads the headers of src, a program of Windows or an object file.
func openCOFF(src Source) (*File, error) {
	o := binary.LittleEndian
	var at, base uint64
	image := false
	if h := src.Upto(0, 64); len(h) == 64 && h[0] == 'M' && h[1] == 'Z' {
		at = uint64(o.Uint32(h[60:]))
		if string(src.Upto(at, 4)) != "PE\x00\x00" {
			return nil, ErrFormat
		}
		at += 4
		image = true
	}
	h := src.Upto(at, 20)
	if len(h) < 20 {
		return nil, ErrFormat
	}
	c := &coff{Source: src}
	machine := o.Uint16(h)
	var count, optional uint64
	if big := src.Upto(0, 56); !image && machine == 0 && o.Uint16(h[2:]) == 0xffff && len(big) == 56 && string(big[12:28]) == bigClass {
		c.big = true
		machine, count = o.Uint16(big[6:]), uint64(o.Uint32(big[44:]))
		c.symOff, c.symNum = uint64(o.Uint32(big[48:])), uint64(o.Uint32(big[52:]))
		at += 56
	} else {
		count, optional = uint64(o.Uint16(h[2:])), uint64(o.Uint16(h[16:]))
		c.symOff, c.symNum = uint64(o.Uint32(h[8:])), uint64(o.Uint32(h[12:]))
		at += 20
	}
	wide, ok := coffMachines[machine]
	if !ok {
		return nil, ErrFormat
	}
	if image {
		opt := src.Upto(at, min(optional, 32))
		if len(opt) < 32 {
			return nil, ErrFormat
		}
		switch o.Uint16(opt) {
		case 0x10b:
			base = uint64(o.Uint32(opt[28:]))
		case 0x20b:
			base = o.Uint64(opt[24:])
		default:
			return nil, ErrFormat
		}
	}
	at += optional
	b, err := src.Bytes(at, count*40)
	if err != nil {
		return nil, ErrFormat
	}
	size := uint64(18)
	if c.big {
		size = 20
	}
	// A program without symbols can still have the names of its sections.
	if c.symOff > 0 {
		if c.symOff > src.size || c.symNum > (src.size-c.symOff)/size {
			return nil, ErrFormat
		}
		end := c.symOff + c.symNum*size
		if n := src.Upto(end, 4); len(n) == 4 {
			// The size of the table counts its own four bytes.
			c.strs = string(src.Upto(end, uint64(o.Uint32(n))))
		}
	}
	for ; len(b) > 0; b = b[40:] {
		c.sections = append(c.sections, c.section(b, base, image))
	}
	f := &File{Digits: 8, Sized: true, Sections: c.sections, symbols: c.symbols}
	if wide {
		f.Digits = 16
	}
	return f, nil
}

// section reads the header b of a section.
func (c *coff) section(b []byte, base uint64, image bool) Section {
	o := binary.LittleEndian
	s := Section{Name: fixed(b[:8])}
	// A long name is in the table of strings, at the place after "/".
	if digits, ok := strings.CutPrefix(s.Name, "/"); ok {
		if at, err := strconv.ParseUint(digits, 10, 32); err == nil {
			if name, ok := cString(c.strs, at); ok {
				s.Name = name
			}
		}
	}
	virtual, raw := uint64(o.Uint32(b[8:])), uint64(o.Uint32(b[16:]))
	ch := o.Uint32(b[36:])
	s.Size = raw
	if image {
		s.Addr = base + uint64(o.Uint32(b[12:]))
		// The file holds whole blocks of a section. The other size says how
		// much of them it uses.
		if virtual != 0 && (virtual < raw || raw == 0 && ch&coffZero != 0) {
			s.Size = virtual
		}
	}
	if ch&coffWrite == 0 {
		s.Flags |= ReadOnly
	}
	// A section of zeros in an object file has a size and no place in it.
	if ch&coffZero == 0 || o.Uint32(b[20:]) != 0 && raw != 0 {
		s.Flags |= Contents
	}
	if ch&(coffCode|coffExecute) != 0 {
		s.Flags |= Code
	}
	if ch&(coffCode|coffData|coffZero) != 0 && ch&coffDiscard == 0 {
		s.Flags |= Alloc
	}
	switch {
	case coffDebug(s.Name) && ch&coffRemove == 0:
		s.Flags |= Debug
		if ch&coffData != 0 && ch&coffZero == 0 {
			s.Flags &^= Alloc
		}
	case ch&coffInfo != 0 && image:
		s.Flags |= Debug
	case ch&coffData != 0:
		s.Flags |= Data
	}
	if ch&(coffInfo|coffRemove) != 0 {
		s.Flags &^= Alloc
	}
	return s
}

// coffDebug reports whether only a debugger reads the section with the name
// name.
func coffDebug(name string) bool {
	for _, n := range [...]string{".debug", ".zdebug", ".stab", ".gnu.linkonce.wi.", ".gnu.linkonce.wt.", ".gnu.debuglto_.debug_"} {
		if strings.HasPrefix(name, n) {
			return true
		}
	}
	return false
}

// symbols returns the symbols of the file.
func (c *coff) symbols(dynamic bool) ([]Symbol, error) {
	if dynamic || c.symNum == 0 || c.symOff == 0 {
		return nil, ErrNoTable
	}
	o, size := binary.LittleEndian, uint64(18)
	if c.big {
		size = 20
	}
	b, err := c.Bytes(c.symOff, c.symNum*size)
	if err != nil {
		return nil, err
	}
	var out []Symbol
	for uint64(len(b)) >= size {
		e := b[:size]
		var s Symbol
		if o.Uint32(e) == 0 {
			s.Name, _ = cString(c.strs, uint64(o.Uint32(e[4:])))
		} else {
			s.Name = fixed(e[:8])
		}
		s.Value = uint64(o.Uint32(e[8:]))
		sect := int32(int16(o.Uint16(e[12:])))
		rest := e[14:]
		if c.big {
			sect, rest = int32(o.Uint32(e[12:])), e[16:]
		}
		kind, storage, more := o.Uint16(rest), rest[2], uint64(rest[3])
		c.classify(&s, sect, kind, storage)
		b = b[size:]
		// The entries after a symbol hold more about it.
		if more*size > uint64(len(b)) {
			more = uint64(len(b)) / size
		}
		if storage == coffExternal && s.Type == "Function" && more > 0 {
			s.Size = uint64(o.Uint32(b[4:]))
		}
		if storage == coffFileName && more > 0 {
			s.Name = c.fileName(b[:more*size])
		}
		b = b[more*size:]
		out = append(out, s)
	}
	return out, nil
}

// fileName returns the name of a source file, which the entries b after its
// symbol hold.
func (c *coff) fileName(b []byte) string {
	if o := binary.LittleEndian; o.Uint32(b) == 0 {
		if name, ok := cString(c.strs, uint64(o.Uint32(b[4:]))); ok && o.Uint32(b[4:]) != 0 {
			return name
		}
	}
	return fixed(b)
}

// classify sets the class and the section of the symbol s.
func (c *coff) classify(s *Symbol, sect int32, kind uint16, storage byte) {
	s.Type = "None"
	if kind&0x30 == 0x20 {
		s.Type = "Function"
	}
	s.Global = storage == coffExternal
	s.Weak = storage == coffWeak
	switch {
	case storage == coffFileName, storage == coffFunction, sect == coffDebugSect:
		s.Debug = true
	}
	var letter byte
	switch {
	case sect == 0 && s.Weak:
		s.Undefined, s.Section, s.Class = true, "*UND*", 'w'
		return
	case sect == 0 && s.Global && s.Value != 0:
		s.Common, s.Section, s.Class, s.Size = true, "*COM*", 'C', s.Value
		return
	case sect == 0:
		s.Undefined, s.Section, s.Class = true, "*UND*", 'U'
		return
	case sect == coffDebugSect:
		s.Section, letter = "*DEBUG*", '?'
	case sect < 0 || int64(sect) > int64(len(c.sections)):
		s.Section, letter = "*ABS*", 'a'
	default:
		x := c.sections[sect-1]
		s.Section, letter = x.Name, class(x.Name, x.Flags, special[:])
		s.Value += x.Addr
		s.Sect, s.Start, s.End = int(sect), x.Addr, x.Addr+x.Size
	}
	switch {
	case s.Weak:
		letter = 'W'
	case s.Global:
		letter = upper(letter)
	}
	s.Class = letter
}
