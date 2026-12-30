package readelf

import (
	"fmt"
	"time"

	"github.com/xo/hail/applets/internal/objfile"
)

// dynEntry is one entry of the dynamic section.
type dynEntry struct {
	tag, value uint64
}

// loadDynamic reads the entries of the dynamic section. The section of the
// file decides, and the segment in a file without sections.
func (d *dumper) loadDynamic() {
	f := d.f
	var size uint64
	d.dynSect = f.Find(objfile.SectionDynamic)
	if d.dynSect >= 0 {
		s := &f.Sections[d.dynSect]
		d.dynAt, size = s.Off, s.Len
	} else {
		for _, p := range f.Segments {
			if p.Type == objfile.SegmentDynamic {
				d.dynAt, size = p.Off, p.FileLen
				break
			}
		}
	}
	if size == 0 || d.dynAt == 0 {
		return
	}
	b, err := f.Bytes(d.dynAt, size)
	if err != nil {
		d.errorf("the dynamic section at offset 0x%x with 0x%x bytes passes the end of the file", d.dynAt, size)
		return
	}
	unit := f.Unit()
	for ; uint64(len(b)) >= 2*unit; b = b[2*unit:] {
		e := dynEntry{f.Word(b), f.Word(b[unit:])}
		d.dyn = append(d.dyn, e)
		if e.tag == tagNull {
			return
		}
	}
}

// tag returns the value of the first entry with the tag t.
func (d *dumper) tag(t uint64) (uint64, bool) {
	for _, e := range d.dyn {
		if e.tag == t {
			return e.value, true
		}
	}
	return 0, false
}

// place returns the place in the file of the n bytes at the address addr, from
// the segments that the system loads.
func (d *dumper) place(addr, n uint64) (uint64, bool) {
	for _, p := range d.f.Segments {
		if p.Type != objfile.SegmentLoad {
			continue
		}
		if off := addr - p.VAddr; addr >= p.VAddr && off < p.FileLen && n <= p.FileLen-off {
			return p.Off + off, true
		}
	}
	return 0, false
}

// memory returns the n bytes at the address addr.
func (d *dumper) memory(addr, n uint64) ([]byte, error) {
	off, ok := d.place(addr, n)
	if !ok {
		return nil, objfile.ErrCut
	}
	return d.f.Bytes(off, n)
}

// dynStrings returns the table of strings of the dynamic linker.
func (d *dumper) dynStrings() string {
	addr, ok := d.tag(tagStrTab)
	size, sized := d.tag(tagStrSz)
	if ok && sized {
		if b, err := d.memory(addr, size); err == nil {
			return string(b)
		}
	}
	if d.dynSect >= 0 {
		if link := int(d.f.Sections[d.dynSect].Link); link > 0 && link < len(d.f.Sections) {
			return d.strings(link)
		}
	}
	return ""
}

// dynamic writes the entries of the dynamic section.
func (d *dumper) dynamic() {
	if len(d.dyn) == 0 {
		if d.dynAt == 0 {
			d.printf("\nThere is no dynamic section in this file.\n")
		}
		return
	}
	n := uint64(len(d.dyn))
	entries := "entries"
	if n == 1 {
		entries = "entry"
	}
	d.printf("\nDynamic section at offset 0x%x contains %d %s:\n", d.dynAt, n, entries)
	d.printf("  Tag        Type                         Name/Value\n")
	strs := d.dynStrings()
	for _, e := range d.dyn {
		name := dynamicTag(e.tag, d.f.Machine)
		d.printf(" 0x%s (%s)%*s", d.address(e.tag), name, max(27-d.digits()-len(name), 1), "")
		d.printf("%s\n", d.dynValue(e, strs))
	}
}

// digits returns how many columns more an address of 64 bits takes.
func (d *dumper) digits() int {
	if d.f.Wide {
		return 8
	}
	return 0
}

// dynValue returns the text for the value of the entry e.
func (d *dumper) dynValue(e dynEntry, strs string) string {
	v := e.value
	named := func(what string) string {
		s, ok := objfile.Text(strs, v)
		if !ok {
			return fmt.Sprintf("0x%x", v)
		}
		return what + ": [" + d.p.Name(s) + "]"
	}
	flags := func(names []string) string {
		if v == 0 {
			return "Flags: None"
		}
		return "Flags: " + bitNames(v, names)
	}
	if d.f.Machine == objfile.MachineMIPS {
		if s, ok := d.dynValueMIPS(e); ok {
			return s
		}
	}
	switch e.tag {
	case tagNeeded:
		return named("Shared library")
	case tagSoname:
		return named("Library soname")
	case tagRpath:
		return named("Library rpath")
	case tagRunpath:
		return named("Library runpath")
	case tagAuxiliary:
		return named("Auxiliary library")
	case tagFilter:
		return named("Filter library")
	case tagConfig:
		return named("Configuration file")
	case tagDepAudit:
		return named("Dependency audit library")
	case tagAudit:
		return named("Audit library")
	case tagPltRel:
		return dynamicTag(v, d.f.Machine)
	case tagPltRelSz, tagRelaSz, 9, tagStrSz, 11, tagRelSz, 19, 27, 28, 33, tagRelrSz, 37,
		0x6ffffdf6, 0x6ffffdf7, 0x6ffffdf9, 0x6ffffdfa, 0x6ffffdfb:
		return fmt.Sprintf("%d (bytes)", v)
	case tagRelaCount, tagRelCount, tagVerDefNum, tagVerNeedNum:
		return fmt.Sprintf("%d", v)
	case tagFlags:
		return bitNames(v, flags0)
	case tagFlags1:
		return flags(flags1)
	case tagGNUFlags1:
		return flags([]string{"UNIQUE"})
	case 0x6ffffdfc:
		return flags([]string{"PARINIT", "CONFEXP"})
	case 0x6ffffdfd:
		return flags([]string{"LAZYLOAD", "GROUPPERM"})
	case tagPrelinked:
		return time.Unix(int64(v), 0).UTC().Format("2006-01-02T15:04:05")
	case tagBindNow:
		return ""
	case 0x70000001, 0x70000003:
		if d.f.Machine == objfile.MachineAArch64 {
			return ""
		}
	}
	return fmt.Sprintf("0x%x", v)
}

// dynValueMIPS returns the text for the value of an entry that only MIPS has.
func (d *dumper) dynValueMIPS(e dynEntry) (string, bool) {
	switch e.tag {
	case tagMIPSFlags:
		if e.value == 0 {
			return "NONE", true
		}
		return bitNames(e.value, flagsMIPS), true
	case tagMIPSTime:
		return "Time Stamp: " + time.Unix(int64(e.value), 0).UTC().Format("2006-01-02T15:04:05"), true
	case tagMIPSIVersion:
		return "Interface Version: " + d.p.Name(text(d.dynStrings(), e.value)), true
	case 0x70000001, tagMIPSLocalGot, 0x7000000b, 0x70000010, tagMIPSSymCount, 0x70000012,
		0x70000014, 0x70000018, 0x7000001a, 0x7000001c, 0x7000001e, 0x70000021, 0x7000002f:
		return fmt.Sprintf("%d", e.value), true
	}
	return "", false
}
