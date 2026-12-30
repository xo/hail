package objfile

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// The numbers of the format Mach-O that the reader uses. They are in the
// headers mach-o/loader.h, mach-o/nlist.h and mach-o/fat.h of macOS.
const (
	machMagic32 = 0xfeedface
	machMagic64 = 0xfeedfacf
	machFat     = 0xcafebabe
	machFat64   = 0xcafebabf

	machSegment32  = 0x1
	machSymtab     = 0x2
	machThread     = 0x4
	machUnixThread = 0x5
	machSegment64  = 0x19

	machX86  = 7
	machPPC  = 18
	machWide = 0x01000000

	machSectionType = 0xff
	machZeroFill    = 0x1
	machBigZeroFill = 0xc
	machAttrDebug   = 0x02000000

	machStab    = 0xe0
	machType    = 0x0e
	machExtern  = 0x01
	machPrivate = 0x10
	machUndef   = 0x0
	machAbs     = 0x2
	machSect    = 0xe
	machPrebind = 0xc
	machIndr    = 0xa
	machWeakRef = 0x40
)

// maxCommands bounds the number of commands of a file.
const maxCommands = 1 << 16

// machNames gives the names of common sections, for the segment and the
// section of Mach-O, and what such a section holds.
var machNames = map[string]Section{
	"__TEXT.__text":         {Name: ".text", Flags: Code},
	"__TEXT.__const":        {Name: ".const", Flags: Data | ReadOnly},
	"__TEXT.__static_const": {Name: ".static_const", Flags: Data | ReadOnly},
	"__TEXT.__cstring":      {Name: ".cstring", Flags: Data | ReadOnly},
	"__TEXT.__literal4":     {Name: ".literal4", Flags: Data | ReadOnly},
	"__TEXT.__literal8":     {Name: ".literal8", Flags: Data | ReadOnly},
	"__TEXT.__literal16":    {Name: ".literal16", Flags: Data | ReadOnly},
	"__TEXT.__constructor":  {Name: ".constructor", Flags: Code},
	"__TEXT.__destructor":   {Name: ".destructor", Flags: Code},
	"__TEXT.__eh_frame":     {Name: ".eh_frame", Flags: Data | ReadOnly},

	"__DATA.__data":          {Name: ".data", Flags: Data},
	"__DATA.__const":         {Name: ".const_data", Flags: Data},
	"__DATA.__static_data":   {Name: ".static_data", Flags: Data},
	"__DATA.__mod_init_func": {Name: ".mod_init_func", Flags: Data},
	"__DATA.__mod_term_func": {Name: ".mod_term_func", Flags: Data},
	"__DATA.__dyld":          {Name: ".dyld", Flags: Data},
	"__DATA.__cfstring":      {Name: ".cfstring", Flags: Data},
	"__DATA.__bss":           {Name: ".bss"},

	"__OBJC.__class_ext": {Name: ".objc1_class_ext", Flags: Data},
	"__OBJC.__property":  {Name: ".objc1_property_list", Flags: Data},

	"__DWARF.__debug_frame":    {Name: ".debug_frame", Flags: Debug},
	"__DWARF.__debug_info":     {Name: ".debug_info", Flags: Debug},
	"__DWARF.__debug_abbrev":   {Name: ".debug_abbrev", Flags: Debug},
	"__DWARF.__debug_aranges":  {Name: ".debug_aranges", Flags: Debug},
	"__DWARF.__debug_macinfo":  {Name: ".debug_macinfo", Flags: Debug},
	"__DWARF.__debug_line":     {Name: ".debug_line", Flags: Debug},
	"__DWARF.__debug_loc":      {Name: ".debug_loc", Flags: Debug},
	"__DWARF.__debug_pubnames": {Name: ".debug_pubnames", Flags: Debug},
	"__DWARF.__debug_pubtypes": {Name: ".debug_pubtypes", Flags: Debug},
	"__DWARF.__debug_str":      {Name: ".debug_str", Flags: Debug},
	"__DWARF.__debug_ranges":   {Name: ".debug_ranges", Flags: Debug},
	"__DWARF.__debug_macro":    {Name: ".debug_macro", Flags: Debug},
	"__DWARF.__debug_gdb_scri": {Name: ".debug_gdb_scripts", Flags: Debug},
}

