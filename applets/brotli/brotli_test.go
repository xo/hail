package brotli

import (
	"bytes"
	"context"
	"io"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of brotli and compares the answers with brotli
// 1.2.1.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Brotli)
}

// TestReference checks each direction of the round trip with brotli (D63).
func TestReference(t *testing.T) {
	for _, flags := range [][]string{
		{"-0"}, {"-1"}, {"-2"}, {"-5"}, {"-9"}, {"-q", "11"}, {"-5", "-w", "10"}, {"-5", "--large_window=26"},
	} {
		applettest.RoundTrip(t, Brotli, applettest.Codec{
			Compress:      append([]string{"brotli", "-c"}, flags...),
			Decompress:    []string{"brotli", "-dc"},
			RefCompress:   append([]string{"brotli", "-c"}, flags...),
			RefDecompress: []string{"brotli", "-dc"},
		}, applettest.Inputs(300_000))
	}
}

// newCoder returns a coder for the tests of the format.
func newCoder(p params) *coder {
	return &coder{inv: &applet.Invocation{Stderr: io.Discard}, ctx: context.Background(), params: p}
}

// compress returns the stream of in.
func compress(tb testing.TB, p params, in []byte) []byte {
	tb.Helper()
	var z bytes.Buffer
	if err := newCoder(p).encode(&z, bytes.NewReader(in), int64(len(in))); err != nil {
		tb.Fatal(err)
	}
	return z.Bytes()
}

// decompress decodes data, and writes at most limit bytes.
func decompress(p params, data []byte, limit int) ([]byte, error) {
	c := newCoder(p)
	out := &limitWriter{n: limit}
	err := c.decode(&sink{w: out}, &source{ctx: c.ctx, r: bytes.NewReader(data)})
	return out.Bytes(), err
}

// limitWriter fails after n bytes.
type limitWriter struct {
	bytes.Buffer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if l.n -= len(p); l.n < 0 {
		return 0, io.ErrShortWrite
	}
	return l.Buffer.Write(p)
}

// TestChunks checks the ends of the streams near the size of the buffer of
// the module, which takes some of them for the end of the data and other
// ones for more data.
func TestChunks(t *testing.T) {
	r := rand.NewChaCha8([32]byte{})
	for size := chunkSize - 60; size < chunkSize+20; size++ {
		in := make([]byte, size)
		_, _ = r.Read(in[:size-300])
		z := compress(t, params{quality: 5}, in)
		if got, err := decompress(params{}, z, 1<<20); err != nil || !bytes.Equal(got, in) {
			t.Fatalf("a stream of %d bytes gives %d bytes for %d, %v", len(z), len(got), size, err)
		}
		if _, err := decompress(params{}, append(z[:len(z):len(z)], 'x'), 1<<20); err != errExtra {
			t.Fatalf("a stream of %d bytes and a byte: %v", len(z), err)
		}
	}
}

// TestConcatenated checks -K with streams of many sizes and windows.
func TestConcatenated(t *testing.T) {
	var z, want []byte
	for i := range 200 {
		in := bytes.Repeat([]byte("hello, "), i*i%97)
		want = append(want, in...)
		z = append(z, compress(t, params{quality: i % 12, window: 10 + i%15}, in)...)
	}
	got, err := decompress(params{concatenated: true}, z, 1<<20)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("got %d bytes for %d, %v", len(got), len(want), err)
	}
	if _, err := decompress(params{concatenated: true}, z[:len(z)-1], 1<<20); err == nil {
		t.Error("the last stream ends early, and there is no error")
	}
}

// TestComment checks the comments of each size and window.
func TestComment(t *testing.T) {
	for window := minWindow; window <= maxWindow; window++ {
		for _, size := range []int{1, 2, 79, 80} {
			comment := bytes.Repeat([]byte{0xa5}, size)
			z := compress(t, params{quality: 5, window: window, comment: comment}, []byte("hello"))
			if got, err := decompress(params{comment: comment}, z, 100); err != nil || string(got) != "hello" {
				t.Errorf("window %d, %d bytes: got %q, %v", window, size, got, err)
			}
			if _, err := decompress(params{comment: comment[1:]}, z, 100); size > 1 && err != errComment {
				t.Errorf("window %d, %d bytes: another comment gives %v", window, size, err)
			}
		}
	}
}

// TestLargeWindow checks that a window above the limit is an error.
func TestLargeWindow(t *testing.T) {
	for bits, want := range map[int]bool{10: true, 28: true, 29: false, 30: false} {
		// A window of the large format, and an empty last block.
		_, err := decompress(params{}, []byte{0x11, byte(bits) | 3<<6}, 10)
		if (err == nil) != want {
			t.Errorf("%d bits: %v", bits, err)
		}
	}
}

