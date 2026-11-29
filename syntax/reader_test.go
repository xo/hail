package syntax

import (
	"errors"
	"io"
	"strings"
	"testing"
)

// unitWant is what a test expects of one InputUnit.
type unitWant struct {
	line int
	text string
	// err is true when the unit does not parse.
	err bool
}

// readUnits reads every unit of input with options, and returns them. It
// stops at io.EOF or after an error.
func readUnits(t *testing.T, input string, options ParserOptions) ([]*InputUnit, []error) {
	t.Helper()
	rd := NewReader(strings.NewReader(input))
	var units []*InputUnit
	var errs []error
	for range 100 {
		u, err := rd.ReadCommand(options)
		if errors.Is(err, io.EOF) {
			return units, errs
		}
		units = append(units, u)
		errs = append(errs, err)
	}
	t.Fatalf("ReadCommand(%q) did not end", input)
	return nil, nil
}

// TestReaderOneCommandAtATime checks that Reader ends a command at the first
// new line where the text parses, as bash reads one complete command at a
// time (W28). brush-parser reads the whole program instead.
func TestReaderOneCommandAtATime(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  []unitWant
	}{
		{"lines", "echo a; echo b\necho c", []unitWant{
			{line: 1, text: "echo a; echo b\n"},
			{line: 2, text: "echo c"},
		}},
		{"blank lines and comments", "\n# c\necho a\n", []unitWant{
			{line: 1, text: "\n"},
			{line: 2, text: "# c\n"},
			{line: 3, text: "echo a\n"},
		}},
		{"compound command", "if true\nthen echo a\nfi\necho b\n", []unitWant{
			{line: 1, text: "if true\nthen echo a\nfi\n"},
			{line: 4, text: "echo b\n"},
		}},
		{"here-document with its command", "cat <<EOF; echo x\nbody\nEOF\necho y\n", []unitWant{
			{line: 1, text: "cat <<EOF; echo x\nbody\nEOF\n"},
			{line: 4, text: "echo y\n"},
		}},
		{"two here-documents", "cat <<A <<B\na\nA\nb\nB\n", []unitWant{
			{line: 1, text: "cat <<A <<B\na\nA\nb\nB\n"},
		}},
		{"quote over lines", "echo 'a\nb'\necho c\n", []unitWant{
			{line: 1, text: "echo 'a\nb'\n"},
			{line: 3, text: "echo c\n"},
		}},
		{"line continuation", "echo a \\\nb\necho c\n", []unitWant{
			{line: 1, text: "echo a \\\nb\n"},
			{line: 3, text: "echo c\n"},
		}},
		{"syntax error stops the reading there", "echo a\nfi\necho b\n", []unitWant{
			{line: 1, text: "echo a\n"},
			{line: 2, text: "fi\n", err: true},
		}},
		{"syntax error at the end", "echo a\nif true\n", []unitWant{
			{line: 1, text: "echo a\n"},
			{line: 2, text: "if true\n", err: true},
		}},
		{"error in a long construct", "echo a\nif true; then\n echo b\n )\n echo c\nfi\n", []unitWant{
			{line: 1, text: "echo a\n"},
			{line: 2, text: "if true; then\n echo b\n )\n", err: true},
		}},
		// bash drops the rest of the line after an error in the value of an
		// array, and goes on with the next line.
		{"error in an array goes on", "a=(x & y); echo same\necho next\n", []unitWant{
			{line: 1, text: "a=(x & y); echo same\n", err: true},
			{line: 2, text: "echo next\n"},
		}},
		{"error in an array of lines", "a=(x\n| y)\necho next\n", []unitWant{
			{line: 1, text: "a=(x\n| y)\n", err: true},
			{line: 3, text: "echo next\n"},
		}},
		{"error in an array in a construct", "if true; then\n:\n a=(x ; y)\n echo in\nfi\necho after\n", []unitWant{
			{line: 1, text: "if true; then\n:\n a=(x ; y)\n", err: true},
			{line: 4, text: " echo in\n"},
			{line: 5, text: "fi\n", err: true},
		}},
		{"command substitution over lines", "echo $(echo a\necho b)\necho c\n", []unitWant{
			{line: 1, text: "echo $(echo a\necho b)\n"},
			{line: 3, text: "echo c\n"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			units, errs := readUnits(t, tt.input, DefaultParserOptions())
			if len(units) != len(tt.want) {
				t.Fatalf("read %d units, want %d", len(units), len(tt.want))
			}
			for i, w := range tt.want {
				u := units[i]
				if u.Line != w.line || u.Text != w.text || (errs[i] != nil) != w.err {
					t.Errorf("unit %d = line %d, %q, error %v; want line %d, %q, error %v",
						i, u.Line, u.Text, errs[i], w.line, w.text, w.err)
				}
				if errs[i] == nil && u.Expanded != u.Text {
					t.Errorf("unit %d: Expanded = %q, want the text %q", i, u.Expanded, u.Text)
				}
			}
		})
	}
}

