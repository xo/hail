package parallel

import (
	"errors"
	"io/fs"
	"math"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xo/hail/applet"
)

// TestExpr runs the Perl that hail runs itself.
func TestExpr(t *testing.T) {
	for _, tt := range []struct{ code, in, want string }{
		{`s/a/b/`, "aa", "ba"},
		{`s/a/b/g`, "aa", "bb"},
		{`s:.*/::`, "x/y/z", "z"},
		{`s{(.)(.)}{$2$1}`, "ab", "ba"},
		{`s/(.)/<$1>/g; $_ .= "!"`, "ab", "<a><b>!"},
		{`tr/a-c/A-C/`, "abcd", "ABCd"},
		{`y/a-c//d`, "abcd", "d"},
		{`$_=uc($_)`, "aé", "Aé"},
		{`$_ = lc $_`, "AB", "ab"},
		{`$_++`, "9", "10"},
		{`$_++`, "az", "ba"},
		{`$_++`, "Zz", "AAa"},
		{`$_ = $_ * 2 + 1`, "4", "9"},
		{`$_ = 2 ** 3 ** 2`, "", "512"},
		{`$_ = 7 / 2`, "", "3.5"},
		{`$_ = -7 % 3`, "", "2"},
		{`$_ = 0.1 + 0.2`, "", "0.3"},
		{`$_ = 1e20`, "", "1e+20"},
		{`$_ = length $_`, "abcd", "4"},
		{`$_ = $_ eq "a" ? "yes" : 'no$_'`, "b", "no$_"},
		{`$_ = lc $_ . "X" eq "abx"`, "AB", "1"},
		{`$_ = int $_ / 2`, "7", "3"},
		{`$_ = "x" x 3`, "", "xxx"},
		{`$_ = substr($_, 1, 2)`, "abcd", "bc"},
		{`$_ = substr($_, -2)`, "abcd", "cd"},
		{`$_ = sprintf("%03d-%s-%.2f", $_, "a", 1/3)`, "7", "007-a-0.33"},
		{`$_ = "$_-${_}"`, "a", "a-a"},
		{`/b/ and $_ = "has b"`, "abc", "has b"},
		{`/^(.)/; $_ = $1`, "abc", "a"},
		{`$x = 2; $_ = $x + $x`, "", "4"},
		{`$_ = 0 || "or"`, "", "or"},
		{`$_ = !1`, "", ""},
		{`$_ = "a" lt "b"`, "", "1"},
		{`$_ = "10" == 10.0`, "", "1"},
		{`$_ = int(-3.7)`, "", "-3"},
	} {
		e, err := parseExpr(tt.code)
		if err != nil {
			t.Errorf("%s: %v", tt.code, err)
			continue
		}
		c := &scope{cur: str(tt.in), arg: []string{tt.in}}
		e.run(c)
		if got := c.cur.String(); got != tt.want {
			t.Errorf("%s of %q = %q, want %q", tt.code, tt.in, got, tt.want)
		}
	}
	// This code needs perl.
	for _, code := range []string{"`id`", `system("x")`, `$_ = <STDIN>`, `@a = (1)`, `s/a/b/e`, `foreach (1) {}`, `$_ = $h{x}`, `s/a/`, `(`, `$_ = )`} {
		if _, err := parseExpr(code); err == nil {
			t.Errorf("%s runs without perl", code)
		}
	}
}

// FuzzExpr reads and runs any code. hail runs it, or gives it to perl.
func FuzzExpr(f *testing.F) {
	for _, s := range []string{`s/a(.)/$1/g`, `tr/a-z/A-Z/`, `$_ = sprintf("%*d", 3, 4)`, `$_ = "x" x 1e9`, `$_=substr($_,-9,9)`, `((((1))))`, `s{a}{b}`, "$_=1%0", `$_=1/0`, `$_ = "${"`} {
		f.Add(s, "abc")
	}
	f.Fuzz(func(t *testing.T, code, in string) {
		if len(code) > 1000 || len(in) > 1000 {
			t.Skip()
		}
		e, err := parseExpr(code)
		if err != nil {
			return
		}
		e.run(&scope{cur: str(in), arg: []string{in}})
	})
}

