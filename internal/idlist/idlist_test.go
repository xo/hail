package idlist

import (
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

const text = "0001  First\n" +
	"\t0010  A device\n" +
	"\t0002  A lower number\n" +
	"\t\t8086 0001  A card\n" +
	"\t\t8086 fffe  A card\n" +
	"\t\t8086 fffe  The same card again\n" +
	"\t\t0001 0003  A card of another vendor\n" +
	"\t0011   A name after three blanks\n" +
	"\t\t0001 0003  Ünïcode\n" +
	"ffff  Last\n" +
	"0000  Around\n" +
	"\tffff  A device\n" +
	"C 02  A class\n\t00  A subclass\n\t\t01  An interface\n0123  A line of a part\n"

// TestPack packs lists and unpacks them again.
func TestPack(t *testing.T) {
	for _, s := range []string{"", "0001  First\n", "C 02  A class\n", text} {
		b, err := Pack(s)
		if err != nil {
			t.Fatalf("%q: %v", s, err)
		}
		if got, err := Unpack(string(b)); err != nil || got != s {
			t.Errorf("got %q and %v, want %q", got, err, s)
		}
	}
}

func TestPackError(t *testing.T) {
	for _, s := range []string{
		"0001 One blank\n", "0001  No line feed", "0001  A\n\t001  A short number\n", "0001  A\n\t000G  B\n",
		"0001  A\n\t0002  B\n\t\t0003  A card with one number\n", "0001  A\n\t0002 0003  A device with two\n",
		"0001  A\n\t\t\t0002  Too deep\n", "\tC 02  B\n",
	} {
		if b, err := Pack(s); err == nil {
			t.Errorf("%q gives %d bytes and no error", s, len(b))
		}
	}
}

// packed returns the bytes s as gzip compresses them.
func packed(s string) string {
	var b bytes.Buffer
	w := gzip.NewWriter(&b)
	_, _ = w.Write([]byte(s))
	_ = w.Close()
	return b.String()
}

func TestUnpackError(t *testing.T) {
	for name, s := range map[string]string{
		"nothing":               "",
		"no gzip":               "0001  First\n",
		"a cut file":            packed("\x02\x02\x00\x01A\n")[:20],
		"no lengths":            packed(""),
		"lengths beyond":        packed("\x7f\x02\x00\x01A\n"),
		"a length without end":  packed("\xff\xff\xff\xff\xff\xff\xff"),
		"a level of 3":          packed("\x02\x02\x03\x01A\n"),
		"a number without end":  packed("\x02\x02\x00\x81A\n"),
		"a line without a name": packed("\x02\x00\x00\x01"),
		"a name too many":       packed("\x02\x04\x00\x01A\nB\n"),
	} {
		if got, err := Unpack(s); err == nil {
			t.Errorf("%s: got %q and no error", name, got)
		}
	}
	if got, err := Unpack(packed("\x02\x02\x00\x01A\nrest")); err != nil || got != "0001  A\nrest" {
		t.Errorf("got %q and %v", got, err)
	}
}

// FuzzUnpack makes sure that broken data gives an error or a text of a size that
// belongs to it.
func FuzzUnpack(f *testing.F) {
	f.Add([]byte("\x02\x02\x00\x01A\nrest"))
	f.Add([]byte("\x07\x02\x00\x01\x01\x02\x02\x03\x04A\nB\nC\n"))
	f.Fuzz(func(t *testing.T, b []byte) {
		got, err := Unpack(packed(string(b)))
		if err == nil && (len(got) > 16*len(b) || strings.Contains(got, "\x00") && !bytes.Contains(b, []byte{0})) {
			t.Errorf("%q gives %q", b, got)
		}
	})
}
