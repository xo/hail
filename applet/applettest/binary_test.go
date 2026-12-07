package applettest

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestMarshal writes answers that a block scalar of YAML cannot hold, and
// reads them back.
func TestMarshal(t *testing.T) {
	texts := []string{
		"", "\n", "\n\n", "\n\n\n", "a", "a\n", "a\n\n", "\na", "\na\n",
		" \n", "  a\nb\n", "a \n", "\t\n", "\r\n", "a\r\nb\r\n", "#\n",
		"- a\n", "a: b\n", "\"\n", "'\n", "\x00\n", "\x1b[1m\n", "é\n",
		"\xff", "\xff\n", "a\xfe\n",
	}
	for _, s := range texts {
		g := Goldens{Reference: "ref 1.0", Cases: []Answer{
			{Name: "a", Stdout: s, Stderr: s, Files: []File{{Path: "f", Data: s}}},
			{Name: "b", Stdout: "x\n", Stderr: s},
		}}
		buf, err := g.Marshal()
		if err != nil {
			t.Errorf("%q: %v", s, err)
			continue
		}
		dir := t.TempDir()
		p := GoldenPath(dir, "x")
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, buf, 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := ReadGoldens(dir, "x")
		if err != nil {
			t.Errorf("%q: %v", s, err)
			continue
		}
		for _, a := range got.Cases {
			if a.Stderr != s {
				t.Errorf("%q: case %s: stderr = %q", s, a.Name, a.Stderr)
			}
		}
		if a := got.Cases[0]; a.Stdout != s || a.Files[0].Data != s {
			t.Errorf("%q: stdout = %q, data = %q", s, a.Stdout, a.Files[0].Data)
		}
	}
}

// TestMarshalGoldens writes each recorded golden file again, and checks
// that the recorder writes the same bytes as before.
func TestMarshalGoldens(t *testing.T) {
	r, err := root()
	if err != nil {
		t.Skip(err)
	}
	files, err := filepath.Glob(GoldenPath(r, "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range files {
		name := strings.TrimSuffix(filepath.Base(p), ".yaml")
		g, err := ReadGoldens(r, name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		buf, err := g.Marshal()
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		// The recorder writes two lines of comment first.
		for range 2 {
			if i := bytes.IndexByte(raw, '\n'); i >= 0 && bytes.HasPrefix(raw, []byte("#")) {
				raw = raw[i+1:]
			}
		}
		if !bytes.Equal(buf, raw) {
			t.Errorf("%s: the recorder now writes the golden file in another form", name)
		}
	}
}
