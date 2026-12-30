package readelf

import (
	"fmt"
	"strings"

	"github.com/xo/hail/applets/internal/objfile"
)

// symbols writes the tables of symbols.
func (d *dumper) symbols() {
	if d.o.useDynamic && d.o.symbols {
		d.dynSymbolTable()
		return
	}
	for i := range d.f.Sections {
		s := &d.f.Sections[i]
		if s.Type != objfile.SectionSymtab && s.Type != objfile.SectionDynsym || s.Type == objfile.SectionSymtab && !d.o.symbols {
			continue
		}
		if d.ctx.Err() != nil {
			return
		}
		d.symbolSection(i)
	}
}

// symbolSection writes the table of symbols in the section i.
func (d *dumper) symbolSection(i int) {
	s := &d.f.Sections[i]
	name := d.p.Name(d.sectionName(i))
	size := d.f.SymbolSize()
	if s.Entry != size {
		if s.Entry == 0 {
			d.printf("\nSymbol table '%s' has a sh_entsize of zero!\n", name)
		} else {
			d.printf("\nSymbol table '%s' has an sh_entsize of 0x%x, not 0x%x\n", name, s.Entry, size)
		}
		return
	}
	t := d.table(i)
	d.printf("\nSymbol table '%s' contains %d %s:\n", name, s.Len/size, entries(int(min(s.Len/size, 2))))
	d.symbolList(t, i)
}

// dynSymbolTable writes the symbols that the dynamic section gives.
func (d *dumper) dynSymbolTable() {
	t := d.dynTable()
	if len(t.syms) == 0 {
		d.printf("\nDynamic symbol information is not available for displaying symbols.\n")
		return
	}
	d.printf("\nSymbol table for image contains %d %s:\n", len(t.syms), entries(len(t.syms)))
	d.symbolList(t, d.f.Find(objfile.SectionDynsym))
}

// symbolList writes the symbols of t.
func (d *dumper) symbolList(t *table, section int) {
	d.printf("   Num:    Value  ")
	if d.f.Wide {
		d.printf("        ")
	}
	d.printf("Size Type    Bind   ")
	if d.o.extra && !d.f.Wide {
		d.printf("Vis+Other  Ndx(SecName) Name [+ Version Info]\n")
	} else if d.o.extra {
		d.printf("Vis+Other Ndx(SecName) Name [+ Version Info]\n")
	} else {
		d.printf("Vis      Ndx Name\n")
	}
	for i := range t.syms {
		if i%4096 == 0 && d.ctx.Err() != nil {
			return
		}
		d.symbol(t, uint32(i))
	}
}

// size returns the size of a symbol in the base of the options.
func (d *dumper) size(n uint64) string {
	switch d.o.base {
	case 8:
		return fmt.Sprintf("%5o", n)
	case 10:
		return fmt.Sprintf("%5d", n)
	case 16:
		return fmt.Sprintf("0x%05x", n)
	}
	if n > 99999 {
		return fmt.Sprintf("0x%x", n)
	}
	return fmt.Sprintf("%5d", n)
}

// symbol writes the symbol i of t.
func (d *dumper) symbol(t *table, i uint32) {
	y, os := &t.syms[i], d.f.Ident[7]
	d.printf("%6d: %s %s %-7s %-6s %-7s", i, d.address(y.Value), d.size(y.Size),
		symbolType(y.Kind(), d.f.Machine, os), symbolBind(y.Bind(), os), symbolSeen[y.Other&3])
	if more := y.Other &^ 3; more != 0 {
		d.printf(" [%s] ", d.symbolOther(more))
	}
	ndx := d.symbolSection16(y)
	d.printf(" %4s ", ndx)
	if d.o.extra {
		where := ""
		if y.Raw != objfile.IndexUndef && !y.Reserved() {
			where = "(" + d.p.Name(d.sectionName(int(y.Section))) + ")"
		}
		d.printf("%s ", pad(where, 9))
	}
	name := text(t.strs, uint64(y.NameOff))
	if y.Kind() == objfile.SymSection && y.NameOff == 0 && int(y.Section) < len(d.f.Sections) {
		name = d.sectionName(int(y.Section))
	}
	width := 21
	if d.o.extra {
		width = 1 << 30
	}
	version, need := symbolVersion(t, i, name)
	if version == "" {
		d.printf("%s\n", d.cut(name, width))
		return
	}
	tail := ""
	if need != 0 {
		tail = fmt.Sprintf(" (%d)", need)
	}
	width -= len(version) + len(tail)
	name = d.cut(name, abs(width))
	if width < 0 && !d.o.wide {
		// The reference takes a width below zero as the width of a column.
		name = pad(name, -width)
	}
	d.printf("%s%s%s\n", name, d.p.Name(version), tail)
}

