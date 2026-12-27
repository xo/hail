package rar

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"math/rand/v2"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xo/magic/compress/rar"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of rar and unrar and compares the answers with
// those of RAR.
func TestGolden(t *testing.T) {
	for _, cmd := range []*applet.Command{Rar, Unrar} {
		t.Run(cmd.Name, func(t *testing.T) { applettest.Golden(t, cmd) })
	}
}

// old is the time of the files of a tree.
func old() time.Time {
	return time.Date(2000, 1, 2, 3, 4, 6, 0, time.UTC)
}

// treeFiles returns a tree of each kind of file that rar stores.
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
		{Path: "t/big", Data: strings.Repeat("hail rar ", 5000)},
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
// each link.
func treeText(t testing.TB, fsys fs.FS, dir string) string {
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
		if fi.Mode()&fs.ModeSymlink == 0 {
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

// invocation returns a run of the command line args in the folder dir of
// fsys, with the standard input stdin, that writes to out.
func invocation(fsys vfs.Namespace, dir string, stdin io.Reader, out io.Writer, args ...string) *applet.Invocation {
	return &applet.Invocation{
		Args:   args,
		Stdin:  stdin,
		Stdout: out,
		Stderr: out,
		FS:     fsys,
		Dir:    dir,
		Env:    applet.Environ([]string{"TZ=UTC0"}),
		Umask:  0o022,
		Host:   applet.SystemHost(),
		Applet: args[0],
	}
}

// command returns the applet with the name name.
func command(name string) *applet.Command {
	if name == "unrar" {
		return Unrar
	}
	return Rar
}

// runRar runs rar or unrar in the folder dir of fsys, and fails the test
// when its status is not want. It returns the output and the errors.
func runRar(t testing.TB, fsys vfs.Namespace, dir, stdin string, want int, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	res := command(args[0]).Run(context.Background(), invocation(fsys, dir, strings.NewReader(stdin), &out, args...))
	if res.Status != want {
		t.Fatalf("%q: status %d, want %d\n%s", args, res.Status, want, out.String())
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

// readFile reads the file p of fsys.
func readFile(t testing.TB, fsys fs.FS, p string) []byte {
	t.Helper()
	b, err := fs.ReadFile(fsys, p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fixture returns the archives of the case name of unrar.yaml.
func fixture(t testing.TB, name string) []applettest.File {
	t.Helper()
	cases, err := applettest.ReadCases("../..", "unrar")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases.Cases {
		if c.Name == name {
			return c.Files
		}
	}
	t.Fatalf("unrar.yaml has no case %q", name)
	return nil
}

// methods returns the switches of each way to pack that a round trip
// checks.
func methods() [][]string {
	return [][]string{
		{},
		{"-m0"},
		{"-m1", "-md128k"},
		{"-m5", "-md4m"},
		{"-s"},
		{"-s", "-m1", "-ds"},
		{"-htb"},
		{"-rr5"},
		{"-psecret"},
		{"-s", "-psecret", "-htb"},
		{"-hpsecret"},
		{"-hpsecret", "-rr5"},
		{"-v20k", "-m0"},
		{"-v40k", "-m0", "-hpsecret", "-rr5"},
		{"-v20k", "-m0", "-s", "-rv1"},
		{"-k", "-qo+"},
		{"-tsa", "-oh", "-oi:1"},
		{"-mt1"},
		{"-mt8"},
		{"-mt8", "-s", "-md4m"},
		{"-mt4", "-m5", "-psecret", "-htb", "-rr5"},
		{"-mc-"},
		{"-mcd-", "-m5"},
		{"-mce+"},
		{"-mc4d+", "-mt4"},
		{"-mc31d+", "-m1"},
		{"-mce+", "-s"},
	}
}

// archiveOf returns the name of the archive that args makes from the name
// a.
func archiveOf(args []string) string {
	if slices.ContainsFunc(args, func(s string) bool { return strings.HasPrefix(s, "-v") }) {
		return "a.part1.rar"
	}
	return "a.rar"
}

// TestRoundTrip packs a tree and extracts it, in memory. The files, their
// modes and their times come back.
func TestRoundTrip(t *testing.T) {
	for _, m := range methods() {
		t.Run(strings.Join(m, " "), func(t *testing.T) {
			mem := newMem(t)
			a := archiveOf(m)
			runRar(t, mem, "/w", "", 0, append([]string{"rar", "a", "a.rar", "t"}, m...)...)
			runRar(t, mem, "/w", "", 0, "unrar", "t", "-psecret", a)
			runRar(t, mem, "/w", "", 0, "unrar", "x", "-psecret", a, "out/")
			if got, want := treeText(t, mem, "w/out/t"), treeText(t, mem, "w/t"); got != want {
				t.Errorf("tree:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// reference runs a program of RARLAB, which stores a name that is not ASCII
// only in a locale of UTF-8.
func reference(t testing.TB, argv ...string) ([]byte, string, int) {
	t.Helper()
	return applettest.Reference(t, nil, append([]string{"env", "LC_ALL=C.UTF-8"}, argv...)...)
}

// TestReference packs a tree with rar and extracts it with the unrar of
// RARLAB, and then the other way.
func TestReference(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the modes of Unix do not pass through Windows")
	}
	// Reference skips the test when a program is not on the path.
	applettest.Reference(t, nil, "unrar", "-iver")
	applettest.Reference(t, nil, "rar", "-iver")
	for _, m := range methods() {
		t.Run(strings.Join(m, " "), func(t *testing.T) {
			dir := t.TempDir()
			fsys, base, err := vfs.OS().Resolve(dir)
			if err != nil {
				t.Fatal(err)
			}
			makeTree(t, fsys, base)
			want := treeText(t, fsys, base+"/t")
			runRar(t, vfs.OS(), dir, "", 0, append([]string{"rar", "a", "a.rar", "t"}, m...)...)
			a := filepath.Join(dir, archiveOf(m))
			if out, _, status := reference(t, "unrar", "x", "-psecret", a, dir+"/theirs/"); status != 0 {
				t.Fatalf("RAR: status %d: %s", status, out)
			}
			if got := treeText(t, fsys, base+"/theirs/t"); got != want {
				t.Errorf("tree of RAR:\n%s\nwant:\n%s", got, want)
			}
			other := filepath.Join(dir, "r")
			if err := vfs.Mkdir(fsys, base+"/r", 0o755); err != nil {
				t.Fatal(err)
			}
			if out, errs, status := reference(t, append([]string{"rar", "a", "-ep1", other + "/a.rar", dir + "/t"}, m...)...); status != 0 {
				t.Fatalf("RAR: status %d: %s%s", status, out, errs)
			}
			runRar(t, vfs.OS(), dir, "", 0, "unrar", "x", "-psecret", "r/"+archiveOf(m), "ours/")
			if got := treeText(t, fsys, base+"/ours/t"); got != want {
				t.Errorf("tree of hail:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

// TestReferenceVolumes packs data into volumes on several goroutines, and
// tests them with RARLAB.
func TestReferenceVolumes(t *testing.T) {
	applettest.Reference(t, nil, "unrar", "-iver")
	dir := t.TempDir()
	fsys, base, err := vfs.OS().Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, fsys, base+"/noise", noise(300<<10))
	writeFile(t, fsys, base+"/text", []byte(strings.Repeat("some text ", 10<<10)))
	for i, m := range [][]string{{"-m1"}, {"-s"}, {"-mc4d+"}, {"-hpsecret", "-rr5"}} {
		name := fmt.Sprintf("a%d", i)
		runRar(t, vfs.OS(), dir, "", 0, append([]string{"rar", "a", "-mt8", "-v100k", name, "noise", "text"}, m...)...)
		if out, errs, status := reference(t, "unrar", "t", "-psecret", filepath.Join(dir, name+".part1.rar")); status != 0 || strings.Count(string(out), "Testing archive") < 4 {
			t.Errorf("%q: RAR ends with the status %d: %s%s", m, status, out, errs)
		}
	}
}

// TestReferenceChange changes an archive with each command that writes
// one, and tests the result with RARLAB.
func TestReferenceChange(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the modes of Unix do not pass through Windows")
	}
	applettest.Reference(t, nil, "unrar", "-iver")
	dir := t.TempDir()
	fsys, base, err := vfs.OS().Resolve(dir)
	if err != nil {
		t.Fatal(err)
	}
	makeTree(t, fsys, base)
	writeFile(t, fsys, base+"/text", []byte("a comment\n"))
	a := filepath.Join(dir, "a.rar")
	runRar(t, vfs.OS(), dir, "", 0, "rar", "a", "a", "t")
	for _, args := range [][]string{
		{"c", "-ztext", "a"},
		{"rn", "a", "t/x", "t/y"},
		{"d", "a", "t/ü"},
		{"a", "a", "text"},
		{"ch", "-cu", "a"},
		{"rr5", "a"},
		{"k", "a"},
	} {
		runRar(t, vfs.OS(), dir, "", 0, append([]string{"rar"}, args...)...)
		if out, errs, status := reference(t, "unrar", "t", a); status != 0 {
			t.Fatalf("after rar %q, RAR ends with the status %d: %s%s", args, status, out, errs)
		}
	}
	out, _, _ := reference(t, "unrar", "l", a)
	for _, want := range []string{"a comment", "T/Y\n", "TEXT\n", "lock"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("no %q in the list of RAR:\n%s", want, out)
		}
	}
}

// TestLock checks that rar a -v -k locks every volume, and that rar k on
// one volume locks only that one.
func TestLock(t *testing.T) {
	locked := func(mem *vfs.Mem) string {
		var list string
		for i := 1; i <= 3; i++ {
			b := readFile(t, mem, fmt.Sprintf("w/a.part%d.rar", i))
			r, err := rar.NewReader(bytes.NewReader(b), int64(len(b)), nil)
			if err != nil {
				t.Fatal(err)
			}
			list += fmt.Sprintf("%t ", r.Locked)
		}
		return list
	}
	mem := newMem(t)
	runRar(t, mem, "/w", "", 0, "rar", "a", "-m0", "-v20k", "-k", "a", "t/big")
	if got, want := locked(mem), "true true true "; got != want {
		t.Errorf("-v -k: locked %s, want %s", got, want)
	}
	mem = newMem(t)
	runRar(t, mem, "/w", "", 0, "rar", "a", "-m0", "-v20k", "a", "t/big")
	runRar(t, mem, "/w", "", 0, "rar", "k", "a.part2.rar")
	if got, want := locked(mem), "false true false "; got != want {
		t.Errorf("k: locked %s, want %s", got, want)
	}
	runRar(t, mem, "/w", "", 0, "unrar", "t", "a.part1.rar")
}

// TestRecovery damages an archive and removes a volume, and gets the files
// back.
func TestRecovery(t *testing.T) {
	mem := newMem(t)
	runRar(t, mem, "/w", "", 0, "rar", "a", "-m0", "-rr10", "a", "t")
	b := readFile(t, mem, "w/a.rar")
	copy(b[2000:], strings.Repeat("X", 600))
	writeFile(t, mem, "w/a.rar", b)
	runRar(t, mem, "/w", "", statusChecksum, "unrar", "t", "a")
	if out := runRar(t, mem, "/w", "", 0, "rar", "r", "a"); !strings.Contains(out, "fixed.a.rar") {
		t.Errorf("rar r: %s", out)
	}
	runRar(t, mem, "/w", "", 0, "unrar", "x", "fixed.a.rar", "one/")

	runRar(t, mem, "/w", "", 0, "rar", "a", "-m0", "-v20k", "-rv1", "v", "t")
	for _, damage := range []func(){
		func() { _ = mem.Remove("w/v.part2.rar") },
		func() {
			b := readFile(t, mem, "w/v.part1.rar")
			copy(b[1000:], "damage")
			writeFile(t, mem, "w/v.part1.rar", b)
		},
	} {
		damage()
		runRar(t, mem, "/w", "", 0, "rar", "rc", "v.part1.rar")
		runRar(t, mem, "/w", "", 0, "unrar", "x", "-o+", "v.part1.rar", "two/")
	}
	want := treeText(t, mem, "w/t")
	for _, dir := range []string{"one", "two"} {
		if got := treeText(t, mem, "w/"+dir+"/t"); got != want {
			t.Errorf("tree of %s:\n%s\nwant:\n%s", dir, got, want)
		}
	}
}

// TestRepairWithoutRecord gets the whole files out of an archive that is
// damaged and has no recovery record.
func TestRepairWithoutRecord(t *testing.T) {
	mem := newMem(t)
	runRar(t, mem, "/w", "", 0, "rar", "a", "-m0", "a", "t/d/a", "t/big", "t/x")
	b := readFile(t, mem, "w/a.rar")
	copy(b[bytes.Index(b, []byte("t/big")):], "XXXXX")
	writeFile(t, mem, "w/a.rar", b)
	runRar(t, mem, "/w", "", 0, "rar", "r", "a")
	out := runRar(t, mem, "/w", "", 0, "unrar", "lb", "rebuilt.a.rar")
	if out != "t/d/a\nt/x\n" {
		t.Errorf("files: %q", out)
	}
	runRar(t, mem, "/w", "", 0, "unrar", "t", "rebuilt.a.rar")
}

// TestUpdate checks which files a, u and f put into an archive, and the
// old copies that -ver keeps.
func TestUpdate(t *testing.T) {
	mem := newMem(t)
	content := func(name string) string {
		return runRar(t, mem, "/w", "", 0, "unrar", "p", "-inul", "a", name)
	}
	set := func(name, data string, year int) {
		t.Helper()
		writeFile(t, mem, "w/"+name, []byte(data))
		tm := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC)
		if err := vfs.Chtimes(mem, "w/"+name, tm, tm, true); err != nil {
			t.Fatal(err)
		}
	}
	runRar(t, mem, "/w", "", 0, "rar", "a", "a", "t")
	set("t/x", "older", 1999)
	set("t/new", "new", 2001)
	set("t/d/a", "newer", 2001)
	runRar(t, mem, "/w", "", 0, "rar", "f", "a", "t")
	if got := content("t/x") + content("t/d/a"); got != "#!/bin/sh\nnewer" {
		t.Errorf("after f: %q", got)
	}
	runRar(t, mem, "/w", "", statusNoFiles, "unrar", "t", "a", "t/new")
	runRar(t, mem, "/w", "", 0, "rar", "u", "a", "t")
	if got := content("t/x") + content("t/new"); got != "#!/bin/sh\nnew" {
		t.Errorf("after u: %q", got)
	}
	runRar(t, mem, "/w", "", 0, "rar", "a", "-ver", "a", "t/x")
	if got := content("t/x") + "|" + content("t/x;1"); got != "older|#!/bin/sh\n" {
		t.Errorf("after a -ver: %q", got)
	}
	runRar(t, mem, "/w", "", 0, "rar", "a", "-tl", "-as", "a", "t/new")
	if got := runRar(t, mem, "/w", "", 0, "unrar", "lb", "a"); got != "t/new\n" {
		t.Errorf("after a -as: %q", got)
	}
	fi, err := fs.Stat(mem, "w/a.rar")
	if err != nil {
		t.Fatal(err)
	}
	if fi.ModTime().Year() != 2001 {
		t.Errorf("-tl gives the time %v", fi.ModTime())
	}
	runRar(t, mem, "/w", "", 0, "rar", "d", "a", "t/new")
	if _, err := fs.Stat(mem, "w/a.rar"); err == nil {
		t.Error("an archive without files is still there")
	}
}

// growing is a file system that makes a file longer after a program
// opens it, as a program that writes a log does.
type growing struct {
	*vfs.Mem
	t    testing.TB
	name string
	once sync.Once
}

// Resolve gives the file system itself, whose files are those of Mem.
func (g *growing) Resolve(name string) (fs.FS, string, error) {
	_, rel, err := g.Mem.Resolve(name)
	return g, rel, err
}

// OpenFile opens the file name, and then makes g.name longer.
func (g *growing) OpenFile(name string, flag int, perm fs.FileMode) (vfs.File, error) {
	f, err := g.Mem.OpenFile(name, flag, perm)
	if name == g.name {
		g.once.Do(func() { writeFile(g.t, g.Mem, g.name, []byte("new data that is longer\n")) })
	}
	return f, err
}

// TestMove moves files into an archive. A file that changes after the
// program read it stays on the disk.
func TestMove(t *testing.T) {
	mem := newMem(t)
	g := &growing{Mem: mem, t: t, name: "w/t/x"}
	runRar(t, g, "/w", "", statusWarning, "rar", "m", "-t", "a", "t/x", "t/d/a")
	if _, err := fs.Stat(mem, "w/t/x"); err != nil {
		t.Errorf("the file that changed: %v", err)
	}
	if _, err := fs.Stat(mem, "w/t/d/a"); err == nil {
		t.Error("a file is still there after a move")
	}
	runRar(t, mem, "/w", "", 0, "rar", "m", "b", "t")
	if _, err := fs.Stat(mem, "w/t"); err == nil {
		t.Error("the folder is still there after a move")
	}
	runRar(t, mem, "/w", "", 0, "unrar", "t", "b", "t/x")
}

// TestLinks packs symbolic links, hard links and equal files, and
// extracts them.
func TestLinks(t *testing.T) {
	mem := newMem(t)
	if err := vfs.Symlink(mem, "big", "w/t/sym"); err != nil {
		t.Fatal(err)
	}
	if err := vfs.Link(mem, "w/t/big", "w/t/hard"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, mem, "w/t/same", readFile(t, mem, "w/t/prog"))
	runRar(t, mem, "/w", "", 0, "rar", "a", "-m0", "-ol", "-oh", "-oi:1", "a", "t")
	if b := readFile(t, mem, "w/a.rar"); len(b) > 80000 {
		t.Errorf("the archive has %d bytes, so it holds a file twice", len(b))
	}
	runRar(t, mem, "/w", "", 0, "unrar", "x", "a", "out/")
	if target, err := fs.ReadLink(mem, "w/out/t/sym"); err != nil || target != "big" {
		t.Errorf("sym -> %q, %v", target, err)
	}
	for _, n := range []string{"hard", "same"} {
		if !bytes.Equal(readFile(t, mem, "w/out/t/"+n), readFile(t, mem, "w/t/"+n)) {
			t.Errorf("%s differs", n)
		}
	}
	id := func(p string) [2]uint64 {
		fi, err := fs.Stat(mem, p)
		if err != nil {
			t.Fatal(err)
		}
		id, _, _ := vfs.FileID(fi)
		return id
	}
	if id("w/out/t/hard") != id("w/out/t/big") {
		t.Error("the hard link is a copy")
	}
	if id("w/out/t/same") == id("w/out/t/prog") {
		t.Error("the copy is a hard link")
	}
}

// member returns the header of a file of an archive of a test.
func member(name string, mode uint32) *rar.FileHeader {
	return &rar.FileHeader{Name: name, HostOS: rar.HostUnix, Attributes: uint64(mode), Modified: old()}
}

// pack returns an archive of RAR 5 with the members list. The data of a
// file is its name.
func pack(t testing.TB, list ...*rar.FileHeader) []byte {
	t.Helper()
	var b bytes.Buffer
	w, err := rar.NewWriter(&b, &rar.WriterOptions{Store: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range list {
		f, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if !h.Dir && h.Link == 0 {
			if _, err := io.WriteString(f, h.Name); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// rename replaces text in the headers of an archive of RAR 5 by other text
// of the same length, for the names that the writer refuses.
func rename(t testing.TB, b []byte, pairs ...string) []byte {
	t.Helper()
	b = bytes.Clone(b)
	for p := 8; p < len(b); {
		size, n := binary.Uvarint(b[p+4:])
		if n <= 0 || size > uint64(len(b)-p-4-n) {
			t.Fatal("the archive is damaged")
		}
		end := p + 4 + n + int(size)
		h := b[p+4+n : end]
		var v [4]uint64
		for i, q := 0, 0; i < len(v) && q < len(h); i++ {
			var k int
			v[i], k = binary.Uvarint(h[q:])
			q += max(k, 1)
		}
		// The size of the data comes after the size of the extra area.
		data := uint64(0)
		if flags := v[1]; flags&2 != 0 {
			data = v[2+flags&1]
		}
		for i := 0; i < len(pairs); i += 2 {
			copy(h, bytes.ReplaceAll(h, []byte(pairs[i]), []byte(pairs[i+1])))
		}
		binary.LittleEndian.PutUint32(b[p:], crc32.ChecksumIEEE(b[p+4:end]))
		p = end + int(data)
	}
	return b
}

// evil returns archives whose names reach outside the folder, and whose
// links point outside it before members under the links.
func evil(t testing.TB) map[string][]byte {
	t.Helper()
	const file = 0o100644
	link := func(kind rar.LinkKind, name, target string) *rar.FileHeader {
		h := member(name, file)
		if kind == rar.LinkSymlink {
			h.Attributes = 0o120777
		}
		h.Link, h.Linkname = kind, target
		return h
	}
	dir := func(name string) *rar.FileHeader {
		h := member(name, 0o40755)
		h.Dir = true
		return h
	}
	names := pack(t, member("QQ/up", file), member("Zabs", file), member("a/QQ/QQ/QQ/up2", file), dir("QQ/dd"), dir("QQ"),
		member("bell\a\x1b[31m", file), member("suid", 0o106755), member("good", file))
	out := map[string][]byte{
		"names": rename(t, names, "QQ", "..", "Zabs", "/abs"),
		"links": pack(t,
			link(rar.LinkSymlink, "lnk", "/w"), member("lnk/pwned", file),
			link(rar.LinkSymlink, "dot", ".."), member("dot/pwned2", file),
			link(rar.LinkSymlink, "deep", "a/../.."), member("deep/pwned3", file),
			link(rar.LinkSymlink, "same", "/w/pwned4"), member("same", file),
			member("good", file)),
		"steps": rename(t, pack(t,
			link(rar.LinkSymlink, "a", "b/c"), link(rar.LinkSymlink, "b/c/d", ".."),
			link(rar.LinkSymlink, "s", "."), link(rar.LinkSymlink, "s/t", ".."), link(rar.LinkSymlink, "s/t/u", ".."),
			member("s/t/u/pwned5", file), member("a/d/QQ/pwned6", file), member("good", file)), "QQ", ".."),
		"hard": rename(t, pack(t,
			member("QQ/QQ/QQ/secret", file), link(rar.LinkHard, "h1", "QQ/QQ/QQ/secret"),
			member("Zsecret", file), link(rar.LinkHard, "h2", "Zsecret"), link(rar.LinkCopy, "h3", "Zsecret"),
			member("h2", file), member("good", file)), "QQ", "..", "Zsecret", "/secret"),
	}
	return out
}

// TestSafe extracts hostile archives, twice and in each mode. Nothing is
// written outside the folder, no link leaves it, and no control character
// comes to the terminal (D56).
func TestSafe(t *testing.T) {
	archives := evil(t)
	// The archives of the golden cases are hostile too.
	for _, n := range []string{"names that leave the folder", "links that leave the folder", "links that leave the folder in two steps",
		"a file through an absolute link", "hard links and copies out of the folder"} {
		for _, f := range fixture(t, n) {
			archives[n] = []byte(f.Data)
		}
	}
	for typ, data := range archives {
		for _, args := range [][]string{{"x", "-y"}, {"x", "-o+"}, {"x", "-or"}, {"e", "-y"}, {"x", "-y", "-ola"}, {"x", "-y", "-ep3"}, {"x", "-y", "-ai"}, {"x", "-y", "-ow"}} {
			t.Run(typ+" "+strings.Join(args, " "), func(t *testing.T) {
				mem := vfs.NewMem()
				for _, d := range []string{"w", "w/x", "w/x/out"} {
					if err := mem.Mkdir(d, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				writeFile(t, mem, "secret", []byte("secret"))
				writeFile(t, mem, "w/x/a.rar", data)
				for range 2 {
					var out bytes.Buffer
					Unrar.Run(context.Background(), invocation(mem, "/w/x", strings.NewReader(""), &out,
						append([]string{"unrar", args[0], "a.rar", "out/"}, args[1:]...)...))
					if strings.ContainsAny(out.String(), "\a\x1b") {
						t.Errorf("control characters in %q", out.String())
					}
				}
				checkSafe(t, mem, slices.Contains(args, "-ola"))
				if _, err := fs.Stat(mem, "w/x/out/good"); err != nil && (typ == "names" || typ == "links") {
					t.Error(err)
				}
			})
		}
	}
}

// checkSafe checks that an extraction to /w/x/out wrote nothing outside
// that folder, and no link that leaves it. links is true for the switch -ola,
// which asks for the links as they are.
func checkSafe(t *testing.T, mem *vfs.Mem, links bool) {
	t.Helper()
	const root = "w/x/out"
	err := fs.WalkDir(mem, ".", func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := fs.Lstat(mem, p)
		if err != nil {
			return err
		}
		if fi.Mode()&(fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky) != 0 {
			t.Errorf("%s has the mode %v", p, fi.Mode())
		}
		if fi.Mode()&fs.ModeSymlink != 0 && !links {
			target, err := fs.ReadLink(mem, p)
			if err != nil {
				return err
			}
			if to := filepath.ToSlash(filepath.Join(filepath.Dir(p), target)); strings.HasPrefix(target, "/") || to != root && !strings.HasPrefix(to, root+"/") {
				t.Errorf("%s -> %s", p, target)
			}
		}
		if p == root || strings.HasPrefix(p, root+"/") || slices.Contains([]string{".", "w", "w/x", "secret", "w/x/a.rar"}, p) {
			return nil
		}
		t.Errorf("%s was written", p)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if b := readFile(t, mem, "secret"); string(b) != "secret" {
		t.Errorf("secret: %q", b)
	}
}

// TestSafeLists lists archives with control characters in the names.
func TestSafeLists(t *testing.T) {
	mem := newMem(t)
	for typ, data := range evil(t) {
		writeFile(t, mem, "w/a.rar", data)
		for _, c := range []string{"l", "lt", "lb", "v", "vt", "t"} {
			if out := runRar(t, mem, "/w", "", 0, "unrar", c, "a"); strings.ContainsAny(out, "\a\x1b") {
				t.Errorf("unrar %s of %s writes a control character: %q", c, typ, out)
			}
		}
	}
}

// TestExistingLink extracts over links that were on the disk before. The
// file that the link names stays as it is.
func TestExistingLink(t *testing.T) {
	mem := newMem(t)
	runRar(t, mem, "/w", "", 0, "rar", "a", "a", "t/x")
	writeFile(t, mem, "secret", []byte("secret"))
	for _, d := range []string{"o", "o/t"} {
		if err := mem.Mkdir("w/"+d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := vfs.Symlink(mem, "/secret", "w/o/t/x"); err != nil {
		t.Fatal(err)
	}
	runRar(t, mem, "/w", "", 0, "unrar", "x", "-o+", "a", "o/")
	if got := string(readFile(t, mem, "secret")); got != "secret" {
		t.Errorf("secret: %q", got)
	}
	if got := string(readFile(t, mem, "w/o/t/x")); got != "#!/bin/sh\n" {
		t.Errorf("o/t/x: %q", got)
	}
}

// TestModes checks that the umask holds for the modes of an archive.
func TestModes(t *testing.T) {
	mem := vfs.NewMem()
	writeFile(t, mem, "a.rar", pack(t, member("suid", 0o106777), member("plain", 0o100666)))
	runRar(t, mem, "/", "", 0, "unrar", "x", "a", "o/")
	for name, want := range map[string]fs.FileMode{"suid": 0o755, "plain": 0o644} {
		fi, err := fs.Stat(mem, "o/"+name)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode() != want {
			t.Errorf("%s has the mode %v, want %v", name, fi.Mode(), want)
		}
	}
}

// typist is a terminal that a person types on. It keeps the echo of the
// terminal at each read.
type typist struct {
	mu    sync.Mutex
	terms *applettest.Terms
	keys  []string
	echo  []bool
}

// Read gives the next line.
func (y *typist) Read(p []byte) (int, error) {
	y.mu.Lock()
	defer y.mu.Unlock()
	if len(y.keys) == 0 {
		return 0, io.EOF
	}
	const echo = 0o10
	y.echo = append(y.echo, y.terms.Mode.Lflag&echo != 0)
	n := copy(p, y.keys[0])
	y.keys = y.keys[1:]
	return n, nil
}

// TestPrompt reads passwords and answers from a terminal. The terminal
// does not echo the password, and echoes again after it.
func TestPrompt(t *testing.T) {
	const echo = 0o10
	for _, test := range []struct {
		args []string
		keys []string
		want []bool
	}{
		{[]string{"rar", "a", "-p", "b", "t/x"}, []string{"secret\n"}, []bool{false}},
		{[]string{"rar", "a", "-hp", "c", "t/x"}, []string{"secret\n"}, []bool{false}},
		{[]string{"unrar", "x", "b"}, []string{"secret\n", "y\n"}, []bool{false, true}},
		{[]string{"unrar", "t", "c"}, []string{"secret\n"}, []bool{false}},
	} {
		mem := newMem(t)
		runRar(t, mem, "/w", "", 0, "rar", "a", "-psecret", "b", "t/x")
		runRar(t, mem, "/w", "", 0, "rar", "a", "-hpsecret", "c", "t/x")
		if test.args[0] == "rar" {
			for _, n := range []string{"w/b.rar", "w/c.rar"} {
				if err := mem.Remove(n); err != nil {
					t.Fatal(err)
				}
			}
		}
		y := &typist{keys: test.keys}
		y.terms = applettest.NewTerms(applet.WinSize{Rows: 24, Cols: 80}, y)
		y.terms.Mode.Lflag |= echo
		var out bytes.Buffer
		inv := invocation(mem, "/w", y, &out, test.args...)
		inv.Host.Terms = y.terms
		if res := command(test.args[0]).Run(context.Background(), inv); res.Status != 0 {
			t.Errorf("%q: status %d: %s", test.args, res.Status, out.String())
		}
		if !slices.Equal(y.echo, test.want) {
			t.Errorf("%q: echo %v, want %v", test.args, y.echo, test.want)
		}
		if y.terms.Mode.Lflag&echo == 0 {
			t.Errorf("%q leaves the terminal without echo", test.args)
		}
		if strings.Contains(out.String(), "secret") {
			t.Errorf("%q shows the password: %s", test.args, out.String())
		}
	}
}

// TestCut reads archives that end at many places, and archives with one
// byte changed. The programs end, and extract nothing that is wrong.
func TestCut(t *testing.T) {
	for name, step := range map[string]int{
		"list with facts": 2, "list all of RAR 29": 2, "list all of RAR 13": 2,
		// The key of a password takes a long time.
		"list encrypted headers": 41,
	} {
		if testing.Short() {
			step *= 7
		}
		whole := []byte(fixture(t, name)[0].Data)
		for i := 0; i < len(whole); i += step {
			changed := bytes.Clone(whole)
			changed[i] ^= 0x41
			for _, b := range [][]byte{whole[:i], changed} {
				mem := vfs.NewMem()
				writeFile(t, mem, "a.rar", b)
				ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
				for _, args := range [][]string{{"unrar", "lt", "-psecret", "a.rar"}, {"unrar", "x", "-y", "-psecret", "a.rar", "o/"}, {"rar", "r", "-y", "a.rar"}} {
					command(args[0]).Run(ctx, invocation(mem, "/", strings.NewReader(""), io.Discard, args...))
				}
				if ctx.Err() != nil {
					t.Fatalf("%s at byte %d takes more than 20 s", name, i)
				}
				cancel()
			}
		}
	}
}

// TestCancel ends the programs when their context ends.
func TestCancel(t *testing.T) {
	mem := newMem(t)
	runRar(t, mem, "/w", "", 0, "rar", "a", "a", "t")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, args := range [][]string{
		{"unrar", "x", "a", "out/"}, {"rar", "a", "b", "t"}, {"rar", "a", "-v10k", "b", "t"}, {"unrar", "l", "a"},
		{"rar", "d", "a", "t/x"}, {"rar", "r", "a"}, {"rar", "rr", "a"},
	} {
		if res := command(args[0]).Run(ctx, invocation(mem, "/w", strings.NewReader(""), io.Discard, args...)); res.Status == 0 {
			t.Errorf("%q: status 0 after a cancel", args)
		}
	}
	list, err := fs.ReadDir(mem, "w")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Errorf("files after a cancel: %v", list)
	}
}

// TestLeftovers checks that a command that fails leaves the old archive as
// it was, and no other file.
func TestLeftovers(t *testing.T) {
	mem := newMem(t)
	runRar(t, mem, "/w", "", 0, "rar", "a", "-m0", "-k", "k", "t/x")
	runRar(t, mem, "/w", "", 0, "rar", "a", "-m0", "-psecret", "p", "t/x")
	before := treeText(t, mem, "w")
	for _, args := range [][]string{
		{"rar", "a", "k", "t"}, {"rar", "d", "k", "t/x"}, {"rar", "rn", "k", "t/x", "y"}, {"rar", "a", "none/b", "t"},
		{"rar", "a", "-sfxnone.sfx", "b", "t"}, {"rar", "a", "-m9", "b", "t"}, {"unrar", "x", "-pwrong", "p", "-o+"},
	} {
		if res := command(args[0]).Run(context.Background(), invocation(mem, "/w", strings.NewReader(""), io.Discard, args...)); res.Status == 0 {
			t.Errorf("%q: status 0", args)
		}
		if after := treeText(t, mem, "w"); after != before {
			t.Fatalf("%q changes the files:\n%s\nwant:\n%s", args, after, before)
		}
	}
}

// limitCases are runs that a limit of -lim stops. The data of the file big
// does not pack.
func limitCases() []struct {
	args  []string
	error string
} {
	return []struct {
		args  []string
		error string
	}{
		{[]string{"rar", "a", "-limd100k", "b", "big"}, "Disk write limit exceeded. Allowed 102400 bytes"},
		{[]string{"rar", "a", "-limd100k", "-v30k", "b", "big"}, "Disk write limit exceeded"},
		{[]string{"unrar", "x", "-limd100K", "a", "out/"}, "Disk write limit exceeded. Allowed 100000 bytes"},
		{[]string{"rar", "rr", "-limd1.5k", "a"}, "Disk write limit exceeded. Allowed 1536 bytes"},
		{[]string{"unrar", "t", "-limm1m", "a"}, "Memory usage limit exceeded. Allowed 1048576 bytes, current 4194304 bytes."},
		{[]string{"rar", "p", "-limm1m", "a"}, "Memory usage limit exceeded"},
		{[]string{"rar", "i=x", "-limm1m", "a"}, "Memory usage limit exceeded"},
	}
}

// noise returns n bytes that do not pack.
func noise(n int) []byte {
	b := make([]byte, n)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range b {
		b[i] = byte(r.Uint32())
	}
	return b
}

// filesBelow returns the tree of w without the line of w itself, whose time a
// temporary file changes.
func filesBelow(t *testing.T, mem *vfs.Mem) string {
	t.Helper()
	_, rest, _ := strings.Cut(treeText(t, mem, "w"), "\n")
	return rest
}

// TestLimits stops a command at each limit of -lim. It leaves no file.
func TestLimits(t *testing.T) {
	mem := newMem(t)
	writeFile(t, mem, "w/big", append(noise(200<<10), strings.Repeat("text ", 1<<10)...))
	runRar(t, mem, "/w", "", 0, "rar", "a", "-md4m", "a", "big")
	before := filesBelow(t, mem)
	for _, c := range limitCases() {
		if out := runRar(t, mem, "/w", "", statusLimit, c.args...); !strings.Contains(out, c.error) || strings.Count(out, "exceeded") != 1 || !strings.Contains(out, "Program aborted") {
			t.Errorf("%q writes %q, want %q once", c.args, out, c.error)
		}
		_ = vfs.Remove(mem, "w/out")
		if after := filesBelow(t, mem); after != before {
			t.Fatalf("%q changes the files:\n%s\nwant:\n%s", c.args, after, before)
		}
	}
	for _, args := range [][]string{
		{"rar", "a", "-limd1m", "-limm1k", "-limt100", "b", "big"}, {"unrar", "t", "-limd1", "a"}, {"unrar", "x", "-limd300k", "-limm4m", "a", "out/"},
	} {
		runRar(t, mem, "/w", "", 0, args...)
	}
}

// endless is an input that never ends.
type endless struct{}

func (endless) Read(b []byte) (int, error) {
	time.Sleep(time.Millisecond)
	return len(b), nil
}

// TestLimitTime stops a command that packs an input without end after the
// time of -limt.
func TestLimitTime(t *testing.T) {
	mem := newMem(t)
	before := filesBelow(t, mem)
	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	res := Rar.Run(ctx, invocation(mem, "/w", endless{}, &out, "rar", "a", "-m0", "-idp", "-limt1", "-si", "b"))
	if want := "Run time limit exceeded. Allowed 1 seconds, current "; res.Status != statusLimit || !strings.Contains(out.String(), want) {
		t.Errorf("status %d, output %q, want %q", res.Status, out.String(), want)
	}
	if after := filesBelow(t, mem); after != before {
		t.Errorf("the files after the limit:\n%s\nwant:\n%s", after, before)
	}
}

// cancelFS cancels a context at the write number left to a file.
type cancelFS struct {
	*vfs.Mem
	cancel context.CancelFunc
	left   *int
}

type cancelFile struct {
	vfs.File
	fs cancelFS
}

func (c cancelFS) Resolve(p string) (fs.FS, string, error) {
	_, name, err := c.Mem.Resolve(p)
	return c, name, err
}

func (c cancelFS) OpenFile(name string, flag int, perm fs.FileMode) (vfs.File, error) {
	f, err := vfs.OpenFile(c.Mem, name, flag, perm)
	if err != nil {
		return nil, err
	}
	return &cancelFile{f, c}, nil
}

func (f *cancelFile) Write(b []byte) (int, error) {
	if *f.fs.left--; *f.fs.left == 0 {
		f.fs.cancel()
	}
	return f.File.Write(b)
}

// TestCancelWrite ends rar while the library writes the archive, after the
// program read all of the files.
func TestCancelWrite(t *testing.T) {
	mem := newMem(t)
	writeFile(t, mem, "w/big", noise(4<<20))
	before := filesBelow(t, mem)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	left := 2
	res := Rar.Run(ctx, invocation(cancelFS{mem, cancel, &left}, "/w", strings.NewReader(""), io.Discard, "rar", "a", "-m1", "b", "big"))
	if res.Status == 0 || left > 0 {
		t.Errorf("status %d after a cancel, with %d writes left", res.Status, left)
	}
	if left < -2 {
		t.Errorf("rar writes %d times after a cancel", -left)
	}
	if after := filesBelow(t, mem); after != before {
		t.Errorf("the files after a cancel:\n%s\nwant:\n%s", after, before)
	}
}

// TestThreads packs the same files with each number of goroutines. The
// archive has the same bytes.
func TestThreads(t *testing.T) {
	mem := newMem(t)
	text := strings.Repeat("some text that packs well, and then some more of it\n", 8000)
	writeFile(t, mem, "w/t/text", []byte(text))
	writeFile(t, mem, "w/t/noise", noise(400<<10))
	for _, m := range [][]string{{}, {"-s"}, {"-m1", "-md1m"}, {"-m5"}, {"-v300k"}, {"-mc2d+"}} {
		var want []byte
		for _, mt := range []string{"-mt1", "-mt2", "-mt7", "-mt64", "-y"} {
			runRar(t, mem, "/w", "", 0, slices.Concat([]string{"rar", "a", "-y", "-tsc-", "-tsa-", mt}, m, []string{"new", "t"})...)
			name := archiveOf(m)
			name = "w/" + strings.Replace(name, "a", "new", 1)
			got := readFile(t, mem, name)
			if want == nil {
				want = got
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%q: the archive with %s differs from that with -mt1", m, mt)
			}
			if err := vfs.Remove(mem, name); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestMemory checks how many goroutines fit in the memory.
func TestMemory(t *testing.T) {
	const mb = 1 << 20
	for _, c := range []struct {
		sizes             []int64
		dictionary, spare int64
		want              int
	}{
		{nil, 0, 0, 16},
		{[]int64{500 * mb}, 0, 0, 16},
		{[]int64{1, 2, 3}, 0, 0, 1},
		{[]int64{1, 2, 3}, 0, 17 * mb, 2},
		{[]int64{1, 2, 3}, 0, 33 * mb, 16},
		{[]int64{10 * mb, 10 * mb, 1}, 0, 100 * mb, 2},
		{[]int64{1, 10 * mb, 10 * mb}, 0, 90 * mb, 1},
		{[]int64{100 * mb, 100 * mb, 100 * mb}, mb, 48 * mb, 16},
	} {
		if got := fitMemory(16, c.sizes, c.dictionary, c.spare); got != c.want {
			t.Errorf("fitMemory(16, %v, %d, %d) = %d, want %d", c.sizes, c.dictionary, c.spare, got, c.want)
		}
	}
	mem := newMem(t)
	for _, d := range []string{"proc", "proc/self", "sys", "sys/fs", "sys/fs/cgroup", "sys/fs/cgroup/a", "sys/fs/cgroup/a/b"} {
		if err := mem.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	inv := invocation(mem, "/w", strings.NewReader(""), io.Discard, "rar")
	inv.Host.Procs = &applet.FileProcs{FS: mem}
	p := &program{inv: inv, o: &options{}}
	check := func(want int64) {
		t.Helper()
		if got := p.spareMemory(); got != want {
			t.Errorf("spareMemory() = %d, want %d", got, want)
		}
	}
	check(usualMemory)
	writeFile(t, mem, "proc/meminfo", []byte("MemTotal: 65536 kB\nMemAvailable:   40960 kB\n"))
	check(10 * mb)
	writeFile(t, mem, "proc/self/cgroup", []byte("0::/a/b\n"))
	writeFile(t, mem, "sys/fs/cgroup/a/b/memory.max", []byte("max\n"))
	writeFile(t, mem, "sys/fs/cgroup/a/memory.max", []byte("8388608\n"))
	writeFile(t, mem, "sys/fs/cgroup/a/memory.current", []byte("4194304\n"))
	check(mb)
	p.o.memoryLimit = 1000
	check(1000)
	threads := func(sizes []int64, opts rar.WriterOptions, want int) {
		t.Helper()
		if got := p.goroutines(sizes, &opts); got != want {
			t.Errorf("goroutines(%v, %+v) = %d, want %d", sizes, opts, got, want)
		}
	}
	inv.Host.System = &applet.FixedSystem{Usable: 16, Installed: 16}
	three := []int64{mb, mb, mb}
	threads(three, rar.WriterOptions{}, 1)
	threads(three, rar.WriterOptions{Solid: true}, min(16, usualThreads))
	p.o.memoryLimit = 0
	inv.Host.Procs = nil
	writeFile(t, mem, "sys/fs/cgroup/a/memory.max", []byte("max\n"))
	threads(three, rar.WriterOptions{}, min(16, usualThreads))
	inv.Host.System = &applet.FixedSystem{Usable: 1, Installed: 1}
	threads(three, rar.WriterOptions{}, 1)
	p.o.threads = 5
	threads(three, rar.WriterOptions{}, 5)
}

// TestFind finds text where RAR does not look, and archives in the folders
// below.
func TestFind(t *testing.T) {
	mem := newMem(t)
	writeFile(t, mem, "w/bin", []byte("\xff\xfe\x00 a Needle \xff"))
	// The match crosses the parts in which the program reads the file.
	writeFile(t, mem, "w/long", []byte(strings.Repeat("ü", 100<<10)+"NEEDLE and more"))
	if err := mem.Mkdir("w/below", 0o755); err != nil {
		t.Fatal(err)
	}
	runRar(t, mem, "/w", "", 0, "rar", "a", "below/a", "bin", "long")
	for _, args := range [][]string{{"-r", "*"}, {"-r", "a.rar"}, {"below/*.rar"}, {"below/a"}} {
		out := runRar(t, mem, "/w", "", 0, append([]string{"rar", "i=needle", "-idc"}, args...)...)
		want := "\nFound  below/a.rar / bin\n  a Needle ? \nFound  below/a.rar / long\n  " + strings.Repeat("ü", 50) + "NEEDLE and more    \nDone\n"
		if out != want {
			t.Errorf("%q writes %q, want %q", args, out, want)
		}
	}
	for n := range 9 {
		for _, c := range []struct{ pattern, text string }{{"ineedle", "x NEEDLE x"}, {"ih=6e65", "x ne x"}, {"i=ßK", "ßk"}} {
			var lines []string
			find, _ := parsePattern(c.pattern[1:])
			f := newFinder(&find, func(line string) { lines = append(lines, line) })
			for b := []byte(strings.Repeat("-", 700+n) + c.text); len(b) > 0; b = b[min(n+1, len(b)):] {
				_, _ = f.Write(b[:min(n+1, len(b))])
			}
			f.look(true)
			if len(lines) != 1 {
				t.Errorf("%q in parts of %d bytes: %d matches", c.pattern, n+1, len(lines))
			}
		}
	}
}

// TestModules checks what -mc asks of the library.
func TestModules(t *testing.T) {
	none, x86 := rar.Filter{Kind: rar.FilterNone}, rar.Filter{Kind: rar.FilterE8E9}
	for _, c := range []struct {
		args   string
		opts   rar.WriterOptions
		filter rar.Filter
		coding rar.Coding
	}{
		{"mc", rar.WriterOptions{}, rar.Filter{}, 0},
		{"mc-", rar.WriterOptions{}, none, 0},
		{"mc4d+", rar.WriterOptions{}, rar.Filter{Kind: rar.FilterDelta, Channels: 4}, 0},
		{"mc4d+", rar.WriterOptions{Solid: true}, rar.Filter{}, 0},
		{"mc4d+", rar.WriterOptions{Store: true}, rar.Filter{}, 0},
		{"mc32d+", rar.WriterOptions{}, rar.Filter{}, 0},
		{"mcd+", rar.WriterOptions{}, rar.Filter{}, 0},
		{"mc4d+ mcd-", rar.WriterOptions{}, none, 0},
		{"mce+", rar.WriterOptions{}, x86, 0},
		{"mcd- mce+", rar.WriterOptions{}, x86, 0},
		{"mce-", rar.WriterOptions{Solid: true}, none, 0},
		{"mc10:40t+", rar.WriterOptions{}, rar.Filter{}, 0},
		{"mc10:40t+", rar.WriterOptions{Format: rar.RAR29}, rar.Filter{}, rar.CodingPPMd},
		{"mc-", rar.WriterOptions{Format: rar.RAR29}, none, rar.CodingLZ},
		{"mc-", rar.WriterOptions{Format: rar.RAR20}, rar.Filter{}, 0},
	} {
		o := &options{}
		for _, a := range strings.Fields(c.args) {
			if err := o.set("rar", a); err != nil {
				t.Fatal(err)
			}
		}
		if o.setCoding(&c.opts); c.opts.Filter != c.filter || c.opts.Coding != c.coding {
			t.Errorf("-%s gives %+v and %d, want %+v and %d", c.args, c.opts.Filter, c.opts.Coding, c.filter, c.coding)
		}
	}
	for _, s := range []string{"mcq", "mc+", "mcdx+", "mcxd", "limd1x", "limt1m", "lim", "limd.", "sc", "sclu", "logx", "logfile", "mt", "mt0", "mt65", "mt4x", "oi5", "oi12", "os"} {
		if err := new(options).set("rar", s); err == nil {
			t.Errorf("-%s is no error", s)
		}
	}
}

// TestHelp checks the help of the programs.
func TestHelp(t *testing.T) {
	mem := newMem(t)
	for _, args := range [][]string{{"rar"}, {"rar", "-?"}, {"unrar"}, {"unrar", "-?"}, {"rar", "--help"}, {"unrar", "--help"}} {
		out := runRar(t, mem, "/w", "", 0, args...)
		if !strings.Contains(out, "Usage:") || strings.Contains(out, "Copyright") {
			t.Errorf("%q: %q", args, out)
		}
		if hasA := strings.Contains(out, "\n  a "); hasA != (args[0] == "rar") {
			t.Errorf("%q shows the command a: %t", args, hasA)
		}
	}
}

// TestConfig reads switches from the file .rarrc in the home folder.
func TestConfig(t *testing.T) {
	mem := newMem(t)
	writeFile(t, mem, "w/.rarrc", []byte("; a remark\nswitches=-idc -m0\nswitches_a=-idq\n"))
	runIn := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		inv := invocation(mem, "/w", strings.NewReader(""), &out, args...)
		inv.Env = applet.Environ([]string{"HOME=/w"})
		if res := Rar.Run(context.Background(), inv); res.Status != 0 {
			t.Fatalf("%q: status %d: %s", args, res.Status, out.String())
		}
		return out.String()
	}
	if out := runIn("rar", "a", "a", "t/x"); out != "" {
		t.Errorf("rar a writes %q", out)
	}
	if out := runIn("rar", "lt", "a"); strings.Contains(out, "RAR 7.30") || !strings.Contains(out, "-m0") {
		t.Errorf("rar lt writes %q", out)
	}
	if out := runIn("rar", "lt", "-cfg-", "a"); !strings.Contains(out, "RAR 7.30") {
		t.Errorf("rar lt -cfg- writes %q", out)
	}
}

// TestOwner keeps the owner of a file with -ow, and only then.
func TestOwner(t *testing.T) {
	mem := newMem(t)
	if err := vfs.Lchown(mem, "w/t/x", 1234, 4321); err != nil {
		t.Skipf("the file system has no owners: %v", err)
	}
	ids := func(name string) string {
		fi, err := fs.Stat(mem, name)
		if err != nil {
			t.Fatal(err)
		}
		st, ok := vfs.StatOf(fi)
		if !ok {
			t.Skip("the file system has no owners")
		}
		return fmt.Sprint(st.UID, ":", st.GID)
	}
	runRar(t, mem, "/w", "", 0, "rar", "a", "-ow", "a", "t/x")
	if out := runRar(t, mem, "/w", "", 0, "unrar", "lt", "a"); !strings.Contains(out, "Unix owner: #1234:#4321") {
		t.Errorf("owner: %s", out)
	}
	runRar(t, mem, "/w", "", 0, "unrar", "x", "a", "without/")
	runRar(t, mem, "/w", "", 0, "unrar", "x", "-ow", "a", "with/")
	if got := ids("w/with/t/x"); got != "1234 : 4321" && got != "1234:4321" {
		t.Errorf("with -ow, the owner is %s", got)
	}
	if got := ids("w/without/t/x"); strings.HasPrefix(got, "1234") {
		t.Errorf("without -ow, the owner is %s", got)
	}
}

// TestLoop packs folders with links to the folders above them. The walk
// ends.
func TestLoop(t *testing.T) {
	mem := newMem(t)
	for _, n := range []string{"one", "two", "d/three"} {
		if err := vfs.Symlink(mem, "/w/t", "w/t/"+n); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"t"}, {"-r", "t/*"}, {"-r", "a"}, {"t/*/*"}, {"*/a"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		var out limited
		Rar.Run(ctx, invocation(mem, "/w", strings.NewReader(""), &out, append([]string{"rar", "a", "-idq", "/a"}, args...)...))
		if ctx.Err() != nil {
			t.Fatalf("%q takes more than 20 s", args)
		}
		cancel()
		if list := runRar(t, mem, "/w", "", 0, "unrar", "lb", "/a"); !strings.Contains(list, "t/d/a\n") || strings.Count(list, "\n") > 500 {
			t.Errorf("%q stores %d files: %.300s", args, strings.Count(list, "\n"), list)
		}
		if err := mem.Remove("a.rar"); err != nil {
			t.Fatal(err)
		}
	}
}

// TestSwitchValues checks the readers of the values of switches.
func TestSwitchValues(t *testing.T) {
	at := time.Date(2020, 2, 3, 4, 5, 6, 0, time.UTC)
	for format, want := range map[string]string{
		"YYYYMMDDHHMMSS": "20200203040506", "YY-MMM": "20-Feb", "{year }YYYY": "year 2020", "DD{": "03", "HHMM": "0405",
		"WW-A": "06-1", "EEE": "034", "NNN": "007",
	} {
		if got := dateText(format, at, 7); got != want {
			t.Errorf("dateText(%q) = %q, want %q", format, got, want)
		}
	}
	for text, want := range map[string]time.Duration{"1d": 24 * time.Hour, "1h30m": 90 * time.Minute, "5s": 5 * time.Second, "": 0, "5": 0, "d": 0, "1x": 0} {
		if got, ok := parsePeriod(text); got != want || ok != (want != 0) {
			t.Errorf("parsePeriod(%q) = %v, %t, want %v", text, got, ok, want)
		}
	}
	for text, want := range map[string]int64{"5": 5000, "5b": 5, "2k": 2048, "3m": 3 << 20, "1g": 1 << 30, "x": 0, "5x": 0, "9999999999t": 0} {
		if got, ok := parseSize(text, 1000); got != want || ok != (want != 0) {
			t.Errorf("parseSize(%q) = %d, %t, want %d", text, got, ok, want)
		}
	}
	for text, want := range map[string]string{"a\n": "a\n", "\xff\xfea\x00\n\x00": "a\n", "\xfe\xff\x00a": "a", "\xef\xbb\xbfa": "a"} {
		if got := decodeText([]byte(text), charsetAuto); got != want {
			t.Errorf("decodeText(%q) = %q, want %q", text, got, want)
		}
	}
}

// TestRecordSize checks the size of a recovery record: a percentage to
// 1000. As in RAR, a number above 1000 gives a record of 200 percent.
func TestRecordSize(t *testing.T) {
	size := map[string]int{}
	for _, n := range []string{"10", "100", "200", "1000", "1001", "2000"} {
		mem := newMem(t)
		out := runRar(t, mem, "/w", "", 0, "rar", "a", "-m0", "-rr"+n, "a", "t/big")
		size[n] = len(readFile(t, mem, "w/a.rar"))
		if got, want := strings.Contains(out, "Adjusting -rr"+n+" value to 1000."), len(n) == 4 && n != "1000"; got != want {
			t.Errorf("-rr%s: %s", n, out)
		}
	}
	if size["10"] >= size["100"] || size["100"] >= size["200"] || size["200"] >= size["1000"] || size["200"] != size["1001"] || size["200"] != size["2000"] {
		t.Errorf("sizes: %v", size)
	}
}

// TestVolumePath checks the names of the volumes of a set.
func TestVolumePath(t *testing.T) {
	for _, test := range []struct {
		name   string
		format rar.Format
		step   int
		want   string
	}{
		{"a.part1.rar", rar.RAR50, 1, "a.part2.rar"},
		{"a.part09.rar", rar.RAR50, 1, "a.part10.rar"},
		{"a.part2.rar", rar.RAR29, -1, "a.part1.rar"},
		{"a.part1.sfx", rar.RAR50, 1, "a.part2.rar"},
		{"a.rar", rar.RAR20, 1, "a.r00"},
		{"a.r99", rar.RAR20, 1, "a.s00"},
		{"a.r00", rar.RAR20, -1, "a.rar"},
	} {
		if got := volumePath(test.name, test.format, test.step); got != test.want {
			t.Errorf("volumePath(%q, %v, %d) = %q, want %q", test.name, test.format, test.step, got, test.want)
		}
	}
}

// TestDiskParts checks the names on the disk.
func TestDiskParts(t *testing.T) {
	for name, want := range map[string]string{
		"a/b": "a/b", "/a": "a", "a//./b/": "a/b", "..": "", "": "", "../a": "a", "...": "...",
	} {
		if runtime.GOOS == "windows" && name == "..." {
			continue
		}
		if got := strings.Join(diskParts(name), "/"); got != want {
			t.Errorf("diskParts(%q) = %q, want %q", name, got, want)
		}
	}
}

// TestSafeTarget checks which targets a link can have.
func TestSafeTarget(t *testing.T) {
	for _, test := range []struct {
		target string
		depth  int
		want   bool
	}{
		{"a", 0, true}, {"a/b", 0, true}, {"../a", 1, true}, {"../a", 0, false}, {"/a", 5, false}, {"", 0, false},
		{"a/../b", 3, false}, {"./../a", 1, true}, {"../..", 1, false}, {"a\x00b", 0, false},
	} {
		if got := safeTarget(test.target, test.depth); got != test.want {
			t.Errorf("safeTarget(%q, %d) = %t, want %t", test.target, test.depth, got, test.want)
		}
	}
}

// FuzzRead lists, tests and changes data as an archive. No data makes the
// programs panic, takes much time or writes outside the folder.
func FuzzRead(f *testing.F) {
	for _, n := range []string{"list with facts", "list a solid archive", "list an encrypted archive", "list encrypted headers", "list links",
		"list a recovery record", "list old copies", "list with a comment", "list all of RAR 13", "list all of RAR 15", "list all of RAR 20",
		"list all of RAR 29", "list solid RAR 29", "list encrypted RAR 29", "list links and a record of RAR 29", "names that leave the folder"} {
		f.Add([]byte(fixture(f, n)[0].Data))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		if len(b) > 1<<16 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		start := time.Now()
		for _, args := range [][]string{
			{"unrar", "lt", "a.rar", "-psecret"},
			{"unrar", "x", "a.rar", "-psecret", "-y", "out/"},
			{"rar", "r", "-y", "a.rar"},
			{"rar", "d", "a.rar", "-psecret", "*a*"},
			{"rar", "rr", "a.rar", "-psecret"},
		} {
			mem := vfs.NewMem()
			for _, d := range []string{"w", "w/x", "w/x/out"} {
				if err := mem.Mkdir(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			writeFile(t, mem, "secret", []byte("secret"))
			writeFile(t, mem, "w/x/a.rar", b)
			var out limited
			command(args[0]).Run(ctx, invocation(mem, "/w/x", strings.NewReader(""), &out, args...))
			if bytes.ContainsAny(out.b, "\a\x1b") {
				t.Errorf("%q writes a control character", args)
			}
			if args[1] == "x" {
				checkSafe(t, mem, false)
			}
		}
		if d := time.Since(start); d > 20*time.Second {
			t.Errorf("%d bytes take %v", len(b), d)
		}
	})
}

// limited keeps the first bytes of an output.
type limited struct{ b []byte }

// Write keeps p when there is room.
func (l *limited) Write(p []byte) (int, error) {
	if len(l.b) < 1<<16 {
		l.b = append(l.b, p...)
	}
	return len(p), nil
}
