package lzo

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
)

// samples returns data of many kinds for the round trips.
func samples() [][]byte {
	r := rand.New(rand.NewPCG(1, 2))
	noise := make([]byte, BlockSize+3)
	for i := range noise {
		noise[i] = byte(r.Uint32())
	}
	var words bytes.Buffer
	list := strings.Fields("the quick brown fox jumps over a lazy dog and then sleeps for hours")
	for words.Len() < 100_000 {
		words.WriteString(list[r.IntN(len(list))])
		words.WriteByte(" \n"[r.IntN(2)])
	}
	// The same bytes come back at each distance around the limits of the
	// kinds of matches.
	var far []byte
	for _, d := range []int{1, 2, near - 1, near, near + 1, middle, middle + 1, maxDistance, maxDistance + 1} {
		far = append(far, noise[:min(40, d)]...)
		far = append(far, noise[1000:1000+max(d-40, 0)]...)
		far = append(far, noise[:min(40, d)]...)
	}
	out := [][]byte{
		[]byte("a"), []byte("ab"), []byte("abc"), []byte("abcd"), []byte("hello\n"),
		bytes.Repeat([]byte("ab"), 6), make([]byte, 13), noise[:20], noise[:300], noise[:65_536],
		words.Bytes(), far, append(append(bytes.Clone(noise[:7000]), words.Bytes()[:9000]...), noise[:7000]...),
	}
	for n := range 40 {
		// The length of the first run and of the last one has many forms.
		out = append(out, append(bytes.Clone(noise[:n+1]), make([]byte, n)...))
		out = append(out, append(make([]byte, n+1), noise[:n]...))
	}
	return out
}

// TestBlocks checks that the decoder gives back the data at each level, and
// that a block grows by no more than its long runs of literals need.
func TestBlocks(t *testing.T) {
	data := samples()
	for level := 1; level <= 9; level++ {
		c := NewCompressor(level)
		for i, in := range data {
			b := c.Append([]byte("before"), in)
			if string(b[:6]) != "before" {
				t.Fatalf("level %d, sample %d: Append changed what was there", level, i)
			}
			b = b[6:]
			if most := len(in) + len(in)/255 + 16; len(b) > most {
				t.Errorf("level %d, sample %d: %d bytes give %d, more than %d", level, i, len(in), len(b), most)
			}
			got := make([]byte, len(in))
			if err := Decompress(got, b); err != nil || !bytes.Equal(got, in) {
				t.Fatalf("level %d, sample %d of %d bytes: error %v, equal %t", level, i, len(in), err, bytes.Equal(got, in))
			}
		}
	}
}

// TestLevels checks that a higher level gives smaller blocks of text.
func TestLevels(t *testing.T) {
	words := samples()[10]
	last := len(words)
	for _, level := range []int{3, 7, 8, 9} {
		n := len(NewCompressor(level).Append(nil, words))
		if n > last || n > len(words)/2 {
			t.Errorf("level %d gives %d bytes of %d, and the level before it %d", level, n, len(words), last)
		}
		last = n
	}
}

