//go:build unix

package compat

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// YashSuite runs the POSIX tests of yash under a shell, through the
// harness of yash, tests/run-test.sh.
type YashSuite struct {
	// Dir is the folder of yash.
	Dir string
	// Bash is the pinned bash. It runs run-test.sh in its POSIX mode, for
	// every shell under test, as yash runs it for make test.
	Bash string
	// Timeout is how long one file of tests can run.
	Timeout time.Duration
	// Jobs is how many files run at once.
	Jobs int
}

// yashWorkDir matches the folder that run-test.sh makes for the cases of a
// file, tmp.$$, after the run replaced its own paths. The number differs
// from run to run.
var yashWorkDir = suitePattern{re: regexp.MustCompile(`\$WORK/tmp\.[0-9]+`), repl: "$WORK/tmp.$$"}

// yashNotChild matches the process in the error of wait for a process that
// is not a child of the shell. The tests of wait print the process of a job
// that ran in a subshell, which differs from run to run.
var yashNotChild = suitePattern{re: regexp.MustCompile(`pid [0-9]+ is not a child`), repl: "pid PID is not a child"}

// yashRunner is the script that starts run-test.sh. It gets the pinned
// bash as $0, and the shell and the file of tests as $1 and $2.
//
// Where its input is a terminal, its errors go to the terminal too, as
// when make test runs in a terminal. Otherwise the tests of signals with
// -i -m stop under bash, which waits in the background for the terminal.
// run-test.sh writes only the cases that fail to its errors, and they are
// in its result file too.
const yashRunner = `if [ -t 0 ]; then exec 2>&0; fi
exec "$0" --posix ./run-test.sh -r "$1" "$2"
`

// Run runs each test under the shell at the path shell, Jobs at a time,
// and returns the cases of every test, in order.
//
// Run copies the folder tests to a new temporary folder, and runs every
// file there, as the make file of yash does: "run-test.sh -r SHELL FILE".
// The option -r keeps the output of each case, which Run reads after the
// file ends. The shell is a link named bash. A POSIX test starts it
// through a link named sh, so that it runs in its POSIX mode, as bash does
// under that name.
//
// On Linux, each file runs with a new pseudo-terminal as its controlling
// terminal, for the tests that need one. On another system, Run skips the
// files that need a terminal.
func (s YashSuite) Run(shell string, tests []YashTest) (*SuiteRun, error) {
	d, err := newSuiteDir("hail-yash-tests-", filepath.Join(s.Dir, "tests"), "bash", shell)
	if err != nil {
		return nil, err
	}
	defer d.remove()
	run := d.newRun()
	run.patterns = append(run.patterns, yashWorkDir, yashNotChild)
	cases := make([][]SuiteCase, len(tests))
	errs := make([]string, len(tests))
	forEach(len(tests), s.Jobs, func(i int) {
		cases[i], errs[i] = s.run(d, tests[i])
	})
	for i, t := range tests {
		run.Cases = append(run.Cases, cases[i]...)
		if errs[i] != "" {
			run.addError(t.Name, errs[i])
		}
	}
	return run, nil
}

// run runs one file of tests in the folder d, and returns its cases, and
// why the file did not end well, or "".
func (s YashSuite) run(d suiteDir, t YashTest) ([]SuiteCase, string) {
	if t.Terminal && !bashTerminal {
		return nil, "the file needs a terminal, which the harness opens only on Linux"
	}
	tmpdir, err := d.mkdir(filepath.Join("tmp", t.Name))
	if err != nil {
		return nil, err.Error()
	}
	cmd := exec.Command(s.Bash, "-c", yashRunner, s.Bash, d.link, t.Name)
	cmd.Dir = d.work
	cmd.Env = suiteEnv(tmpdir, tmpdir, "LANG=C")
	got, err := runSuiteCmd(cmd, s.Timeout, bashTerminal)
	if err != nil {
		return nil, "running " + t.Name + ": " + err.Error()
	}
	why := failure(got)
	trs, err := os.ReadFile(filepath.Join(d.work, strings.TrimSuffix(t.Name, ".tst")+".trs"))
	if err != nil {
		return nil, strings.TrimPrefix(why+"\n"+err.Error(), "\n")
	}
	// run-test.sh runs the cases in the folder tmp.$$, where $$ is its own
	// process.
	work := filepath.Join(d.work, "tmp."+strconv.Itoa(cmd.Process.Pid))
	output := func(line, ext string) []byte {
		b, err := os.ReadFile(filepath.Join(work, line+"."+ext))
		if err != nil {
			return []byte("(" + err.Error() + ")")
		}
		return b
	}
	return parseYashResults(t.Name, trs, output), why
}
