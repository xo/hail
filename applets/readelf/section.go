package readelf

import (
	"fmt"
	"strings"

	"github.com/xo/hail/applets/internal/objfile"
)

// sectionName returns the name of the section i.
func (d *dumper) sectionName(i int) string {
	if i < 0 || i >= len(d.f.Sections) {
		return "<corrupt>"
	}
	s := &d.f.Sections[i]
	switch {
	case s.NameOK:
		return s.Name
	case d.f.StrIndex == 0 || d.f.StrIndex >= d.f.Count:
		return "<no-strings>"
	}
	return "<corrupt>"
}

// sections writes the headers of the sections.
func (d *dumper) sections() {
	f := d.f
	if f.Count == 0 {
		if f.SectOff == 0 {
			d.printf("\nThere are no sections in this file.\n")
		}
		return
	}
	if !d.o.header {
		d.printf("There are %d section header%s, starting at offset 0x%x:\n", f.Count, plural(f.Count), f.SectOff)
	}
	if len(f.Sections) == 0 {
		return
	}
	d.printf("\nSection Header%s:\n", plural(f.Count))
	switch {
	case d.o.details:
		d.printf("  [Nr] Name\n")
		if f.Wide {
			if d.o.wide {
				d.printf("       Type            Address          Off    Size   ES   Lk Inf Al\n       Flags\n")
			} else {
				d.printf("       Type              Address          Offset            Link\n       Size              EntSize          Info              Align\n       Flags\n")
			}
		} else {
			d.printf("       Type            Addr     Off    Size   ES   Lk Inf Al\n       Flags\n")
		}
	case f.Wide && d.o.wide:
		d.printf("  [Nr] Name              Type            Address          Off    Size   ES Flg Lk Inf Al\n")
	case f.Wide:
		d.printf("  [Nr] Name              Type             Address           Offset\n       Size              EntSize          Flags  Link  Info  Align\n")
	default:
		d.printf("  [Nr] Name              Type            Addr     Off    Size   ES Flg Lk Inf Al\n")
	}
	for i := range f.Sections {
		if d.ctx.Err() != nil {
			return
		}
		d.section(i)
	}
	if d.o.details {
		return
	}
	last := "p (processor specific)"
	switch f.Machine {
	case objfile.MachineX8664:
		last = "l (large), " + last
	case objfile.MachineARM:
		last = "y (purecode), " + last
	case objfile.MachinePPC:
		last = "v (VLE), " + last
	}
	middle := ""
	switch f.Ident[7] {
	case 0:
		middle = "D (mbind), "
	case osGNU, osFreeBSD:
		middle = "R (retain), D (mbind), "
	}
	d.printf("Key to Flags:\n"+
		"  W (write), A (alloc), X (execute), M (merge), S (strings), I (info),\n"+
		"  L (link order), O (extra OS processing required), G (group), T (TLS),\n"+
		"  C (compressed), x (unknown), o (OS specific), E (exclude),\n  %s%s\n", middle, last)
}

// plural returns the s of a word for n things.
func plural(n uint64) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// section writes the header of the section i.
func (d *dumper) section(i int) {
	f, s := d.f, &d.f.Sections[i]
	name := d.sectionName(i)
	kind := sectionType(s.Type, f.Machine)
	shown := func(s string) string {
		if d.o.wide {
			return s
		}
		return first(s, 15)
	}
	if d.o.details {
		d.printf("  [%2d] %s\n", i, d.p.Name(name))
		kind = shown(kind)
		if f.Wide && !d.o.wide {
			d.printf("       %-15s  %016x  %016x  %d\n       %016x %016x  %-16d  %d\n",
				kind, s.Addr, s.Off, s.Link, s.Len, s.Entry, s.Info, s.Align)
		} else {
			d.printf("       %-15s %s %06x %06x %02x  %2d %3d %2d\n", kind, d.address(s.Addr), s.Off, s.Len, s.Entry, s.Link, s.Info, s.Align)
		}
		d.printf("       [%s]: %s\n", d.address(s.Flags), strings.Join(d.flagNames(s.Flags), ", "))
		d.compression(i)
		return
	}
	kind = shown(kind)
	flags := sectionFlags(s.Flags, f.Machine, f.Ident[7])
	name = pad(d.cut(name, 17), 17)
	if f.Wide && !d.o.wide {
		d.printf("  [%2d] %s %-15s  %016x  %08x\n       %016x  %016x %3s      %2d   %3d     %d\n",
			i, name, kind, s.Addr, s.Off, s.Len, s.Entry, flags, s.Link, s.Info, s.Align)
		return
	}
	d.printf("  [%2d] %s %-15s %s %06x %06x %02x %3s %2d %3d %2d\n",
		i, name, kind, d.address(s.Addr), s.Off, s.Len, s.Entry, flags, s.Link, s.Info, s.Align)
}

