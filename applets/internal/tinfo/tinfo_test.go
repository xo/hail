package tinfo

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/internal/terminals"
	"github.com/xo/hail/vfs"
	"github.com/xo/terminfo"
)

// system returns a file system with the entries files, whose keys are paths.
func system(t *testing.T, files map[string][]byte) *vfs.Mem {
	t.Helper()
	mem := vfs.NewMem()
	for name, data := range files {
		dirs := strings.Split(name, "/")
		for i := 1; i < len(dirs); i++ {
			_ = mem.Mkdir(strings.Join(dirs[:i], "/"), 0o755)
		}
		f, err := vfs.OpenFile(mem, name, vfs.O_WRONLY|vfs.O_CREATE, 0o644)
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
	return mem
}

// TestTerm finds the name of the terminal. Only Windows has a default (D115).
func TestTerm(t *testing.T) {
	for _, test := range []struct{ value, system, want string }{
		{"", "linux", ""}, {"", "freebsd", ""}, {"", "windows", "xterm-256color"}, {"dumb", "windows", "dumb"}, {"vt100", "linux", "vt100"},
	} {
		if got := termName(test.value, test.system); got != test.want {
			t.Errorf("TERM=%q on %s: got %q, want %q", test.value, test.system, got, test.want)
		}
	}
}

// TestOrder finds an entry in each database. The database of the system comes
// before the list in hail.
func TestOrder(t *testing.T) {
	// The entry of vt220 stands under the name vt100, so that the test sees
	// where an entry comes from.
	other := []byte(strings.Replace(string(terminals.Read("vt220")), "vt220", "vt100", 1))
	b64, x := "b64:"+base64.RawURLEncoding.EncodeToString(other), "hex:"+hex.EncodeToString(other)
	tests := []struct {
		name  string
		files map[string][]byte
		env   []string
		place string
	}{
		{"nothing", nil, nil, Builtin},
		{"the system", map[string][]byte{"usr/share/terminfo/v/vt100": other}, nil, "/usr/share/terminfo/./v/vt100"},
		{"a folder with a number", map[string][]byte{"usr/share/terminfo/76/vt100": other}, nil, "/usr/share/terminfo/./76/vt100"},
		{"the home folder", map[string][]byte{"h/.terminfo/v/vt100": other, "etc/terminfo/v/vt100": other}, []string{"HOME=/h"}, "/h/.terminfo/./v/vt100"},
		{"a broken entry", map[string][]byte{"usr/share/terminfo/v/vt100": []byte("no entry")}, nil, Builtin},
		{"base64", nil, []string{"TERMINFO=" + b64}, "$TERMINFO"},
		{"base64 with ends of lines", nil, []string{"TERMINFO=" + b64[:80] + "\n\t" + b64[80:]}, "$TERMINFO"},
		{"hexadecimal", nil, []string{"TERMINFO=" + x}, "$TERMINFO"},
		{"broken hexadecimal", nil, []string{"TERMINFO=hex:0"}, Builtin},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inv := &applet.Invocation{FS: system(t, test.files), Dir: "/", Env: applet.Environ(test.env)}
			ti, place, err := Find(inv, "vt100")
			if err != nil || place != test.place {
				t.Fatalf("got the place %q, %v; want %q", place, err, test.place)
			}
			// Only vt220 has the capability for the character of deletion.
			if fromOther := ti.Strings[terminfo.DeleteCharacter] != nil; fromOther != (place != Builtin) {
				t.Errorf("the entry comes from the wrong place")
			}
		})
	}
}

// The canned databases. testcap is a termcap file, as that of FreeBSD, and
// testinfo a terminfo file, as that of NetBSD.
const (
	testcap = `# a termcap file
base|a part of others:\
	:am:co#80:cm=\E[%i%d;%dH:
odd|odd-tty|a terminal that hail does not hold:\
	:li#30:cl=50\E[H\E[J:co#90:tc=base:
vt100|another vt100:\
	:li#31:tc=base:
broken|it names a part that is not there:\
	:tc=nosuch:
`
	testinfo = `# a terminfo file
base|a part of others,
	am, cols#80, cup=\E[%i%p1%d;%p2%dH,
odd|odd-tty|a terminal that hail does not hold,
	lines#30, clear=\E[H\E[J$<50>, cols#90, use=base,
vt100|another vt100,
	lines#31, use=base,
broken|it names a part that is not there,
	use=nosuch,
`
)

