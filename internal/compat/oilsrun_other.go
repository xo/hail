//go:build !unix

package compat

import (
	"errors"
	"time"
)

// OilsSuite runs the spec tests of Oils under the pinned bash and under a
// shell. The cases are scripts for a shell of Unix, so on this system Run
// returns an error.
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

// Run returns an error, because the spec tests of Oils run only on Unix.
func (OilsSuite) Run(string, []OilsFile) ([][]OilsResult, error) {
	return nil, errors.New("running the spec tests of Oils: they run only on Unix")
}
