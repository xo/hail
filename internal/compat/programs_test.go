package compat

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestParseTAP(t *testing.T) {
	t.Parallel()
	out := "1..6\n" +
		"ok 1 first\n" +
		"not ok 2 second\n" +
		"# (in test file x.bats, line 3)\n" +
		"#   `false' failed\n" +
		"ok 3 - git style # skip missing prereq\n" +
		"not ok 4 - known # TODO known breakage\n" +
		"ok 5 first\n" +
		"# a comment after a test that passed\n" +
		"ok 6\n" +
		"ok 7 # skip setup (missing GETTEXT_ISO_LOCALE)\n"
	want := []TestResult{
		{Name: "first", Status: TestPassed},
		{Name: "second", Status: TestFailed, Output: "# (in test file x.bats, line 3)\n#   `false' failed\n"},
		{Name: "git style", Status: TestSkipped},
		{Name: "known", Status: TestSkipped},
		{Name: "first (2)", Status: TestPassed},
		{Name: "", Status: TestPassed},
		{Name: " (2)", Status: TestSkipped},
	}
	if got := ParseTAP([]byte(out)); !slices.Equal(got, want) {
		t.Errorf("ParseTAP() =\n%+v\nwant\n%+v", got, want)
	}
	if !SkipsAll([]byte("1..0 # SKIP no httpd\n")) || SkipsAll([]byte(out)) {
		t.Error("SkipsAll() does not tell a plan that skips every test")
	}
}

func TestParseJUnit(t *testing.T) {
	t.Parallel()
	data := `<?xml version="1.0" encoding="utf-8"?>
<testsuites><testsuite name="pytest" tests="4">
<testcase classname="t.test_ls.TestLs" name="test_1" time="0.1"/>
<testcase classname="t.test_ls.TestLs" name="test_2" time="0.1"><failure message="assert 1 == 2">details</failure></testcase>
<testcase classname="t.test_ls.TestLs" name="test_3" time="0.1"><error message="setup">trace</error></testcase>
<testcase classname="t.test_ls.TestLs" name="test_4" time="0.1"><skipped type="pytest.skip" message="Command not found"/></testcase>
</testsuite></testsuites>`
	want := []TestResult{
		{Name: "TestLs::test_1", Status: TestPassed},
		{Name: "TestLs::test_2", Status: TestFailed, Output: "assert 1 == 2\ndetails"},
		{Name: "TestLs::test_3", Status: TestFailed, Output: "setup\ntrace"},
		{Name: "TestLs::test_4", Status: TestSkipped},
	}
	got, err := ParseJUnit([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("ParseJUnit() =\n%+v\nwant\n%+v", got, want)
	}
	if _, err := ParseJUnit([]byte("<testsuites>")); err == nil {
		t.Error("ParseJUnit() of a broken report returned no error")
	}
}

func TestPairTests(t *testing.T) {
	t.Parallel()
	// process is a test of bats that passes only when a subshell is a
	// process (D44).
	const process = "Don't wait for disowned background jobs to finish because of open FDs (#205)"
	ref := SuiteResult{Suite: "test/bats.bats", Tests: []TestResult{
		{Name: "both", Status: TestPassed},
		{Name: "shell fails", Status: TestPassed},
		{Name: "bash fails", Status: TestFailed},
		{Name: "skipped", Status: TestSkipped},
		{Name: "missing", Status: TestPassed},
		{Name: process, Status: TestPassed},
	}}
	got := SuiteResult{Tests: []TestResult{
		{Name: "both", Status: TestPassed},
		{Name: "shell fails", Status: TestFailed},
		{Name: "bash fails", Status: TestPassed},
		{Name: "skipped", Status: TestFailed},
		{Name: process, Status: TestFailed},
	}}
	pairs, c := Programs["bats"].PairTests(ref, got)
	want := SuiteCounts{Tests: 4, Bash: 3, Shell: 2, Both: 1, ShellOnly: 2, BashFailed: 1, ProcessOnly: 1}
	if c != want {
		t.Errorf("PairTests() counts = %+v, want %+v", c, want)
	}
	var names []string
	for _, pair := range pairs {
		names = append(names, pair.Name)
	}
	if want := []string{"both", "shell fails", "bash fails", "missing", process}; !slices.Equal(names, want) {
		t.Errorf("PairTests() pairs = %q, want %q", names, want)
	}
	if pairs[3].Shell.Status != TestFailed {
		t.Errorf("a test that the shell did not report is %v, want TestFailed", pairs[3].Shell.Status)
	}
	if pairs[4].ProcessOnly != whyProcFD {
		t.Errorf("the test of D44 has ProcessOnly %q, want %q", pairs[4].ProcessOnly, whyProcFD)
	}
}

func TestProgramSuites(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, f := range []string{"test/t/test_a.py", "test/t/unit/test_unit_b.py", "test/t/conftest.py", "bash_completion"} {
		path := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("    18 # x-release-please-minor\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p := Programs["bash-completion"]
	if err := p.Check(dir); err != nil {
		t.Errorf("Check() = %v", err)
	}
	if err := Programs["git"].Check(dir); err == nil {
		t.Error("Check() of git in a folder without git returned no error")
	}
	got, err := p.Suites(dir)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"test/t/test_a.py", "test/t/unit/test_unit_b.py"}; !slices.Equal(got, want) {
		t.Errorf("Suites() = %q, want %q", got, want)
	}
}

// TestProgramPinsAgree fails when contrib/fetch-programs.sh fetches another
// release of a program than Programs names.
func TestProgramPinsAgree(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(filepath.Join("..", "..", "contrib", "fetch-programs.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range ProgramNames() {
		p := Programs[name]
		re := regexp.MustCompile(`(?m)^file\[` + regexp.QuoteMeta(name) + `\]=(.*)$`)
		m := re.FindSubmatch(data)
		if m == nil {
			t.Errorf("fetch-programs.sh does not fetch %s", name)
			continue
		}
		if !strings.Contains(string(m[1]), "-"+p.Version+".tar.") {
			t.Errorf("fetch-programs.sh fetches %s, and the pin of %s is %s", m[1], name, p.Version)
		}
	}
}