// machX86Names gives more names for the processor i386.
var machX86Names = map[string]Section{
	"__DATA.__la_sym_ptr2":    {Name: ".lazy_symbol_pointer2", Flags: Data},
	"__DATA.__la_sym_ptr3":    {Name: ".lazy_symbol_pointer3", Flags: Data},
	"__DATA.__la_symbol_ptr":  {Name: ".lazy_symbol_pointer", Flags: Data},
	"__DATA.__nl_symbol_ptr":  {Name: ".non_lazy_symbol_pointer", Flags: Data},
	"__IMPORT.__jump_table":   {Name: ".picsymbol_stub3", Flags: Code},
	"__IMPORT.__pointers":     {Name: ".non_lazy_symbol_pointer_x86", Flags: Data},
	"__TEXT.__picsymbol_stub": {Name: ".picsymbol_stub", Flags: Code},
	"__TEXT.__symbol_stub":    {Name: ".symbol_stub", Flags: Code},
}

// objcNames holds the sections of the segment __OBJC that get the name
// .objc_NAME.
const objcNames = " class meta_class cat_cls_meth cat_inst_meth protocol string_object cls_meth inst_meth cls_refs message_refs symbols category class_vars instance_vars module_info selector_strs image_info "

// machO is a file in the format Mach-O.
type machO struct {
	Source
	order    binary.ByteOrder
	wide     bool
	cpu      uint32
	sections []Section
	// threads holds a section for each state of a thread.
	threads []Section
	// symOff, symNum, strOff and strLen are the table of symbols.
	symOff, symNum, strOff, strLen uint64
	hasTable                       bool
}

// machOrder returns the byte order of the Mach-O file src, and whether it is
// one of 64 bits.
func machOrder(src Source) (order binary.ByteOrder, wide, ok bool) {
	b := src.Upto(0, 4)
	if len(b) < 4 {
		return nil, false, false
	}
	for _, o := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		switch o.Uint32(b) {
		case machMagic32:
			return o, false, true
		case machMagic64:
			return o, true, true
		}
	}
	return nil, false, false
}

// isMachO reports whether src is a Mach-O file for one processor.
func isMachO(src Source) bool {
	_, _, ok := machOrder(src)
	return ok
}

// openMachO reads the commands of the Mach-O file src.
func openMachO(src Source) (*File, error) {
	m := &machO{Source: src}
	m.order, m.wide, _ = machOrder(src)
	size := uint64(28)
	if m.wide {
		size = 32
	}
	h, err := src.Bytes(0, size)
	if err != nil {
		return nil, ErrFormat
	}
	m.cpu = m.order.Uint32(h[4:])
	count, length := m.order.Uint32(h[16:]), m.order.Uint32(h[20:])
	cmds, err := src.Bytes(size, uint64(length))
	if err != nil || count > maxCommands {
		return nil, ErrFormat
	}
	for range count {
		if len(cmds) < 8 {
			return nil, ErrFormat
		}
		kind, n := m.order.Uint32(cmds), m.order.Uint32(cmds[4:])
		if n < 8 || uint64(n) > uint64(len(cmds)) {
			return nil, ErrFormat
		}
		c := cmds[:n]
		cmds = cmds[n:]
		switch kind {
		case machSegment32, machSegment64:
			if !m.segment(c, kind == machSegment64) {
				return nil, ErrFormat
			}
		case machThread, machUnixThread:
			m.thread(c[8:])
		case machSymtab:
			if len(c) < 24 {
				return nil, ErrFormat
			}
			o := m.order
			m.symOff, m.symNum = uint64(o.Uint32(c[8:])), uint64(o.Uint32(c[12:]))
			m.strOff, m.strLen = uint64(o.Uint32(c[16:])), uint64(o.Uint32(c[20:]))
			m.hasTable = true
		}
	}
	f := &File{Digits: 8, Sections: append(m.sections[:len(m.sections):len(m.sections)], m.threads...), symbols: m.symbols}
	if m.wide {
		f.Digits = 16
	}
	return f, nil
}

