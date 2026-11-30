//go:build unix

package compat

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// suiteDir is the temporary folder of one run of a suite under one shell.
type suiteDir struct {
	// tmp is the folder, without symbolic links, because some cases print
	// the folder that they run in as pwd -P gives it.
	tmp string
	// work is the copy of the suite in tmp.
	work string
	// link is a symbolic link in tmp/bin to the shell.
	link string
}

// newSuiteDir makes a temporary folder, copies the folder src of a suite
// into it as the folder work, and makes a symbolic link with the name name
// to the shell. A run writes into its copy only, so that what one run
// leaves behind does not reach another. Call remove when the run ends.
func newSuiteDir(prefix, src, name, shell string) (suiteDir, error) {
	tmp, err := os.MkdirTemp("", prefix)
	if err != nil {
		return suiteDir{}, fmt.Errorf("making a folder for the suite: %w", err)
	}
	d := suiteDir{tmp: tmp}
	if d.tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		removeAll(tmp)
		return suiteDir{}, fmt.Errorf("finding the folder for the suite: %w", err)
	}
	d.work = filepath.Join(d.tmp, "work")
	if err := copyTree(src, d.work); err != nil {
		d.remove()
		return suiteDir{}, err
	}
	bin := filepath.Join(d.tmp, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		d.remove()
		return suiteDir{}, fmt.Errorf("making a folder for the shell: %w", err)
	}
	d.link = filepath.Join(bin, name)
	if err := os.Symlink(shell, d.link); err != nil {
		d.remove()
		return suiteDir{}, fmt.Errorf("naming the shell %s: %w", name, err)
	}
	return d, nil
}

// remove removes the folder.
func (d suiteDir) remove() {
	removeAll(d.tmp)
}

// mkdir makes the folder name in the folder, and returns its path.
func (d suiteDir) mkdir(name string) (string, error) {
	path := filepath.Join(d.tmp, name)
	if err := os.MkdirAll(path, 0o755); err != nil {
		return "", fmt.Errorf("making a folder for the suite: %w", err)
	}
	return path, nil
}

// newRun returns a run whose output names the paths of the folder by
// $WORK, $SHELL and $TMP, in that order, because $TMP holds the others. It
// also replaces the process in the warning of bash that it cannot take the
// terminal, which differs from run to run (suitePID).
func (d suiteDir) newRun() *SuiteRun {
	return &SuiteRun{
		paths:    [][2]string{{d.work, "$WORK"}, {d.link, "$SHELL"}, {d.tmp, "$TMP"}},
		patterns: []suitePattern{suitePID},
	}
}

// suitePID matches the process in the warning "cannot set terminal process
// group (1234)" that bash and hail print when an interactive shell or a
// shell with job control cannot take the terminal.
var suitePID = suitePattern{re: regexp.MustCompile(`terminal process group \([0-9]+\)`), repl: "terminal process group (PID)"}

// suiteEnv returns the environment that every case of a suite starts with:
// a fixed PATH, HOME and TMPDIR, and USER and LOGNAME from the harness,
// and then the variables of more.
func suiteEnv(home, tmpdir string, more ...string) []string {
	env := []string{"HOME=" + home, "PATH=" + TestPath, "TMPDIR=" + tmpdir}
	for _, k := range []string{"USER", "LOGNAME"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return append(env, more...)
}

// runSuiteCmd runs cmd in a session of its own, with a time limit, as for
// a YAML case (runPipes). With terminal, on Linux, the session gets a new
// pseudo-terminal as its controlling terminal and its input
// (attachTerminal). Otherwise the input is /dev/null.
func runSuiteCmd(cmd *exec.Cmd, timeout time.Duration, terminal bool) (GoldenCase, error) {
	if terminal {
		closeTerminal, err := attachTerminal(cmd)
		if err != nil {
			return GoldenCase{}, fmt.Errorf("opening a terminal: %w", err)
		}
		defer closeTerminal()
	}
	return runPipes(cmd, &Case{TimeoutInSeconds: int(math.Ceil(timeout.Seconds()))})
}

// forEach calls f with each index below n, jobs at a time, and waits for
// every call to end.
func forEach(n, jobs int, f func(i int)) {
	sem := make(chan struct{}, max(1, jobs))
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			f(i)
		}()
	}
	wg.Wait()
}

// failure describes a run that did not end well: it ran past its time
// limit, or ended with a status that is not 0. It returns "" for a run
// that ended well. The text holds the last lines of the output.
func failure(got GoldenCase) string {
	var why string
	switch {
	case got.TimedOut:
		why = "the run ran past its time limit"
	case got.Signal != "":
		why = "the run ended by the signal " + got.Signal
	case got.ExitCode != 0:
		why = fmt.Sprintf("the run ended with the status %d", got.ExitCode)
	default:
		return ""
	}
	if out := append(append([]byte(nil), got.Stdout...), got.Stderr...); len(out) != 0 {
		why += ". The last lines of its output:\n" + lastLines(out, bashDiffLines)
	}
	return why
}
