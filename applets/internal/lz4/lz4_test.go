package lz4

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"strings"
	"testing"
)

// samples returns data of many kinds for the round trips.
func samples() [][]byte {
	r := rand.New(rand.NewPCG(1, 2))
	noise := make([]byte, 200_000)
	for i := range noise {
		noise[i] = byte(r.Uint32())
	}
	var words bytes.Buffer
	list := strings.Fields("the quick brown fox jumps over a lazy dog and then sleeps for hours")
	for words.Len() < 300_000 {
		words.WriteString(list[r.IntN(len(list))])
		words.WriteByte(" \n"[r.IntN(2)])
	}
	mixed := append(append(bytes.Clone(noise[:70_000]), words.Bytes()[:90_000]...), noise[:70_000]...)
	return [][]byte{
		nil, []byte("a"), []byte("hello\n"), bytes.Repeat([]byte("ab"), 6), bytes.Repeat([]byte{0}, 13),
		noise[:65_536], noise, words.Bytes(), mixed, make([]byte, 262_145),
	}
}

// pack compresses data with o.
func pack(t testing.TB, data []byte, o Options) []byte {
	t.Helper()
	var b bytes.Buffer
	w := NewWriter(&b, o)
	for p := data; len(p) > 0; {
		n := min(len(p), 10_007)
		if _, err := w.Write(p[:n]); err != nil {
			t.Fatal(err)
		}
		p = p[n:]
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if w.Written() != int64(b.Len()) {
		t.Fatalf("Written gives %d, want %d", w.Written(), b.Len())
	}
	return b.Bytes()
}

// unpack decodes one frame with its magic number.
func unpack(b, dict []byte) ([]byte, []byte, error) {
	if len(b) < 4 {
		return nil, nil, io.ErrUnexpectedEOF
	}
	d := Decoder{Dict: dict}
	r := bytes.NewReader(b[4:])
	var out bytes.Buffer
	var err error
	if binary.LittleEndian.Uint32(b) == LegacyMagic {
		_, _, err = d.Legacy(&out, r)
	} else {
		_, err = d.Frame(&out, r)
	}
	return out.Bytes(), b[len(b)-r.Len():], err
}

// TestRoundTrip checks that the reader gives back what the writer took, for
// each kind of frame.
func TestRoundTrip(t *testing.T) {
	dict := []byte(strings.Repeat("the quick brown fox jumps over a lazy dog\n", 2000))
	var opts []Options
	for _, level := range []int{-5, 1, 2, 9} {
		for _, linked := range []bool{false, true} {
			for _, d := range [][]byte{nil, []byte("the quick"), dict} {
				opts = append(opts,
					Options{Header: Header{BlockID: 4, Linked: linked, ContentChecksum: true}, Level: level, Dict: d},
					Options{Header: Header{BlockID: 5, Linked: linked, BlockChecksum: true}, Level: level, Dict: d, Fit: true},
					Options{Header: Header{BlockID: 4, Linked: linked}, Level: level, Dict: d, BlockBytes: 5000},
				)
			}
		}
		opts = append(opts, Options{Legacy: true, Level: level})
	}
	for i, data := range samples() {
		for _, o := range opts {
			b := pack(t, data, o)
			got, rest, err := unpack(b, o.Dict)
			if err != nil || !bytes.Equal(got, data) || len(rest) != 0 {
				t.Fatalf("sample %d, level %d, legacy %t, header %+v, block %d, dictionary of %d: got %d bytes, want %d, rest %d, error %v",
					i, o.Level, o.Legacy, o.Header, o.BlockBytes, len(o.Dict), len(got), len(data), len(rest), err)
			}
		}
	}
}

// TestHistory checks that the writer uses the history of linked blocks and
// the dictionary, at the levels of both match finders.
func TestHistory(t *testing.T) {
	noise := samples()[5]
	for _, level := range []int{1, 9} {
		twice := append(bytes.Clone(noise[:50_000]), noise[:50_000]...)
		o := Options{Header: Header{BlockID: 4, Linked: true}, Level: level, BlockBytes: 50_000}
		if n := len(pack(t, twice, o)); n > 51_000 {
			t.Errorf("level %d: linked blocks take %d bytes", level, n)
		}
		for _, linked := range []bool{false, true} {
			o := Options{Header: Header{BlockID: 4, Linked: linked}, Level: level, Dict: noise}
			if n := len(pack(t, noise[1000:60_000], o)); n > 1000 {
				t.Errorf("level %d, linked %t: data of the dictionary takes %d bytes", level, linked, n)
			}
		}
	}
}

// TestChecksum compares xxHash32 with known values, in writes of each size.
func TestChecksum(t *testing.T) {
	for _, test := range []struct {
		data string
		want uint32
	}{
		{"", 0x02CC5D05},
		{"a", 0x550D7456},
		{"abc", 0x32D153FF},
		{"Nobody inspects the spammish repetition", 0xE2293B2F},
	} {
		for size := 1; size < 40; size++ {
			var d digest
			d.reset()
			for p := []byte(test.data); len(p) > 0; {
				n := min(len(p), size)
				d.write(p[:n])
				p = p[n:]
			}
			if got := d.sum(); got != test.want {
				t.Errorf("checksum of %q in writes of %d is %#x, want %#x", test.data, size, got, test.want)
			}
		}
	}
}

// frame returns a frame with the bytes flags and bd, a right checksum of
// the header, and the bytes rest.
func frame(flags, bd byte, rest string) []byte {
	b := binary.LittleEndian.AppendUint32(nil, Magic)
	b = append(b, flags, bd, byte(checksum([]byte{flags, bd})>>8))
	return append(b, rest...)
}

// TestDamaged checks the fault of each kind of damage.
func TestDamaged(t *testing.T) {
	sum := frame(0x64, 0x40, "\x02\x00\x00\x80hi\x00\x00\x00\x00abcd")
	block := frame(0x70, 0x40, "\x02\x00\x00\x80hiabcd\x00\x00\x00\x00")
	badHeader := frame(0x60, 0x40, "\x00\x00\x00\x00")
	badHeader[6]++
	sized := pack(t, []byte("hello"), Options{Header: Header{BlockID: 4, HasSize: true, Size: 4}})
	legacy := func(s string) []byte {
		return append(binary.LittleEndian.AppendUint32(nil, LegacyMagic), s...)
	}
	for _, test := range []struct {
		name string
		data []byte
		want error
	}{
		{"content checksum", sum, ErrContentChecksum},
		{"block checksum", block, ErrBlockChecksum},
		{"header checksum", badHeader, ErrHeaderChecksum},
		{"version", frame(0xa0, 0x40, ""), ErrVersion},
		{"reserved flag", frame(0x62, 0x40, ""), ErrReserved},
		{"reserved size bit", frame(0x60, 0xc0, ""), ErrReserved},
		{"reserved low bits", frame(0x60, 0x41, ""), ErrReserved},
		{"block size", frame(0x60, 0x30, ""), ErrBlockSize},
		{"block too large", frame(0x60, 0x40, "\x01\x00\x01\x80"), ErrBlockSize},
		{"huge block", frame(0x60, 0x70, "\xff\xff\xff\x7f"), ErrBlockSize},
		{"content size", sized, ErrFrameSize},
		{"no history", frame(0x60, 0x40, "\x04\x00\x00\x00\x00\x01\x00\x00"), ErrBlock},
		{"distance 0", frame(0x60, 0x40, "\x05\x00\x00\x00\x10a\x00\x00\x00"), ErrBlock},
		{"literals past the end", frame(0x60, 0x40, "\x02\x00\x00\x00\x50a"), ErrBlock},
		{"no end", frame(0x60, 0x40, ""), io.ErrUnexpectedEOF},
		{"cut header", frame(0x60, 0x40, "")[:6], io.ErrUnexpectedEOF},
		{"cut block", frame(0x60, 0x40, "\x09\x00\x00\x80a"), io.ErrUnexpectedEOF},
		{"legacy size", legacy("\x01\x00"), ErrLegacySize},
		{"legacy data", legacy("\x05\x00\x00\x00a"), ErrLegacyData},
		{"legacy block", legacy("\x02\x00\x00\x00\x50a"), ErrLegacyBlock},
	} {
		if _, _, err := unpack(test.data, nil); !errors.Is(err, test.want) {
			t.Errorf("%s: got the error %v, want %v", test.name, err, test.want)
		}
	}
}

// TestBlockBound checks that a block cannot give more than its frame
// allows, however small it is.
func TestBlockBound(t *testing.T) {
	// One literal, and a match of far more than 64 KiB.
	src := "\x1fa\x01\x00" + strings.Repeat("\xff", 2000) + "\x00\x50abcde"
	b := frame(0x60, 0x40, string(binary.LittleEndian.AppendUint32(nil, uint32(len(src))))+src)
	out, _, err := unpack(b, nil)
	if !errors.Is(err, ErrBlock) || len(out) != 0 {
		t.Errorf("got %d bytes and the error %v, want %v", len(out), err, ErrBlock)
	}
}

// errWriter fails each write.
type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// TestWriteError checks that an error of the output is a *WriteError.
func TestWriteError(t *testing.T) {
	var we *WriteError
	var d Decoder
	_, err := d.Frame(errWriter{}, strings.NewReader(string(frame(0x60, 0x40, "\x02\x00\x00\x80hi")[4:])))
	if !errors.As(err, &we) || !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("the reader gives %v", err)
	}
	w := NewWriter(errWriter{}, Options{Header: Header{BlockID: 4}})
	if err := w.Close(); !errors.As(err, &we) {
		t.Errorf("the writer gives %v", err)
	}
}

