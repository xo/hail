package applettest

import (
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/xo/hail/vfs"
)

// TestParseMode reads modes in octal, with the special bits, and writes
// them back.
func TestParseMode(t *testing.T) {
	tests := []struct {
		s    string
		want fs.FileMode
		text string
	}{
		{"644", 0o644, "644"},
		{"0644", 0o644, "644"},
		{"0", 0, "0"},
		{"1777", fs.ModeSticky | 0o777, "1777"},
		{"4755", fs.ModeSetuid | 0o755, "4755"},
		{"2750", fs.ModeSetgid | 0o750, "2750"},
		{"7000", fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky, "7000"},
		{"07777", fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky | 0o777, "7777"},
	}
	for _, test := range tests {
		got, err := ParseMode(test.s)
		if err != nil || got != test.want {
			t.Errorf("ParseMode(%q) = %v, %v, want %v", test.s, got, err, test.want)
			continue
		}
		if text := ModeText(got); text != test.text {
			t.Errorf("ModeText(%v) = %q, want %q", got, text, test.text)
		}
	}
	for _, s := range []string{"", "8", "10000", "-1", "u+x", "64 4"} {
		if m, err := ParseMode(s); err == nil {
			t.Errorf("ParseMode(%q) = %v, want an error", s, m)
		}
	}
}

// TestTreeSpecialBits makes a tree with the set-user-ID, set-group-ID and
// sticky bits in memory, and reads the same modes back.
func TestTreeSpecialBits(t *testing.T) {
	files := []File{
		{Path: "su", Mode: "4755"},
		{Path: "sg", Mode: "2755"},
		{Path: "all", Mode: "7644"},
		{Path: "st", Dir: true, Mode: "1777"},
		{Path: "sgd", Dir: true, Mode: "2750"},
		{Path: "st/f", Mode: "644"},
	}
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := MakeTree(mem, "w", files, 0o022); err != nil {
		t.Fatal(err)
	}
	got, err := ReadTree(mem, "w", true)
	if err != nil {
		t.Fatal(err)
	}
	modes := make(map[string]string)
	for _, f := range got {
		modes[f.Path] = f.Mode
	}
	for _, f := range files {
		if modes[f.Path] != f.Mode {
			t.Errorf("%s: mode %q, want %q", f.Path, modes[f.Path], f.Mode)
		}
	}
}

// TestRecordedModes reads the mode of each file of each case and of each
// recorded answer, and checks that it reads back as the same number. A
// recorded answer holds each mode as ModeText writes it.
func TestRecordedModes(t *testing.T) {
	r, err := root()
	if err != nil {
		t.Skip(err)
	}
	paths, err := filepath.Glob(CasesPath(r, "*"))
	if err != nil {
		t.Fatal(err)
	}
	check := func(name, s string, exact bool) {
		if s == "" {
			return
		}
		m, err := ParseMode(s)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			return
		}
		want, _ := strconv.ParseUint(s, 8, 32)
		got, _ := strconv.ParseUint(ModeText(m), 8, 32)
		if got != want || exact && ModeText(m) != s {
			t.Errorf("%s: mode %q reads back as %q", name, s, ModeText(m))
		}
	}
	for _, p := range paths {
		name := strings.TrimSuffix(filepath.Base(p), ".yaml")
		cases, err := ReadCases(r, name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, c := range cases.Cases {
			for _, f := range c.Files {
				check(name+": "+c.Name+": "+f.Path, f.Mode, false)
			}
		}
		g, err := ReadGoldens(r, name)
		if err != nil {
			// An applet whose answers are not recorded yet.
			continue
		}
		for _, a := range g.Cases {
			for _, f := range a.Files {
				check(name+": golden "+a.Name+": "+f.Path, f.Mode, true)
			}
		}
	}
}
