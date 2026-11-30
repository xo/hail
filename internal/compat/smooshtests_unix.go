//go:build unix

package compat

import (
	"os/exec"
	"path/filepath"
	"time"
)

// SmooshSuite runs the shell tests of smoosh under a shell.
type SmooshSuite struct {
	// Dir is the folder of smoosh.
	Dir string
	// Timeout is how long one test can run.
	Timeout time.Duration
	// Jobs is how many tests run at once.
	Jobs int
}

// Run runs each test under the shell at the path shell, Jobs at a time,
// and returns the case of every test, in order.
//
// Run copies the folder tests to a new temporary folder, and runs every
// test as tests/shell_tests.sh of smoosh runs it: "$TEST_SHELL NAME.test"
// in an empty folder of its own. The shell is a link named sh, so that it
// runs in its POSIX mode, as bash does under that name. $TEST_SHELL names
// the link too, and $TEST_UTIL names the folder of the helper programs of
// smoosh. The input of a test is /dev/null.
//
// The folder of each test has the name of the test, so that a path that a
// test prints is the same under each shell, once the run replaced its own
// paths.
func (s SmooshSuite) Run(shell string, tests []SmooshTest) (*SuiteRun, error) {
	d, err := newSuiteDir("hail-smoosh-tests-", filepath.Join(s.Dir, "tests"), "sh", shell)
	if err != nil {
		return nil, err
	}
	defer d.remove()
	run := d.newRun()
	cases := make([]SuiteCase, len(tests))
	errs := make([]string, len(tests))
	forEach(len(tests), s.Jobs, func(i int) {
		cases[i], errs[i] = s.run(d, tests[i])
	})
	for i, c := range cases {
		if errs[i] != "" {
			run.addError(c.File, tests[i].Name+": "+errs[i])
			continue
		}
		run.Cases = append(run.Cases, c)
	}
	return run, nil
}

// run runs one test in the folder d, and returns its case, or why it could
// not run.
func (s SmooshSuite) run(d suiteDir, t SmooshTest) (SuiteCase, string) {
	dir, err := d.mkdir(filepath.Join("case", t.Name))
	if err != nil {
		return SuiteCase{}, err.Error()
	}
	home, err := d.mkdir("home")
	if err != nil {
		return SuiteCase{}, err.Error()
	}
	tmpdir, err := d.mkdir(filepath.Join("tmp", t.Name))
	if err != nil {
		return SuiteCase{}, err.Error()
	}
	cmd := exec.Command(d.link, filepath.Join(d.work, "shell", t.Name+".test"))
	cmd.Dir = dir
	cmd.Env = suiteEnv(home, tmpdir, "LANG=C", "TEST_SHELL="+d.link, "TEST_UTIL="+filepath.Join(d.work, "util"))
	got, err := runSuiteCmd(cmd, s.Timeout, false)
	if err != nil {
		return SuiteCase{}, err.Error()
	}
	return t.judge(got), ""
}
