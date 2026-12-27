package lzop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/lzo"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of lzop, unlzop and lzopcat and compares the
// answers with lzop 1.04.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Lzop)
	applettest.Golden(t, Unlzop)
	applettest.Golden(t, Lzopcat)
}

// refVersion is the first line of the version of the reference.
const refVersion = "lzop 1.04"

// needReference skips t when the program lzop on PATH is not lzop 1.04.
func needReference(t *testing.T) {
	t.Helper()
	out, _, _ := applettest.Reference(t, nil, "lzop", "--version")
	if line, _, _ := strings.Cut(string(out), "\n"); line != refVersion {
		t.Skipf("lzop on PATH is %q, and not %s", line, refVersion)
	}
}

// codec returns the command lines of the round trip with the flags flags.
func codec(flags ...string) applettest.Codec {
	pack := append([]string{"lzop", "-c"}, flags...)
	unpack := []string{"lzop", "-dc"}
	return applettest.Codec{Compress: pack, Decompress: unpack, RefCompress: pack, RefDecompress: unpack}
}

// TestRoundTrip checks that lzop decompresses what the applet compresses,
// and the other way, for each level, each checksum and some filters (D63).
func TestRoundTrip(t *testing.T) {
	needReference(t)
	data := applettest.Inputs(300_000)
	for level := 1; level <= 9; level++ {
		applettest.RoundTrip(t, Lzop, codec(fmt.Sprintf("-%d", level)), data)
	}
	for _, flags := range []string{"-F", "-CC", "--crc32 -CC", "--filter=1 -CC", "-9 --filter=4", "--filter=16"} {
		applettest.RoundTrip(t, Lzop, codec(strings.Fields(flags)...), data)
	}
}

// TestBlockSizes does the round trip with sizes around the end of a block, of
// data that repeats and of data that does not.
func TestBlockSizes(t *testing.T) {
	needReference(t)
	in := applettest.Inputs(2*lzo.BlockSize + 1)
	var data [][]byte
	for _, n := range []int{lzo.BlockSize - 1, lzo.BlockSize, lzo.BlockSize + 1, 2 * lzo.BlockSize, 2*lzo.BlockSize + 1} {
		data = append(data, in[2][:n], in[4][:n])
	}
	for _, level := range []string{"-1", "-3", "-7"} {
		applettest.RoundTrip(t, Lzop, codec(level), data)
	}
}

// damage changes some bytes of b, and can cut it.
func damage(r *rand.Rand, b []byte) []byte {
	b = bytes.Clone(b)
	for range 1 + r.IntN(3) {
		i := r.IntN(len(b))
		switch r.IntN(8) {
		case 0:
			b = b[:i+1]
		case 1:
			b = append(b[:i+1], b[i:]...)
		case 2, 3:
			b[i] = byte(r.IntN(33))
		default:
			b[i] = byte(r.Uint32())
		}
	}
	return b
}

// TestDamage gives lzop and the applet the same damaged files. What one of
// them reads, the other reads to the same bytes and with the same status.
func TestDamage(t *testing.T) {
	needReference(t)
	files := 400
	if testing.Short() {
		files = 40
	}
	r := rand.New(rand.NewPCG(3, 4))
	in := []byte(strings.Repeat("a line of text, and a line of text\n", 9) + "0123456789 a line 0123456789")
	for i := range files {
		// Without checksums the blocks show how each decoder reads the
		// stream, and the damage starts after the header.
		h := lzo.Header{Flags: lzo.SystemUnix, Name: "n", Mode: 0o100644, ModTime: 1}
		level := []int{1, 3, 7}[i%3]
		h.SetLevel(level)
		var b bytes.Buffer
		e := lzo.NewEncoder(&b, level)
		if err := errors.Join(e.Header(&h), e.Block(bytes.Clone(in)), e.Block([]byte("more")), e.End()); err != nil {
			t.Fatal(err)
		}
		head := len(h.Append(nil))
		file := append(bytes.Clone(b.Bytes()[:head]), damage(r, b.Bytes()[head:])...)
		want, text, status := applettest.Reference(t, file, "lzop", "-dcq")
		a, err := applettest.Run(Lzop, &applettest.Case{Name: "damage", Args: []string{"lzop", "-dcq"}, Stdin: string(file)})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, "recompile lzop") {
			// The block is above the size that lzop reads.
			continue
		}
		if a.Status != status || a.Stdout != string(want) {
			t.Errorf("file %d, %x: the applet gives %d bytes, %d and %q, and lzop %d bytes, %d and %q",
				i, file[head:], len(a.Stdout), a.Status, a.Stderr, len(want), status, text)
		}
	}
}

