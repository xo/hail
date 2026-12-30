package readelf

import (
	"cmp"
	"fmt"
	"math/bits"
	"slices"
	"strings"

	"github.com/xo/hail/applets/internal/objfile"
)

// reloc is one relocation.
type reloc struct {
	off, info uint64
	add       int64
	kind, sym uint32
	// kind2 and kind3 are the second and the third operation of MIPS, and
	// special its special symbol.
	kind2, kind3, special byte
}

// parseRelocs reads the relocations in b. With add, each has an addend.
func (d *dumper) parseRelocs(b []byte, add bool) []reloc {
	f := d.f
	size := int(2 * f.Unit())
	if add {
		size += int(f.Unit())
	}
	out := make([]reloc, len(b)/size)
	for i := range out {
		e, r := b[i*size:], &out[i]
		r.off = f.Word(e)
		e = e[f.Unit():]
		r.info = f.Word(e)
		switch {
		case !f.Wide:
			r.kind, r.sym = uint32(r.info&0xff), uint32(r.info>>8)
			if add {
				r.add = int64(int32(f.Order.Uint32(e[4:])))
			}
		case f.Machine == objfile.MachineMIPS:
			// The parts are bytes, and only the symbol has a byte order.
			r.sym = f.Order.Uint32(e)
			r.special, r.kind3, r.kind2, r.kind = e[4], e[5], e[6], uint32(e[7])
			r.info = uint64(r.sym)<<32 | uint64(f.Order.Uint32(e[4:]))
			if e[4] != 0 || true {
				r.info = uint64(r.sym)<<32 | uint64(r.special)<<24 | uint64(r.kind3)<<16 | uint64(r.kind2)<<8 | uint64(r.kind)
			}
		default:
			r.kind, r.sym = uint32(r.info), uint32(r.info>>32)
		}
		if f.Wide && add {
			r.add = int64(f.Word(e[8:]))
		}
	}
	return out
}

// unknownReloc starts the text for a relocation without a name.
const unknownReloc = "unrecognized: "

// relocName returns the name of the relocation n.
func (d *dumper) relocName(n uint32) string {
	if d.relocs == nil {
		d.relocs = relocNames(d.f.Machine)
	}
	if s, ok := d.relocs[n]; ok {
		return s
	}
	return fmt.Sprintf(unknownReloc+"%-7x", n)
}

// table is a table of symbols, with what the parts that name symbols need.
type table struct {
	syms []objfile.ELFSymbol
	strs string
	vers *objfile.Versions
}

// table returns the table of symbols in the section i.
func (d *dumper) table(i int) *table {
	t := &table{}
	if i <= 0 || i >= len(d.f.Sections) {
		return t
	}
	s := &d.f.Sections[i]
	if s.Type != objfile.SectionSymtab && s.Type != objfile.SectionDynsym {
		return t
	}
	syms, err := d.f.Symbols(i)
	if err != nil {
		d.errorf("the symbols in section %d cannot be read: %s", i, err)
		return t
	}
	t.syms = syms
	if link := int(s.Link); link > 0 && link < len(d.f.Sections) {
		t.strs = d.strings(link)
	}
	t.vers = d.f.Versions(i)
	return t
}

// dynTable returns the table of symbols that the dynamic section gives.
func (d *dumper) dynTable() *table {
	t := &table{}
	addr, ok := d.tag(tagSymTab)
	if !ok {
		return t
	}
	n := d.dynSymbols()
	b, err := d.memory(addr, n*d.f.SymbolSize())
	if n == 0 || err != nil {
		return t
	}
	t.syms, t.strs = d.f.ParseSymbols(b), d.dynStrings()
	if i := d.f.Find(objfile.SectionDynsym); i >= 0 {
		t.vers = d.f.Versions(i)
	}
	return t
}

