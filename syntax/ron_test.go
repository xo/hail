package syntax

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// ron writes a value in the form that the snapshot tests of brush-parser
// hold: RON, as serde writes it through the pretty printer that insta uses.
// The tests compare what it writes with the snapshots in
// testdata/brush/snapshots.
//
// It uses no reflection, so that the tests run under TinyGo. Each type that
// a snapshot holds gets a method, in a test file, that writes it with the
// calls below.
//
// The layout follows these rules, read from the snapshots:
//
//   - A struct with named fields writes its name, "(", a new line, each
//     field as "name: value," on a line of its own one level deeper, and ")"
//     at the level of the struct.
//   - A tuple, such as Word("cat", span), writes its name and its members in
//     "(" and ")", separated by ", ", on the current line. It adds no level.
//   - A sequence writes "[", a new line, each member followed by "," on a
//     line of its own one level deeper, and "]". An empty one writes "[]".
//   - An option writes "None" or "Some(value)".
//   - A level is two spaces.
type ron struct {
	b     strings.Builder
	depth int

	// redactLoc writes "[location]" for every field named loc, as the
	// redaction of the parser tests of brush-parser does.
	redactLoc bool
}

// field is one named field of a struct.
type field struct {
	name  string
	write func()
}

// String returns what was written.
func (r *ron) String() string {
	return r.b.String()
}

// raw writes s as it is.
func (r *ron) raw(s string) {
	r.b.WriteString(s)
}

// newline writes a new line, and the indent of the current level.
func (r *ron) newline() {
	r.b.WriteByte('\n')
	for range r.depth {
		r.b.WriteString("  ")
	}
}

// str writes s as a quoted string. Inside the quotes it escapes a backslash,
// a double quote, a single quote, a tab, a carriage return and a new line.
// It writes a character that is not graphic, or that extends the character
// before it, as \u{hex}. It writes every other character as it is. This is
// what the escape_debug of Rust does for a char.
func (r *ron) str(s string) {
	r.b.WriteByte('"')
	for _, c := range s {
		switch {
		case c == '\\':
			r.b.WriteString(`\\`)
		case c == '"':
			r.b.WriteString(`\"`)
		case c == '\'':
			r.b.WriteString(`\'`)
		case c == '\t':
			r.b.WriteString(`\t`)
		case c == '\r':
			r.b.WriteString(`\r`)
		case c == '\n':
			r.b.WriteString(`\n`)
		case c == 0:
			r.b.WriteString(`\0`)
		case !unicode.IsGraphic(c) || isGraphemeExtend(c):
			r.b.WriteString(`\u{` + strconv.FormatInt(int64(c), 16) + `}`)
		default:
			r.b.WriteRune(c)
		}
	}
	r.b.WriteByte('"')
}

// isGraphemeExtend reports whether c has the Unicode property
// Grapheme_Extend, which is the general categories Mn and Me and the property
// Other_Grapheme_Extend. The escape_debug of Rust escapes such a character,
// such as the variation selector U+FE0F, because it joins the character
// before it.
func isGraphemeExtend(c rune) bool {
	return unicode.In(c, unicode.Mn, unicode.Me, unicode.Other_Grapheme_Extend)
}

// int writes an integer.
func (r *ron) int(n int) {
	r.b.WriteString(strconv.Itoa(n))
}

// boolean writes true or false.
func (r *ron) boolean(v bool) {
	r.b.WriteString(strconv.FormatBool(v))
}

// unit writes a unit variant or a unit struct, such as None or Sequence.
func (r *ron) unit(name string) {
	r.b.WriteString(name)
}

// tuple writes a tuple struct or a tuple variant. An empty name writes a bare
// tuple, such as ("a", "b").
func (r *ron) tuple(name string, members ...func()) {
	r.b.WriteString(name)
	r.b.WriteByte('(')
	for i, m := range members {
		if i != 0 {
			r.b.WriteString(", ")
		}
		m()
	}
	r.b.WriteByte(')')
}

// strct writes a struct with named fields, or a struct variant.
func (r *ron) strct(name string, fields ...field) {
	r.b.WriteString(name)
	r.b.WriteByte('(')
	r.depth++
	for _, f := range fields {
		r.newline()
		r.b.WriteString(f.name)
		r.b.WriteString(": ")
		if r.redactLoc && f.name == "loc" {
			r.str("[location]")
		} else {
			f.write()
		}
		r.b.WriteByte(',')
	}
	r.depth--
	r.newline()
	r.b.WriteByte(')')
}