// abs returns n without its sign.
func abs(n int) int {
	return max(n, -n)
}

// symbolSection16 returns the text for the section of the symbol y.
func (d *dumper) symbolSection16(y *objfile.ELFSymbol) string {
	switch {
	case y.Raw == objfile.IndexUndef:
		return "UND"
	case y.Raw == objfile.IndexAbs:
		return "ABS"
	case y.Raw == objfile.IndexCommon:
		return "COM"
	case d.f.Machine == objfile.MachineX8664 && y.Raw == 0xff02:
		return "LARGE_COM"
	case d.f.Machine == objfile.MachineMIPS && y.Raw >= 0xff00 && y.Raw <= 0xff04:
		return [...]string{"ACOM", "TEXT", "DATA", "SCOM", "SUND"}[y.Raw-0xff00]
	case y.Raw >= 0xff00 && y.Raw <= 0xff1f:
		return fmt.Sprintf("PRC[0x%04x]", y.Raw)
	case y.Raw >= 0xff20 && y.Raw <= 0xff3f:
		return fmt.Sprintf("OS [0x%04x]", y.Raw)
	case y.Reserved() || y.Raw == objfile.IndexExtension && y.Section == objfile.IndexExtension:
		return fmt.Sprintf("RSV[0x%04x]", y.Raw)
	case uint64(y.Section) >= uint64(len(d.f.Sections)):
		return fmt.Sprintf("BAD[0x%x]", y.Section)
	}
	return fmt.Sprintf("%3d", y.Section)
}

// symbolOther returns the text for the bits n of st_other, which belong to
// the processor.
func (d *dumper) symbolOther(n byte) string {
	switch d.f.Machine {
	case objfile.MachinePPC64:
		if n&0x1f == 0 && n>>5 < 7 {
			k := n >> 5
			if k == 1 {
				return "<localentry>: 1"
			}
			return fmt.Sprintf("<localentry>: %d", 1<<k)
		}
	case objfile.MachineAArch64, objfile.MachineRISCV:
		if n&0x80 == 0 {
			break
		}
		name := "VARIANT_PCS"
		if d.f.Machine == objfile.MachineRISCV {
			name = "VARIANT_CC"
		}
		if rest := n &^ 0x80; rest != 0 {
			return fmt.Sprintf("%s | %x", name, rest)
		}
		return name
	case objfile.MachineMIPS:
		switch n {
		case 0x4:
			return "OPTIONAL"
		case 0x8:
			return "MIPS PLT"
		case 0x20:
			return "MIPS PIC"
		case 0x80:
			return "MICROMIPS"
		case 0xa0:
			return "MICROMIPS, MIPS PIC"
		case 0xf0:
			return "MIPS16"
		}
	}
	return fmt.Sprintf("<other>: %x", n)
}

// hashTable is the table DT_HASH.
type hashTable struct {
	buckets, chains []uint32
}

// maxHash bounds the entries of a hash table.
const maxHash = 1 << 26

// words reads n numbers of size bytes at the address addr.
func (d *dumper) words(addr, n, size uint64) ([]uint32, bool) {
	if n > maxHash {
		return nil, false
	}
	b, err := d.memory(addr, n*size)
	if err != nil {
		return nil, false
	}
	out := make([]uint32, n)
	for i := range out {
		if size == 8 {
			v := d.f.Order.Uint64(b[i*8:])
			if v > maxHash {
				return nil, false
			}
			out[i] = uint32(v)
			continue
		}
		out[i] = d.f.Order.Uint32(b[i*4:])
	}
	return out, true
}

// hash returns the table DT_HASH.
func (d *dumper) hash() (hashTable, bool) {
	addr, ok := d.tag(tagHash)
	if !ok {
		return hashTable{}, false
	}
	// Alpha and S/390 of 64 bits have entries of 8 bytes.
	size := uint64(4)
	if d.f.Wide && (d.f.Machine == 0x9026 || d.f.Machine == objfile.MachineS390) {
		size = 8
	}
	h, ok := d.words(addr, 2, size)
	if !ok {
		return hashTable{}, false
	}
	buckets, ok := d.words(addr+2*size, uint64(h[0]), size)
	if !ok {
		return hashTable{}, false
	}
	chains, ok := d.words(addr+(2+uint64(h[0]))*size, uint64(h[1]), size)
	return hashTable{buckets, chains}, ok
}