// TestDecompress checks streams that are written by hand from the description
// of the format.
func TestDecompress(t *testing.T) {
	const end = "\x11\x00\x00"
	for _, test := range []struct {
		name, in, want string
	}{
		{"no data", end, ""},
		{"a first run", "\x15abcd" + end, "abcd"},
		{"a long first run", "\x00\x01" + strings.Repeat("x", 19) + end, strings.Repeat("x", 19)},
		{"a near match of 3", "\x15abcd\x4c\x00" + end, "abcdabc"},
		{"a match over itself", "\x12a\x2a\x00\x00" + end, "a" + strings.Repeat("a", 12)},
		{"a match of 300", "\x12a\x20\x00\x0c\x00\x00" + end, "a" + strings.Repeat("a", 300)},
		{"a match and 2 literals", "\x15abcd\x4e\x00yz" + end, "abcdabcyz"},
		{"a match of 2 after 1 literal", "\x15abcd\x4d\x00y\x04\x00" + end, "abcdabcycy"},
	} {
		got := make([]byte, len(test.want))
		if err := Decompress(got, []byte(test.in)); err != nil || string(got) != test.want {
			t.Errorf("%s: %q, %v, want %q", test.name, got, err, test.want)
		}
	}
	for _, test := range []struct {
		name, in string
		size     int
	}{
		{"an empty stream", "", 0},
		{"no end", "\x15abcd", 4},
		{"half an end", "\x15abcd\x11\x00", 4},
		{"bytes after the end", "\x15abcd" + end + "x", 4},
		{"less data than its size", "\x15abcd" + end, 5},
		{"more data than its size", "\x15abcd" + end, 3},
		{"a cut run", "\x15abc", 4},
		{"a length that does not end", "\x00\x00\x00\x00", 4},
		{"a length of zeros", string(make([]byte, 1<<16)), 100},
		{"a match before the start", "\x12a\x4c\x01" + end, 4},
		{"a match before any data", "\x20\x01\x00\x00" + end, 3},
		{"a match past the end", "\x12a\x20\xff\x00\x00" + end, 100},
	} {
		if err := Decompress(make([]byte, test.size), []byte(test.in)); !errors.Is(err, ErrCorrupt) {
			t.Errorf("%s: %v, want %v", test.name, err, ErrCorrupt)
		}
	}
}

// pack returns a file with one member for each of data.
func pack(t testing.TB, h Header, level int, data ...[]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	e := NewEncoder(&b, level)
	h.SetLevel(level)
	for _, in := range data {
		if err := e.Header(&h); err != nil {
			t.Fatal(err)
		}
		for in := bytes.Clone(in); len(in) > 0; {
			n := min(len(in), BlockSize)
			if err := e.Block(in[:n]); err != nil {
				t.Fatal(err)
			}
			in = in[n:]
		}
		if err := e.End(); err != nil {
			t.Fatal(err)
		}
	}
	return b.Bytes()
}

