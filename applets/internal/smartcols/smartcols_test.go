package smartcols

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"
)

// The goldens of lsblk and lscpu compare the forms with util-linux. The tests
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
		Columns: []Column{{Name: "NAME"}, {Name: "N", Kind: Number, Right: true}, {Name: "ON", Kind: Bool}, {Name: "NOTE"}},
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
