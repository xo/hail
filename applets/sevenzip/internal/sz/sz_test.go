package sz

import (
	"bytes"
	"encoding/base64"
	"errors"
	"hash/crc32"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"
)

// file is a file in memory that a Writer writes.
type file struct {
	b   []byte
	pos int
}

func (f *file) Write(p []byte) (int, error) {
	f.b = append(f.b[:f.pos], append(slices.Clone(p), f.b[min(len(f.b), f.pos+len(p)):]...)...)
	f.pos += len(p)
	return len(p), nil
}

func (f *file) Seek(off int64, _ int) (int64, error) {
	f.pos = int(off)
	return off, nil
}

// secret is the password of the tests.
func secret() (string, error) {
	return "geheim ü", nil
}

// data returns data that holds code of each kind that the filters change,
// text and random bytes.
func data(size int) []byte {
	r := rand.New(rand.NewPCG(1, 2))
	b := make([]byte, 0, size)
	for len(b) < size {
		n := byte(r.IntN(256))
		switch r.IntN(9) {
		case 0:
			b = append(b, 0xe8, n, 1, 0, 0)
		case 1:
			b = append(b, 0xe9, n, 0xff, 0xff, 0xff)
		case 2:
			b = append(b, n, 1, 0, 0xeb)
		case 3:
			b = append(b, n, 0xf0, n, 0xf8)
		case 4:
			b = append(b, n, 1, 0, 0x94, n&0x1f, 0, 0, 0x90)
		case 5:
			b = append(b, 0x48, 0, n, 1, 0x40, 0, n, 0)
		case 6:
			b = append(b, 0x10, 0, 0, n, 0, 0x50)
		default:
			b = append(b, n, 'a', 'b', 'c')
		}
	}
	return b[:size]
}

// pack returns an archive of the parts, each a file of one folder, and an
// empty file and a folder.
func pack(t *testing.T, w func(*Writer), methods []Method, parts ...[]byte) []byte {
	t.Helper()
	f := &file{}
	zw, err := NewWriter(f)
	if err != nil {
		t.Fatal(err)
	}
	if w != nil {
		w(zw)
	}
	fw, err := zw.NewFolder(methods)
	if err != nil {
		t.Fatal(err)
	}
	var files []File
	now := FileTimeOf(time.Date(2020, 1, 2, 3, 4, 5, 678901200, time.UTC))
	for i, p := range parts {
		if _, err := fw.Write(p); err != nil {
			t.Fatal(err)
		}
		files = append(files, File{Name: "d/ü\xff" + string(rune('a'+i)), Size: uint64(len(p)), CRC: crc32.ChecksumIEEE(p),
			HasCRC: true, MTime: now, Attr: AttrArchive, HasAttr: true})
	}
	if err := fw.Close(files); err != nil {
		t.Fatal(err)
	}
	empty := []File{{Name: "d", Dir: true, Attr: AttrDirectory, HasAttr: true}, {Name: "d/empty", MTime: now}}
	if err := zw.Close(empty); err != nil {
		t.Fatal(err)
	}
	return f.b
}

// check reads the archive b and compares its files with parts.
func check(t *testing.T, b []byte, parts ...[]byte) *Archive {
	t.Helper()
	a, err := Open(bytes.NewReader(b), int64(len(b)), secret)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Files) != len(parts)+2 || !a.Files[0].Dir || a.Files[1].Dir || a.Files[1].Name != "d/empty" || a.Files[2].Name != "d/ü\xffa" {
		t.Fatalf("files: %+v", a.Files)
	}
	if a.Size != int64(len(b)) || a.Files[2].MTime.Fraction() != 6789012 {
		t.Errorf("size %d of %d, time %v", a.Size, len(b), a.Files[2].MTime.Time())
	}
	r, err := a.OpenFolder(0, secret)
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range parts {
		got := make([]byte, len(p))
		if n, err := io.ReadFull(r, got); err != nil || !bytes.Equal(got, p) {
			t.Fatalf("file %d: %d bytes of %d, %v", i, n, len(p), err)
		}
	}
	return a
}

