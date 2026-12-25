package zip

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"hash/crc32"
	"io/fs"
	"path"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/proc"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of unzip and zip and compares the answers
// with Info-ZIP.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Unzip)
	applettest.Golden(t, Zipinfo)
	applettest.Golden(t, Funzip)
	applettest.Golden(t, Zip)
}

// old is the time of the files of a tree.
func old() time.Time {
	return time.Date(2000, 1, 2, 3, 4, 6, 0, time.UTC)
}

// treeFiles holds a tree of each kind of file that zip stores.
var treeFiles = []applettest.File{
	{Path: "t", Dir: true},
	{Path: "t/d", Dir: true, Mode: "700"},
	{Path: "t/d/a", Data: "a\n", Mode: "600"},
	{Path: "t/x", Data: "#!/bin/sh\n", Mode: "755"},
	{Path: "t/empty", Data: ""},
	{Path: "t/big", Data: strings.Repeat("hail zip ", 5000)},
	{Path: "t/l", Link: "d/a"},
}

// makeTree makes the tree of treeFiles under the folder dir of fsys, with
// the time old.
func makeTree(t *testing.T, fsys fs.FS, dir string) {
	t.Helper()
	if err := applettest.MakeTree(fsys, dir, treeFiles, 0o022); err != nil {
		t.Fatal(err)
	}
	for i := len(treeFiles) - 1; i >= 0; i-- {
		f := treeFiles[i]
		if f.Link != "" {
			continue
		}
		if err := vfs.Chtimes(fsys, path.Join(dir, f.Path), old(), old(), true); err != nil {
			t.Fatal(err)
		}
	}
}

// treeText returns the tree under the folder dir of fsys as text: the
// mode, the time, the size and the CRC of each file, and the target of
// each link.
func treeText(t *testing.T, fsys fs.FS, dir string) string {
	t.Helper()
	var lines []string
	err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := fs.Lstat(fsys, p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, dir)
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			target, err := fs.ReadLink(fsys, p)
			if err != nil {
				return err
			}
			lines = append(lines, fmt.Sprintf("%s -> %s", rel, target))
		case fi.IsDir():
			lines = append(lines, fmt.Sprintf("%s/ %v %v", rel, fi.Mode().Perm(), fi.ModTime().Unix()))
		default:
			b, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			lines = append(lines, fmt.Sprintf("%s %v %v %d %08x", rel, fi.Mode().Perm(), fi.ModTime().Unix(), len(b), crc32.ChecksumIEEE(b)))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// newInv returns an invocation of the applet name on fsys in the folder
// dir, with TZ=UTC0, and the buffer of its output and its errors.
func newInv(fsys vfs.Namespace, dir, name string, args ...string) (*applet.Invocation, *bytes.Buffer) {
	var out bytes.Buffer
	inv := &applet.Invocation{
		Args:   append([]string{name}, args...),
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &out,
		FS:     fsys,
		Dir:    dir,
		Env:    applet.Environ([]string{"TZ=UTC0", "PATH=/usr/bin:/bin"}),
		Umask:  0o022,
		Host:   applet.SystemHost(),
		Applet: name,
	}
	return inv, &out
}

// run runs the applet cmd in the folder dir of fsys, and fails the test
// when its status is not want. It returns the output and the errors.
func run(t *testing.T, fsys vfs.Namespace, dir string, cmd *applet.Command, want int, args ...string) string {
	t.Helper()
	inv, out := newInv(fsys, dir, cmd.Name, args...)
	if res := cmd.Run(context.Background(), inv); res.Status != want {
		t.Fatalf("%s %q: status %d, want %d\n%s", cmd.Name, args, res.Status, want, out)
	}
	return out.String()
}

// newMem returns a file system in memory with the folder w, which holds
// the tree of treeFiles.
func newMem(t *testing.T) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	if err := mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	makeTree(t, mem, "w")
	return mem
}