// TestSource reads the text file of FreeBSD and of NetBSD. It comes after the
// compiled entries of the system and before the list in hail.
func TestSource(t *testing.T) {
	const termcap, info = "usr/share/misc/termcap", "usr/share/misc/terminfo"
	compiled := terminals.Read("vt100")
	tests := []struct {
		name, system string
		files        map[string][]byte
		term         string
		// lines is 0 for a terminal that nothing knows.
		place string
		lines int
	}{
		{"FreeBSD", "freebsd", map[string][]byte{termcap: []byte(testcap)}, "odd", "/" + termcap, 30},
		{"the second name", "freebsd", map[string][]byte{termcap: []byte(testcap)}, "odd-tty", "/" + termcap, 30},
		{"NetBSD", "netbsd", map[string][]byte{info: []byte(testinfo)}, "odd", "/" + info, 30},
		{"before the list", "freebsd", map[string][]byte{termcap: []byte(testcap)}, "vt100", "/" + termcap, 31},
		{"before the list on NetBSD", "netbsd", map[string][]byte{info: []byte(testinfo)}, "vt100", "/" + info, 31},
		{"after a compiled entry", "netbsd", map[string][]byte{info: []byte(testinfo), "usr/share/terminfo/v/vt100": compiled}, "vt100", "/usr/share/terminfo/./v/vt100", 24},
		{"after a package", "freebsd", map[string][]byte{termcap: []byte(testcap), "usr/local/share/terminfo/v/vt100": compiled}, "vt100", "/usr/local/share/terminfo/./v/vt100", 24},
		{"a file of the user first", "freebsd", map[string][]byte{termcap: []byte(testcap), "etc/termcap": []byte("odd|mine:li#32:\n")}, "odd", "/etc/termcap", 32},
		{"not in the file", "freebsd", map[string][]byte{termcap: []byte(testcap)}, "vt220", Builtin, 24},
		{"only a part of a name", "freebsd", map[string][]byte{termcap: []byte(testcap)}, "od", "", 0},
		{"a broken entry", "freebsd", map[string][]byte{termcap: []byte(testcap)}, "broken", "", 0},
		{"no text", "netbsd", map[string][]byte{info: {0, 1, 0xff, '|', ',', 0}}, "vt100", Builtin, 24},
		{"too large", "freebsd", map[string][]byte{termcap: append([]byte(testcap), make([]byte, maxSource)...)}, "vt100", Builtin, 24},
		{"another system", "linux", map[string][]byte{termcap: []byte(testcap), info: []byte(testinfo)}, "odd", "", 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			inv := &applet.Invocation{FS: system(t, test.files), Dir: "/"}
			ti, place, err := find(inv, test.system, databases(inv, test.system), test.term)
			if test.lines == 0 {
				if !errors.Is(err, ErrUnknown) {
					t.Errorf("got the place %q, %v; want %v", place, err, ErrUnknown)
				}
				return
			}
			if err != nil || place != test.place || ti.Nums[terminfo.Lines] != test.lines {
				t.Fatalf("got the place %q, %v; want %q with %d lines", place, err, test.place, test.lines)
			}
			if test.term == "odd" && test.lines == 30 {
				if got := string(terminfo.Printf(ti.Strings[terminfo.CursorAddress], 1, 2)); got != "\x1b[2;3H" || ti.Nums[terminfo.Columns] != 90 {
					t.Errorf("cup gives %q, and cols %d", got, ti.Nums[terminfo.Columns])
				}
			}
		})
	}
}

// TestSourceLast looks for terminals, and sees whether that touches the text
// file. Only a terminal without a compiled entry needs it.
func TestSourceLast(t *testing.T) {
	watch := &watcher{Namespace: system(t, map[string][]byte{
		"usr/share/misc/termcap": []byte(testcap), "usr/share/terminfo/v/vt100": terminals.Read("vt100"),
	})}
	inv := &applet.Invocation{FS: watch, Dir: "/"}
	for term, want := range map[string]bool{"vt100": false, "": false, "../vt100": false, "odd": true} {
		watch.touched = false
		_, _, _ = find(inv, "freebsd", dirs(inv, "freebsd"), term)
		if watch.touched != want {
			t.Errorf("%q: the text file is touched: %t, want %t", term, watch.touched, want)
		}
	}
}

// watcher notes that something looked for a termcap file.
type watcher struct {
	vfs.Namespace
	touched bool
}

// Resolve finds the file system of the path p.
func (w *watcher) Resolve(p string) (fs.FS, string, error) {
	w.touched = w.touched || strings.HasSuffix(p, "/termcap")
	return w.Namespace.Resolve(p) //nolint:wrapcheck // the error as it is
}

// TestUnknown asks for names that have no entry, and for names that are paths.
func TestUnknown(t *testing.T) {
	inv := &applet.Invocation{FS: system(t, map[string][]byte{"usr/share/x/vt100": terminals.Read("vt100")}), Dir: "/"}
	for _, name := range []string{"", ".", "..", "bogus", "../x/vt100", "/usr/share/x/vt100", `..\x\vt100`, "c:vt100"} {
		if _, err := Load(inv, name); !errors.Is(err, ErrUnknown) {
			t.Errorf("%q: got %v, want %v", name, err, ErrUnknown)
		}
	}
}

