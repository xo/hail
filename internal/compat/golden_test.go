package compat

import (
	"bytes"
	"fmt"
	"path/filepath"
	"testing"
)

// TestTextRoundTrip writes golden answers with hard text, and reads them
// back. Every byte must survive: tabs, control characters, a final empty
// line, bytes that are not UTF-8, and text that starts with the binary tag.
func TestTextRoundTrip(t *testing.T) {
	t.Parallel()
	texts := []string{
		"",
		"x\n  y \n\n",
		"no newline\tend",
		" lead\n",
		"\x1b[0m é \x00 <&> \\ \"q\" \r\n",
		"\n\n\n",
		"\xff\x00ab",
		binaryTag + "AAAA",
		"key: value # comment",
	}
	in := &GoldenSet{Bash: PinnedBash, Env: map[string]string{"PS1": "test$ "}}
	for i, s := range texts {
		in.Cases = append(in.Cases, GoldenCase{
			Name:   fmt.Sprintf("case %d", i),
			Stdout: Text(s),
			Stderr: Text(s),
			Files:  []GoldenFile{{Path: Text("f\t" + s), Type: "symlink", Contents: Text(s), Target: Text(s)}},
		})
		in.Cases[i].ExitCode = i
	}
	path := filepath.Join(t.TempDir(), "golden.yaml")
	if err := WriteGoldenSet(path, in); err != nil {
		t.Fatal(err)
	}
	out, err := ReadGoldenSet(path)
	if err != nil {
		t.Fatal(err)
	}
	if out.Bash != in.Bash || out.Env["PS1"] != "test$ " || len(out.Cases) != len(in.Cases) {
		t.Fatalf("read back %q, %v and %d cases", out.Bash, out.Env, len(out.Cases))
	}
	for i, s := range texts {
		c := out.Cases[i]
		switch {
		case c.Name != fmt.Sprintf("case %d", i), c.ExitCode != i:
			t.Errorf("case %d: name %q and exit code %d", i, c.Name, c.ExitCode)
		case !bytes.Equal(c.Stdout, []byte(s)), !bytes.Equal(c.Stderr, []byte(s)):
			t.Errorf("case %d: output %q and %q, want %q", i, c.Stdout, c.Stderr, s)
		case len(c.Files) != 1 || !bytes.Equal(c.Files[0].Contents, []byte(s)),
			!bytes.Equal(c.Files[0].Path, []byte("f\t"+s)), !bytes.Equal(c.Files[0].Target, []byte(s)):
			t.Errorf("case %d: file %+v, want contents %q", i, c.Files, s)
		}
	}
}
