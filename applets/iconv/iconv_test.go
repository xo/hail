package iconv

import (
	"bytes"
	"context"
	"io"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
	"golang.org/x/text/encoding/charmap"
)

// TestGolden runs the cases of iconv and compares the answers with iconv of
// the GNU C library.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Iconv)
}

// runIconv runs iconv with the standard input r.
func runIconv(r io.Reader, args ...string) (stdout, stderr string, status int) {
	var out, msg bytes.Buffer
	res := Iconv.Run(context.Background(), &applet.Invocation{
		Args: append([]string{"iconv"}, args...), Applet: "iconv", FS: vfs.NewMem(), Dir: "/",
		Stdin: r, Stdout: &out, Stderr: &msg, Host: applet.SystemHost(),
	})
	return out.String(), msg.String(), res.Status
}

// TestTables compares the sets of one byte with those of the package charmap.
func TestTables(t *testing.T) {
	// charmap gives a control character to a byte that a set of Windows
	// does not have, and none to the control characters of ISO 8859.
	sets := map[string]*charmap.Charmap{
		"ISO-8859-1": charmap.ISO8859_1, "ISO-8859-2": charmap.ISO8859_2, "ISO-8859-3": charmap.ISO8859_3,
		"ISO-8859-4": charmap.ISO8859_4, "ISO-8859-5": charmap.ISO8859_5, "ISO-8859-6": charmap.ISO8859_6,
		"ISO-8859-7": charmap.ISO8859_7, "ISO-8859-8": charmap.ISO8859_8, "ISO-8859-9": charmap.ISO8859_9,
		"ISO-8859-10": charmap.ISO8859_10, "ISO-8859-13": charmap.ISO8859_13, "ISO-8859-14": charmap.ISO8859_14,
		"ISO-8859-15": charmap.ISO8859_15, "ISO-8859-16": charmap.ISO8859_16,
		"CP437": charmap.CodePage437, "CP850": charmap.CodePage850, "CP852": charmap.CodePage852, "CP855": charmap.CodePage855,
		"CP858": charmap.CodePage858, "CP860": charmap.CodePage860, "CP862": charmap.CodePage862, "CP863": charmap.CodePage863,
		"CP865": charmap.CodePage865, "CP866": charmap.CodePage866, "IBM037": charmap.CodePage037, "IBM1047": charmap.CodePage1047,
		"IBM1140": charmap.CodePage1140, "KOI8-R": charmap.KOI8R, "MACINTOSH": charmap.Macintosh, "MAC-CYRILLIC": charmap.MacintoshCyrillic,
		"CP874": charmap.Windows874, "CP1250": charmap.Windows1250, "CP1251": charmap.Windows1251, "CP1252": charmap.Windows1252,
		"CP1253": charmap.Windows1253, "CP1254": charmap.Windows1254, "CP1256": charmap.Windows1256, "CP1257": charmap.Windows1257,
		"CP1258": charmap.Windows1258,
	}
	compared := 0
	for i := range tables {
		name, _, _ := strings.Cut(tables[i].names, " ")
		list := tables[i].runes()
		if n := utf8.RuneCountInString(tables[i].high); n > 256 || n < 96 {
			t.Errorf("%s has %d characters", name, n)
		}
		set := sets[name]
		if set == nil {
			continue
		}
		compared++
		for c, r := range list {
			want := set.DecodeByte(byte(c))
			if r != want && !(r == utf8.RuneError && want < 0xa0) && !(want == utf8.RuneError && r < 0xa0) {
				t.Errorf("%s: the byte %#x is %U, want %U", name, c, r, want)
			}
		}
	}
	if compared != len(sets) {
		t.Errorf("compared %d sets of %d", compared, len(sets))
	}
}

// TestNames makes sure that each name is there once, and that find finds it in
// both cases.
func TestNames(t *testing.T) {
	names := allNames()
	seen := make(map[string]bool)
	for _, name := range names {
		if seen[name] {
			t.Errorf("%s is there twice", name)
		}
		seen[name] = true
		if _, ok := find(strings.ToLower(name)); !ok {
			t.Errorf("find does not find %s", name)
		}
		if strings.Contains(missing, " "+name+" ") {
			t.Errorf("%s is there and missing", name)
		}
	}
	for _, name := range []string{"", " ", "UTF", "UTF-8 UTF8", "8"} {
		if _, ok := find(name); ok {
			t.Errorf("find finds %q", name)
		}
	}
	out, _, status := runIconv(strings.NewReader(""), "-l")
	if status != 0 || !slices.Equal(strings.Fields(out), strings.Fields(strings.Join(names, "// ")+"//")) {
		t.Errorf("-l gives %d and %q", status, out)
	}
}

// TestMissing asks for a set of East Asia. The message says that hail does not
// have it.
func TestMissing(t *testing.T) {
	out, msg, status := runIconv(strings.NewReader("x"), "-f", "euc-jp", "-t", "utf8")
	want := "iconv: conversion from `euc-jp' is not supported\niconv: hail has no tables for the character sets of East Asia\n"
	if out != "" || msg != want || status != 1 {
		t.Errorf("got %q, %q and %d", out, msg, status)
	}
}

// TestPieces gives each byte in a read of its own, and a text that is longer
// than the buffer, so that characters lie over the ends of the pieces.
func TestPieces(t *testing.T) {
	text := strings.Repeat("aé€😀", 20000)
	for _, set := range []string{"UTF-8", "UTF-16", "UTF-16BE", "UTF-32", "UTF-32LE"} {
		there, msg, status := runIconv(strings.NewReader(text), "-f", "utf8", "-t", set)
		if status != 0 {
			t.Fatalf("to %s: %s", set, msg)
		}
		for name, r := range map[string]io.Reader{
			"whole": strings.NewReader(there), "bytes": iotest.OneByteReader(strings.NewReader(there)),
			"end": iotest.DataErrReader(strings.NewReader(there)),
		} {
			if back, msg, status := runIconv(r, "-f", set, "-t", "utf8"); back != text || status != 0 {
				t.Errorf("%s, %s: got %d bytes, status %d and %q", set, name, len(back), status, msg)
			}
		}
	}
	// The position counts from the start of the input.
	_, msg, _ := runIconv(iotest.OneByteReader(strings.NewReader(text+"\xff")), "-f", "utf8", "-t", "utf8")
	if want := "iconv: illegal input sequence at position 200000\n"; msg != want {
		t.Errorf("got %q, want %q", msg, want)
	}
}

// TestMarks writes a letter with two marks to CP1258, which has a letter with
// one of them.
func TestMarks(t *testing.T) {
	out, msg, status := runIconv(strings.NewReader("ế"), "-f", "utf8", "-t", "cp1258")
	if out != "\xea\xec" || status != 0 {
		t.Errorf("got %q, %q and %d", out, msg, status)
	}
}

// FuzzConvert makes sure that a conversion ends and gives valid UTF-8.
func FuzzConvert(f *testing.F) {
	names := allNames()
	f.Add(0, []byte("a\xffb"))
	f.Add(1, []byte("\xff\xfea\x00\x00\xd8"))
	f.Fuzz(func(t *testing.T, i int, data []byte) {
		name := names[uint(i)%uint(len(names))]
		out, _, status := runIconv(bytes.NewReader(data), "-c", "-f", name, "-t", "utf8")
		if !utf8.ValidString(out) || status > 1 {
			t.Errorf("%s: %q gives %q and %d", name, data, out, status)
		}
	})
}