// segment reads the sections of the command c of a segment.
func (m *machO) segment(c []byte, wide bool) bool {
	head, size, o := 56, 68, m.order
	if wide {
		head, size = 72, 80
	}
	if len(c) < head {
		return false
	}
	// The segment ends with the protection, the count and the flags.
	prot, count := o.Uint32(c[head-12:]), o.Uint32(c[head-8:])
	if uint64(count) > uint64((len(c)-head)/size) {
		return false
	}
	c = c[head:]
	for ; count > 0; count-- {
		sect, seg := fixed(c[:16]), fixed(c[16:32])
		s := Section{Name: seg + "." + sect}
		var flags uint32
		if wide {
			s.Addr, s.Size, flags = o.Uint64(c[32:]), o.Uint64(c[40:]), o.Uint32(c[64:])
		} else {
			s.Addr, s.Size, flags = uint64(o.Uint32(c[32:])), uint64(o.Uint32(c[36:])), o.Uint32(c[56:])
		}
		known, ok := machNames[s.Name]
		if !ok && m.cpu == machX86 {
			known, ok = machX86Names[s.Name]
		}
		if name, isObjC := strings.CutPrefix(s.Name, "__OBJC.__"); isObjC && strings.Contains(objcNames, " "+name+" ") {
			known, ok = Section{Name: ".objc_" + name, Flags: Data}, true
		}
		switch {
		case ok:
			s.Name, s.Flags = known.Name, known.Flags
		case prot&4 != 0:
			s.Flags = Code
		default:
			s.Flags = Data
			if prot&2 == 0 {
				s.Flags |= ReadOnly
			}
		}
		if flags&machAttrDebug != 0 {
			s.Flags = Debug
		}
		if s.Flags&Debug == 0 {
			s.Flags |= Alloc
		}
		switch flags & machSectionType {
		case machZeroFill, machBigZeroFill:
			s.Flags &^= Code | Data
		default:
			s.Flags |= Contents
		}
		m.sections = append(m.sections, s)
		c = c[size:]
	}
	return true
}

// thread adds a section for each state of the registers in the command of a
// thread.
func (m *machO) thread(c []byte) {
	for i := 0; len(c) >= 8; i++ {
		flavor, n := m.order.Uint32(c), uint64(m.order.Uint32(c[4:]))*4
		if n > uint64(len(c)-8) {
			return
		}
		c = c[8+n:]
		name := "UNKNOWN"
		var names []string
		switch m.cpu &^ machWide {
		case machX86:
			names = x86States[:]
		case machPPC:
			names = ppcStates[:]
		default:
			name = "UNKNOWN_ARCHITECTURE"
		}
		if flavor > 0 && uint64(flavor) <= uint64(len(names)) {
			name = names[flavor-1]
		}
		m.threads = append(m.threads, Section{Name: fmt.Sprintf("LC_THREAD.%s.%d", name, i), Size: n, Flags: Contents})
	}
}

// x86States and ppcStates hold the names of the states of a thread, from
// number 1, as mach/thread_status.h names them.
var (
	x86States = [...]string{
		"x86_THREAD_STATE32", "x86_FLOAT_STATE32", "x86_EXCEPTION_STATE32",
		"x86_THREAD_STATE64", "x86_FLOAT_STATE64", "x86_EXCEPTION_STATE64",
		"x86_THREAD_STATE", "x86_FLOAT_STATE", "x86_EXCEPTION_STATE",
		"x86_DEBUG_STATE32", "x86_DEBUG_STATE64", "x86_DEBUG_STATE",
		"x86_THREAD_STATE_NONE",
	}
	ppcStates = [...]string{
		"PPC_THREAD_STATE", "PPC_FLOAT_STATE", "PPC_EXCEPTION_STATE",
		"PPC_VECTOR_STATE", "PPC_THREAD_STATE64", "PPC_EXCEPTION_STATE64",
	}
)