// TestMessages checks the messages for the flags. After each one the program
// writes its help to the standard output, which has other words here, so
// that the cases of the golden file cannot hold it. brotli 1.2.1 gave the
// messages.
func TestMessages(t *testing.T) {
	for _, test := range []struct {
		args, want string
	}{
		{"-1 -2", "quality already set\n"},
		{"-Z --quality=3", "quality already set\n"},
		{"-c --stdout", "write to standard output already set\n"},
		{"-c -o x", "write to standard output already set (-o)\n"},
		{"-c --output=x", "write to standard output already set (--output)\n"},
		{"-dt", "command already set when parsing -t\n"},
		{"-d --test", "command already set when parsing --test\n"},
		{"-t --decompress", "command already set when parsing --decompress\n"},
		{"-ff", "force output overwrite already set\n"},
		{"-kj", "argument --rm / -j or --keep / -k already set\n"},
		{"-nn", "argument --no-copy-stat / -n already set\n"},
		{"-s --squash", "argument --squash / -s already set\n"},
		{"-vv", "argument --verbose / -v already set\n"},
		{"-dKK", "argument -K / --concatenated already set\n"},
		{"-x", "invalid argument -x\n"},
		{"-q5x", "expected parameter for argument -q\n"},
		{"-w", "expected parameter for argument -w\n"},
		{"-q 12", "error parsing quality value [12]\n"},
		{"--q=x", "error parsing quality value [x]\n"},
		{"-w 010", "error parsing lgwin value [010]\n"},
		{"--lgwin=9", "lgwin parameter (9) smaller than the minimum (10)\n"},
		{"-w 10 --la=10", "lgwin parameter already set\n"},
		{"--large_window=31", "error parsing lgwin value [31]\n"},
		{"-C a!", "invalid base64-encoded comment\n"},
		{"-C aa --comment=aa", "comment already set\n"},
		{"-D a --d=a", "dictionary path already set\n"},
		{"-S a --suffix=a", "suffix already set\n"},
		{"--foo", "must pass the parameter as --foo=value\n"},
		{"--output=", "must pass the parameter as --output==value\n"},
		{"--foo=1", "invalid parameter: [foo=1]\n"},
		{strings.Repeat("-- ", 24) + "a", ""},
		{"-S /x", ""},
		{"-c a b", ""},
		{"-tc", ""},
		{"-K", ""},
		{"-sc", ""},
		{"-dK -C aa", ""},
	} {
		args := append([]string{"brotli"}, strings.Fields(test.args)...)
		if strings.HasPrefix(test.args, "-- ") {
			// The words after the first "--" are names.
			args = append([]string{"brotli"}, make([]string, 23)...)
			args, test.want = append(args, "a"), "too many options passed\n"
		}
		a, err := applettest.Run(Brotli, &applettest.Case{Name: test.args, Args: args})
		if err != nil {
			t.Fatal(err)
		}
		if a.Stderr != test.want || !strings.HasPrefix(a.Stdout, "Usage: brotli ") || a.Status != 1 {
			t.Errorf("%s: got %q, %q, %d", test.args, a.Stderr, a.Stdout, a.Status)
		}
	}
}

// TestAliases checks the names brcat and unbrotli, and that -h writes to the
// standard error, as brotli does.
func TestAliases(t *testing.T) {
	z := compress(t, params{quality: 5}, []byte("hi\n"))
	files := []applettest.File{{Path: "a.br", Data: string(z) + string(z)}, {Path: "b.br", Data: string(z)}}
	for _, test := range []struct {
		args           []string
		out, errPrefix string
		status, files  int
	}{
		{[]string{"/bin/brcat", "a.br"}, "hi\nhi\n", "", 0, 2},
		{[]string{"unbrotli", "b.br"}, "", "", 0, 3},
		{[]string{"unbrotli.exe", "a.br"}, "", "corrupt input [a.br]\n", 1, 2},
		{[]string{"brotli", "-h"}, "", "Usage: brotli ", 0, 2},
		{[]string{"brotli", "-dc", "-D", "a.br", "b.br"}, "", "dictionary [a.br]: this applet does not support", 1, 2},
		{[]string{"brotli", "-D", "x"}, "", "failed to open dictionary file [x]: No such file or directory\n", 1, 2},
	} {
		a, err := applettest.Run(Brotli, &applettest.Case{Name: test.args[0], Args: test.args, Files: files})
		if err != nil {
			t.Fatal(err)
		}
		if a.Stdout != test.out || !strings.HasPrefix(a.Stderr, test.errPrefix) || a.Status != test.status || len(a.Files) != test.files {
			t.Errorf("%q: got %q, %q, %d, %d files", test.args, a.Stdout, a.Stderr, a.Status, len(a.Files))
		}
	}
}

// FuzzDecode reads damaged streams. The decoder must end without a panic,
// and -K must give the data of a file with one stream too.
func FuzzDecode(f *testing.F) {
	for _, in := range []string{"", "a", strings.Repeat("hello, ", 1000)} {
		for _, p := range []params{{quality: 1}, {quality: 5, window: 16}, {quality: 11, comment: []byte("hello")}} {
			z := compress(f, p, []byte(in))
			f.Add(z)
			f.Add(append(z, z...))
		}
	}
	f.Add([]byte{0x11, 0xdc})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<12 {
			return
		}
		one, err := decompress(params{}, data, 8<<20)
		many, kerr := decompress(params{concatenated: true}, data, 8<<20)
		_, _ = decompress(params{comment: []byte("hello")}, data, 8<<20)
		switch {
		case err == nil && (kerr != nil || !bytes.Equal(one, many)):
			t.Fatalf("one stream gives %d bytes, and -K %d, %v", len(one), len(many), kerr)
		case kerr == nil && err != nil && err != errExtra:
			t.Fatalf("-K reads the file, and the decoder gives %v", err)
		}
	})
}
