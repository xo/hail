package objfile

import (
	"errors"
	"fmt"
	"strings"
)

// ErrNoTable is the error of a file without a table of symbols.
var ErrNoTable = errors.New("no symbols")

// openELF reads the headers of the ELF file src.
func openELF(src Source) (*File, error) {
	e, err := NewELF(src)
	if err != nil || e.Ident[4] != 1 && e.Ident[4] != 2 || e.Ident[5] != 1 && e.Ident[5] != 2 || e.Ident[6] != 1 {
		return nil, ErrFormat
	}
	if e.LoadSections() != nil || e.LoadSegments() != nil || !e.whole() {
		return nil, ErrFormat
	}
	f := &File{Digits: 8, Sized: true, ELF: true}
	if e.Wide {
		f.Digits = 16
	}
	v := &elfView{ELF: e}
	for i := range e.Sections {
		v.flags = append(v.flags, elfFlags(&e.Sections[i]))
	}
	done := make([]bool, len(e.Sections))
	add := func(i int) {
		if s := &e.Sections[i]; !done[i] && v.shows(i) {
			f.Sections = append(f.Sections, Section{Name: s.Name, Addr: s.Addr, Size: s.Len, Flags: v.flags[i]})
		}
		done[i] = true
		f.Cut = f.Cut || e.beyond(&e.Sections[i])
	}
	for i := range e.Sections {
		// A table of relocations comes after the table of its symbols.
		s := &e.Sections[i]
		if j := int(s.Link); (s.Type == SectionRel || s.Type == SectionRela) && j < len(e.Sections) && e.Sections[j].Type == SectionDynsym {
			add(j)
		}
		add(i)
	}
	f.symbols = v.symbols
	return f, nil
}

// beyond reports whether the bytes of the section s pass the end of the file.
func (f *ELF) beyond(s *ELFSection) bool {
	return s.Type != SectionNobits && s.Type != SectionNull && (s.Off > f.Size() || s.Len > f.Size()-s.Off)
}

// whole reports whether the headers of the sections agree with the file. A
// file that is cut or broken gives no answer, because its sizes and symbols
// can be wrong.
func (f *ELF) whole() bool {
	n := uint64(len(f.Sections))
	if n == 0 {
		return f.SectOff == 0
	}
	if f.StrIndex != 0 && (f.StrIndex >= n || f.Sections[f.StrIndex].Type != SectionStrtab) {
		return false
	}
	for i := range f.Sections {
		s := &f.Sections[i]
		if s.Type == SectionNull {
			continue
		}
		if f.StrIndex != 0 && !s.NameOK || uint64(s.Link) >= n {
			return false
		}
		if s.Type == SectionStrtab && f.beyond(s) {
			return false
		}
		size := 2 * f.Unit()
		switch s.Type {
		case SectionRela:
			size += f.Unit()
		case SectionRel:
		default:
			continue
		}
		if uint64(s.Info) >= n || s.Entry != size {
			return false
		}
	}
	return true
}

// elfView gives the symbols of an ELF file in the form of nm.
type elfView struct {
	*ELF
	flags []Flags
}

// debugNames holds the starts of the names of the sections that only a
// debugger reads.
var debugNames = [...]string{".debug", ".zdebug", ".gnu.debuglto_.debug_", ".gnu.linkonce.wi.", ".gdb_index", ".line", ".stab"}

// elfFlags returns the flags of the section s.
func elfFlags(s *ELFSection) Flags {
	var fl Flags
	if s.Flags&FlagAlloc != 0 {
		fl |= Alloc
	}
	if s.Type != SectionNobits {
		fl |= Contents
	}
	if s.Flags&FlagWrite == 0 {
		fl |= ReadOnly
	}
	switch {
	case s.Flags&FlagExec != 0:
		fl |= Code
	case fl&Alloc != 0 && fl&Contents != 0:
		fl |= Data
	}
	if fl&Alloc == 0 {
		for _, n := range debugNames {
			if strings.HasPrefix(s.Name, n) {
				fl |= Debug
			}
		}
	}
	return fl
}

// shows reports whether nm and size show the section i. They leave out the
// tables of symbols and of strings, and the relocations of a section, unless
// the program has them in memory.
func (v *elfView) shows(i int) bool {
	s := &v.Sections[i]
	if s.Flags&FlagAlloc != 0 {
		return s.Type != SectionNull
	}
	switch s.Type {
	case SectionNull, SectionSymtab, SectionExtIndex:
		return false
	case SectionStrtab:
		if uint64(i) == v.StrIndex {
			return false
		}
		for j := range v.Sections {
			if v.Sections[j].Type == SectionSymtab && int(v.Sections[j].Link) == i {
				return false
			}
		}
	case SectionRel, SectionRela:
		to, link := int(s.Info), int(s.Link)
		return to == 0 || to >= len(v.Sections) || link == 0 || link >= len(v.Sections) || v.Sections[link].Type != SectionSymtab && v.Sections[link].Type != SectionDynsym
	}
	return true
}

