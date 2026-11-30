//go:build unix

package compat

import (
	"bytes"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// OilsSuite runs the spec tests of Oils under the pinned bash and under a
// shell, as test/sh_spec.py of Oils runs them.
type OilsSuite struct {
	// Root is the folder of the copy of Oils.
	Root string
	// Bash is the pinned bash.
	Bash string
	// Timeout is how long one case can run under one shell.
	Timeout time.Duration
	// Jobs is how many files run at once.
	Jobs int
}

// The folders of the runs of one case, one for each run. Each has the same
// length, so that a case that prints the length of a path, such as
// ${#PWD}, answers the same in each.
const (
	oilsRefDir   = "a"
	oilsAgainDir = "b"
	oilsGotDir   = "c"
)

// Run runs each case of the files that are not excluded under the pinned
// bash twice, and under the shell at the path shell once. It returns the
// results by file and by case, in the order of files. An excluded file has
// no results.
//
// Each case runs as sh_spec.py runs it. The shell reads the code of the case
// from its input, in a new folder that is its working folder and $TMP. $SH is
// the path of the shell, through a link named bash. $REPO_ROOT is the copy of
// Oils, and PATH starts with its folder spec/bin, which holds helper
// programs such as argv.py, and LC_ALL is C.UTF-8. In addition to what
// sh_spec.py sets, $HOME is a new empty folder, so that a shell that a case
// starts with -i reads no file of the user.
//
// The helper programs of Oils run under python2. Where PATH has no python2,
// Run puts a program named python2 on PATH that runs them under python3
// (oilsPython2).
//
// The paths of the runs differ only by one letter, and Run replaces the
// folder of each run with $RUN in what the shells print. The cases of one
// file run one after the other, because some cases write a fixed path in
// /tmp. Each run of a case is in a session of its own, with a time limit,
// and when it ends, Run kills every process that is still in that session
// (runPipes).
func (s OilsSuite) Run(shell string, files []OilsFile) ([][]OilsResult, error) {
	tmp, err := os.MkdirTemp("", "hail-oils-")
	if err != nil {
		return nil, fmt.Errorf("making a folder for the cases: %w", err)
	}
	defer removeAll(tmp)
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return nil, fmt.Errorf("finding the folder for the cases: %w", err)
	}
	for dir, sh := range map[string]string{oilsRefDir: s.Bash, oilsAgainDir: s.Bash, oilsGotDir: shell} {
		bin := filepath.Join(tmp, dir, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			return nil, fmt.Errorf("making a folder for the shell: %w", err)
		}
		if err := os.Symlink(sh, filepath.Join(bin, "bash")); err != nil {
			return nil, fmt.Errorf("naming the shell bash: %w", err)
		}
	}
	path := filepath.Join(s.Root, "spec", "bin") + ":" + TestPath
	if py, err := python2(filepath.Join(tmp, "python")); err != nil {
		return nil, err
	} else if py != "" {
		path = filepath.Join(s.Root, "spec", "bin") + ":" + py + ":" + TestPath
	}
	results := make([][]OilsResult, len(files))
	sem := make(chan struct{}, max(1, s.Jobs))
	var wg sync.WaitGroup
	for i := range files {
		f := &files[i]
		if f.Excluded != "" {
			continue
		}
		results[i] = make([]OilsResult, len(f.Cases))
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			for j := range f.Cases {
				id := strconv.Itoa(i) + "-" + strconv.Itoa(j)
				r := &results[i][j]
				r.Ref = s.run(tmp, oilsRefDir, id, path, f, &f.Cases[j])
				r.Again = s.run(tmp, oilsAgainDir, id, path, f, &f.Cases[j])
				r.Got = s.run(tmp, oilsGotDir, id, path, f, &f.Cases[j])
			}
		}()
	}
	wg.Wait()
	return results, nil
}

// run runs one case under the shell of the folder dir in tmp.
func (s OilsSuite) run(tmp, dir, id, path string, f *OilsFile, c *OilsCase) OilsRun {
	base := filepath.Join(tmp, dir)
	caseDir := filepath.Join(base, id)
	defer removeAll(caseDir)
	work, home := filepath.Join(caseDir, "tmp"), filepath.Join(caseDir, "home")
	for _, d := range []string{work, home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return OilsRun{Err: fmt.Errorf("making a folder for the case: %w", err)}
		}
	}
	// sh_spec.py makes the folder _tmp for the files that ask for it.
	if _, ok := f.Meta["legacy_tmp_dir"]; ok {
		if err := os.Mkdir(filepath.Join(work, "_tmp"), 0o755); err != nil {
			return OilsRun{Err: fmt.Errorf("making a folder for the case: %w", err)}
		}
	}
	sh := filepath.Join(base, "bin", "bash")
	cmd := exec.Command(sh)
	cmd.Dir = work
	cmd.Env = []string{
		"HOME=" + home,
		"LC_ALL=C.UTF-8",
		"PATH=" + path,
		"REPO_ROOT=" + s.Root,
		"SH=" + sh,
		"TMP=" + work,
	}
	code := c.Code
	got, err := runPipes(cmd, &Case{Stdin: &code, TimeoutInSeconds: max(1, int(math.Ceil(s.Timeout.Seconds())))})
	if err != nil {
		return OilsRun{Err: fmt.Errorf("running %s: %w", sh, err)}
	}
	run := []byte(base)
	return OilsRun{
		Stdout:   bytes.ReplaceAll(got.Stdout, run, []byte("$RUN")),
		Stderr:   bytes.ReplaceAll(got.Stderr, run, []byte("$RUN")),
		Status:   got.ExitCode,
		Signal:   got.Signal,
		TimedOut: got.TimedOut,
	}
}

// oilsPython2 is the program python2 that runs a helper program of Oils
// under python3. The helpers are written for python2, and one of them,
// read_from_fd.py, writes bytes to sys.stdout, which python3 refuses. The
// program wraps sys.stdout so that it takes bytes too. It writes all to the
// buffer of sys.stdout, so that the output leaves in one write at the end,
// as under python2. Some cases read it from a pipe with one read. It gets
// the path of python3 as %s.
const oilsPython2 = `#!/bin/sh
exec %s -c '
import runpy, sys

class Out:
    def __init__(self, f):
        self.f = f
    def write(self, s):
        if isinstance(s, str):
            s = s.encode("utf-8", "surrogateescape")
        self.f.buffer.write(s)
    def __getattr__(self, name):
        return getattr(self.f, name)

sys.stdout = Out(sys.stdout)
sys.argv = sys.argv[1:]
runpy.run_path(sys.argv[0], run_name="__main__")
' "$@"
`

// python2 writes the program python2 (oilsPython2) in the folder dir and
// returns dir, when TestPath has a python3 and no python2. Otherwise it
// returns "".
func python2(dir string) (string, error) {
	find := func(name string) string {
		for _, d := range filepath.SplitList(TestPath) {
			p := filepath.Join(d, name)
			if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
				return p
			}
		}
		return ""
	}
	py3 := find("python3")
	if find("python2") != "" || py3 == "" {
		return "", nil
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return "", fmt.Errorf("making a folder for python2: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "python2"), fmt.Appendf(nil, oilsPython2, py3), 0o755); err != nil {
		return "", fmt.Errorf("writing python2: %w", err)
	}
	return dir, nil
}