// TestRoundTrip packs and unpacks data with each method.
func TestRoundTrip(t *testing.T) {
	lzma2 := Method{ID: MethodLZMA2, Dict: 1 << 16, LC: 3, PB: 2}
	parts := [][]byte{data(70001), data(3), []byte(strings.Repeat("text ", 9000))}
	for _, c := range []struct {
		name    string
		methods []Method
	}{
		{"copy", []Method{{ID: MethodCopy}}},
		{"lzma", []Method{{ID: MethodLZMA, Dict: 1 << 20, LC: 0, LP: 2, PB: 1}}},
		{"lzma2", []Method{lzma2}},
		{"deflate", []Method{{ID: MethodDeflate, Level: 6}}},
		{"bcj", []Method{{ID: MethodBCJ7z}, lzma2}},
		{"arm", []Method{{ID: MethodARM7z}, lzma2}},
		{"armt", []Method{{ID: MethodARMT7z}, lzma2}},
		{"arm64", []Method{{ID: MethodARM64}, lzma2}},
		{"ppc", []Method{{ID: MethodPPC7z}, lzma2}},
		{"sparc", []Method{{ID: MethodSPARC7z}, lzma2}},
		{"ia64", []Method{{ID: MethodIA647z}, lzma2}},
		{"swap", []Method{{ID: MethodSwap2}, {ID: MethodSwap4}, lzma2}},
		{"delta", []Method{{ID: MethodDelta, Delta: 256}, lzma2}},
	} {
		t.Run(c.name, func(t *testing.T) {
			check(t, pack(t, nil, c.methods, parts...), parts...)
		})
	}
}

// TestEncrypted packs data and the header with a password.
func TestEncrypted(t *testing.T) {
	parts := [][]byte{data(5000), []byte("x")}
	password, _ := secret()
	b := pack(t, func(w *Writer) {
		w.Encrypt, w.Password, w.EncryptHeader = true, password, true
	}, []Method{{ID: MethodBCJ7z}, {ID: MethodCopy}}, parts...)
	if a := check(t, b, parts...); !a.HeaderEncrypted || !a.Folders[0].Encrypted() {
		t.Error("the archive is not encrypted")
	}
	wrong := func() (string, error) { return "no", nil }
	if _, err := Open(bytes.NewReader(b), int64(len(b)), wrong); !errors.Is(err, ErrPassword) {
		t.Errorf("a wrong password gives %v", err)
	}
	if _, err := Open(bytes.NewReader(b), int64(len(b)), nil); !errors.Is(err, ErrPassword) {
		t.Errorf("no password gives %v", err)
	}
}

// TestCopyFolder copies the packed data of an archive into another.
func TestCopyFolder(t *testing.T) {
	parts := [][]byte{data(5000), []byte("x")}
	b := pack(t, nil, []Method{{ID: MethodLZMA2, Dict: 1 << 12, LC: 3, PB: 2}}, parts...)
	a := check(t, b, parts...)
	f := &file{}
	w, err := NewWriter(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.CopyFolder(a, 0, slices.Clone(a.Files[2:])); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(a.Files[:2]); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.b, b) {
		t.Errorf("the copy has %d bytes that differ from the %d of the original", len(f.b), len(b))
	}
}

// reference is an archive that 7-Zip 26.06 wrote with -mx0 -mhc=off.
const reference = "" +
	"N3q8ryccAAQQ1iSUDwAAAAAAAADiAAAAAAAAAABXu/9oZWxsbwp3b3JsZAp6egoBBAYAAwkGBgMABwsDAAEBAAEBAAEBAAwGBgMA" +
	"CAoBIDA6NqhhON32TCKTAAAFBw4B8A8BEBkGAAAAAAAAEUUAdAAAAHQALwBkAAAAdAAvAGUAbQBwAAAAdAAvAGUAAAB0AC8AYQAA" +
	"AHQALwBkAC8AYgAAAHQALwB6AC4AdAB4AHQAAAAUOgEAgADEShnB1QGAAMRKGcHVAYAAxEoZwdUBgADEShnB1QGAAMRKGcHVAYAA" +
	"xEoZwdUBgADEShnB1QEVHgEAEIDtQRCA7UEQgO1BIICkgSCApIEggKSBIICkgQAA"

