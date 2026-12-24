package lz4

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/lz4"
)

// TestGolden runs the cases of lz4, unlz4 and lz4cat and compares the
// answers with lz4 1.11.1.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Lz4)
	applettest.Golden(t, Unlz4)
	applettest.Golden(t, Lz4cat)
}

// TestRoundTrip checks that lz4 1.11.1 decompresses what the applet
// compresses, and the other way, for each kind of block and for levels of
// each way to compress (D63).
func TestRoundTrip(t *testing.T) {
	for _, flags := range [][]string{
		{"-1"},
		{"--fast=9", "-B4"},
		{"-3", "-B4D"},
		{"-9", "-B4DX"},
		{"-12", "-BX", "-B5000", "--no-frame-crc"},
		{"-1", "-B3000D"},
		{"-l"},
		{"-l", "-9"},
	} {
		pack := append([]string{"lz4", "-qc"}, flags...)
		applettest.RoundTrip(t, Lz4, applettest.Codec{
			Compress:      pack,
			Decompress:    []string{"lz4", "-dc"},
			RefCompress:   pack,
			RefDecompress: []string{"lz4", "-dc"},
		}, applettest.Inputs(300_000))
	}
}

// TestLargeRoundTrip does the round trip with more data than the largest
// block, of a frame and of the legacy format.
func TestLargeRoundTrip(t *testing.T) {
	if testing.Short() {
		t.Skip("it compresses 9 MB")
	}
	line := []byte("the quick brown fox jumps over the lazy dog\n")
	data := bytes.Repeat(line, 9<<20/len(line))
	for _, flag := range []string{"-1", "-l"} {
		applettest.RoundTrip(t, Lz4, applettest.Codec{
			Compress:      []string{"lz4", "-c", flag},
			Decompress:    []string{"lz4", "-dc"},
			RefCompress:   []string{"lz4", "-c", flag},
			RefDecompress: []string{"lz4", "-dc"},
		}, [][]byte{data})
	}
}

// TestDictionary does the round trip with a dictionary of more than
// 64 KiB, with linked blocks and without.
func TestDictionary(t *testing.T) {
	data := applettest.Inputs(100_000)
	dict := filepath.Join(t.TempDir(), "dict")
	if err := os.WriteFile(dict, data[3], 0o600); err != nil {
		t.Fatal(err)
	}
	in := bytes.Repeat(data[3][50_000:90_000], 4)
	files := []applettest.File{{Path: "dict", Data: string(data[3])}}
	for _, blocks := range []string{"-B4", "-B4D"} {
		run := func(stdin []byte, args ...string) []byte {
			t.Helper()
			a, err := applettest.Run(Lz4, &applettest.Case{Name: "dictionary", Args: args, Stdin: string(stdin), Files: files})
			if err != nil {
				t.Fatal(err)
			}
			if a.Status != 0 {
				t.Fatalf("%q gives the status %d and %q", args, a.Status, a.Stderr)
			}
			return []byte(a.Stdout)
		}
		packed := run(in, "lz4", "-qc", blocks, "-D", "dict")
		if len(packed) > len(in)/10 {
			t.Errorf("%s: the applet gives %d bytes, so it does not use the dictionary", blocks, len(packed))
		}
		if got, text, status := applettest.Reference(t, packed, "lz4", "-dc", "-D", dict); status != 0 || !bytes.Equal(got, in) {
			t.Errorf("%s: lz4 gives %d bytes, the status %d and %q", blocks, len(got), status, text)
		}
		packed, _, _ = applettest.Reference(t, in, "lz4", "-qc", blocks, "-D", dict)
		if got := run(packed, "lz4", "-dc", "-D", "dict"); !bytes.Equal(got, in) {
			t.Errorf("%s: the applet gives %d bytes, want %d", blocks, len(got), len(in))
		}
	}
}

// TestOwnWords checks the answers that differ from those of lz4: the help,
// the version, a bad command line, -v and the benchmark.
func TestOwnWords(t *testing.T) {
	for _, test := range []struct {
		args           string
		stdout, stderr string
		status         int
	}{
		{"lz4 --help", "*** lz4 v1.11.1 64-bit multithread, by Yann Collet ***\n", "", 0},
		{"lz4 -h", "--decompress", "", 0},
		{"lz4 --version", "*** lz4 v1.11.1 64-bit multithread, by Yann Collet ***\n", "", 0},
		{"unlz4 -V", "*** lz4 v1.11.1 64-bit multithread, by Yann Collet ***\n", "", 0},
		{"lz4 -y", "", "Incorrect parameters\n", 1},
		{"lz4 -qq --bes", "", "Incorrect parameters\n", 1},
		{"lz4 -d a", "", "Cannot determine an output filename \nIncorrect parameters\n", 1},
		{"lz4 -b a", "", "lz4: the benchmark (-b) is not supported\n", 1},
		{"lz4 -v a c", "", "Using up to 1 threads for compression \n", 0},
		{"lz4 -v -l a c", "", "! Generating LZ4 Legacy format (deprecated) ! \n", 0},
		{"lz4 -v a c", "", "Done in ", 0},
		{"lz4cat -v a", "a line\n", " : decoded 7 bytes \n", 0},
	} {
		cmd := Lz4
		switch {
		case strings.HasPrefix(test.args, "unlz4"):
			cmd = Unlz4
		case strings.HasPrefix(test.args, "lz4cat"):
			cmd = Lz4cat
		}
		a, err := applettest.Run(cmd, &applettest.Case{
			Name: test.args, Args: strings.Fields(test.args), Files: []applettest.File{{Path: "a", Data: "a line\n"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if a.Status != test.status || !strings.Contains(a.Stdout, test.stdout) || !strings.Contains(a.Stderr, test.stderr) {
			t.Errorf("%s gives the status %d, %q and %q, want %d, %q and %q",
				test.args, a.Status, a.Stdout, a.Stderr, test.status, test.stdout, test.stderr)
		}
	}
}

// FuzzFile decompresses and lists random bytes, after a frame or a magic
// number of each kind. The applet must end, and must not panic.
func FuzzFile(f *testing.F) {
	var b bytes.Buffer
	w := lz4.NewWriter(&b, lz4.Options{Header: lz4.Header{BlockID: 4, ContentChecksum: true}})
	if _, err := w.Write([]byte("hello hello hello hello hello\n")); err != nil {
		f.Fatal(err)
	}
	if err := w.Close(); err != nil {
		f.Fatal(err)
	}
	frame := b.String()
	heads := []string{"", frame, "\x02\x21\x4c\x18", "\x50\x2a\x4d\x18", "\x04\x22\x4d\x18"}
	f.Add([]byte(frame), uint8(0))
	f.Add([]byte(frame), uint8(1))
	f.Add([]byte("\x03\x00\x00\x00\x20hi"), uint8(2))
	f.Add([]byte("\x03\x00\x00\x00abc"+frame), uint8(3))
	f.Fuzz(func(t *testing.T, data []byte, head uint8) {
		if len(data) > 1<<16 {
			return
		}
		in := heads[int(head)%len(heads)] + string(data)
		for _, args := range [][]string{{"lz4", "-dcf"}, {"lz4", "-t", "c"}, {"lz4", "--list", "-v", "c"}, {"lz4", "--list", "c"}} {
			c := &applettest.Case{Name: "fuzz", Args: args, Stdin: in, Files: []applettest.File{{Path: "c", Data: in}}}
			if _, err := applettest.Run(Lz4, c); err != nil {
				t.Error(err)
			}
		}
	})
}
