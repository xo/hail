package applettest

import (
	"testing"

	"github.com/xo/terminfo"
)

// TestTerminfo decodes each entry of the terminfo database of a case.
func TestTerminfo(t *testing.T) {
	for _, term := range terminals {
		ti, err := terminfo.Decode(terminfoEntry(term.name, term.colors))
		if err != nil {
			t.Fatalf("%s: %v", term.name, err)
		}
		got, ok := ti.Nums[terminfo.MaxColors]
		if !ok {
			got = -1
		}
		if got != term.colors || len(ti.Names) == 0 || ti.Names[0] != term.name {
			t.Errorf("%s: names %q, colors %d, want %d", term.name, ti.Names, got, term.colors)
		}
	}
}

// TestTerms checks the terminal in memory.
func TestTerms(t *testing.T) {
	var a, b struct{ n int }
	terms := NewTerms(Terminal{Rows: 5}.Size(), &a)
	if !terms.IsTerminal(&a) || terms.IsTerminal(&b) || terms.IsTerminal([]byte{}) {
		t.Fatal("IsTerminal is wrong")
	}
	if ws, err := terms.Size(&a); err != nil || ws.Rows != 5 || ws.Cols != 80 {
		t.Errorf("Size = %v, %v", ws, err)
	}
	if _, err := terms.Attr(&b); err == nil {
		t.Error("Attr of a pipe did not fail")
	}
}

// TestZone reads a zone of the database of the test.
func TestZone(t *testing.T) {
	if zoneFS() == nil {
		t.Skip("no database of time zones")
	}
	if _, err := ReadZone("/usr/share/zoneinfo/Asia/Tokyo"); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadZone("/etc/localtime"); err == nil {
		t.Error("ReadZone read a file outside the database")
	}
}
