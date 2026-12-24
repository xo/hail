package sevenzip

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/sevenzip/internal/sz"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of 7z and compares the answers with 7-Zip.
func TestGolden(t *testing.T) {
	applettest.Golden(t, SevenZip)
}

// old is the time of the files of a tree.
func old() time.Time {
	return time.Date(2000, 1, 2, 3, 4, 6, 0, time.UTC)
}

// treeFiles returns a tree of each kind of file that 7z stores.
func treeFiles() []applettest.File {
	program := "\x7fELF\x02\x01\x01" + strings.Repeat("\x00", 11) + "\x3e\x00" + strings.Repeat("\xe8\x10\x00\x00\x00code", 3000)
	return []applettest.File{
		{Path: "t", Dir: true},
		{Path: "t/d", Dir: true, Mode: "700"},
		{Path: "t/d/a", Data: "a\n", Mode: "600"},
		{Path: "t/x", Data: "#!/bin/sh\n", Mode: "755"},
		{Path: "t/prog", Data: program, Mode: "755"},
		{Path: "t/empty", Data: ""},
		{Path: "t/none", Dir: true},
		{Path: "t/big", Data: strings.Repeat("hail 7z ", 5000)},
		{Path: "t/ü", Data: "u\n"},
	}
}

// makeTree makes the tree of treeFiles under the folder dir of fsys, with
// the time old.
func makeTree(t testing.TB, fsys fs.FS, dir string) {
	t.Helper()
	files := treeFiles()
	if err := applettest.MakeTree(fsys, dir, files, 0o022); err != nil {
		t.Fatal(err)
	}
	for _, f := range slices.Backward(files) {
		if err := vfs.Chtimes(fsys, dir+"/"+f.Path, old(), old(), true); err != nil {
			t.Fatal(err)
		}
	}
}

// treeText returns the tree under the folder dir of fsys as text: the
// mode, the time, the size and the CRC of each file, and the target of
// each link. modes is false for a tree without the modes and the times.
func treeText(t testing.TB, fsys fs.FS, dir string, modes bool) string {
	t.Helper()
	var lines []string
	err := fs.WalkDir(fsys, dir, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := fs.Lstat(fsys, p)
		if err != nil {
			return err
		}
		line := strings.TrimPrefix(p, dir)
		if modes && fi.Mode()&fs.ModeSymlink == 0 {
			line += fmt.Sprintf(" %v %d", fi.Mode().Perm(), fi.ModTime().Unix())
		}
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			target, err := fs.ReadLink(fsys, p)
			if err != nil {
				return err
			}
			line += " -> " + target
		case fi.IsDir():
			line += "/"
		default:
			b, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			line += fmt.Sprintf(" %d %08x", len(b), crc32.ChecksumIEEE(b))
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// run7z runs 7z in the folder dir of fsys with the standard input stdin, and
// fails the test when its status is not want. It returns the output and
// the errors.
func run7z(t testing.TB, fsys vfs.Namespace, dir, stdin string, want int, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args:   append([]string{"7z"}, args...),
		Stdin:  strings.NewReader(stdin),
		Stdout: &out,
		Stderr: &out,
		FS:     fsys,
		Dir:    dir,
		Env:    applet.Environ([]string{"TZ=UTC0"}),
		Umask:  0o022,
		Host:   applet.SystemHost(),
		Applet: "7z",
	}
	if res := SevenZip.Run(context.Background(), inv); res.Status != want {
		t.Fatalf("7z %q: status %d, want %d\n%s", args, res.Status, want, out.String())
	}
	return out.String()
}

// newMem returns a file system in memory with the folder w, which holds
// the tree of treeFiles.
func newMem(t testing.TB) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	makeTree(t, mem, "w")
	return mem
}