// TestRoundTrip zips a tree and unzips it with the applets, in memory.
// The files, their modes, their times and the link come back. The limit
// of 1000 bytes reads big twice.
func TestRoundTrip(t *testing.T) {
	for _, limit := range []int{8 << 20, 1000} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			saved := bufferLimit
			bufferLimit = limit
			defer func() { bufferLimit = saved }()
			mem := newMem(t)
			out := run(t, mem, "/w", Zip, 0, "-ry", "a.zip", "t")
			if !strings.Contains(out, "  adding: t/big (deflated 100%)\n") {
				t.Errorf("zip: %q", out)
			}
			run(t, mem, "/w", Unzip, 0, "-q", "a.zip", "-d", "out")
			if got, want := treeText(t, mem, "w/out/t"), treeText(t, mem, "w/t"); got != want {
				t.Errorf("tree:\n%s\nwant:\n%s", got, want)
			}
			if out := run(t, mem, "/w", Unzip, 0, "-t", "a.zip"); !strings.Contains(out, "No errors detected") {
				t.Errorf("-t: %s", out)
			}
		})
	}
}

// TestUpdate deletes, replaces and adds members of an archive, and keeps
// the others as they were.
func TestUpdate(t *testing.T) {
	mem := newMem(t)
	run(t, mem, "/w", Zip, 0, "-qr", "a.zip", "t")
	run(t, mem, "/w", Zip, 0, "-q", "-d", "a.zip", "t/big", "t/x")
	later := old().Add(time.Hour)
	if err := vfs.Chtimes(mem, "w/t/d/a", later, later, true); err != nil {
		t.Fatal(err)
	}
	if out := run(t, mem, "/w", Zip, 0, "-u", "a.zip", "t/d/a", "t/empty"); out != "updating: t/d/a (stored 0%)\n" {
		t.Errorf("-u: %q", out)
	}
	run(t, mem, "/w", Zip, statusNothing, "-u", "a.zip", "t/d/a")
	run(t, mem, "/w", Zip, 0, "-q", "a.zip", "t/x")
	want := "t/\nt/d/\nt/d/a\nt/empty\nt/l\nt/x\n"
	if out := run(t, mem, "/w", Unzip, 0, "-Z1", "a.zip"); out != want {
		t.Errorf("-Z1: %q, want %q", out, want)
	}
	run(t, mem, "/w", Unzip, 0, "-q", "a.zip", "-d", "out")
	if b, err := fs.ReadFile(mem, "w/out/t/l"); err != nil || string(b) != "a\n" {
		t.Errorf("t/l: %q, %v", b, err)
	}
	fi, err := fs.Stat(mem, "w/out/t/d/a")
	if err != nil || !fi.ModTime().Equal(later) {
		t.Errorf("t/d/a: %v, %v", fi, err)
	}
}

// TestMove removes the files and the folders that zip -m stored.
func TestMove(t *testing.T) {
	mem := newMem(t)
	run(t, mem, "/w", Zip, 0, "-qrmy", "a.zip", "t")
	if _, err := fs.Lstat(mem, "w/t"); err == nil {
		t.Error("t is still there")
	}
	run(t, mem, "/w", Unzip, 0, "-q", "a.zip")
	if _, err := fs.Stat(mem, "w/t/d/a"); err != nil {
		t.Error(err)
	}
}

// TestStdout writes an archive to the standard output and the messages
// to the standard error, and stores the standard input as the member -.
func TestStdout(t *testing.T) {
	mem := newMem(t)
	var out, errOut bytes.Buffer
	inv, _ := newInv(mem, "/w", "zip", "-", "t/d/a", "-")
	inv.Stdin = strings.NewReader("in\n")
	inv.Stdout, inv.Stderr = &out, &errOut
	if res := Zip.Run(context.Background(), inv); res.Status != 0 {
		t.Fatalf("status %d: %s", res.Status, errOut.String())
	}
	if errOut.String() != "  adding: t/d/a (stored 0%)\n  adding: - (stored 0%)\n" {
		t.Errorf("messages: %q", errOut.String())
	}
	zr, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil || len(zr.File) != 2 || zr.File[1].Name != "-" {
		t.Fatalf("archive: %v", err)
	}
}