// seq writes a sequence of n members, calling member for each.
func (r *ron) seq(n int, member func(i int)) {
	if n == 0 {
		r.b.WriteString("[]")
		return
	}
	r.b.WriteByte('[')
	r.depth++
	for i := range n {
		r.newline()
		member(i)
		r.b.WriteByte(',')
	}
	r.depth--
	r.newline()
	r.b.WriteByte(']')
}

// option writes None when present is false, and Some(value) when it is true.
func (r *ron) option(present bool, write func()) {
	if !present {
		r.b.WriteString("None")
		return
	}
	r.tuple("Some", write)
}

// position writes a Position as a SourcePosition of brush-parser.
func (r *ron) position(p Position) {
	r.strct("SourcePosition",
		field{"byte_offset", func() { r.int(p.Offset) }},
		field{"line", func() { r.int(p.Line) }},
		field{"column", func() { r.int(p.Column) }},
	)
}

// span writes a Span as a SourceSpan of brush-parser.
func (r *ron) span(s Span) {
	r.strct("SourceSpan",
		field{"start", func() { r.position(s.Start) }},
		field{"end", func() { r.position(s.End) }},
	)
}

// snapshotDir is the folder that holds the snapshots of brush-parser.
var snapshotDir = filepath.Join("testdata", "brush", "snapshots")

// readSnapshot returns the value that the snapshot file name holds: the text
// after the header between the two lines of "---", with no final new line.
func readSnapshot(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(snapshotDir, name+".snap"))
	if err != nil {
		t.Fatalf("reading the snapshot %s: %v", name, err)
	}
	text := string(body)
	if !strings.HasPrefix(text, "---\n") {
		t.Fatalf("reading the snapshot %s: it does not start with ---", name)
	}
	_, value, ok := strings.Cut(text[len("---\n"):], "\n---\n")
	if !ok {
		t.Fatalf("reading the snapshot %s: it has no end of its header", name)
	}
	return strings.TrimRight(value, "\n")
}

// matchSnapshot fails the test when got differs from the snapshot name, and
// shows the first line that differs.
func matchSnapshot(t *testing.T, name, got string) {
	t.Helper()
	want := readSnapshot(t, name)
	if got == want {
		return
	}
	gl, wl := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(gl) || i < len(wl); i++ {
		var g, w string
		if i < len(gl) {
			g = gl[i]
		}
		if i < len(wl) {
			w = wl[i]
		}
		if g != w {
			t.Errorf("snapshot %s differs at line %d:\n got: %q\nwant: %q\n\ngot all:\n%s", name, i+1, g, w, got)
			return
		}
	}
}

// TestRONLayout writes a value of each kind of the layout, and compares it
// with text taken from the snapshots of brush-parser.
func TestRONLayout(t *testing.T) {
	t.Parallel()
	r := &ron{}
	r.strct("TokenizerResult",
		field{"input", func() { r.str("a 'b'\t\"c\"\\é\x01") }},
		field{"result", func() {
			r.seq(1, func(int) {
				r.tuple("Word", func() { r.str("cat") }, func() {
					r.span(Span{Start: Position{0, 1, 1}, End: Position{3, 1, 4}})
				})
			})
		}},
		field{"empty", func() { r.seq(0, nil) }},
		field{"none", func() { r.option(false, nil) }},
		field{"some", func() { r.option(true, func() { r.boolean(true) }) }},
	)
	want := `TokenizerResult(
  input: "a \'b\'\t\"c\"\\é\u{1}",
  result: [
    Word("cat", SourceSpan(
      start: SourcePosition(
        byte_offset: 0,
        line: 1,
        column: 1,
      ),
      end: SourcePosition(
        byte_offset: 3,
        line: 1,
        column: 4,
      ),
    )),
  ],
  empty: [],
  none: None,
  some: Some(true),
)`
	if got := r.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// TestSnapshotsAreRead reads every snapshot, so that a file that the tests
// cannot read fails here and not in the middle of another test.
func TestSnapshotsAreRead(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir(snapshotDir)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".snap")
		if !ok {
			continue
		}
		if readSnapshot(t, name) == "" {
			t.Errorf("snapshot %s holds no value", name)
		}
		n++
	}
	// A test that reads nothing passes, so guard the count.
	if want := 222; n != want {
		t.Errorf("read %d snapshots, want %d. %s", n, want, fmt.Sprint(snapshotDir))
	}
}
