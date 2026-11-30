package compat

// This file reads the shell tests of smoosh, tests/shell/*.test, with what
// each test expects. The tests are under the MIT license, and are read in
// place from a copy outside the repository (posixsuite.go).

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// SmooshPin is the commit of smoosh whose tests the harness runs, the last
// commit on its main branch on 2026-11-30. contrib/fetch-posix-suites.sh
// fetches it.
const SmooshPin = "cc67dbe6a4953e51431997eac025b5e3f46c3d2d"

// SmooshTest is one shell test of smoosh: a script NAME.test, which runs
// as "$TEST_SHELL NAME.test" in an empty folder, and the files that state
// what it must give. tests/shell_tests.sh of smoosh runs them in this way.
type SmooshTest struct {
	// Name is the name of the script without ".test", such as
	// "builtin.alias.empty".
	Name string
	// Code is the exit status that the test expects, from NAME.ec, or 0.
	Code int
	// Stdout and Stderr are what the test expects on its output and its
	// errors, from NAME.out and NAME.err. A nil part is not checked.
	Stdout, Stderr []byte
}

// LoadSmooshTests returns the shell tests of smoosh in dir, the folder of
// smoosh, in order of their names.
func LoadSmooshTests(dir string) ([]SmooshTest, error) {
	shell := filepath.Join(dir, "tests", "shell")
	paths, err := filepath.Glob(filepath.Join(shell, "*.test"))
	if err != nil {
		return nil, fmt.Errorf("listing the tests of smoosh in %s: %w", dir, err)
	}
	slices.Sort(paths)
	var tests []SmooshTest
	for _, path := range paths {
		t := SmooshTest{Name: strings.TrimSuffix(filepath.Base(path), ".test")}
		base := filepath.Join(shell, t.Name)
		ec, err := readOptional(base + ".ec")
		if err != nil {
			return nil, err
		}
		if s := strings.TrimSpace(string(ec)); s != "" {
			if t.Code, err = strconv.Atoi(s); err != nil {
				return nil, fmt.Errorf("reading %s.ec: %w", base, err)
			}
		}
		if t.Stdout, err = readOptional(base + ".out"); err != nil {
			return nil, err
		}
		if t.Stderr, err = readOptional(base + ".err"); err != nil {
			return nil, err
		}
		tests = append(tests, t)
	}
	if len(tests) == 0 {
		return nil, fmt.Errorf("finding the tests of smoosh: %s holds no file *.test", shell)
	}
	return tests, nil
}

// readOptional returns the contents of the file at path, or nil when it is
// not there. An empty file gives an empty slice that is not nil.
func readOptional(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("reading %s: %w", path, err)
	case b == nil:
		return []byte{}, nil
	}
	return b, nil
}

// smooshStatus returns the exit status of got, the name of the signal that
// ended the shell, or "out of time".
func smooshStatus(got GoldenCase) string {
	if got.TimedOut {
		return "out of time"
	}
	if got.Signal != "" {
		return got.Signal
	}
	return strconv.Itoa(got.ExitCode)
}

// judge returns the case of what the shell gave for the test, with its
// verdict against what the test expects. The file of the case is the first
// part of the name of the test, such as "builtin", which groups the tests in
// the report.
//
// The verdict is as shell_tests.sh of smoosh gives it. The case holds the
// parts that the test checks: the exit status always, and the output and
// the errors when the test states them.
func (t SmooshTest) judge(got GoldenCase) SuiteCase {
	group, _, _ := strings.Cut(t.Name, ".")
	c := SuiteCase{File: group, Name: t.Name}
	status := smooshStatus(got)
	c.Parts = append(c.Parts, SuitePart{Name: "status", Got: []byte(status + "\n")})
	var why []string
	if want := strconv.Itoa(t.Code); status != want {
		why = append(why, "status: want "+want+", got "+status)
	}
	for _, p := range []struct {
		name      string
		want, got []byte
	}{{"stdout", t.Stdout, got.Stdout}, {"stderr", t.Stderr, got.Stderr}} {
		if p.want == nil {
			continue
		}
		c.Parts = append(c.Parts, SuitePart{Name: p.name, Got: p.got})
		if !bytes.Equal(p.want, p.got) {
			why = append(why, p.name+":\n"+ShortDiff(p.want, p.got, bashDiffLines))
		}
	}
	if len(why) != 0 {
		c.Verdict, c.Why = SuiteFailed, strings.Join(why, "\n")
	}
	return c
}
