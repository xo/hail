//go:build unix

package compat

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// BashSuite runs the tests of bash, as the make target check of bash runs
// them, under a shell.
type BashSuite struct {
	// Dir is the folder tests of a build of bash.
	Dir string
	// BuildDir is the folder of the build, which the tests get as
	// $BUILD_DIR.
	BuildDir string
	// Timeout is how long one test can run.
	Timeout time.Duration
	// Jobs is how many tests run at once.
	Jobs int
}

// bashTestRunner is the script that runs the script of one test. It gets
// the folder for the outputs and the name of the script as $1 and $2.
//
// run-all of bash runs each script as "sh run-NAME". Each script runs its
// test scripts under $THIS_SH with the output in a file, and compares each
// file with a *.right file through diff. This runner reads the script in
// place with ".", after it defines diff as a function that first keeps a
// copy of the output and the name of the *.right file. The function is not
// exported, so the shell under test and the programs that it runs still
// find the diff on PATH.
//
// On Linux, the runner first makes itself and every process that it starts
// the first that the kernel kills when the scope of Contain runs out of
// memory, so that the run itself lives on. Where sh is bash, the runner
// leaves the POSIX mode, as run-all does for itself. In that mode an error
// of a special builtin ends the script, and run-test begins with "unset
// GROUPS UID", which fails on the variables of bash that are read-only. The
// test then would not run at all.
const bashTestRunner = `echo 1000 2>/dev/null >/proc/self/oom_score_adj
if [ -n "${BASH_VERSION+set}" ]; then set +o posix; fi
__hail_out=$1 __hail_run=$2 __hail_n=0
shift 2
diff() {
	__hail_n=$((__hail_n + 1))
	__hail_prev= __hail_last=
	for __hail_arg do
		__hail_prev=$__hail_last __hail_last=$__hail_arg
	done
	cp "$__hail_prev" "$__hail_out/$__hail_n.out" 2>/dev/null || : >"$__hail_out/$__hail_n.out"
	printf '%s' "$__hail_last" >"$__hail_out/$__hail_n.right"
	command diff "$@" >/dev/null 2>&1
}
. "./$__hail_run"
`

// Run runs each test under the shell at the path shell, Jobs at a time, and
// returns the result of each, in the order of tests.
//
// Run copies the folder of the tests to a new temporary folder, with the
// helper programs, and runs every test there, so that what a test leaves
// behind does not reach another run. $THIS_SH is a link to the shell named
// bash. A test whose helper program is missing is skipped. Each test runs
// in a session of its own, with a time limit, and when it ends, Run kills
// every process that is still in that session, as for a YAML case
// (runPipes).
func (s BashSuite) Run(shell string, tests []BashTest) ([]BashResult, error) {
	tmp, err := os.MkdirTemp("", "hail-bash-tests-")
	if err != nil {
		return nil, fmt.Errorf("making a folder for the tests: %w", err)
	}
	defer removeAll(tmp)
	// The tests print the folder that they run in, as pwd -P gives it.
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return nil, fmt.Errorf("finding the folder for the tests: %w", err)
	}
	work := filepath.Join(tmp, "tests")
	if err := copyTree(s.Dir, work); err != nil {
		return nil, err
	}
	// The make target check runs the bash of the build, by the name bash,
	// and some tests print that name. So the shell gets that name too.
	bin := filepath.Join(tmp, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		return nil, fmt.Errorf("making a folder for the shell: %w", err)
	}
	link := filepath.Join(bin, "bash")
	if err := os.Symlink(shell, link); err != nil {
		return nil, fmt.Errorf("naming the shell bash: %w", err)
	}
	// The make target check copies the helper programs from the folder of
	// the build into the folder of the tests.
	missing := make(map[string]bool)
	for _, h := range BashHelpers {
		if _, err := os.Stat(filepath.Join(work, h)); err == nil {
			continue
		}
		if err := copyFile(filepath.Join(s.BuildDir, h), filepath.Join(work, h), 0o755); err != nil {
			missing[h] = true
		}
	}
	results := make([]BashResult, len(tests))
	sem := make(chan struct{}, max(1, s.Jobs))
	var wg sync.WaitGroup
	for i, t := range tests {
		var lack []string
		for _, h := range t.Helpers {
			if missing[h] {
				lack = append(lack, h)
			}
		}
		switch {
		case len(lack) != 0:
			results[i] = BashResult{Skipped: "the helper program " + strings.Join(lack, ", ") + " is missing. Run make " + strings.Join(BashHelpers, " ") + " in " + s.BuildDir}
			continue
		case t.Terminal && !bashTerminal:
			results[i] = BashResult{Skipped: "the test needs a terminal, which the harness opens only on Linux"}
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = s.run(link, work, t)
		}()
	}
	wg.Wait()
	return results, nil
}