// gnuTable is the table DT_GNU_HASH.
type gnuTable struct {
	first           uint32
	buckets, chains []uint32
}

// gnuHash returns the table DT_GNU_HASH.
func (d *dumper) gnuHash() (gnuTable, bool) {
	addr, ok := d.tag(tagGNUHash)
	if !ok {
		return gnuTable{}, false
	}
	h, ok := d.words(addr, 4, 4)
	if !ok {
		return gnuTable{}, false
	}
	g := gnuTable{first: h[1]}
	at := addr + 16 + uint64(h[2])*d.f.Unit()
	if g.buckets, ok = d.words(at, uint64(h[0]), 4); !ok {
		return gnuTable{}, false
	}
	at += 4 * uint64(h[0])
	last := uint32(0)
	for _, b := range g.buckets {
		last = max(last, b)
	}
	if last < g.first {
		// No bucket has a symbol.
		return g, true
	}
	// The last chain ends with an odd number.
	n := uint64(last-g.first) + 1
	if g.chains, ok = d.words(at, n, 4); !ok {
		return gnuTable{}, false
	}
	for g.chains[len(g.chains)-1]&1 == 0 {
		more, ok := d.words(at+4*uint64(len(g.chains)), 1, 4)
		if !ok || len(g.chains) > maxHash {
			return gnuTable{}, false
		}
		g.chains = append(g.chains, more[0])
	}
	return g, true
}

// histogram writes how long the lists of the hash tables are.
func (d *dumper) histogram() {
	if h, ok := d.hash(); ok && len(h.buckets) > 0 {
		lengths := make([]int, len(h.buckets))
		seen := make([]bool, len(h.chains))
		for i, b := range h.buckets {
			for n := b; n != 0 && uint64(n) < uint64(len(h.chains)); n = h.chains[n] {
				if seen[n] {
					d.errorf("histogram chain links to itself")
					break
				}
				seen[n] = true
				lengths[i]++
			}
		}
		d.lengths("", lengths)
	} else if _, has := d.tag(tagHash); has && !ok {
		d.errorf("the table DT_HASH cannot be read")
	}
	g, ok := d.gnuHash()
	if _, has := d.tag(tagGNUHash); has && !ok {
		d.errorf("the table DT_GNU_HASH cannot be read")
	}
	if !ok || len(g.chains) == 0 {
		return
	}
	// ends holds the place where the chain of each symbol ends.
	ends := make([]int, len(g.chains))
	for i := len(ends) - 1; i >= 0; i-- {
		ends[i] = i
		if g.chains[i]&1 == 0 && i+1 < len(ends) {
			ends[i] = ends[i+1]
		}
	}
	lengths := make([]int, len(g.buckets))
	for i, b := range g.buckets {
		if b >= g.first && b != 0 && uint64(b-g.first) < uint64(len(ends)) {
			lengths[i] = ends[b-g.first] - int(b-g.first) + 1
		}
	}
	d.lengths(" `.gnu.hash'", lengths)
}

// lengths writes the histogram of the lengths of lists.
func (d *dumper) lengths(name string, lengths []int) {
	longest, all := 0, 0
	for _, n := range lengths {
		longest, all = max(longest, n), all+n
	}
	counts := make([]int, longest+1)
	for _, n := range lengths {
		counts[n]++
	}
	d.printf("\nHistogram for%s bucket list length (total of %d bucket%s):\n", name, len(lengths), plural(uint64(len(lengths))))
	d.printf(" Length  Number     %% of total  Coverage\n")
	covered := 0
	for n, c := range counts {
		d.printf("%7d  %-10d (%5.1f%%)", n, c, float64(c)*100/float64(len(lengths)))
		if n > 0 {
			covered += n * c
			d.printf("    %5.1f%%", float64(covered)*100/float64(all))
		}
		d.printf("\n")
	}
}

// versionFlags returns the names of the flags n of a version.
func versionFlags(n uint16) string {
	if n == 0 {
		return "none"
	}
	var out []string
	for i, name := range []string{"BASE", "WEAK", "INFO"} {
		if n&(1<<i) != 0 {
			out = append(out, name)
			n &^= 1 << i
		}
	}
	if n != 0 {
		out = append(out, "<unknown>")
	}
	return strings.Join(out, " | ")
}

