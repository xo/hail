package objfile

import (
	"bytes"
	"encoding/binary"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// objects returns the object files of the cases of nm, by their names.
func objects(t testing.TB) map[string][]byte {
	t.Helper()
	c, err := applettest.ReadCases(filepath.Join("..", "..", ".."), "nm")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][]byte{}
	for _, k := range c.Cases {
		for _, f := range k.Files {
			if strings.HasSuffix(f.Path, "o") {
				out[f.Path] = []byte(f.Data)
			}
		}
	}
	return out
}

// open reads the file data.
func open(data []byte) (*File, error) {
	return OpenReader(bytes.NewReader(data), int64(len(data)))
}

// TestFormats reads the same source in each format, and looks for the letters
// of its symbols.
func TestFormats(t *testing.T) {
	files := objects(t)
	for _, tt := range []struct {
		file   string
		prefix string
		digits int
		sized  bool
	}{
		{"x64.o", "", 16, true}, {"x86.o", "", 8, true}, {"arm.o", "", 8, true},
		{"ppc64.o", "", 16, true}, {"win.o", "", 16, true}, {"mac.o", "_", 16, false},
	} {
		t.Run(tt.file, func(t *testing.T) {
			f, err := open(files[tt.file])
			if err != nil {
				t.Fatal(err)
			}
			if f.Digits != tt.digits || f.Sized != tt.sized || f.Cut {
				t.Errorf("digits %d, sized %v, cut %v", f.Digits, f.Sized, f.Cut)
			}
			syms, err := f.Symbols(false)
			if err != nil {
				t.Fatal(err)
			}
			for name, letter := range map[string]byte{"set": 'T', "data_var": 'D', "ext_fn": 'U', "ro": 'R'} {
				i := slices.IndexFunc(syms, func(s Symbol) bool { return s.Name == tt.prefix+name })
				if i < 0 {
					t.Errorf("no symbol %s", name)
				} else if c := syms[i].Class; c != letter && !(tt.file == "mac.o" && c == 'S') {
					t.Errorf("%s has the letter %c, want %c", name, c, letter)
				}
			}
		})
	}
}

// TestBroken changes the header of a file, which must then give an error or a
// mark, and no wrong answer.
func TestBroken(t *testing.T) {
	good := objects(t)["x64.o"]
	sections := binary.LittleEndian.Uint64(good[40:])
	for _, tt := range []struct {
		name string
		edit func(b []byte) []byte
		err  error
		cut  bool
	}{
		{"whole", func(b []byte) []byte { return b }, nil, false},
		{"cut after the header", func(b []byte) []byte { return b[:64] }, ErrFormat, false},
		{"cut in the header", func(b []byte) []byte { return b[:20] }, ErrFormat, false},
		{"empty", func(b []byte) []byte { return nil }, ErrFormat, false},
		{"unknown class", func(b []byte) []byte { b[4] = 3; return b }, ErrFormat, false},
		{"unknown order", func(b []byte) []byte { b[5] = 0; return b }, ErrFormat, false},
		{"sections past the end", func(b []byte) []byte { b[45] = 1; return b }, ErrFormat, false},
		{"65535 sections", func(b []byte) []byte { b[60], b[61] = 0xff, 0xff; return b }, ErrFormat, false},
		{"small section headers", func(b []byte) []byte { b[58] = 1; return b }, ErrFormat, false},
		{"a section past the end", func(b []byte) []byte { b[sections+2*64+38] = 1; return b }, nil, true},
		{"a wrong name of a section", func(b []byte) []byte { b[sections+2*64+3] = 1; return b }, ErrFormat, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, err := open(tt.edit(slices.Clone(good)))
			if !errors.Is(err, tt.err) {
				t.Fatalf("error = %v, want %v", err, tt.err)
			}
			if err == nil && f.Cut != tt.cut {
				t.Errorf("cut = %v, want %v", f.Cut, tt.cut)
			}
		})
	}
}

// FuzzOpen reads broken object files of each format. The reader must end
// without a panic, and must not take more symbols than the file can hold.
func FuzzOpen(f *testing.F) {
	for _, b := range objects(f) {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		src := NewSource(bytes.NewReader(data), int64(len(data)))
		check := func(src Source) {
			o, err := Open(src)
			if err != nil {
				return
			}
			_ = o.CommonSize()
			for _, dynamic := range []bool{false, true} {
				syms, err := o.Symbols(dynamic)
				if err == nil && len(syms) > len(data) {
					t.Fatalf("%d symbols from %d bytes", len(syms), len(data))
				}
			}
			if len(o.Sections) > len(data) {
				t.Fatalf("%d sections from %d bytes", len(o.Sections), len(data))
			}
		}
		if parts, ok := Universal(src); ok {
			for _, p := range parts {
				check(p.Src)
			}
		}
		check(src)
	})
}
