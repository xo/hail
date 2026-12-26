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

	"github.com/xo/hail/guests/tmux/internal/char/tmuxtest"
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

// source makes random output of a program.
type source struct{ *rand.Rand }

func (r source) pick(list ...string) string { return list[r.IntN(len(list))] }

func (r source) number() string {
	switch r.IntN(12) {
	case 0:
		return ""
	case 1:
		return "0"
	case 2:
		return r.pick("255", "256", "9999", "65536", "2147483639", "2147483640", "2147483648", "99999999999")
	case 3:
		return r.pick("1:2", ":", "4:3", "4:5", "4:0", "38:2:1:2:3", "38:2::1:2:3", "48:5:200", "58:2::9:8:7", "58:5:300", "1:2:3:4:5:6:7:8")
	case 4:
		return fmt.Sprint(r.IntN(300))
	}
	return fmt.Sprint(1 + r.IntN(12))
}

func (r source) numbers(most int) string {
	list := make([]string, r.IntN(most+1))
	for i := range list {
		list[i] = r.number()
	}
	return strings.Join(list, ";")
}

func (r source) text() string {
	switch r.IntN(8) {
	case 0:
		return r.pick("é", "漢字", "👍", "👩\u200d🚀", "e\u0301", "\u3000", "🇩🇪", "ㄱ", "\u200d", "❤\ufe0f", "👍🏽")
	case 1:
		return r.pick("\xc3", "\xf0\x9f", "\xff", "\x80", "\xe2\x82", "\xed\xa0\x80", "\xf0\x80\x80\x80")
	case 2:
		return strings.Repeat(r.pick("x", " ", "lqk", "漢"), 1+r.IntN(30))
	}
	return r.pick("a", "hello world", " ", "  ", "one two three", "tmux", "qqqxxx", "~!@#$%")
}

func (r source) end() string { return r.pick("\x1b\\", "\x1b\\", "\a", "\a", "\x18", "\x1b", "") }

func (r source) colour() string {
	return r.pick("red", "rgb:11/22/33", "#102030", "rgb:ffff/0000/8080", "?", "?", "none", "grey50", "cmy:0/1/0.5", "")
}

// modes holds every private mode that the parser knows, and a few more.
var modes = strings.Fields("1 3 6 7 12 25 47 1000 1001 1002 1003 1004 1005 1006 1047 1049 2004 2026 2031 8 1048 5")

func (r source) command() string {
	switch r.IntN(20) {
	case 0:
		return r.pick("0", "2", "", "00", "4294967296") + ";" + r.pick("title", "", "#(id) x", "t\xc3\xa9", "bad\xff", "a\\b", "#{pane_id}")
	case 1, 2:
		s := "4"
		for range 1 + r.IntN(3) {
			s += ";" + r.pick("1", "2", "255", "256", "-1", "", " 3", "+4", "x", "99999999999999999999") + ";" + r.colour()
		}
		return s
	case 3:
		return "7;" + r.pick("file:///tmp", "", "/x y", "\xff", "file://h/a#(b)")
	case 4, 5:
		return "8;" + r.pick("", "id=a", "id=b:x=y", "id=a:id=b", "id=", "x", "id=a:id=") + r.pick(";", ";", ";", "", ":") + r.pick("", "", "http://a", "http://b;c", "\xffz")
	case 6:
		return "9;" + r.pick("4;", "4;", "4", "9;", "5;") + r.pick("0", "1;50", "2;100", "3;7", "4", "5;1", "1;101", "1;", "1;x", "1;0099", "", ";", "/tmp/a b", "\"/q\"", "\"", "/\xc3\xa9~_-.", "rel")
	case 7, 8:
		return r.pick("10", "11", "12") + ";" + r.colour()
	case 9:
		return "104" + r.pick("", ";", ";1", ";1;2;255", ";256", ";x", ";;", ";-1", "; 2", ";1;x;2")
	case 10:
		return r.pick("110", "111", "112") + r.pick("", ";", ";x")
	case 11, 12, 13:
		return "133;" + r.pick("A", "A;k=s", "N;aid=1;k=c;x", "P;k=i", "P;k=ss;k=s", "B", "I", "C", "D", "D;0", "D;1", "D;256", "D;-1", "D;x",
			"D;", "D;=1", "D;1=2", "D;;3", "D;3;x=1", "D; 7", "D;+8", "D;9 ", "C;cmdline_url=ls%20-l", "C;x;cmdline_url=a%5cb", "C;cmdline_url=%", "C;cmdline_url=%00",
			"C;cmdline_url=%2", "C;cmdline_url=%zz", "C;cmdline_url=", "C;cmdline_url=%ff", "C;cmdline_url=%23%28x", "C;cmdline=a", "Cx", "", "Z", "AA")
	case 14, 15, 16:
		return "52;" + r.pick("c", "", "p", "ccq", "xyz", "s0", "c;") + r.pick(";", ";", ";", "") +
			r.pick("?", "?", "SGVsbG8=", "SGVsbG8", "SGVs bG8=", "SGVsbG9=", "QQ==", "QQ= =", "QR==", "QQ==x", "=", "", "@@@", "SGVs", " ")
	case 17, 18:
		return "7501;" + r.status()
	}
	return r.pick("999;x", "52", "4x;1", "7501;?", "133", "8", ";", "x")
}

