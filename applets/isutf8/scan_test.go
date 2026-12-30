package isutf8

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/moreutils/moretest"
	"github.com/xo/hail/vfs"
)

// TestScanAgainstGo compares decode with package unicode/utf8 for every start
// of a character, with four bytes and with fewer.
func TestScanAgainstGo(t *testing.T) {
	ends := []byte{0x00, 0x41, 0x7f, 0x80, 0x8f, 0x90, 0x9f, 0xa0, 0xbf, 0xc0, 0xff}
	for a := range 256 {
		for _, b := range ends {
			for _, c := range ends {
				for _, d := range ends {
					p := []byte{byte(a), b, c, d}
					for n := 1; n <= 4; n++ {
						r, size := utf8.DecodeRune(p[:n])
						valid := r != utf8.RuneError || size > 1
						got, text := decode(p[:n])
						if valid != (text == "") || valid && got != size {
							t.Fatalf("% x: length %d, text %q, and Go says %d, %v", p[:n], got, text, size, valid)
						}
					}
				}
			}
		}
	}
}

// TestScanBuffers checks the place of a fault past the first buffers, for
// readers that give the bytes in parts.
func TestScanBuffers(t *testing.T) {
	for _, before := range []int{0, 1, 2, 3, 65533, 65534, 65535, 65536, 65537, 200000} {
		data := append(bytes.Repeat([]byte("é\n"), before/3), strings.Repeat("x", before%3)...)
		at := int64(len(data))
		data = append(data, "\xe2\x82(end of the file"...)
		for name, r := range map[string]func() *fault{
			"whole": func() *fault { f, _ := scan(context.Background(), bytes.NewReader(data), true); return f },
			"parts": func() *fault {
				f, _ := scan(context.Background(), iotest.HalfReader(bytes.NewReader(data)), true)
				return f
			},
		} {
			f := r()
			if f == nil {
				t.Errorf("%d bytes, %s: no fault", before, name)
				continue
			}
			if f.offset != at || f.line != int64(before/3)+1 || f.column != int64(before%3) {
				t.Errorf("%d bytes, %s: line %d, column %d, offset %d, want offset %d", before, name, f.line, f.column, f.offset, at)
			}
			from := max(0, at-dumpBytes)
			if want := data[from : at+dumpBytes]; !bytes.Equal(f.around, want) || f.at != int(at-from) {
				t.Errorf("%d bytes, %s: the bytes around are % x at %d, want % x", before, name, f.around, f.at, want)
			}
		}
	}
}

// TestOwnAnswers checks where isutf8 differs from the reference: it lists an
// empty file as valid, and does not pass a directory.
func TestOwnAnswers(t *testing.T) {
	mem := vfs.NewMem()
	for _, d := range []string{"w", "w/d"} {
		if err := vfs.Mkdir(mem, d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f, err := vfs.OpenFile(mem, "w/empty", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	inv := func() *applet.Invocation { return &applet.Invocation{FS: mem, Dir: "/w"} }
	res, out, _ := moretest.Run(context.Background(), Isutf8, inv(), "-i", "empty")
	if res.Status != 0 || out != "empty\n" {
		t.Errorf("an empty file: status %d, output %q", res.Status, out)
	}
	res, out, errOut := moretest.Run(context.Background(), Isutf8, inv(), "d")
	if res.Status != 1 || out != "" || errOut != "read: d: Is a directory\n" {
		t.Errorf("a directory: status %d, output %q, %q", res.Status, out, errOut)
	}
}
