//go:build unix || windows

package compat

// This file ports how src/execution.rs of brush-test-harness runs a case.

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Argv0 is the name that the shell gets as $0. The harness of brush starts
// bash as "bash", so its errors say "bash: line 1:". The recorder and the
// harness of hail start every shell under that name, so that the errors of
// hail say the same.
const Argv0 = "bash"

// BaseEnv is the environment of every case before the variables of the case,
// as the harness of brush sets it. A golden file holds it too. On Windows,
// the harness adds the variables that a program of Windows needs
// (systemEnv).
func BaseEnv() map[string]string {
	env := map[string]string{
		"LC_ALL":         "C",
		"PS1":            "test$ ",
		"RUST_BACKTRACE": "1",
		"PATH":           TestPath,
	}
	systemEnv(env)
	return env
}

// Shell is a shell that runs cases.
//
// Every shell gets the arguments that bash gets, and none of the
// additional_test_args of a case. Those name flags of brush itself, such as
// --input-backend=reedline, which neither bash nor hail takes.
type Shell struct {
	// Path is the path of the program.
	Path string
}

// Run runs one case once in a new temporary directory, and returns the
// answer of the shell: its output, its exit status and the files that the
// case left. The parts that the case ignores are left empty. A case that
// sets pty runs on a pseudo-terminal (runPty).
//
// The case runs in a session of its own, as in the harness of brush. When it
// ends, Run kills every process that is still in that session, such as a job
// that the case left running, so that no case outlives its run. On Windows
// a job object stands for the session (run_windows.go).
func (s Shell) Run(set *CaseSet, c *Case, yamlDir string) (GoldenCase, error) {
	dir, err := os.MkdirTemp("", "hail-case-")
	if err != nil {
		return GoldenCase{}, fmt.Errorf("making a directory: %w", err)
	}
	defer os.RemoveAll(dir)
	for _, f := range slices.Concat(set.CommonTestFiles, c.TestFiles) {
		if err := makeTestFile(dir, yamlDir, f); err != nil {
			return GoldenCase{}, err
		}
	}
	var args []string
	for _, a := range DefaultArgs {
		if !slices.Contains(c.RemovedDefaultArgs, a) {
			args = append(args, a)
		}
	}
	cmd := exec.Command(s.Path, append(args, c.Args...)...)
	cmd.Args[0] = Argv0
	cmd.Dir = dir
	cmd.Env = caseEnv(c, dir)
	var out GoldenCase
	if c.Pty {
		out, err = runPty(cmd, c)
	} else {
		out, err = runPipes(cmd, c)
	}
	if err != nil {
		return GoldenCase{}, fmt.Errorf("running %s: %w", s.Path, err)
	}
	out.Name = c.Name
	if out.Files, err = listFiles(dir); err != nil {
		return GoldenCase{}, err
	}
	dropIgnored(c, &out)
	return out, nil
}