// TestSafe extracts an archive whose names reach outside the folder, and
// whose links point outside it before members under the links. Nothing
// is written outside the folder.
func TestSafe(t *testing.T) {
	mem := vfs.NewMem()
	for _, d := range []string{"w", "w/x"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, data string, mode fs.FileMode) {
		fh := &zip.FileHeader{Name: name, Method: zip.Store}
		fh.SetMode(mode)
		w, err := zw.CreateHeader(fh)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(data)); err != nil {
			t.Fatal(err)
		}
	}
	add("../up", "up\n", 0o644)
	add("/abs", "abs\n", 0o644)
	add("a/../../../up2", "up2\n", 0o644)
	add("lnk", "/w", fs.ModeSymlink|0o777)
	add("lnk/pwned", "pwn\n", 0o644)
	add("dot", "..", fs.ModeSymlink|0o777)
	add("dot/pwned2", "pwn\n", 0o644)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f, err := mem.OpenFile("w/x/evil.zip", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	run(t, mem, "/w/x", Unzip, statusError, "-o", "evil.zip")
	for _, p := range []string{"w/up", "w/up2", "up", "abs", "w/pwned", "pwned", "w/pwned2"} {
		if _, err := fs.Lstat(mem, p); err == nil {
			t.Errorf("%s was written", p)
		}
	}
	got := treeText(t, mem, "w/x")
	for _, want := range []string{"/up ", "/abs ", "/a/up2 ", "/lnk -> /w", "/dot -> .."} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if strings.Contains(got, "pwned") {
		t.Errorf("a member under a link was written:\n%s", got)
	}
}

// TestFlags checks the statuses of bad flags, the help and the version.
func TestFlags(t *testing.T) {
	mem := newMem(t)
	if out := run(t, mem, "/w", Unzip, statusUsage, "-k", "a.zip"); !strings.Contains(out, "Usage:") {
		t.Errorf("unzip -k: %q", out)
	}
	if out := run(t, mem, "/w", Unzip, 0); !strings.Contains(out, "Usage:") {
		t.Errorf("unzip: %q", out)
	}
	if out := run(t, mem, "/w", Unzip, 0, "-v"); !strings.Contains(out, "Info-ZIP UnZip 6.0") {
		t.Errorf("unzip -v: %q", out)
	}
	if out := run(t, mem, "/w", Zip, 0, "-h"); !strings.Contains(out, "Usage:") {
		t.Errorf("zip -h: %q", out)
	}
	if out := run(t, mem, "/w", Zip, 0, "--version"); !strings.Contains(out, "Info-ZIP Zip 3.0") {
		t.Errorf("zip --version: %q", out)
	}
	run(t, mem, "/w", Zip, statusZipUsage, "--bogus", "a.zip", "t")
}

// TestMatch checks the wildcards of Info-ZIP.
func TestMatch(t *testing.T) {
	cases := []struct {
		p, name string
		want    bool
	}{
		{"*", "d/a", true},
		{"*a", "d/a", true},
		{"d/*", "d/", true},
		{"d/?", "d/a", true},
		{"d/?", "d/", false},
		{"[bx]*", "big", true},
		{"[!bx]*", "big", false},
		{"[^bx]*", "d/a", true},
		{"[a-c]", "b", true},
		{"a\\*", "a*", true},
		{"a\\*", "ab", false},
		{"*.txt", "a.txt.gz", false},
		{"*.*", "a.b", true},
		{"[", "[", true},
		{strings.Repeat("*a", 30), strings.Repeat("a", 60) + "b", false},
	}
	for _, c := range cases {
		if got := match(c.p, c.name); got != c.want {
			t.Errorf("match(%q, %q) = %v", c.p, c.name, got)
		}
	}
}