// unpack returns the data of the file b, as [NewReader] gives it.
func unpack(b []byte) ([]byte, error) {
	r, err := NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

// TestFile checks the round trip of a file with each kind of header.
func TestFile(t *testing.T) {
	data := samples()
	two := bytes.Repeat(data[10], 6)
	for _, h := range []Header{
		{},
		{Flags: AdlerData, Name: "a", Mode: 0o100644, ModTime: 1<<33 + 5},
		{Flags: AdlerData | AdlerPacked | FromStdin},
		{Flags: CRCData | CRCPacked | CRCHeader, Name: strings.Repeat("n", 255)},
		{Flags: AdlerData | AdlerPacked | CRCData | CRCPacked | Filtered, Filter: 1},
		{Flags: AdlerData | Filtered, Filter: 16},
		{Flags: Filtered},
	} {
		for _, level := range []int{1, 3, 7} {
			b := pack(t, h, level, data[11], nil, two, []byte("x"))
			want := bytes.Join([][]byte{data[11], two, []byte("x")}, nil)
			if got, err := unpack(b); err != nil || !bytes.Equal(got, want) {
				t.Errorf("flags %#x, level %d: %d bytes, %v, want %d", h.Flags, level, len(got), err, len(want))
			}
			got, err := NewDecoder(bytes.NewReader(b)).Next()
			if err != nil {
				t.Fatal(err)
			}
			w := h
			w.SetLevel(level)
			w.Append(nil)
			if *got != w {
				t.Errorf("the header is %+v, want %+v", *got, w)
			}
		}
	}
}

// TestStoredFilter checks a block that did not get smaller, with a filter and
// both checksums. lzop writes such a file and cannot read it.
func TestStoredFilter(t *testing.T) {
	in := []byte("hello\n")
	b := pack(t, Header{Flags: AdlerData | AdlerPacked | CRCData | CRCPacked | Filtered, Filter: 1}, 3, in)
	if got, err := unpack(b); err != nil || !bytes.Equal(got, in) {
		t.Errorf("%q, %v, want %q", got, err, in)
	}
	b[len(b)-5] ^= 1
	if _, err := unpack(b); !errors.Is(err, ErrDataSum) {
		t.Errorf("a changed byte gives %v, want %v", err, ErrDataSum)
	}
}

// TestWriter checks NewWriter with writes of many sizes around a block.
func TestWriter(t *testing.T) {
	in := bytes.Repeat([]byte("0123456789abcdef\n"), 3*BlockSize/17)
	for _, n := range []int{0, 1, BlockSize - 1, BlockSize, BlockSize + 1, 2 * BlockSize, len(in)} {
		for _, step := range []int{1000, BlockSize, len(in)} {
			var b bytes.Buffer
			w, err := NewWriter(&b, 7)
			if err != nil {
				t.Fatal(err)
			}
			for p := in[:n]; len(p) > 0; {
				k := min(step, len(p))
				if m, err := w.Write(p[:k]); m != k || err != nil {
					t.Fatalf("Write gives %d, %v", m, err)
				}
				p = p[k:]
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			if got, err := unpack(b.Bytes()); err != nil || !bytes.Equal(got, in[:n]) {
				t.Errorf("%d bytes in steps of %d: %d bytes, %v", n, step, len(got), err)
			}
		}
	}
}

// TestEnds checks what follows the last member.
func TestEnds(t *testing.T) {
	b := string(pack(t, Header{Flags: AdlerData}, 3, []byte("hello\n")))
	for _, test := range []struct {
		name, in string
		want     error
	}{
		{"nothing", b, io.EOF},
		{"zeros", b + "\x00\x00", ErrZeros},
		{"zeros and more", b + "\x00\x00j", ErrTrailing},
		{"junk", b + "junk", ErrTrailing},
		{"zeros and a member", b + "\x00" + b, ErrTrailing},
		{"a cut header", b + b[:20], io.ErrUnexpectedEOF},
		{"a magic with other ends of lines", b + "\x89LZO\x00\n\x1a\n" + b[9:], ErrDOSToUnix},
	} {
		d := NewDecoder(strings.NewReader(test.in))
		if _, err := d.Next(); err != nil {
			t.Fatal(err)
		}
		if data, err := d.Block(); string(data) != "hello\n" || err != nil {
			t.Fatalf("%q, %v", data, err)
		}
		if _, err := d.Block(); !errors.Is(err, io.EOF) {
			t.Fatal(err)
		}
		if _, err := d.Next(); !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", test.name, err, test.want)
		}
	}
}

// TestFaults checks a file with one fault in it.
func TestFaults(t *testing.T) {
	in := bytes.Repeat([]byte("hello "), 50)
	h := Header{Flags: AdlerData | AdlerPacked, Name: "n"}
	good := pack(t, h, 3, in)
	head := h.Append(nil)
	seal := func(b []byte) []byte {
		sum := len(head) - 4
		return append(binary.BigEndian.AppendUint32(bytes.Clone(b[:sum]), checksum(b[len(Magic):sum], false)), b[len(head):]...)
	}
	at := func(i int, s string) []byte {
		b := bytes.Clone(good)
		copy(b[i:], s)
		return b
	}
	sizes := len(head)
	for _, test := range []struct {
		name string
		in   []byte
		want error
	}{
		{"no data", nil, ErrNotLzop},
		{"other data", []byte("this is not a file of lzop"), ErrNotLzop},
		{"a bad first byte", at(0, "\x09"), ErrLines},
		{"an old version", at(9, "\x08"), ErrHeader},
		{"an old needed version", at(13, "\x08"), ErrHeader},
		{"a new needed version", at(13, "\x20"), ErrNewer},
		{"a bad checksum", at(len(head)-1, "?"), ErrSum},
		{"a bad method", seal(at(15, "\x04")), ErrMethod},
		{"a bad level", seal(at(16, "\x0a")), ErrLevel},
		{"unknown flags", seal(at(19, "\x40")), ErrFlags},
		{"a cut header", good[:20], io.ErrUnexpectedEOF},
		{"a cut block", good[:len(good)-6], io.ErrUnexpectedEOF},
		{"no end", good[:len(good)-4], io.ErrUnexpectedEOF},
		{"a size of 0", at(sizes+4, "\x00\x00\x00\x00"), ErrBlock},
		{"a larger packed size", at(sizes+4, "\x00\x00\x10"), ErrBlock},
		{"a block above the limit", at(sizes, "\x04\x00\x00\x01"), ErrBlock},
		{"a split file", at(sizes, "\xff\xff\xff\xff"), ErrSplit},
		{"a bad checksum of the data", at(sizes+8, "?"), ErrDataSum},
		{"a bad checksum of the block", at(sizes+12, "?"), ErrPackedSum},
	} {
		if _, err := unpack(test.in); !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", test.name, err, test.want)
		}
	}
	b := pack(t, Header{Flags: Filtered | AdlerData, Filter: 17}, 3, in)
	if _, err := unpack(b); !errors.Is(err, ErrFilter) {
		t.Errorf("a filter of 17: %v, want %v", err, ErrFilter)
	}
}

