package objfile

// Versions holds the versions of the symbols of a dynamic table.
type Versions struct {
	// Index holds the number of the version of each symbol, with the bit
	// 0x8000 for a hidden one.
	Index []uint16
	// Defined and Needed hold the names of the versions by number: those that
	// the file defines, and those that it needs from others.
	Defined, Needed map[uint16]string
	// Base is the number of the version that names the file itself, or 0.
	Base uint16
}

// VerDef is an entry of the table of versions that the file defines.
type VerDef struct {
	// At is the place of the entry in the table.
	At                    uint64
	Rev, Flags, Ndx, Cnt  uint16
	Hash, AuxOff, NextOff uint32
	Aux                   []VerAux
}

// VerNeed is an entry of the table of versions that the file needs.
type VerNeed struct {
	At              uint64
	Rev, Cnt        uint16
	File            uint32
	AuxOff, NextOff uint32
	Aux             []VerAux
}

// VerAux is a name of a version. An entry of VerDef has only At and Name.
type VerAux struct {
	At           uint64
	Hash         uint32
	Flags, Other uint16
	Name, Next   uint32
}

// ParseVerDef reads the table b of the versions that the file defines, with
// at most count entries.
func (f *ELF) ParseVerDef(b []byte, count uint32) []VerDef {
	var out []VerDef
	o, off := f.Order, uint64(0)
	left := len(b) / 8
	for range min(uint64(count), uint64(len(b)/20)) {
		if off > uint64(len(b)) || uint64(len(b))-off < 20 {
			break
		}
		e := b[off:]
		d := VerDef{
			At: off, Rev: o.Uint16(e), Flags: o.Uint16(e[2:]), Ndx: o.Uint16(e[4:]), Cnt: o.Uint16(e[6:]),
			Hash: o.Uint32(e[8:]), AuxOff: o.Uint32(e[12:]), NextOff: o.Uint32(e[16:]),
		}
		at := off + uint64(d.AuxOff)
		for range d.Cnt {
			if left--; left < 0 || at > uint64(len(b)) || uint64(len(b))-at < 8 {
				break
			}
			a := VerAux{At: at, Name: o.Uint32(b[at:]), Next: o.Uint32(b[at+4:])}
			d.Aux = append(d.Aux, a)
			if a.Next == 0 {
				break
			}
			at += uint64(a.Next)
		}
		out = append(out, d)
		if d.NextOff == 0 {
			break
		}
		off += uint64(d.NextOff)
	}
	return out
}

// ParseVerNeed reads the table b of the versions that the file needs, with at
// most count entries.
func (f *ELF) ParseVerNeed(b []byte, count uint32) []VerNeed {
	var out []VerNeed
	o, off := f.Order, uint64(0)
	left := len(b) / 16
	for range min(uint64(count), uint64(len(b)/16)) {
		if off > uint64(len(b)) || uint64(len(b))-off < 16 {
			break
		}
		e := b[off:]
		d := VerNeed{
			At: off, Rev: o.Uint16(e), Cnt: o.Uint16(e[2:]), File: o.Uint32(e[4:]),
			AuxOff: o.Uint32(e[8:]), NextOff: o.Uint32(e[12:]),
		}
		at := off + uint64(d.AuxOff)
		for range d.Cnt {
			if left--; left < 0 || at > uint64(len(b)) || uint64(len(b))-at < 16 {
				break
			}
			a := VerAux{
				At: at, Hash: o.Uint32(b[at:]), Flags: o.Uint16(b[at+4:]), Other: o.Uint16(b[at+6:]),
				Name: o.Uint32(b[at+8:]), Next: o.Uint32(b[at+12:]),
			}
			d.Aux = append(d.Aux, a)
			if a.Next == 0 {
				break
			}
			at += uint64(a.Next)
		}
		out = append(out, d)
		if d.NextOff == 0 {
			break
		}
		off += uint64(d.NextOff)
	}
	return out
}

// Versions returns the versions of the symbols in the section symtab, or nil
// when the file has none for it.
func (f *ELF) Versions(symtab int) *Versions {
	v := &Versions{Defined: map[uint16]string{}, Needed: map[uint16]string{}}
	found := false
	for i := range f.Sections {
		s := &f.Sections[i]
		switch s.Type {
		case SectionVersym:
			if int(s.Link) != symtab {
				continue
			}
			b, err := f.Data(i)
			if err != nil {
				continue
			}
			v.Index = make([]uint16, len(b)/2)
			for k := range v.Index {
				v.Index[k] = f.Order.Uint16(b[k*2:])
			}
			found = true
		case SectionVerdef:
			b, err := f.Data(i)
			if err != nil {
				continue
			}
			strs, _ := f.Strings(i)
			for _, d := range f.ParseVerDef(b, s.Info) {
				if len(d.Aux) == 0 {
					continue
				}
				name, _ := cString(strs, uint64(d.Aux[0].Name))
				if d.Flags&1 != 0 {
					v.Base = d.Ndx
				}
				v.Defined[d.Ndx] = name
			}
		case SectionVerneed:
			b, err := f.Data(i)
			if err != nil {
				continue
			}
			strs, _ := f.Strings(i)
			for _, d := range f.ParseVerNeed(b, s.Info) {
				for _, a := range d.Aux {
					v.Needed[a.Other], _ = cString(strs, uint64(a.Name))
				}
			}
		}
	}
	if !found {
		return nil
	}
	return v
}