// TestInfoZIP checks the round trip with Info-ZIP on a real folder. The
// unzip of Info-ZIP reads what the applet zip writes, and the applet
// unzip reads what the zip of Info-ZIP writes. Both give back the files,
// their modes and their times. It skips when Info-ZIP is not on PATH.
func TestInfoZIP(t *testing.T) {
	if !proc.CanStart || runtime.GOOS == "windows" {
		t.Skip("this build starts no Unix program")
	}
	dir := t.TempDir()
	osfs := vfs.OS()
	inv, _ := newInv(osfs, dir, "zip")
	for _, prog := range []string{"zip", "unzip"} {
		if _, err := inv.LookPath(prog); err != nil {
			t.Skipf("Info-ZIP %s is not on PATH", prog)
		}
	}
	fsys, rel, err := inv.Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}
	makeTree(t, fsys, rel)
	want := treeText(t, fsys, path.Join(rel, "t"))
	host := func(args ...string) string {
		t.Helper()
		inv, out := newInv(osfs, dir, args[0], args[1:]...)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		r := &applet.ProcessRunner{Umask: 0o022}
		res, err := r.Run(ctx, inv, args)
		if err != nil || res.Status != 0 {
			t.Fatalf("%q: %v, status %d\n%s", args, err, res.Status, out)
		}
		return out.String()
	}
	// The applet writes, and Info-ZIP reads.
	run(t, osfs, dir, Zip, 0, "-qry", "a.zip", "t")
	if out := host("unzip", "-t", "a.zip"); !strings.Contains(out, "No errors detected") {
		t.Errorf("unzip -t:\n%s", out)
	}
	host("unzip", "-q", "a.zip", "-d", "x1")
	if got := treeText(t, fsys, path.Join(rel, "x1/t")); got != want {
		t.Errorf("Info-ZIP unzip of the applet zip:\n%s\nwant:\n%s", got, want)
	}
	// Info-ZIP writes, and the applet reads.
	host("zip", "-qry", "b.zip", "t")
	run(t, osfs, dir, Unzip, 0, "-q", "b.zip", "-d", "x2")
	if got := treeText(t, fsys, path.Join(rel, "x2/t")); got != want {
		t.Errorf("the applet unzip of Info-ZIP zip:\n%s\nwant:\n%s", got, want)
	}
	// The applet changes an archive of Info-ZIP, and Info-ZIP reads it.
	run(t, osfs, dir, Zip, 0, "-q", "-d", "b.zip", "t/x")
	run(t, osfs, dir, Zip, 0, "-q", "b.zip", "a.zip")
	out := host("unzip", "-Z1", "b.zip")
	if !strings.Contains(out, "t/d/a\n") || !strings.Contains(out, "a.zip\n") || strings.Contains(out, "t/x\n") {
		t.Errorf("unzip -Z1:\n%s", out)
	}
	if out := host("unzip", "-t", "b.zip"); !strings.Contains(out, "No errors detected") {
		t.Errorf("unzip -t:\n%s", out)
	}
}

// TestUpdateAll runs -f and -u without names, which look at the file of
// each member, and checks that an update keeps the comment that -z wrote.
// The messages are those of Info-ZIP zip.
func TestUpdateAll(t *testing.T) {
	mem := newMem(t)
	run(t, mem, "/w", Zip, 0, "-qr", "a.zip", "t/d", "t/x")
	inv, out := newInv(mem, "/w", "zip", "-z", "a.zip")
	inv.Stdin = strings.NewReader("one\ntwo\n.\nthree\n")
	if res := Zip.Run(t.Context(), inv); res.Status != 0 || out.String() != "enter new zip file comment (end with .):\n" {
		t.Fatalf("-z: %d, %q", res.Status, out)
	}
	later := old()
	for _, test := range []struct {
		flag, want string
	}{
		{"-f", "freshening: t/d/a (stored 0%)\n"},
		{"-u", "updating: t/d/a (stored 0%)\n"},
	} {
		if out := run(t, mem, "/w", Zip, statusNothing, test.flag, "a.zip"); out != "" {
			t.Errorf("%s with nothing newer: %q", test.flag, out)
		}
		later = later.Add(time.Hour)
		if err := vfs.Chtimes(mem, "w/t/d/a", later, later, true); err != nil {
			t.Fatal(err)
		}
		if out := run(t, mem, "/w", Zip, 0, test.flag, "a.zip"); out != test.want {
			t.Errorf("%s: %q, want %q", test.flag, out, test.want)
		}
	}
	if out := run(t, mem, "/w", Unzip, 0, "-zq", "a.zip"); out != "one\ntwo\n" {
		t.Errorf("the comment: %q", out)
	}
	if out := run(t, mem, "/w", Unzip, 0, "-Z1", "a.zip"); out != "t/d/\nt/d/a\nt/x\n" {
		t.Errorf("the members: %q", out)
	}
}
