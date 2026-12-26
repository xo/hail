package input

import (
	"flag"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

var (
	seed = flag.Uint64("input.seed", 1, "first seed of the comparison with C tmux")
	runs = flag.Int("input.runs", 300, "number of seeds")
)

// compare gives the operations to C tmux and to the model. The first ones make
// everything new. It returns the number of the operation that differs, or -1.
func compare(t *testing.T, bin string, lines []string) int {
	t.Helper()
	want := oracletest.Ask(t, bin, nil, lines)
	m := newModel()
	for i, line := range lines {
		if got := m.do(line); got != want[i] {
			return i
		}
	}
	return -1
}

// report prints what differs after the operation i, and how it came to it.
func report(t *testing.T, bin string, lines []string, i int) {
	t.Helper()
	first := i
	for first > 0 && !strings.HasPrefix(lines[first], "new ") {
		first--
	}
	// The screens that differ can come from the operations before the new.
	list := append([]string(nil), lines[:i+1]...)
	index := "0"
	if f := strings.Fields(lines[i]); len(f) > 1 {
		switch f[0] {
		case "parse", "reset", "free", "mode", "terminal":
			index = f[1]
		}
	}
	list = append(list, "dump "+index)
	want := oracletest.Ask(t, bin, nil, list)
	m := newModel()
	got := make([]string, 0, len(list))
	for _, line := range list {
		got = append(got, m.do(line))
	}
	var steps strings.Builder
	for _, line := range lines[max(first, i-12) : i+1] {
		if f := strings.Fields(line); f[0] == "parse" {
			line = fmt.Sprintf("parse %s %.600q", f[1], unhex(f[2]))
		}
		steps.WriteString("\n  " + line)
	}
	n := len(list)
	a, b := difference(got[n-2], want[n-2])
	c, d := difference(got[n-1], want[n-1])
	t.Errorf("operation %d%s\n got %s\nwant %s\nthe screen\n got %s\nwant %s", i, steps.String(), a, b, c, d)
}

// difference returns the parts of two answers around the first difference.
func difference(a, b string) (string, string) {
	i := 0
	for i < min(len(a), len(b)) && a[i] == b[i] {
		i++
	}
	first := max(i-300, 0)
	return a[first:min(len(a), i+300)], b[first:min(len(b), i+300)]
}

func check(t *testing.T, bin string, lines []string) {
	t.Helper()
	if i := compare(t, bin, lines); i >= 0 {
		report(t, bin, lines, i)
	}
}

func parse(i int, s string) string { return fmt.Sprintf("parse %d %s", i, text(s)) }

// story makes the operations of one run.
func story(seed uint64) []string {
	r := oracletest.Output{Rand: rand.New(rand.NewPCG(seed, 7))}
	lines := []string{fmt.Sprintf("new %d %d %d", 1+r.IntN(24), 1+r.IntN(8), r.IntN(3)*8)}
	for _, o := range []struct {
		op, name string
		most     int
	}{
		{"server", "set-clipboard", 2}, {"server", "get-clipboard", 3}, {"server", "extended-keys", 2},
		{"window", "allow-passthrough", 2}, {"window", "allow-rename", 1}, {"window", "automatic-rename", 1},
		{"window", "cursor-style", 6}, {"window", "allow-set-title", 1}, {"window", "alternate-screen", 1},
		{"window", "scroll-on-clear", 1},
	} {
		n := r.IntN(o.most + 1)
		if r.IntN(3) > 0 {
			n = o.most
		}
		lines = append(lines, fmt.Sprintf("%s %s %d", o.op, o.name, n))
	}
	for c := range 2 {
		lines = append(lines, fmt.Sprintf("client %d %d %d", c, min(r.IntN(4), 1), r.IntN(3)))
	}

	index := r.IntN(3)
	for range 12 {
		if r.IntN(3) == 0 {
			index = r.IntN(3)
		}
		var s strings.Builder
		for range 1 + r.IntN(10) {
			s.WriteString(r.Part())
		}
		for out := s.String(); out != ""; {
			n := len(out)
			if r.IntN(2) == 0 {
				n = 1 + r.IntN(n)
			}
			lines = append(lines, parse(index, out[:n]))
			out = out[n:]
		}

		c := r.IntN(2)
		switch r.IntN(24) {
		case 0, 1, 2:
			lines = append(lines, fmt.Sprintf("wait %s", r.Pick("3", "5", "60", "100", "350", "499", "500", "1000", "5000")))
		case 3, 4, 5:
			lines = append(lines, fmt.Sprintf("palette %d %s %s", c, r.Pick("1", "2", "255", "3", "0"), r.Pick("16777217", "33554433", "8", "-1", "3")))
		case 6, 7, 8:
			lines = append(lines, fmt.Sprintf("clipboard %d %s %s", c, r.Pick("0", "99"), text(r.Pick("", "Hello", "\x00\xff"))))
		case 9:
			lines = append(lines, fmt.Sprintf("cancel %d", c))
		case 10:
			lines = append(lines, fmt.Sprintf("client %d %d %d", c, r.IntN(2), r.IntN(5)))
		case 11:
			lines = append(lines, fmt.Sprintf("colours %d %s %s %d", c, r.Pick("-1", "33554433"), r.Pick("-1", "50331647", "33554432"), r.IntN(3)))
		case 12, 13:
			lines = append(lines, fmt.Sprintf("mode %d %d", r.IntN(2), r.IntN(2)))
		case 14:
			lines = append(lines, fmt.Sprintf("terminal %d %d", r.IntN(2), min(r.IntN(3), 1)))
		case 15:
			lines = append(lines, fmt.Sprintf("reset %d %d", r.IntN(3), r.IntN(2)))
		case 16:
			lines = append(lines, fmt.Sprintf("free %d", r.IntN(3)))
		case 17:
			lines = append(lines, fmt.Sprintf("server %s %d", r.Pick("set-clipboard", "get-clipboard"), r.IntN(3)))
		}
	}
	return lines
}

func TestAgainstOracle(t *testing.T) {
	bin := oracletest.BuildTmux(t, "input")
	const batch = 200
	bytes, operations, failed := 0, 0, 0
	for n := 0; n < *runs && failed < 5; n += batch {
		var lines []string
		for i := n; i < min(n+batch, *runs); i++ {
			lines = append(lines, story(*seed+uint64(i))...)
		}
		for _, line := range lines {
			if f := strings.Fields(line); f[0] == "parse" {
				bytes += len(f[2]) / 2
			}
		}
		operations += len(lines)
		if i := compare(t, bin, lines); i >= 0 {
			report(t, bin, lines, i)
			failed++
		}
	}
	t.Logf("%d operations with %d bytes", operations, bytes)
}

var (
	quoted  = regexp.MustCompile(`'[^']*'|"(?:[^"\\]|\\.)*"`)
	escaped = regexp.MustCompile(`\\(?:[0-7]{1,3}|x[0-9a-fA-F]{1,2}|.)`)
)

// expand replaces the escapes of printf.
func expand(s string) string {
	return escaped.ReplaceAllStringFunc(s, func(e string) string {
		switch e[1] {
		case 'a':
			return "\a"
		case 'b':
			return "\b"
		case 'e':
			return "\x1b"
		case 'n':
			return "\r\n"
		case 'r':
			return "\r"
		case 't':
			return "\t"
		case '\\':
			return "\\"
		case 'x':
			if n, err := strconv.ParseUint(e[2:], 16, 8); err == nil {
				return string([]byte{byte(n)})
			}
		case '0', '1', '2', '3', '4', '5', '6', '7':
			if n, err := strconv.ParseUint(e[1:], 8, 16); err == nil {
				return string([]byte{byte(n)})
			}
		}
		return e
	})
}

// TestRegressInputs gives the texts of the regression scripts of tmux to both
// parsers: each text with an escape in it, and the files that the scripts show.
func TestRegressInputs(t *testing.T) {
	bin := oracletest.BuildTmux(t, "input")
	dir := filepath.Join(oracletest.Dir(t), "regress")
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("no regression scripts: %v", err)
	}
	var lines []string
	texts := 0
	add := func(s string) {
		texts++
		lines = append(lines, "new 40 10 20", parse(0, s), parse(2, s), "wait 1000", "new 8 3 4")
		for i := 0; i < len(s); i += 7 {
			lines = append(lines, parse(1, s[i:min(i+7, len(s))]))
		}
	}
	for _, name := range []string{"allow-passthrough", "allow-rename"} {
		lines = append(lines, "window "+name+" 1")
	}
	lines = append([]string{"new 1 1 0"}, append(lines, "server get-clipboard 1", "server set-clipboard 2")...)
	for _, f := range files {
		name := f.Name()
		if f.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		switch {
		case name == "UTF-8-test.txt", name == "cursor-test.txt", name == "utf8-test.result":
			add(strings.ReplaceAll(string(data), "\n", "\r\n"))
		case strings.HasSuffix(name, ".sh"), strings.HasSuffix(name, ".inc"):
			for _, q := range quoted.FindAllString(string(data), -1) {
				if s := expand(q[1 : len(q)-1]); strings.Contains(s, "\x1b") && len(s) < 1<<16 && !strings.Contains(s, "app=:") {
					add(s)
				}
			}
		}
	}
	check(t, bin, lines)
	t.Logf("%d texts, %d operations", texts, len(lines))
}