// flagNames returns the names of the flags fl.
func (d *dumper) flagNames(fl uint64) []string {
	machine, os := d.f.Machine, d.f.Ident[7]
	var out []string
	for _, w := range flagWords {
		if fl&w.bit != 0 {
			out = append(out, w.name)
			fl &^= w.bit
		}
	}
	add := func(bit uint64, name string) {
		if fl&bit != 0 {
			out = append(out, name)
			fl &^= bit
		}
	}
	if os == osGNU || os == osFreeBSD {
		add(flagRetain, "GNU_RETAIN")
	}
	add(flagMbind, "GNU_MBIND")
	switch machine {
	case objfile.MachineX8664:
		add(0x40000000, "ORDERED")
	case objfile.MachinePPC:
		add(flagLarge, "VLE")
	case objfile.MachineARM:
		add(flagLarge, "ENTRYSECT")
		add(flagPure, "ARM_PURECODE")
	}
	add(flagExclude, "EXCLUDE")
	if n := fl & flagsOS; n != 0 {
		out = append(out, "OS ("+d.address(n)+")")
	}
	if n := fl & flagsProc; n != 0 {
		out = append(out, "PROC ("+d.address(n)+")")
	}
	if n := fl &^ (flagsOS | flagsProc); n != 0 {
		out = append(out, "UNKNOWN ("+d.address(n)+")")
	}
	return out
}

// compression writes the header of the compressed section i.
func (d *dumper) compression(i int) {
	f, s := d.f, &d.f.Sections[i]
	if s.Flags&objfile.FlagCompressed == 0 {
		return
	}
	size := uint64(12)
	if f.Wide {
		size = 24
	}
	b := f.Upto(s.Off, min(size, s.Len))
	if uint64(len(b)) < size {
		d.errorf("the compressed section %d is too small for its header", i)
		return
	}
	kind, rest := f.Order.Uint32(b), b[4:]
	if f.Wide {
		rest = b[8:]
	}
	name := fmt.Sprintf("<unknown: 0x%x>", kind)
	switch kind {
	case 1:
		name = "ZLIB"
	case 2:
		name = "ZSTD"
	}
	d.printf("       %s, %s, %d\n", name, d.address(f.Word(rest)), f.Word(rest[f.Unit():]))
}

// groups writes the groups of sections.
func (d *dumper) groups() {
	f := d.f
	if len(f.Sections) == 0 {
		if f.SectOff == 0 {
			d.printf("\nThere are no sections to group in this file.\n")
		}
		return
	}
	found := false
	for i := range f.Sections {
		s := &f.Sections[i]
		if s.Type != objfile.SectionGroup {
			continue
		}
		if d.ctx.Err() != nil {
			return
		}
		found = true
		b, err := f.Data(i)
		if err != nil || len(b) < 4 {
			d.errorf("the section group %d cannot be read", i)
			continue
		}
		name := "<corrupt>"
		if link := int(s.Link); link < len(f.Sections) && f.Sections[link].Type == objfile.SectionSymtab {
			size := f.SymbolSize()
			e := f.Sections[link]
			if raw, err := f.Bytes(e.Off+uint64(s.Info)*size, size); err == nil && uint64(s.Info) < e.Len/size {
				y := f.ParseSymbols(raw)[0]
				if y.Kind() == objfile.SymSection {
					name = d.sectionName(int(y.Section))
				} else {
					name = text(d.strings(int(e.Link)), uint64(y.NameOff))
				}
			}
		}
		d.printf("\n%sgroup section [%5d] `%s' [%s] contains %d sections:\n", comdat(f.Order.Uint32(b)), i,
			d.p.Name(d.sectionName(i)), d.p.Name(name), (len(b)-4)/4)
		d.printf("   [Index]    Name\n")
		for b = b[4:]; len(b) >= 4; b = b[4:] {
			n := f.Order.Uint32(b)
			if uint64(n) >= uint64(len(f.Sections)) {
				d.errorf("section [%5d] in group section [%5d] > maximum section [%5d]", n, i, len(f.Sections)-1)
				continue
			}
			d.printf("   [%5d]   %s\n", n, d.p.Name(d.sectionName(int(n))))
		}
	}
	if !found {
		d.printf("\nThere are no section groups in this file.\n")
	}
}

// comdat returns the word for the flags n of a group.
func comdat(n uint32) string {
	switch {
	case n == 0:
		return ""
	case n == 1:
		return "COMDAT "
	case n&1 != 0:
		return fmt.Sprintf("COMDAT <unknown: %x> ", n&^1)
	}
	return fmt.Sprintf("<unknown: %x> ", n)
}

