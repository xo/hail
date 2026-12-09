package main

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestParseHelp reads the flags of a help in the form that ox writes.
func TestParseHelp(t *testing.T) {
	help := `cut write the selected parts of each line

Usage:
  cut [OPTION]... [FILE]...

Flags:
  -b, --bytes LIST                      select the bytes at these positions
      --complement                      select what the list does not select
  -F LIST                               same as -f with -w
  -C                                    same as -c
  -w, --whitespace-delimited[=trimmed]  separate fields with runs of blanks
  -c, --check[=diagnose-first]          check
      --help                            show this help and exit
      --version                         show the version and exit
`
	want := []flagSpec{
		{short: "b", long: "bytes", value: "LIST"},
		{long: "complement"},
		{short: "F", value: "LIST"},
		{short: "C"},
		{short: "w", long: "whitespace-delimited", value: "trimmed", optional: true},
		{short: "c", long: "check", value: "diagnose-first", optional: true},
	}
	if got := parseHelp(help); !reflect.DeepEqual(got, want) {
		t.Errorf("parseHelp =\n%+v\nwant\n%+v", got, want)
	}
}

// TestRandomCase checks that the same seed gives the same cases, that the
// cases use the flags and the files, and that no case asks for --help or
// --version.
func TestRandomCase(t *testing.T) {
	flags := []flagSpec{
		{short: "n", long: "lines", value: "[-]NUM"},
		{short: "q", long: "quiet"},
		{short: "V", long: "version-sort"},
	}
	fz := fuzzers["head"]
	gen := func() []string {
		r := rand.New(rand.NewPCG(1, 2))
		var out []string
		for range 500 {
			c := fz.randomCase(r, "head", flags)
			out = append(out, strings.Join(c.Args, "\x00")+"\x01"+c.Stdin)
			if c.Args[0] != "head" || len(c.Files) == 0 {
				t.Fatalf("case %q has no files or the wrong name", c.Args)
			}
			for _, a := range c.Args[1:] {
				if len(a) > 2 && (strings.HasPrefix("--help", a) || strings.HasPrefix("--version", a)) {
					t.Errorf("case %q asks for the help or the version", c.Args)
				}
			}
		}
		return out
	}
	a, b := gen(), gen()
	if !slices.Equal(a, b) {
		t.Error("the same seed gave other cases")
	}
	joined := strings.Join(a, "\n")
	for _, want := range []string{"-n", "--lines", "-q", "f1"} {
		if !strings.Contains(joined, want) {
			t.Errorf("no case holds %q", want)
		}
	}
}

// TestCapped checks that the buffer keeps at most its limit, and says so.
func TestCapped(t *testing.T) {
	c := &capped{limit: 5}
	for _, s := range []string{"abc", "defg", "hij"} {
		if n, err := c.Write([]byte(s)); n != len(s) || err != nil {
			t.Fatalf("Write(%q) = %d, %v", s, n, err)
		}
	}
	if c.String() != "abcde" || !c.over {
		t.Errorf("capped holds %q, over %v", c.String(), c.over)
	}
}

// TestProgram finds the program of a name in the folder, and test for [.
func TestProgram(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"cat", "test"} {
		if err := writeFile(dir, name); err != nil {
			t.Fatal(err)
		}
	}
	r := runner{programs: dir}
	for name, want := range map[string]string{"cat": "cat", "/bin/cat": "cat", "[": "test", "test": "test"} {
		p, err := r.program(name)
		if err != nil || !strings.HasSuffix(p, "/"+want) {
			t.Errorf("program(%q) = %q, %v, want %s", name, p, err, want)
		}
	}
	if _, err := r.program("sort"); err == nil {
		t.Error("program(sort) found a program that the folder lacks")
	}
}

// writeFile writes an empty program name into the folder dir.
func writeFile(dir, name string) error {
	return os.WriteFile(filepath.Join(dir, name), nil, 0o755)
}
