//go:build unix

package compat

import (
	"os/exec"
	"path/filepath"
	"regexp"
	"time"
)

// ModernishSuite runs the tests of modernish under a shell.
type ModernishSuite struct {
	// Dir is the folder of modernish.
	Dir string
	// Timeout is how long one set of tests can run.
	Timeout time.Duration
	// Jobs is how many sets run at once.
	Jobs int
}

// modernishTemp matches the temporary folder that the regression tests of
// modernish make, /tmp/msh-test.XXXXXX. Its name differs from run to run.
var modernishTemp = suitePattern{re: regexp.MustCompile(`/tmp/msh-test\.[0-9A-Za-z]{6}`), repl: "/tmp/msh-test.XXXXXX"}

// Run runs the tests under the shell at the path shell, and returns the
// cases, in order: the regression tests, set by set, and then the
// features, quirks and bugs that modernish detects.
//
// Run copies the folder of modernish to a new temporary folder, and runs
// modernish from there without installing it, as "bin/modernish". The
// shell is a link named bash, so that it runs outside the POSIX mode, as
// modernish runs bash. Each set runs as "bin/modernish --test -t SET", Jobs
// sets at a time. The features run as "bin/modernish -c 'thisshellhas
// --show'". The locale is C.UTF-8, because some tests run only in a locale
// of UTF-8.
//
// On Linux, each run has a new pseudo-terminal as its controlling terminal
// and its input. modernish writes to /dev/tty when it dies, and the test
// of the bug BUG_DEVTTY opens it.
func (s ModernishSuite) Run(shell string, tests ModernishTests) (*SuiteRun, error) {
	d, err := newSuiteDir("hail-modernish-", s.Dir, "bash", shell)
	if err != nil {
		return nil, err
	}
	defer d.remove()
	run := d.newRun()
	run.patterns = append(run.patterns, modernishTemp)
	// The features run after the sets, unless tests holds none.
	n := len(tests.Sets)
	if len(tests.Caps) != 0 {
		n++
	}
	cases := make([][]SuiteCase, n)
	errs := make([]string, n)
	forEach(n, s.Jobs, func(i int) {
		if i < len(tests.Sets) {
			set := tests.Sets[i]
			out, why := s.run(d, set, "--test", "-t", set)
			cases[i], errs[i] = parseModernishTests(set, out), why
			return
		}
		// A run of modernish that died prints no features, and every
		// feature would look missing. Its features did not run.
		out, why := s.run(d, ModernishCaps, "-c", "thisshellhas --show")
		if why == "" {
			cases[i] = parseModernishCaps(tests.Caps, out)
		}
		errs[i] = why
	})
	for i := range n {
		file := ModernishCaps
		if i < len(tests.Sets) {
			file = tests.Sets[i]
		}
		run.Cases = append(run.Cases, cases[i]...)
		if errs[i] != "" {
			run.addError(file, errs[i])
		}
	}
	return run, nil
}

// run runs bin/modernish with args in the folder d, for the file of cases
// file. It returns the output, and why the run did not end well, or "".
func (s ModernishSuite) run(d suiteDir, file string, args ...string) ([]byte, string) {
	home, err := d.mkdir(filepath.Join("home", file))
	if err != nil {
		return nil, err.Error()
	}
	cmd := exec.Command(d.link, append([]string{"bin/modernish"}, args...)...)
	cmd.Dir = d.work
	cmd.Env = suiteEnv(home, home, "LANG=C.UTF-8")
	got, err := runSuiteCmd(cmd, s.Timeout, bashTerminal)
	if err != nil {
		return nil, err.Error()
	}
	return got.Stdout, failure(got)
}