// TestReaderPositions checks that the positions in the tree count from the
// start of each command, with its lines from 1.
func TestReaderPositions(t *testing.T) {
	units, _ := readUnits(t, "echo a\n\nif true\nthen  nosuch\nfi\n", DefaultParserOptions())
	if len(units) != 3 {
		t.Fatalf("read %d units, want 3", len(units))
	}
	u := units[2]
	if u.Line != 3 {
		t.Fatalf("Line = %d, want 3", u.Line)
	}
	c := u.Program.CompleteCommands[0].Items[0].AndOrList.First.Seq[0].(*CommandCompound)
	ifc := c.Command.(*CompoundCommandIfClause)
	loc, ok := ifc.Command.Then.Location()
	if !ok {
		t.Fatal("the then part has no location")
	}
	if loc.Start.Line != 2 || u.Expanded[loc.Start.Offset:loc.End.Offset] != "nosuch" {
		t.Errorf("then part at line %d, text %q; want line 2, %q",
			loc.Start.Line, u.Expanded[loc.Start.Offset:loc.End.Offset], "nosuch")
	}
}

// countingReader counts the bytes that were read from it.
type countingReader struct {
	r io.Reader
	n int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

// TestReaderReadsNoFurther checks that Reader reads no byte past the new
// line that ends a command, so that a command that reads the same input
// finds the rest, as in bash.
func TestReaderReadsNoFurther(t *testing.T) {
	tests := []struct {
		input, first string
	}{
		{"read x\ndata\n", "read x\n"},
		{"echo a # comment\ndata\n", "echo a # comment\n"},
		{"cat <<EOF\nbody\nEOF\ndata\n", "cat <<EOF\nbody\nEOF\n"},
		{"echo a \\\nb\ndata\n", "echo a \\\nb\n"},
		{"echo été\ndata\n", "echo été\n"},
	}
	for _, tt := range tests {
		cr := &countingReader{r: strings.NewReader(tt.input)}
		rd := NewReader(cr)
		u, err := rd.ReadCommand(DefaultParserOptions())
		if err != nil {
			t.Fatalf("ReadCommand(%q): %v", tt.input, err)
		}
		if u.Text != tt.first || cr.n != len(tt.first) {
			t.Errorf("ReadCommand(%q) read %d bytes, text %q; want %d bytes, %q",
				tt.input, cr.n, u.Text, len(tt.first), tt.first)
		}
	}
}

// TestReaderOptionsPerCommand checks that each command reads with the
// options of its own call, as shopt extglob takes effect from the next
// command in bash.
func TestReaderOptionsPerCommand(t *testing.T) {
	off := DefaultParserOptions()
	off.EnableExtendedGlobbing = false
	on := DefaultParserOptions()
	rd := NewReader(strings.NewReader("shopt -s extglob\necho @(a|b)\n"))
	if _, err := rd.ReadCommand(off); err != nil {
		t.Fatalf("first command: %v", err)
	}
	u, err := rd.ReadCommand(on)
	if err != nil {
		t.Fatalf("second command with extglob: %v", err)
	}
	if got := u.Program.String(); got != "echo @(a|b)" {
		t.Errorf("second command = %q, want %q", got, "echo @(a|b)")
	}
	rd = NewReader(strings.NewReader("echo @(a|b)\n"))
	if _, err := rd.ReadCommand(off); err == nil {
		t.Error("echo @(a|b) parses without extglob")
	}
}

// TestReaderReadAll checks that ReadAll reads the rest of the input as one
// program, as the text of a command substitution is read.
func TestReaderReadAll(t *testing.T) {
	rd := NewReader(strings.NewReader("echo a\nif true\nthen echo b\nfi\n"))
	u, err := rd.ReadAll(DefaultParserOptions())
	if err != nil {
		t.Fatal(err)
	}
	if n := len(u.Program.CompleteCommands); n != 2 {
		t.Errorf("ReadAll read %d commands, want 2", n)
	}
	if _, err := rd.ReadAll(DefaultParserOptions()); !errors.Is(err, io.EOF) {
		t.Errorf("second ReadAll: %v, want io.EOF", err)
	}
}

// TestReaderLongCommand checks that a command of many lines reads in time
// that grows with its length, not with its square.
func TestReaderLongCommand(t *testing.T) {
	var b strings.Builder
	b.WriteString("f() {\n")
	for range 20000 {
		b.WriteString("  echo a; x=$((x+1))\n")
	}
	b.WriteString("}\necho done\n")
	units, errs := readUnits(t, b.String(), DefaultParserOptions())
	if len(units) != 2 || errs[0] != nil || errs[1] != nil {
		t.Fatalf("read %d units, errors %v; want 2 with no error", len(units), errs)
	}
}
