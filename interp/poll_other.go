//go:build !unix || wasip2

package interp

// This file stands in for poll_unix.go where hail cannot wait for input
// with a limit of time. read -t then waits for the input.

import (
	"errors"
	"os"
	"time"
)

// errNoWaker is the error of newWaker where no signal wakes a wait.
var errNoWaker = errors.New("no waker on this system")

// waitReadable returns true: the input is taken to be ready.
func waitReadable(*os.File, time.Duration) bool {
	return true
}

// waker is empty: no signal wakes a wait here.
type waker struct{}

// newWaker fails.
func newWaker() (*waker, error) {
	return nil, errNoWaker
}

// wake does nothing.
func (w *waker) wake() {}

// close does nothing.
func (w *waker) close() {}

// pollInput reports that f has input.
func pollInput(*os.File, time.Duration, *waker) (ready, woken bool) {
	return true, false
}
