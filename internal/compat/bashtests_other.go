//go:build !unix

package compat

import (
	"errors"
	"time"
)

// BashSuite runs the tests of bash under a shell. The tests need a shell of
// Unix to run their scripts, so on this system Run returns an error.
type BashSuite struct {
	// Dir is the folder tests of a build of bash.
	Dir string
	// BuildDir is the folder of the build.
	BuildDir string
	// Timeout is how long one test can run.
	Timeout time.Duration
	// Jobs is how many tests run at once.
	Jobs int
}

// Run returns an error, because the tests of bash run only on Unix.
func (BashSuite) Run(string, []BashTest) ([]BashResult, error) {
	return nil, errors.New("running the tests of bash: they run only on Unix")
}
