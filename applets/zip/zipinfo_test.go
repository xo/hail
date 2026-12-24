package zip

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/vfs"
)

// listed runs cmd with args in a tree that holds files, and returns the
// status, the standard output and the standard error.
func listed(t *testing.T, cmd *applet.Command, files map[string][]byte, args ...string) (int, string, string) {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o777); err != nil {
		t.Fatal(err)
	}
	for name, b := range files {
		f, err := mem.OpenFile("w/"+name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(b); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	inv, out := newInv(mem, "/w", cmd.Name, args...)
	var errw bytes.Buffer
	inv.Stderr = &errw
	res := cmd.Run(context.Background(), inv)
	return res.Status, out.String(), errw.String()
}

// oneFile returns an archive that holds the file name.
func oneFile(t testing.TB, name, data string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	f, err := w.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(f, data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestZipinfoWildcard lists the archives of a wildcard. They come in the
// order of their names, where Info-ZIP takes the order of the folder.
func TestZipinfoWildcard(t *testing.T) {
	files := map[string][]byte{
		"b.zip": oneFile(t, "in-b", "b"), "a.zip": oneFile(t, "in-a", "a"), ".h.zip": oneFile(t, "hidden", "h"),
		"c.zip": []byte("no archive"), "d.txt": []byte("text"),
	}
	code, out, errw := listed(t, Zipinfo, files, "-1", "*.zip")
	if want := "in-a\n\nin-b\n\n"; out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	if want := "2 archives were successfully processed.\n1 file had no zipfile directory.\n"; !strings.HasSuffix(errw, want) || !strings.HasPrefix(errw, "[c.zip]\n") {
		t.Errorf("stderr = %q, want the end %q", errw, want)
	}
	if code != statusNoZip {
		t.Errorf("status = %d, want %d", code, statusNoZip)
	}
}

// TestFunzipTruncated checks that a stored member that is cut gives the
// bytes that are there, and an error.
func TestFunzipTruncated(t *testing.T) {
	head := "PK\x03\x04\x0a\x00\x00\x00\x00\x00\x00\x00\x00\x00abcd\xff\xff\xff\x7f\xff\xff\xff\x7f\x01\x00\x00\x00f"
	code, out, errw := listed(t, Funzip, map[string][]byte{"a.zip": []byte(head + "hi")}, "a.zip")
	if code != funzipData || out != "hi" || errw != "funzip error: invalid compressed data--crc error\n" {
		t.Errorf("funzip = %d, %q, %q", code, out, errw)
	}
}

// FuzzZipinfo lists random archives. A run must not panic, and its status
// must be one that zipinfo has.
func FuzzZipinfo(f *testing.F) {
	a := oneFile(f, "a", "a\n")
	f.Add(a, "-v")
	f.Add(append([]byte("#!/bin/sh\n"), a...), "-l")
	f.Add(a[4:], "-m")
	f.Add([]byte("PK\x05\x06"+strings.Repeat("\x00", 18)), "-z")
	f.Add([]byte("PK\x01\x02\x3f\x03\x2d\x00\x00\x00\x08\x00"+strings.Repeat("\xff", 8)+strings.Repeat("\xff", 8)+"\x01\x00\x10\x00\x00\x00\xff\xff"+strings.Repeat("\x00", 10)+
		"f\x01\x00\x0c\x00abcdefghijklPK\x05\x06\x00\x00\x00\x00\x01\x00\x01\x00\x3f\x00\x00\x00\x00\x00\x00\x00\x00\x00"), "-v")
	f.Fuzz(func(t *testing.T, b []byte, flag string) {
		if len(b) > 64<<10 || !strings.HasPrefix(flag, "-") {
			return
		}
		code, _, _ := listed(t, Zipinfo, map[string][]byte{"a.zip": b}, flag, "a.zip")
		switch code {
		case 0, statusWarn, statusError, statusFormat, statusNoZip, statusUsage, statusNoMatch, statusEOF:
		default:
			t.Errorf("status = %d", code)
		}
	})
}

// FuzzFunzip reads random archives and gzip files.
func FuzzFunzip(f *testing.F) {
	a := oneFile(f, "a", strings.Repeat("a\n", 100))
	f.Add(a)
	f.Add(a[:60])
	f.Add([]byte("\x1f\x8b\x08\x1c\x00\x00\x00\x00\x00\x03\x01\x00xname\x00note\x00\x03\x00\x00\x00\x00\x00\x00\x00\x00\x00"))
	f.Add([]byte("PK\x03\x04\x14\x00\x09\x00\x08\x00" + strings.Repeat("\x00", 20) + "0123456789abcdef"))
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 4096 {
			return
		}
		code, _, _ := listed(t, Funzip, map[string][]byte{"a": b}, "-pw", "a")
		if code < 0 || code > funzipData {
			t.Errorf("status = %d", code)
		}
	})
}
