//go:build linux && !tinygo

package smartcols

import (
	"bufio"
	"bytes"
	"context"
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var record = flag.Bool("record", false, "write testdata/filter.txt with the answers of libsmartcols")

// newReference compiles testdata/filter.c with the library of the host, and
// returns the program.
func newReference(t *testing.T) string {
	t.Helper()
	if b, err := exec.Command("lsblk", "--version").Output(); err != nil || strings.TrimSpace(string(b)) != "lsblk from util-linux 2.42.4" {
		t.Skip("the host has no util-linux 2.42.4")
	}
	prog := filepath.Join(t.TempDir(), "filter")
	if b, err := exec.Command("cc", "-O", "-o", prog, "testdata/filter.c", "-lsmartcols").CombinedOutput(); err != nil {
		t.Skipf("no libsmartcols to compile with: %v: %s", err, b)
	}
	return prog
}

// askReference returns the answers of the reference to list.
func askReference(t *testing.T, prog string, list []question) []string {
	t.Helper()
	var in bytes.Buffer
	for _, q := range list {
		for _, s := range q.fields() {
			in.WriteString(s + "\x00")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, prog)
	cmd.Stdin, cmd.Env, cmd.Dir = &in, []string{"LC_ALL=C.UTF-8"}, t.TempDir()
	out, err := cmd.Output()
	answers := strings.Split(string(out), "\x00")
	if err != nil || len(answers) != len(list)+1 {
		t.Fatalf("%d answers to %d questions: %v", len(answers)-1, len(list), err)
	}
	return answers[:len(list)]
}

// The parts of the random filters and rows.
var (
	randomValues = []string{
		"S", "T", "N", "M", "B", "F", "S", "N", "0", "1", "5", "2K", "1KiB", "15E", "20E", "007", "18446744073709551616", "0.0", "1.5", "5.0", "0.25",
		"true", "false", "TRUE", `""`, `" "`, `"a"`, `'a'`, `"5"`, `"05"`, `" 5 "`, `"1.5"`, `"true"`, `"yes"`, `"no"`, `"0"`, "\"\u00e9\"", `"nan"`, `"-1"`, "X", "a-b",
	}
	randomPatterns = []string{`"a"`, `"^a$"`, `'.'`, `""`, `"[0-9]+$"`, `"a|5"`, `"(a)\1"`, `"("`, `"[a"`, `"^ a"`, `"T"`, `"[[:alpha:]]"`, `5`, `S`, `true`}
	randomOps      = []string{"==", "!=", "<", "<=", ">", ">=", "EQ", "ne", "lt", "LE", "gt", "GE"}
	randomTokens   = []string{"(", ")", "!", "NOT", "&&", "||", "==", "<", "=~", "!~", "and", "OR", "'"}
	randomCells    = []string{
		"", "", "a", "aa", "A", " a ", "b", "0", "1", "5", " 5", "05", "+5", "-1", "-5", "-0", "1.5", "5.0", "1e3", "0x10", "inf", "nan", "2048", "5K",
		"18446744073709551615", "18446744073709551616", "true", "True", "false", "yes", "Y", "no", "n", "\u00e9", " ", "123456789.125", "0.00001", "1e5000",
	}
)

// randomExpr returns a filter with operators that are at most depth deep.
func randomExpr(r *rand.Rand, depth int) string {
	pick := func(list []string) string { return list[r.IntN(len(list))] }
	if depth == 0 || r.IntN(5) == 0 {
		return pick(randomValues)
	}
	blank := []string{"", " "}[r.IntN(2)]
	switch r.IntN(8) {
	case 0:
		return "!" + blank + randomExpr(r, depth-1)
	case 1, 2:
		return "(" + randomExpr(r, depth-1) + blank + ")"
	case 3:
		return randomExpr(r, depth-1) + " " + []string{"=~", "!~"}[r.IntN(2)] + blank + pick(randomPatterns)
	case 4, 5:
		return randomExpr(r, depth-1) + " " + []string{"&&", "||", "AND", "or"}[r.IntN(4)] + " " + randomExpr(r, depth-1)
	}
	return randomExpr(r, depth-1) + " " + pick(randomOps) + " " + randomExpr(r, depth-1)
}

// randomQuestion returns a filter and a row. One filter of eight is a list of
// tokens in no order.
func randomQuestion(r *rand.Rand) question {
	var q question
	if r.IntN(8) > 0 {
		q.expr = randomExpr(r, 1+r.IntN(3))
	} else {
		for range 1 + r.IntN(6) {
			list := randomTokens
			if r.IntN(2) == 0 {
				list = randomValues
			}
			q.expr += list[r.IntN(len(list))] + " "
		}
	}
	for i := range q.row {
		q.row[i] = randomCells[r.IntN(len(randomCells))]
		// Half of the values have the type of their column.
		if r.IntN(2) == 0 {
			q.row[i] = [...]string{"a", "5", "5", "0", "1", "1.5"}[i]
		}
	}
	return q
}

// refused reports whether got refuses a filter that crashes the reference, or
// that has no message there: one whose operator =~ or !~ has no string on the
// right.
func refused(got string) bool {
	return strings.HasPrefix(got, "parse the right side of ")
}

// TestFilterRandom compares random filters with libsmartcols.
func TestFilterRandom(t *testing.T) {
	prog := newReference(t)
	n := 8000
	if testing.Short() {
		n = 1000
	}
	r := rand.New(rand.NewPCG(309, 0))
	list := make([]question, n)
	for i := range list {
		list[i] = randomQuestion(r)
	}
	bad, seen := 0, make(map[string]int)
	for i, want := range askReference(t, prog, list) {
		got := ask(&list[i])
		seen[strings.Fields(want + " none")[0]]++
		if got != want && !refused(got) && bad < 20 {
			bad++
			t.Errorf("%q: got %q, want %q", list[i].fields(), got, want)
		}
	}
	t.Logf("the answers of the reference: %v", seen)
}

// recorded holds the filters of testdata/filter.txt. The reference answers
// each for every row of recordedRows, and for some random filters.
var (
	recorded = []string{
		"S", "!S", "N", "B", "F", `S==""`, `S=="a"`, `"a" == S`, `S != "a"`, `S<"b"`, "S==5", "S==1.5", "S==true", "S=~'^a'", "S!~'^a'", `S=~""`, "S==T", "T==N", "N==T",
		"N==5", "N==5.0", `N=="5"`, "N==true", "N>4", "N<1K", "N =~ '^5$'", "N==M", "N==F", "B==true", "B==1", `B=="true"`, "B =~ 'true'", "B!=false", "F>1", "F==1.5", `F=="1.5"`,
		"F==true", "1||N==S", "N==S||1", "S=='a'&&N==5||B", "S=='a'||N==5&&B", "!S==false", "NOT (S EQ 'a' and N ge 5)", "(N==5)=='true'", "(N==5) =~ 't'", "5 =~ '5'",
		"1.0=='1'", "1000000.0=='1e+06'", "0.1==0.10", "16E", "15EiB>14E", "5k", "5.5K", "20ZiB", "A B", "(S", "(S S", "S)", "S ==", "== S", "S =~ '('", "S && FOO || BAR", "'a", "!", "()",
	}
	recordedRows = [][len(testNames)]string{
		{},
		{"a", "5", "5", "0", "1", "1.5"},
		{" a ", "x", "2048", "2048", "no", "nan"},
		{"5", "18446744073709551616", "-1", "5", "yes", "x"},
	}
)

// TestRecord writes the answers of the reference, with the flag -record.
func TestRecord(t *testing.T) {
	if !*record {
		t.Skip("the flag -record is not there")
	}
	prog := newReference(t)
	var list []question
	for _, expr := range recorded {
		for _, row := range recordedRows {
			list = append(list, question{expr, row})
		}
	}
	r := rand.New(rand.NewPCG(2424, 0))
	for range 400 {
		list = append(list, randomQuestion(r))
	}
	b := []byte("# The answers of libsmartcols of util-linux 2.42.4 to filters, which TestRecord\n" +
		"# writes with testdata/filter.c. Do not edit.\n")
	seen := make(map[string]bool)
	for i, want := range askReference(t, prog, list) {
		line := ""
		for _, s := range append(list[i].fields(), want) {
			line += fmt.Sprintf("\t%+q", s)
		}
		// The errors of the parser do not depend on the row.
		key := line
		if strings.HasPrefix(want, "parse ") {
			key = list[i].expr
		}
		if refused(ask(&list[i])) || seen[key] {
			continue
		}
		seen[key] = true
		b = append(b, line[1:]+"\n"...)
	}
	if err := os.WriteFile(answersFile, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestDumpRandom compares the trees of random filters with those of lsfd. The
// process 0 has no files, so lsfd looks at no name of a column.
func TestDumpRandom(t *testing.T) {
	newReference(t)
	r := rand.New(rand.NewPCG(336, 0))
	compared := 0
	for range 300 {
		expr := randomExpr(r, 1+r.IntN(4))
		f, err := ParseFilter(expr, true)
		if err != nil {
			continue
		}
		var b bytes.Buffer
		w := bufio.NewWriter(&b)
		f.Dump(w)
		w.Flush()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		cmd := exec.CommandContext(ctx, "lsfd", "-p", "0", "--debug-filter", "-Q", expr)
		cmd.Env = []string{"LC_ALL=C.UTF-8"}
		// The names of these filters are no columns of lsfd, which says so
		// after its tree and fails.
		want, _ := cmd.Output()
		cancel()
		if b.String() != string(want) {
			t.Fatalf("%q: got\n%s\nwant\n%s", expr, b.String(), want)
		}
		compared++
	}
	t.Logf("%d trees", compared)
}