// versions writes the sections with the versions of the symbols.
func (d *dumper) versions() {
	f, found := d.f, false
	for i := range f.Sections {
		s := &f.Sections[i]
		switch s.Type {
		case objfile.SectionVerdef, objfile.SectionVerneed, objfile.SectionVersym:
		default:
			continue
		}
		if d.ctx.Err() != nil {
			return
		}
		found = true
		b, err := f.Data(i)
		if err != nil {
			d.errorf("the versions in section %d cannot be read: %s", i, err)
			continue
		}
		title, count := "Version definition", int(s.Info)
		switch s.Type {
		case objfile.SectionVerneed:
			title = "Version needs"
		case objfile.SectionVersym:
			title, count = "Version symbols", len(b)/2
		}
		d.printf("\n%s section '%s' contains %d %s:\n", title, d.p.Name(d.sectionName(i)), count, entries(count))
		d.printf(" Addr: 0x%016x  Offset: 0x%08x  Link: %d (%s)\n", s.Addr, s.Off, s.Link, d.p.Name(d.sectionName(int(s.Link))))
		switch s.Type {
		case objfile.SectionVerdef:
			d.versionDefs(b, i)
		case objfile.SectionVerneed:
			d.versionNeeds(b, i)
		default:
			d.versionSymbols(b, int(s.Link))
		}
	}
	if !found {
		d.printf("\nNo version information found in this file.\n")
	}
}

// versionName returns the string at the place off for the section i.
func (d *dumper) versionName(i int, off uint32) string {
	link := int(d.f.Sections[i].Link)
	if link <= 0 || link >= len(d.f.Sections) {
		return "<corrupt>"
	}
	return d.p.Name(text(d.strings(link), uint64(off)))
}

// versionDefs writes the versions in b, which the file defines.
func (d *dumper) versionDefs(b []byte, section int) {
	for _, v := range d.f.ParseVerDef(b, d.f.Sections[section].Info) {
		d.printf("  %s: Rev: %d  Flags: %s  Index: %d  Cnt: %d  ", hash06(v.At), v.Rev, versionFlags(v.Flags), v.Ndx, v.Cnt)
		for i, a := range v.Aux {
			if i == 0 {
				d.printf("Name: %s\n", d.versionName(section, a.Name))
				continue
			}
			d.printf("  %s: Parent %d: %s\n", hash06(a.At), i, d.versionName(section, a.Name))
		}
		if len(v.Aux) == 0 {
			d.printf("\n")
		}
	}
}

// versionNeeds writes the versions in b, which the file needs from others.
func (d *dumper) versionNeeds(b []byte, section int) {
	for _, v := range d.f.ParseVerNeed(b, d.f.Sections[section].Info) {
		d.printf("  %s: Version: %d  File: %s  Cnt: %d\n", hash06(v.At), v.Rev, d.versionName(section, v.File), v.Cnt)
		for _, a := range v.Aux {
			d.printf("  %s:   Name: %s  Flags: %s  Version: %d\n", hash06(a.At), d.versionName(section, a.Name), versionFlags(a.Flags), a.Other)
		}
	}
}

// hash06 returns n as %#06x of C writes it, which leaves out the start of a
// zero.
func hash06(n uint64) string {
	if n == 0 {
		return "000000"
	}
	return fmt.Sprintf("0x%04x", n)
}

// versionSymbols writes the number of the version of each symbol.
func (d *dumper) versionSymbols(b []byte, symtab int) {
	t := d.f.Versions(symtab)
	n := len(b) / 2
	for i := range n {
		if i%4 == 0 {
			if d.ctx.Err() != nil {
				return
			}
			d.printf("  %03x:", i)
		}
		v := d.f.Order.Uint16(b[i*2:])
		cell := ""
		switch v {
		case 0:
			cell = "   0 (*local*)    "
		case 1:
			cell = "   1 (*global*)   "
		default:
			mark := " "
			if v&0x8000 != 0 {
				mark = "h"
			}
			name := "<corrupt>"
			if t != nil {
				if s, ok := t.Defined[v&0x7fff]; ok {
					name = s
				}
				if s, ok := t.Needed[v&0x7fff]; ok {
					name = s
				}
			}
			cell = fmt.Sprintf("%4x%s", v&0x7fff, mark) + "(" + d.p.Name(name) + pad(")", max(12-columns(name), columns(name)-12))
		}
		d.printf("%s", cell)
		if i%4 == 3 || i == n-1 {
			d.printf("\n")
		}
	}
}