// TestDatabases lists the databases that exist, each once.
func TestDatabases(t *testing.T) {
	entry := terminals.Read("vt100")
	inv := &applet.Invocation{FS: system(t, map[string][]byte{"a/v/vt100": entry, "usr/share/terminfo/v/vt100": entry}), Dir: "/"}
	for _, test := range []struct{ env, want []string }{
		{nil, []string{defaultDir}},
		{[]string{"TERMINFO=/a"}, []string{"/a", defaultDir}},
		{[]string{"TERMINFO=/nosuch", "TERMINFO_DIRS="}, []string{defaultDir}},
		{[]string{"TERMINFO=b64:xx"}, []string{"b64:xx", defaultDir}},
	} {
		inv.Env = applet.Environ(test.env)
		if got := Databases(inv); !slices.Equal(got, test.want) {
			t.Errorf("%q: got %q, want %q", test.env, got, test.want)
		}
	}
}

// TestSetup finds the size of the terminal, and the errors of a terminal that
// has no screen.
func TestSetup(t *testing.T) {
	window := Size{Window: applet.WinSize{Rows: 50, Cols: 132}, Terminal: true}
	noEnv := window
	noEnv.NoEnv = true
	tests := []struct {
		term       string
		env        []string
		size       Size
		rows, cols int
	}{
		{"vt100", nil, Size{}, 24, 80},
		{"vt100", nil, window, 50, 132},
		{"vt100", []string{"LINES=10"}, window, 10, 132},
		{"vt100", []string{"LINES=0", "COLUMNS=x"}, window, 50, 132},
		{"vt100", []string{"LINES=10"}, noEnv, 50, 132},
		{"vt100", []string{"LINES=0x10", "COLUMNS=010"}, Size{}, 16, 8},
		{"vt100", []string{"LINES=99999"}, Size{}, maxEnvSize, 80},
		{"vt100", nil, Size{Terminal: true}, 24, 80},
		{"xterm-direct", nil, Size{}, 24, 80},
	}
	for _, test := range tests {
		inv := &applet.Invocation{FS: vfs.NewMem(), Dir: "/", Env: applet.Environ(test.env)}
		ti, err := Setup(inv, test.term, test.size)
		if err != nil {
			t.Errorf("%s: %v", test.term, err)
			continue
		}
		if rows, cols := ti.Nums[terminfo.Lines], ti.Nums[terminfo.Columns]; rows != test.rows || cols != test.cols {
			t.Errorf("%s with %q and %+v: got %d x %d, want %d x %d", test.term, test.env, test.size, rows, cols, test.rows, test.cols)
		}
	}
	inv := &applet.Invocation{FS: vfs.NewMem(), Dir: "/"}
	if _, err := Setup(inv, strings.Repeat("x", maxName+1), Size{}); !errors.Is(err, ErrName) {
		t.Errorf("a long name: got %v", err)
	}
}

// TestStrtol reads numbers as C does.
func TestStrtol(t *testing.T) {
	for _, test := range []struct {
		s    string
		n    int64
		rest string
		ok   bool
	}{
		{"12", 12, "", true}, {" -12x", -12, "x", true}, {"0x1F", 31, "", true}, {"010", 8, "", true}, {"0x", 0, "x", true}, {"08", 0, "8", true},
		{"", 0, "", false}, {"x", 0, "x", false}, {"+", 0, "+", false}, {"99999999999999999999", 1<<63 - 1, "", true},
	} {
		if n, rest, ok := Strtol(test.s); n != test.n || rest != test.rest || ok != test.ok {
			t.Errorf("%q: got %d, %q, %t", test.s, n, rest, ok)
		}
	}
}

// TestPuts writes only the padding that a string asks for with a "/".
func TestPuts(t *testing.T) {
	// The entry has the flag xon, which does not matter without a screen.
	ti := terminals.Load("vt100")
	pad := func(n int) string { return "a" + strings.Repeat("\x00", n) + "b" }
	for _, test := range []struct {
		in         string
		baud       int
		puts, putp string
	}{
		{"a", 9600, "a", "a"},
		{"a$<b", 9600, "a$<b", "a$<b"},
		{"a$<10>b", 9600, pad(10), "ab"},
		{"a$<10*>b", 9600, pad(32), "ab"},
		{"a$<10/>b", 9600, pad(10), pad(10)},
		{"a$<10>b", 0, "ab", "ab"},
		{"a$<10/>b", 0, "ab", "ab"},
	} {
		var puts, putp strings.Builder
		if err := Puts(&puts, ti, test.in, 3, test.baud); err != nil || puts.String() != test.puts {
			t.Errorf("Puts of %q: got %q, %v; want %q", test.in, puts.String(), err, test.puts)
		}
		if err := Putp(&putp, ti, test.in, test.baud); err != nil || putp.String() != test.putp {
			t.Errorf("Putp of %q: got %q, %v; want %q", test.in, putp.String(), err, test.putp)
		}
	}
}

// TestPrintable removes the characters that change a terminal (D82).
func TestPrintable(t *testing.T) {
	if got := Printable("a\x1b[2J\x07\u009bé\xff"); got != "a?[2J??é?" {
		t.Errorf("got %q", got)
	}
}
