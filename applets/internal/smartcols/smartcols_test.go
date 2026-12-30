package smartcols

import (
	"bufio"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// The goldens of lsblk, lscpu, lsmem and lsns compare the forms with util-linux. The tests
// here cover the escapes and the shapes that no system of those tests has.

// TestSize checks the sizes with a unit against what util-linux writes.
func TestSize(t *testing.T) {
	for _, c := range []struct {
		n    uint64
		want string
	}{
		{0, "0B"}, {1023, "1023B"}, {1024, "1K"}, {1536, "1.5K"}, {1075, "1K"}, {1100, "1.1K"},
		{2047, "2K"}, {256060514304, "238.5G"}, {1073741312, "1024M"}, {2199023255040, "2T"},
		{1 << 60, "1E"}, {1<<64 - 1, "16E"}, {4000787030016, "3.6T"},
	} {
		if got := Size(c.n); got != c.want {
			t.Errorf("Size(%d) = %q, want %q", c.n, got, c.want)
		}
	}
}

// testTable returns a table with a row below a row, and with values that need
// an escape.
func testTable() *Table {
	return &Table{
		Name:    "things",
		Columns: []Column{{Name: "NAME", Branch: true}, {Name: "N", Kind: Number, Right: true}, {Name: "ON", Kind: Bool}, {Name: "NOTE"}},
		Rows: []*Row{
			{Cells: []string{"a b", "10", "1", "é\x1b"}, Kids: []*Row{{Cells: []string{"c", "x", "", `"q"`}}}},
			{Cells: []string{"d", "", "no", ""}},
		},
		UTF8: true,
	}
}

// write returns what f writes.
func write(f func(w *bufio.Writer)) string {
	var b strings.Builder
	w := bufio.NewWriter(&b)
	f(w)
	w.Flush()
	return b.String()
}

// TestForms checks the forms of a table.
func TestForms(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(t *Table)
		f    func(t *Table, w *bufio.Writer)
		want string
	}{
		{"table", nil, (*Table).WriteTable, "NAME  N ON NOTE\na b  10 1  é\\x1b\n  c   x    \"q\"\nd       no \n"},
		{"no headings", func(t *Table) { t.NoHeadings = true }, (*Table).WriteTable, "a b 10 1  é\\x1b\n  c  x    \"q\"\nd      no \n"},
		{"ASCII", func(t *Table) { t.UTF8 = false }, (*Table).WriteTable, "NAME  N ON NOTE\na b  10 1  \\xc3\\xa9\\x1b\n  c   x    \"q\"\nd       no \n"},
		{"narrow", func(t *Table) { t.Wrap = 13 }, (*Table).WriteTable, "NAME  N ON NO\n           TE\na b  10 1  é\\\n           x1\n           b\n  c   x    \"q\n           \"\nd       no \n"},
		{"raw", nil, (*Table).WriteRaw, "NAME N ON NOTE\na\\x20b 10 1 \\xc3\\xa9\\x1b\nc x  \"q\"\nd  no \n"},
		{"pairs", nil, (*Table).WritePairs, "NAME=\"a b\" N=\"10\" ON=\"1\" NOTE=\"\\xc3\\xa9\\x1b\"\nNAME=\"c\" N=\"x\" ON=\"\" NOTE=\"\\x22q\\x22\"\nNAME=\"d\" N=\"\" ON=\"no\" NOTE=\"\"\n"},
		{"a tree", func(t *Table) { t.Tree = UTF8Tree }, (*Table).WriteTable, "NAME  N ON NOTE\na b  10 1  \u00e9\\x1b\n\u2514\u2500c   x    \"q\"\nd       no \n"},
		{"a raw tree", func(t *Table) { t.Tree = ASCIITree }, (*Table).WriteRaw, "NAME N ON NOTE\na\\x20b 10 1 \\xc3\\xa9\\x1b\n`-c x  \"q\"\nd  no \n"},
		{"no rows", func(t *Table) { t.Rows = nil }, (*Table).WriteTable, ""},
		{
			"JSON lines", nil, func(t *Table, w *bufio.Writer) { t.WriteJSON(w, Lines) },
			"{\"name\":\"a b\",\"n\":10,\"on\":true,\"note\":\"é\\u001b\",\"children\":[{\"name\":\"c\",\"n\":\"x\",\"on\":false,\"note\":\"\\\"q\\\"\"}]}\n" +
				"{\"name\":\"d\",\"n\":null,\"on\":false,\"note\":null}\n",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			tab := testTable()
			if c.set != nil {
				c.set(tab)
			}
			if got := write(func(w *bufio.Writer) { c.f(tab, w) }); got != c.want {
				t.Errorf("got\n%s\nwant\n%s", got, c.want)
			}
		})
	}
}

