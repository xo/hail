package termcap

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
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

func TestLoadSource(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := []string{filepath.Join(dir, "missing"), filepath.Join(dir, "terminfo"), filepath.Join(dir, "termcap")}
	for file, body := range map[string]string{
		files[1]: "one|the first,\n\tam, colors#8, clear=\\E[H\\E[J,\nloop|a loop,\n\tuse=loop,\n",
		files[2]: "one|not this one:\\\n\t:Co#16:\ntwo|the second:\\\n\t:am:Co#256:cl=\\E[H\\E[2J:\n",
	} {
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string][]string{
		"one": {"am=1", "colors=8", "clear=\x1b[H\x1b[J"},
		"two": {"am=1", "colors=256", "clear=\x1b[H\x1b[2J"},
	} {
		ti, err := loadSource(files, name)
		if err != nil {
			t.Errorf("%s: expected no error, got: %v", name, err)
			continue
		}
		got := list(ti)
		for _, c := range want {
			if !slices.Contains(got, c) {
				t.Errorf("%s: expected %q, got: %q", name, c, got)
			}
		}
	}
	if _, err := loadSource(files, "three"); !errors.Is(err, ErrMissing) {
		t.Errorf("three: expected %v, got: %v", ErrMissing, err)
	}
	if _, err := loadSource(files, "loop"); err == nil || errors.Is(err, ErrMissing) {
		t.Errorf("loop: expected the error of a loop, got: %v", err)
	}
}

// TestLoadAgreesWithTput compares the terminals of FreeBSD and NetBSD with
// what tput of the system prints. tput of FreeBSD takes the names of termcap.
func TestLoadAgreesWithTput(t *testing.T) {
	t.Parallel()
	type capability struct {
		name, termcap string
		args          []int
	}
	capabilities := []capability{
		{"clear", "cl", nil}, {"cup", "cm", []int{5, 10}}, {"cup", "cm", []int{100, 200}},
		{"setaf", "AF", []int{1}}, {"setaf", "AF", []int{200}}, {"sgr0", "me", nil}, {"smso", "so", nil},
		{"csr", "cs", []int{2, 20}}, {"khome", "kh", nil}, {"kf5", "k5", nil},
	}
	if runtime.GOOS != "freebsd" && runtime.GOOS != "netbsd" {
		t.Skip("only FreeBSD and NetBSD have a database that is text")
	}
	for _, name := range []string{"xterm-256color", "xterm", "screen", "tmux", "vt100", "linux", "ansi"} {
		ti, err := load(name, noEnv)
		if err != nil {
			t.Errorf("%s: expected no error, got: %v", name, err)
			continue
		}
		if !slices.Contains(sourceFiles, ti.File) {
			t.Errorf("%s: expected a file of %q, got: %s", name, sourceFiles, ti.File)
		}
		caps := ti.StringCapsShort()
		for _, c := range capabilities {
			s, ok := caps[c.name]
			if !ok {
				continue
			}
			args := []string{c.name}
			if runtime.GOOS == "freebsd" {
				args[0] = c.termcap
			}
			params := make([]any, len(c.args))
			for i, n := range c.args {
				args, params[i] = append(args, strconv.Itoa(n)), n
			}
			cmd := exec.CommandContext(t.Context(), "tput", args...)
			cmd.Env = append(os.Environ(), "TERM="+name)
			want, err := cmd.Output()
			if err != nil {
				t.Errorf("%s: tput %q: expected no error, got: %v", name, args, err)
				continue
			}
			if got := padding.ReplaceAllString(terminfo.Printf(s, params...), ""); got != string(want) {
				t.Errorf("%s: %q: expected %q, got: %q", name, args, want, got)
			}
		}
	}
}

// padding matches a time to wait, which tput prints as no bytes.
var padding = regexp.MustCompile(`\$<[^>]*>`)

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
	bad := 0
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
	t.Logf("compared %d terminals", len(names))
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
			// Row 224 of an old terminal is the byte 0, which ends the string
			// in C (terminfo D31).
			q := question{filepath.Base(e), code, i % 224, (i * 7) % 130}
			asked = append(asked, q)
			lines = append(lines, fmt.Sprintf("param %s %s %d %d", q.name, q.code, q.a, q.b))
		}
	}
	env := []string{"TERMINFO=", "TERMINFO_DIRS=", "HOME=/nonexistent"}
	bad := 0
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
}
