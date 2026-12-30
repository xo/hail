package readelf

import (
	"encoding/binary"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applets/internal/objfile"
)

// contents writes the contents of the sections that the options name.
func (d *dumper) contents() {
	sections := d.f.Sections
	asked := make([]map[byte]bool, len(sections))
	add := func(i int, kind byte) {
		if asked[i] == nil {
			asked[i] = map[byte]bool{}
		}
		asked[i][kind] = true
	}
	var beyond []uint64
	for _, q := range d.o.dumps {
		if n, err := strconv.ParseUint(q.section, 0, 32); err == nil {
			if n < uint64(len(sections)) {
				add(int(n), q.kind)
			} else {
				beyond = append(beyond, n)
			}
			continue
		}
		found := false
		for i := range sections {
			if d.sectionName(i) == q.section {
				add(i, q.kind)
				found = true
			}
		}
		if !found {
			d.warnf("Section '%s' was not dumped because it does not exist", q.section)
		}
	}
	for i, kinds := range asked {
		if d.ctx.Err() != nil {
			return
		}
		if kinds[dumpHex] {
			d.hexDump(i)
		}
		if kinds[dumpAuto] {
			d.autoDump(i)
		}
		if kinds[dumpStrings] {
			d.stringDump(i)
		}
	}
	for _, n := range beyond {
		d.failed = true
		d.warnf("Section %d was not dumped because it does not exist!", n)
	}
}

// autoDump writes the section i in the form that fits its type.
func (d *dumper) autoDump(i int) {
	s := &d.f.Sections[i]
	switch {
	case s.Type == objfile.SectionNull:
		message(d.inv, "Info", "Unable to display section %d - it has a NULL type", i)
		return
	case s.Type == objfile.SectionNobits:
		message(d.inv, "Info", "Unable to display section %d - it has no contents", i)
		return
	case s.Len == 0:
		d.printf("Section '%s' has no data to dump.\n", d.p.Name(d.sectionName(i)))
		return
	}
	switch s.Type {
	case objfile.SectionRel, objfile.SectionRela, objfile.SectionRelr:
		d.relocSection(i)
	case objfile.SectionSymtab, objfile.SectionDynsym:
		d.symbolSection(i)
	case objfile.SectionNote:
		d.noteSection(i)
	case objfile.SectionStrtab:
		d.stringDump(i)
	case objfile.SectionProgbits:
		d.hexDump(i)
	default:
		d.failed = true
		d.warnf("Unable to determine how to dump section %d (type 0x%x)", i, s.Type)
	}
}

// dumpData returns the bytes of the section i for a dump with the title title,
// and false when there is nothing to write.
func (d *dumper) dumpData(i int, title string) ([]byte, bool) {
	s := &d.f.Sections[i]
	name := d.p.Name(d.sectionName(i))
	if s.Len == 0 || s.Type == objfile.SectionNobits || s.Type == objfile.SectionNull {
		d.printf("Section '%s' has no data to dump.\n", name)
		return nil, false
	}
	b, err := d.f.Data(i)
	if err != nil {
		d.errorf("section %d cannot be read: %s", i, err)
		return nil, false
	}
	d.printf("\n%s dump of section '%s':\n", title, name)
	for k := range d.f.Sections {
		r := &d.f.Sections[k]
		if (r.Type == objfile.SectionRel || r.Type == objfile.SectionRela) && uint64(r.Info) == uint64(i) &&
			r.Len != 0 && r.Link < uint32(len(d.f.Sections)) && d.f.Sections[r.Link].Type == objfile.SectionSymtab {
			d.printf(" NOTE: This section has relocations against it, but these have NOT been applied to this dump.\n")
			break
		}
	}
	return b, true
}

// hexDump writes the bytes of the section i.
func (d *dumper) hexDump(i int) {
	b, ok := d.dumpData(i, "Hex")
	if !ok {
		return
	}
	d.hexLines(b, d.f.Sections[i].Addr)
	d.printf("\n")
}

// hexLines writes the bytes b in lines of 16, which start at the address addr.
func (d *dumper) hexLines(b []byte, addr uint64) {
	for n := 0; len(b) > 0; n++ {
		if n%4096 == 0 && d.ctx.Err() != nil {
			return
		}
		line := b[:min(len(b), 16)]
		b = b[len(line):]
		d.printf("  0x%08x ", addr)
		addr += uint64(len(line))
		for k := range 16 {
			if k < len(line) {
				d.printf("%02x", line[k])
			} else {
				d.printf("  ")
			}
			if k%4 == 3 {
				d.printf(" ")
			}
		}
		for _, c := range line {
			if c < ' ' || c >= 0x7f {
				c = '.'
			}
			_ = d.out.WriteByte(c)
		}
		d.printf("\n")
	}
}

// printable reports whether c is a character of ASCII that has a form.
func printable(c byte) bool {
	return c >= ' ' && c < 0x7f
}

// stringDump writes the strings in the section i.
func (d *dumper) stringDump(i int) {
	b, ok := d.dumpData(i, "String")
	if !ok {
		return
	}
	found := false
	for at := 0; at < len(b); {
		if !printable(b[at]) {
			at++
			continue
		}
		if d.ctx.Err() != nil {
			return
		}
		found = true
		d.printf("  [%6x]  ", at)
		for at < len(b) && b[at] != 0 {
			start := at
			for at < len(b) && b[at] != 0 && b[at] != '\n' {
				at++
			}
			d.printf("%s", d.p.Name(string(b[start:at])))
			if at == len(b) || b[at] == 0 {
				break
			}
			d.printf("\\n")
			for at < len(b) && b[at] != 0 && !printable(b[at]) {
				at++
			}
			if at < len(b) && b[at] != 0 {
				d.printf("\n%12s", "")
			}
		}
		d.printf("\n")
	}
	if !found {
		d.printf("  No strings found in this section.")
	}
	d.printf("\n")
}