// dynSymbols returns the number of the dynamic symbols, which the hash tables
// know.
func (d *dumper) dynSymbols() uint64 {
	if h, ok := d.hash(); ok {
		return uint64(len(h.chains))
	}
	if g, ok := d.gnuHash(); ok {
		if i := d.f.Find(objfile.SectionDynsym); len(g.chains) == 0 && i >= 0 {
			// A table without a symbol does not tell how many there are.
			return d.f.Sections[i].Len / d.f.SymbolSize()
		}
		return uint64(g.first) + uint64(len(g.chains))
	}
	return 0
}

// symbolName returns the name of the symbol i of t with its version.
func (d *dumper) symbolName(t *table, i uint32) (name, version string) {
	y := &t.syms[i]
	if y.Kind() == objfile.SymSection && y.NameOff == 0 {
		return d.sectionName(int(y.Section)), ""
	}
	name = text(t.strs, uint64(y.NameOff))
	version, _ = symbolVersion(t, i, name)
	return name, version
}

// symbolVersion returns the version of the symbol i of t with its @ or @@, and
// the number of a version of another file, or 0.
func symbolVersion(t *table, i uint32, name string) (string, uint16) {
	if t.vers == nil || int(i) >= len(t.vers.Index) {
		return "", 0
	}
	n := t.vers.Index[i]
	hidden := n&0x8000 != 0
	n &= 0x7fff
	if n <= 1 {
		return "", 0
	}
	undefined := t.syms[i].Raw == objfile.IndexUndef
	if v, ok := t.vers.Defined[n]; ok && !undefined {
		switch {
		case v == name:
			return "", 0
		case hidden:
			return "@" + v, 0
		}
		return "@@" + v, 0
	}
	if v, ok := t.vers.Needed[n]; ok {
		return "@" + v, n
	}
	return "@<corrupt>", 0
}

// relocations writes the relocations of the file.
func (d *dumper) relocations() {
	if d.o.useDynamic {
		d.dynRelocations()
		return
	}
	found := false
	for i := range d.f.Sections {
		s := &d.f.Sections[i]
		if s.Type != objfile.SectionRel && s.Type != objfile.SectionRela && s.Type != objfile.SectionRelr || s.Len == 0 {
			continue
		}
		if d.ctx.Err() != nil {
			return
		}
		found = true
		d.relocSection(i)
	}
	if found {
		return
	}
	for _, t := range []uint64{tagRela, tagRel, tagJmpRel, tagRelr} {
		if _, ok := d.tag(t); ok {
			d.printf("\nThere are no static relocations in this file.\n")
			d.printf("To see the dynamic relocations add --use-dynamic to the command line.\n")
			return
		}
	}
	d.printf("\nThere are no relocations in this file.\n")
}

// relocSection writes the relocations of the section i.
func (d *dumper) relocSection(i int) {
	s := &d.f.Sections[i]
	b, err := d.f.Data(i)
	if err != nil {
		d.errorf("the relocations in section %d cannot be read: %s", i, err)
		return
	}
	d.printf("\nRelocation section '%s' at offset 0x%x contains ", d.p.Name(d.sectionName(i)), s.Off)
	if s.Type == objfile.SectionRelr {
		d.relrSection(b, d.table(d.f.Find(objfile.SectionSymtab)))
		return
	}
	list := d.parseRelocs(b, s.Type == objfile.SectionRela)
	d.printf("%d %s:\n", len(list), entries(len(list)))
	d.relocList(list, d.table(int(s.Link)), s.Type == objfile.SectionRela)
}

// entries returns the word for n entries.
func entries(n int) string {
	if n == 1 {
		return "entry"
	}
	return "entries"
}

