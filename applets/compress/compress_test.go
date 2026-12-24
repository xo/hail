package compress

import (
	"bytes"
	"context"
	"errors"
	"io"
	"runtime"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of compress and uncompress and compares the
// answers with ncompress 5.0.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Compress)
	applettest.Golden(t, Uncompress)
}

// widths holds a flag for each width of a code that a user can ask for.
var widths = []string{"-b9", "-b10", "-b11", "-b12", "-b13", "-b14", "-b15", "-b16"}

// skipOther skips a test outside Linux. The gzip and the compress of the BSD
// systems and of macOS are other programs than GNU gzip and ncompress. The
// gzip of FreeBSD does not read this format from a pipe.
func skipOther(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the test compares with GNU gzip and ncompress")
	}
}

// TestRoundTrip checks that gzip decompresses what the applet compresses,
// at each width (D63). The tool ncompress is seldom installed, and gzip
// reads the format too.
func TestRoundTrip(t *testing.T) {
	skipOther(t)
	for _, in := range applettest.Inputs(300_000) {
		for _, w := range widths {
			a, err := applettest.Run(Compress, &applettest.Case{Name: "compress", Args: []string{"compress", "-fc", w}, Stdin: string(in)})
			if err != nil {
				t.Fatal(err)
			}
			got, errText, status := applettest.Reference(t, []byte(a.Stdout), "gzip", "-dc")
			if !bytes.Equal(got, in) || errText != "" || status != 0 {
				t.Errorf("%s: gzip gives %d bytes for %d, %q, %d", w, len(got), len(in), errText, status)
			}
		}
	}
}

// TestReference checks each direction of the round trip with ncompress, and
// that the compressed bytes are the same.
func TestReference(t *testing.T) {
	skipOther(t)
	inputs := applettest.Inputs(300_000)
	// Data that changes makes ncompress clear its table.
	mixed := bytes.Join([][]byte{inputs[2], inputs[4], inputs[3], inputs[4], inputs[2]}, nil)
	inputs = append(inputs, mixed)
	for _, w := range widths {
		ref := w
		if w == "-b9" {
			// ncompress writes a file that nothing reads.
			ref = "-b10"
		}
		applettest.RoundTrip(t, Compress, applettest.Codec{
			Compress:      []string{"compress", "-cf", w},
			Decompress:    []string{"compress", "-dc"},
			RefCompress:   []string{"compress", "-cf", ref},
			RefDecompress: []string{"compress", "-dc"},
		}, inputs)
		if ref != w {
			continue
		}
		for i, in := range inputs {
			want, _, _ := applettest.Reference(t, in, "compress", "-cf", w)
			var got bytes.Buffer
			if _, _, err := encode(context.Background(), &got, bytes.NewReader(in), atoi(w[2:])); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Bytes(), want) {
				t.Errorf("%s: input %d: the applet writes %d bytes that differ from the %d of ncompress", w, i, got.Len(), len(want))
			}
		}
	}
}

// TestKeepsBadInput checks that -f keeps a file that is not in the format,
// which ncompress deletes.
func TestKeepsBadInput(t *testing.T) {
	a, err := applettest.Run(Uncompress, &applettest.Case{
		Name: "bad", Args: []string{"uncompress", "-f", "a.Z"}, Files: []applettest.File{{Path: "a.Z", Data: "hello\n"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Files) != 1 || a.Files[0].Path != "a.Z" || a.Files[0].Data != "hello\n" || a.Status != exitNoGain {
		t.Errorf("got the files %v and the status %d", a.Files, a.Status)
	}
}

// TestHelp checks the help and the messages of bad flags.
func TestHelp(t *testing.T) {
	for _, test := range []struct {
		arg, out, err string
		status        int
	}{
		{"-h", "Usage: compress ", "", 0},
		{"-V", "Compress version: (N)compress 5.0\n", "", 0},
		{"-b", "", "Missing maxbits\nUsage: compress ", 1},
		{"-X", "", "Unknown flag: 'X'; Usage: compress ", 1},
		{"--help", "", "Unknown flag: '-'; Usage: compress ", 1},
	} {
		a, err := applettest.Run(Compress, &applettest.Case{Name: test.arg, Args: []string{"compress", test.arg}})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix([]byte(a.Stdout), []byte(test.out)) || !bytes.HasPrefix([]byte(a.Stderr), []byte(test.err)) || a.Status != test.status {
			t.Errorf("%s: got %q, %q, %d", test.arg, a.Stdout, a.Stderr, a.Status)
		}
	}
}

// limitWriter counts the bytes, and fails after n of them.
type limitWriter struct {
	n int
}

var errLimit = errors.New("the output is too long")

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.n -= len(p); l.n < 0 {
		return 0, errLimit
	}
	return len(p), nil
}

// FuzzDecode reads damaged data. The decoder must end without a panic. A
// code of 16 bits gives at most 65536 bytes, which bounds the output.
func FuzzDecode(f *testing.F) {
	for _, limit := range []int{9, 10, 16} {
		var b bytes.Buffer
		if _, _, err := encode(context.Background(), &b, bytes.NewReader(bytes.Repeat([]byte("hello, "), 2000)), limit); err != nil {
			f.Fatal(err)
		}
		f.Add(b.Bytes())
	}
	f.Add([]byte{magic1, magic2, 0x10, 0x61, 0, 2})
	f.Add([]byte{magic1, magic2, 0x80, 0x61, 2, 4, 8})
	d := new(decoder)
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<12 {
			return
		}
		if _, err := d.decode(context.Background(), &limitWriter{n: len(data) << 16}, bytes.NewReader(data)); errors.Is(err, errLimit) {
			t.Fatal(err)
		}
	})
}

// FuzzEncode compresses random data at each width and reads it back.
func FuzzEncode(f *testing.F) {
	f.Add([]byte("hello, hello, hello"), 9)
	f.Fuzz(func(t *testing.T, data []byte, limit int) {
		limit = minBits + int(uint(limit)%(maxBits-minBits+1))
		// Repeat the data with changes, so that the tables fill.
		in := make([]byte, 0, 40*len(data))
		for i := range 40 {
			for _, c := range data {
				in = append(in, c^byte(i*i>>3))
			}
		}
		var z, out bytes.Buffer
		if _, _, err := encode(context.Background(), &z, bytes.NewReader(in), limit); err != nil {
			t.Fatal(err)
		}
		if _, err := new(decoder).decode(context.Background(), &out, io.Reader(&z)); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(out.Bytes(), in) {
			t.Fatalf("%d bits: %d bytes give back %d", limit, len(in), out.Len())
		}
	})
}
