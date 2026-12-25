package cpio

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of cpio and compares the answers with GNU cpio.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Cpio)
}

// answer is what a run of cpio gives.
type answer struct {
	out, err string
	status   int
}

func (a answer) String() string {
	return fmt.Sprintf("stdout %q, stderr %q, status %d", a.out, a.err, a.status)
}

// cpioRun runs cpio in the folder dir of fsys, with TZ=UTC0.
func cpioRun(fsys vfs.Namespace, dir, stdin string, args ...string) answer {
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Args:   append([]string{"cpio"}, args...),
		Stdin:  strings.NewReader(stdin),
		Stdout: &stdout,
		Stderr: &stderr,
		FS:     fsys,
		Dir:    dir,
		Env:    applet.Environ([]string{"TZ=UTC0"}),
		Umask:  0o022,
		Host:   applet.SystemHost(),
		Applet: "cpio",
	}
	res := Cpio.Run(context.Background(), inv)
	return answer{stdout.String(), stderr.String(), res.Status}
}

// newMem returns a file system in memory with the empty folders w and out, and
// the file secret, which no extraction in w may change.
func newMem(t testing.TB) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMemAs(1000, 1000, nil)
	files := []applettest.File{{Path: "w", Dir: true}, {Path: "out", Dir: true}, {Path: "secret", Data: "secret\n"}}
	if err := applettest.MakeTree(mem, ".", files, 0o022); err != nil {
		t.Fatal(err)
	}
	return mem
}