// limitWriter counts what it takes.
type limitWriter struct{ n int64 }

func (l *limitWriter) Write(p []byte) (int, error) {
	l.n += int64(len(p))
	return len(p), nil
}

// FuzzDecode decodes random bytes as a frame. It must not panic, and its
// output must stay within what the format allows for the input.
func FuzzDecode(f *testing.F) {
	for _, data := range samples()[:5] {
		for _, linked := range []bool{false, true} {
			f.Add(pack(f, data, Options{Header: Header{BlockID: 4, Linked: linked, BlockChecksum: linked, ContentChecksum: true}})[4:], linked)
		}
		f.Add(pack(f, data, Options{Legacy: true})[4:], true)
	}
	f.Fuzz(func(t *testing.T, b []byte, dict bool) {
		if len(b) > 1<<16 {
			return
		}
		var d Decoder
		if dict {
			d.Dict = []byte("the quick brown fox")
		}
		var w limitWriter
		if _, err := d.Frame(&w, bytes.NewReader(b)); err == nil && w.n > int64(len(b))*255 {
			t.Errorf("%d bytes gave %d bytes", len(b), w.n)
		}
		w.n = 0
		if _, _, err := d.Legacy(&w, bytes.NewReader(b)); err == nil && w.n > int64(len(b))*255 {
			t.Errorf("%d bytes of a legacy frame gave %d bytes", len(b), w.n)
		}
	})
}

// FuzzRoundTrip compresses random data and reads it back.
func FuzzRoundTrip(f *testing.F) {
	f.Add([]byte("hello hello hello hello hello"), uint8(1), uint8(30), true)
	f.Add([]byte("abcabcabcabcabcabcabcabcabcabc"), uint8(9), uint8(7), false)
	f.Fuzz(func(t *testing.T, data []byte, level, block uint8, linked bool) {
		if len(data) > 1<<16 {
			return
		}
		o := Options{
			Header: Header{BlockID: 4, Linked: linked, ContentChecksum: true},
			Level:  int(level % 13), BlockBytes: int(block) * 8, Dict: data[:len(data)/3],
		}
		got, _, err := unpack(pack(t, data, o), o.Dict)
		if err != nil || !bytes.Equal(got, data) {
			t.Error(fmt.Sprintf("options %+v: got %d bytes, want %d, error %v", o, len(got), len(data), err))
		}
	})
}