// dynRelocations writes the relocations that the dynamic section names.
func (d *dumper) dynRelocations() {
	found := false
	kind, _ := d.tag(tagPltRel)
	for _, p := range []struct {
		name     string
		at, size uint64
		add      bool
	}{
		{"REL", tagRel, tagRelSz, false}, {"RELA", tagRela, tagRelaSz, true},
		{"RELR", tagRelr, tagRelrSz, false}, {"PLT", tagJmpRel, tagPltRelSz, kind == tagRela},
	} {
		addr, ok := d.tag(p.at)
		size, _ := d.tag(p.size)
		if !ok || size == 0 {
			continue
		}
		found = true
		off, ok := d.place(addr, size)
		b, err := d.f.Bytes(off, size)
		if !ok || err != nil {
			d.errorf("the '%s' relocations at address 0x%x pass the end of the file", p.name, addr)
			continue
		}
		d.printf("\n'%s' relocation section at offset 0x%x contains %d bytes:\n", p.name, addr, size)
		if p.at == tagRelr {
			d.relrList(b, d.dynTable())
			continue
		}
		d.relocList(d.parseRelocs(b, p.add), d.dynTable(), p.add)
	}
	if !found {
		d.printf("\nThere are no dynamic relocations in this file.\n")
	}
}

// relocList writes the relocations list, whose symbols are in t.
func (d *dumper) relocList(list []reloc, t *table, add bool) {
	wide, w := d.f.Wide, d.o.wide
	switch {
	case !wide && w:
		d.printf(" Offset     Info    Type                Sym. Value  Symbol's Name")
	case !wide:
		d.printf(" Offset     Info    Type            Sym.Value  Sym. Name")
	case w:
		d.printf("    Offset             Info             Type               Symbol's Value  Symbol's Name")
	default:
		d.printf("  Offset          Info           Type           Sym. Value    Sym. Name")
	}
	if add {
		d.printf(" + Addend")
	}
	d.printf("\n")
	for i, r := range list {
		if i%4096 == 0 && d.ctx.Err() != nil {
			return
		}
		name := d.relocName(r.kind)
		field := fmt.Sprintf("%-17.17s", name)
		switch {
		case strings.HasPrefix(name, unknownReloc):
			field = name
		case w:
			field = fmt.Sprintf("%-22s", name)
		}
		switch {
		case !wide:
			d.printf("%08x  %08x %s", r.off, r.info, field)
		case w:
			d.printf("%016x  %016x %s", r.off, r.info, field)
		default:
			d.printf("%012x  %012x %s", r.off&0xffffffffffff, r.info&0xffffffffffff, field)
		}
		d.relocTarget(&r, t, add)
		d.printf("\n")
		if wide && d.f.Machine == objfile.MachineMIPS {
			d.printf("                    Type2: %-17.17s\n", d.relocName(uint32(r.kind2)))
			d.printf("                    Type3: %-17.17s\n", d.relocName(uint32(r.kind3)))
		}
	}
}

// relocTarget writes the symbol and the addend of the relocation r.
func (d *dumper) relocTarget(r *reloc, t *table, add bool) {
	gap := " "
	if !d.f.Wide {
		gap = "   "
	}
	switch {
	case r.sym != 0 && uint64(r.sym) >= uint64(len(t.syms)):
		d.printf(" bad symbol index: %08x", r.sym)
		return
	case r.sym != 0:
		y := &t.syms[r.sym]
		name, version := d.symbolName(t, r.sym)
		if y.Kind() == objfile.SymIFunc && (d.f.Ident[7] == osGNU || d.f.Ident[7] == osFreeBSD) {
			d.printf(" ")
			d.printf("%s()", d.p.Name(name))
			d.printf("%*s%s", 0, "", gap)
		} else {
			d.printf(" %s%s", d.address(y.Value), gap)
			d.printf("%s", d.relocSymbol(name, version, y))
		}
		if add {
			sign, n := '+', uint64(r.add)
			if r.add < 0 {
				sign, n = '-', -n
			}
			d.printf(" %c %x", sign, n)
		}
	case add:
		width := 20
		if !d.f.Wide {
			width = 12
		}
		sign, n := "", uint64(r.add)
		if r.add < 0 {
			sign, n = "-", -n
		}
		d.printf("%*s", width, "")
		d.printf("%s%x", sign, n)
	}
}

