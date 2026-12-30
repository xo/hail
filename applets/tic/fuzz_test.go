package tic

import (
	"io/fs"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
	"github.com/xo/terminfo"
)

// FuzzSource gives tic a broken file. Each file that it writes must be a
// compiled entry in the database, and its output must have no control character
// but tabs and ends of lines (D82).
func FuzzSource(f *testing.F) {
	for i, text := range []string{source, termcapSource, "../x|y, am,\n", "a|../../b|c, am,\n", "a|b|c, use=a,\n", twiceSource, listSource} {
		f.Add([]byte(text), uint8(i))
	}
	f.Fuzz(func(t *testing.T, text []byte, mode uint8) {
		if len(text) > 1<<14 {
			return
		}
		mem := vfs.NewMem()
		var out strings.Builder
		modes := []string{"", "-x", "-Ix", "-Cx", "-Crx", "-cC", "-cx", "-L -r"}
		args := append([]string{"tic", "-o", "/db", "-"}, strings.Fields(modes[int(mode)%len(modes)])...)
		inv := &applet.Invocation{
			Args: args, Stdin: strings.NewReader(string(text)), Stdout: &out, Stderr: &out, FS: mem, Dir: "/",
		}
		Tic.Run(t.Context(), inv)
		for _, c := range []byte(out.String()) {
			if c < ' ' && c != '\n' && c != '\t' || c == 0x7f {
				t.Fatalf("the output has the control character %#x: %q", c, out.String())
			}
		}
		err := fs.WalkDir(mem, ".", func(name string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			if !strings.HasPrefix(name, "db/") || strings.Count(name, "/") != 2 {
				t.Errorf("tic wrote %q", name)
			}
			b, err := fs.ReadFile(mem, name)
			if err != nil {
				return err
			}
			if _, err := terminfo.Decode(b); err != nil {
				t.Errorf("%q is no entry: %v", name, err)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}
