package compat

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestProcessOnlyCasesExist checks that each YAML case that
// processOnlyCases names exists, so that a case renamed in brush does not
// run again without notice.
func TestProcessOnlyCasesExist(t *testing.T) {
	t.Parallel()
	for _, s := range processOnlyCases {
		if s.Why == "" {
			t.Errorf("%s: %q: the skip of D44 gives no reason", s.File, s.Name)
		}
		set, err := ReadCaseSet(filepath.Join(casesDir, filepath.FromSlash(s.File)))
		if err != nil {
			t.Error(err)
			continue
		}
		if !slices.ContainsFunc(set.Cases, func(c Case) bool { return c.Name == s.Name }) {
			t.Errorf("%s has no case %q, which processOnlyCases names", s.File, s.Name)
		}
	}
}

// TestProcessOnlySkipped checks that LoadSuite skips the YAML cases of D44,
// and only those, and gives the reason.
func TestProcessOnlySkipped(t *testing.T) {
	t.Parallel()
	entries, err := LoadSuite(casesDir, goldenDir)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	for _, e := range entries {
		why := processOnly(processOnlyCases, e.File, e.Case.Name)
		if e.ProcessOnly != (why != "") {
			t.Errorf("%s: %q: ProcessOnly is %v, want %v", e.File, e.Case.Name, e.ProcessOnly, why != "")
		}
		if e.ProcessOnly {
			n++
			if want := processOnlyReason + why; e.Skipped != want {
				t.Errorf("%s: %q: Skipped is %q, want %q", e.File, e.Case.Name, e.Skipped, want)
			}
		}
	}
	if n != len(processOnlyCases) {
		t.Errorf("LoadSuite skipped %d cases of D44, want %d", n, len(processOnlyCases))
	}
}

// TestYashProcessOnly checks which cases of the tests of signals of yash
// are skipped (D44).
func TestYashProcessOnly(t *testing.T) {
	t.Parallel()
	tests := []struct {
		file, name string
		skipped    bool
	}{
		{"sigint1-p.tst", "1017: SIGINT kills shell (subshell, other, +i +m, initially defaulted, keep -> keep)", true},
		{"sigterm6-p.tst", "6040: SIGTERM is handled by shell (cmdsub, other, -i +m, initially ignored, keep -> command)", true},
		{"sighup3-p.tst", "3060: SIGHUP spares shell (async, other, +i -m, initially defaulted, ignore -> ignore)", true},
		{"sigint1-p.tst", "1000: SIGINT kills shell (main, self, +i +m, initially defaulted, keep -> keep)", false},
		{"sigint1-p.tst", "1030: SIGINT kills child process (subshell, other, +i +m, initially defaulted, keep -> keep)", false},
		{"sigint1-p.tst", "1080: SIGINT kills execed process (async, other, +i +m, initially defaulted, keep -> keep)", false},
		{"trap-p.tst", "12: SIGINT kills shell (subshell, other, ", false},
		{"exec-p.tst", "55: process ID of executed process", true},
		{"exec-p.tst", "60: exec in subshell", false},
	}
	for _, tt := range tests {
		if got := YashProcessOnly(tt.file, tt.name) != ""; got != tt.skipped {
			t.Errorf("YashProcessOnly(%q, %q) skips %v, want %v", tt.file, tt.name, got, tt.skipped)
		}
	}
}

// TestMarkProcessOnly checks that MarkProcessOnly marks the comparisons of
// the cases of D44, and only those.
func TestMarkProcessOnly(t *testing.T) {
	t.Parallel()
	cmps := []SuiteComparison{
		{File: "semantics", Name: "semantics.background.pid"},
		{File: "semantics", Name: "semantics.background"},
	}
	MarkProcessOnly(cmps, SmooshProcessOnly)
	if cmps[0].ProcessOnly != whyJobPID || cmps[1].ProcessOnly != "" {
		t.Errorf("MarkProcessOnly() gave %q and %q, want %q and \"\"", cmps[0].ProcessOnly, cmps[1].ProcessOnly, whyJobPID)
	}
}

// fetchedSuite returns the folder of the fetched suite name in ProgramsDir.
// The test skips when the folder is not there, or when check refuses it,
// because the suites are fetched outside the repository.
func fetchedSuite(t *testing.T, name string, check func(dir string) error) string {
	t.Helper()
	dir := filepath.Join(ProgramsDir, name)
	if _, err := os.Stat(dir); err != nil {
		t.Skipf("%s is not there. Fetch it as CONTRIBUTING.md says", dir)
	}
	if err := check(dir); err != nil {
		t.Skip(err)
	}
	return dir
}

// fileHolds fails the test unless the file at path holds text.
func fileHolds(t *testing.T, path, text, list string) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Error(err)
		return
	}
	if !bytes.Contains(body, []byte(text)) {
		t.Errorf("%s holds no %q, which %s names", path, text, list)
	}
}

