//go:build unix

package compat

import (
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ProgramSuite runs the test suite of a program under a shell.
type ProgramSuite struct {
	// Program is the program.
	Program *Program
	// Dir is the folder of the program, which contrib/fetch-programs.sh
	// fills.
	Dir string
	// Timeout is how long one suite can run.
	Timeout time.Duration
	// Jobs is how many suites run at once.
	Jobs int
}

// Run runs each suite under the shell at the path shell, Jobs at a time,
// and returns the result of each, in the order of suites.
//
// The shell gets the name bash, in a folder that comes first in PATH, so
// that a script that starts with "#!/usr/bin/env bash" runs under it. Each
// suite runs in a new temporary folder, with its own home folder and
// TMPDIR, in a session of its own, with a time limit. When it ends, Run
// kills every process that is still in that session, as for a YAML case
// (runPipes).
//
// For bats and bash-completion, Run first copies the program to a new
// temporary folder, so that what a suite writes there does not reach the
// pinned copy or another run. For git, the build is too large to copy. The
// scripts of the build and of the tests run the shell through the link
// hail-shell in the folder of git, so Run points that link at the shell for
// the run, and at the pinned bash when it ends. Each test script of git
// gets its own folder for its trash folder and its results.
func (s ProgramSuite) Run(shell, bash string, suites []string) ([]SuiteResult, error) {
	tmp, err := os.MkdirTemp("", "hail-program-")
	if err != nil {
		return nil, fmt.Errorf("making a folder for %s: %w", s.Program.Name, err)
	}
	defer removeAll(tmp)
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return nil, fmt.Errorf("finding the folder for %s: %w", s.Program.Name, err)
	}
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		return nil, fmt.Errorf("making a folder for the shell: %w", err)
	}
	link := filepath.Join(bin, "bash")
	if err := os.Symlink(shell, link); err != nil {
		return nil, fmt.Errorf("naming the shell bash: %w", err)
	}
	dir := s.Dir
	switch s.Program.Name {
	case "git":
		hailShell := filepath.Join(s.Dir, "hail-shell")
		if err := relink(shell, hailShell); err != nil {
			return nil, err
		}
		defer func() { _ = relink(bash, hailShell) }()
	default:
		dir = filepath.Join(tmp, s.Program.Name)
		if err := copyTree(s.Dir, dir); err != nil {
			return nil, err
		}
	}
	results := make([]SuiteResult, len(suites))
	sem := make(chan struct{}, max(1, s.Jobs))
	var wg sync.WaitGroup
	for i, suite := range suites {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = s.run(dir, bin, tmp, suite)
		}()
	}
	wg.Wait()
	return results, nil
}

// relink points the symbolic link at path to target.
func relink(target, path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("pointing %s at %s: %w", path, target, err)
	}
	if err := os.Symlink(target, path); err != nil {
		return fmt.Errorf("pointing %s at %s: %w", path, target, err)
	}
	return nil
}

// run runs one suite of the program in dir, with the folder bin first in
// PATH. The folder root holds dir or bin.
func (s ProgramSuite) run(dir, bin, root, suite string) SuiteResult {
	r := SuiteResult{Suite: suite}
	tmp, err := os.MkdirTemp("", "hail-suite-")
	if err != nil {
		r.Err = fmt.Errorf("making a folder for %s: %w", suite, err)
		return r
	}
	defer removeAll(tmp)
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		r.Err = fmt.Errorf("finding the folder for %s: %w", suite, err)
		return r
	}
	home, private, work := filepath.Join(tmp, "home"), filepath.Join(tmp, "tmp"), filepath.Join(tmp, "work")
	for _, d := range []string{home, private, work} {
		if err := os.Mkdir(d, 0o755); err != nil {
			r.Err = fmt.Errorf("making a folder for %s: %w", suite, err)
			return r
		}
	}
	env := []string{
		"HOME=" + home,
		"LANG=" + bashTestLang,
		"PATH=" + bin + ":" + TestPath,
		"TMPDIR=" + private,
		// The suite of bats runs tput, which needs a terminal type.
		"TERM=xterm",
	}
	for _, k := range []string{"USER", "LOGNAME"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	var cmd *exec.Cmd
	junit := filepath.Join(tmp, "junit.xml")
	switch s.Program.Name {
	case "bats":
		cmd = exec.Command(filepath.Join(dir, "bin", "bats"), "--tap", filepath.Join(dir, suite))
		cmd.Dir = work
	case "bash-completion":
		// The tests start "$BASH_COMPLETION_TEST_BASH --norc" on a
		// pseudo-terminal through pexpect, and drive it as a user would.
		cmd = exec.Command("python3", "-m", "pytest", "-p", "no:cacheprovider", "-q", "--junitxml="+junit, filepath.Join(dir, suite))
		cmd.Dir = filepath.Join(dir, "test")
		env = append(env,
			"BASH_COMPLETION_TEST_BASH="+filepath.Join(bin, "bash"),
			"PYTEST_DISABLE_PLUGIN_AUTOLOAD=1",
			"PYTHONDONTWRITEBYTECODE=1",
		)
	case "git":
		cmd = exec.Command(filepath.Join(dir, "hail-shell"), filepath.Base(suite), "--root="+work)
		cmd.Dir = filepath.Join(dir, "t")
		env = append(env, "TEST_OUTPUT_DIRECTORY="+tmp)
	default:
		r.Err = fmt.Errorf("running %s: the harness does not know how to run %s", suite, s.Program.Name)
		return r
	}
	cmd.Env = env
	got, err := runPipes(cmd, &Case{TimeoutInSeconds: int(math.Ceil(s.Timeout.Seconds()))})
	if err != nil {
		r.Err = fmt.Errorf("running %s: %w", suite, err)
		return r
	}
	r.TimedOut = got.TimedOut
	out := append(got.Stdout, got.Stderr...)
	if s.Program.Name == "bash-completion" {
		data, err := os.ReadFile(junit)
		if err == nil {
			r.Tests, err = ParseJUnit(data)
		}
		if err != nil {
			r.Err = fmt.Errorf("reading the report of %s: %w", suite, err)
		}
	} else {
		r.Tests = ParseTAP(got.Stdout)
		r.SkippedAll = len(r.Tests) == 0 && SkipsAll(got.Stdout)
	}
	// Some names of tests hold the temporary folder of their run, which
	// differs between the runs of bash and of the shell.
	for i := range r.Tests {
		name := strings.ReplaceAll(r.Tests[i].Name, tmp, "$TMP")
		r.Tests[i].Name = strings.ReplaceAll(name, root, "$TMP")
	}
	if (len(r.Tests) == 0 && !r.SkippedAll) || r.TimedOut || r.Err != nil {
		r.Output = out
	}
	return r
}