// TestLargeBlock checks a block above the size that lzop reads, and that a
// size without its data takes little memory.
func TestLargeBlock(t *testing.T) {
	const size = 1 << 20
	var b bytes.Buffer
	e := NewEncoder(&b, 3)
	h := Header{Flags: AdlerData}
	h.SetLevel(3)
	if err := e.Header(&h); err != nil {
		t.Fatal(err)
	}
	head := bytes.Clone(b.Bytes())
	in := bytes.Repeat([]byte("large "), size/6)
	if err := e.Block(bytes.Clone(in)); err != nil {
		t.Fatal(err)
	}
	if err := e.End(); err != nil {
		t.Fatal(err)
	}
	if got, err := unpack(b.Bytes()); err != nil || !bytes.Equal(got, in) {
		t.Errorf("%d bytes, %v, want %d", len(got), err, len(in))
	}

	for _, packed := range []uint32{100, maxBlockSize} {
		lie := binary.BigEndian.AppendUint32(bytes.Clone(head), maxBlockSize)
		lie = binary.BigEndian.AppendUint32(lie, packed)
		lie = append(lie, make([]byte, 4+100)...)
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if _, err := unpack(lie); err == nil {
			t.Error("a block with no data gives no error")
		}
		runtime.ReadMemStats(&after)
		if n := after.TotalAlloc - before.TotalAlloc; n > 4<<20 {
			t.Errorf("a packed size of %d takes %d bytes of memory", packed, n)
		}
	}
}

// TestReset checks that a block does not depend on the blocks before it.
func TestReset(t *testing.T) {
	data := samples()
	for _, level := range []int{1, 3, 7} {
		used := NewCompressor(level)
		for _, in := range data[8:14] {
			a, b := used.Append(nil, in), NewCompressor(level).Append(nil, in)
			if !bytes.Equal(a, b) {
				t.Errorf("level %d: a used compressor gives %d bytes, and a new one %d", level, len(a), len(b))
			}
		}
	}
}

// FuzzDecompress decodes random bytes. The decoder must end, and must write
// no byte outside its output.
func FuzzDecompress(f *testing.F) {
	for _, in := range samples()[:12] {
		for _, level := range []int{1, 3, 9} {
			if len(in) < 1<<12 {
				f.Add(NewCompressor(level).Append(nil, in), uint16(len(in)))
			}
		}
	}
	f.Add([]byte("\x12a\x20\x00\x00\x00\x01\x00\x00\x11\x00\x00"), uint16(800))
	f.Fuzz(func(t *testing.T, src []byte, size uint16) {
		buf := bytes.Repeat([]byte{0xa5}, int(size)+16)
		// The capacity ends with the output, so a write after it panics.
		err := Decompress(buf[8:8+int(size):8+int(size)], src)
		for i := range 8 {
			if buf[i] != 0xa5 || buf[len(buf)-1-i] != 0xa5 {
				t.Fatal("the decoder wrote outside its output")
			}
		}
		if err != nil && !errors.Is(err, ErrCorrupt) {
			t.Fatalf("the error is %v", err)
		}
	})
}

