package termcap

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/xo/terminfo"

	"github.com/xo/hail/guests/tmux/internal/oracletest"
)

const database = "/usr/share/terminfo"

func noEnv(string) string { return "" }

func TestReadRefusesABadName(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", ".", "..", "../x/xterm", "x/xterm", `x\y`, "no-such-terminal"} {
		if caps, err := Read(name, noEnv); !errors.Is(err, ErrMissing) {
			t.Errorf("%q: expected %v, got: %d capabilities, %v", name, ErrMissing, len(caps), err)
		}
	}
}

func TestReadFindsTheDatabaseOfTheUser(t *testing.T) {
	t.Parallel()
	body, err := os.ReadFile(filepath.Join(database, "x", "xterm-256color"))
	if err != nil {
		t.Skip("no database of terminals on this system")
	}
	for name, folder := range map[string]string{"TERMINFO": "", "HOME": ".terminfo", "TERMINFO_DIRS": ""} {
		dir := t.TempDir()
		at := filepath.Join(dir, folder, "m")
		if err := os.MkdirAll(at, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(at, "my-terminal"), body, 0o644); err != nil {
			t.Fatal(err)
		}
		caps, err := Read("my-terminal", func(s string) string {
			if s == name {
				return dir
			}
			return ""
		})
		if err != nil || !slices.Contains(caps, "colors=256") {
			t.Errorf("%s: expected 256 colors, got: %q, %v", name, caps, err)
		}
	}
}

// sortPairs sorts the pairs of an acsc by their first byte, as xo/terminfo
// does. The order means nothing to tmux, but the last of two pairs with the
// same first byte wins.
func sortPairs(capability string) string {
	pairs, ok := strings.CutPrefix(capability, "acsc=")
	if !ok {
		return capability
	}
	to := map[byte]byte{}
	for i := 0; i+1 < len(pairs); i += 2 {
		to[pairs[i]] = pairs[i+1]
	}
	sorted := []byte("acsc=")
	for _, from := range slices.Sorted(maps.Keys(to)) {
		sorted = append(sorted, from, to[from])
	}
	if len(pairs)%2 == 1 {
		sorted = append(sorted, pairs[len(pairs)-1])
	}
	return string(sorted)
}

func TestSortPairs(t *testing.T) {
	t.Parallel()
	for s, want := range map[string]string{
		"acsc=": "acsc=", "am=1": "am=1", "acsc=x-q-x+": "acsc=q-x+", "acsc=x|q-y": "acsc=q-x|y",
		// These are of hurd and rxvt-unicode in Ubuntu 24.04.
		"acsc=++,,--..00ii``aaffgg":     "acsc=++,,--..00``aaffggii",
		"acsc=``aaffggjj-A.B+C,D0EhFiG": "acsc=+C,D-A.B0E``aaffgghFiGjj",
	} {
		if got := sortPairs(s); got != want {
			t.Errorf("%q: expected %q, got: %q", s, want, got)
		}
	}
}

// TestReadAgreesWithNcurses reads every terminal of this system.
func TestReadAgreesWithNcurses(t *testing.T) {
	t.Parallel()
	bin := oracletest.Build(t, "termcap", "-lncursesw", "-ltinfo")
	var names []string
	err := filepath.WalkDir(database, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			names = append(names, d.Name())
		}
		return err
	})
	if err != nil || len(names) == 0 {
		t.Skipf("no database of terminals on this system: %v", err)
	}
	asked := make([]string, len(codes))
	for i, c := range codes {
		asked[i] = string("snf"[c.kind]) + ":" + c.name
	}
	env := []string{"TERMINFO=", "TERMINFO_DIRS=", "HOME=/nonexistent"}
	lines := append([]string{strings.Join(asked, " ")}, names...)
	bad, empty := 0, 0
	for i, a := range oracletest.Ask(t, bin, env, lines)[1:] {
		got, err := Read(names[i], noEnv)
		var want []string
		var wantErr error
		switch a {
		case "error 0":
			wantErr = ErrMissing
		case "error 1":
			wantErr = ErrHardcopy
		default:
			for f := range strings.FieldsSeq(a) {
				b, err := hex.DecodeString(f)
				if err != nil {
					t.Fatal(err)
				}
				want = append(want, sortPairs(string(b)))
			}
		}
		if i := slices.Index(want, "acsc="); i >= 0 && !slices.Contains(got, "acsc=") {
			// xo/terminfo v1.3.1 reads an empty acsc as an absent one (W278).
			want = slices.Delete(want, i, i+1)
			empty++
		}
		if !errors.Is(err, wantErr) || !slices.Equal(got, want) {
			if bad++; bad <= 10 {
				t.Errorf("%s: expected %v, got: %v", names[i], wantErr, err)
				for _, s := range want {
					if !slices.Contains(got, s) {
						t.Errorf("  only ncurses has %q", s)
					}
				}
				for _, s := range got {
					if !slices.Contains(want, s) {
						t.Errorf("  only Read has %q", s)
					}
				}
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d terminals differ", bad, len(names))
	}
	t.Logf("compared %d terminals, %d without their empty acsc", len(names), empty)
}

// TestParametersAgreeWithNcurses expands the capabilities with two numbers of
// each terminal, because the port expands them with xo/terminfo.
func TestParametersAgreeWithNcurses(t *testing.T) {
	t.Parallel()
	bin := oracletest.Build(t, "termcap", "-lncursesw", "-ltinfo")
	entries, err := filepath.Glob(filepath.Join(database, "[adklmprstvwx]", "*"))
	if err != nil || len(entries) == 0 {
		t.Skip("no database of terminals on this system")
	}
	type question struct {
		name, code string
		a, b       int
	}
	capabilities := []string{"cup", "csr", "setaf", "setab", "cuf", "ech", "indn", "initc"}
	asked := make([]question, 0, len(entries)*len(capabilities))
	lines := make([]string, 1, cap(asked)+1)
	for i, e := range entries {
		for _, code := range capabilities {
			q := question{filepath.Base(e), code, i % 300, (i * 7) % 130}
			asked = append(asked, q)
			lines = append(lines, fmt.Sprintf("param %s %s %d %d", q.name, q.code, q.a, q.b))
		}
	}
	env := []string{"TERMINFO=", "TERMINFO_DIRS=", "HOME=/nonexistent"}
	bad, skipped := 0, 0
	for i, a := range oracletest.Ask(t, bin, env, lines)[1:] {
		q := asked[i]
		ti, err := load(q.name, noEnv)
		if err != nil {
			t.Errorf("%s: expected no error, got: %v", q.name, err)
			continue
		}
		s, ok := ti.StringCapsShort()[q.code]
		if !ok || a == "" {
			continue
		}
		if faulty(string(s)) {
			skipped++
			continue
		}
		want, _ := hex.DecodeString(a)
		if got := terminfo.Printf(s, q.a, q.b); got != string(want) {
			if bad++; bad <= 15 {
				t.Errorf("%s %s(%d, %d) %q: expected %q, got: %q", q.name, q.code, q.a, q.b, s, want, got)
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d differ", bad, len(asked))
	}
	t.Logf("skipped %d of %d, for W278", skipped, len(asked))
}

// faulty reports whether xo/terminfo v1.3.1 is known to expand s in another
// way than ncurses (W278).
func faulty(s string) bool {
	for _, part := range []string{"%c", "%i%i", "%&%t", "%?%p1%t"} {
		if strings.Contains(s, part) {
			return true
		}
	}
	return false
}