// tree describes each file under dir of fsys, one on a line: the name, the
// mode, the number of links, the data or the text of a link, and the time in
// seconds when times is true. A folder shows no number of links.
func tree(t testing.TB, fsys fs.FS, dir string, times bool) string {
	t.Helper()
	var b strings.Builder
	err := fs.WalkDir(fsys, dir, func(p string, _ fs.DirEntry, err error) error {
		if err != nil || p == dir {
			return err
		}
		fi, err := fs.Lstat(fsys, p)
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(p, dir+"/")
		fmt.Fprintf(&b, "%s %v", name, fi.Mode())
		switch {
		case fi.Mode().IsRegular():
			_, nlink, _ := vfs.FileID(fi)
			data, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			fmt.Fprintf(&b, " %d %q", nlink, data)
		case fi.Mode()&fs.ModeSymlink != 0:
			target, err := fs.ReadLink(fsys, p)
			if err != nil {
				return err
			}
			fmt.Fprintf(&b, " -> %s", target)
		}
		if times {
			fmt.Fprintf(&b, " %d", fi.ModTime().Unix())
		}
		b.WriteByte('\n')
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// entry is a file of an archive that a test makes. data is the data of the
// file or the text of the link.
type entry struct {
	h    header
	data string
}

// file, link and folder return entries with the time old.
func file(name, data string) entry {
	return entry{header{name: name, mode: typeFile | 0o644, nlink: 1, mtime: old}, data}
}

func link(name, target string) entry {
	return entry{header{name: name, mode: typeLink | 0o777, nlink: 1, mtime: old}, target}
}

func folder(name string, mode uint32) entry {
	return entry{header{name: name, mode: typeDir | mode, nlink: 2, mtime: old}, ""}
}

// hard returns a hard link of tar.
func hard(name, target string) entry {
	return entry{header{name: name, mode: typeFile | 0o644, mtime: old, link: target, hard: true}, ""}
}

// old is the time of the files of the tests.
const old = 86400

// pack returns the archive of entries in the format f.
func pack(t testing.TB, f format, entries ...entry) string {
	t.Helper()
	var b []byte
	for _, e := range entries {
		h := e.h
		if f.isTar() && h.kind() == typeLink {
			h.link, e.data = e.data, ""
		}
		h.size = int64(len(e.data))
		if f == formatCRC && h.kind() == typeFile {
			for _, c := range []byte(e.data) {
				h.check += uint32(c)
			}
		}
		head, err := h.encode(f)
		if err != nil {
			t.Fatal(err)
		}
		b = append(append(b, head...), e.data...)
		b = append(b, make([]byte, pad(h.size, f.align()))...)
	}
	if f.isTar() {
		return string(append(b, make([]byte, 2*tarBlock)...))
	}
	head, err := (&header{name: trailer, nlink: 1}).encode(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(append(b, head...))
}

// formats returns the name of each format that cpio writes.
func formats() map[string]format {
	return map[string]format{
		"bin": formatBin, "odc": formatODC, "newc": formatNewc, "crc": formatCRC,
		"ustar": formatUstar, "tar": formatTar, "hpbin": formatHPBin, "hpodc": formatHPODC,
	}
}

// TestSafe checks that an extraction never writes outside its folder, in each
// format, and without a flag, with -u and with --no-absolute-filenames.
func TestSafe(t *testing.T) {
	entries := []entry{
		file("/abs", "a"), file("../up", "evil"), file("d/../../up", "evil"), file("..", "evil"), file("//../../secret", "evil"),
		link("l", "../out"), file("l/x", "evil"), folder("l/d", 0o700),
		link("s", "../secret"), file("s", "evil"),
		folder("q", 0o500), link("q", "../out"),
		file("ok", "ok"),
	}
	links := []entry{
		hard("h", "../secret"), hard("h2", "/secret"), link("k", "../secret"), hard("k2", "k"), file("k2/x", "evil"), file("k2", "evil"),
	}
	for name, f := range formats() {
		in := entries
		if f.isTar() {
			in = append(slices.Clone(entries), links...)
		}
		in = append(slices.Clone(in), file("last", "last"))
		for _, args := range [][]string{{"-id"}, {"-idum"}, {"-idv", "--no-absolute-filenames"}, {"-idu", "--sparse"}} {
			mem := newMem(t)
			before := tree(t, mem, "out", true)
			got := cpioRun(mem, "/w", pack(t, f, in...), args...)
			if got.status != statusFail || !strings.Contains(got.err, "cpio: ../up: Member name contains '..'\n") {
				t.Errorf("%s %v: status %d, stderr %q", name, args, got.status, got.err)
			}
			if after := tree(t, mem, "out", true); after != before {
				t.Errorf("%s %v: out holds %q", name, args, after)
			}
			if b, err := fs.ReadFile(mem, "secret"); err != nil || string(b) != "secret\n" {
				t.Errorf("%s %v: secret holds %q, %v", name, args, b, err)
			}
			if fi, err := fs.Stat(mem, "secret"); err != nil || fi.Mode() != 0o644 {
				t.Errorf("%s %v: secret has the mode %v, %v", name, args, fi.Mode(), err)
			}
			if _, err := fs.Lstat(mem, "up"); err == nil {
				t.Errorf("%s %v: up exists", name, args)
			}
			for p, want := range map[string]string{"w/abs": "a", "w/ok": "ok", "w/last": "last"} {
				if b, err := fs.ReadFile(mem, p); err != nil || string(b) != want {
					t.Errorf("%s %v: %s holds %q, %v", name, args, p, b, err)
				}
			}
			if target, err := fs.ReadLink(mem, "w/l"); err != nil || target != "../out" {
				t.Errorf("%s %v: l is a link to %q, %v", name, args, target, err)
			}
		}
	}
}

// TestAbsolute checks that --absolute-filenames keeps a name, and that no file
// goes through a link of the archive then either.
func TestAbsolute(t *testing.T) {
	mem := newMem(t)
	in := pack(t, formatNewc, file("/out/a", "a"), file("../out/b", "b"), link("l", "../out"), file("l/x", "evil"))
	if got := cpioRun(mem, "/w", in, "-id", "--absolute-filenames"); got.status != statusFail {
		t.Errorf("status %d, stderr %q", got.status, got.err)
	}
	want := "a -rw-r--r-- 1 \"a\"\nb -rw-r--r-- 1 \"b\"\n"
	if got := tree(t, mem, "out", false); got != want {
		t.Errorf("out holds %q, want %q", got, want)
	}
}

// TestLimits checks that cpio leaves out a name and a link that are too long,
// and that a length that the archive does not hold takes no memory.
func TestLimits(t *testing.T) {
	long := strings.Repeat("a", nameLimit)
	for _, f := range []format{formatNewc, formatODC} {
		mem := newMem(t)
		got := cpioRun(mem, "/w", pack(t, f, file(long, "x"), link("l", long+"a"), file("b", "b")), "-idv")
		want := fmt.Sprintf("cpio: malformed header: file name of %d bytes is too long\ncpio: l: symbolic link too long\nb\n", nameLimit+1)
		if got.status != statusFail || !strings.HasPrefix(got.err, want) {
			t.Errorf("status %d, stderr %q, want %q", got.status, got.err, want)
		}
		if got := tree(t, mem, "w", false); got != "b -rw-r--r-- 1 \"b\"\n" {
			t.Errorf("w holds %q", got)
		}
	}
	for _, field := range []int{6, 11} {
		b := []byte(pack(t, formatNewc, link("l", "x")))
		copy(b[6+8*field:], "FFFFFFFF")
		if got := cpioRun(newMem(t), "/w", string(b), "-id"); got.status != statusFail || got.err != "cpio: premature end of file\n" {
			t.Errorf("field %d: status %d, stderr %q", field, got.status, got.err)
		}
	}
}

// TestNameEnd checks that cpio leaves out a file whose name has no NUL at its
// end, and reads the next one. The reference loses its place there.
func TestNameEnd(t *testing.T) {
	b := []byte(pack(t, formatNewc, file("a", "x"), file("b", "y")))
	b[111] = 'z'
	got := cpioRun(newMem(t), "/w", string(b), "-t")
	want := answer{"b\n", "cpio: malformed header: file name is not nul-terminated\n1 block\n", 0}
	if got != want {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestTimes checks that -m gives the files, the links and the folders that an
// extraction delays their times.
func TestTimes(t *testing.T) {
	mem := newMem(t)
	in := pack(t, formatNewc, folder("d", 0o555), file("d/a", "a"), link("d/l", "a"), file("e/b", "b"), link("e/l", "b"), folder("e", 0o755))
	if got := cpioRun(mem, "/w", in, "-idm", "--quiet"); got != (answer{}) {
		t.Fatalf("got %v", got)
	}
	want := "d dr-xr-xr-x 86400\nd/a -rw-r--r-- 1 \"a\" 86400\nd/l Lrwxrwxrwx -> a 86400\n" +
		"e drwxr-xr-x 86400\ne/b -rw-r--r-- 1 \"b\" 86400\ne/l Lrwxrwxrwx -> b 86400\n"
	if got := tree(t, mem, "w", true); got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
}

// TestLinkToLink checks that a hard link to a symbolic link of the archive is
// that symbolic link, and not the empty file that held its place.
func TestLinkToLink(t *testing.T) {
	mem := newMem(t)
	if got := cpioRun(mem, "/w", pack(t, formatUstar, link("l", "x"), hard("m", "l")), "-i", "--quiet"); got != (answer{}) {
		t.Fatalf("got %v", got)
	}
	if got, want := tree(t, mem, "w", false), "l Lrwxrwxrwx -> x\nm Lrwxrwxrwx -> x\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// rootUsers gives the IDs of root.
type rootUsers struct {
	applet.Users
}

func (rootUsers) IDs() (applet.IDs, error) { return applet.IDs{}, nil }

// TestOwner checks that root gives each file its owner and keeps its
// set-user-ID bit, that -R names another owner, and that --no-preserve-owner
// keeps the owner of the process.
func TestOwner(t *testing.T) {
	e := file("a", "a")
	e.h.uid, e.h.gid, e.h.mode = 5, 6, typeFile|0o4755
	for _, test := range []struct {
		args     []string
		uid, gid int
	}{
		{[]string{"-i"}, 5, 6},
		{[]string{"-iR", "7"}, 7, 6},
		{[]string{"-iR", ":8"}, 5, 8},
		{[]string{"-iR", "7.8"}, 7, 8},
		{[]string{"-i", "--no-preserve-owner"}, 0, 0},
	} {
		mem := vfs.NewMemAs(0, 0, nil)
		if err := mem.Mkdir("w", 0o755); err != nil {
			t.Fatal(err)
		}
		inv := &applet.Invocation{
			Args: append([]string{"cpio", "--quiet"}, test.args...), Stdin: strings.NewReader(pack(t, formatNewc, e)),
			Stdout: new(strings.Builder), Stderr: new(strings.Builder), FS: mem, Dir: "/w", Applet: "cpio",
		}
		inv.Host.Users = rootUsers{applettest.Users()}
		if res := Cpio.Run(context.Background(), inv); res.Status != 0 {
			t.Errorf("%v: status %d, %v", test.args, res.Status, inv.Stderr)
		}
		fi, err := fs.Stat(mem, "w/a")
		if err != nil {
			t.Fatal(err)
		}
		st, _ := vfs.StatOf(fi)
		if st.UID != test.uid || st.GID != test.gid || fi.Mode() != fs.ModeSetuid|0o755 {
			t.Errorf("%v: owner %d:%d, mode %v", test.args, st.UID, st.GID, fi.Mode())
		}
	}
}

// TestRemote checks that cpio refuses an archive of another host.
func TestRemote(t *testing.T) {
	for _, args := range [][]string{{"-iF", "host:a"}, {"-tI", "u@host:/a"}, {"-oO", "host:a"}, {"-oAF", "host:a"}} {
		got := cpioRun(newMem(t), "/w", "", args...)
		if got.status != statusFail || !strings.Contains(got.err, "an archive of another host is not supported") {
			t.Errorf("%v: got %v", args, got)
		}
	}
}

// TestRename checks that -r reads the new names from the terminal, and that an
// empty answer leaves a file out.
func TestRename(t *testing.T) {
	mem := newMem(t)
	if err := applettest.MakeTree(mem, ".", []applettest.File{{Path: "dev", Dir: true}, {Path: "dev/tty", Data: "new\n\n../b\n"}}, 0o022); err != nil {
		t.Fatal(err)
	}
	got := cpioRun(mem, "/w", pack(t, formatNewc, file("a", "a"), file("b", "b"), file("c", "c")), "-ir", "--quiet")
	want := answer{"", "rename a -> rename b -> rename c -> cpio: ../b: Member name contains '..'\n", statusFail}
	if got != want {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := tree(t, mem, "w", false); got != "new -rw-r--r-- 1 \"a\"\n" {
		t.Errorf("w holds %q", got)
	}
}

// TestPassSame checks that -pu does not lose a file that it copies to itself.
func TestPassSame(t *testing.T) {
	mem := newMem(t)
	if err := applettest.MakeTree(mem, "w", []applettest.File{{Path: "a", Data: "a\n"}}, 0o022); err != nil {
		t.Fatal(err)
	}
	want := answer{"", "cpio: a and ./a are the same file\n0 blocks\n", statusFail}
	if got := cpioRun(mem, "/w", "a\n", "-pu", "."); got != want {
		t.Errorf("got %v, want %v", got, want)
	}
	if b, err := fs.ReadFile(mem, "w/a"); err != nil || string(b) != "a\n" {
		t.Errorf("a holds %q, %v", b, err)
	}
}

// sourceFiles returns the files of source that have one name.
func sourceFiles() []applettest.File {
	return []applettest.File{
		{Path: "a", Data: "hello\n"},
		{Path: "d", Dir: true},
		{Path: "d/b", Data: strings.Repeat("x", 5001), Mode: "755"},
		{Path: "d/e", Dir: true, Mode: "555"},
		{Path: "l", Link: "d/b"},
	}
}

// source makes a tree of files of each kind in the folder w of mem, with a file
// of three names.
func source(t *testing.T) *vfs.Mem {
	t.Helper()
	mem := newMem(t)
	if err := applettest.MakeTree(mem, "w", sourceFiles(), 0o022); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"w/d/c", "w/z"} {
		if err := mem.Link("w/d/b", name); err != nil {
			t.Fatal(err)
		}
	}
	if err := mem.Mkfifo("w/p", 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a", "d/b", "d/e", "p", "l"} {
		if err := mem.Chtimes("w/"+name, time.Unix(old, 0), time.Unix(old, 0), false); err != nil {
			t.Fatal(err)
		}
	}
	return mem
}

// names lists the files of source for the standard input of -o and -p.
const names = "a\nd\nd/b\nd/c\nd/e\nl\np\nz\n"

// TestRoundTrip stores a tree in each format, extracts it, and compares the
// two trees. It also appends to the archive.
func TestRoundTrip(t *testing.T) {
	for name, f := range formats() {
		mem := source(t)
		first, rest := "a\nd\nd/b\n", "d/c\nd/e\nl\np\nz\n"
		if f.isNew() {
			// The names of a file must come in one run to share the data.
			first, rest = "a\nd\n", "d/b\nd/c\nd/e\nl\np\nz\n"
		}
		if f == formatTar {
			rest = strings.Replace(rest, "p\n", "", 1)
			if err := mem.Remove("w/p"); err != nil {
				t.Fatal(err)
			}
		}
		if got := cpioRun(mem, "/w", first, "-o", "--quiet", "-H", name, "-O", "../x"); got != (answer{}) {
			t.Fatalf("%s: -o: %v", name, got)
		}
		if got := cpioRun(mem, "/w", rest, "-oA", "--quiet", "-H", name, "-F", "../x"); got != (answer{}) {
			t.Fatalf("%s: -oA: %v", name, got)
		}
		if got := cpioRun(mem, "/out", "", "-idm", "--quiet", "-F", "../x"); got != (answer{}) {
			t.Errorf("%s: -i: %v", name, got)
		}
		want := tree(t, mem, "w", false)
		if f.isTar() {
			// The appended part of a tar archive holds a file of its own.
			want = strings.NewReplacer("d/b -rwxr-xr-x 3", "d/b -rwxr-xr-x 1", "d/c -rwxr-xr-x 3", "d/c -rwxr-xr-x 2", "z -rwxr-xr-x 3", "z -rwxr-xr-x 2").Replace(want)
		}
		if got := tree(t, mem, "out", false); got != want {
			t.Errorf("%s: got\n%swant\n%s", name, got, want)
		}
	}
}

// TestPass copies a tree with -p and with -pl, and compares the two trees.
func TestPass(t *testing.T) {
	mem := source(t)
	want := tree(t, mem, "w", false)
	if got := cpioRun(mem, "/w", names, "-pdm", "../out"); got != (answer{"", "10 blocks\n", 0}) {
		t.Errorf("-p: %v", got)
	}
	if got := tree(t, mem, "out", false); got != want {
		t.Errorf("-p: got\n%swant\n%s", got, want)
	}
	if got := cpioRun(mem, "/w", "a\n", "-pdlv", "../out/new"); got != (answer{"", "cpio: a linked to ../out/new/a\n../out/new/a\n0 blocks\n", 0}) {
		t.Errorf("-pl: %v", got)
	}
	a, err1 := fs.Stat(mem, "w/a")
	b, err2 := fs.Stat(mem, "out/new/a")
	if err1 != nil || err2 != nil || !vfs.SameFile(a, b) {
		t.Error("-pl: a and out/new/a are not one file")
	}
}

// TestReference stores a tree on the disk with the applet and with GNU cpio,
// and compares the bytes of the two archives. Then each of the two extracts
// the archive of the other.
func TestReference(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the case compares with GNU cpio on Linux")
	}
	if out, _, _ := applettest.Reference(t, nil, "cpio", "--version"); !bytes.HasPrefix(out, []byte("cpio (GNU cpio) 2.15")) {
		t.Skip("cpio on PATH is not GNU cpio 2.15")
	}
	// Debian and Ubuntu patch cpio to write each name between quotes, and to
	// end an archive in another way.
	if _, errText, _ := applettest.Reference(t, []byte("cpio.go\n"), "cpio", "-ov"); !strings.HasPrefix(errText, "cpio.go\n") {
		t.Skipf("cpio on PATH is not as GNU released it: cpio -ov writes %q", errText)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	fsys, rel, err := (&applet.Invocation{FS: vfs.OS(), Dir: dir}).Resolve("src")
	if err != nil {
		t.Fatal(err)
	}
	if err := vfs.Mkdir(fsys, rel, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := applettest.MakeTree(fsys, rel, sourceFiles(), 0o022); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"d/c", "z"} {
		if err := os.Link(filepath.Join(src, "d/b"), filepath.Join(src, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := vfs.Mknod(fsys, rel+"/p", fs.ModeSocket|0o700, 0); err != nil {
		t.Fatal(err)
	}
	srcFS := os.DirFS(dir)
	want := tree(t, srcFS, "src", false)
	in := names + "./a\n./d/\nnope\n/dev/null\n"
	for name, f := range formats() {
		for _, flags := range [][]string{{"-ov"}, {"-o", "--reproducible"}, {"-oB", "-R", "1:2"}, {"-oL"}, {"-oV", "-W", "all"}} {
			args := append(slices.Clone(flags), "-H", name)
			got := cpioRun(vfs.OS(), src, in, args...)
			out, stderr, status := applettest.Reference(t, []byte(in), append([]string{"cpio", "-D", src}, args...)...)
			if got != (answer{string(out), stderr, status}) {
				t.Errorf("%s %v: got %d bytes, %q, %d, want %d bytes, %q, %d", name, args, len(got.out), got.err, got.status, len(out), stderr, status)
			}
		}
		in := names
		if f.isTar() {
			in = strings.Replace(names, "p\n", "", 1)
		}
		archive := cpioRun(vfs.OS(), src, in, "-o", "-H", name).out
		ours, theirs := filepath.Join(dir, name), filepath.Join(dir, name+".ref")
		for _, d := range []string{ours, theirs} {
			if err := os.Mkdir(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if got := cpioRun(vfs.OS(), ours, archive, "-idm", "--quiet"); got != (answer{}) {
			t.Errorf("%s: -i: %v", name, got)
		}
		if _, stderr, status := applettest.Reference(t, []byte(archive), "cpio", "-idm", "--quiet", "-D", theirs); stderr != "" || status != 0 {
			t.Errorf("%s: -i of the reference: %q, %d", name, stderr, status)
		}
		want := want
		if f.isTar() {
			want = strings.Replace(want, "p Srwx------\n", "", 1)
		}
		if got := tree(t, srcFS, name, false); got != want {
			t.Errorf("%s: got\n%swant\n%s", name, got, want)
		}
		if got, want := tree(t, srcFS, name, true), tree(t, srcFS, name+".ref", true); got != want {
			t.Errorf("%s: got\n%sthe reference gives\n%s", name, got, want)
		}
	}
}

// FuzzRead extracts damaged archives. The run must end without a panic, and
// must not change a file outside its folder.
func FuzzRead(f *testing.F) {
	for _, format := range formats() {
		in := []entry{file("a", "x"), folder("d", 0o555), file("d/b", "yy"), link("l", "../out"), file("l/x", "z"), file("../up", "w")}
		if format.isTar() {
			in = append(in, hard("h", "a"), hard("i", "l"))
		} else {
			first, second := file("h", ""), file("i", "data")
			first.h.nlink, second.h.nlink, first.h.ino, second.h.ino = 2, 2, 7, 7
			in = append(in, first, second)
		}
		f.Add([]byte(pack(f, format, in...)))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<16 {
			return
		}
		mem := newMem(t)
		for _, args := range [][]string{{"-tv"}, {"-idm"}, {"-idu", "--sparse"}} {
			_ = cpioRun(mem, "/w", string(data), args...)
		}
		entries, err := fs.ReadDir(mem, ".")
		if err != nil || len(entries) != 3 {
			t.Fatalf("the root holds %v, %v", entries, err)
		}
		if got := tree(t, mem, "out", false); got != "" {
			t.Fatalf("out holds %q", got)
		}
		if b, err := fs.ReadFile(mem, "secret"); err != nil || string(b) != "secret\n" {
			t.Fatalf("secret holds %q, %v", b, err)
		}
	})
}

// TestTerminalNames checks that a name of an archive sends no control
// character to a terminal, and that a pipe gets the name as it is.
func TestTerminalNames(t *testing.T) {
	const name = "a\x1b[31m\nb"
	made, err := applettest.Run(Cpio, &applettest.Case{
		Args: []string{"cpio", "-o0", "--quiet"}, Stdin: name + "\x00",
		Files: []applettest.File{{Path: name, Data: "x"}},
	})
	if err != nil || made.Status != 0 {
		t.Fatalf("cpio -o = %+v, %v", made, err)
	}
	tests := []struct {
		args     []string
		terminal *applettest.Terminal
		want     string
	}{
		{[]string{"-t"}, nil, name + "\n"},
		{[]string{"-t"}, &applettest.Terminal{Stdout: true}, `a\033[31m\nb` + "\n"},
		{[]string{"-tv"}, &applettest.Terminal{Stdout: true}, `a\033[31m\nb` + "\n"},
		{[]string{"-iv"}, &applettest.Terminal{Stdout: true, Stderr: true}, `a\033[31m\nb` + "\n"},
	}
	for _, tt := range tests {
		got, err := applettest.Run(Cpio, &applettest.Case{
			Args: append([]string{"cpio", "--quiet"}, tt.args...), Stdin: made.Stdout, Terminal: tt.terminal,
		})
		if err != nil {
			t.Fatal(err)
		}
		if out := got.Stdout; !strings.HasSuffix(out, tt.want) || tt.terminal != nil && strings.Contains(out, "\x1b") {
			t.Errorf("cpio %q = %q, want the end %q", tt.args, out, tt.want)
		}
	}
}