// FuzzRoundTrip compresses random bytes at a level, and reads them back.
func FuzzRoundTrip(f *testing.F) {
	for i, in := range samples()[:12] {
		if len(in) < 1<<12 {
			f.Add(in, uint8(i), uint8(i))
		}
	}
	f.Fuzz(func(t *testing.T, in []byte, level, distance uint8) {
		if len(in) > 1<<16 {
			return
		}
		h := Header{Flags: AdlerData | AdlerPacked | CRCPacked | Filtered, Filter: uint32(distance % 17)}
		b := pack(t, h, int(level%9)+1, in)
		if got, err := unpack(b); err != nil || !bytes.Equal(got, in) {
			t.Fatalf("%d bytes, %v, want %d", len(got), err, len(in))
		}
	})
}

// FuzzHeader writes a header and reads it back.
func FuzzHeader(f *testing.F) {
	f.Add(uint32(AdlerData), uint32(0), uint32(0o100644), int64(1), "name", uint8(3))
	f.Add(uint32(CRCHeader|HasPath|Filtered), uint32(16), uint32(0), int64(-1), "a/b", uint8(9))
	f.Fuzz(func(t *testing.T, flags, distance, mode uint32, modTime int64, name string, level uint8) {
		h := Header{Flags: flags & knownFlags &^ ExtraField, Mode: mode, ModTime: modTime, Name: name}
		if h.Flags&Filtered != 0 {
			h.Filter = distance
		}
		h.SetLevel(int(level%9) + 1)
		b := h.Append(nil)
		got, err := NewDecoder(bytes.NewReader(b)).Next()
		if err != nil || *got != h {
			t.Fatalf("%+v, %v, want %+v", got, err, h)
		}
	})
}

// FuzzFile reads random bytes as a file. The reader must end.
func FuzzFile(f *testing.F) {
	in := []byte("hello hello hello hello\n")
	for _, h := range []Header{{Flags: AdlerData}, {Flags: CRCHeader | CRCData | CRCPacked | AdlerPacked}, {Flags: Filtered, Filter: 3}} {
		f.Add(pack(f, h, 3, in, in))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		r, err := NewReader(bytes.NewReader(b))
		if err != nil {
			return
		}
		n, _ := io.Copy(io.Discard, r)
		if most := int64(len(b)) * maxRatio; n > most {
			t.Fatalf("%d bytes give %d", len(b), n)
		}
		// The sizes in a list are those of the data.
		d := NewDecoder(bytes.NewReader(b))
		if _, err := d.Next(); err != nil {
			return
		}
		for {
			if _, _, err := d.Skip(); err != nil {
				break
			}
		}
	})
}

// BenchmarkCompress and BenchmarkDecompress measure each level on text.
func BenchmarkCompress(b *testing.B) {
	in := bytes.Repeat(samples()[10], 3)[:BlockSize]
	for _, level := range []int{1, 3, 7, 8, 9} {
		b.Run(fmt.Sprint(level), func(b *testing.B) {
			c := NewCompressor(level)
			b.SetBytes(int64(len(in)))
			var out []byte
			for b.Loop() {
				out = c.Append(out[:0], in)
			}
		})
	}
}

func BenchmarkDecompress(b *testing.B) {
	in := bytes.Repeat(samples()[10], 3)[:BlockSize]
	packed := NewCompressor(3).Append(nil, in)
	b.SetBytes(int64(len(in)))
	for b.Loop() {
		if err := Decompress(in, packed); err != nil {
			b.Fatal(err)
		}
	}
}
