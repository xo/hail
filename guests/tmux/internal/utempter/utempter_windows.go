// Package utempter does nothing on Windows, which has no list of terminals.
package utempter

import (
	"errors"
	"os"
)

// ErrMissing is the error of a system without the program.
var ErrMissing = errors.New("the system has no utempter")

// Add fails.
func Add(*os.File, string) error { return ErrMissing }

// Remove fails.
func Remove(*os.File) error { return ErrMissing }
