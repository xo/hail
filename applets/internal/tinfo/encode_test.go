package tinfo

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applet/applettest"
	"github.com/xo/hail/vfs"
	"github.com/xo/terminfo"
)

// The names of the entries that the test writes. No database has them, so a
// program that finds one has read the file of the test.
const (
	canary       = "hailcanary"
	canaryPrefix = "hail-"
	canaryCols   = 123
)

// encodeTerms are the terminals of TestEncodeSystem. Both systems have them.
var encodeTerms = []string{
	"vt100", "xterm", "xterm-256color", "screen", "linux", "vt220", "wy60", "adm3a", "hp2626", "vt52", "ansi",
}

// encodeCaps are capabilities for tput, with their names in termcap.
var encodeCaps = []struct{ name, termcap string }{
	{"cols", "co"}, {"lines", "li"}, {"it", "it"}, {"colors", "Co"}, {"am", "am"}, {"xenl", "xn"}, {"clear", "cl"},
	{"cup 5 10", "cm 5 10"}, {"cuu1", "up"}, {"cud1", "do"}, {"cr", "cr"}, {"el", "ce"}, {"ed", "cd"}, {"home", "ho"},
	{"smso", "so"}, {"rmso", "se"}, {"sgr0", "me"}, {"csr 2 20", "cs 2 20"}, {"setaf 1", "AF 1"}, {"kcuu1", "ku"}, {"kf5", "k5"},
}

// tool runs the program argv with the database dir, or with that of the system
// when dir is "".
func tool(t *testing.T, dir, term string, argv ...string) (string, string, int) {
	t.Helper()
	env := []string{"env", "TERM=" + term}
	if dir != "" {
		env = append(env, "TERMINFO="+dir)
	}
	out, errs, status := applettest.Reference(t, nil, append(env, argv...)...)
	return string(out), errs, status
}

// install encodes ti into the folder dir, under the letter and under the
// number of the letter.
func install(t *testing.T, dir, name string, ti *terminfo.Terminfo) []byte {
	t.Helper()
	buf, err := ti.Encode()
	if err != nil {
		t.Errorf("%s: Encode fails: %v", name, err)
		return nil
	}
	if back, err := terminfo.Decode(buf); err != nil {
		t.Errorf("%s: Decode does not read what Encode writes: %v", name, err)
	} else if again, err := back.Encode(); err != nil || !bytes.Equal(again, buf) {
		t.Errorf("%s: a second Encode gives other bytes, %v", name, err)
	}
	for _, sub := range []string{name[:1], fmt.Sprintf("%x", name[0])} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, sub, name), buf, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return buf
}

// TestEncodeSystem writes entries of the text database of FreeBSD and NetBSD
// with Encode of xo/terminfo, and lets tput and infocmp of the system read them.
// The curses of NetBSD is not ncurses, and it can lack a reader of this format. The
// lines that start with CASE say what the system does. Run the test with -v.
func TestEncodeSystem(t *testing.T) {
	files := Sources(&applet.Invocation{FS: vfs.OS(), Dir: "/"})
	if len(files) == 0 {
		t.Skip("CASE: this system has no database that is one text file")
	}
	t.Logf("CASE: %s/%s, uid %d, the database %q", runtime.GOOS, runtime.GOARCH, os.Getuid(), files)
	f, err := os.Open(files[0])
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	buf, err := io.ReadAll(io.LimitReader(f, maxSource))
	if err != nil {
		t.Fatal(err)
	}
	checkEncode(t, buf, files[0], "")
}

// TestEncodeCanned does the same with a small file, and with what tic of ncurses
// makes of it as the database of the system.
func TestEncodeCanned(t *testing.T) {
	own := t.TempDir()
	if out, _, status := tool(t, "", "dumb", "tic", "-V"); status != 0 || !strings.HasPrefix(out, "ncurses 6.6") {
		t.Skip("tic of ncurses 6.6 is not on PATH")
	}
	for name, text := range map[string]string{"termcap": cannedTermcap, "terminfo": cannedTerminfo} {
		t.Run(name, func(t *testing.T) {
			file, dir := filepath.Join(own, name+".src"), filepath.Join(own, name)
			if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			if out, errs, status := tool(t, "", "dumb", "tic", "-x", "-o", dir, file); status != 0 {
				t.Fatalf("tic gives the status %d: %s%s", status, out, errs)
			}
			checkEncode(t, []byte(text), file, dir)
		})
	}
}