// TestSizes reads sizes and times.
func TestSizes(t *testing.T) {
	for s, want := range map[string]int64{"1": 1, "1k": 1000, "1K": 1024, "2M": 2 << 20, "2m": 2000000, "1M-1": 1<<20 - 1, "1.5K": 1536, "2*3+1": 7, "-1": -1} {
		if got, err := parseSize(s); got != want || err != nil {
			t.Errorf("the size %q = %d, %v, want %d", s, got, err, want)
		}
	}
	for _, s := range []string{"", "x", "1x", "1+", "1/0", "k"} {
		if got, err := parseSize(s); err == nil {
			t.Errorf("the size %q = %d, want an error", s, got)
		}
	}
	for s, want := range map[string]time.Duration{
		"1": time.Second, "0.5": 500 * time.Millisecond, "1m": time.Minute, "1d3.5h16.6m4s": 24*time.Hour + 3*time.Hour + 30*time.Minute + 996*time.Second + 4*time.Second,
		"-2": -2 * time.Second, "1H": time.Hour, "99999999999999": maxDuration,
	} {
		got, err := parseDuration(s)
		if err != nil || math.Abs(float64(got-want)) > float64(time.Microsecond) {
			t.Errorf("the time %q = %v, %v, want %v", s, got, err, want)
		}
	}
	for _, s := range []string{"", "-", "x", "1x", "1m2", "1..2"} {
		if got, err := parseDuration(s); err == nil {
			t.Errorf("the time %q = %v, want an error", s, got)
		}
	}
}

// TestUnescape reads delimiters.
func TestUnescape(t *testing.T) {
	for s, want := range map[string]string{`\n`: "\n", `\0`: "\x00", `\x41b`: "Ab", `\101`: "A", `\t,`: "\t,", `\\`: `\`, `a\`: `a\`, `\q`: `\q`, ",": ",", `\x`: "\x00"} {
		if got := unescape(s); got != want {
			t.Errorf("%q = %q, want %q", s, got, want)
		}
	}
}

// TestSplitWords splits the options of a profile.
func TestSplitWords(t *testing.T) {
	for s, want := range map[string][]string{
		"-j 4 -k\n":               {"-j", "4", "-k"},
		"# a comment\n --tag\n":   {"--tag"},
		`--tagstring 'a b' "c$d"`: {"--tagstring", "a b", "c$d"},
		`a\ b "x\"y" ''`:          {"a b", `x"y`, ""},
		"'open":                   {"open"},
		"":                        nil,
	} {
		if got := splitWords(s); !slices.Equal(got, want) {
			t.Errorf("%q = %q, want %q", s, got, want)
		}
	}
}

// TestHalt counts jobs for each form of --halt. A job is the status that it
// ends with. stop is the number of the job that stops parallel, or 0.
func TestHalt(t *testing.T) {
	for _, tt := range []struct {
		value        string
		jobs         []int
		stop, status int
	}{
		{"never", []int{1, 2, 0}, 0, 2},
		{"0", []int{0}, 0, 0},
		{"1", []int{0, 3, 4}, 2, 3},
		{"now,fail=1", []int{0, 0, 9}, 3, 9},
		{"now,fail=2", []int{5, 0, 6, 0}, 3, 2},
		{"soon,success=1", []int{1, 1, 0}, 3, 0},
		{"-2", []int{1, 0}, 2, 0},
		{"now,done=2", []int{0, 1, 0}, 2, 1},
		{"now,fail=50%", []int{1, 0, 1, 0}, 3, 50},
		{"50%", []int{0, 1, 1, 0}, 3, 50},
	} {
		h, err := parseHalt(tt.value)
		if err != nil {
			t.Fatal(err)
		}
		stop, failed := 0, 0
		for i, st := range tt.jobs {
			if st != 0 {
				failed++
			}
			if h.counts(st != 0) && h.add(st, len(tt.jobs)) {
				stop = i + 1
				break
			}
		}
		if got := h.status(failed, len(tt.jobs)); stop != tt.stop || got != tt.status {
			t.Errorf("%s stops at %d with %d, want %d with %d", tt.value, stop, got, tt.stop, tt.status)
		}
	}
	for _, s := range []string{"x", "now", "now,x=1", "now,fail", "now,fail=0", "soon,fail=x", "now,fail=1.5", "3"} {
		if _, err := parseHalt(s); err == nil {
			t.Errorf("--halt %q gives no error", s)
		}
	}
	if got := (&halt{}).status(500, 1000); got != 101 {
		t.Errorf("500 failed jobs give %d, want 101", got)
	}
}

