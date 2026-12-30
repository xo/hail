package gettext

import (
	"context"
	"encoding/binary"
	"io"
	"path"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
)

// TestGolden runs the cases of gettext and compares the answers with GNU.
func TestGolden(t *testing.T) {
	applettest.Golden(t, Gettext)
}

// TestNgettextGolden runs the cases of ngettext and compares the answers with
// GNU.
func TestNgettextGolden(t *testing.T) {
	applettest.Golden(t, Ngettext)
}

// makeCatalog returns a catalog with the messages of pairs: a message, its
// translation, and so on.
func makeCatalog(order binary.AppendByteOrder, pairs ...string) []byte {
	n := len(pairs) / 2
	b := order.AppendUint32(nil, magic)
	for _, v := range []int{0, n, 28, 28 + 8*n, 0, 28 + 16*n} {
		b = order.AppendUint32(b, uint32(v))
	}
	text := ""
	for first := range 2 {
		for i := first; i < len(pairs); i += 2 {
			b = order.AppendUint32(b, uint32(len(pairs[i])))
			b = order.AppendUint32(b, uint32(28+16*n+len(text)))
			text += pairs[i] + "\x00"
		}
	}
	return append(b, text...)
}

const testHeader = "Content-Type: text/plain; charset=UTF-8\nPlural-Forms: nplurals=2; plural=n>1;\n"

// TestBroken reads catalogs with wrong offsets and sizes. None of them gives
// a translation, and none ends the applet.
func TestBroken(t *testing.T) {
	good := makeCatalog(binary.LittleEndian, "", testHeader, "yes", "oui")
	set := func(at int, v uint32) []byte {
		b := append([]byte(nil), good...)
		binary.LittleEndian.PutUint32(b[at:], v)
		return b
	}
	for name, data := range map[string][]byte{
		"a large count":                set(8, 1<<31),
		"all ones as the count":        set(8, 1<<32-1),
		"messages behind the end":      set(12, 1<<32-1),
		"translations behind the end":  set(16, uint32(len(good))),
		"a long message":               set(28+8, 1<<32-1),
		"a message behind the end":     set(28+12, 1<<32-1),
		"a long translation":           set(28+16+8, 1<<32-1),
		"a translation behind the end": set(28+16+12, 1<<32-1),
		"a short header":               good[:19],
		"a cut table":                  good[:40],
		"no text":                      good[:60],
	} {
		t.Run(name, func(t *testing.T) {
			if got := translate(t, data, "yes"); got != "yes" {
				t.Errorf("got %q", got)
			}
		})
	}
	if got := translate(t, good, "yes"); got != "oui" {
		t.Errorf("the good catalog gives %q", got)
	}
}

// translate runs gettext for the message id with the catalog data.
func translate(t *testing.T, data []byte, id string) string {
	t.Helper()
	a, err := applettest.RunWith(Gettext, &applettest.Case{
		Args:  []string{"gettext", id},
		Env:   []string{"LC_ALL=fr_FR.UTF-8", "TEXTDOMAIN=t", "TEXTDOMAINDIR=."},
		Files: []applettest.File{{Path: "fr", Dir: true}, {Path: "fr/LC_MESSAGES", Dir: true}, {Path: "fr/LC_MESSAGES/t.mo", Data: string(data)}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != 0 || a.Stderr != "" {
		t.Errorf("status %d and %q", a.Status, a.Stderr)
	}
	return a.Stdout
}

// TestOrder finds a message in a table that is not in order, in both orders of
// bytes.
func TestOrder(t *testing.T) {
	for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
		if got := translate(t, makeCatalog(order, "z", "Z", "", testHeader, "b", "B", "a", "A"), "a"); got != "A" {
			t.Errorf("%v: got %q", order, got)
		}
	}
}

// TestEvaluate computes expressions that a program of the reference refuses or
// does not have a case for.
func TestEvaluate(t *testing.T) {
	for _, tt := range []struct {
		s      string
		n      uint64
		want   uint64
		ok     bool
		failed bool
	}{
		{"n*2+1", 5, 11, true, false},
		{"n-1", 0, 1<<64 - 1, true, false},
		{"1?2:3?4:5", 0, 2, true, false},
		{"0?2:0?4:5", 0, 5, true, false},
		{"!!!n", 0, 1, true, false},
		{"10-2-3", 0, 5, true, false},
		{"n/0", 1, 0, true, true},
		{"0&&n/0", 1, 0, true, false},
		{"1?7:n%0", 1, 7, true, false},
		{"", 1, 0, false, false},
		{"n n", 1, 0, false, false},
		{"(n", 1, 0, false, false},
		{"n?1", 1, 0, false, false},
		{"99999999999999999999", 1, 0, false, false},
		{"m", 1, 0, false, false},
		{strings.Repeat("(", 90) + "n" + strings.Repeat(")", 90), 3, 3, true, false},
		{strings.Repeat("(", 1000) + "n" + strings.Repeat(")", 1000), 3, 0, false, false},
	} {
		v, ok := evaluate(tt.s, tt.n)
		if ok != tt.ok || ok && (v.failed != tt.failed || !v.failed && v.n != tt.want) {
			t.Errorf("%.40q for %d: got %+v and %t", tt.s, tt.n, v, ok)
		}
	}
}

// TestDirs looks in the folder of the system when TEXTDOMAINDIR is not set.
func TestDirs(t *testing.T) {
	dirs := localeDirs(runtime.GOOS)
	if len(dirs) == 0 {
		t.Skip("the system has no folder for catalogs")
	}
	m := vfs.NewMem()
	name := ""
	for part := range strings.SplitSeq(strings.TrimPrefix(dirs[0], "/")+"/fr/LC_MESSAGES", "/") {
		name = path.Join(name, part)
		if err := m.Mkdir(name, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f, err := m.OpenFile(name+"/t.mo", vfs.O_WRONLY|vfs.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(makeCatalog(binary.LittleEndian, "", testHeader, "yes", "oui")); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	res := Gettext.Run(context.Background(), &applet.Invocation{
		Args: []string{"gettext", "t", "yes"}, Applet: "gettext", FS: m, Dir: "/",
		Env: applet.Environ{"LANG=fr_FR.UTF-8"}, Stdout: &out, Stderr: io.Discard,
	})
	if res.Status != 0 || out.String() != "oui" {
		t.Errorf("got %q and status %d", out.String(), res.Status)
	}
}

// FuzzCatalog reads any bytes as a catalog.
func FuzzCatalog(f *testing.F) {
	f.Add(makeCatalog(binary.LittleEndian, "", testHeader, "yes", "oui", "a\x00b", "x\x00y"), "yes", uint64(2))
	f.Add(makeCatalog(binary.BigEndian, "", "charset=CP1252\nnplurals=9;plural=n%0", "a", "b"), "a", uint64(0))
	f.Fuzz(func(t *testing.T, data []byte, id string, n uint64) {
		start := time.Now()
		c, ok := parseCatalog(data)
		if !ok {
			return
		}
		c.lookup(id)
		if k := c.plural.index(n); k != 0 && k >= c.plural.forms {
			t.Errorf("the form %d of %d", k, c.plural.forms)
		}
		if d := time.Since(start); d > 10*time.Second {
			t.Errorf("the catalog took %v", d)
		}
	})
}