// symbols returns the symbols of the file.
func (m *machO) symbols(bool) ([]Symbol, error) {
	// nm shows the same symbols with -D.
	if !m.hasTable {
		return nil, ErrNoTable
	}
	size := uint64(12)
	if m.wide {
		size = 16
	}
	b, err := m.Bytes(m.symOff, m.symNum*size)
	if err != nil {
		return nil, err
	}
	names, err := m.Bytes(m.strOff, m.strLen)
	if err != nil {
		return nil, err
	}
	strs := string(names)
	out := make([]Symbol, 0, m.symNum)
	for ; len(b) > 0; b = b[size:] {
		var s Symbol
		s.Name, _ = cString(strs, uint64(m.order.Uint32(b)))
		kind, sect, desc := b[4], b[5], m.order.Uint16(b[6:])
		if m.wide {
			s.Value = m.order.Uint64(b[8:])
		} else {
			s.Value = uint64(m.order.Uint32(b[8:]))
		}
		m.classify(&s, kind, sect, desc)
		out = append(out, s)
	}
	return out, nil
}

// classify sets the class and the section of the symbol s.
func (m *machO) classify(s *Symbol, kind, sect byte, desc uint16) {
	if kind&machStab != 0 {
		s.Debug, s.Class = true, '-'
		s.Stab = &Stab{Other: sect, Desc: desc, Kind: kind}
		return
	}
	s.Global = kind&(machExtern|machPrivate) != 0
	var c byte
	switch kind & machType {
	case machUndef, machPrebind:
		if s.Value != 0 && kind&machType == machUndef {
			s.Common, s.Size, s.Class = true, s.Value, 'C'
			return
		}
		s.Undefined, s.Class = true, 'U'
		if desc&machWeakRef != 0 {
			s.Weak, s.Class = true, 'w'
		}
		return
	case machAbs:
		c = 'a'
	case machSect:
		if sect == 0 || int(sect) > len(m.sections) {
			s.Undefined, s.Class = true, 'U'
			return
		}
		x := m.sections[sect-1]
		s.Sect, s.Start, s.End = int(sect), x.Addr, x.Addr+x.Size
		c = class(x.Name, x.Flags, special[:])
	case machIndr:
		s.Class = 'I'
		return
	default:
		s.Class = '?'
		return
	}
	if s.Global {
		c = upper(c)
	}
	s.Class = c
}

// Part is one file of a universal binary.
type Part struct {
	Name string
	Src  Source
}

// Universal returns the files of the universal binary src, one for each
// processor, or false when src is no such file.
func Universal(src Source) ([]Part, bool) {
	h, err := src.Bytes(0, 8)
	if err != nil {
		return nil, false
	}
	o := binary.BigEndian
	magic, count := o.Uint32(h), o.Uint32(h[4:])
	size := uint64(20)
	switch magic {
	case machFat:
	case machFat64:
		size = 32
	default:
		return nil, false
	}
	// A class of Java has the same first bytes, and then its version, which
	// is above 44.
	if count == 0 || count > 40 {
		return nil, false
	}
	b, err := src.Bytes(8, uint64(count)*size)
	if err != nil {
		return nil, false
	}
	var parts []Part
	for ; len(b) > 0; b = b[size:] {
		cpu, sub := o.Uint32(b), o.Uint32(b[4:])
		off, n := uint64(o.Uint32(b[8:])), uint64(o.Uint32(b[12:]))
		if magic == machFat64 {
			off, n = o.Uint64(b[8:]), o.Uint64(b[16:])
		}
		if off > src.size || n > src.size-off {
			return nil, false
		}
		parts = append(parts, Part{Name: machCPU(cpu, sub), Src: src.Part(off, n)})
	}
	return parts, true
}

// machCPU returns the name of a processor, as nm writes it.
func machCPU(cpu, sub uint32) string {
	switch cpu {
	case 6:
		return "m68k"
	case 7:
		return "i386"
	case 0x01000007:
		return "i386:x86-64"
	case 8:
		return "mips"
	case 12:
		switch sub {
		case 5, 6:
			return "armv4t"
		case 7, 9:
			return "armv5te"
		case 8:
			return "xscale"
		}
		return "arm"
	case 0x0100000c:
		return "aarch64"
	case 14:
		return "sparc"
	case 18:
		return "powerpc:common"
	case 0x01000012:
		return "powerpc:common64"
	}
	return fmt.Sprintf("0x%x-0x%x", cpu, sub)
}
