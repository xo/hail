//go:build !unix

package compat

import (
	"errors"
	"time"
)

// ProgramSuite runs the test suite of a program under a shell. The suites
// need a shell of Unix to run, so on this system Run returns an error.
type ProgramSuite struct {
	// Program is the program.
	Program *Program
	// Dir is the folder of the program.
	Dir string
	// Timeout is how long one suite can run.
	Timeout time.Duration
	// Jobs is how many suites run at once.
	Jobs int
}

// Run returns an error, because the suites of the programs run only on
// Unix.
func (ProgramSuite) Run(string, string, []string) ([]SuiteResult, error) {
	return nil, errors.New("running the suites of the programs: they run only on Unix")
}
