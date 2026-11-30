package compat

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// Entry is one case and the answer that the shell under test must give.
type Entry struct {
	// File is the path of the YAML file, relative to the folder of cases,
	// with "/".
	File string
	// Set is the YAML file of the case.
	Set *CaseSet
	// Case is the case.
	Case *Case
	// Dir is the folder of the YAML file, for the field source_path.
	Dir string
	// Want is the answer. Its parts that are named in Want.Ignored are not
	// compared. The facts of the host in it, such as the limits of
	// resources and the paths of programs, are those of the host of the
	// process that loads the suite (HostFacts).
	Want GoldenCase
	// Skipped says why the case does not run. It is "" for a case that runs.
	Skipped string
	// ProcessOnly is true when the case is skipped because it passes only
	// when a subshell is a process (D44). Skipped then says why.
	ProcessOnly bool
}

// The folders of the cases and of the golden files, relative to the package.
var (
	casesDir  = filepath.Join("testdata", "brush", "cases")
	goldenDir = filepath.Join("testdata", "golden")
)

// LoadSuite reads every YAML file under the folder of cases, and pairs each
// case with its answer. A case of a file that has a golden file under the
// folder of golden files gets the answer of bash from it (D25). Another case
// gets the answer that it gives itself, in expected_stdout, expected_stderr
// and expected_exit_code, and the parts that it does not give are ignored. A
// case with neither is skipped.
func LoadSuite(cases, golden string) ([]Entry, error) {
	var files []string
	err := filepath.WalkDir(cases, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Ext(path) == ".yaml" {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("listing %s: %w", cases, err)
	}
	slices.Sort(files)
	var entries []Entry
	for _, path := range files {
		rel, err := filepath.Rel(cases, path)
		if err != nil {
			return nil, fmt.Errorf("naming %s: %w", path, err)
		}
		set, err := ReadCaseSet(path)
		if err != nil {
			return nil, err
		}
		var answers *GoldenSet
		goldenPath := filepath.Join(golden, rel)
		if _, err := os.Stat(goldenPath); err == nil {
			if answers, err = ReadGoldenSet(goldenPath); err != nil {
				return nil, err
			}
			if len(answers.Cases) != len(set.Cases) {
				return nil, fmt.Errorf("pairing %s with %s: %d cases and %d answers. Record the golden file again",
					path, goldenPath, len(set.Cases), len(answers.Cases))
			}
		}
		for i := range set.Cases {
			e := Entry{File: filepath.ToSlash(rel), Set: set, Case: &set.Cases[i], Dir: filepath.Dir(path)}
			switch {
			case answers != nil:
				e.Want = answers.Cases[i]
				e.Skipped = e.Want.Skipped
				// A fact of the host, such as a limit or the path of a
				// program, is that of this host, and not of the host of
				// the recording.
				HostFacts(e.File, e.Case.Name, answers.Env["PATH"], &e.Want)
			default:
				e.Want, e.Skipped = expectedAnswer(e.Case)
			}
			switch {
			case e.Skipped != "":
			case e.Case.Skip:
				e.Skipped = "the case sets skip"
			case brushOnly(e.File, e.Case.Name):
				e.Skipped = "the case tests a feature that only brush has"
			case processOnly(processOnlyCases, e.File, e.Case.Name) != "":
				e.Skipped = processOnlyReason + processOnly(processOnlyCases, e.File, e.Case.Name)
				e.ProcessOnly = true
			case e.Case.Pty && !ptySupported:
				e.Skipped = "the case needs a pseudo-terminal, which the harness gives only on Linux, FreeBSD and NetBSD"
			}
			entries = append(entries, e)
		}
	}
	return entries, nil
}

// expectedAnswer returns the answer that a case gives itself. The parts that
// it does not give are ignored. A case that gives no part is skipped.
func expectedAnswer(c *Case) (GoldenCase, string) {
	want := GoldenCase{Name: c.Name}
	if c.ExpectedStdout == nil && c.ExpectedStderr == nil && c.ExpectedExitCode == nil {
		return want, "the case has no golden answer and no expected output"
	}
	if c.ExpectedExitCode != nil {
		want.ExitCode = *c.ExpectedExitCode
	} else {
		want.Ignored = append(want.Ignored, "exit_code")
	}
	if c.ExpectedStdout != nil {
		want.Stdout = Text(*c.ExpectedStdout)
	} else {
		want.Ignored = append(want.Ignored, "stdout")
	}
	if c.ExpectedStderr != nil {
		want.Stderr = Text(*c.ExpectedStderr)
	} else {
		want.Ignored = append(want.Ignored, "stderr")
	}
	// A case of brush alone names no file to compare.
	want.Ignored = append(want.Ignored, "files")
	return want, ""
}

// DefaultSuiteDirs returns the folders of cases and of golden files of the
// repository, from the root of the repository.
func DefaultSuiteDirs() (cases, golden string) {
	base := filepath.Join("internal", "compat")
	return filepath.Join(base, casesDir), filepath.Join(base, goldenDir)
}
