package zip

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestZipgrepGolden runs the cases of zipgrep and compares the answers with
// zipgrep of Info-ZIP.
func TestZipgrepGolden(t *testing.T) {
	applettest.Golden(t, Zipgrep)
}

// makeZip returns an archive with the names and the texts of pairs.
func makeZip(t *testing.T, pairs ...string) string {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for i := 0; i < len(pairs); i += 2 {
		f, err := w.Create(pairs[i])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(pairs[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// TestZipgrep runs what the script of Info-ZIP does not do, or does in
// another way.
func TestZipgrep(t *testing.T) {
	good := makeZip(t, "[a].txt", "foo in brackets\n", "b\\&|", "x\n", "a.txt", "one\nfoo\nthree\n")
	bad := strings.Replace(makeZip(t, "a.txt", "foo and a long text that does not get shorter"), "PK\x01\x02", "PK\x01\x02", 1)
	// The CRC in the directory, 16 bytes after its start, is wrong.
	i := strings.Index(bad, "PK\x01\x02") + 16
	bad = bad[:i] + "\x00\x00\x00\x00" + bad[i+4:]
	tests := []struct {
		name           string
		args           []string
		zip            string
		stdout, stderr string
		status         int
	}{
		{"a member in brackets", []string{"foo", "z.zip"}, good, "[a].txt:foo in brackets\na.txt:foo\n", "", 0},
		{"two patterns in one", []string{"brackets|one", "z.zip"}, good, "[a].txt:foo in brackets\na.txt:one\n", "", 0},
		{"a value in the next word", []string{"-n", "-A", "1", "foo", "z.zip", "a.txt"}, good, "a.txt:2:foo\na.txt:3-three\n", "", 0},
		{"two patterns", []string{"-e", "one", "-e", "three", "z.zip", "a.txt"}, good, "a.txt:one\na.txt:three\n", "", 0},
		{"a name that a shell changes", []string{"x", "z.zip"}, good, "b\\&|:x\n", "", 0},
		{"a long flag", []string{"--ignore-case", "--regexp", "ONE", "z.zip"}, good, "a.txt:one\n", "", 0},
		{"a pattern with a dash", []string{"--", "-foo", "z.zip"}, good, "", "", 1},
		{"no recursion", []string{"-r", "foo", "z.zip", "a.txt"}, good, "a.txt:foo\n", "", 0},
		{"a missing archive", []string{"foo", "nx"}, good, "", "unzip:  cannot find or open nx, nx.zip or nx.ZIP.\n", 2},
		{"a missing member", []string{"foo", "z.zip", "nx"}, good, "", "caution: filename not matched:  nx\n", 2},
		{"patterns of the input", []string{"-f", "-", "z.zip"}, good, "", "zipgrep: the patterns cannot come from the standard input\n", 2},
		{"a flag without its value", []string{"-e"}, good, "", "zipgrep: option requires an argument -- 'e'\n", 2},
		{"data that is damaged", []string{"nope", "z.zip"}, bad, "", "a.txt                   error:  Zip: checksum error\n", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, err := applettest.RunWith(Zipgrep, &applettest.Case{
				Args: append([]string{"zipgrep"}, tt.args...), Files: []applettest.File{{Path: "z.zip", Data: tt.zip}}, NoTree: true,
			}, nil)
			if err != nil {
				t.Fatal(err)
			}
			if a.Stdout != tt.stdout || a.Stderr != tt.stderr || a.Status != tt.status {
				t.Errorf("got %q, %q and %d", a.Stdout, a.Stderr, a.Status)
			}
		})
	}
}

// TestZipgrepTerminal makes sure that a control character in the name of a
// member does not reach a terminal (D82).
func TestZipgrepTerminal(t *testing.T) {
	a, err := applettest.RunWith(Zipgrep, &applettest.Case{
		Args: []string{"zipgrep", "foo", "z.zip"}, NoTree: true, Terminal: &applettest.Terminal{Stdout: true},
		Files: []applettest.File{{Path: "z.zip", Data: makeZip(t, "a\x1b[2Jb", "foo\n")}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(a.Stdout, "\x1b[2J") || !strings.Contains(a.Stdout, "foo") {
		t.Errorf("got %q", a.Stdout)
	}
}