// TestWidth checks how a table fits in a terminal.
func TestWidth(t *testing.T) {
	for _, c := range []struct {
		width int
		want  string
	}{
		{0, "ID TEXT\n 1 |-one two\n   | | three\n 2 | `-four\n 3 `-five\n"},
		{40, "  ID TEXT\n   1 |-one two\n     | | three\n   2 | `-four\n   3 `-five\n"},
		{13, " ID TEXT\n  1 |-one two\n    | | three\n  2 | `-four\n  3 `-five\n"},
		{10, "ID TEXT\n 1 |-one t\n   | | thr\n 2 | `-fou\n 3 `-five\n"},
		{2, "ID TEXT\n 1 |-on\n   | | \n 2 | `-\n 3 `-fi\n"},
	} {
		tab := &Table{
			Columns: []Column{{Name: "ID", Right: true, Hint: 4}, {Name: "TEXT", Cut: true, Split: true, Branch: true}},
			Rows: []*Row{{Cells: []string{"", ""}, Kids: []*Row{
				{Cells: []string{"1", "one two\nthree"}, Kids: []*Row{{Cells: []string{"2", "four"}}}}, {Cells: []string{"3", "five"}},
			}}},
			Tree: ASCIITree, Width: c.width,
		}
		_, got, _ := strings.Cut(write(tab.WriteTable), "\n")
		_, got, _ = strings.Cut(got, "\n")
		_, want, _ := strings.Cut(c.want, "\n")
		if got != want {
			t.Errorf("the width %d: got\n%s\nwant\n%s", c.width, got, want)
		}
	}
}

// TestParseList checks the lists of columns.
func TestParseList(t *testing.T) {
	find := func(name string) int { return strings.Index("abc", name) }
	for _, c := range []struct {
		list    string
		limit   int
		want    int
		unknown string
		ok      bool
	}{
		{"a", 3, 1, "", true}, {"a,c,b", 3, 3, "", true}, {"a,c,b", 2, 0, "", false}, {"", 3, 0, "", false},
		{"a,,b", 3, 0, "", false}, {",a", 3, 0, "", false}, {"a,x,b", 3, 0, "x,b", false}, {"a,b,", 3, 0, "b,", false},
	} {
		if ids, unknown, ok := ParseList(c.list, c.limit, find); len(ids) != c.want || unknown != c.unknown || ok != c.ok {
			t.Errorf("%q: got %v, %q, %t", c.list, ids, unknown, ok)
		}
	}
}

// TestJSON reads the JSON of a table back.
func TestJSON(t *testing.T) {
	for _, form := range []JSONForm{Pretty, Compact} {
		for _, rows := range []int{0, 1, 2} {
			tab := testTable()
			tab.Rows = tab.Rows[:rows]
			var got map[string][]map[string]any
			s := write(func(w *bufio.Writer) { tab.WriteJSON(w, form) })
			if err := json.Unmarshal([]byte(s), &got); err != nil || len(got["things"]) != rows {
				t.Errorf("form %d with %d rows: got %v, %v in %s", form, rows, got, err, s)
			}
		}
	}
}