// segments writes the headers of the segments, and the sections in each.
func (d *dumper) segments() {
	f := d.f
	if f.Segs == 0 {
		if f.ProgOff != 0 {
			d.warnf("possibly corrupt ELF header - it has a non-zero program header offset, but no program headers")
			return
		}
		d.printf("\nThere are no program headers in this file.\n")
		return
	}
	if !d.o.header {
		d.printf("\nElf file type is %s\nEntry point 0x%x\n", d.fileType(), f.Entry)
		d.printf("There are %d program header%s, starting at offset %d\n", f.Segs, plural(f.Segs), f.ProgOff)
	}
	if len(f.Segments) == 0 {
		return
	}
	d.printf("\nProgram Header%s:\n", plural(f.Segs))
	switch {
	case !f.Wide:
		d.printf("  Type           Offset   VirtAddr   PhysAddr   FileSiz MemSiz  Flg Align\n")
	case d.o.wide:
		d.printf("  Type           Offset   VirtAddr           PhysAddr           FileSiz  MemSiz   Flg Align\n")
	default:
		d.printf("  Type           Offset             VirtAddr           PhysAddr\n                 FileSiz            MemSiz              Flags  Align\n")
	}
	for i := range f.Segments {
		s := &f.Segments[i]
		kind := segmentType(s.Type, f.Machine)
		flags := []byte("   ")
		for k, c := range "RWE" {
			if s.Flags&(4>>k) != 0 {
				flags[k] = byte(c)
			}
		}
		align := "0"
		if s.Aligned != 0 {
			align = fmt.Sprintf("0x%x", s.Aligned)
		}
		switch {
		case !f.Wide:
			d.printf("  %-14.14s 0x%06x 0x%08x 0x%08x 0x%05x 0x%05x %s %s\n", kind, s.Off, s.VAddr, s.PAddr, s.FileLen, s.MemLen, flags, align)
		case d.o.wide:
			d.printf("  %-14.14s 0x%06x 0x%016x 0x%016x 0x%06x 0x%06x %s %s\n", kind, s.Off, s.VAddr, s.PAddr, s.FileLen, s.MemLen, flags, align)
		default:
			d.printf("  %-14.14s 0x%016x 0x%016x 0x%016x\n                 0x%016x 0x%016x  %s    0x%x\n",
				kind, s.Off, s.VAddr, s.PAddr, s.FileLen, s.MemLen, flags, s.Aligned)
		}
		if s.Type == objfile.SegmentInterp {
			b := f.Upto(s.Off, min(s.FileLen, 4096))
			if len(b) == 0 {
				d.errorf("Unable to find program interpreter name")
				continue
			}
			d.printf("      [Requesting program interpreter: %s]\n", d.p.Name(text(string(b), 0)))
		}
	}
	if len(f.Sections) == 0 {
		return
	}
	d.printf("\n Section to Segment mapping:\n  Segment Sections...\n")
	for i := range f.Segments {
		if d.ctx.Err() != nil {
			return
		}
		d.printf("   %02d     ", i)
		for j := 1; j < len(f.Sections); j++ {
			if inSegment(&f.Sections[j], &f.Segments[i]) {
				d.printf("%s ", d.p.Name(d.sectionName(j)))
			}
		}
		d.printf("\n")
	}
}

// inSegment reports whether the segment p holds the section s.
func inSegment(s *objfile.ELFSection, p *objfile.ELFSegment) bool {
	tls := s.Flags&objfile.FlagTLS != 0
	empty := s.Type == objfile.SectionNobits
	switch p.Type {
	case objfile.SegmentTLS:
		if !tls {
			return false
		}
	case objfile.SegmentLoad, segmentRelro, objfile.SegmentPhdr:
		if tls && p.Type == objfile.SegmentPhdr {
			return false
		}
	default:
		if tls {
			return false
		}
	}
	alloc := s.Flags&objfile.FlagAlloc != 0
	if !alloc && (p.Type == objfile.SegmentLoad || p.Type == objfile.SegmentDynamic ||
		p.Type >= 0x6474e550 && p.Type <= 0x6474e553) {
		return false
	}
	// The zeros of a thread take no place in a program.
	if tls && empty && p.Type != objfile.SegmentTLS {
		return false
	}
	size := s.Len
	if !empty && (s.Off < p.Off || s.Off-p.Off > p.FileLen || size > p.FileLen-(s.Off-p.Off)) {
		return false
	}
	if !empty && size == 0 && s.Off-p.Off == p.FileLen && p.FileLen != 0 {
		return false
	}
	if alloc && (s.Addr < p.VAddr || s.Addr-p.VAddr > p.MemLen || size > p.MemLen-(s.Addr-p.VAddr)) {
		return false
	}
	if alloc && size == 0 && s.Addr-p.VAddr == p.MemLen && p.MemLen != 0 {
		return false
	}
	if p.Type == objfile.SegmentDynamic && s.Len == 0 && p.MemLen != 0 &&
		(!empty && s.Off <= p.Off || alloc && s.Addr <= p.VAddr) {
		return false
	}
	return p.MemLen != 0 || p.FileLen != 0 || size == 0 && alloc && s.Addr == p.VAddr && p.Type != segmentStack
}

// The segments of GNU that decide about sections.
const (
	segmentStack = 0x6474e551
	segmentRelro = 0x6474e552
)