// The canned files hold vt100 and wy60, with a part that vt100 includes.
const (
	cannedTermcap = `hailbase|a part:\
	:am:xn:co#80:it#8:cl=50\E[H\E[J:cm=5\E[%i%d;%dH:ce=\E[K:up=\E[A:
vt100|a small vt100:\
	:li#24:so=\E[7m:se=\E[m:me=\E[m:cs=\E[%i%d;%dr:ku=\EOA:tc=hailbase:
wy60|a small wyse:\
	:am:co#80:li#24:cl=\E*:cm=\E=%+ %+ :ce=\Et:so=\EG4:se=\EG0:ku=^K:
`
	cannedTerminfo = `hailbase|a part,
	am, xenl, cols#80, it#8, clear=\E[H\E[J$<50>, cup=\E[%i%p1%d;%p2%dH$<5>, el=\E[K, cuu1=\E[A,
vt100|a small vt100,
	lines#24, smso=\E[7m, rmso=\E[m, sgr0=\E[m, csr=\E[%i%p1%d;%p2%dr, kcuu1=\EOA, XX, Ext=\E[x, use=hailbase,
wy60|a small wyse,
	am, cols#80, lines#24, colors#70000, clear=\E*, cup=\E=%p1%' '%+%c%p2%' '%+%c, el=\Et, smso=\EG4, rmso=\EG0, kcuu1=^K,
`
)

// checkEncode encodes the terminals of the text buf, and compares what the
// programs of the system read from the result with what they read from the
// database own.
func checkEncode(t *testing.T, buf []byte, file, own string) {
	t.Helper()
	src, err := terminfo.NewSource(buf)
	if err != nil {
		t.Fatal(err)
	}
	count, faults := 0, 0
	for e := range src.Entries() {
		count++
		faults += len(e.Errors)
	}
	t.Logf("CASE: %s has %d entries, and %d faults in them", file, count, faults)
	dir := t.TempDir()
	// Every terminal gets a second name that no database has.
	encoded := map[string][]byte{}
	for _, term := range encodeTerms {
		ti, err := src.Decode(term)
		if err != nil {
			if own == "" {
				t.Errorf("%s: %v", term, err)
			}
			continue
		}
		encoded[term] = install(t, dir, term, ti)
		ti.Names = []string{canaryPrefix + term, "a copy of " + term}
		install(t, dir, canaryPrefix+term, ti)
	}
	install(t, dir, canary, &terminfo.Terminfo{
		Names: []string{canary, "an entry of the test"},
		Nums:  map[int]int{terminfo.Columns: canaryCols, terminfo.Lines: 45},
		Bools: map[int]bool{terminfo.AutoRightMargin: true},
		Strings: map[int][]byte{
			terminfo.CursorAddress: []byte("\x1b[%i%p1%d;%p2%dH"), terminfo.CursorUp: []byte("\x1b[A"), terminfo.ClearScreen: []byte("\x1b[J"),
		},
	})
	checkTput(t, dir, own, encoded)
	checkInfocmp(t, dir, own, encoded, checkTic(t, file, encoded))
}

// checkTput compares the answers of tput.
func checkTput(t *testing.T, dir, own string, encoded map[string][]byte) {
	t.Helper()
	termcap := false
	out, errs, status := tool(t, dir, canary, "tput", "cols")
	if status == 127 {
		t.Log("CASE: tput: the system has none")
		return
	}
	if strings.TrimSpace(out) != fmt.Sprint(canaryCols) {
		first := fmt.Sprintf("%q, %q, the status %d", out, errs, status)
		out, errs, status = tool(t, dir, canary, "tput", "co")
		if termcap = strings.TrimSpace(out) == fmt.Sprint(canaryCols); !termcap {
			t.Logf("CASE: tput: it does NOT read the file of Encode. cols gives %s, and co gives %q, %q, the status %d", first, out, errs, status)
			return
		}
	}
	t.Logf("CASE: tput: it READS the file of Encode, and takes the names of %s", map[bool]string{false: "terminfo", true: "termcap"}[termcap])
	same, other := 0, 0
	for _, term := range encodeTerms {
		if encoded[term] == nil {
			continue
		}
		for _, c := range encodeCaps {
			name := c.name
			if termcap {
				name = c.termcap
			}
			argv := append([]string{"tput"}, strings.Fields(name)...)
			want, _, wantStatus := tool(t, own, term, argv...)
			got, _, gotStatus := tool(t, dir, canaryPrefix+term, argv...)
			if got == want && gotStatus == wantStatus {
				same++
				continue
			}
			other++
			t.Errorf("%s: tput %s: the file of Encode gives %q and the status %d, and the database of the system %q and %d", term, name, got, gotStatus, want, wantStatus)
		}
	}
	t.Logf("CASE: tput: %d answers are the same, and %d differ", same, other)
}