// TestEscapes checks the escapes of a value.
func TestEscapes(t *testing.T) {
	if got, n := Encode(`a\x`, true); got != `a\x5cx` || n != 6 {
		t.Errorf("Encode: got %q, %d", got, n)
	}
	if got := Pair("a\"$`\\\n"); got != `a\x22\x24\x60\x5c\x0a` {
		t.Errorf("Pair: got %q", got)
	}
	if got := JSONString("\b\f\n\r\t\x01\\"); got != `"\b\f\n\r\t\u0001\\"` {
		t.Errorf("JSONString: got %q", got)
	}
}

// TestArray checks a column whose values are lists.
func TestArray(t *testing.T) {
	tab := &Table{
		Name: "things", Columns: []Column{{Name: "A", Kind: Array}},
		Rows: []*Row{{Cells: []string{"one\nt\"wo"}}, {Cells: []string{""}}},
	}
	for _, form := range []JSONForm{Pretty, Compact} {
		var got map[string][]map[string][]string
		s := write(func(w *bufio.Writer) { tab.WriteJSON(w, form) })
		if err := json.Unmarshal([]byte(s), &got); err != nil {
			t.Fatalf("form %d: %v in %s", form, err, s)
		}
		if list := got["things"]; len(list) != 2 || !slices.Equal(list[0]["a"], []string{"one", `t"wo`}) || len(list[1]["a"]) != 0 {
			t.Errorf("form %d: got %s", form, s)
		}
	}
}

// TestNumbers checks a column whose values are lists of numbers.
func TestNumbers(t *testing.T) {
	tab := &Table{Name: "x", Columns: []Column{{Name: "A", Kind: Numbers}}, Rows: []*Row{{Cells: []string{"8\n85"}}, {Cells: []string{""}}}}
	const want = "{\"a\":[8,85]}\n{\"a\":[]}\n"
	if s := write(func(w *bufio.Writer) { tab.WriteJSON(w, Lines) }); s != want {
		t.Errorf("got %s, want %s", s, want)
	}
}

// TestShell checks that the names for a shell keep the widths of the names
// that they replace.
func TestShell(t *testing.T) {
	tab := &Table{
		Name: "x", Shell: true,
		Columns: []Column{{Name: "USE%", Right: true}, {Name: "MAJ:MIN"}, {Name: "FS-OPT.X"}},
		Rows:    []*Row{{Cells: []string{"5", "8:1", "a"}}},
	}
	for _, test := range []struct {
		write func(*bufio.Writer)
		want  string
	}{
		{tab.WriteTable, "USE_PCT MAJ_MIN FS_OPT_X\n   5 8:1     a\n"},
		{tab.WriteRaw, "USE_PCT MAJ_MIN FS_OPT_X\n5 8:1 a\n"},
		{tab.WritePairs, "USE_PCT=\"5\" MAJ_MIN=\"8:1\" FS_OPT_X=\"a\"\n"},
	} {
		if got := written(test.write); got != test.want {
			t.Errorf("got:\n%s\nwant:\n%s", got, test.want)
		}
	}
}

// TestColor checks that a color covers each line of its row, with the tree,
// and that only aligned columns have it.
func TestColor(t *testing.T) {
	kid := &Row{Cells: []string{"b", "1\n2"}, Color: "\x1b[31m"}
	tab := &Table{
		Name: "x", NoHeadings: true, Tree: ASCIITree,
		Columns: []Column{{Name: "N", Branch: true}, {Name: "M", Split: true, Kind: Array}},
		Rows:    []*Row{{Cells: []string{"a", ""}, Kids: []*Row{kid}}},
	}
	if got, want := written(tab.WriteTable), "a   \n\x1b[31m`-b 1\x1b[0m\n\x1b[31m    2\x1b[0m\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := written(tab.WriteRaw); strings.Contains(got, "\x1b") {
		t.Errorf("raw lines have a color: %q", got)
	}
}

// written returns what write writes.
func written(write func(*bufio.Writer)) string {
	var b strings.Builder
	w := bufio.NewWriter(&b)
	write(w)
	w.Flush()
	return b.String()
}
