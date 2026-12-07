package sort

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of sort and compares the answers with GNU sort.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Sort)
}

// TestSpill sorts more lines than -S holds, through temporary files under
// TMPDIR, and checks that sort removes them.
func TestSpill(t *testing.T) {
	var in []string
	seen := make(map[string]bool)
	var uniq []string
	x := uint32(1)
	for range 30000 {
		x = x*1103515245 + 12345
		s := fmt.Sprintf("%05d line", x>>16%20000)
		in = append(in, s)
		if !seen[s] {
			seen[s] = true
			uniq = append(uniq, s)
		}
	}
	want := slices.Clone(in)
	slices.Sort(want)
	slices.Sort(uniq)
	for _, tt := range []struct {
		args []string
		want []string
	}{
		{[]string{"sort", "-S", "64K"}, want},
		{[]string{"sort", "-S", "64K", "--batch-size=2"}, want},
		{[]string{"sort", "-u", "-S", "64K", "--batch-size=3"}, uniq},
	} {
		c := &applettest.Case{
			Name:  "spill",
			Args:  tt.args,
			Env:   []string{"TMPDIR=/w/tmp"},
			Stdin: strings.Join(in, "\n") + "\n",
			Files: []applettest.File{{Path: "tmp", Dir: true}},
		}
		got, err := applettest.Run(Sort, c)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != 0 || got.Stdout != strings.Join(tt.want, "\n")+"\n" {
			t.Errorf("%v: status %d, stderr %q, %d bytes of output", tt.args, got.Status, got.Stderr, len(got.Stdout))
		}
		if len(got.Files) != 1 {
			t.Errorf("%v: files left: %v", tt.args, len(got.Files))
		}
	}
}

// TestRandom checks that -R puts equal keys together, and that a random
// source gives the same order each time.
func TestRandom(t *testing.T) {
	c := &applettest.Case{
		Name:  "random",
		Args:  []string{"sort", "-R", "--random-source=src"},
		Stdin: "a\nb\nc\na\nd\nb\na\ne\n",
		Files: []applettest.File{{Path: "src", Data: "0123456789abcdef"}},
	}
	first, err := applettest.Run(Sort, c)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(first.Stdout, "\n"), "\n")
	pos := make(map[string]int)
	for i, l := range lines {
		if p, ok := pos[l]; ok && p != i-1 {
			t.Errorf("-R split the equal lines %q: %q", l, first.Stdout)
		}
		pos[l] = i
	}
	again, err := applettest.Run(Sort, c)
	if err != nil {
		t.Fatal(err)
	}
	if again.Stdout != first.Stdout || len(lines) != 8 {
		t.Errorf("two runs gave %q and %q", first.Stdout, again.Stdout)
	}
}