// TestOilsProcessOnlyCasesExist checks that LoadOilsFiles takes each case
// that oilsProcessOnly names out of a copy of Oils at the pin.
func TestOilsProcessOnlyCasesExist(t *testing.T) {
	t.Parallel()
	root := fetchedSuite(t, "oils", func(dir string) error {
		_, err := LoadOilsFiles(dir)
		return err
	})
	files, err := LoadOilsFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	var got []ProcessSkip
	for _, f := range files {
		got = append(got, f.ProcessOnly...)
		for _, c := range f.Cases {
			if processOnly(oilsProcessOnly, f.Name, c.Name) != "" {
				t.Errorf("%s: %q is a case of D44, and it runs", f.Name, c.Name)
			}
		}
	}
	for _, s := range oilsProcessOnly {
		if !slices.Contains(got, s) {
			t.Errorf("%s has no case %q, which oilsProcessOnly names", s.File, s.Name)
		}
	}
}

// TestPosixProcessOnlyCasesExist checks that each case of yash, smoosh and
// modernish that a list of D44 names is in a copy of its suite at the pin.
func TestPosixProcessOnlyCasesExist(t *testing.T) {
	t.Parallel()
	t.Run("yash", func(t *testing.T) {
		t.Parallel()
		dir := fetchedSuite(t, "yash", func(dir string) error { return CheckSuitePin(dir, YashPin) })
		for _, s := range yashProcessOnly {
			line, title, _ := strings.Cut(s.Name, ": ")
			n, err := strconv.Atoi(line)
			if err != nil {
				t.Errorf("%s: %q does not start with a line: %v", s.File, s.Name, err)
				continue
			}
			body, err := os.ReadFile(filepath.Join(dir, "tests", s.File))
			if err != nil {
				t.Error(err)
				continue
			}
			lines := strings.Split(string(body), "\n")
			if n < 1 || n > len(lines) || !strings.Contains(lines[n-1], "'"+title+"'") {
				t.Errorf("line %d of %s holds no case %q, which yashProcessOnly names", n, s.File, title)
			}
		}
		// YashProcessOnly skips the cases of signals that send the signal
		// to $PPID from inside a subshell.
		fileHolds(t, filepath.Join(dir, "tests", "signal.sh"), `send="\"\$TESTEE\" -c 'kill -s $signal \$PPID'"`, "YashProcessOnly")
	})
	t.Run("smoosh", func(t *testing.T) {
		t.Parallel()
		dir := fetchedSuite(t, "smoosh", func(dir string) error { return CheckSuitePin(dir, SmooshPin) })
		for _, s := range smooshProcessOnly {
			if !strings.HasPrefix(s.Name, s.File+".") {
				t.Errorf("%q is not in the group %s", s.Name, s.File)
			}
			if _, err := os.Stat(filepath.Join(dir, "tests", "shell", s.Name+".test")); err != nil {
				t.Errorf("smoosh has no test %q, which smooshProcessOnly names: %v", s.Name, err)
			}
		}
	})
	t.Run("modernish", func(t *testing.T) {
		t.Parallel()
		dir := fetchedSuite(t, "modernish", func(dir string) error { return CheckSuitePin(dir, ModernishPin) })
		for _, s := range modernishProcessOnly {
			if s.File == ModernishCaps {
				if _, err := os.Stat(filepath.Join(dir, "lib", "modernish", "cap", s.Name+".t")); err != nil {
					t.Errorf("modernish has no test %q, which modernishProcessOnly names: %v", s.Name, err)
				}
				continue
			}
			n, title, _ := strings.Cut(s.Name, ": ")
			modernishHasTest(t, dir, s.File, n, title)
		}
		for set, numbers := range modernishPIDTests {
			for _, n := range numbers {
				modernishHasTest(t, dir, set, n, "get shell PID (")
			}
		}
	})
}

// modernishTitle matches the line that starts a test of modernish.
var modernishTitle = regexp.MustCompile(`(?m)^TEST title=(?:'([^']*)'|"([^"]*)")`)

// modernishHasTest fails the test unless the test number n of the set of
// modernish in dir has a title that starts with title. modernish numbers
// the tests of a set in order, from 001.
func modernishHasTest(t *testing.T, dir, set, n, title string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(dir, "lib", "modernish", "tst", set+".t"))
	if err != nil {
		t.Error(err)
		return
	}
	i, err := strconv.Atoi(n)
	if err != nil {
		t.Errorf("%s: %q is not the number of a test: %v", set, n, err)
		return
	}
	titles := modernishTitle.FindAllSubmatch(body, -1)
	if i < 1 || i > len(titles) {
		t.Errorf("the set %s of modernish has %d tests, and no test %s", set, len(titles), n)
		return
	}
	got := string(titles[i-1][1]) + string(titles[i-1][2])
	if !strings.HasPrefix(got, title) {
		t.Errorf("the test %s of the set %s of modernish is %q, want %q", n, set, got, title)
	}
}

// TestProgramProcessOnlyTestsExist checks that each test of a program that
// the list of D44 of the program names is in its suite, in a copy of the
// program at the pin.
func TestProgramProcessOnlyTestsExist(t *testing.T) {
	t.Parallel()
	for _, name := range ProgramNames() {
		p := Programs[name]
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			skips := programProcessOnly[name]
			if len(skips) == 0 {
				t.Skip("the list of D44 is empty")
			}
			dir := fetchedSuite(t, name, p.Check)
			for _, s := range skips {
				fileHolds(t, filepath.Join(dir, filepath.FromSlash(s.File)), s.Name, "the list of D44 of "+name)
			}
		})
	}
}
