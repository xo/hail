package tic

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/applets/internal/tinfo"
	"github.com/xo/hail/applets/internal/tinfo/tinfotest"
	"github.com/xo/hail/vfs"
	"github.com/xo/terminfo"
)

// TestGolden runs the cases of testdata/applets/tic.yaml.
func TestGolden(t *testing.T) { applettest.Golden(t, Tic) }

// source is a file of the source form.
const source = `# A comment.
base|the common part,
	am, cols#80, bel=^G, cup=\E[%i%p1%d;%p2%dH$<5>, OTbs,
one|first|1st|the first terminal,
	xenl, it#8, bold=\E[1m, XX, U8#1, smacs=^N, rmacs=^O, use=base,
two|the second terminal,
	km, lines#24, am@, acsc=qxaa, sgr=\E[%?%p1%t%{65}%c%;m, use=first, use=base,
three, am, cr=\r,
`

// termcapSource is a file in the form of termcap.
const termcapSource = "tcap|a terminal of termcap:am:co#80:li#24:cm=\\E[%i%d;%dH:cl=5\\E[H\\E[J:bs:\n"

// tree returns the files of the database dir, by name. The name of each folder
// is the number of its letter, as in a database of macOS.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(name)
		leaf := filepath.Base(filepath.Dir(name))
		if len(leaf) == 1 {
			leaf = fmt.Sprintf("%x", leaf[0])
		}
		files[leaf+"/"+filepath.Base(name)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// put writes text to a new file.
func put(t *testing.T, text string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// TestCompile compiles a file and reads each entry back.
func TestCompile(t *testing.T) {
	out := filepath.Join(t.TempDir(), "new")
	for range 2 {
		// The second run writes over the files of the first one.
		if got := tinfotest.Run(Tic, nil, "", "-x", "-s", "-o", out, put(t, source)); got.Status != 0 || got.Stdout != "" ||
			got.Stderr != "4 entries written to "+out+"\n" {
			t.Fatalf("got %s", got)
		}
	}
	inv := &applet.Invocation{FS: vfs.OS(), Dir: "/"}
	for name, want := range map[string]string{
		"base": "base", "one": "one", "first": "one", "1st": "one", "two": "two", "three": "three",
	} {
		ti, _, err := tinfo.FindIn(inv, out, name)
		if err != nil || ti.Names[0] != want {
			t.Errorf("%s: got %v, %v; want the entry %s", name, ti, err, want)
		}
	}
	files := tree(t, out)
	if len(files) != 6 {
		t.Errorf("tic wrote the files %q", files)
	}
	if files["66/first"] == "" {
		t.Errorf("there is no file for the terminal first")
	}
}

// twiceSource has names that two entries have, and entries that use them. An
// alias of the last entry is the name of an entry before it.
const twiceSource = `d|the first d,
	cols#1, it#8, use=c,
c|the first c,
	lines#7,
u|a user, lines#3, use=d,
d|e|the second d,
	cols#2,
v|another user, use=c, use=e,
c|x|the second c, lines#9,
w|x|the last x, am,
y|w|the last w, xenl,
`

// listSource is a file with comments, for the listings.
const listSource = `# The first comment, with <xenl>, <cup=x>, <cols#80>, <nothing> and <am.
#	A line with a tab, <smacs>/<rmacs>.

part|a part,
	am, cols#80, cup=\E[%i%p1%d;%p2%dH$<5>, OTbs, smacs=^N, rmacs=^O,
# A comment inside an entry is not in a listing.
	bel=^G,

# The second comment.
one|first|the first terminal,
	xenl, it#8, bold=\E[1m, XX, U8#1, kf1=\EOP, sgr=\E[%?%p1%t7%e%p2%{65}%+%c%;m, use=part, use=vt100,
two|the second terminal, am@, acsc=qxaa, use=one,
# The last comment.

#	Its end, with <bel>.
`

// compare runs tic and the reference on the file, each with a new database, and
// compares the output, the status and the files.
func compare(t *testing.T, file string, flags ...string) (got, want tinfotest.Answer) {
	t.Helper()
	x, y := t.TempDir(), t.TempDir()
	got = tinfotest.Run(Tic, nil, "", append(slices.Clone(flags), "-o", x, file)...)
	want = tinfotest.Reference(t, "tic", nil, "", append(slices.Clone(flags), "-o", y, file)...)
	if got.Status != want.Status || got.Stdout != want.Stdout {
		t.Errorf("%q gives %d, %q\nwant %d, %q", flags, got.Status, got.Stdout, want.Status, want.Stdout)
	}
	files, wantFiles := tree(t, x), tree(t, y)
	if len(files) != len(wantFiles) {
		t.Errorf("%q writes %d files, want %d", flags, len(files), len(wantFiles))
	}
	for name, code := range wantFiles {
		if files[name] != code {
			t.Errorf("%q: %s differs:\n got %q\nwant %q", flags, name, files[name], code)
		}
	}
	return got, want
}

// TestReference compares the files and the listings of tic with those of the
// reference, byte for byte.
func TestReference(t *testing.T) {
	tinfotest.Need(t, "vt100")
	for name, text := range map[string]string{
		"source": source, "termcap": termcapSource, "twice": twiceSource, "list": listSource,
		"outside": "a|b|c d, am, use=vt100,\n", "missing": "a|b|c d, am, use=nothing-has-this,\nb1|c d, am,\n",
		"index":   "vt|hail-a|a b:co#7:\nxy|hail-b|c d:li#3:tc=hail-a:\nzz|hail-c|e f:tc=xy:\nqq|hail-d|a b:tc=vt100:\n",
		"index2":  "vt|hail-a|a b:co#7:\nxy|hail-b|c d:li#3:tc=hail-a:\n",
		"unknown": "a|b|c d, am, nope, cols#9,\n\tXX=\\E, bel=^G,\n", "empty": "", "comment": "# Only a comment.\n",
	} {
		t.Run(name, func(t *testing.T) {
			file := put(t, text)
			for _, flags := range tinfotest.Sample([]string{
				"", "-x", "-x -e two,three", "-c", "-cx", "-cC", "-I", "-Ix", "-Cx", "-C", "-Lx", "-Irx", "-Crx", "-CrxT", "-CKrx",
				"-Ixq", "-Ix1", "-Ix0", "-Ixw40", "-w30Ix", "-IxWw30", "-Ixf", "-IxG", "-Ixg", "-Ix -e one", "-IxRSVr1", "-CrtTx",
			}) {
				compare(t, file, strings.Fields(flags)...)
			}
		})
	}
}

// TestWarnings compares the messages that are the same as those of ncurses. The
// others also have a column there.
func TestWarnings(t *testing.T) {
	tinfotest.Need(t, "vt100")
	for _, test := range []struct{ text, flags string }{
		{twiceSource, "-xs"},
		{"a|b|c d, am, use=nothing-has-this,\n", "-x"},
		{"a|b|c d, am, use=nothing-has-this,\n", "-c"},
		{"a|b/c|a|c d, am,\n", "-xs"},
		{"a|c d, am,\n", "-s -e x,,a"},
		{"a|c d, am,\n", "-s -e x"},
		{"", "-s"},
	} {
		got, want := compare(t, put(t, test.text), strings.Fields(test.flags)...)
		cut := func(s string) (list []string) {
			for line := range strings.Lines(s) {
				if i := strings.Index(line, "written to "); i >= 0 {
					line = line[:i]
				}
				if !strings.Contains(line, ", col ") && !strings.Contains(line, "slashes") {
					list = append(list, line)
				}
			}
			return list
		}
		if a, b := cut(got.Stderr), cut(want.Stderr); !slices.Equal(a, b) {
			t.Errorf("%q of %q writes the messages\n%q\nwant\n%q", test.flags, test.text, a, b)
		}
	}
}

// TestOutside compiles an entry that uses an entry of another file. tic looks
// for that one with TERMINFO, and not in the database of -o.
func TestOutside(t *testing.T) {
	base, out := t.TempDir(), t.TempDir()
	if got := tinfotest.Run(Tic, nil, "", "-x", "-o", base, put(t, "hail-base|a base, cols#77, XX,\n")); got.Status != 0 {
		t.Fatalf("got %s", got)
	}
	file := put(t, "hail-new|hail-base|a new entry, lines#5, use=hail-base,\n")
	if got := tinfotest.Run(Tic, []string{"TERMINFO=" + base}, "", "-x", "-o", out, file); got != (tinfotest.Answer{}) {
		t.Fatalf("got %s", got)
	}
	ti, _, err := tinfo.FindIn(&applet.Invocation{FS: vfs.OS(), Dir: "/"}, out, "hail-new")
	if err != nil || ti.Nums[terminfo.Columns] != 77 || ti.Nums[terminfo.Lines] != 5 || len(ti.ExtBoolNames) != 1 {
		t.Errorf("got %v, %v", ti, err)
	}
	got := tinfotest.Run(Tic, nil, "", "-x", "-o", base, put(t, "hail-new|a new entry, use=hail-base,\n"))
	if got.Status != 1 || !strings.HasSuffix(got.Stderr, "line 1, terminal 'hail-new': resolution of use=hail-base failed\n") {
		t.Errorf("got %s without TERMINFO", got)
	}
}

// TestOldAlias writes an entry two times, and then one with an alias that is a
// name of the old one. The old entry keeps that name.
func TestOldAlias(t *testing.T) {
	out := t.TempDir()
	for i, test := range []struct{ text, want string }{
		{"a|b|the old entry, cols#1,\n", ""},
		{"a|b|the old entry, cols#2,\n", ""},
		{"c|b|a new entry, cols#3,\n", "alias b multiply defined.\n"},
	} {
		got := tinfotest.Run(Tic, nil, test.text, "-o", out, "-")
		if got.Status != 0 || !strings.HasSuffix(got.Stderr, test.want) || test.want == "" && got.Stderr != "" {
			t.Errorf("run %d gives %s", i, got)
		}
	}
	for name, cols := range map[string]int{"a": 2, "b": 2, "c": 3} {
		ti, _, err := tinfo.FindIn(&applet.Invocation{FS: vfs.OS(), Dir: "/"}, out, name)
		if err != nil || ti.Nums[terminfo.Columns] != cols {
			t.Errorf("%s: got %v, %v; want %d columns", name, ti, err, cols)
		}
	}
	for name := range tree(t, out) {
		if strings.Contains(name, ".tic-") {
			t.Errorf("tic left %s", name)
		}
	}
}

// TestControl prints a comment with control characters (D82).
func TestControl(t *testing.T) {
	got := tinfotest.Run(Tic, nil, "# a\x1b[2J\tb\u009b\r\na|b c, am,\n#\x07\n", "-I", "-")
	if want := (tinfotest.Answer{Stdout: "# a?[2J\tb??\na|b c,\n\tam,\n#?\n"}); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TestSplitFlags splits flags as getopt does for tic.
func TestSplitFlags(t *testing.T) {
	for in, want := range map[string]string{
		"tic": "tic", "tic -cx a": "tic -c -x a", "tic -v3cx": "tic -v3 -c -x", "tic -w30I a": "tic -w30 -I a",
		"tic -w 30": "tic -w 30", "tic -xo -c a": "tic -x -o -c a", "tic -oa -b": "tic -oa -b", "tic -eab,c -": "tic -eab,c -",
		"tic -x -- -cx": "tic -x -- -cx", "tic --help": "tic --help", "tic -o": "tic -o", "tic -Q2q": "tic -Q2 -q",
	} {
		if got := strings.Join(splitFlags(strings.Fields(in)), " "); got != want {
			t.Errorf("%q gives %q, want %q", in, got, want)
		}
	}
}

// TestAlias compiles an entry whose name was another name of an old entry. The
// old entry must stay.
func TestAlias(t *testing.T) {
	out := t.TempDir()
	for _, text := range []string{"old|new|an old entry, cols#80,\n", "new|another entry, cols#132,\n"} {
		if got := tinfotest.Run(Tic, nil, text, "-o", out, "-"); got != (tinfotest.Answer{}) {
			t.Fatalf("got %s", got)
		}
	}
	inv := &applet.Invocation{FS: vfs.OS(), Dir: "/"}
	for name, cols := range map[string]int{"old": 80, "new": 132} {
		ti, _, err := tinfo.FindIn(inv, out, name)
		if err != nil || ti.Nums[terminfo.Columns] != cols {
			t.Errorf("%s: got %v, %v; want %d columns", name, ti, err, cols)
		}
	}
}

// TestFaults gives tic files that it cannot compile. It must write no entry.
func TestFaults(t *testing.T) {
	for _, test := range []struct{ name, text, flags, want string }{
		{"outside", "a|b|c d, am, use=nothing-has-this,\nd|e f, am,\n", "", "terminal 'a': resolution of use=nothing-has-this failed"},
		{"another", "a|b|c d, am, use=nothing-has-this,\nd|e f, am,\n", "-e d", "terminal 'a': resolution of use=nothing-has-this failed"},
		{"loop", "a|b|c d, am, use=d,\nd|x|e f, am, use=a,\n", "", "terminal 'a': including"},
		{"flag", "a|b, am,\n", "-U", "hail does not support -U"},
		{"dump", "a|b, am,\n", "-IQ2", "hail does not support -Q"},
		{"binary", "\x1a\x01\x00\x00", "", "is not a text file"},
	} {
		t.Run(test.name, func(t *testing.T) {
			out := t.TempDir()
			got := tinfotest.Run(Tic, nil, "", append(strings.Fields(test.flags), "-o", out, put(t, test.text))...)
			if got.Status != 1 || got.Stdout != "" || !strings.Contains(got.Stderr, test.want) {
				t.Errorf("got %s, want the message %q", got, test.want)
			}
			if files := tree(t, out); len(files) != 0 {
				t.Errorf("tic wrote %q", files)
			}
		})
	}
	if got := tinfotest.Run(Tic, nil, "", "-o", t.TempDir(), filepath.Join(t.TempDir(), "missing")); got.Status != 1 {
		t.Errorf("a missing file gives %s", got)
	}
}

// TestUnknown leaves out a capability that terminfo does not define, and names
// its line. An entry that uses this one gives no message.
func TestUnknown(t *testing.T) {
	out := t.TempDir()
	got := tinfotest.Run(Tic, nil, "a|b c, am, XX,\n\tbel=XX, U8#1,\nd|e f, use=a,\n", "-o", out, "-")
	want := "\"<stdin>\", line 1, terminal 'a': unknown capability 'XX'\n\"<stdin>\", line 2, terminal 'a': unknown capability 'U8'\n"
	if got != (tinfotest.Answer{Stderr: want}) {
		t.Errorf("got %s", got)
	}
}

// TestVerbose says that the checks of -v are not there.
func TestVerbose(t *testing.T) {
	for _, flags := range []string{"-v", "-v3", "-cv"} {
		got := tinfotest.Run(Tic, nil, "a|b c, am,\n", flags, "-o", t.TempDir(), "-")
		if got != (tinfotest.Answer{Stderr: "tic: hail does not have the checks that -v adds\n"}) {
			t.Errorf("%s gives %s", flags, got)
		}
	}
}

// TestDatabase finds the database to write.
func TestDatabase(t *testing.T) {
	run := func(env applet.Environ, args ...string) (tinfotest.Answer, *vfs.Mem) {
		mem := vfs.NewMem()
		for _, dir := range []string{"home", "usr", "usr/share"} {
			if err := vfs.Mkdir(mem, dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		var out, errOut bytes.Buffer
		inv := &applet.Invocation{
			Args: append([]string{"tic"}, args...), Stdin: strings.NewReader("a|b c, am,\n"), Stdout: &out, Stderr: &errOut,
			FS: mem, Dir: "/", Env: env,
		}
		res := Tic.Run(t.Context(), inv)
		return tinfotest.Answer{Stdout: out.String(), Stderr: errOut.String(), Status: res.Status}, mem
	}
	leaf := "a"
	if runtime.GOOS == "darwin" || runtime.GOOS == "windows" {
		leaf = "61"
	}
	for _, test := range []struct {
		env  applet.Environ
		args []string
		dir  string
	}{
		{nil, nil, "usr/share/terminfo"},
		{applet.Environ{"TERMINFO=/home/x"}, nil, "home/x"},
		{applet.Environ{"TERMINFO=/home/x"}, []string{"-o", "/home/y"}, "home/y"},
		{applet.Environ{"TERMINFO=/none/x", "HOME=/home"}, nil, "home/.terminfo"},
		{applet.Environ{"TERMINFO=b64:AAAA", "HOME=/home"}, nil, "usr/share/terminfo"},
	} {
		got, mem := run(test.env, append(test.args, "-")...)
		if _, err := fs.Stat(mem, test.dir+"/"+leaf+"/a"); err != nil || got != (tinfotest.Answer{}) {
			t.Errorf("%q %q gives %s, and %v; want an entry in %s", test.env, test.args, got, err, test.dir)
		}
	}
	if got, _ := run(applet.Environ{"HOME=/home"}, "-o", "/none/x", "-"); got.Status != 1 || !strings.Contains(got.Stderr, "cannot make the folder /none/x") {
		t.Errorf("a folder that tic cannot make gives %s", got)
	}
	if got, _ := run(applet.Environ{"HOME=/home"}, "-D"); got != (tinfotest.Answer{Stdout: "/usr/share/terminfo\n/home/.terminfo\n"}) {
		t.Errorf("-D gives %s", got)
	}
	if got, _ := run(applet.Environ{"TERMINFO=/none/x", "HOME=/home"}, "-D"); got.Status != 1 || got.Stdout != "/home/.terminfo\n" {
		t.Errorf("-D gives %s without a database to write", got)
	}
}

// TestUsage runs tic without a file, and with two.
func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"a", "b"}} {
		if got := tinfotest.Run(Tic, nil, "", args...); got.Status != 1 || got.Stdout != "" {
			t.Errorf("%q gives %s", args, got)
		}
	}
}
