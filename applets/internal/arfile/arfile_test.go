package arfile

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// head returns the header of a member with the name name and the size size.
func head(name string, size int) string {
	return fmt.Sprintf("%-16s%-12d%-6d%-6d%-8o%-10d`\n", name, 0, 0, 0, 0o644, size)
}

// member returns a member with its header.
func member(name, data string) string {
	if len(data)%2 != 0 {
		return head(name, len(data)) + data + "\n"
	}
	return head(name, len(data)) + data
}

// table returns a table of symbols of GNU with the names names, which all
// point to the member at start.
func table(start uint32, names ...string) string {
	b := binary.BigEndian.AppendUint32(nil, uint32(len(names)))
	for range names {
		b = binary.BigEndian.AppendUint32(b, start)
	}
	return string(b) + strings.Join(names, "\x00") + "\x00"
}

func TestRead(t *testing.T) {
	const start = "!<arch>\n"
	tests := []struct {
		name, data string
		members    []string
		symbols    []string
		thin       bool
	}{
		{name: "empty", data: start},
		{name: "short names", data: start + member("a.o/", "1") + member("b.o/", "22"), members: []string{"a.o=1", "b.o=22"}},
		{
			name:    "long names of GNU",
			data:    start + member("//", "a_long_name_of_one.o/\nx.o/\n") + member("/0", "1") + member("/22", "2"),
			members: []string{"a_long_name_of_one.o=1", "x.o=2"},
		},
		{name: "a name of BSD", data: start + member("#1/8", "long.o\x00\x00body"), members: []string{"long.o=body"}},
		{
			name:    "a table of symbols",
			data:    start + member("/", table(68+20, "f", "g")) + member("a.o/", "1"),
			members: []string{"a.o=1"}, symbols: []string{"f", "g"},
		},
		{
			name: "a thin archive", thin: true,
			data:    "!<thin>\n" + member("//", "sub/a.o/\nb.o/\n") + head("/0", 100) + head("/9", 7),
			members: []string{"sub/a.o=", "b.o="},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := strings.NewReader(tt.data)
			if !Is(r) {
				t.Fatal("Is = false")
			}
			a, err := Read(r, r.Size())
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, m := range a.Members {
				s := m.Name + "="
				if !a.Thin {
					b := make([]byte, m.Size)
					if _, err := r.ReadAt(b, m.Off); err != nil {
						t.Fatal(err)
					}
					s += string(b)
				}
				got = append(got, s)
			}
			if !slices.Equal(got, tt.members) || a.Thin != tt.thin {
				t.Errorf("members = %q (thin %v), want %q (thin %v)", got, a.Thin, tt.members, tt.thin)
			}
			syms, err := a.Index()
			if err != nil {
				t.Fatal(err)
			}
			var names []string
			for _, s := range syms {
				names = append(names, s.Name)
			}
			if !slices.Equal(names, tt.symbols) || a.HasIndex() != (tt.symbols != nil) {
				t.Errorf("symbols = %q, want %q", names, tt.symbols)
			}
		})
	}
}

// FuzzRead reads broken archives. The reader must end without a panic, and
// each member and symbol must be one of the file.
func FuzzRead(f *testing.F) {
	f.Add([]byte("!<arch>\n" + member("/", table(88, "f", "g")) + member("a.o/", "1")))
	f.Add([]byte("!<arch>\n" + member("//", "a_long_name_of_one.o/\n") + member("/0", "1")))
	f.Add([]byte("!<arch>\n" + member("#1/8", "long.o\x00\x00body")))
	f.Add([]byte("!<arch>\n" + member("__.SYMDEF", "\x08\x00\x00\x00\x00\x00\x00\x00\x08\x00\x00\x00\x02\x00\x00\x00f\x00") + member("a", "1")))
	f.Add([]byte("!<thin>\n" + member("//", "sub/a.o/\n") + head("/0", 100)))
	f.Fuzz(func(t *testing.T, data []byte) {
		a, err := Read(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return
		}
		for _, m := range a.Members {
			if m.Off < 0 || m.Size < 0 || !a.Thin && !m.Cut && m.Off+m.Size > int64(len(data)) {
				t.Fatalf("the member %q is at %d with the size %d, outside %d bytes", m.Name, m.Off, m.Size, len(data))
			}
		}
		syms, err := a.Index()
		if err != nil {
			return
		}
		n := 0
		for _, s := range syms {
			n += len(s.Name) + 1
		}
		if n > len(data) && len(syms) > len(data) {
			t.Fatalf("%d symbols from %d bytes", len(syms), len(data))
		}
	})
}
