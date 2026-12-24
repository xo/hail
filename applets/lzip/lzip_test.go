package lzip

import (
	"bytes"
	"context"
	"errors"
	"io"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/xo/hail/applet/applettest"
)

// TestGolden runs the cases of lzip and compares the answers with lzip 1.26.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Lzip)
}

// inputs returns the inputs of the round trips. Random data followed by text
// needs more than one member with a limit of 100 kB.
func inputs() [][]byte {
	in := applettest.Inputs(300_000)
	return append(in, bytes.Join(in, nil))
}

// TestReference checks each direction of the round trip with lzip (D63).
func TestReference(t *testing.T) {
	for _, flags := range [][]string{{"-0"}, {"-6"}, {"-9"}, {"-s4KiB"}, {"-b100k"}, {"-c", "-S100k"}} {
		applettest.RoundTrip(t, Lzip, applettest.Codec{
			Compress:      append([]string{"lzip"}, flags...),
			Decompress:    []string{"lzip", "-d"},
			RefCompress:   append([]string{"lzip"}, flags...),
			RefDecompress: []string{"lzip", "-d"},
		}, inputs())
	}
}

// decompress decodes each member in data.
func decompress(w io.Writer, data []byte) error {
	d := newDecoder(context.Background(), w, bytes.NewReader(data))
	for {
		var h header
		if n := d.read(h[:]); n == 0 {
			return d.err
		}
		if !h.goodMagic() {
			return errMagic
		}
		if err := h.check(); err != nil {
			return err
		}
		if _, err := d.member(&h); err != nil {
			return err
		}
	}
}

// TestRoundTrip checks the encoder with the decoder of the applet, which
// TestReference checks with lzip, and the limits of the members.
func TestRoundTrip(t *testing.T) {
	for _, limit := range []int64{100_000, 2 << 50} {
		for i, in := range inputs() {
			for _, size := range []int64{-1, int64(len(in))} {
				e := &encoder{ctx: context.Background(), r: bytes.NewReader(in), size: size, dict: 1 << 20}
				var z bytes.Buffer
				for first := true; ; first = false {
					if done, err := e.done(); err != nil {
						t.Fatal(err)
					} else if done && !first {
						break
					}
					n := z.Len()
					if err := e.write(&z, limit); err != nil {
						t.Fatal(err)
					}
					if n = z.Len() - n; int64(n) > limit {
						t.Errorf("input %d: a member has %d bytes, more than %d", i, n, limit)
					}
				}
				var out bytes.Buffer
				if err := decompress(&out, z.Bytes()); err != nil || !bytes.Equal(out.Bytes(), in) {
					t.Errorf("input %d: got %d bytes for %d, %v", i, out.Len(), len(in), err)
				}
				ix, err := readIndex(bytes.NewReader(z.Bytes()), int64(z.Len()), false, true)
				if err != nil {
					t.Fatalf("input %d: %v", i, err)
				}
				if last := ix.blocks[0]; last.data+last.dataSize != int64(len(in)) {
					t.Errorf("input %d: the index has %d bytes for %d", i, last.data+last.dataSize, len(in))
				}
			}
		}
	}
}

// TestVolumes checks the volumes of data that does not fit in one.
func TestVolumes(t *testing.T) {
	in := make([]byte, 350_000)
	_, _ = rand.NewChaCha8([32]byte{}).Read(in)
	for _, args := range [][]string{{"lzip", "-S100k", "a"}, {"lzip", "-b100k", "-S250k", "-o", "a", "a"}} {
		a, err := applettest.Run(Lzip, &applettest.Case{Name: "volumes", Args: args, Files: []applettest.File{{Path: "a", Data: string(in)}}})
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		n := 0
		for _, f := range a.Files {
			if !strings.HasSuffix(f.Path, ".lz") {
				continue
			}
			n++
			if data := []byte(f.Data); len(data) > 250_000 {
				t.Errorf("%s has %d bytes", f.Path, len(data))
			} else if err := decompress(&out, data); err != nil {
				t.Errorf("%s: %v", f.Path, err)
			}
		}
		if n < 2 || a.Status != 0 || a.Stderr != "" || !bytes.Equal(out.Bytes(), in) {
			t.Errorf("%v: %d volumes with %d bytes, %q, %d", args, n, out.Len(), a.Stderr, a.Status)
		}
	}
}

// TestDictionaryMemory checks that a small member with a large dictionary in
// its header does not take the memory of the dictionary.
func TestDictionaryMemory(t *testing.T) {
	e := &encoder{ctx: context.Background(), r: strings.NewReader("hello"), size: 5, dict: 1 << 20}
	var z bytes.Buffer
	if err := e.write(&z, 1<<40); err != nil {
		t.Fatal(err)
	}
	data := z.Bytes()
	data[5] = maxDictBits
	d := newDecoder(context.Background(), io.Discard, bytes.NewReader(data))
	var h header
	d.read(h[:])
	if m, err := d.member(&h); err != nil || m.dict != maxDictSize {
		t.Fatalf("got %d, %v", m.dict, err)
	}
	if len(d.win) > chunk {
		t.Errorf("the decoder took %d bytes", len(d.win))
	}
}

// TestHelp checks the help.
func TestHelp(t *testing.T) {
	for _, arg := range []string{"-h", "--help"} {
		a, err := applettest.Run(Lzip, &applettest.Case{Name: arg, Args: []string{"lzip", arg}})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(a.Stdout, "Usage: lzip ") || a.Stderr != "" || a.Status != 0 {
			t.Errorf("%s: got %q, %q, %d", arg, a.Stdout, a.Stderr, a.Status)
		}
	}
}

// limitWriter fails after n bytes.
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

// FuzzDecode reads damaged members. The decoder must end without a panic,
// and its memory must be in proportion to its output.
func FuzzDecode(f *testing.F) {
	for _, in := range []string{"", "a", strings.Repeat("hello, ", 1000)} {
		e := &encoder{ctx: context.Background(), r: strings.NewReader(in), size: int64(len(in)), dict: 1 << 20}
		var z bytes.Buffer
		if err := e.write(&z, 1<<40); err != nil {
			f.Fatal(err)
		}
		f.Add(z.Bytes())
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<12 {
			return
		}
		// The index must agree with the decoder on what is a member.
		var out bytes.Buffer
		err := decompress(io.MultiWriter(&limitWriter{n: 4 << 20}, &out), data)
		ix, ierr := readIndex(bytes.NewReader(data), int64(len(data)), false, true)
		if err != nil || len(data) == 0 {
			return
		}
		if ierr != nil {
			t.Fatalf("the decoder reads the file, and the index gives %v", ierr)
		}
		if last := ix.blocks[0]; last.data+last.dataSize != int64(out.Len()) {
			t.Fatalf("the index has %d bytes, and the decoder %d", last.data+last.dataSize, out.Len())
		}
	})
}

// FuzzNumber checks that the reader of the numbers does not panic.
func FuzzNumber(f *testing.F) {
	for _, s := range []string{"1_000k", "0x1fKi", "-07", "", "0x", "9999999999999999999Ei"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if n, bad := parseNumber(s); bad != "" && n != 0 {
			t.Errorf("%q gives %d and %q", s, n, bad)
		}
	})
}
