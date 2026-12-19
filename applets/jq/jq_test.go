package jq

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of jq and compares the answers with jq 1.8.2.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Jq)
}

// TestOwnAnswers checks the answers where the applet differs from jq on
// purpose, which the golden cases skip.
func TestOwnAnswers(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		stdin  string
		env    []string
		stdout string
		stderr string
		status int
	}{
		{
			name:   "the keys of an object in order",
			args:   []string{"jq", "-c", "., keys_unsorted"},
			stdin:  `{"b":1,"a":2}`,
			stdout: "{\"a\":2,\"b\":1}\n[\"a\",\"b\"]\n",
		},
		{
			name:   "a number literal of the program",
			args:   []string{"jq", "-nc", "[3.0, 1.10, 1E+100]"},
			stdout: "[3,1.1,1e+100]\n",
		},
		{
			name:   "arithmetic on large integers",
			args:   []string{"jq", ". + 1"},
			stdin:  "100000000000000000000\n",
			stdout: "100000000000000000001\n",
		},
		{
			name:   "an error of the program",
			args:   []string{"jq", ".a"},
			stdin:  "1\n",
			stderr: "jq: error (at <stdin>:1): expected an object but got: number (1)\n",
			status: 5,
		},
		{
			name:   "a parse error of the input",
			args:   []string{"jq", "-c", "."},
			stdin:  "1 [2,]\n3\n",
			stdout: "1\n",
			stderr: "jq: parse error: invalid character ']' looking for beginning of value at line 1, column 6\n",
			status: 5,
		},
		{
			name:   "a syntax error of the program",
			args:   []string{"jq", "-n", ".a | ]"},
			stderr: "jq: error: syntax error, unexpected token \"]\" at <top-level>, line 1, column 6:\n    .a | ]\n         ^\njq: 1 compile error\n",
			status: 3,
		},
		{
			name:   "a syntax error at the end",
			args:   []string{"jq", "-n", ".a |"},
			stderr: "jq: error: syntax error, unexpected EOF at <top-level>, line 1, column 5:\n    .a |\n        ^\njq: 1 compile error\n",
			status: 3,
		},
		{
			name:   "a function that is not defined",
			args:   []string{"jq", "-n", "foo"},
			stderr: "jq: error: function not defined: foo/0\njq: 1 compile error\n",
			status: 3,
		},
		{
			name:   "the whole of ARGS",
			args:   []string{"jq", "-nc", "$ARGS", "--arg", "x", "1", "--args", "a"},
			stdout: "{\"named\":{\"x\":\"1\"},\"positional\":[\"a\"]}\n",
		},
		{
			name:   "strptime of a zone name",
			args:   []string{"jq", "-c", `strptime("%H:%M %Z")`},
			stdin:  "\"10:00 UTC\"\n",
			stdout: "[1900,0,1,10,0,0,1,0]\n",
		},
		{
			name:   "seq input without a separator",
			args:   []string{"jq", "-c", "--seq", "."},
			stdin:  "1 2\n",
			stdout: "\x1e1\n\x1e2\n",
		},
		{
			name:   "no program on a terminal",
			args:   []string{"jq"},
			stderr: "Usage:\tjq [OPTION]... FILTER [FILE]...\n\tjq [OPTION]... --args FILTER [STRING]...\n\tjq [OPTION]... --jsonargs FILTER [JSON_TEXT]...\n\nFor the options, use jq --help.\n",
			status: 2,
		},
		{
			name:   "have_decnum",
			args:   []string{"jq", "-nc", "[have_decnum, have_literal_numbers]"},
			stdout: "[false,true]\n",
		},
		{
			name:   "the version under the name jq",
			args:   []string{"jq", "--version"},
			stdout: "jq-1.8.2\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &applettest.Case{Name: tt.name, Args: tt.args, Stdin: tt.stdin, Env: tt.env}
			if tt.name == "no program on a terminal" {
				c.Terminal = &applettest.Terminal{Stdin: true, Stdout: true}
			}
			got, err := applettest.Run(Jq, c)
			if err != nil {
				t.Fatal(err)
			}
			stdout := got.Stdout
			if tt.name == "the version under the name jq" {
				// The second line names the build of hail.
				stdout, _, _ = strings.Cut(stdout, "\n")
				stdout += "\n"
			}
			if stdout != tt.stdout || got.Stderr != tt.stderr || got.Status != tt.status {
				t.Errorf("got stdout %q, stderr %q, status %d\nwant stdout %q, stderr %q, status %d", stdout, got.Stderr, got.Status, tt.stdout, tt.stderr, tt.status)
			}
		})
	}
}