// run runs one test under shell in the folder work.
func (s BashSuite) run(shell, work string, t BashTest) BashResult {
	r := BashResult{shell: shell, work: work}
	tmp, err := os.MkdirTemp("", "hail-bash-test-")
	if err != nil {
		r.Err = fmt.Errorf("making a folder for the test: %w", err)
		return r
	}
	defer removeAll(tmp)
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		r.Err = fmt.Errorf("finding the folder for the test: %w", err)
		return r
	}
	r.tmp = tmp
	out, home, private := filepath.Join(tmp, "out"), filepath.Join(tmp, "home"), filepath.Join(tmp, "tmp")
	for _, d := range []string{out, home, private} {
		if err := os.Mkdir(d, 0o755); err != nil {
			r.Err = fmt.Errorf("making a folder for the test: %w", err)
			return r
		}
	}
	cmd := exec.Command("/bin/sh", "-c", bashTestRunner, "sh", out, t.Script)
	cmd.Dir = work
	tmpdir := "/tmp"
	if privateTmp[t.Name] {
		tmpdir = private
	}
	cmd.Env = s.env(shell, work, tmp, home, tmpdir)
	closeTerminal, err := attachTerminal(cmd)
	if err != nil {
		r.Err = fmt.Errorf("opening a terminal for %s: %w", t.Script, err)
		return r
	}
	defer closeTerminal()
	got, err := runPipes(cmd, &Case{TimeoutInSeconds: int(math.Ceil(s.Timeout.Seconds()))})
	if err != nil {
		r.Err = fmt.Errorf("running %s: %w", t.Script, err)
		return r
	}
	r.TimedOut = got.TimedOut
	if r.TimedOut {
		r.Partial, _ = os.ReadFile(filepath.Join(tmp, "bashtst"))
	}
	r.Extra = dropWarnings(append(got.Stdout, got.Stderr...))
	for n := 1; ; n++ {
		base := filepath.Join(out, strconv.Itoa(n))
		right, err := os.ReadFile(base + ".right")
		if err != nil {
			break
		}
		o := BashOutput{Right: string(right)}
		if o.Got, err = os.ReadFile(base + ".out"); err != nil {
			r.Err = fmt.Errorf("reading the output of %s: %w", t.Script, err)
			return r
		}
		path := o.Right
		if !filepath.IsAbs(path) {
			path = filepath.Join(work, path)
		}
		if o.Want, err = os.ReadFile(path); err != nil {
			r.Err = fmt.Errorf("reading %s: %w", o.Right, err)
			return r
		}
		r.Outputs = append(r.Outputs, o)
	}
	return r
}

// privateTmp holds the tests that write fixed names in $TMPDIR, such as sh
// and a in rsh1.sub. Each run of them gets a TMPDIR of its own, so that the
// runs of bash and of the shell, which run at once, do not share the
// files. Every other test gets /tmp, as make check of bash gives it.
var privateTmp = map[string]bool{"rsh": true}

// env returns the environment of a test: what the make target check and
// run-all of bash set, with a new home folder for each test, and a fixed
// PATH and locale, so that every host runs the tests the same way. tmpdir
// is $TMPDIR.
func (s BashSuite) env(shell, work, tmp, home, tmpdir string) []string {
	env := []string{
		"BASH_TSTOUT=" + filepath.Join(tmp, "bashtst"),
		"BUILD_DIR=" + s.BuildDir,
		"HOME=" + home,
		"LANG=" + bashTestLang,
		"PATH=.:" + work + ":" + TestPath,
		"THIS_SH=" + shell,
		"TMPDIR=" + tmpdir,
	}
	for _, k := range []string{"USER", "LOGNAME"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// bashTestLang is the locale of the tests. The tests that need another
// locale set it themselves.
const bashTestLang = "C.UTF-8"

// copyTree copies the folder src to dst, which must not exist. It copies
// regular files with their modes, folders, and symbolic links as links.
func copyTree(src, dst string) error {
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.Mkdir(target, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case d.Type().IsRegular():
			info, err := d.Info()
			if err != nil {
				return err
			}
			return copyFile(path, target, info.Mode().Perm())
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("copying the tests from %s: %w", src, err)
	}
	return nil
}

// copyFile copies the regular file src to dst with the mode perm.
func copyFile(src, dst string, perm fs.FileMode) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, out.Close())
	}()
	_, err = io.Copy(out, in)
	return err
}

// removeAll removes the folder dir. A test can leave a folder without the
// permission to write, so removeAll first gives each folder that permission.
func removeAll(dir string) {
	if os.RemoveAll(dir) == nil {
		return
	}
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(path, 0o755)
		}
		return nil
	})
	_ = os.RemoveAll(dir)
}