// got writes the global offset tables. A file without relocations gets no
// line at all.
func (d *dumper) got() {
	if d.f.Machine == objfile.MachineMIPS && len(d.dyn) > 0 {
		if !d.o.arch {
			d.gotMIPS()
		}
		return
	}
	if !slices.ContainsFunc(d.f.Sections, func(s objfile.ELFSection) bool {
		return s.Type == objfile.SectionRel || s.Type == objfile.SectionRela
	}) {
		return
	}
	found := false
	unit := d.gotUnit()
	// The table of an object file belongs to no program yet.
	object := d.f.Type == objfile.TypeRel
	for i := range d.f.Sections {
		s := &d.f.Sections[i]
		name := d.sectionName(i)
		if s.Type != objfile.SectionProgbits || !strings.HasPrefix(name, ".got") || object {
			continue
		}
		if d.ctx.Err() != nil {
			return
		}
		found = true
		b, err := d.f.Data(i)
		if err != nil {
			d.errorf("section %d cannot be read: %s", i, err)
			continue
		}
		n := len(b) / int(unit)
		if n == 0 {
			continue
		}
		d.printf("\nGlobal Offset Table '%s' contains %d %s:\n", d.p.Name(name), n, entries(n))
		if d.f.Wide {
			if d.o.wide {
				d.printf("   Index:      Address          Reloc             Sym. Name + Addend/Value\n")
			} else {
				d.printf(" Index:    Address       Reloc         Sym. Name + Addend/Value\n")
			}
		} else if d.o.wide {
			d.printf("   Index:  Address      Reloc             Sym. Name + Addend/Value\n")
		} else {
			d.printf(" Index:  Address      Reloc        Sym. Name + Addend/Value\n")
		}
		d.gotEntries(s, b)
	}
	if !found {
		d.printf("\nThere is no GOT section in this file.\n")
	}
}

// relativeReloc holds the relocation of each processor that adds the address
// of the program.
var relativeReloc = map[uint16]uint32{
	objfile.Machine386: 8, objfile.MachineX8664: 8, objfile.MachineARM: 23,
	objfile.MachineAArch64: 1027, objfile.MachinePPC64: 22, objfile.MachineS390: 12,
	objfile.MachineRISCV: 3, objfile.MachineLoongArch: 3,
}

// gotUnit returns the size of an entry of the global offset table. The ABI x32
// of x86-64 has pointers of 32 bits and entries of 64.
func (d *dumper) gotUnit() uint64 {
	if d.f.Machine == objfile.MachineX8664 {
		return 8
	}
	return d.f.Unit()
}

// gotEntries writes the entries of the table b in the section s.
func (d *dumper) gotEntries(s *objfile.ELFSection, b []byte) {
	type hit struct {
		reloc
		t   *table
		add bool
	}
	hits := map[uint64]hit{}
	for k := range d.f.Sections {
		r := &d.f.Sections[k]
		if r.Type != objfile.SectionRel && r.Type != objfile.SectionRela {
			continue
		}
		data, err := d.f.Data(k)
		if err != nil {
			continue
		}
		var t *table
		for _, e := range d.parseRelocs(data, r.Type == objfile.SectionRela) {
			if e.off < s.Addr || e.off-s.Addr >= s.Len {
				continue
			}
			if t == nil {
				t = d.table(int(r.Link))
			}
			if _, ok := hits[e.off]; !ok {
				hits[e.off] = hit{e, t, r.Type == objfile.SectionRela}
			}
		}
	}
	relative := map[uint64]bool{}
	for k := range d.f.Sections {
		if r := &d.f.Sections[k]; r.Type == objfile.SectionRelr {
			if data, err := d.f.Data(k); err == nil {
				d.eachRelr(data, func(_ int, _ uint64, places []uint64) {
					for _, at := range places {
						if at >= s.Addr && at-s.Addr < s.Len {
							relative[at] = true
						}
					}
				})
			}
		}
	}
	unit := d.gotUnit()
	addr := s.Addr
	for i := 0; uint64(len(b)) >= unit; i++ {
		value := d.f.Word(b)
		if unit > d.f.Unit() {
			value = binary.LittleEndian.Uint64(b)
		}
		h, ok := hits[addr]
		name := ""
		if ok {
			if name = d.relocName(h.kind); strings.HasPrefix(name, unknownReloc) {
				name = "unknown"
			}
		} else if relative[addr] {
			name = d.relocName(relativeReloc[d.f.Machine])
		}
		switch {
		case !d.f.Wide && d.o.wide:
			d.printf("%8d: %08x %-22s ", i, addr, name)
		case !d.f.Wide:
			d.printf("%6d: %08x %-18.17s", i, addr, name)
		case d.o.wide:
			d.printf("%8d: %016x %-22s ", i, addr, name)
		default:
			d.printf("%6d: %012x %-18.17s", i, addr&0xffffffffffff, name)
		}
		switch {
		case !ok:
			d.printf("%x", value)
		case h.sym != 0 && uint64(h.sym) < uint64(len(h.t.syms)):
			sym, version := d.symbolName(h.t, h.sym)
			add := value
			if h.add {
				add = uint64(h.reloc.add)
			}
			sign := '+'
			if int64(add) < 0 && h.add {
				sign, add = '-', -add
			}
			d.printf("%s%s %c %x", d.p.Name(sym), d.p.Name(version), sign, add)
		case h.sym != 0:
			d.printf("bad symbol index: %08x", h.sym)
		case h.add:
			d.printf("%x", uint64(h.reloc.add))
		default:
			d.printf("%x", value)
		}
		d.printf("\n")
		b = b[unit:]
		addr += unit
	}
}