// TestExpandLoc checks the replacement of $__loc__.
func TestExpandLoc(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{`.`, `.`},
		{`$__loc__`, `{"file":"<top-level>","line":1}`},
		{"1,\n$__loc__.line", "1,\n{\"file\":\"<top-level>\",\"line\":2}.line"},
		{`"$__loc__"`, `"$__loc__"`},
		{`"\($__loc__)"`, `"\({"file":"<top-level>","line":1})"`},
		{`"\("(" + "x")$__loc__"`, `"\("(" + "x")$__loc__"`},
		{"# $__loc__\n$__loc__", "# $__loc__\n{\"file\":\"<top-level>\",\"line\":2}"},
		{"# a \\\n$__loc__\n$__loc__", "# a \\\n$__loc__\n{\"file\":\"<top-level>\",\"line\":3}"},
		{`$__loc__x`, `$__loc__x`},
		{"\"a\\\"\" | $__loc__", "\"a\\\"\" | {\"file\":\"<top-level>\",\"line\":1}"},
	}
	for _, tt := range tests {
		if got := expandLoc(tt.in); got != tt.want {
			t.Errorf("expandLoc(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestNumbers checks the form of the numbers that jq writes.
func TestNumbers(t *testing.T) {
	tenth, fifth := 0.1, 0.2
	floats := []struct {
		f    float64
		want string
	}{
		{0, "0"},
		{1, "1"},
		{-2.5, "-2.5"},
		{1e-7, "1e-07"},
		{1e-5, "1e-05"},
		{1e-4, "0.0001"},
		{1e15, "1000000000000000"},
		{1e16, "1e+16"},
		{1.5e300, "1.5e+300"},
		{123456789012e9, "123456789012000000000"},
		{tenth + fifth, "0.30000000000000004"},
		{5e-324, "5e-324"},
	}
	for _, tt := range floats {
		if got := string(appendFloat(nil, tt.f)); got != tt.want {
			t.Errorf("appendFloat(%v) = %q, want %q", tt.f, got, tt.want)
		}
	}
	literals := []struct {
		in, want string
	}{
		{"1e2", "1E+2"},
		{"100", "100"},
		{"0.0001", "0.0001"},
		{"0.0000001", "1E-7"},
		{"1.000", "1.000"},
		{"100e-2", "1.00"},
		{"-0", "-0"},
		{"0e5", "0E+5"},
		{"0.000001", "0.000001"},
		{"12.5e-1", "1.25"},
		{"1e1000", "1E+1000"},
		{"-1.5E+300", "-1.5E+300"},
	}
	for _, tt := range literals {
		if got := string(appendLiteral(nil, tt.in)); got != tt.want {
			t.Errorf("appendLiteral(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestPalette checks the colors of JQ_COLORS.
func TestPalette(t *testing.T) {
	p, ok := newPalette("1;31::4:5:6:7:8:9:10", true)
	if !ok {
		t.Fatal("the colors did not read")
	}
	want := palette{"\x1b[1;31m", "\x1b[m", "\x1b[4m", "\x1b[5m", "\x1b[6m", "\x1b[7m", "\x1b[8m", "\x1b[9m"}
	if p != want {
		t.Errorf("got %q, want %q", p, want)
	}
	if _, ok := newPalette("1;3x", true); ok {
		t.Error("a bad color read")
	}
}

// fakeClock is a clock that stays at one time.
type fakeClock struct{ now time.Time }

func (c fakeClock) Now() time.Time { return c.now }

func (c fakeClock) Sleep(context.Context, time.Duration) error { return nil }

// TestClock checks that now, localtime and strflocaltime read the clock and
// the zone of the invocation, and not those of the process.
func TestClock(t *testing.T) {
	now := time.Date(2026, 12, 7, 15, 4, 5, 0, time.UTC)
	tests := []struct {
		filter string
		tz     string
		want   string
	}{
		{"now", "TZ=UTC", "1796655845\n"},
		{"now | todate", "TZ=UTC", "\"2026-12-07T15:04:05Z\"\n"},
		{"now | localtime | mktime", "TZ=Asia/Tokyo", "1796688245\n"},
		{"now | strflocaltime(\"%H:%M %Z\")", "TZ=Asia/Tokyo", "\"00:04 JST\"\n"},
		{"now | strflocaltime(\"%H:%M\")", "TZ=UTC+5", "\"10:04\"\n"},
	}
	for _, tt := range tests {
		var out, errText bytes.Buffer
		inv := &applet.Invocation{
			Args:   []string{"jq", "-n", tt.filter},
			Stdin:  strings.NewReader(""),
			Stdout: &out,
			Stderr: &errText,
			FS:     applettest.System(vfs.NewMem()),
			Dir:    "/",
			Env:    applet.Environ([]string{tt.tz}),
			Host:   applet.Host{Clock: fakeClock{now}},
			Applet: "jq",
		}
		res := Jq.Run(context.Background(), inv)
		if res.Status != 0 || errText.Len() > 0 || out.String() != tt.want {
			t.Errorf("%s %q: got %q, status %d, %q, want %q", tt.tz, tt.filter, out.String(), res.Status, errText.String(), tt.want)
		}
	}
}