// symbols returns the symbols of the file.
func (v *elfView) symbols(dynamic bool) ([]Symbol, error) {
	kind := uint32(SectionSymtab)
	if dynamic {
		kind = SectionDynsym
	}
	at := v.Find(kind)
	if at < 0 {
		return nil, ErrNoTable
	}
	raw, err := v.Symbols(at)
	if err != nil {
		return nil, err
	}
	strs, err := v.Strings(at)
	if err != nil {
		return nil, err
	}
	var vers *Versions
	if dynamic {
		vers = v.Versions(at)
	}
	out := make([]Symbol, 0, len(raw))
	for i, r := range raw {
		// The first symbol of a table is empty.
		if i == 0 {
			continue
		}
		s := v.symbol(r, strs)
		if vers != nil && i < len(vers.Index) {
			s.Version = vers.suffix(vers.Index[i], s.Undefined, s.Name)
		}
		out = append(out, s)
	}
	return out, nil
}

// suffix returns the version n of the symbol name with its @ or @@, or "" for
// a symbol without one.
func (v *Versions) suffix(n uint16, undefined bool, name string) string {
	hidden := n&0x8000 != 0
	n &= 0x7fff
	if n <= 1 {
		return ""
	}
	if d, ok := v.Defined[n]; ok && !undefined {
		switch {
		case d == name:
			// The symbol names the version itself.
			return ""
		case hidden:
			return "@" + d
		}
		return "@@" + d
	}
	if d, ok := v.Needed[n]; ok {
		return "@" + d
	}
	if d, ok := v.Defined[n]; ok {
		return "@" + d
	}
	return ""
}

// symbol returns the symbol r, whose name is in strs.
func (v *elfView) symbol(r ELFSymbol, strs string) Symbol {
	s := Symbol{Value: r.Value, Size: r.Size, Type: v.typeName(r.Kind())}
	s.Name, _ = cString(strs, uint64(r.NameOff))
	bind, kind := r.Bind(), r.Kind()
	s.Global = bind == BindGlobal || bind == BindUnique
	s.Weak = bind == BindWeak
	s.Debug = kind == SymSection || kind == SymFile
	var c byte
	switch {
	case r.Raw == IndexUndef:
		s.Undefined, s.Section = true, "*UND*"
		c = 'U'
		if s.Weak {
			c = 'w'
			if kind == SymObject {
				c = 'v'
			}
		}
		s.Class = c
		return s
	case r.Reserved() && r.Raw == IndexCommon:
		// The value of a common symbol is its alignment.
		s.Common, s.Section, s.Class, s.Value = true, "*COM*", 'C', r.Size
		return s
	case r.Reserved() || int(r.Section) >= len(v.Sections):
		s.Section, c = "*ABS*", 'a'
	default:
		sect := &v.Sections[r.Section]
		s.Section, s.Sect = sect.Name, int(r.Section)+1
		s.Start, s.End = sect.Addr, sect.Addr+sect.Len
		if kind == SymSection {
			// nm has no type and no section for it.
			s.Type, s.Section = "", ""
			if s.Name == "" {
				s.Name = sect.Name
			}
		}
		c = class(sect.Name, v.flags[r.Section], special[:])
	}
	switch {
	case kind == SymIFunc:
		s.IFunc, c = true, 'i'
	case s.Weak:
		c = 'W'
		if kind == SymObject {
			c = 'V'
		}
	case bind == BindUnique:
		c = 'u'
	case s.Global:
		c = upper(c)
	}
	s.Class = c
	s.Special = v.mapping(s.Name) && bind == BindLocal
	return s
}

// mapping reports whether name marks code or data for a disassembler, as the
// supplements of ARM, AArch64 and RISC-V name such symbols. A file of
// RISC-V or MIPS can also keep the labels .L of the assembler.
func (v *elfView) mapping(name string) bool {
	if (v.Machine == MachineRISCV || v.Machine == MachineMIPS) && strings.HasPrefix(name, ".L") {
		return true
	}
	if len(name) < 2 || name[0] != '$' {
		return false
	}
	letters := ""
	switch v.Machine {
	case MachineARM:
		letters = "adt"
	case MachineAArch64:
		letters = "dx"
	case MachineRISCV:
		return name[1] == 'd' && (len(name) == 2 || name[2] == '.') || name[1] == 'x'
	}
	return strings.IndexByte(letters, name[1]) >= 0 && (len(name) == 2 || name[2] == '.')
}

// typeName returns the type of a symbol in the format sysv.
func (v *elfView) typeName(kind byte) string {
	switch kind {
	case SymNone:
		return "NOTYPE"
	case SymObject:
		return "OBJECT"
	case SymFunc:
		return "FUNC"
	case SymSection:
		return "SECTION"
	case SymFile:
		return "FILE"
	case SymCommon:
		return "COMMON"
	case SymTLS:
		return "TLS"
	}
	switch {
	case kind >= 13:
		return fmt.Sprintf("<processor specific>: %d", kind)
	case kind >= 10:
		return fmt.Sprintf("<OS specific>: %d", kind)
	}
	return fmt.Sprintf("<unknown>: %d", kind)
}