// TestSameBytes copies an archive of 7-Zip. The header has the same bytes.
func TestSameBytes(t *testing.T) {
	b, err := base64.StdEncoding.DecodeString(reference)
	if err != nil {
		t.Fatal(err)
	}
	a, err := Open(bytes.NewReader(b), int64(len(b)), nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &file{}
	w, err := NewWriter(f)
	if err != nil {
		t.Fatal(err)
	}
	w.PlainHeader = true
	i := slices.IndexFunc(a.Files, func(f File) bool { return f.Folder >= 0 })
	for k := range a.Folders {
		if err := w.CopyFolder(a, k, slices.Clone(a.Files[i+k:i+k+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(a.Files[:i]); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(f.b, b) {
		t.Errorf("got  %x\nwant %x", f.b, b)
	}
}

// TestDamaged opens archives that are cut, changed or not archives.
func TestDamaged(t *testing.T) {
	part := []byte("hello hello hello hello\n")
	b := pack(t, func(w *Writer) { w.PlainHeader = true }, []Method{{ID: MethodCopy}}, part)
	change := func(i int) []byte {
		c := slices.Clone(b)
		c[i] ^= 0x55
		return c
	}
	for _, c := range []struct {
		name string
		b    []byte
		want error
	}{
		{"empty", nil, ErrFormat},
		{"text", part, ErrFormat},
		{"signature", change(0), ErrFormat},
		{"start header", change(13), ErrFormat},
		{"cut start", b[:20], ErrTruncated},
		{"cut", b[:len(b)-1], ErrTruncated},
		{"header", change(len(b) - 3), ErrHeaderCRC},
	} {
		if _, err := Open(bytes.NewReader(c.b), int64(len(c.b)), nil); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

// FuzzOpen reads damaged headers and the data of their folders. The reader
// must end without a panic, and give no more data than the header says.
func FuzzOpen(f *testing.F) {
	lzma2 := Method{ID: MethodLZMA2, Dict: 1 << 16, LC: 3, PB: 2}
	for _, m := range [][]Method{{{ID: MethodCopy}}, {lzma2}, {{ID: MethodBCJ7z}, {ID: MethodLZMA, Dict: 1 << 12, LC: 3, PB: 2}}, {{ID: MethodDelta, Delta: 3}, {ID: MethodDeflate, Level: 1}}} {
		out := &file{}
		w, err := NewWriter(out)
		if err != nil {
			f.Fatal(err)
		}
		fw, err := w.NewFolder(m)
		if err != nil {
			f.Fatal(err)
		}
		if _, err := fw.Write(data(300)); err != nil {
			f.Fatal(err)
		}
		if err := fw.Close([]File{{Name: "a", Size: 100}, {Name: "b", Size: 200}}); err != nil {
			f.Fatal(err)
		}
		f.Add(w.header(w.files), out.b[signatureSize:])
	}
	f.Fuzz(func(t *testing.T, header, packed []byte) {
		// The header is not packed and its CRC is right, so that the
		// fuzzer changes the header itself.
		a := &Archive{r: bytes.NewReader(packed), Size: int64(signatureSize + len(packed))}
		p := &parser{buf: header}
		if id, err := p.number(); err != nil || id != idHeader || a.header(p) != nil {
			return
		}
		if len(a.Files) > len(header) {
			t.Fatalf("%d files in a header of %d bytes", len(a.Files), len(header))
		}
		for i := range a.Folders {
			if i == 4 {
				break
			}
			for k, c := range a.Folders[i].Coders {
				if c.Method == MethodAES && len(c.Props) > 0 {
					// Few rounds, for the time of the fuzzer.
					a.Folders[i].Coders[k].Props[0] &= 0xc7
				}
			}
			r, err := a.OpenFolder(i, secret)
			if err != nil {
				continue
			}
			n, _ := io.Copy(io.Discard, io.LimitReader(r, 1<<22))
			if uint64(n) > a.Folders[i].Size() {
				t.Fatalf("folder %d gives %d bytes of %d", i, n, a.Folders[i].Size())
			}
		}
	})
}
