package smartcols

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// question is a filter and the row that it sees.
type question struct {
	expr string
	row  [len(testNames)]string
}

// testNames and testKinds are the columns of the row of a question, as
// testdata/filter.c has them.
var (
	testNames = [...]string{"S", "T", "N", "M", "B", "F"}
	testKinds = [...]Kind{String, String, Number, Number, Bool, Float}
)

// fields returns the strings of q in the order of testdata/filter.c.
func (q *question) fields() []string {
	return append([]string{q.expr}, q.row[:]...)
}

// ask returns the answer of hail to q, in the form of testdata/filter.c.
func ask(q *question) string {
	f, err := ParseFilter(q.expr, true)
	if err != nil {
		return "parse " + errors.Unwrap(err).Error()
	}
	for _, name := range []string{"count", "max", "min", "sum"} {
		c, err := ParseCounter("n:T:" + name)
		if err != nil {
			return err.Error()
		}
		f.Counters = append(f.Counters, c)
	}
	var unknown []string
	ok := f.Bind(func(name string) (int, Kind, bool) {
		for i, n := range testNames {
			if n == name {
				return i, testKinds[i], true
			}
		}
		unknown = append(unknown, name)
		return 0, String, false
	}, func(string, ...any) {})
	if !ok {
		return "unknown " + strings.Join(unknown, " ")
	}
	cell := func(id int) string { return q.row[id] }
	match, err := f.Match(cell)
	if errno, ok := errors.AsType[syscall.Errno](err); ok {
		return fmt.Sprintf("match %d", map[syscall.Errno]int{syscall.EINVAL: 22, syscall.ERANGE: 34}[errno])
	} else if err != nil {
		return err.Error()
	}
	f.Count(cell)
	s := strconv.FormatBool(match)
	for _, c := range f.Counters {
		s += fmt.Sprintf(" %d", c.Result)
	}
	return s
}

// answersFile holds the answers of the reference. A line holds the strings of
// a question and the answer, each in quotes.
var answersFile = filepath.Join("testdata", "filter.txt")

// TestFilter compares the filters with the answers of libsmartcols of
// util-linux 2.42.4.
func TestFilter(t *testing.T) {
	b, err := os.ReadFile(answersFile)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for line := range strings.Lines(string(b)) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		var q question
		var list []string
		for s := range strings.SplitSeq(strings.TrimSpace(line), "\t") {
			v, err := strconv.Unquote(s)
			if err != nil {
				t.Fatalf("%s: %v", line, err)
			}
			list = append(list, v)
		}
		if len(list) != len(q.row)+2 {
			t.Fatalf("a bad line: %s", line)
		}
		q.expr = list[0]
		copy(q.row[:], list[1:])
		if got := ask(&q); got != list[len(list)-1] {
			t.Errorf("%q: got %q, want %q", list[:len(list)-1], got, list[len(list)-1])
		}
		n++
	}
	if n == 0 {
		t.Error("no answers")
	}
}

// TestFilterErrors checks the filters that crash the reference, or that it
// reads past a character that it does not know.
func TestFilterErrors(t *testing.T) {
	for _, c := range []struct{ expr, want string }{
		{`S =~ T`, "the right side of =~ must be a string"},
		{`S !~ 5`, "the right side of !~ must be a string"},
		{`S =~ !"x"`, "the right side of =~ must be a string"},
		{`S = "x"`, "syntax error, unexpected invalid token, expecting end of file"},
		{`N > -1`, "syntax error, unexpected invalid token"},
		{`(N @`, "syntax error, unexpected invalid token"},
		{`S == "x`, "syntax error, unexpected invalid token"},
		{"S == \"\u00e9\"\u00e9", "syntax error, unexpected invalid token, expecting end of file"},
	} {
		if got := ask(&question{expr: c.expr}); got != "parse "+c.want {
			t.Errorf("%s: got %q, want %q", c.expr, got, c.want)
		}
	}
}

// TestFilterDeep checks the limit of the stack, and long filters.
func TestFilterDeep(t *testing.T) {
	for _, c := range []struct {
		n    int
		s    [3]string
		want string
	}{
		{9997, [3]string{"(", "1", ")"}, "true"},
		{9998, [3]string{"(", "1", ")"}, "parse memory exhausted"},
		{9997, [3]string{"!", "1", ""}, "false"},
		{3332, [3]string{"1&&(", "1", ")"}, "true"},
		{3333, [3]string{"1&&(", "1", ")"}, "parse memory exhausted"},
		{30000, [3]string{"S||", "1", ""}, "true"},
	} {
		got := ask(&question{expr: strings.Repeat(c.s[0], c.n) + c.s[1] + strings.Repeat(c.s[2], c.n)})
		if !strings.HasPrefix(got, c.want) {
			t.Errorf("%d times %q: got %q, want %q", c.n, c.s[0], got, c.want)
		}
	}
}

// TestCounter checks the forms of a counter.
func TestCounter(t *testing.T) {
	for _, c := range []struct{ spec, name, param, err string }{
		{"a", "a", "", ""},
		{":a::SIZE:", "a", "SIZE", ""},
		{"a b:SIZE:sum", "a b", "SIZE", ""},
		{"", "", "", "counter not properly specified"},
		{"::", "", "", "counter not properly specified"},
		{"a:SIZE:SUM", "", "", "unsupported counter type: SUM"},
		{"a:SIZE:sum:x", "", "", "unexpected counter specification: a:SIZE:sum:x"},
	} {
		n, err := ParseCounter(c.spec)
		switch {
		case err != nil:
			if err.Error() != c.err {
				t.Errorf("%q: got %v, want %q", c.spec, err, c.err)
			}
		case c.err != "" || n.Name != c.name || n.param != c.param:
			t.Errorf("%q: got %+v, want %+v", c.spec, n, c)
		}
	}
}

// FuzzParseFilter reads a filter and matches a row with it. A filter that hail
// reads has a value for a row whose columns are strings.
func FuzzParseFilter(f *testing.F) {
	for _, s := range []string{`S=="a" && !(N>=5K or B)`, `F lt 1.5 || S !~ '^a.*b$'`, `S =~ "("`, "20E", "((", `"a`, "S==T==N", "\u00e9"} {
		f.Add(s, "a", "5")
	}
	f.Fuzz(func(t *testing.T, expr, text, number string) {
		q := &question{expr: expr, row: [...]string{text, text, number, number, text, number}}
		if got := ask(q); got != ask(q) {
			t.Errorf("%q: two answers", expr)
		}
		// Parentheses around a filter do not change it.
		if in := (&question{expr: "(" + expr + "\n)", row: q.row}); len(expr) < 1000 && strings.Trim(expr, blanks) != "" {
			a, b := ask(q), ask(in)
			if a != b && !strings.HasPrefix(a, "parse ") {
				t.Errorf("%q: got %q, and %q in parentheses", expr, a, b)
			}
		}
	})
}

// TestDump checks the tree of a filter.
func TestDump(t *testing.T) {
	f, err := ParseFilter(`A =~ "x" and not 1.50`, true)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	w := bufio.NewWriter(&b)
	f.Dump(w)
	w.Flush()
	const want = `{
   "expr": {
      "type": "AND",
      "expr": {
         "type": "REG",
         "param": {
            "column": "A"
         },
         "param": {
            "string": "x"
         }
      },
      "expr": {
         "type": "NOT",
         "param": {
            "float": 1.5
         }
      }
   }
}
`
	if b.String() != want {
		t.Errorf("Dump wrote\n%s", b.String())
	}
}