// TestTermSeq reads the signals that end a job.
func TestTermSeq(t *testing.T) {
	got, err := parseTermSeq("TERM,200,SIGINT, 100,9")
	want := []killStep{{syscall.SIGTERM, 200 * time.Millisecond}, {syscall.SIGINT, 100 * time.Millisecond}, {syscall.SIGKILL, 0}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("the steps are %v, %v, want %v", got, err, want)
	}
	for _, s := range []string{"", "NONE", "TERM,x", "TERM,-1", "TERM,NaN"} {
		if got, err := parseTermSeq(s); err == nil {
			t.Errorf("%q = %v, want an error", s, got)
		}
	}
}

// TestQuoteStyles checks the quotes for the shells that a host seldom has.
func TestQuoteStyles(t *testing.T) {
	for _, tt := range []struct {
		style    quoteStyle
		in, want string
	}{
		{quotePOSIX, "", "''"},
		{quotePOSIX, "a-b_c.d/e+1", "a-b_c.d/e+1"},
		{quotePOSIX, "abc", "abc"},
		{quotePOSIX, "it's", `'it'"'"'s'`},
		{quoteRc, "it's", "'it''s'"},
		{quoteFish, `a\'b`, `'a\\\'b'`},
		{quoteCsh, "a!b c\nd", "a\\!b\\ c\"\\\n\"d"},
	} {
		if got := (&quoter{tt.style}).quote(tt.in); got != tt.want {
			t.Errorf("the style %d quotes %q as %s, want %s", tt.style, tt.in, got, tt.want)
		}
	}
	if s := (&quoter{}).quote(strings.Repeat("'", 3)); s != `"'''"` {
		t.Errorf("three quotes are %s", s)
	}
}

// slowPipe takes at most 3 bytes in a write. It is full before each second write,
// and closed after end bytes.
type slowPipe struct {
	got  []byte
	full bool
	end  int
}

func (p *slowPipe) Write(b []byte) (int, error) {
	if p.full = !p.full; p.full {
		return 0, &fs.PathError{Op: "write", Path: "pipe", Err: syscall.EAGAIN}
	}
	if len(p.got) >= p.end {
		return 0, syscall.EPIPE
	}
	n := min(len(b), 3)
	p.got = append(p.got, b[:n]...)
	return n, nil
}

// TestFifoWriter writes to a pipe that takes a part of the bytes, or none.
func TestFifoWriter(t *testing.T) {
	const text = "0123456789"
	for _, tt := range []struct {
		end, n int
		err    error
	}{{100, 10, nil}, {6, 6, syscall.EPIPE}} {
		p := &slowPipe{end: tt.end}
		n, err := (&fifoWriter{w: p, inv: &applet.Invocation{}}).Write([]byte(text))
		if n != tt.n || !errors.Is(err, tt.err) || string(p.got) != text[:tt.n] {
			t.Errorf("a pipe for %d bytes: Write = %d, %v, and got %q", tt.end, n, err, p.got)
		}
	}
}
