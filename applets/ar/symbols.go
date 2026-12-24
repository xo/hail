package ar

import (
	"debug/elf"
	"io"
)

// symbols returns the symbols that the object file r of the size size
// defines for a linker: the global, the weak and the common symbols of an
// ELF file, in the order of its table. It returns none for another file.
func symbols(r io.ReaderAt, size int64) []string {
	var mark [4]byte
	if size < elf.EI_NIDENT {
		return nil
	}
	if _, err := r.ReadAt(mark[:], 0); err != nil || string(mark[:]) != elf.ELFMAG {
		return nil
	}
	f, err := elf.NewFile(io.NewSectionReader(r, 0, size))
	if err != nil {
		return nil
	}
	syms, err := f.Symbols()
	if err != nil {
		return nil
	}
	var names []string
	for _, s := range syms {
		switch elf.ST_BIND(s.Info) {
		case elf.STB_GLOBAL, elf.STB_WEAK, gnuUnique:
		default:
			continue
		}
		if s.Section != elf.SHN_UNDEF && s.Name != "" {
			names = append(names, s.Name)
		}
	}
	return names
}

// gnuUnique is STB_GNU_UNIQUE, the binding of a symbol that one process
// holds once.
const gnuUnique = elf.SymBind(10)