// writeFile writes the file p of fsys.
func writeFile(t testing.TB, fsys fs.FS, p string, data []byte) {
	t.Helper()
	f, err := vfs.OpenFile(fsys, p, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// methods returns the flags of each way to pack that a round trip checks,
// by the name of the archive.
func methods() [][]string {
	return [][]string{
		{"a.7z"},
		{"a.7z", "-mx=1"},
		{"a.7z", "-mx=9", "-ms=off"},
		{"a.7z", "-mx=0"},
		{"a.7z", "-m0=lzma:d=64k:lc=0:lp=2:pb=1"},
		{"a.7z", "-m0=deflate"},
		{"a.7z", "-m0=delta:4", "-m1=lzma"},
		{"a.7z", "-m0=bcj", "-m1=lzma2"},
		{"a.7z", "-mf=arm64", "-mhc=off"},
		{"a.7z", "-psecret"},
		{"a.7z", "-psecret", "-mhe"},
		{"a.7z", "-ms=2f", "-mmt=off"},
		{"a.7z", "-ms=e", "-mqs"},
		{"a.zip"},
		{"a.zip", "-psecret"},
		{"a.zip", "-mx=0"},
		{"a.tar"},
	}
}

// TestRoundTrip packs a tree and extracts it, in memory. The files, their
// modes and their times come back.
func TestRoundTrip(t *testing.T) {
	for _, m := range methods() {
		t.Run(strings.Join(m, " "), func(t *testing.T) {
			mem := newMem(t)
			run7z(t, mem, "/w", "", 0, append([]string{"a", m[0], "t"}, m[1:]...)...)
			run7z(t, mem, "/w", "", 0, "t", m[0], "-psecret")
			run7z(t, mem, "/w", "", 0, "x", m[0], "-psecret", "-oout")
			if got, want := treeText(t, mem, "w/out/t", true), treeText(t, mem, "w/t", true); got != want {
				t.Errorf("tree:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// TestReference packs a tree with 7z and extracts it with 7-Zip, and then
// the other way.
func TestReference(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the modes of Unix do not pass through Windows")
	}
	applettest.Reference(t, nil, "7z", "i")
	for _, m := range methods() {
		t.Run(strings.Join(m, " "), func(t *testing.T) {
			dir := t.TempDir()
			fsys, base, err := vfs.OS().Resolve(dir)
			if err != nil {
				t.Fatal(err)
			}
			makeTree(t, fsys, base)
			want := treeText(t, fsys, base+"/t", true)
			archive := filepath.Join(dir, m[0])
			run7z(t, vfs.OS(), dir, "", 0, append([]string{"a", archive, "t"}, m[1:]...)...)
			if out, _, status := applettest.Reference(t, nil, "7z", "x", archive, "-psecret", "-o"+dir+"/theirs"); status != 0 {
				t.Fatalf("7-Zip: status %d: %s", status, out)
			}
			if got := treeText(t, fsys, base+"/theirs/t", true); got != want {
				t.Errorf("tree of 7-Zip:\n%s\nwant:\n%s", got, want)
			}
			other := filepath.Join(dir, "r"+m[0])
			if out, _, status := applettest.Reference(t, nil, append([]string{"7z", "a", other, dir + "/t"}, m[1:]...)...); status != 0 {
				t.Fatalf("7-Zip: status %d: %s", status, out)
			}
			run7z(t, vfs.OS(), dir, "", 0, "x", other, "-psecret", "-oours")
			if got := treeText(t, fsys, base+"/ours/t", true); got != want {
				t.Errorf("tree of 7z:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// TestStream packs one file with gzip and xz, and reads it back from a file
// and from the standard input.
func TestStream(t *testing.T) {
	mem := newMem(t)
	want, err := fs.ReadFile(mem, "w/t/big")
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"gz", "xz"} {
		run7z(t, mem, "/w", "", 0, "a", "b."+typ, "t/big")
		if out := run7z(t, mem, "/w", "", 0, "x", "-so", "b."+typ); out != string(want) {
			t.Errorf("%s: %d bytes, want %d", typ, len(out), len(want))
		}
		packed, err := fs.ReadFile(mem, "w/b."+typ)
		if err != nil {
			t.Fatal(err)
		}
		// Two streams, one after the other, are one file.
		if out := run7z(t, mem, "/w", string(packed)+string(packed), 0, "x", "-si", "-so", "-t"+typ); out != string(want)+string(want) {
			t.Errorf("%s: two streams give %d bytes, want %d", typ, len(out), 2*len(want))
		}
	}
}

// TestLarge packs a file that is larger than a block of LZMA2 and than the
// buffer of a zip.
func TestLarge(t *testing.T) {
	if testing.Short() {
		t.Skip("packs 20 MiB")
	}
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	line := strings.Repeat("a line that repeats ", 50)
	var b strings.Builder
	for i := 0; b.Len() < 20<<20; i++ {
		fmt.Fprintf(&b, "%d %s\n", i, line)
	}
	writeFile(t, mem, "w/f", []byte(b.String()))
	for _, m := range [][]string{{"a.7z", "-mmt=3"}, {"a.7z", "-mmt=1", "-m0=lzma2:d=1m"}, {"a.zip"}, {"a.zip", "-psecret"}, {"a.zip", "-mx0", "-psecret"}} {
		run7z(t, mem, "/w", "", 0, append([]string{"a", m[0], "f"}, m[1:]...)...)
		if out := run7z(t, mem, "/w", "", 0, "t", m[0], "-psecret"); !strings.Contains(out, fmt.Sprintf("Size:       %d\n", b.Len())) {
			t.Errorf("%q: %s", m, out)
		}
		if err := mem.Remove("w/" + m[0]); err != nil {
			t.Fatal(err)
		}
	}
}

// TestUpdate changes archives, and keeps the members that a command does
// not name.
func TestUpdate(t *testing.T) {
	for _, typ := range []string{"7z", "zip", "tar"} {
		t.Run(typ, func(t *testing.T) {
			mem := newMem(t)
			a := "a." + typ
			names := func() string {
				var list []string
				for line := range strings.Lines(run7z(t, mem, "/w", "", 0, "l", "-ba", a)) {
					list = append(list, strings.TrimSpace(line[53:]))
				}
				slices.Sort(list)
				return strings.Join(list, " ")
			}
			run7z(t, mem, "/w", "", 0, "a", a, "t")
			run7z(t, mem, "/w", "", 0, "d", a, "t/big", "t/ü", "t/none")
			run7z(t, mem, "/w", "", 0, "rn", a, "t/d", "t/D", "t/x", "y")
			if got, want := names(), "t t/D t/D/a t/empty t/prog y"; got != want {
				t.Errorf("names: %q, want %q", got, want)
			}
			writeFile(t, mem, "w/t/prog", []byte("new"))
			writeFile(t, mem, "w/t/empty", []byte("not newer"))
			if err := vfs.Chtimes(mem, "w/t/empty", old(), old(), true); err != nil {
				t.Fatal(err)
			}
			run7z(t, mem, "/w", "", 0, "u", a, "t/prog", "t/empty")
			if out := run7z(t, mem, "/w", "", 0, "x", "-so", a, "t/prog", "t/empty", "t/D/a", "y"); !strings.Contains(out, "new") || strings.Contains(out, "not newer") || !strings.Contains(out, "a\n") {
				t.Errorf("data: %q", out)
			}
			run7z(t, mem, "/w", "", 0, "t", a)
		})
	}
}

// TestPassword reads the password at the prompt, and keeps the header of an
// archive encrypted.
func TestPassword(t *testing.T) {
	mem := newMem(t)
	if out := run7z(t, mem, "/w", "secret\n", 0, "a", "-p", "-mhe", "a.7z", "t/x"); !strings.Contains(out, "Enter password:") || strings.Contains(out, "secret") {
		t.Errorf("prompt: %q", out)
	}
	run7z(t, mem, "/w", "secret\n", 0, "a", "a.7z", "t/big")
	b, err := fs.ReadFile(mem, "w/a.7z")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sz.Open(bytes.NewReader(b), int64(len(b)), func() (string, error) { return "other", nil }); err == nil {
		t.Error("the header is not encrypted")
	}
	run7z(t, mem, "/w", "", statusFatal, "t", "a.7z", "-pother")
	run7z(t, mem, "/w", "", 0, "t", "a.7z", "-psecret")
	run7z(t, mem, "/w", "", statusFatal, "a", "a.tar", "t/x", "-psecret")
	if _, err := fs.Stat(mem, "w/a.tar"); err == nil {
		t.Error("a tar cannot be encrypted, and is there")
	}
}

// TestEmptyPassword checks that an empty answer to the question for the
// password still encrypts, as for 7-Zip, and does not write plain data
// without a word.
func TestEmptyPassword(t *testing.T) {
	for _, name := range []string{"a.7z", "a.zip"} {
		mem := newMem(t)
		run7z(t, mem, "/w", "\n", 0, "a", "-p", name, "t/x")
		if out := run7z(t, mem, "/w", "", 0, "l", "-slt", name); !strings.Contains(out, "Encrypted = +") {
			t.Errorf("%s is not encrypted: %q", name, out)
		}
		run7z(t, mem, "/w", "\n", 0, "t", name)
		run7z(t, mem, "/w", "", statusFatal, "t", name, "-pother")
	}
}

// entry is a member of a hostile archive.
type entry struct {
	name, data string
	mode       uint32
	// hard is the target of a hard link.
	hard string
}

// evil returns archives whose names reach outside the folder, and whose
// links point outside it before members under the links.
func evil(t *testing.T) map[string][]byte {
	t.Helper()
	const file, link = 0o100644, 0o120777
	entries := []entry{
		{name: "../up", data: "x", mode: file},
		{name: "/abs", data: "x", mode: file},
		{name: "a/../../../up2", data: "x", mode: file},
		{name: "lnk", data: "/w", mode: link},
		{name: "lnk/pwned", data: "x", mode: file},
		{name: "dot", data: "..", mode: link},
		{name: "dot/pwned2", data: "x", mode: file},
		{name: "deep", data: "a/../..", mode: link},
		{name: "deep/pwned3", data: "x", mode: file},
		{name: "same", data: "/w/pwned4", mode: link},
		{name: "same", data: "x", mode: file},
		{name: "suid", data: "x", mode: 0o104755},
		{name: "good", data: "suid", mode: link},
	}
	out := map[string][]byte{}
	var f memFile
	zw, err := sz.NewWriter(&f)
	if err != nil {
		t.Fatal(err)
	}
	var tb, zb bytes.Buffer
	tw, pw := tar.NewWriter(&tb), zip.NewWriter(&zb)
	check := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range entries {
		fw, err := zw.NewFolder([]sz.Method{{ID: sz.MethodCopy}})
		check(err)
		_, err = fw.Write([]byte(e.data))
		check(err)
		check(fw.Close([]sz.File{{
			Name: e.name, Size: uint64(len(e.data)), CRC: crc32.ChecksumIEEE([]byte(e.data)), HasCRC: true,
			Attr: e.mode<<16 | sz.AttrUnix, HasAttr: true,
		}}))
		h := &zip.FileHeader{Name: e.name, CreatorVersion: zipVersion, ExternalAttrs: e.mode << 16}
		w, err := pw.CreateHeader(h)
		check(err)
		_, err = w.Write([]byte(e.data))
		check(err)
	}
	for _, e := range append(entries, entry{name: "h1", hard: "/secret"}, entry{name: "h2", hard: "../../secret"}, entry{name: "h3", hard: "lnk/secret"}, entry{name: "h4", hard: "lnk"}) {
		h := &tar.Header{Name: e.name, Mode: int64(e.mode & 0o7777), Typeflag: tar.TypeReg, Size: int64(len(e.data))}
		switch {
		case e.hard != "":
			h.Typeflag, h.Linkname = tar.TypeLink, e.hard
		case e.mode == link:
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, e.data, 0
		}
		check(tw.WriteHeader(h))
		if h.Size > 0 {
			_, err := tw.Write([]byte(e.data))
			check(err)
		}
	}
	check(zw.Close(nil))
	check(tw.Close())
	check(pw.Close())
	out["7z"], out["tar"], out["zip"] = f.b, tb.Bytes(), zb.Bytes()
	return out
}

// memFile is a file in memory that a writer of .7z can use.
type memFile struct {
	b   []byte
	pos int
}

func (f *memFile) Write(p []byte) (int, error) {
	if n := f.pos + len(p); n > len(f.b) {
		f.b = append(f.b, make([]byte, n-len(f.b))...)
	}
	f.pos += copy(f.b[f.pos:], p)
	return len(p), nil
}

func (f *memFile) Seek(off int64, _ int) (int64, error) {
	f.pos = int(off)
	return off, nil
}

// TestSafe extracts hostile archives, twice and in each mode. Nothing is
// written outside the folder, and no link leaves it (D56).
func TestSafe(t *testing.T) {
	for typ, data := range evil(t) {
		for _, args := range [][]string{{"x", "-y"}, {"x", "-aou"}, {"x", "-aot"}, {"e", "-y"}, {"e", "-aou"}, {"x", "-y", "-spe"}} {
			t.Run(typ+" "+strings.Join(args, " "), func(t *testing.T) {
				mem := vfs.NewMem()
				for _, d := range []string{"w", "w/x", "w/x/out"} {
					if err := mem.Mkdir(d, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				writeFile(t, mem, "secret", []byte("secret"))
				writeFile(t, mem, "w/x/a."+typ, data)
				for range 2 {
					run7z(t, mem, "/w/x", "", statusFatal, append([]string{args[0], "a." + typ, "-oout"}, args[1:]...)...)
				}
				err := fs.WalkDir(mem, ".", func(p string, _ fs.DirEntry, err error) error {
					if err != nil {
						return err
					}
					fi, err := fs.Lstat(mem, p)
					if err != nil {
						return err
					}
					if fi.Mode()&(fs.ModeSetuid|fs.ModeSetgid) != 0 {
						t.Errorf("%s has the mode %v", p, fi.Mode())
					}
					if fi.Mode()&fs.ModeSymlink != 0 {
						target, err := fs.ReadLink(mem, p)
						if err != nil {
							return err
						}
						if strings.HasPrefix(target, "/") && !strings.HasPrefix(target, "/w/x/out/") || slices.Contains(strings.Split(target, "/"), "..") {
							t.Errorf("%s -> %s", p, target)
						}
					}
					if strings.HasPrefix(p, "w/x/out") || slices.Contains([]string{".", "w", "w/x", "secret", "w/x/a." + typ}, p) {
						return nil
					}
					t.Errorf("%s was written", p)
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				if b, err := fs.ReadFile(mem, "secret"); err != nil || string(b) != "secret" {
					t.Errorf("secret: %q, %v", b, err)
				}
				for _, want := range []string{"/up ", "/abs "} {
					if got := treeText(t, mem, "w/x/out", true); !strings.Contains(got, want) {
						t.Errorf("no %q in\n%s", want, got)
					}
				}
			})
		}
	}
}

// TestDiskParts checks the names on the disk.
func TestDiskParts(t *testing.T) {
	for name, want := range map[string]string{
		"a/b": "a/b", "/a": "a", "../a": "a", "a/../../b": "a/b", "a//./b/": "a/b", "..": "", "": "", "...": "...",
	} {
		if runtime.GOOS == "windows" && name == "..." {
			continue
		}
		if got := strings.Join(diskParts(name), "/"); got != want {
			t.Errorf("diskParts(%q) = %q, want %q", name, got, want)
		}
	}
}

// TestCancel ends 7z when its context ends.
func TestCancel(t *testing.T) {
	mem := newMem(t)
	run7z(t, mem, "/w", "", 0, "a", "a.7z", "t")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, args := range [][]string{{"7z", "x", "a.7z", "-oout"}, {"7z", "a", "b.7z", "t"}, {"7z", "h", "t"}, {"7z", "l", "a.7z"}} {
		inv := &applet.Invocation{
			Args: args, Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard,
			FS: mem, Dir: "/w", Env: applet.Environ(nil), Host: applet.SystemHost(), Applet: "7z",
		}
		if res := SevenZip.Run(ctx, inv); res.Status == 0 {
			t.Errorf("%q: status 0 after a cancel", args)
		}
	}
	if _, err := fs.Stat(mem, "w/b.7z"); err == nil {
		t.Error("b.7z is there after a cancel")
	}
}

// TestHelp checks the help, the version and the list of formats.
func TestHelp(t *testing.T) {
	mem := newMem(t)
	for _, args := range [][]string{nil, {"-h"}, {"--help"}} {
		if out := run7z(t, mem, "/w", "", 0, args...); !strings.Contains(out, "Usage:") {
			t.Errorf("7z %q: %q", args, out)
		}
	}
	if out := run7z(t, mem, "/w", "", 0, "--version"); !strings.Contains(out, "It follows 7-Zip 26.06.") {
		t.Errorf("7z --version: %q", out)
	}
	if out := run7z(t, mem, "/w", "", 0, "i"); !strings.Contains(out, "   C  7z ") || !strings.Contains(out, "LZMA2") || !strings.Contains(out, "BLAKE2sp") {
		t.Errorf("7z i: %q", out)
	}
	for _, args := range [][]string{{"x", "-spf", "a.7z"}, {"a", "-v1m", "a.7z", "t"}} {
		if out := run7z(t, mem, "/w", "", statusUsage, args...); !strings.Contains(out, "hail") {
			t.Errorf("7z %q: %q", args, out)
		}
	}
}

// TestChecksums checks BLAKE2sp and XXH64, which hail calculates itself,
// with data that takes more than one block of each. The digests are those
// of 7-Zip 26.06.
func TestChecksums(t *testing.T) {
	data := bytes.Repeat([]byte("hail"), 500)
	for _, c := range checksums() {
		want := digests[c.name]
		if want == "" {
			continue
		}
		for _, step := range []int{1, 63, 64, 1000, len(data)} {
			h := c.make()
			for p := range slices.Chunk(data, step) {
				h.Write(p)
			}
			if got := hex.EncodeToString(h.Sum(nil)); got != want {
				t.Errorf("%s in steps of %d: %s, want %s", c.name, step, got, want)
			}
		}
	}
}

// digests holds the digests of TestChecksums.
var digests = map[string]string{
	"BLAKE2sp": "81f193d5a37a2367f95719e2061aa84c6bc4b076bdda17ec19515b2d434a98d8",
	"XXH64":    "d6a427837352e10b",
}

// FuzzRead lists and tests data as each type of archive. No data makes 7z
// panic or takes much memory.
func FuzzRead(f *testing.F) {
	mem := newMem(f)
	for _, a := range []string{"a.7z", "a.zip", "a.tar", "a.gz", "a.xz"} {
		src := []string{"a", a, "t"}
		if a == "a.gz" || a == "a.xz" {
			src[2] = "t/big"
		}
		run7z(f, mem, "/w", "", 0, src...)
		b, err := fs.ReadFile(mem, "w/"+a)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b, a)
	}
	run7z(f, mem, "/w", "", 0, "a", "e.zip", "t", "-psecret")
	b, err := fs.ReadFile(mem, "w/e.zip")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(b, "a.zip")
	f.Fuzz(func(t *testing.T, b []byte, name string) {
		if !slices.Contains([]string{"a.7z", "a.zip", "a.tar", "a.gz", "a.xz", "a.bz2"}, name) || len(b) > 1<<16 {
			return
		}
		mem := vfs.NewMem()
		writeFile(t, mem, name, b)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		start := time.Now()
		for _, args := range [][]string{{"7z", "l", "-slt", name, "-psecret"}, {"7z", "t", name, "-psecret"}} {
			SevenZip.Run(ctx, &applet.Invocation{
				Args: args, Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard,
				FS: mem, Dir: "/", Env: applet.Environ(nil), Host: applet.SystemHost(), Applet: "7z",
			})
		}
		if d := time.Since(start); d > 20*time.Second {
			t.Errorf("%d bytes take %v", len(b), d)
		}
	})
}

// packEntries returns a .7z and a tar that hold entries. An entry with the
// mode of a folder is a folder. The tar keeps the order of entries. The .7z
// has the members without data first, as 7-Zip writes them.
func packEntries(t *testing.T, entries []entry) map[string][]byte {
	t.Helper()
	check := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	const kind, folder, link = 0o170000, 0o040000, 0o120000
	var f memFile
	zw, err := sz.NewWriter(&f)
	check(err)
	var tb bytes.Buffer
	tw := tar.NewWriter(&tb)
	var empty []sz.File
	for _, e := range entries {
		member := sz.File{Name: e.name, Attr: e.mode<<16 | sz.AttrUnix, HasAttr: true, MTime: sz.FileTimeOf(old())}
		h := &tar.Header{Name: e.name, Mode: int64(e.mode & 0o7777), Typeflag: tar.TypeReg, Size: int64(len(e.data)), ModTime: old()}
		switch e.mode & kind {
		case folder:
			member.Dir, member.Attr = true, member.Attr|sz.AttrDirectory
			h.Typeflag, h.Name = tar.TypeDir, e.name+"/"
		case link:
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, e.data, 0
		}
		if len(e.data) > 0 {
			member.Size, member.CRC, member.HasCRC = uint64(len(e.data)), crc32.ChecksumIEEE([]byte(e.data)), true
			fw, err := zw.NewFolder([]sz.Method{{ID: sz.MethodCopy}})
			check(err)
			_, err = fw.Write([]byte(e.data))
			check(err)
			check(fw.Close([]sz.File{member}))
		} else {
			empty = append(empty, member)
		}
		check(tw.WriteHeader(h))
		if h.Size > 0 {
			_, err := tw.Write([]byte(e.data))
			check(err)
		}
	}
	check(zw.Close(empty))
	check(tw.Close())
	return map[string][]byte{"7z": f.b, "tar": tb.Bytes()}
}

// TestLateAttributes checks that the mode and the time of a folder, which
// 7z sets at the end, reach only a folder that the run made. They never
// reach the target of a link, from the disk or from the archive, or the
// file that took the place of the folder.
func TestLateAttributes(t *testing.T) {
	const file, folder, link = 0o100640, 0o040700, 0o120777
	x, inside := entry{name: "x", mode: folder}, entry{name: "in", data: "in", mode: file}
	tests := []struct {
		name    string
		entries []entry
		// disk is the target of a link x that is on the disk, or "".
		disk string
		// real makes a folder x on the disk.
		real bool
	}{
		{name: "link then folder", entries: []entry{inside, {name: "x", data: "../secret", mode: link}, x}},
		{name: "folder then link", entries: []entry{inside, x, {name: "x", data: "../secret", mode: link}}},
		{name: "safe link then folder", entries: []entry{inside, {name: "x", data: "in", mode: link}, x}},
		{name: "folder then safe link", entries: []entry{inside, x, {name: "x", data: "in", mode: link}}},
		{name: "folder, safe link, folder", entries: []entry{inside, x, {name: "x", data: "in", mode: link}, x}},
		{name: "folder then file", entries: []entry{inside, x, {name: "x", data: "x", mode: file}}},
		{name: "folder then empty file", entries: []entry{inside, x, {name: "x", mode: file}}},
		{name: "disk link to a file", entries: []entry{inside, x}, disk: "../secret"},
		{name: "disk link to a folder", entries: []entry{inside, x}, disk: "../private"},
		{name: "disk link and a file below", entries: []entry{inside, x, {name: "x/f", data: "f", mode: file}}, disk: "../private"},
		{name: "disk link that dangles", entries: []entry{inside, x}, disk: "../none"},
		{name: "disk link then link", entries: []entry{inside, x, {name: "x", data: "in", mode: link}}, disk: "../private"},
		{name: "disk folder", entries: []entry{inside, x}, real: true},
	}
	for _, tt := range tests {
		for typ, data := range packEntries(t, tt.entries) {
			for _, flag := range []string{"-y", "-aos", "-aou", "-aot"} {
				t.Run(tt.name+" "+typ+" "+flag, func(t *testing.T) {
					mem := vfs.NewMem()
					for _, d := range []string{"w", "w/private", "w/out"} {
						if err := mem.Mkdir(d, 0o755); err != nil {
							t.Fatal(err)
						}
					}
					writeFile(t, mem, "w/secret", []byte("secret"))
					writeFile(t, mem, "w/a."+typ, data)
					if tt.disk != "" {
						if err := mem.Symlink(tt.disk, "w/out/x"); err != nil {
							t.Fatal(err)
						}
					}
					if tt.real {
						if err := mem.Mkdir("w/out/x", 0o755); err != nil {
							t.Fatal(err)
						}
					}
					keep := []string{"w/secret", "w/private"}
					if tt.disk != "" || tt.real {
						keep = append(keep, "w/out/x")
					}
					stamp := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
					for _, p := range keep {
						if err := vfs.Chtimes(mem, p, stamp, stamp, false); err != nil {
							t.Fatal(err)
						}
					}
					state := func(p string) string {
						fi, err := fs.Lstat(mem, p)
						if err != nil {
							t.Fatal(err)
						}
						return fmt.Sprint(fi.Mode(), fi.ModTime().UTC())
					}
					before := map[string]string{}
					for _, p := range keep {
						before[p] = state(p)
					}
					var out bytes.Buffer
					SevenZip.Run(context.Background(), &applet.Invocation{
						Args: []string{"7z", "x", "a." + typ, "-oout", flag}, Stdin: strings.NewReader(""), Stdout: &out, Stderr: &out,
						FS: mem, Dir: "/w", Env: applet.Environ(nil), Umask: 0o022, Host: applet.SystemHost(), Applet: "7z",
					})
					for p, want := range before {
						if p == "w/private" && len(tt.entries) == 3 || p == "w/out/x" && strings.HasSuffix(tt.name, "then link") {
							// A file that the run made below it changes its
							// time, and -y replaces the link.
							fi, err := fs.Lstat(mem, p)
							if err != nil || p == "w/private" && fi.Mode().Perm() != 0o755 || fi.ModTime().Equal(old()) && fi.IsDir() {
								t.Errorf("%s: %v, %v\n%s", p, fi, err, out.String())
							}
							continue
						}
						if got := state(p); got != want {
							t.Errorf("%s: %s, want %s\n%s", p, got, want, out.String())
						}
					}
					if fi, err := fs.Lstat(mem, "w/out/in"); err != nil || fi.Mode().Perm() != 0o640 {
						t.Errorf("in: %v, %v\n%s", fi, err, out.String())
					}
					// No file has the mode of the folder.
					err := fs.WalkDir(mem, "w", func(p string, _ fs.DirEntry, err error) error {
						if err != nil {
							return err
						}
						fi, err := fs.Lstat(mem, p)
						if err == nil && fi.Mode().IsRegular() && fi.Mode()&0o100 != 0 {
							t.Errorf("%s has the mode of the folder: %v\n%s", p, fi.Mode(), out.String())
						}
						return err
					})
					if err != nil {
						t.Fatal(err)
					}
				})
			}
		}
	}
}

// TestLinkPlace checks that a delayed link replaces only the file that 7z
// put in its place.
func TestLinkPlace(t *testing.T) {
	mem := vfs.NewMem()
	z := &sevenZip{
		inv: &applet.Invocation{FS: mem, Dir: "/", Env: applet.Environ(nil), Host: applet.SystemHost()},
		out: bufio.NewWriter(io.Discard), msg: bufio.NewWriter(io.Discard),
	}
	for _, p := range []string{"mine", "other", "gone"} {
		writeFile(t, mem, p, nil)
	}
	place := func(p string) [2]uint64 {
		id, ok := z.fileID(p, 0)
		if !ok {
			t.Fatalf("no id of %s", p)
		}
		return id
	}
	mine, gone := place("mine"), place("gone")
	if err := mem.Remove("gone"); err != nil {
		t.Fatal(err)
	}
	z.links = []link{
		{path: "mine", target: "t", id: mine, hasID: true},
		{path: "other", target: "t", id: mine, hasID: true},
		{path: "gone", target: "t", id: gone, hasID: true},
	}
	if bad := z.makeLinks(); bad != 2 {
		t.Errorf("%d errors, want 2", bad)
	}
	if target, err := fs.ReadLink(mem, "mine"); err != nil || target != "t" {
		t.Errorf("mine -> %q, %v", target, err)
	}
	if fi, err := fs.Lstat(mem, "other"); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("other: %v, %v", fi, err)
	}
	if _, err := fs.Lstat(mem, "gone"); err == nil {
		t.Error("gone is there")
	}
}