// TestEdges gives both parsers what random output seldom has: the limits, and
// states that need several sequences.
func TestEdges(t *testing.T) {
	bin := oracletest.BuildTmux(t, "input")
	const esc = "\x1b"
	var status strings.Builder
	for n := range 7 {
		fmt.Fprintf(&status, esc+"[%d q"+esc+"P$q q"+esc+"\\", n)
	}
	lines := make([]string, 0, 300)
	lines = append(lines, "new 20 5 10", "client 0 1 1", "server get-clipboard 2", "window allow-rename 1")
	for _, s := range []string{
		esc + "[" + strings.Repeat("1", 63) + "mx", esc + "[" + strings.Repeat("0", 64) + "mx",
		esc + "[" + strings.Repeat("1", 65) + "mx", esc + "[" + strings.Repeat("0;", 23) + "31mx",
		esc + "[" + strings.Repeat("0;", 24) + "31mx", esc + "[" + strings.Repeat("0;", 30) + "31mx",
		esc + "[4:1:1:1:1:1:1:1:1:1:1:1mx", esc + "[38:2mx", esc + "[38:2:1:2mx", esc + "[38:5mx", esc + "[48:2::1:2mx", esc + "[38;2;1mx",
		esc + "[1!!!!px", esc + "    qx",
		esc + "[20h\n\nx" + esc + "[20l\ny", esc + "[?6h" + esc + "7" + esc + "[?6l" + esc + "8" + esc + "[?6$p",
		status.String(), esc + "[99 q" + esc + "P$q q" + esc + "\\",
		esc + "]7501;state=working:app=vi" + esc + "\\", esc + "c", esc + "]7501;state=done:msg=/w==" + esc + "\\",
		esc + "]9;9;\"/a b\"\a", esc + "]9;9;\"\"\a", esc + "]9;9;\a", esc + "]9;4;1;5\a" + esc + "]9;4;9;5\a" + esc + "]9;4;1;5x\a",
		esc + "]52;c;+/+/\a" + esc + "]52;c;?\a", esc + "]52;c;QUJD====\a", esc + "]52;c;QU\nJD\a",
		esc + "]133;D;999999999999\a", esc + "]133;C;cmdline_url=" + strings.Repeat("a%20", 500) + "\a",
		esc + "]2;" + strings.Repeat("long ", 900) + "\a", esc + "k" + strings.Repeat("w", 500) + esc + "\\",
	} {
		for i := range 3 {
			lines = append(lines, parse(i, s))
		}
		lines = append(lines, "wait 1")
	}
	// A string has a buffer of 32 bytes that doubles, up to the limit.
	for _, limit := range []int{4096, 5000, 40} {
		lines = append(lines, fmt.Sprintf("server input-buffer-size %d", limit))
		for _, n := range []int{27, 28, 29, 30, 31, 35, 60, 2040, 2050, 4090, 4091, 4092, 4093, 4094, 4095, 4998, 8200} {
			lines = append(lines, parse(0, esc+"]2;"+strings.Repeat("z", n)+"\aA"), parse(0, esc+"]2;short\a"))
		}
	}
	lines = append(lines, "server input-buffer-size 1048576")
	// The time of a string and a pane without a program.
	lines = append(lines, "terminal 0 0", parse(0, esc+"[5n"+esc+"]4;1;?\ax"), "terminal 0 1", "mode 0 1", parse(0, esc+"]2;new\a"+esc+"[5nx"), "mode 0 0")
	lines = append(lines, parse(1, esc+"]2;half"), "wait 4999", parse(1, "x"), "wait 4999", parse(1, "y"), "wait 5001", parse(1, "z\a"), "free 1", "reset 1 1")
	check(t, bin, lines)
}
