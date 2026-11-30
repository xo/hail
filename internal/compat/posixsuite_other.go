//go:build !unix

package compat

import (
	"errors"
	"time"
)

// errPosixSuites is the error of a run of a POSIX test suite on this system.
var errPosixSuites = errors.New("running a POSIX test suite: the suites run only on Unix")

// YashSuite runs the POSIX tests of yash under a shell. The tests need a
// shell of Unix to run their harness, so on this system Run returns an
// error.
type YashSuite struct {
	// Dir is the folder of yash.
	Dir string
	// Bash is the pinned bash.
	Bash string
	// Timeout is how long one file of tests can run.
	Timeout time.Duration
	// Jobs is how many files run at once.
	Jobs int
}

// Run returns an error, because the tests of yash run only on Unix.
func (YashSuite) Run(string, []YashTest) (*SuiteRun, error) {
	return nil, errPosixSuites
}

// SmooshSuite runs the shell tests of smoosh under a shell. On this system
// Run returns an error.
type SmooshSuite struct {
	// Dir is the folder of smoosh.
	Dir string
	// Timeout is how long one test can run.
	Timeout time.Duration
	// Jobs is how many tests run at once.
	Jobs int
}

// Run returns an error, because the tests of smoosh run only on Unix.
func (SmooshSuite) Run(string, []SmooshTest) (*SuiteRun, error) {
	return nil, errPosixSuites
}

// ModernishSuite runs the tests of modernish under a shell. On this system
// Run returns an error.
type ModernishSuite struct {
	// Dir is the folder of modernish.
	Dir string
	// Timeout is how long one set of tests can run.
	Timeout time.Duration
	// Jobs is how many sets run at once.
	Jobs int
}

// Run returns an error, because the tests of modernish run only on Unix.
func (ModernishSuite) Run(string, ModernishTests) (*SuiteRun, error) {
	return nil, errPosixSuites
}