// checkInfocmp compares the listings of infocmp. For a terminal in exact, tic of
// the system writes the bytes of Encode. A difference then comes from the way in
// which infocmp reads the text database, and it is no fault of Encode. The
// infocmp of FreeBSD does this.
func checkInfocmp(t *testing.T, dir, own string, encoded map[string][]byte, exact map[string]bool) {
	t.Helper()
	out, errs, status := tool(t, dir, canary, "infocmp", "-1", canary)
	switch {
	case status == 127:
		t.Log("CASE: infocmp: the system has none")
		return
	case !strings.Contains(out, fmt.Sprintf("cols#%d", canaryCols)) && !strings.Contains(out, fmt.Sprintf("cols#0x%x", canaryCols)):
		t.Logf("CASE: infocmp: it does NOT read the file of Encode: %.300q, %.300q, the status %d", out, errs, status)
		return
	}
	t.Log("CASE: infocmp: it READS the file of Encode")
	same, other := 0, 0
	for _, flag := range []string{"-1", "-1x"} {
		for _, term := range encodeTerms {
			if encoded[term] == nil {
				continue
			}
			want, _, _ := tool(t, own, term, "infocmp", flag, term)
			got, _, _ := tool(t, dir, term, "infocmp", flag, canaryPrefix+term)
			lost, added := difference(want, got)
			if len(lost) == 0 && len(added) == 0 && want != "" {
				same++
				continue
			}
			other++
			report := t.Errorf
			if exact[term] {
				report = t.Logf
			}
			report("%s: infocmp %s: only the database of the system has %.900q, and only the file of Encode has %.900q", term, flag, lost, added)
		}
	}
	t.Logf("CASE: infocmp: %d listings are the same, and %d differ", same, other)
}

// capability is a line of a listing that holds a capability.
var capability = regexp.MustCompile(`^\t(.*),$`)

// difference returns the capabilities that only the listing a has, and those
// that only b has.
func difference(a, b string) (onlyA, onlyB []string) {
	caps := func(s string) (list []string) {
		for line := range strings.Lines(s) {
			if m := capability.FindStringSubmatch(strings.TrimRight(line, "\n")); m != nil {
				list = append(list, m[1])
			}
		}
		return list
	}
	x, y := caps(a), caps(b)
	for _, c := range x {
		if !slices.Contains(y, c) {
			onlyA = append(onlyA, c)
		}
	}
	for _, c := range y {
		if !slices.Contains(x, c) {
			onlyB = append(onlyB, c)
		}
	}
	return onlyA, onlyB
}

// checkTic compares the files of Encode with those of tic of the system, and
// returns the terminals for which tic of ncurses writes the same bytes. A
// release of ncurses other than 6.6 can write other bytes, so only a log says
// what differs.
func checkTic(t *testing.T, file string, encoded map[string][]byte) map[string]bool {
	t.Helper()
	version, _, status := tool(t, "", "dumb", "tic", "-V")
	if status == 127 {
		t.Log("CASE: tic: the system has none")
		return nil
	}
	if !strings.HasPrefix(version, "ncurses") {
		t.Logf("CASE: tic: it is not the one of ncurses: %.200q, the status %d", version, status)
		return nil
	}
	version = strings.TrimSpace(version)
	dir := t.TempDir()
	if _, errs, status := tool(t, "", "dumb", "tic", "-x", "-o", dir, file); status != 0 {
		t.Logf("CASE: tic: %s gives the status %d for %s: %.500q", version, status, file, errs)
	}
	exact, other := map[string]bool{}, 0
	for _, term := range encodeTerms {
		if encoded[term] == nil {
			continue
		}
		var want []byte
		for _, sub := range []string{term[:1], fmt.Sprintf("%x", term[0])} {
			if b, err := os.ReadFile(filepath.Join(dir, sub, term)); err == nil {
				want = b
			}
		}
		switch {
		case want == nil:
			t.Logf("CASE: tic: %s wrote no file for %s", version, term)
		case bytes.Equal(want, encoded[term]):
			exact[term] = true
		default:
			other++
			t.Logf("CASE: tic: %s: %s writes %d bytes, and Encode %d other ones", term, version, len(want), len(encoded[term]))
			if strings.HasPrefix(version, "ncurses 6.6") {
				t.Errorf("%s: Encode does not write the bytes of tic 6.6", term)
			}
		}
	}
	t.Logf("CASE: tic: %s: %d files are the same bytes, and %d differ", version, len(exact), other)
	return exact
}
