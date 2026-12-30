package objfile

import (
	"io"

	"github.com/xo/hail/applets/internal/arfile"
)

// Flags says what a section holds.
type Flags uint16

// The flags of a section.
const (
	// Alloc is set when the program has the section in memory.
	Alloc Flags = 1 << iota
	// Contents is set when the file holds the bytes of the section.
	Contents
	// Code and ReadOnly are set for code, and for memory that the program
	// cannot change.
	Code
	ReadOnly
	// Data is set for data that the file holds.
	Data
	// Debug is set for a section of a debugger.
	Debug
	// Small is set for data that a short instruction reaches.
	Small
)

// Section is a section of a file, in the form that nm and size show.
type Section struct {
	Name       string
	Addr, Size uint64
	Flags      Flags
}

// Symbol is a symbol of a file, in the form that nm shows.
type Symbol struct {
	Name string
	// Version is the version of a dynamic symbol with its @ or @@, or "".
	Version     string
	Value, Size uint64
	// Class is the letter of nm.
	Class byte
	// Type is the type in the format sysv, and Section the section.
	Type, Section string

	// Global is true for a symbol that other files see.
	Global bool
	// Undefined is true for a symbol of another file, and Common for one
	// that the linker makes.
	Undefined, Common bool
	// Weak is true for a weak symbol.
	Weak bool
	// Debug is true for a symbol that only a debugger reads, such as the
	// name of a source file.
	Debug bool
	// IFunc is true for an indirect function.
	IFunc bool
	// Special is true for a symbol that marks code or data on ARM, AArch64
	// and RISC-V, such as $a.
	Special bool
	// Sect is a number that symbols of one section share, or is 0 for a
	// symbol outside a section. Start is the address of the section, and End
	// is the address after it.
	Sect       int
	Start, End uint64
	// Stab holds the numbers of a symbol of stabs, or is nil.
	Stab *Stab
}

// Stab holds the fields of a symbol of a debugger in the format stabs.
type Stab struct {
	Other, Kind byte
	Desc        uint16
}

// File is an object file, a program or a library.
type File struct {
	// Digits is the number of hexadecimal digits of an address, 8 or 16.
	Digits int
	// Sized is true when the symbols have a size.
	Sized bool
	// ELF is true for a file in the format ELF.
	ELF bool
	// Cut is true when a section passes the end of the file.
	Cut bool
	// Sections holds the sections.
	Sections []Section
	// symbols returns the symbols, or the dynamic ones. It returns
	// ErrNoTable when the file has no such table.
	symbols func(dynamic bool) ([]Symbol, error)
}

// Symbols returns the symbols of the file in the order of its table. With
// dynamic, it returns those that the dynamic linker reads.
func (f *File) Symbols(dynamic bool) ([]Symbol, error) {
	return f.symbols(dynamic)
}

// CommonSize returns the size of all common symbols.
func (f *File) CommonSize() uint64 {
	syms, err := f.symbols(false)
	if err != nil {
		return 0
	}
	var n uint64
	for _, s := range syms {
		if s.Common {
			n += s.Size
		}
	}
	return n
}

// Open reads the file src in one of the formats ELF, Mach-O and PE. It
// returns ErrFormat for another file.
func Open(src Source) (*File, error) {
	switch {
	case IsELF(src):
		return openELF(src)
	case isMachO(src):
		return openMachO(src)
	}
	return openCOFF(src)
}

// OpenReader is Open for the first size bytes of r.
func OpenReader(r io.ReaderAt, size int64) (*File, error) {
	return Open(NewSource(r, size))
}

// IsArchive reports whether src starts as an archive.
func IsArchive(src Source) bool {
	return arfile.Is(src.r)
}

// class returns the letter of nm for a symbol in a section with the name
// name and the flags fl. It is a small letter. names holds the letters of
// the sections whose name decides.
func class(name string, fl Flags, names []nameClass) byte {
	for _, n := range names {
		if len(name) >= len(n.prefix) && name[:len(n.prefix)] == n.prefix &&
			(len(name) == len(n.prefix) || name[len(n.prefix)] == '$' || name[len(n.prefix)] == '.' || name[len(n.prefix)] >= '0' && name[len(n.prefix)] <= '9') {
			return n.class
		}
	}
	switch {
	case fl&Code != 0:
		return 't'
	case fl&Data != 0 && fl&ReadOnly != 0:
		return 'r'
	case fl&Data != 0 && fl&Small != 0:
		return 'g'
	case fl&Data != 0:
		return 'd'
	case fl&Contents == 0 && fl&Small != 0:
		return 's'
	case fl&Contents == 0:
		return 'b'
	case fl&Debug != 0:
		return 'N'
	case fl&ReadOnly != 0:
		return 'n'
	}
	return '?'
}

// nameClass gives a class to the sections of a name.
type nameClass struct {
	prefix string
	class  byte
}

// special holds the sections whose names decide the class.
var special = [...]nameClass{{".drectve", 'i'}, {".edata", 'e'}, {".idata", 'i'}, {".pdata", 'p'}}

// upper returns the letter c for a global symbol.
func upper(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}