// member returns a file of one member with the header h and the data in.
func member(t testing.TB, h lzo.Header, in string) []byte {
	t.Helper()
	var b bytes.Buffer
	h.Flags |= lzo.SystemUnix | lzo.AdlerData
	h.SetLevel(lzo.LevelDefault)
	e := lzo.NewEncoder(&b, lzo.LevelDefault)
	if err := errors.Join(e.Header(&h), e.Block([]byte(in)), e.End()); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// tree is a file system in memory for the tests that look at times.
type tree struct {
	t   *testing.T
	mem *vfs.Mem
}

// before is the time of the files of a tree.
var before = time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)

// newTree returns a tree with the files in files.
func newTree(t *testing.T, files map[string]string) *tree {
	t.Helper()
	tr := &tree{t: t, mem: vfs.NewMemAs(1000, 1001, nil)}
	if err := tr.mem.Mkdir("w", 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range files {
		if err := applettest.MakeTree(tr.mem, "w", []applettest.File{{Path: name, Data: data, Mode: "640"}}, 0o022); err != nil {
			t.Fatal(err)
		}
		if err := tr.mem.Chtimes("w/"+name, before, before, true); err != nil {
			t.Fatal(err)
		}
	}
	return tr
}

// run runs lzop with the words of args, and returns its output, its messages
// and its status.
func (tr *tree) run(args string, stdin []byte) (string, string, int) {
	tr.t.Helper()
	var stdout, stderr bytes.Buffer
	inv := &applet.Invocation{
		Applet: "lzop", Args: append([]string{"lzop"}, strings.Fields(args)...),
		Stdin: bytes.NewReader(stdin), Stdout: &stdout, Stderr: &stderr,
		FS: tr.mem, Dir: "/w", Umask: 0o022, Env: applet.Environ{"TZ=UTC0"},
	}
	res := Lzop.Run(context.Background(), inv)
	return stdout.String(), stderr.String(), res.Status
}

// info returns the information of the file name.
func (tr *tree) info(name string) fs.FileInfo {
	tr.t.Helper()
	fi, err := fs.Stat(tr.mem, "w/"+name)
	if err != nil {
		tr.t.Fatal(err)
	}
	return fi
}

// TestTimes checks the time and the mode of each output.
func TestTimes(t *testing.T) {
	stored := time.Unix(1_000_000_000, 0)
	file := string(member(t, lzo.Header{Name: "n", Mode: 0o107755, ModTime: stored.Unix()}, "hello\n"))
	none := string(member(t, lzo.Header{Name: "n"}, "hello\n"))
	late := string(member(t, lzo.Header{Name: "n", ModTime: 1 << 60}, "hello\n"))
	for _, test := range []struct {
		args, out string
		// want is the time, or zero for the time of the run.
		want time.Time
		mode fs.FileMode
	}{
		{"a", "a.lzo", before, 0o640},
		{"-o z a", "z", before, 0o640},
		{"-o z a b", "z", time.Time{}, 0o640},
		// The applet does not take the bits for setuid, setgid and the
		// sticky bit from a file.
		{"-d c.lzo", "c", stored, 0o755},
		{"-d --no-time c.lzo", "c", before, 0o755},
		{"-d --no-mode c.lzo", "c", stored, 0o640},
		{"-d none.lzo", "none", before, 0o640},
		{"-d late.lzo", "late", time.Time{}, 0o640},
		{"-do z c.lzo", "z", stored, 0o755},
		{"-do z c.lzo none.lzo", "z", time.Time{}, 0o640},
		{"-xp", "n", stored, 0o755},
		{"-do z", "z", time.Time{}, 0o644},
	} {
		tr := newTree(t, map[string]string{"a": "hello\n", "b": "hi\n", "c.lzo": file, "none.lzo": none, "late.lzo": late})
		if _, text, status := tr.run(test.args, []byte(file)); status != 0 || text != "" {
			t.Errorf("%s: status %d, %q", test.args, status, text)
			continue
		}
		fi := tr.info(test.out)
		if fi.Mode() != test.mode {
			t.Errorf("%s: the mode is %v, want %v", test.args, fi.Mode(), test.mode)
		}
		if got := fi.ModTime(); !test.want.IsZero() && !got.Equal(test.want) || test.want.IsZero() && time.Since(got).Abs() > time.Hour {
			t.Errorf("%s: the time is %v, want %v", test.args, got, test.want)
		}
	}
}

// TestLs checks --ls, whose rows show the owner of the file and the year of an
// old one.
func TestLs(t *testing.T) {
	now := time.Now().UTC()
	hour := now.Add(-time.Hour)
	tr := newTree(t, map[string]string{
		"a.lzo": string(member(t, lzo.Header{Name: "a", Mode: 0o100755, ModTime: before.Unix()}, "hello\n")),
		"b.lzo": string(member(t, lzo.Header{Name: "b", Mode: 0o102640, ModTime: hour.Unix()}, "hi\n")),
	})
	recent := hour.Format("Jan _2 15:04")
	for _, test := range []struct{ args, want string }{
		{"--ls a.lzo b.lzo", "-rwxr-xr-x   1 1000     1001            6 Jan  2  2024 a\n-rw-r-S---   1 1000     1001            3 " + recent + " b\n"},
		{"--ls=FGQ a.lzo b.lzo", "-rwxr-xr-x   1 1000            6 Jan  2  2024 \"a\"*\n-rw-r-S---   1 1000            3 " + recent + " \"b\"\n"},
	} {
		if out, text, status := tr.run(test.args, nil); out != test.want || status != 0 {
			t.Errorf("%s: %q, %q, %d, want %q", test.args, out, text, status, test.want)
		}
	}
}

// TestOwnWords checks the answers that differ from those of lzop.
func TestOwnWords(t *testing.T) {
	good := member(t, lzo.Header{Name: "n"}, "hello\n")
	bad := bytes.Clone(good)
	bad[len(bad)-5] ^= 1
	files := map[string]string{
		"a": "hello\n", "c.lzo": string(good), "bad.lzo": string(bad), "cut.lzo": string(good[:len(good)-2]),
		"filter.lzo": string(member(t, lzo.Header{Name: "n", Flags: lzo.Filtered, Filter: 17}, "hello\n")),
	}
	for _, test := range []struct {
		args, stdout, stderr string
		status               int
	}{
		{"--help", "--decompress", "", 0},
		{"--version", "applet lzop", "", 0},
		{"-L", "It follows lzop 1.04.", "", 0},
		{"-I", "", "lzop: the system information (-I) is not supported\n", 1},
		{"--bogus", "", "lzop: unrecognized option '--bogus'\nUsage: lzop [-dxtl", 1},
		{"--c a", "", "lzop: option '--c' is ambiguous (could be '--checksum' or '--crc32')\n", 1},
		{"-c -o z a", "", "lzop: cannot use both '-c' and '-o'\n", 1},
		{"-cU a", "", "lzop: both '-c' and '-U' given (use '-f' to force)\n", 1},
		{"-S.x.y a", "", "lzop: invalid suffix '.x.y'\n", 1},
		{"-pa a", "", "lzop: a: invalid path - must be a directory\n", 1},
		{"-pno a", "", "lzop: no: invalid path: No such file or directory\n", 1},
		{"-T65 a", "", "lzop: invalid number of threads: 65\n", 1},
		{"--filter=17 a", "", "lzop: invalid filter: 17\n", 1},
		{"--ls=X c.lzo", "", "lzop: invalid '--ls' flags: 'X'\n", 1},
		{"--no-stdin", "", "lzop: nothing to do !\n", 1},
		// lzop counts the file that fails too.
		{"-tv bad.lzo c.lzo", "", " FAILED\ntesting c.lzo OK\n1 file was successfully tested\n", 1},
		// lzop writes a stale error of the system.
		{"-dc", "", "lzop: unexpected end of file: <stdin>\n", 1},
		// lzop names no file, and ends the run.
		{"-t filter.lzo c.lzo", "", "lzop: filter.lzo: Invalid filter\n FAILED\ntesting c.lzo OK\n", 1},
	} {
		out, text, status := newTree(t, files).run(test.args, []byte(files["cut.lzo"]))
		if status != test.status || !strings.Contains(out, test.stdout) || !strings.Contains(text, test.stderr) {
			t.Errorf("%s: status %d, %q and %q, want %d, %q and %q", test.args, status, out, text, test.status, test.stdout, test.stderr)
		}
	}
}

// TestFilterChecksums checks that -CC with a filter writes a file that lzop can
// read, with the checksum of the data only.
func TestFilterChecksums(t *testing.T) {
	for args, want := range map[string]uint32{
		"-CC --filter=1": lzo.AdlerData, "-CC --crc32 --filter=1": lzo.CRCData, "-CC": lzo.AdlerData | lzo.AdlerPacked,
	} {
		out, text, status := newTree(t, nil).run(args, []byte("hello\n"))
		if status != 0 || text != "" {
			t.Fatalf("%s: status %d, %q", args, status, text)
		}
		h, err := lzo.NewDecoder(strings.NewReader(out)).Next()
		if err != nil {
			t.Fatal(err)
		}
		if got := h.Flags & (lzo.AdlerData | lzo.AdlerPacked | lzo.CRCData | lzo.CRCPacked); got != want {
			t.Errorf("%s: the checksums are %#x, want %#x", args, got, want)
		}
	}
}

// TestCompressStdin checks the header for the standard input.
func TestCompressStdin(t *testing.T) {
	out, text, status := newTree(t, nil).run("", []byte("hello\n"))
	if status != 0 || text != "" {
		t.Fatalf("status %d, %q", status, text)
	}
	h, err := lzo.NewDecoder(strings.NewReader(out)).Next()
	if err != nil {
		t.Fatal(err)
	}
	if want := uint32(lzo.SystemUnix | lzo.AdlerData | lzo.FromStdin | lzo.ToStdout); h.Flags != want || h.Name != "" || h.Mode != 0 {
		t.Errorf("the header is %+v, want the flags %#x and no name and mode", h, want)
	}
	if age := time.Since(time.Unix(h.ModTime, 0)).Abs(); age > time.Hour {
		t.Errorf("the time in the header is %v from now", age)
	}
}

// TestTerminalNames checks that no control character of a name reaches a
// terminal (D82).
func TestTerminalNames(t *testing.T) {
	const name = "a\x1b[31m\u009bb\u00e9"
	file := member(t, lzo.Header{Name: name}, "hello\n")
	for _, test := range []struct {
		args string
		tty  applettest.Terminal
		want string
	}{
		{"-lN", applettest.Terminal{Stdout: true}, `a\033[31m\302\233b` + "\u00e9\n"},
		{"--ls -N", applettest.Terminal{Stdout: true}, `a\033[31m\302\233b` + "\u00e9\n"},
		{"-dNv", applettest.Terminal{Stderr: true}, `into a\033[31m\302\233b` + "\u00e9\n"},
		{"-lN", applettest.Terminal{Stderr: true}, name + "\n"},
	} {
		a, err := applettest.Run(Lzop, &applettest.Case{
			Name: test.args, Args: append(append([]string{"lzop"}, strings.Fields(test.args)...), "c.lzo"),
			Terminal: &test.tty, Files: []applettest.File{{Path: "c.lzo", Data: string(file)}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if out := a.Stdout + a.Stderr; !strings.HasSuffix(out, test.want) {
			t.Errorf("%s: %q, want %q at the end", test.args, out, test.want)
		}
	}
}

// TestStoredName checks which names of a header can name a file. A name for
// Windows cannot leave the directory with a backslash, and cannot name a
// device or a stream.
func TestStoredName(t *testing.T) {
	for _, test := range []struct {
		name               string
		whole, windows, ok bool
		want               string
	}{
		{"a", false, false, true, "a"},
		{"a/b", false, false, true, "b"},
		{"a/b", true, false, true, "a/b"},
		{"/a//b/", true, false, true, "a/b"},
		{"a\x00b", true, false, true, "a"},
		{"", true, false, false, ""},
		{"/", true, false, false, ""},
		{"../a", true, false, false, ""},
		{"../a", false, false, false, ""},
		{"a/./b", true, false, false, ""},
		{`a\b`, true, false, true, `a\b`},
		{`..\a`, true, true, false, ""},
		{`a\b`, true, true, false, ""},
		{"c:a", true, true, false, ""},
		{"a:b", false, true, false, ""},
	} {
		got, ok := storedName(&lzo.Header{Name: test.name}, test.whole, test.windows)
		if got != test.want || ok != test.ok {
			t.Errorf("%q, whole %t, windows %t: %q, %t, want %q, %t", test.name, test.whole, test.windows, got, ok, test.want, test.ok)
		}
	}
	for _, test := range []struct {
		name    string
		windows bool
		want    string
	}{
		{"/a/./b//c", false, "a/b/c"}, {"../../a", false, "a"}, {"a/../b", false, "b"}, {`a\b`, false, `a\b`}, {`a\..\b`, true, "b"}, {`c:\a\b`, true, "a/b"}, {"c:a", true, "a"},
	} {
		if got := storedPath(test.name, test.windows); got != test.want {
			t.Errorf("the path of %q, windows %t: %q, want %q", test.name, test.windows, got, test.want)
		}
	}
}

// FuzzLzop decompresses, tests and lists random bytes. The applet must end,
// and must not panic.
func FuzzLzop(f *testing.F) {
	f.Add(member(f, lzo.Header{Name: "n", Mode: 0o100644, ModTime: 1}, "hello hello hello\n"))
	f.Add(append(member(f, lzo.Header{Name: "a/b", Flags: lzo.HasPath}, "hello"), member(f, lzo.Header{Name: "../x", ModTime: -1 << 62}, "more")...))
	f.Fuzz(func(t *testing.T, in []byte) {
		if len(in) > 1<<14 {
			return
		}
		for _, args := range []string{"-dP", "-dcff", "-tvvN", "-lv", "--ls", "--info"} {
			c := &applettest.Case{Name: "fuzz", Args: []string{"lzop", args, "c.lzo"}, Files: []applettest.File{{Path: "c.lzo", Data: string(in)}}}
			if _, err := applettest.Run(Lzop, c); err != nil {
				t.Error(err)
			}
		}
	})
}