func (r source) status() string {
	list := make([]string, 0, 3)
	list = append(list, "state="+r.pick("idle", "working", "done", "blocked", "blocked", "error", "clear", "bad", " idle ", ""))
	for range r.IntN(3) {
		list = append(list, r.pick("kind=input", "kind= x y ", "kind=", "app=vi", "app= #(x)", "app="+strings.Repeat("a", 33), "app=\xff",
			"msg=SGVsbG8=", "msg=SGVsbG8", "msg=QUI", "msg=@", "msg=QQBC", "msg=/w==", "id=1", "id", " id =x", "other=1", "", "x", "kind="+strings.Repeat("k", 33)))
	}
	r.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
	return strings.Join(list, ":")
}

// sequence returns one part of the output, which can be wrong or incomplete.
func (r source) sequence() string {
	const esc = "\x1b"
	switch r.IntN(26) {
	case 0, 1, 2, 3, 4:
		return r.text()
	case 5, 6:
		return r.pick("\r\n", "\n", "\t", "\t", "\b", "\r", "\v", "\f", "\a", "\x0e", "\x0f", "\x00", "\x7f", "\x18", "\x05")
	case 7, 8, 9:
		return esc + "[" + r.numbers(5) + "m"
	case 10, 11, 12, 13:
		return esc + "[" + r.numbers(2) + r.pick(strings.Split("ABCDEFGHIJKLMPSTXZ@`bbbcdfghlnrsu", "")...)
	case 14, 15:
		return esc + "[?" + r.pick(modes...) + r.pick("", "", ";"+r.pick(modes...)) + r.pick("h", "h", "l", "$p")
	case 16:
		return esc + "[" + r.pick("4", "34", "4;34", "20") + r.pick("h", "l", "$p")
	case 17:
		return esc + r.pick("7", "8", "=", ">", "D", "E", "H", "M", "c", "#8", "(0", "(B", ")0", ")B", "(A", "#3", "Z", "%G", "    q", "\\", "(0x\x0ey")
	case 18, 19, 20, 21:
		return esc + "]" + r.command() + r.end()
	case 22:
		return esc + "P" + r.pick("$q q", "$q", "$qm", "$q qx", "tmux;"+esc+esc+"[31m", "tmux;", "1;2qabc", "q", ":2", "0;1:q", "+qx", "$$q q", "2 3q", "?1q", "1?q",
			"1;2147483648qz", "\x00\x18q\x00x") + r.end()
	case 23:
		return r.pick(esc+"_Gq=1;x", esc+"_G", esc+"_apc title", esc+"_Gab", esc+"kname", esc+"k", esc+"k\xff", esc+"k#(x) y", esc+"Xsos", esc+"^pm") + r.end()
	case 24:
		return esc + "[" + r.pick("?996n", "5n", "6n", ">c", ">0q", ">q", ">1c", ">4;1m", ">4;2m", ">4m", ">4n", "?1;1;0S", "?2;1;0S", "?1;3;4S", "?1;2;3;4S",
			"2 q", "5 q", " q", "0 q", "7 q", "3J", "3;1J", "!p", "?c", "1 2m", "1<2m", "<3m", "????m", "1$$$$p", "c", "1c")
	}
	return esc + "[" + r.pick("14", "15", "16", "18", "19", "22;0", "22;2", "23;0", "23;2", "23;1", "22", "3;1;2;18", "3;1", "8;1;2;14", "9;1;18", "9", "1;18", "99;18", "22;0;23;0;18") + "t"
}