// runPipes runs a case with its input and output on pipes, as
// run_command_with_stdin in src/execution.rs of brush-test-harness does.
//
// It waits for the shell to end and for the end of its output, up to the
// time limit of the case. A job that the case starts in the background can
// keep the output open after the shell ends, and the harness of brush waits
// for it too. Then runPipes kills what is left of the session of the case,
// and reaps the shell.
func runPipes(cmd *exec.Cmd, c *Case) (GoldenCase, error) {
	timeout := time.Duration(cmp.Or(c.TimeoutInSeconds, DefaultTimeoutInSeconds)) * time.Second
	if c.Stdin != nil {
		cmd.Stdin = strings.NewReader(*c.Stdin)
	}
	// A job that holds the input pipe without reading it would keep Wait
	// from returning, after the kill, without this bound.
	cmd.WaitDelay = time.Second
	stdout, stdoutW, err := os.Pipe()
	if err != nil {
		return GoldenCase{}, fmt.Errorf("making a pipe: %w", err)
	}
	defer stdout.Close()
	stderr, stderrW, err := os.Pipe()
	if err != nil {
		stdoutW.Close()
		return GoldenCase{}, fmt.Errorf("making a pipe: %w", err)
	}
	defer stderr.Close()
	cmd.Stdout, cmd.Stderr = stdoutW, stderrW
	prepareSession(cmd)
	deadline := time.After(timeout)
	err = cmd.Start()
	stdoutW.Close()
	stderrW.Close()
	if err != nil {
		return GoldenCase{}, err
	}
	sess, err := enterSession(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return GoldenCase{}, err
	}
	exited := sess.exited()
	outDone, errDone := readAll(stdout), readAll(stderr)
	var out GoldenCase
	for _, ch := range []<-chan struct{}{exited, outDone.done, errDone.done} {
		if ch == nil || out.TimedOut {
			continue
		}
		select {
		case <-ch:
		case <-deadline:
			out.TimedOut = true
		}
	}
	sess.kill()
	// A process that left the session can still hold the output open. The
	// output that it wrote up to now counts, and the rest does not.
	for _, r := range []*reader{outDone, errDone} {
		select {
		case <-r.done:
		case <-time.After(time.Second):
			_ = r.f.SetReadDeadline(time.Now())
			<-r.done
		}
	}
	runErr := cmd.Wait()
	var exitErr *exec.ExitError
	if runErr != nil && !errors.As(runErr, &exitErr) && !errors.Is(runErr, exec.ErrWaitDelay) {
		return GoldenCase{}, runErr
	}
	out.Stdout, out.Stderr = outDone.buf.Bytes(), errDone.buf.Bytes()
	setStatus(&out, cmd.ProcessState)
	return out, nil
}

// reader reads a pipe to its end in the background.
type reader struct {
	f    *os.File
	buf  bytes.Buffer
	done chan struct{}
}

// readAll starts to read f to its end, and returns the reader. Its channel
// done is closed at the end, or when a read fails.
func readAll(f *os.File) *reader {
	r := &reader{f: f, done: make(chan struct{})}
	go func() {
		defer close(r.done)
		_, _ = r.buf.ReadFrom(f)
	}()
	return r
}

// caseEnv returns the environment of a case: the base environment, then the
// variables of the case, then HOME when the case names one.
func caseEnv(c *Case, dir string) []string {
	env := BaseEnv()
	for k, v := range c.Env {
		env[k] = v
	}
	if c.HomeDir != "" {
		home := c.HomeDir
		if !filepath.IsAbs(home) {
			home = filepath.Join(dir, home)
		}
		env["HOME"] = home
	}
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]string, 0, len(env))
	for _, k := range keys {
		out = append(out, k+"="+env[k])
	}
	return out
}

// makeTestFile makes one file of a case in dir.
func makeTestFile(dir, yamlDir string, f TestFile) error {
	path := filepath.Join(dir, f.Path)
	contents := []byte(f.Contents)
	if f.SourcePath != "" {
		body, err := os.ReadFile(filepath.Join(yamlDir, f.SourcePath))
		if err != nil {
			return fmt.Errorf("reading the source of %s: %w", f.Path, err)
		}
		contents = body
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("making the folder of %s: %w", f.Path, err)
	}
	mode := fs.FileMode(0o644)
	if f.Executable {
		mode = 0o755
	}
	if err := os.WriteFile(path, contents, mode); err != nil {
		return fmt.Errorf("writing %s: %w", f.Path, err)
	}
	// WriteFile applies the umask, and an executable file needs its bits.
	if err := os.Chmod(path, mode); err != nil {
		return fmt.Errorf("setting the mode of %s: %w", f.Path, err)
	}
	return nil
}

// listFiles returns every file under dir, in order of their paths. It does
// not read the target of a symbolic link, because the harness of brush
// compares only that the link is there.
func listFiles(dir string) ([]GoldenFile, error) {
	var files []GoldenFile
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == dir {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		f := GoldenFile{Path: Text(filepath.ToSlash(rel))}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			f.Type = "symlink"
		case d.IsDir():
			f.Type = "dir"
		case d.Type().IsRegular():
			f.Type = "file"
			info, err := d.Info()
			if err != nil {
				return err
			}
			if f.Contents, err = os.ReadFile(path); err != nil {
				return err
			}
			f.Executable = executable(path, info, f.Contents)
		default:
			f.Type = "other"
		}
		files = append(files, f)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("listing the files of the case: %w", err)
	}
	return files, nil
}