// relocSymbol returns the name of a symbol in the list of relocations.
func (d *dumper) relocSymbol(name, version string, y *objfile.ELFSymbol) string {
	if name == "" && y.NameOff == 0 {
		return ""
	}
	return d.cut(name, 22) + d.p.Name(version)
}

// relrSection writes the relative relocations in b.
func (d *dumper) relrSection(b []byte, t *table) {
	unit := int(d.f.Unit())
	count, places := len(b)/unit, 0
	for i := range count {
		if w := d.f.Word(b[i*unit:]); w&1 == 0 {
			places++
		} else {
			places += bits.OnesCount64(w) - 1
		}
	}
	d.printf("%d %s which relocate %d location%s:\n", count, entries(count), places, plural(uint64(places)))
	d.relrList(b, t)
}

// relrList writes the entries of relative relocations in b, and the places
// that each names.
func (d *dumper) relrList(b []byte, t *table) {
	unit := d.f.Unit()
	names := d.nearest(t)
	if d.f.Wide {
		d.printf("Index: Entry            Address           Symbolic Address\n")
	} else {
		d.printf("Index: Entry    Address   Symbolic Address\n")
	}
	d.eachRelr(b, func(i int, w uint64, places []uint64) {
		d.printf("%04d:  %s ", i, d.address(w))
		for k, at := range places {
			if k > 0 {
				d.printf("%*s", 8+int(unit)*2, "")
			}
			d.printf("%s  %s\n", d.address(at), names(at))
		}
		if len(places) == 0 {
			d.printf("\n")
		}
	})
}

// eachRelr calls fn with the number, the word and the places of each entry of
// the relative relocations in b. An even word is the address of one place, and
// the bits of an odd word are the places that follow.
func (d *dumper) eachRelr(b []byte, fn func(i int, w uint64, places []uint64)) {
	unit := d.f.Unit()
	mask := ^uint64(0) >> (64 - 8*unit)
	var base uint64
	var places []uint64
	for i := 0; uint64(len(b)) >= unit; i, b = i+1, b[unit:] {
		if i%1024 == 0 && d.ctx.Err() != nil {
			return
		}
		w := d.f.Word(b)
		places = places[:0]
		if w&1 == 0 {
			fn(i, w, append(places, w))
			base = w + unit
			continue
		}
		for k, rest := uint64(0), w>>1; rest != 0; k, rest = k+1, rest>>1 {
			if rest&1 != 0 {
				places = append(places, (base+k*unit)&mask)
			}
		}
		fn(i, w, places)
		base += (8*unit - 1) * unit
	}
}

// nearest returns a function that names an address by the symbol before it, or
// by its section.
func (d *dumper) nearest(t *table) func(uint64) string {
	type place struct {
		at   uint64
		name string
	}
	var list []place
	for i := range t.syms {
		y := &t.syms[i]
		if k := y.Kind(); y.Raw == objfile.IndexUndef || y.Reserved() || k == objfile.SymTLS || k == objfile.SymFile || k == objfile.SymSection {
			continue
		}
		if name := text(t.strs, uint64(y.NameOff)); name != "" && !strings.HasPrefix(name, "$") {
			list = append(list, place{y.Value, name})
		}
	}
	slices.SortStableFunc(list, func(a, b place) int { return cmp.Compare(a.at, b.at) })
	offset := func(name string, off uint64) string {
		if off == 0 {
			return d.p.Name(name)
		}
		return fmt.Sprintf("%s + 0x%x", d.cut(name, 28), off)
	}
	return func(addr uint64) string {
		i, found := slices.BinarySearchFunc(list, addr, func(p place, a uint64) int { return cmp.Compare(p.at, a) })
		if !found {
			i--
		}
		if i >= 0 {
			return offset(list[i].name, addr-list[i].at)
		}
		for k := range d.f.Sections {
			s := &d.f.Sections[k]
			if s.Flags&objfile.FlagAlloc != 0 && addr >= s.Addr && addr-s.Addr < s.Len {
				return offset(d.sectionName(k), addr-s.Addr)
			}
		}
		return "<unknown>"
	}
}