// mutate changes a few bytes.
func (r source) mutate(s string) string {
	b := []byte(s)
	for range r.IntN(4) {
		if len(b) == 0 {
			break
		}
		i := r.IntN(len(b))
		switch r.IntN(3) {
		case 0:
			b[i] = byte(r.IntN(256))
		case 1:
			b = append(b[:i], b[i+1:]...)
		case 2:
			b = append(b[:i+1], b[i:]...)
		}
	}
	return string(b)
}

// empties are the fields of OSC 7501 in which an empty text differs from none
// for C tmux. The port draws the status line one time less then.
func empties(s string) bool {
	return strings.Contains(s, "app") || strings.Contains(s, "msg")
}

// story makes the operations of one run.
func story(seed uint64) []string {
	r := source{rand.New(rand.NewPCG(seed, 7))}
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
			part := r.sequence()
			if r.IntN(6) == 0 && !empties(part) {
				part = r.mutate(part)
			}
			s.WriteString(part)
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
			lines = append(lines, fmt.Sprintf("wait %s", r.pick("3", "5", "60", "100", "350", "499", "500", "1000", "5000")))
		case 3, 4, 5:
			lines = append(lines, fmt.Sprintf("palette %d %s %s", c, r.pick("1", "2", "255", "3", "0"), r.pick("16777217", "33554433", "8", "-1", "3")))
		case 6, 7, 8:
			lines = append(lines, fmt.Sprintf("clipboard %d %s %s", c, r.pick("0", "99"), text(r.pick("", "Hello", "\x00\xff"))))
		case 9:
			lines = append(lines, fmt.Sprintf("cancel %d", c))
		case 10:
			lines = append(lines, fmt.Sprintf("client %d %d %d", c, r.IntN(2), r.IntN(5)))
		case 11:
			lines = append(lines, fmt.Sprintf("colours %d %s %s %d", c, r.pick("-1", "33554433"), r.pick("-1", "50331647", "33554432"), r.IntN(3)))
		case 12, 13:
			lines = append(lines, fmt.Sprintf("mode %d %d", r.IntN(2), r.IntN(2)))
		case 14:
			lines = append(lines, fmt.Sprintf("terminal %d %d", r.IntN(2), min(r.IntN(3), 1)))
		case 15:
			lines = append(lines, fmt.Sprintf("reset %d %d", r.IntN(3), r.IntN(2)))
		case 16:
			lines = append(lines, fmt.Sprintf("free %d", r.IntN(3)))
		case 17:
			lines = append(lines, fmt.Sprintf("server %s %d", r.pick("set-clipboard", "get-clipboard"), r.IntN(3)))
		}
	}
	return lines
}

func TestAgainstOracle(t *testing.T) {
	bin := tmuxtest.Build(t, "input")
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
	bin := tmuxtest.Build(t, "input")
	dir := filepath.Join("..", "..", "test", ".oracle", "current", "regress")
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
	bin := tmuxtest.Build(t, "input")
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
