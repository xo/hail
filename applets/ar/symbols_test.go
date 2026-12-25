package ar

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"fmt"
	"slices"
	"testing"
)

// testSymbol is a symbol of an object file that makeELF writes.
type testSymbol struct {
	name    string
	info    byte
	section uint16
}

// makeELF returns an object file with the symbols syms. With extended, the
// number of its sections is in the size of the section 0, as in a file with
// 65280 sections or more.
func makeELF(wide bool, order binary.ByteOrder, extended bool, syms []testSymbol) []byte {
	strs := []byte{0}
	var table bytes.Buffer
	put := func(b *bytes.Buffer, vals ...any) {
		for _, v := range vals {
			_ = binary.Write(b, order, v)
		}
	}
	for _, s := range append([]testSymbol{{}}, syms...) {
		var name uint32
		if s.name != "" {
			name = uint32(len(strs))
			strs = append(append(strs, s.name...), 0)
		}
		if wide {
			put(&table, elf.Sym64{Name: name, Info: s.info, Shndx: s.section})
		} else {
			put(&table, elf.Sym32{Name: name, Info: s.info, Shndx: s.section})
		}
	}
	class, head, entry := elf.ELFCLASS32, 52, 16
	if wide {
		class, head, entry = elf.ELFCLASS64, 64, 24
	}
	data := elf.ELFDATA2LSB
	if order == binary.ByteOrder(binary.BigEndian) {
		data = elf.ELFDATA2MSB
	}
	ident := [16]byte{0x7f, 'E', 'L', 'F', byte(class), byte(data), 1}
	tableAt, strsAt := head, head+table.Len()
	shoff := strsAt + len(strs)
	num, first := uint16(3), 0
	if extended {
		num, first = 0, 3
	}
	var b bytes.Buffer
	if wide {
		put(&b, elf.Header64{Ident: ident, Type: 1, Version: 1, Shoff: uint64(shoff), Ehsize: 64, Shentsize: 64, Shnum: num, Shstrndx: 2})
	} else {
		put(&b, elf.Header32{Ident: ident, Type: 1, Version: 1, Shoff: uint32(shoff), Ehsize: 52, Shentsize: 40, Shnum: num, Shstrndx: 2})
	}
	b.Write(table.Bytes())
	b.Write(strs)
	for _, s := range []struct{ kind, off, size, link, entry int }{
		{size: first},
		{int(elf.SHT_SYMTAB), tableAt, table.Len(), 2, entry},
		{int(elf.SHT_STRTAB), strsAt, len(strs), 0, 0},
	} {
		if wide {
			put(&b, elf.Section64{Type: uint32(s.kind), Off: uint64(s.off), Size: uint64(s.size), Link: uint32(s.link), Entsize: uint64(s.entry)})
		} else {
			put(&b, elf.Section32{Type: uint32(s.kind), Off: uint32(s.off), Size: uint32(s.size), Link: uint32(s.link), Entsize: uint32(s.entry)})
		}
	}
	return b.Bytes()
}

// TestSymbols reads object files of both sizes of a word and both orders of
// bytes.
func TestSymbols(t *testing.T) {
	syms := []testSymbol{
		{"local", 0<<4 | 2, 1},
		{"global", 1<<4 | 2, 1},
		{"undefined", 1 << 4, 0},
		{"weak", 2<<4 | 1, 1},
		{"", 1 << 4, 1},
		{"unique", 10<<4 | 1, 1},
		{"common", 1<<4 | 1, uint16(elf.SHN_COMMON)},
	}
	want := []string{"global", "weak", "unique", "common"}
	for _, wide := range []bool{false, true} {
		for _, order := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
			for _, extended := range []bool{false, true} {
				t.Run(fmt.Sprintf("wide=%t/%v/extended=%t", wide, order, extended), func(t *testing.T) {
					b := makeELF(wide, order, extended, syms)
					if got := symbols(bytes.NewReader(b), int64(len(b))); !slices.Equal(got, want) {
						t.Errorf("symbols() = %q, want %q", got, want)
					}
					if extended {
						// debug/elf refuses fewer than 65280
						// sections in this form.
						return
					}
					// debug/elf reads the file that makeELF writes.
					f, err := elf.NewFile(bytes.NewReader(b))
					if err != nil {
						t.Fatal(err)
					}
					if all, err := f.Symbols(); err != nil || len(all) != len(syms) {
						t.Errorf("debug/elf reads %d symbols, %v, want %d", len(all), err, len(syms))
					}
				})
			}
		}
	}
}

// TestSymbolsBroken gives symbols each file that is cut short or that has one
// wrong byte. No such file ends the program.
func TestSymbolsBroken(t *testing.T) {
	for _, wide := range []bool{false, true} {
		b := makeELF(wide, binary.LittleEndian, false, []testSymbol{{"name", 1 << 4, 1}})
		for n := range len(b) {
			if got := symbols(bytes.NewReader(b[:n]), int64(n)); got != nil {
				t.Errorf("symbols of the first %d bytes of %d = %q, want none", n, len(b), got)
			}
			for _, v := range []byte{0, 1, 0x7f, 0xff} {
				c := bytes.Clone(b)
				c[n] = v
				symbols(bytes.NewReader(c), int64(len(c)))
			}
		}
	}
}
